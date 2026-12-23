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

func TestLockSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT "id" FROM "jobs" WHERE "status" = $1 ORDER BY "id" ASC LIMIT $2 FOR UPDATE SKIP LOCKED;`,
		mysql:    "SELECT `id` FROM `jobs` WHERE `status` = ? ORDER BY `id` ASC LIMIT ? FOR UPDATE SKIP LOCKED;",
		sqlite:   "SELECT `id` FROM `jobs` WHERE `status` = ? ORDER BY `id` ASC LIMIT ?;",
		mssql: "SELECT [id] FROM (SELECT * FROM [jobs] WITH (XLOCK, ROWLOCK, READPAST) " +
			"WHERE BINARY_CHECKSUM(*) IS NOT NULL) AS [jobs] WHERE [status] = @p1 " +
			"ORDER BY [id] ASC OFFSET 0 ROWS FETCH NEXT @p2 ROWS ONLY;",
	}, []any{"queued", 1}, func(db *v1.FluentDB) querier {
		return db.Select("jobs", "id").Where(eq("status", "queued")).OrderByAsc("id").Limit(1).ForUpdate().SkipLocked()
	})
	expectSQL(t, rendering{
		postgres: `SELECT "j"."id" FROM "jobs" AS "j" LEFT JOIN "owners" AS "o" ON "o"."id" = "j"."owner" FOR SHARE OF "j" NOWAIT;`,
		mysql:    "SELECT `j`.`id` FROM `jobs` AS `j` LEFT JOIN `owners` AS `o` ON `o`.`id` = `j`.`owner` FOR SHARE OF `j` NOWAIT;",
		sqlite:   "SELECT `j`.`id` FROM `jobs` AS `j` LEFT JOIN `owners` AS `o` ON `o`.`id` = `j`.`owner`;",
		mssql: "SELECT [j].[id] FROM (SELECT * FROM [jobs] WITH (REPEATABLEREAD, ROWLOCK, NOWAIT) " +
			"WHERE BINARY_CHECKSUM(*) IS NOT NULL) AS [j] LEFT JOIN [owners] AS [o] ON [o].[id] = [j].[owner];",
	}, nil, func(db *v1.FluentDB) querier {
		return db.Select("jobs", "j.id").As("j").LeftJoinOn("owners", "o", eq("o.id", cdt.Col("j.owner"))).ForShare().NoWait()
	})
	// Naming the optional side is refused where PostgreSQL would.
	expectSQL(t, rendering{
		mysql:  "SELECT `j`.`id` FROM `jobs` AS `j` LEFT JOIN `owners` AS `o` ON `o`.`id` = `j`.`owner` FOR UPDATE OF `o`, `j`;",
		sqlite: "SELECT `j`.`id` FROM `jobs` AS `j` LEFT JOIN `owners` AS `o` ON `o`.`id` = `j`.`owner`;",
		mssql: "SELECT [j].[id] FROM (SELECT * FROM [jobs] WITH (XLOCK, ROWLOCK) WHERE BINARY_CHECKSUM(*) IS NOT NULL) " +
			"AS [j] LEFT JOIN (SELECT * FROM [owners] WITH (XLOCK, ROWLOCK) WHERE BINARY_CHECKSUM(*) IS NOT NULL) " +
			"AS [o] ON [o].[id] = [j].[owner];",
	}, nil, func(db *v1.FluentDB) querier {
		return db.Select("jobs", "j.id").As("j").
			LeftJoinOn("owners", "o", eq("o.id", cdt.Col("j.owner"))).ForUpdate("O", "j")
	})
}

// PostgreSQL computes a locking IN list once, whatever the plan, and the lock
// of an inner query stays with it.
func TestNestedLockSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `UPDATE "jobs" SET "n" = $1 WHERE "id" IN (WITH "vessel_rows" AS MATERIALIZED ` +
			`(SELECT "id" FROM "jobs" ORDER BY "id" ASC LIMIT $2 FOR UPDATE) SELECT * FROM "vessel_rows");`,
		mysql: "UPDATE `jobs` INNER JOIN (SELECT 1) AS `vessel_rows` SET `jobs`.`n` = ? WHERE `id` IN " +
			"(SELECT /*+ NO_MERGE(`vessel_rows`) */ * FROM (SELECT `id` FROM `jobs` ORDER BY `id` ASC LIMIT ? FOR UPDATE) " +
			"AS `vessel_rows`);",
		sqlite: "UPDATE `jobs` SET `n` = ? FROM (SELECT 1) AS `vessel_rows` WHERE `id` IN " +
			"(SELECT `id` FROM `jobs` ORDER BY `id` ASC LIMIT ?);",
		mssql: "UPDATE [jobs] SET [n] = @p1 WHERE [id] IN (SELECT [id] FROM (SELECT * FROM [jobs] WITH (XLOCK, ROWLOCK) " +
			"WHERE BINARY_CHECKSUM(*) IS NOT NULL) AS [jobs] ORDER BY [id] ASC OFFSET 0 ROWS FETCH NEXT @p2 ROWS ONLY);",
	}, []any{1, 2}, func(db *v1.FluentDB) querier {
		return db.Update("jobs").Set("n", 1).
			Where(cdt.In("id", db.Select("jobs", "id").OrderByAsc("id").Limit(2).ForUpdate().Subquery()))
	})
	expectSQL(t, rendering{
		postgres: `SELECT "id" FROM "jobs" WHERE EXISTS (SELECT 1 FROM "jobs" AS "o") FOR UPDATE;`,
		mysql:    "SELECT `id` FROM `jobs` WHERE EXISTS (SELECT 1 FROM `jobs` AS `o`) FOR UPDATE;",
		sqlite:   "SELECT `id` FROM `jobs` WHERE EXISTS (SELECT 1 FROM `jobs` AS `o`);",
		mssql: "SELECT [id] FROM (SELECT * FROM [jobs] WITH (XLOCK, ROWLOCK) WHERE BINARY_CHECKSUM(*) IS NOT NULL) " +
			"AS [jobs] WHERE EXISTS (SELECT 1 FROM [jobs] AS [o]);",
	}, nil, func(db *v1.FluentDB) querier {
		return db.Select("jobs", "id").ForUpdate().
			Where(cdt.Exists(db.Select("jobs").As("o").ColumnRaw("1").Subquery()))
	})
}

// What one database would refuse, or run without locking a row, is refused.
func TestLockRefused(t *testing.T) {
	for _, database := range []string{"postgres", "mysql", "sqlite", "mssql"} {
		db := rendererFor(database)
		jobs := func() *v1.SelectBuilder { return db.Select("jobs", "id").ForUpdate() }
		inner := db.Select("jobs", "id").Subquery()
		for name, q := range map[string]querier{
			"group by":           jobs().GroupBy("id"),
			"having":             jobs().Having(eq("id", 1)),
			"aggregate":          jobs().ColumnExpr(cdt.Sum(cdt.Col("n")), "n"),
			"count if":           jobs().ColumnExpr(cdt.CountIf(eq("n", 1)), "n"),
			"window":             jobs().ColumnExpr(cdt.Over(cdt.RowNumber(), cdt.NewWindow().OrderBy(cdt.Col("id"), "ASC")), "n"),
			"window order":       jobs().OrderByExpr(cdt.Over(cdt.RowNumber(), cdt.NewWindow().OrderBy(cdt.Col("id"), "ASC")), "ASC"),
			"with name":          db.Select("a").With("a", inner).ForUpdate(),
			"with name, joined":  jobs().With("a", inner).InnerJoinOn("a", "x", eq("x.id", cdt.Col("jobs.id"))).ForUpdate("x"),
			"with name, nested":  db.Select("a").With("a", inner).Where(cdt.Exists(db.Select("a").ForShare().Subquery())),
			"with name, by with": db.Select("b").With("a", inner).With("b", db.Select("a").ForUpdate().Subquery()),
			"recursive step": db.Select("a").WithRecursive(v1.Recursive("a", []string{"id"}, inner,
				db.Select("jobs", "id").ForUpdate().Subquery())),
		} {
			_, _, err := q.Query()
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, "%s on %s", name, database)
		}
		_, _, err := jobs().CountQuery()
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)

		for name, q := range map[string]querier{
			"no mode":              db.Select("jobs").SkipLocked(),
			"skip and wait":        jobs().SkipLocked().NoWait(),
			"unknown table":        jobs().ForUpdate("owners"),
			"table, not its alias": db.Select("jobs").As("j").ForUpdate("jobs"),
		} {
			_, _, err := q.Query()
			assert.Error(t, err, "%s on %s", name, database)
		}

		// A WITH query may lock the real table that has its name, where the
		// database lets it read that table at all, and an aggregate or lock in
		// another query is that query's own.
		_, _, err = db.Select("jobs").With("jobs", jobs().Subquery()).ColumnExpr(cdt.Count(cdt.Col("*")), "n").Query()
		if database == "postgres" || database == "mysql" {
			require.NoError(t, err, database)
		} else {
			require.ErrorContains(t, err, "a table named like itself", database)
		}
		_, _, err = jobs().Where(cdt.In("id", db.Select("jobs").ColumnExpr(cdt.Max(cdt.Col("id")), "").Subquery())).Query()
		require.NoError(t, err, database)
	}

	raw := sqlOnly{builder: rendererBuilder("postgres")}
	_, _, err := raw.DeleteQuery("jobs", nil, nil, &options.QueryOptions{Lock: &options.Lock{Mode: options.LockUpdate}})
	require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)

	// A query in FROM does not see the tables beside it, so it is no copy.
	mysql := rendererFor("mysql")
	next := mysql.Select("jobs", "id").Where(eq("status", "new")).Limit(1).ForUpdate().Subquery()
	_, _, err = mysql.Delete().From("jobs").Where(cdt.In("id", mysql.SelectFrom(next, "n").Subquery())).Query()
	require.NoError(t, err)

	// MySQL would read a copy of the table here, and lock none of its rows.
	_, _, err = mysql.Delete().From("jobs").Where(cdt.Exists(mysql.Select("jobs").As("o").
		Where(eq("o.next", cdt.Col("jobs.id"))).ForUpdate().Subquery())).Query()
	require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
}
