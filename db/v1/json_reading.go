package v1

import (
	"database/sql"
	"encoding"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// jsonDoc is the text of a PostgreSQL json or jsonb value. pgx decodes such a
// column into maps and float64s when it is read into an any, and what was
// stored cannot be told from the result: numbers are rounded, strings have no
// quotes. ScanRowsTo reads the text and leaves the decoding to the field. The
// other drivers give the text themselves.
type jsonDoc string

// jsonColumns returns the positions of the json and jsonb columns, which only
// pgx names. A json[] or jsonb[] column is not one: its elements still come
// decoded.
func jsonColumns(rows RowsProvider) []int {
	if named, ok := rows.(interface{ jsonColumns() []int }); ok {
		return named.jsonColumns()
	}
	return nil
}

func (r *RowsAdapter) jsonColumns() []int { return jsonColumns(r.provider) }

func (p errMappingRowsProvider) jsonColumns() []int { return jsonColumns(p.RowsProvider) }

func (r *pgxRowsProvider) jsonColumns() []int {
	var cols []int
	for i, fd := range r.rows.FieldDescriptions() {
		if fd.DataTypeOID == pgtype.JSONOID || fd.DataTypeOID == pgtype.JSONBOID {
			cols = append(cols, i)
		}
	}
	return cols
}

// jsonTexts holds the text of one row's JSON columns, by position.
type jsonTexts map[int]*[]byte

// scanJSONText points the JSON columns' entries in ptrs at a text of their own.
func scanJSONText(rows RowsProvider, ptrs []any) jsonTexts {
	texts := jsonTexts{}
	for _, i := range jsonColumns(rows) {
		texts[i] = new([]byte)
		ptrs[i] = texts[i]
	}
	return texts
}

// store puts the scanned row's documents among its other values.
func (t jsonTexts) store(vals []any) {
	for i, text := range t {
		vals[i] = nil
		if *text != nil {
			vals[i] = jsonDoc(*text)
		}
	}
}

// setJSONField sets f from a JSON document: its text for a text field or a
// Scanner, its value for any other. A JSON null leaves f as it is, like a NULL.
func setJSONField(f reflect.Value, doc jsonDoc) error {
	text := string(doc)
	if strings.TrimSpace(text) == "null" {
		return nil
	}
	switch {
	case readsJSONText(f):
		return setFieldFromValue(f, text)
	case f.Kind() == reflect.Pointer:
		return setPtrField(f, doc)
	case f.Type() == reflect.TypeFor[json.Number]():
		// json.Number validates the contents of a quoted number itself.
		return setFieldByJSON(f, text)
	case hasOwnDecoder(f):
		return unmarshalJSONField(f, text)
	case isScalarField(f):
		value, err := jsonScalar(f, text)
		if err != nil {
			return err
		}
		return setFieldFromValue(f, value)
	case f.Kind() == reflect.Slice:
		return setJSONSlice(f, text)
	}
	return unmarshalJSONField(f, text)
}

// setJSONSlice sets each element of f as a column holding that element would
// be, but for a JSON string, which goes into a text element without its quotes.
func setJSONSlice(f reflect.Value, text string) error {
	var elements []json.RawMessage
	if json.Unmarshal([]byte(text), &elements) != nil {
		return unmarshalJSONField(f, text)
	}
	out := reflect.MakeSlice(f.Type(), len(elements), len(elements))
	for i, element := range elements {
		var value any = jsonDoc(element)
		var unquoted string
		if isTextElement(out.Index(i)) && json.Unmarshal(element, &unquoted) == nil && string(element) != "null" {
			value = unquoted
		}
		if err := setFieldFromValue(out.Index(i), value); err != nil {
			return fmt.Errorf("setFieldFromValue: slice element %d for field of type %s: %w", i, f.Type(), err)
		}
	}
	f.Set(out)
	return nil
}

func isTextElement(f reflect.Value) bool {
	t := f.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t != reflect.TypeFor[json.RawMessage]() && readsJSONText(reflect.New(t).Elem())
}

// unmarshalJSONField unmarshals text into f, once: a type's own UnmarshalJSON
// run again would start from what the first run left. It reads two documents
// encoding/json refuses, a whole number written as 2.00, for an integer, and a
// document stored as a JSON string.
func unmarshalJSONField(f reflect.Value, text string) error {
	if !f.CanAddr() {
		return fmt.Errorf("setFieldFromValue: cannot unmarshal into non-addressable field of type %s", f.Type())
	}
	var inner string
	quoted := strings.HasPrefix(strings.TrimSpace(text), `"`) && json.Unmarshal([]byte(text), &inner) == nil
	if quoted && !takesJSONString(f) {
		return decodeJSONField(f, inner)
	}
	err := decodeJSONField(f, text)
	if err != nil && quoted { // the type does not take a string
		f.SetZero()
		if decodeJSONField(f, inner) == nil {
			return nil
		}
	}
	return err
}

func takesJSONString(f reflect.Value) bool {
	// A slice of a named byte type can read a JSON string as base64.
	return f.Kind() == reflect.Interface || f.Kind() == reflect.Slice && f.Type().Elem().Kind() == reflect.Uint8 ||
		decodesItself(f.Addr().Interface())
}

func decodeJSONField(f reflect.Value, text string) error {
	opts := json.DefaultOptionsV1()
	if hasLongWholeNumber(text) { // the function is called for every value of the document
		opts = jsonv2.JoinOptions(opts, jsonv2.WithUnmarshalers(jsonv2.UnmarshalFromFunc(readWholeInteger)))
	}
	if err := jsonv2.Unmarshal([]byte(text), f.Addr().Interface(), opts); err != nil {
		return fmt.Errorf("setFieldFromValue: failed to unmarshal JSON for field of type %s: %w", f.Type(), err)
	}
	return nil
}

// hasLongWholeNumber tells whether text may hold a number wholeNumber rewrites.
// It does not tell a number from one inside a string.
func hasLongWholeNumber(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] != '-' && (text[i] < '0' || text[i] > '9') {
			continue
		}
		start := i
		for i < len(text) && strings.IndexByte("0123456789.-+eE", text[i]) >= 0 {
			i++
		}
		number := text[start:i]
		if strings.ContainsAny(number, "-.eE") && wholeNumber(json.Number(number)).String() != number {
			return true
		}
	}
	return false
}

// readWholeInteger reads an integer that may be written with a fraction or an
// exponent, and leaves any other target to encoding/json. Only the numbers that
// go into an integer are read so: a json.RawMessage beside them keeps its text.
func readWholeInteger(dec *jsontext.Decoder, target any) error {
	f := reflect.ValueOf(target).Elem()
	integer := f.CanInt() || f.CanUint()
	quoted, _ := jsonv2.GetOption(dec.Options(), jsonv2.StringifyNumbers) // the field's ",string"
	if !integer || quoted || decodesItself(target) || dec.PeekKind() != '0' {
		return errors.ErrUnsupported
	}
	number, err := dec.ReadValue()
	if err != nil {
		return fmt.Errorf("JSON number: %w", err)
	}
	if err := json.Unmarshal([]byte(wholeNumber(json.Number(number))), target); err != nil {
		return fmt.Errorf("JSON number: %w", err)
	}
	return nil
}

func decodesItself(target any) bool {
	switch target.(type) {
	case json.Unmarshaler, jsonv2.UnmarshalerFrom, encoding.TextUnmarshaler:
		return true
	default:
		return false
	}
}

// hasOwnDecoder tells whether f's type says how it is read from JSON, as
// encoding/json asks it. A Scanner gets the text instead, a json.RawMessage is
// that text, and a time.Time also takes a space for its T, as SQLite writes it.
func hasOwnDecoder(f reflect.Value) bool {
	if !f.CanAddr() {
		return false
	}
	switch target := f.Addr().Interface().(type) {
	case sql.Scanner, *json.RawMessage, *time.Time:
		return false
	default:
		return decodesItself(target)
	}
}

func readsJSONText(f reflect.Value) bool {
	switch t := f.Type(); {
	case t == reflect.TypeFor[json.Number](), hasOwnDecoder(f):
		return false
	case t == reflect.TypeFor[sql.NullString](), f.Kind() == reflect.String:
		return true
	case isSQLNullType(t):
		return false
	case f.Kind() == reflect.Slice && t.Elem() == reflect.TypeFor[byte]():
		return true
	default:
		return f.CanAddr() && f.Addr().Type().Implements(reflect.TypeFor[sql.Scanner]())
	}
}

func isScalarField(f reflect.Value) bool {
	switch f.Kind() {
	case reflect.Bool, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	default:
		return isSQLNullType(f.Type()) || f.Type() == reflect.TypeFor[time.Time]()
	}
}

// jsonScalar decodes text for f, a whole number as an integer field can parse it.
func jsonScalar(f reflect.Value, text string) (any, error) {
	value, err := decodeJSON(text)
	float := f.CanFloat() || f.Type() == reflect.TypeFor[sql.NullFloat64]()
	if number, ok := value.(json.Number); ok && !float {
		return wholeNumber(number), nil
	}
	return value, err
}

// maxDigits is how many digits the longest integer field holds.
const maxDigits = 20

// wholeNumber writes a whole number without its fraction, its exponent or the
// sign of a zero. It counts digits: as a float64 a number can round to a whole
// one. A number that is not whole, or fits no integer, is returned as it is.
func wholeNumber(n json.Number) json.Number {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(n.String()), "e")
	whole, fraction, _ := strings.Cut(mantissa, ".")
	whole, negative := strings.CutPrefix(whole, "-")
	digits := strings.TrimLeft(whole+fraction, "0")
	if digits == "" {
		return "0"
	}
	var shift int64
	if exponent != "" {
		var err error
		if shift, err = strconv.ParseInt(exponent, 10, 32); err != nil {
			return n
		}
	}
	zeros := int(shift) - len(fraction)
	if zeros > maxDigits {
		return n
	}
	if zeros > 0 {
		digits += strings.Repeat("0", zeros)
	}
	for ; zeros < 0; zeros++ {
		var ok bool
		if digits, ok = strings.CutSuffix(digits, "0"); !ok {
			return n
		}
	}
	if negative {
		digits = "-" + digits
	}
	return json.Number(digits)
}

// decodeJSON decodes text, keeping each number as its digits.
func decodeJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("setFieldFromValue: JSON column: %w", err)
	}
	return value, nil
}
