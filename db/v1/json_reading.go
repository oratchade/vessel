package v1

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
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
	case isScalarField(f):
		value, err := jsonScalar(text)
		if err != nil {
			return err
		}
		return setFieldFromValue(f, value)
	}
	var elements []json.RawMessage
	if f.Kind() == reflect.Slice && json.Unmarshal([]byte(text), &elements) == nil {
		return setJSONSlice(f, elements)
	}
	return unmarshalJSONField(f, text)
}

// setJSONSlice sets each element of f as a column holding that element would
// be, but for a JSON string, which goes into a text element without its quotes.
func setJSONSlice(f reflect.Value, elements []json.RawMessage) error {
	out := reflect.MakeSlice(f.Type(), len(elements), len(elements))
	for i, element := range elements {
		var value any = jsonDoc(element)
		var text string
		if isTextElement(out.Index(i)) && json.Unmarshal(element, &text) == nil && string(element) != "null" {
			value = text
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

// unmarshalJSONField unmarshals text into f. encoding/json refuses two
// documents the driver's own decoding made readable: a whole number written as
// 2.00, for an integer, and a document stored as a JSON string.
func unmarshalJSONField(f reflect.Value, text string) error {
	err := setFieldByJSON(f, text)
	if err == nil {
		return nil
	}
	value, decodeErr := decodeJSON(text)
	if decodeErr != nil {
		return err
	}
	if setFieldByJSON(f, wholeNumbers(value)) == nil {
		return nil
	}
	return err
}

func readsJSONText(f reflect.Value) bool {
	switch t := f.Type(); {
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

// jsonScalar decodes text, a whole number as an integer field can parse it.
func jsonScalar(text string) (any, error) {
	value, err := decodeJSON(text)
	return wholeNumbers(value), err
}

// wholeNumbers rewrites the whole numbers in value that are written with a
// fraction or an exponent, 5.0 as 5 and 1e3 as 1000.
func wholeNumbers(value any) any {
	switch v := value.(type) {
	case []any:
		for i := range v {
			v[i] = wholeNumbers(v[i])
		}
	case map[string]any:
		for k := range v {
			v[k] = wholeNumbers(v[k])
		}
	case json.Number:
		return wholeNumber(v)
	}
	return value
}

func wholeNumber(n json.Number) json.Number {
	if strings.ContainsAny(n.String(), "eE") {
		if f, err := n.Float64(); err == nil && f == math.Trunc(f) && math.Abs(f) < 1<<53 {
			return json.Number(strconv.FormatInt(int64(f), 10))
		}
		return n
	}
	if whole, fraction, _ := strings.Cut(n.String(), "."); strings.Trim(fraction, "0") == "" {
		return json.Number(whole)
	}
	return n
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
