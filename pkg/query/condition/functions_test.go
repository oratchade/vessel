//go:build test

package condition

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCaseRendersEachBranchInOrder(t *testing.T) {
	expr := Case().
		When(Compare(Col("km"), ">", 100), "long").
		When(Compare(Col("km"), ">", 10), Col("label")).
		Else("short")
	sql, args, err := expr.ToSQL(numbered{}, 3)
	require.NoError(t, err)
	assert.Equal(t, `CASE WHEN "km" > $3 THEN $4 WHEN "km" > $5 THEN "label" ELSE $6 END`, sql)
	assert.Equal(t, []any{100, "long", 10, "short"}, args)

	sql, args, err = Case().When(IsNull("ended_at"), 1).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `CASE WHEN "ended_at" IS NULL THEN $1 END`, sql)
	assert.Equal(t, []any{1}, args)
}

func TestCaseIsAValue(t *testing.T) {
	base := Case().When(IsNull("a"), 1)
	left := base.When(IsNull("b"), 2)
	right := base.When(IsNull("c"), 3)
	l, _, err := left.ToSQL(numbered{}, 1)
	require.NoError(t, err)
	r, _, err := right.ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Contains(t, l, `"b"`)
	assert.NotContains(t, l, `"c"`)
	assert.Contains(t, r, `"c"`)
}

func TestCaseRefusesMissingParts(t *testing.T) {
	_, _, err := Case().Else(1).ToSQL(numbered{}, 1)
	require.ErrorContains(t, err, "at least one When")
	_, _, err = Case().When(nil, 1).ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, errNilCondition)
	_, _, err = CountIf(nil).ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, errNilCondition)
}

func TestFlagAndCountIfWriteTheirNumbersAsLiterals(t *testing.T) {
	cond := Compare(Col("status"), "=", "in_progress")
	sql, args, err := Flag(cond).ToSQL(numbered{}, 2)
	require.NoError(t, err)
	assert.Equal(t, `CASE WHEN "status" = $2 THEN 1 ELSE 0 END`, sql)
	assert.Equal(t, []any{"in_progress"}, args)

	sql, args, err = CountIf(cond).ToSQL(numbered{}, 1)
	require.NoError(t, err)
	assert.Equal(t, `COUNT(CASE WHEN "status" = $1 THEN 1 END)`, sql)
	assert.Equal(t, []any{"in_progress"}, args)
}

func TestCoalesce(t *testing.T) {
	sql, args, err := Coalesce(Col("employee_id"), "e1").ToSQL(numbered{}, 4)
	require.NoError(t, err)
	assert.Equal(t, `COALESCE("employee_id", $4)`, sql)
	assert.Equal(t, []any{"e1"}, args)

	_, _, err = Coalesce(Col("a")).ToSQL(numbered{}, 1)
	require.True(t, errors.Is(err, errTooFewValues), "got %v", err)
}

func TestGreatestAndLeastSkipNullsOnEveryDialect(t *testing.T) {
	values := []any{Col("a"), Col("b"), 5}
	want := map[string]struct{ greatest, least string }{
		DialectPostgres: {`GREATEST("a", "b", CAST($1 AS BIGINT))`, `LEAST("a", "b", CAST($1 AS BIGINT))`},
		DialectMSSQL:    {`GREATEST("a", "b", $1)`, `LEAST("a", "b", $1)`},
		DialectMySQL: {
			`GREATEST(COALESCE("a", "b", $1), COALESCE("b", $2, "a"), COALESCE($3, "a", "b"))`,
			`LEAST(COALESCE("a", "b", $1), COALESCE("b", $2, "a"), COALESCE($3, "a", "b"))`,
		},
		DialectSQLite: {
			`max(COALESCE("a", "b", $1), COALESCE("b", $2, "a"), COALESCE($3, "a", "b"))`,
			`min(COALESCE("a", "b", $1), COALESCE("b", $2, "a"), COALESCE($3, "a", "b"))`,
		},
	}
	for dialect, w := range want {
		d := named{name: dialect}
		sql, args, err := Greatest(values...).ToSQL(d, 1)
		require.NoError(t, err)
		assert.Equal(t, w.greatest, sql, dialect)
		sql, _, err = Least(values...).ToSQL(d, 1)
		require.NoError(t, err)
		assert.Equal(t, w.least, sql, dialect)
		// Each placeholder is bound once per appearance.
		assert.Len(t, args, map[bool]int{true: 3, false: 1}[dialect == DialectMySQL || dialect == DialectSQLite], dialect)
	}
	for _, dialect := range []string{DialectPostgres, DialectMySQL, DialectSQLite} {
		_, _, err := Greatest(Col("a")).ToSQL(named{name: dialect}, 1)
		require.True(t, errors.Is(err, errTooFewValues), "%s: got %v", dialect, err)
	}
}

func TestLowerAndUpperUseVesselsFunctionsOnSQLite(t *testing.T) {
	for dialect, want := range map[string][2]string{
		DialectPostgres: {`LOWER("name")`, `UPPER($1)`},
		DialectMySQL:    {`LOWER("name")`, `UPPER($1)`},
		DialectMSSQL:    {`LOWER("name")`, `UPPER($1)`},
		DialectSQLite:   {`vessel_lower("name")`, `vessel_upper($1)`},
	} {
		sql, _, err := Lower(Col("name")).ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want[0], sql, dialect)
		sql, args, err := Upper(Param("é")).ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want[1], sql, dialect)
		assert.Equal(t, []any{"é"}, args)
	}
	_, _, err := Lower(nil).ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, errNilCondition)
}

func TestConcatPropagatesNullOnEveryDialect(t *testing.T) {
	for dialect, want := range map[string]string{
		DialectPostgres: `("first" || $2 || "last")`,
		DialectSQLite:   `("first" || $2 || "last")`,
		DialectMySQL:    `CONCAT("first", $2, "last")`,
		DialectMSSQL:    `(CAST("first" AS NVARCHAR(MAX)) + CAST($2 AS NVARCHAR(MAX)) + CAST("last" AS NVARCHAR(MAX)))`,
	} {
		sql, args, err := Concat(Col("first"), " ", Col("last")).ToSQL(named{name: dialect}, 2)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
		assert.Equal(t, []any{" "}, args)
	}
	_, _, err := Concat("a").ToSQL(numbered{}, 1)
	require.True(t, errors.Is(err, errTooFewValues), "got %v", err)
}

func TestFunctionsRefuseUnknownDialects(t *testing.T) {
	for _, expr := range []Expression{
		Greatest(1, 2), Least(1, 2), Concat("a", "b"),
		StringAgg(Col("name"), ","), JSON(true), Lower(Col("name")), Upper(Col("name")),
	} {
		_, _, err := expr.ToSQL(named{name: "other"}, 1)
		assert.ErrorIs(t, err, ErrUnsupportedFeature, "%T", expr)
	}
}

func TestExplicitParamStaysBound(t *testing.T) {
	value := RawExpr("label")
	for _, expr := range []Expression{Coalesce(Param(value), "other"), Min(Param(value))} {
		sql, args, err := expr.ToSQL(named{name: DialectPostgres}, 1)
		require.NoError(t, err)
		assert.NotContains(t, sql, "label")
		require.NotEmpty(t, args)
		assert.Equal(t, value, args[0])
	}
}

func TestCollateQuotesItsName(t *testing.T) {
	pg := named{name: DialectPostgres}
	sql, args, err := Collate(Param("x"), `a"b`).ToSQL(pg, 2)
	require.NoError(t, err)
	assert.Equal(t, `(($2) COLLATE "a""b")`, sql)
	assert.Equal(t, []any{"x"}, args)

	for _, name := range []string{"", "a\x00b"} {
		_, _, err = Collate(Col("a"), name).ToSQL(pg, 1)
		require.ErrorContains(t, err, "collation")
	}
	_, _, err = Collate(nil, "C").ToSQL(pg, 1)
	require.ErrorIs(t, err, errNilCondition)

	// MSSQL takes the name bare, so only what a name is made of gets through.
	ms := named{name: DialectMSSQL}
	sql, _, err = Collate(Col("a"), "Latin1_General_BIN2").ToSQL(ms, 1)
	require.NoError(t, err)
	assert.Equal(t, `(("a") COLLATE Latin1_General_BIN2)`, sql)
	_, _, err = Collate(Col("a"), "x) OR (1=1").ToSQL(ms, 1)
	require.ErrorContains(t, err, "not an MSSQL name")
	_, _, err = Collate(Col("a"), "C").ToSQL(numbered{}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
}
