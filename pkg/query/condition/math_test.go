//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNumericFunctionsCastToFloat(t *testing.T) {
	d := named{name: DialectMSSQL}
	for want, expr := range map[string]Expression{
		`SIN(CAST("a" AS FLOAT))`:      Sin(Col("a")),
		`COS(CAST("a" AS FLOAT))`:      Cos(Col("a")),
		`RADIANS(CAST($4 AS FLOAT))`:   Radians(Param(180)),
		`POWER(CAST("a" AS FLOAT), 2)`: Power(Col("a"), 2),
		`ABS("a")`:                     Abs(Col("a")),
		`ABS(("a" - $4))`:              Abs(Compare(Col("a"), "-", 1)),
	} {
		sql, _, err := expr.ToSQL(d, 4)
		require.NoError(t, err, want)
		assert.Equal(t, want, sql)
	}
}

// Out of their domain, Sqrt and Asin are NULL: the argument is guarded, so
// the databases that would fail the query do not.
func TestSqrtAndAsinGuardTheirDomain(t *testing.T) {
	d := named{name: DialectPostgres}
	sql, args, err := Sqrt(Param(-1)).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `SQRT(CASE WHEN CAST($1 AS DOUBLE PRECISION) >= 0 THEN CAST($2 AS DOUBLE PRECISION) END)`, sql)
	assert.Equal(t, []any{-1, -1}, args)

	sql, _, err = Asin(Col("a")).ToSQL(d, 1)
	require.NoError(t, err)
	assert.Equal(t, `ASIN(CASE WHEN ABS(CAST("a" AS DOUBLE PRECISION)) <= 1 THEN CAST("a" AS DOUBLE PRECISION) END)`, sql)
}

func TestNumericFunctionRefusals(t *testing.T) {
	d := named{name: DialectPostgres}
	_, _, err := Power(Col("a"), -1).ToSQL(d, 1)
	require.ErrorContains(t, err, "exponent -1 is negative")
	for _, expr := range []Expression{Sin(nil), Sqrt(nil), Power(nil, 2), Abs(nil)} {
		_, _, err := expr.ToSQL(d, 1)
		require.ErrorIs(t, err, errNilCondition)
	}
}
