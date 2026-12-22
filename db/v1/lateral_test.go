//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func TestLateralJoinSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT "a"."id" FROM "a" LEFT JOIN LATERAL (SELECT "id" FROM "b" WHERE "b"."a" = "a"."id") AS "l" ` +
			`ON TRUE INNER JOIN LATERAL (SELECT "id" FROM "c" WHERE "n" = $1) AS "m" ON TRUE WHERE "a"."id" = $2;`,
		mysql: "SELECT `a`.`id` FROM `a` LEFT JOIN LATERAL (SELECT `id` FROM `b` WHERE `b`.`a` = `a`.`id`) AS `l` " +
			"ON TRUE INNER JOIN LATERAL (SELECT `id` FROM `c` WHERE `n` = ?) AS `m` ON TRUE WHERE `a`.`id` = ?;",
		mssql: `SELECT [a].[id] FROM [a] OUTER APPLY (SELECT [id] FROM [b] WHERE [b].[a] = [a].[id]) AS [l] ` +
			`CROSS APPLY (SELECT [id] FROM [c] WHERE [n] = @p1) AS [m] WHERE [a].[id] = @p2;`,
	}, []any{1, 2}, func(db *v1.FluentDB) querier {
		return db.Select("a", "a.id").
			LeftJoinLateral(db.Select("b", "id").Where(eq("b.a", cdt.Col("a.id"))).Subquery(), "l").
			JoinLateral(db.Select("c", "id").Where(eq("n", 1)).Subquery(), "m").Where(eq("a.id", 2))
	})
}

func TestLateralJoinRefusals(t *testing.T) {
	db := rendererFor("postgres")
	q := db.Select("b", "id").Subquery()
	for name, join := range map[string]cdt.Join{
		"a table":     {Table: "b", Lateral: true},
		"a condition": {Query: q, Alias: "l", Lateral: true, On: eq("l.id", 1)},
		"right":       {Query: q, Alias: "l", Lateral: true, Type: "RIGHT"},
		"no alias":    {Query: q, Lateral: true},
	} {
		_, _, err := db.Select("a").Join(join).Query()
		assert.Error(t, err, name)
	}
	_, _, err := db.Update("a").Set("n", 1).Join(cdt.Join{Query: q, Alias: "l", Lateral: true}).Where(eq("a.id", 1)).Query()
	require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
}
