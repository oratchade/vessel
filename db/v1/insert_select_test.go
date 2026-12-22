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

// MSSQL takes WITH ahead of INSERT. A bare parameter that is inserted has the
// type of its column, so it is not cast.
func TestInsertFromSelectSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `INSERT INTO "tags" ("member", "tag") WITH "own" AS (SELECT "tag" FROM "tags" WHERE "member" = $1) ` +
			`SELECT $2, "tag" FROM "own" WHERE "tag" > $3 RETURNING "tag";`,
		mysql: "INSERT INTO `tags` (`member`, `tag`) WITH `own` AS (SELECT `tag` FROM `tags` WHERE `member` = ?) " +
			"SELECT ?, `tag` FROM `own` WHERE `tag` > ?;",
		sqlite: "INSERT INTO `tags` (`member`, `tag`) WITH `own` AS (SELECT `tag` FROM `tags` WHERE `member` = ?) " +
			"SELECT ?, `tag` FROM `own` WHERE `tag` > ?;",
		mssql: `WITH [own] AS (SELECT [tag] FROM [tags] WHERE [member] = @p1) INSERT INTO [tags] ([member], [tag]) ` +
			`OUTPUT inserted.[tag] SELECT @p2, [tag] FROM [own] WHERE [tag] > @p3;`,
	}, []any{1, 2, 3}, func(db *v1.FluentDB) querier {
		return db.Insert().Into("tags").Columns("member", "tag").Returning("tag").
			FromSelect(db.Select("own").ColumnExpr(cdt.Param(2), "").Column("tag").
				Where(cdt.Compare(cdt.Col("tag"), ">", 3)).
				With("own", db.Select("tags", "tag").Where(eq("member", 1)).Subquery()).Subquery())
	})
}

// ON CONFLICT would be read as a join's ON on SQLite, and an unqualified column
// of the update as one of the query's on MySQL.
func TestUpsertFromSelectSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `INSERT INTO "tags" ("member", "n") SELECT "id", "n" FROM "members" WHERE "id" = $1 ` +
			`ON CONFLICT ("member") DO UPDATE SET "n" = excluded."n";`,
		mysql: "INSERT INTO `tags` (`member`, `n`) SELECT * FROM (SELECT `id`, `n` FROM `members` WHERE `id` = ?) " +
			"AS `vessel_rows` (`vessel_1`, `vessel_2`) ON DUPLICATE KEY UPDATE `n` = VALUES(`n`);",
		sqlite: "INSERT INTO `tags` (`member`, `n`) SELECT * FROM (SELECT `id`, `n` FROM `members` WHERE `id` = ?) " +
			"AS `vessel_rows` WHERE 1 = 1 ON CONFLICT (`member`) DO UPDATE SET `n` = excluded.`n`;",
	}, []any{1}, func(db *v1.FluentDB) querier {
		return db.Insert().Into("tags").Columns("member", "n").OnConflict("member").DoUpdate().
			FromSelect(db.Select("members", "id", "n").Where(eq("id", 1)).Subquery())
	})
}

func TestInsertFromSelectRefusals(t *testing.T) {
	db := rendererFor("postgres")
	source := db.Select("members", "id").Subquery()
	for name, insert := range map[string]*v1.InsertBuilder{
		"no columns":           db.Insert().Into("tags").FromSelect(source),
		"no query":             db.Insert().Into("tags").Columns("id"),
		"columns with values":  db.Insert().Into("tags").Columns("id").Values(map[string]any{"id": 1}),
		"values too":           db.Insert().Into("tags").Columns("id").FromSelect(source).Set("id", 1),
		"bulk values too":      db.Insert().Into("tags").ValuesBulk([]map[string]any{{"id": 1}}).Columns("id").FromSelect(source),
		"updating an unlisted": db.Insert().Into("tags").Columns("id").FromSelect(source).OnConflict("id").DoUpdate("n"),
	} {
		_, _, err := insert.Query()
		assert.Error(t, err, name)
	}
	for _, database := range []string{"mysql", "sqlite"} {
		db := rendererFor(database)
		_, _, err := db.Insert().Into("tags").Columns("id", "n").FromSelect(source).OnConflict("id").
			DoUpdateSet(map[string]any{"n": db.Select("tags").ColumnExpr(cdt.Max(cdt.Col("n")), "").Subquery()}).Query()
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, database)
	}
}

// Only an INSERT takes its rows from options.Select.
func TestSelectOptionElsewhere(t *testing.T) {
	b := rendererBuilder("postgres")
	opts := &options.QueryOptions{Select: &options.InsertSelect{}}
	_, _, err := b.Select("t", cdt.Cols("id"), nil, opts, nil)
	require.Error(t, err)
	_, _, err = b.Update("t", map[string]any{"a": 1}, nil, eq("id", 1), opts)
	require.Error(t, err)
	_, _, err = b.Delete("t", nil, eq("id", 1), opts)
	require.Error(t, err)
}
