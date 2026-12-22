//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRowComparisonIsNativeOutsideMSSQL(t *testing.T) {
	sql, args, err := RowLess(Cols("t", "id"), []any{5, 9}).ToSQL(named{name: DialectPostgres}, 2)
	require.NoError(t, err)
	assert.Equal(t, `("t", "id") < ($2, $3)`, sql)
	assert.Equal(t, []any{5, 9}, args)

	sql, _, err = RowGreaterOrEqual(Cols("t"), []any{Col("u")}).ToSQL(named{name: DialectMySQL}, 1)
	require.NoError(t, err)
	assert.Equal(t, `("t") >= ("u")`, sql)
}

func TestRowComparisonExpandsOnMSSQL(t *testing.T) {
	d := named{name: DialectMSSQL}
	sql, args, err := RowLess(Cols("a", "b", "c"), []any{1, 2, 3}).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `("a" < $1 OR ("a" = $2 AND ("b" < $3 OR ("b" = $4 AND ("c" < $5)))))`, sql)
	assert.Equal(t, []any{1, 1, 2, 2, 3}, args)

	// The inclusive form relaxes only the last pair.
	sql, _, err = RowGreaterOrEqual(Cols("a", "b"), []any{1, 2}).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `("a" > $1 OR ("a" = $2 AND ("b" >= $3)))`, sql)
	sql, _, err = RowLessOrEqual(Cols("a"), []any{1}).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `("a" <= $1)`, sql)
}

func TestRowComparisonRefusals(t *testing.T) {
	d := named{name: DialectPostgres}
	_, _, err := RowLess(Cols("t"), []any{1}).ToSQL(named{name: "other"}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
	for name, cond := range map[string]Condition{
		"no columns":   RowLess(nil, nil),
		"fewer values": RowLess(Cols("a", "b"), []any{1}),
		"nil column":   RowGreater([]Expression{nil}, []any{1}),
		"bad column":   RowGreater(Cols("a b"), []any{1}),
	} {
		_, _, err := cond.ToSQL(d, 1)
		require.Error(t, err, name)
	}
}
