//go:build test

package v1

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFoldText(t *testing.T) {
	lower := foldText("vessel_lower", strings.ToLower)
	for in, want := range map[any]any{"ÉLODIE": "élodie", nil: nil} {
		got, err := lower(nil, []driver.Value{in})
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	got, err := lower(nil, []driver.Value{[]byte("ÇA")})
	require.NoError(t, err)
	assert.Equal(t, "ça", got)
	_, err = lower(nil, []driver.Value{int64(5)})
	require.ErrorContains(t, err, "vessel_lower: a int64 is not text")
}
