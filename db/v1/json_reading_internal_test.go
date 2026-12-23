//go:build test

package v1

import (
	"encoding/json"
	"reflect"
	"testing"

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
