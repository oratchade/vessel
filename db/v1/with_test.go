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

// The values of a WITH come before the statement's own.
func TestWithSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `WITH "a" AS (SELECT * FROM "t" WHERE "x" = $1), "b" AS (SELECT * FROM "a" WHERE "y" = $2) ` +
			`SELECT COALESCE("z", $3) AS "z" FROM "b" WHERE "w" = $4;`,
		sqlite: "WITH `a` AS (SELECT * FROM `t` WHERE `x` = ?), `b` AS (SELECT * FROM `a` WHERE `y` = ?) " +
			"SELECT COALESCE(`z`, ?) AS `z` FROM `b` WHERE `w` = ?;",
		mysql: "WITH `a` AS (SELECT * FROM `t` WHERE `x` = ?), `b` AS (SELECT * FROM `a` WHERE `y` = ?) " +
			"SELECT COALESCE(`z`, ?) AS `z` FROM `b` WHERE `w` = ?;",
		mssql: "WITH [a] AS (SELECT * FROM [t] WHERE [x] = @p1), [b] AS (SELECT * FROM [a] WHERE [y] = @p2) " +
			"SELECT COALESCE([z], @p3) AS [z] FROM [b] WHERE [w] = @p4;",
	}, []any{1, 2, "none", 4}, func(db *v1.FluentDB) querier {
		return db.Select("b").With("a", db.Select("t").Where(eq("x", 1)).Subquery()).
			With("b", db.Select("a").Where(eq("y", 2)).Subquery()).
			ColumnExpr(cdt.Coalesce(cdt.Col("z"), "none"), "z").Where(eq("w", 4))
	})
}

// A grouping key that repeats a selected value finds its placeholder behind
// those of the WITH.
func TestWithBeforeAGroupedValue(t *testing.T) {
	db := rendererFor("postgres")
	z := cdt.Coalesce(cdt.Col("z"), "none")
	sql, args, err := db.Select("a").With("a", db.Select("t").Where(eq("x", 1)).Subquery()).
		ColumnExpr(z, "z").GroupByExpr(z).Query()
	require.NoError(t, err)
	assert.Equal(t, `WITH "a" AS (SELECT * FROM "t" WHERE "x" = $1) SELECT COALESCE("z", $2) AS "z" FROM "a" `+
		`GROUP BY COALESCE("z", $2);`, sql)
	assert.Equal(t, []any{1, "none"}, args)
}

func TestWithRecursiveSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `WITH RECURSIVE "up" ("id") AS (SELECT * FROM (SELECT "id" FROM "t" WHERE "id" = $1 ORDER BY "id" ASC LIMIT $2) ` +
			`AS "vessel_rows" UNION ALL SELECT "t"."parent_id" FROM "t" INNER JOIN "up" ON "up"."id" = "t"."id" ` +
			`WHERE "t"."id" > $3) SELECT * FROM "up" WHERE "id" <> $4;`,
		mysql: "WITH RECURSIVE `up` (`id`) AS (SELECT * FROM (SELECT `id` FROM `t` WHERE `id` = ? ORDER BY `id` ASC LIMIT ?) " +
			"AS `vessel_rows` UNION ALL SELECT `t`.`parent_id` FROM `t` INNER JOIN `up` ON `up`.`id` = `t`.`id` " +
			"WHERE `t`.`id` > ?) SELECT * FROM `up` WHERE `id` <> ?;",
		sqlite: "WITH RECURSIVE `up` (`id`) AS (SELECT * FROM (SELECT `id` FROM `t` WHERE `id` = ? ORDER BY `id` ASC LIMIT ?) " +
			"AS `vessel_rows` UNION ALL SELECT `t`.`parent_id` FROM `t` INNER JOIN `up` ON `up`.`id` = `t`.`id` " +
			"WHERE `t`.`id` > ?) SELECT * FROM `up` WHERE `id` <> ?;",
		mssql: "WITH [up] ([id]) AS (SELECT * FROM (SELECT [id] FROM [t] WHERE [id] = @p1 ORDER BY [id] ASC " +
			"OFFSET 0 ROWS FETCH NEXT @p2 ROWS ONLY) AS [vessel_rows] UNION ALL SELECT [t].[parent_id] FROM [t] " +
			"INNER JOIN [up] ON [up].[id] = [t].[id] WHERE [t].[id] > @p3) SELECT * FROM [up] WHERE [id] <> @p4 " +
			"OPTION (MAXRECURSION 1000);",
	}, []any{4, 1, 0, 9}, func(db *v1.FluentDB) querier {
		return db.Select("up").Where(cdt.Compare(cdt.Col("id"), "<>", 9)).WithRecursive(v1.Recursive("up", []string{"id"},
			db.Select("t", "id").Where(eq("id", 4)).OrderByAsc("id").Limit(1).Subquery(),
			db.Select("t", "t.parent_id").InnerJoinOn("up", "", eq("up.id", cdt.Col("t.id"))).
				Where(cdt.Compare(cdt.Col("t.id"), ">", 0)).Subquery()))
	})
}

func TestWithErrors(t *testing.T) {
	db := rendererFor("postgres")
	q := db.Select("t", "id").Subquery()
	limited := db.Select("t", "id").Limit(1).Subquery()
	for name, build := range map[string]*v1.SelectBuilder{
		"no name":            db.Select("a").With("", q),
		"no query":           db.Select("a").With("a", nil),
		"no anchor":          db.Select("a").WithRecursive(v1.Recursive("a", []string{"id"}, nil, q)),
		"no columns":         db.Select("a").WithRecursive(v1.Recursive("a", nil, q, q)),
		"limit in the step":  db.Select("a").WithRecursive(v1.Recursive("a", []string{"id"}, q, limited)),
		"broken inner query": db.Select("a").With("a", db.Select("").Subquery()),
	} {
		_, _, err := build.Query()
		assert.Error(t, err, name)
	}

	with := &options.QueryOptions{With: []options.CTE{{Name: "a", Query: q}}}
	raw := sqlOnly{builder: rendererBuilder("postgres")}
	for name, render := range map[string]func() (string, []any, error){
		"insert": func() (string, []any, error) { return raw.InsertQuery("t", map[string]any{"id": 1}, with) },
		"update": func() (string, []any, error) { return raw.UpdateQuery("t", map[string]any{"id": 1}, nil, nil, with) },
		"delete": func() (string, []any, error) { return raw.DeleteQuery("t", nil, nil, with) },
	} {
		_, _, err := render()
		assert.ErrorIs(t, err, cdt.ErrUnsupportedFeature, name)
	}
}
