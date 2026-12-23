//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// A member with an ORDER BY or LIMIT of its own is wrapped, or they would
// belong to the whole union.
func TestUnionSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT * FROM (SELECT "id" FROM "a" WHERE "x" = $1 UNION ALL SELECT * FROM (SELECT "id" FROM "b" ` +
			`WHERE "y" = $2 ORDER BY "id" ASC LIMIT $3) AS "vessel_rows") AS "vessel_union" WHERE "id" > $4 ` +
			`ORDER BY "id" ASC LIMIT $5;`,
		mysql: "SELECT * FROM (SELECT `id` FROM `a` WHERE `x` = ? UNION ALL SELECT * FROM (SELECT `id` FROM `b` " +
			"WHERE `y` = ? ORDER BY `id` ASC LIMIT ?) AS `vessel_rows`) AS `vessel_union` WHERE `id` > ? " +
			"ORDER BY `id` ASC LIMIT ?;",
		sqlite: "SELECT * FROM (SELECT `id` FROM `a` WHERE `x` = ? UNION ALL SELECT * FROM (SELECT `id` FROM `b` " +
			"WHERE `y` = ? ORDER BY `id` ASC LIMIT ?) AS `vessel_rows`) AS `vessel_union` WHERE `id` > ? " +
			"ORDER BY `id` ASC LIMIT ?;",
		mssql: `SELECT * FROM (SELECT [id] FROM [a] WHERE [x] = @p1 UNION ALL SELECT * FROM (SELECT [id] FROM [b] ` +
			`WHERE [y] = @p2 ORDER BY [id] ASC OFFSET 0 ROWS FETCH NEXT @p3 ROWS ONLY) AS [vessel_rows]) ` +
			`AS [vessel_union] WHERE [id] > @p4 ORDER BY [id] ASC OFFSET 0 ROWS FETCH NEXT @p5 ROWS ONLY;`,
	}, []any{1, 2, 3, 4, 5}, func(db *v1.FluentDB) querier {
		return v1.UnionAll(db.Select("a", "id").Where(eq("x", 1)),
			db.Select("b", "id").Where(eq("y", 2)).OrderByAsc("id").Limit(3)).
			Where(cdt.Compare(cdt.Col("id"), ">", 4)).OrderByAsc("id").Limit(5)
	})
}

func TestUnionReportsItsMembersError(t *testing.T) {
	db := rendererFor("postgres")
	_, _, err := v1.Union(db.Select("a"), db.Select("")).Query()
	require.ErrorContains(t, err, "union member 2")
}
