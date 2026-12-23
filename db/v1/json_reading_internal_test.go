//go:build test

package v1

import (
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
