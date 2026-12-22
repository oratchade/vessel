//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// The arguments of a joined query come between those of the main one and those
// of the join's ON. MSSQL refuses an ORDER BY that limits nothing.
func TestDerivedTableSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT "d"."id" FROM (SELECT "id" FROM "a" WHERE "x" = $1 ORDER BY "id" ASC) AS "d" ` +
			`LEFT JOIN (SELECT "id" FROM "b" WHERE "y" = $2) AS "e" ON ("e"."id" = "d"."id") AND ("e"."id" > $3) ` +
			`WHERE "d"."id" < $4;`,
		mysql: "SELECT `d`.`id` FROM (SELECT `id` FROM `a` WHERE `x` = ? ORDER BY `id` ASC) AS `d` " +
			"LEFT JOIN (SELECT `id` FROM `b` WHERE `y` = ?) AS `e` ON (`e`.`id` = `d`.`id`) AND (`e`.`id` > ?) " +
			"WHERE `d`.`id` < ?;",
		sqlite: "SELECT `d`.`id` FROM (SELECT `id` FROM `a` WHERE `x` = ? ORDER BY `id` ASC) AS `d` " +
			"LEFT JOIN (SELECT `id` FROM `b` WHERE `y` = ?) AS `e` ON (`e`.`id` = `d`.`id`) AND (`e`.`id` > ?) " +
			"WHERE `d`.`id` < ?;",
		mssql: `SELECT [d].[id] FROM (SELECT [id] FROM [a] WHERE [x] = @p1) AS [d] ` +
			`LEFT JOIN (SELECT [id] FROM [b] WHERE [y] = @p2) AS [e] ON ([e].[id] = [d].[id]) AND ([e].[id] > @p3) ` +
			`WHERE [d].[id] < @p4;`,
	}, []any{1, 2, 3, 4}, func(db *v1.FluentDB) querier {
		return db.SelectFrom(db.Select("a", "id").Where(eq("x", 1)).OrderByAsc("id").Subquery(), "d", "d.id").
			LeftJoinSubquery(db.Select("b", "id").Where(eq("y", 2)).Subquery(), "e", cdt.NewAnd().Conditions(
				eq("e.id", cdt.Col("d.id")), cdt.Compare(cdt.Col("e.id"), ">", 3))).
			Where(cdt.Compare(cdt.Col("d.id"), "<", 4))
	})
}

func TestDerivedTableRefusals(t *testing.T) {
	db := rendererFor("postgres")
	q := db.Select("a", "id").Subquery()
	on := eq("a.id", cdt.Col("t.id"))
	for name, query := range map[string]querier{
		"no query":            db.SelectFrom(nil, "d"),
		"no alias":            db.SelectFrom(q, ""),
		"join without query":  db.Select("t").JoinSubquery(nil, "d", on),
		"join without alias":  db.Select("t").JoinSubquery(q, "", on),
		"join without on":     db.Select("t").JoinSubquery(q, "d", nil),
		"a table and a query": db.Select("t").Join(cdt.Join{Table: "a", Query: q, On: on}),
		"neither":             db.Select("t").Join(cdt.Join{Alias: "a", On: on}),
	} {
		_, _, err := query.Query()
		assert.Error(t, err, name)
	}
	for name, query := range map[string]querier{
		"lock on the query":        db.SelectFrom(q, "d").ForUpdate(),
		"lock on the joined query": db.Select("t").JoinSubquery(q, "d", on).ForUpdate("d"),
	} {
		_, _, err := query.Query()
		assert.ErrorIs(t, err, cdt.ErrUnsupportedFeature, name)
	}
	_, _, err := rendererBuilder("postgres").Delete("t", nil, on, &options.QueryOptions{From: q})
	require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
}
