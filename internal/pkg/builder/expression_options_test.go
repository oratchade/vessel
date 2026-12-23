//go:build test

package builder_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// Every clause of a SELECT can carry arguments, and the placeholders run in
// statement order: select list, WHERE, GROUP BY, HAVING, ORDER BY, LIMIT.
func TestSelectClausesNumberInStatementOrder(t *testing.T) {
	qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	limit := 10
	query, args, err := qb.Select(
		"orders",
		[]cdt.Expression{cdt.As(cdt.Compare(cdt.Col("total"), "*", cdt.Param(1.2)), "gross")},
		nil,
		&options.QueryOptions{
			GroupBy:         []cdt.Expression{cdt.Compare(cdt.Col("total"), ">", cdt.Param(100))},
			HavingCondition: cdt.NewExpr().ColumnRaw("COUNT(*)").Op(">").Value(2),
			OrderBy: []options.OrderBy{
				{Expr: cdt.Compare(cdt.Col("total"), "-", cdt.Param(5)), Direction: "DESC"},
				{Expr: cdt.Col("id")},
			},
			Limit: &limit,
		},
		cdt.NewExpr().Column("status").Op("=").Value("paid"),
	)
	require.NoError(t, err)
	assert.Equal(t,
		`SELECT "total" * $1 AS "gross" FROM "orders" WHERE "status" = $2 GROUP BY "total" > $3 `+
			`HAVING COUNT(*) > $4 ORDER BY "total" - $5 DESC, "id" ASC LIMIT $6;`,
		query)
	assert.Equal(t, []any{1.2, "paid", 100, 2, 5, 10}, args)
}

func TestOptionClausesRefuseSQLInNames(t *testing.T) {
	qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	for name, opts := range map[string]*options.QueryOptions{
		"order by":  {OrderBy: []options.OrderBy{{Expr: cdt.Col("LOWER(name)")}}},
		"group by":  {GroupBy: []cdt.Expression{cdt.Col("name, (SELECT 1)")}},
		"order nil": {OrderBy: []options.OrderBy{{Direction: "ASC"}}},
		"group nil": {GroupBy: []cdt.Expression{nil}},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := qb.Select("t", cdt.Cols("id"), nil, opts, nil)
			require.Error(t, err)
		})
	}
}

// MySQL's UPDATE ... ORDER BY ... LIMIT tail binds an ORDER BY argument
// before the LIMIT.
func TestMutationOrderByCarriesArguments(t *testing.T) {
	qb := builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{})
	limit := 3
	query, args, err := qb.Update("jobs", map[string]any{"state": "x"}, nil,
		cdt.NewExpr().Column("queue").Op("=").Value("q"),
		&options.QueryOptions{
			OrderBy: []options.OrderBy{{Expr: cdt.Compare(cdt.Col("priority"), "*", cdt.Param(2))}},
			Limit:   &limit,
		})
	require.NoError(t, err)
	assert.Equal(t, "UPDATE `jobs` SET `state` = ? WHERE `queue` = ? ORDER BY `priority` * ? ASC LIMIT ?;", query)
	assert.Equal(t, []any{"x", "q", 2, 3}, args)
}

func TestReturningExpressions(t *testing.T) {
	pg := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	ms := builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})
	idIs := func() cdt.Condition { return cdt.NewExpr().Column("id").Op("=").Value(1) }

	t.Run("postgres renders any expression", func(t *testing.T) {
		query, _, err := pg.Update("t", map[string]any{"a": 1}, nil, idIs(), &options.QueryOptions{
			Returning: []cdt.Expression{cdt.Col("id"), cdt.As(cdt.RawExpr("id::text"), "sid")},
		})
		require.NoError(t, err)
		assert.Contains(t, query, `RETURNING "id", id::text AS "sid"`)
	})
	t.Run("a value bound in RETURNING follows the statement's own", func(t *testing.T) {
		query, args, err := pg.Update("t", map[string]any{"a": "x"}, nil, idIs(), &options.QueryOptions{
			Returning: []cdt.Expression{cdt.Col("id"), cdt.As(cdt.Coalesce(cdt.Col("b"), "none"), "b")},
		})
		require.NoError(t, err)
		assert.Contains(t, query, `SET "a" = $1 WHERE "id" = $2 RETURNING "id", COALESCE("b", $3) AS "b"`)
		assert.Equal(t, []any{"x", 1, "none"}, args)
	})
	t.Run("a bare value keeps its type, as in a select list", func(t *testing.T) {
		query, _, err := pg.Update("t", map[string]any{"a": "x"}, nil, idIs(), &options.QueryOptions{
			Returning: []cdt.Expression{cdt.As(cdt.Param(5), "n"), cdt.As(cdt.Param(true), "ok")},
		})
		require.NoError(t, err)
		assert.Contains(t, query, `RETURNING CAST($3 AS BIGINT) AS "n", CAST($4 AS BOOLEAN) AS "ok"`)
	})
	t.Run("a nil entry is refused", func(t *testing.T) {
		_, _, err := pg.Update("t", map[string]any{"a": 1}, nil, idIs(), &options.QueryOptions{
			Returning: []cdt.Expression{cdt.Col("id"), nil},
		})
		require.Error(t, err)
	})
	t.Run("mssql prefixes columns in OUTPUT", func(t *testing.T) {
		query, _, err := ms.Delete("t", nil, idIs(), &options.QueryOptions{Returning: cdt.Cols("id", "*")})
		require.NoError(t, err)
		assert.Contains(t, query, "OUTPUT deleted.[id], deleted.*")
	})
	t.Run("mssql refuses other expressions in OUTPUT", func(t *testing.T) {
		_, _, err := ms.Insert("t", map[string]any{"a": 1}, &options.QueryOptions{
			Returning: []cdt.Expression{cdt.RawExpr("1")},
		})
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		assert.Contains(t, err.Error(), "mssql OUTPUT entry 0")
	})
}

func TestWrappedDialectKeepsMutationSyntax(t *testing.T) {
	type wrapped struct{ sqldialect.MSSQLDialect }
	qb := builder.NewMSSQLQueryBuilder(wrapped{})
	query, args, err := qb.Update("jobs", map[string]any{"n": cdt.Param(7)}, nil,
		cdt.Compare(cdt.Col("id"), "=", 3), &options.QueryOptions{Returning: cdt.Cols("id")})
	require.NoError(t, err)
	assert.Equal(t, "UPDATE [jobs] SET [n] = @p1 OUTPUT inserted.[id] WHERE [id] = @p2;", query)
	assert.Equal(t, []any{7, 3}, args)
}

func TestMSSQLRefusesJSONSubqueriesInGrouping(t *testing.T) {
	qb := builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})
	for _, doc := range []cdt.Expression{cdt.Col("doc"), cdt.JSON(map[string]int{"n": 1})} {
		key := cdt.Lower(cdt.JSONText(doc, "n"))
		_, _, err := qb.Select("events", []cdt.Expression{key}, nil,
			&options.QueryOptions{GroupBy: []cdt.Expression{key}}, nil)
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		for _, agg := range []cdt.Expression{
			cdt.Max(key), cdt.StringAgg(key, ","),
			cdt.CountIf(cdt.Compare(key, "=", "a")),
		} {
			_, _, err := qb.Select("events", []cdt.Expression{agg}, nil, nil, nil)
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		}
	}
}
