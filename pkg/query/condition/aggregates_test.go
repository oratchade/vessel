//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAggregates(t *testing.T) {
	for want, expr := range map[string]Expression{
		`SUM("km")`:            Sum(Col("km")),
		`MIN("time")`:          Min(Col("time")),
		`MAX("time")`:          Max(Col("time")),
		`COUNT(DISTINCT "id")`: CountDistinct(Col("id")),
	} {
		sql, args, err := expr.ToSQL(numbered{}, 1)
		require.NoError(t, err)
		assert.Equal(t, want, sql)
		assert.Empty(t, args)
	}
	for dialect, want := range map[string]string{
		DialectPostgres: `AVG(CAST("km" AS DOUBLE PRECISION))`,
		DialectMySQL:    `AVG(CAST("km" AS DOUBLE))`,
		DialectMSSQL:    `AVG(CAST("km" AS FLOAT))`,
		DialectSQLite:   `AVG(CAST("km" AS REAL))`,
	} {
		sql, _, err := Avg(Col("km")).ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
	}
	_, _, err := Sum(nil).ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, errNilCondition)
}

func TestStringAggRendersEachDialectsForm(t *testing.T) {
	agg := StringAgg(Compare(Col("role"), "||", "!"), ", ").OrderBy(Compare(Col("rank"), "-", 1), "desc")
	for dialect, want := range map[string]string{
		DialectPostgres: `string_agg(CAST("role" || $3 AS TEXT), ', ' ORDER BY "rank" - $4 DESC NULLS LAST)`,
		DialectMySQL:    `GROUP_CONCAT(CAST("role" || $3 AS CHAR) ORDER BY "rank" - $4 DESC SEPARATOR ', ')`,
		DialectSQLite:   `group_concat(CAST("role" || $3 AS TEXT), ', ' ORDER BY "rank" - $4 DESC)`,
		DialectMSSQL: `STRING_AGG(CAST("role" || $3 AS NVARCHAR(MAX)), N', ') ` +
			`WITHIN GROUP (ORDER BY "rank" - $4 DESC)`,
	} {
		sql, args, err := agg.ToSQL(named{name: dialect}, 3)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
		assert.Equal(t, []any{"!", 1}, args, dialect)
	}
	sql, _, err := StringAgg(Col("role"), "it's").ToSQL(named{name: DialectMSSQL}, 1)
	require.NoError(t, err)
	assert.Equal(t, `STRING_AGG(CAST("role" AS NVARCHAR(MAX)), N'it''s')`, sql)
}

func TestStringAggRefusesUnsafeSeparatorsAndDirections(t *testing.T) {
	for _, sep := range []string{`\`, "a\nb", "\x00"} {
		_, _, err := StringAgg(Col("role"), sep).ToSQL(numbered{}, 1)
		require.ErrorContains(t, err, "backslash or a control character", "%q", sep)
	}
	_, _, err := StringAgg(Col("role"), ",").OrderBy(Col("role"), "sideways").ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorContains(t, err, `"sideways" is not ASC or DESC`)
	_, _, err = StringAgg(nil, ",").ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, errNilCondition)
}
