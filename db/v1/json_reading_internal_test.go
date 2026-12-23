//go:build test

package v1

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readJSON[T any](t *testing.T, text string) T {
	t.Helper()
	var got T
	require.NoError(t, setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(text)))
	return got
}

// Only bytes are text: a list goes into any other type element by element,
// one made from uint8 included.
func TestJSONListOfASmallUnsignedType(t *testing.T) {
	type level uint8
	type blob []byte
	assert.Equal(t, []level{1, 2}, readJSON[[]level](t, `[1,2.0]`))
	assert.Equal(t, []byte(`[1,2]`), readJSON[[]byte](t, `[1,2]`))
	assert.Equal(t, blob(`[1,2]`), readJSON[blob](t, `[1,2]`))
}

// A whole number written with a fraction goes into an integer field, and the
// rest of the document is read as it is stored.
func TestJSONWholeNumberLeavesTheRestAsStored(t *testing.T) {
	type level int
	type doc struct {
		N      int             `json:"n"`
		Level  *level          `json:"level"`
		Counts map[string]int8 `json:"counts"`
		Raw    json.RawMessage `json:"raw"`
		Number json.Number     `json:"number"`
	}
	text := `{"n":2.0,"level":3e0,"counts":{"a":4.00},"raw":{"z":5.0,"a":"<b>&"},"number":6.0}`
	three := level(3)
	want := doc{
		N: 2, Level: &three, Counts: map[string]int8{"a": 4},
		Raw: json.RawMessage(`{"z":5.0,"a":"<b>&"}`), Number: "6.0",
	}
	assert.Equal(t, want, readJSON[doc](t, text))

	quoted, err := json.Marshal(text)
	require.NoError(t, err)
	assert.Equal(t, want, readJSON[doc](t, string(quoted)), "a document stored as a JSON string")

	for _, refused := range []string{`{"n":2.5}`, `{"counts":{"a":300.0}}`, `{"n":"x"}`, `{"n":2.0`} {
		var got doc
		require.Error(t, setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(refused)), refused)
	}
}

// tally adds up what it is given, so a second run shows.
type tally int

func (a *tally) UnmarshalJSON(text []byte) error {
	var n int
	if err := json.Unmarshal(text, &n); err != nil {
		return fmt.Errorf("tally: %w", err)
	}
	*a += tally(n)
	return nil
}

// A type's own UnmarshalJSON runs once, whatever else the document holds.
func TestJSONTypeDecodesItselfOnce(t *testing.T) {
	type part struct {
		N     int
		Total tally
	}
	type doc struct{ part }
	assert.Equal(t, part{2, 7}, readJSON[part](t, `{"N":2.0,"Total":7}`))
	assert.Equal(t, part{2, 7}, readJSON[part](t, `{"Total":7,"N":2.0}`))
	assert.Equal(t, doc{part{2, 7}}, readJSON[doc](t, `{"N":2.0,"Total":7}`))
	assert.Equal(t, part{2, 7}, readJSON[part](t, `"{\"N\":2.0,\"Total\":7}"`))
}

// word takes a string, and shape does not: its document is inside the string.
type (
	word  struct{ text string }
	shape struct{ sides int }
)

func (w *word) UnmarshalJSON(text []byte) error {
	w.text = string(text)
	return nil
}

func (s *shape) UnmarshalJSON(text []byte) error {
	s.sides++
	var doc struct{ Sides int }
	if err := json.Unmarshal(text, &doc); err != nil {
		return fmt.Errorf("shape: %w", err)
	}
	s.sides += doc.Sides
	return nil
}

func TestJSONStringForATypeThatDecodesItself(t *testing.T) {
	assert.Equal(t, word{`"open"`}, readJSON[word](t, `"open"`))
	assert.Equal(t, any("open"), readJSON[any](t, `"open"`))
	assert.Equal(t, []any{"open", 2.0}, readJSON[[]any](t, `["open",2.0]`))
	assert.Equal(t, shape{4}, readJSON[shape](t, `"{\"Sides\":3}"`))
}

// A field whose tag asks for a number in quotes gets no other.
func TestJSONNumberThatMustBeQuoted(t *testing.T) {
	type doc struct {
		N int `json:"n,string"`
	}
	assert.Equal(t, doc{2}, readJSON[doc](t, `{"n":"2"}`))
	for _, refused := range []string{`{"n":2}`, `{"n":2.0}`, `{"n":2e0}`} {
		var got doc
		require.Error(t, setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(refused)), refused)
	}
}

// Zero has no sign in an integer, and keeps it in a float.
func TestJSONNegativeZero(t *testing.T) {
	for _, zero := range []string{"-0", "-0.0", "-0e0", "-0.00E+2"} {
		assert.Zero(t, readJSON[uint8](t, zero), zero)
		assert.Zero(t, readJSON[int](t, zero), zero)
		assert.Zero(t, readJSON[struct{ N uint }](t, `{"N":`+zero+`}`), zero)
		assert.True(t, math.Signbit(readJSON[float64](t, zero)), zero)
		assert.True(t, math.Signbit(readJSON[sql.NullFloat64](t, zero).Float64), zero)
	}
}

// A number is whole by its digits: as a float64, one can round to a whole
// number, or to zero.
func TestJSONWholeNumberByItsDigits(t *testing.T) {
	type doc struct{ N int64 }
	for text, want := range map[string]int64{
		"9.007199254740993e15": 9007199254740993, "-9223372036854775808e0": math.MinInt64,
		"9223372036854775807.0": math.MaxInt64, "12300e-2": 123, "1.5E+1": 15, "0e999999999999": 0, "0.0e-5": 0,
	} {
		assert.Equal(t, want, readJSON[int64](t, text), text)
		assert.Equal(t, doc{want}, readJSON[doc](t, `{"N":`+text+`}`), text)
	}
	assert.Equal(t, uint64(math.MaxUint64), readJSON[uint64](t, "1844674407370955161.5e1"))
	for _, refused := range []string{
		"1.0000000000000001e0", "4503599627370497.4e0", "1e-400", "1.5e0", "125e-2",
		"9223372036854775808e0", "1e19", "1e400", "1e999999999", "1e99999999999999999999",
	} {
		var n int64
		require.Error(t, setFieldFromValue(reflect.ValueOf(&n).Elem(), jsonDoc(refused)), refused)
		var got doc
		require.Error(t, setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(`{"N":`+refused+`}`)), refused)
	}
}

// A json.Number holds a number, not the document's text: quotes around it
// would make it one that does not encode again.
func TestJSONIntoANumber(t *testing.T) {
	for text, want := range map[string]json.Number{`"42"`: "42", "2.00": "2.00", "9007199254740993": "9007199254740993"} {
		assert.Equal(t, want, readJSON[json.Number](t, text), text)
		assert.Equal(t, &want, readJSON[*json.Number](t, text), text)
		assert.Equal(t, []json.Number{want}, readJSON[[]json.Number](t, "["+text+"]"), text)
	}
	for _, refused := range []string{`"open"`, "true", `{"n":1}`} {
		var n json.Number
		require.Error(t, setFieldFromValue(reflect.ValueOf(&n).Elem(), jsonDoc(refused)), refused)
	}
}

// Reading whole numbers costs a call for every value of a document, so one
// without any such number is left to encoding/json.
func TestJSONLongWholeNumberIsFound(t *testing.T) {
	for _, text := range []string{"2.0", "-0", `{"a":[1,2e3]}`, `[ -20.00 ]`, `{"id":"a-b","n":1E0}`, "[1.5,\n10e-1]"} {
		assert.True(t, hasLongWholeNumber(text), text)
	}
	for _, text := range []string{"", "2", "-2", "1.5", "[1,2,-3.25,1e-2]", `{"a":"open","b":true}`} {
		assert.False(t, hasLongWholeNumber(text), text)
	}
}

func TestJSONStringIntoNamedBytes(t *testing.T) {
	type level uint8
	for _, text := range []string{`"null"`, `"AQI="`, `""`} {
		var want []level
		require.NoError(t, json.Unmarshal([]byte(text), &want))
		assert.Equal(t, want, readJSON[[]level](t, text), text)
		assert.Equal(t, &want, readJSON[*[]level](t, text), text)
	}
	assert.Equal(t, []level{1, 2}, readJSON[[]level](t, `"[1,2]"`))
}

func TestJSONStringNumberSyntax(t *testing.T) {
	for _, text := range []string{`"null"`, `" 42 "`, `"\"42\""`, `"42"`, `"1.25E+5"`} {
		var want, got json.Number
		err := json.Unmarshal([]byte(text), &want)
		readErr := setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(text))
		if err != nil {
			assert.Error(t, readErr, "%s read as %q", text, got)
		} else {
			require.NoError(t, readErr, text)
			assert.Equal(t, want, got, text)
		}
	}
}

func TestJSONWholeNumberFitsField(t *testing.T) {
	type level uint16
	for _, target := range []any{new(int8), new(*int32), new(uint8), new(level), new([]level)} {
		text := jsonDoc("9007199254740993e0")
		field := reflect.ValueOf(target).Elem()
		if field.Kind() == reflect.Slice {
			text = "[" + text + "]"
		}
		err := setFieldFromValue(field, text)
		assert.Error(t, err, "%s read into %T as %v", text, target, field.Interface())
	}
	assert.Equal(t, level(65535), readJSON[level](t, "65535e0"))
	assert.Equal(t, int8(-128), readJSON[int8](t, "-128.0"))
}

type upperStatus string

func (s *upperStatus) UnmarshalJSON(b []byte) error {
	var text string
	if err := json.Unmarshal(b, &text); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	*s = upperStatus(strings.ToUpper(text))
	return nil
}

type namedLevel int

func (l *namedLevel) UnmarshalText(b []byte) error {
	i := slices.Index([]string{"low", "high"}, string(b))
	if i < 0 {
		return fmt.Errorf("no level %q", b)
	}
	*l = namedLevel(i + 1)
	return nil
}

type commaList []string

func (l *commaList) UnmarshalJSON(b []byte) error {
	var text string
	if err := json.Unmarshal(b, &text); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	*l = strings.Split(text, ",")
	return nil
}

type scannedStatus struct{ upperStatus }

func (s *scannedStatus) Scan(value any) error {
	s.upperStatus = upperStatus(fmt.Sprintf("%s", value))
	return nil
}

// A type that reads JSON itself does so whatever it is made from.
func TestJSONTypeWithItsOwnDecoder(t *testing.T) {
	open, high := upperStatus("OPEN"), namedLevel(2)
	assert.Equal(t, open, readJSON[upperStatus](t, `"open"`))
	assert.Equal(t, &open, readJSON[*upperStatus](t, `"open"`))
	assert.Equal(t, []upperStatus{open, ""}, readJSON[[]upperStatus](t, `["open",null]`))
	assert.Equal(t, []*upperStatus{&open, nil}, readJSON[[]*upperStatus](t, `["open",null]`))
	assert.Equal(t, high, readJSON[namedLevel](t, `"high"`))
	assert.Equal(t, []namedLevel{1, high}, readJSON[[]namedLevel](t, `["low","high"]`))
	assert.Equal(t, commaList{"a", "b"}, readJSON[commaList](t, `"a,b"`))
	assert.Equal(t, net.IPv4(10, 0, 0, 1), readJSON[net.IP](t, `"10.0.0.1"`))

	var got namedLevel
	require.ErrorContains(t, setFieldFromValue(reflect.ValueOf(&got).Elem(), jsonDoc(`"none"`)), `no level "none"`)

	// These have a decoder too, but are read as before.
	assert.Equal(t, scannedStatus{`"open"`}, readJSON[scannedStatus](t, `"open"`))
	assert.Equal(t, json.RawMessage(` {"b": 1.0} `), readJSON[json.RawMessage](t, ` {"b": 1.0} `))
	assert.Equal(t, 2026, readJSON[time.Time](t, `"2026-12-23 10:00:00+00:00"`).Year())
}
