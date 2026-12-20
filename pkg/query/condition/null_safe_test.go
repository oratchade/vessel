//go:build test

package condition

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNullSafeComparisonRendersEachDialectsForm(t *testing.T) {
	want := map[string][2]string{
		DialectPostgres: {`"a" IS NOT DISTINCT FROM $2`, `"a" IS DISTINCT FROM $2`},
		DialectMSSQL:    {`"a" IS NOT DISTINCT FROM $2`, `"a" IS DISTINCT FROM $2`},
		DialectMySQL:    {`"a" <=> $2`, `NOT ("a" <=> $2)`},
		DialectSQLite:   {`"a" IS $2`, `"a" IS NOT $2`},
	}
	for dialect, forms := range want {
		d := named{name: dialect}
		sql, args, err := NullSafeEq(Col("a"), nil).ToSQL(d, 2)
		require.NoError(t, err)
		assert.Equal(t, forms[0], sql, dialect)
		assert.Equal(t, []any{nil}, args, dialect)
		sql, args, err = NullSafeNotEq(Col("a"), 7).ToSQL(d, 2)
		require.NoError(t, err)
		assert.Equal(t, forms[1], sql, dialect)
		assert.Equal(t, []any{7}, args, dialect)
	}
}

func TestNullSafeComparisonNumbersAndParenthesisesItsSides(t *testing.T) {
	sql, args, err := NullSafeEq(Coalesce(Col("a"), 1), Compare(Col("b"), "+", 2)).ToSQL(named{name: DialectPostgres}, 3)
	require.NoError(t, err)
	assert.Equal(t, `COALESCE("a", CAST($3 AS BIGINT)) IS NOT DISTINCT FROM ("b" + $4)`, sql)
	assert.Equal(t, []any{1, 2}, args)

	// As a side of another comparison, it keeps its meaning.
	sql, _, err = Compare(NullSafeEq(Col("a"), Col("b")), "=", true).ToSQL(named{name: DialectMySQL}, 1)
	require.NoError(t, err)
	assert.Equal(t, `("a" <=> "b") = $1`, sql)
}

func TestNullSafeComparisonRefusals(t *testing.T) {
	_, _, err := NullSafeEq(nil, 1).ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorIs(t, err, errNilCondition)
	_, _, err = NullSafeEq(Col("a"), 1).ToSQL(numbered{}, 1)
	require.True(t, errors.Is(err, ErrUnsupportedFeature), "got %v", err)
	_, _, err = NullSafeEq(Col("a b"), 1).ToSQL(named{name: DialectPostgres}, 1)
	require.Error(t, err)
}
