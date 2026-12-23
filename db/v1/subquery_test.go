//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func eq(left string, right any) cdt.Condition { return cdt.Compare(cdt.Col(left), "=", right) }

// The placeholders of a query between the statement's own are numbered in
// place, and MySQL runs a limited IN list in a derived table.
func TestSubquerySQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT "r"."id", (SELECT COUNT(*) FROM "stops" AS "s" WHERE "s"."kind" = $1) AS "n" ` +
			`FROM "routes" AS "r" WHERE ("r"."day" = $2) AND ("r"."id" IN (SELECT "s"."route_id" FROM "stops" AS "s" ` +
			`WHERE "s"."late" = $3 ORDER BY "s"."id" ASC LIMIT $4)) AND ("r"."open" = $5);`,
		mysql: "SELECT `r`.`id`, (SELECT COUNT(*) FROM `stops` AS `s` WHERE `s`.`kind` = ?) AS `n` " +
			"FROM `routes` AS `r` WHERE (`r`.`day` = ?) AND (`r`.`id` IN (SELECT /*+ NO_MERGE(`vessel_rows`) */ * " +
			"FROM (SELECT `s`.`route_id` FROM `stops` AS `s` WHERE `s`.`late` = ? ORDER BY `s`.`id` ASC LIMIT ?) " +
			"AS `vessel_rows`)) AND (`r`.`open` = ?);",
		sqlite: "SELECT `r`.`id`, (SELECT COUNT(*) FROM `stops` AS `s` WHERE `s`.`kind` = ?) AS `n` " +
			"FROM `routes` AS `r` WHERE (`r`.`day` = ?) AND (`r`.`id` IN (SELECT `s`.`route_id` FROM `stops` AS `s` " +
			"WHERE `s`.`late` = ? ORDER BY `s`.`id` ASC LIMIT ?)) AND (`r`.`open` = ?);",
		mssql: "SELECT [r].[id], (SELECT COUNT(*) FROM [stops] AS [s] WHERE [s].[kind] = @p1) AS [n] " +
			"FROM [routes] AS [r] WHERE ([r].[day] = @p2) AND ([r].[id] IN (SELECT [s].[route_id] FROM [stops] AS [s] " +
			"WHERE [s].[late] = @p3 ORDER BY [s].[id] ASC OFFSET 0 ROWS FETCH NEXT @p4 ROWS ONLY)) AND ([r].[open] = @p5);",
	}, []any{"drop", "mon", true, 2, true}, func(db *v1.FluentDB) querier {
		stops := func() *v1.SelectBuilder { return db.Select("stops").As("s") }
		return db.Select("routes", "r.id").As("r").
			ColumnExpr(stops().ColumnRaw("COUNT(*)").Where(eq("s.kind", "drop")).Subquery(), "n").
			Where(cdt.NewAnd().Conditions(
				eq("r.day", "mon"),
				cdt.In("r.id", stops().Column("s.route_id").Where(eq("s.late", true)).OrderByAsc("s.id").Limit(2).Subquery()),
				eq("r.open", true),
			))
	})
}

// EXISTS, and the ORDER BY without a limit that MSSQL refuses in a subquery.
func TestExistsSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `SELECT * FROM "a" WHERE (EXISTS (SELECT 1 FROM "b" WHERE "b"."id" = "a"."id" ORDER BY "b"."id" ASC)) ` +
			`AND (NOT EXISTS (SELECT 1 FROM "b" WHERE "b"."id" = "a"."id" ORDER BY "b"."id" ASC));`,
		mysql: "SELECT * FROM `a` WHERE (EXISTS (SELECT 1 FROM `b` WHERE `b`.`id` = `a`.`id` ORDER BY `b`.`id` ASC)) " +
			"AND (NOT EXISTS (SELECT 1 FROM `b` WHERE `b`.`id` = `a`.`id` ORDER BY `b`.`id` ASC));",
		sqlite: "SELECT * FROM `a` WHERE (EXISTS (SELECT 1 FROM `b` WHERE `b`.`id` = `a`.`id` ORDER BY `b`.`id` ASC)) " +
			"AND (NOT EXISTS (SELECT 1 FROM `b` WHERE `b`.`id` = `a`.`id` ORDER BY `b`.`id` ASC));",
		mssql: "SELECT * FROM [a] WHERE (EXISTS (SELECT 1 FROM [b] WHERE [b].[id] = [a].[id])) " +
			"AND (NOT EXISTS (SELECT 1 FROM [b] WHERE [b].[id] = [a].[id]));",
	}, nil, func(db *v1.FluentDB) querier {
		q := db.Select("b").ColumnRaw("1").Where(eq("b.id", cdt.Col("a.id"))).OrderByAsc("b.id").Subquery()
		return db.Select("a").Where(cdt.NewAnd().Conditions(cdt.Exists(q), cdt.NotExists(q)))
	})
}

// A query on the table being changed: MySQL reads it first, on its own or as a
// copy when the query refers to the changed row.
func TestSubqueryOnTheChangedTableSQL(t *testing.T) {
	expectSQL(t, rendering{
		postgres: `UPDATE "jobs" AS "j" SET "n" = $1 WHERE "j"."id" = (SELECT "o"."id" FROM "jobs" AS "o" WHERE "o"."n" = $2);`,
		mysql: "UPDATE `jobs` AS `j` INNER JOIN (SELECT 1) AS `vessel_rows` SET `j`.`n` = ? WHERE `j`.`id` = " +
			"(SELECT /*+ NO_MERGE(`vessel_rows`) */ * FROM (SELECT `o`.`id` FROM `jobs` AS `o` WHERE `o`.`n` = ?) " +
			"AS `vessel_rows`);",
		sqlite: "UPDATE `jobs` AS `j` SET `n` = ? FROM (SELECT 1) AS `vessel_rows` WHERE `j`.`id` = " +
			"(SELECT `o`.`id` FROM `jobs` AS `o` WHERE `o`.`n` = ?);",
		mssql: "UPDATE [j] SET [n] = @p1 FROM [jobs] AS [j] WHERE [j].[id] = " +
			"(SELECT [o].[id] FROM [jobs] AS [o] WHERE [o].[n] = @p2);",
	}, []any{1, 2}, func(db *v1.FluentDB) querier {
		return db.Update("jobs").As("j").Set("n", 1).
			Where(eq("j.id", db.Select("jobs", "o.id").As("o").Where(eq("o.n", 2)).Subquery()))
	})
	expectSQL(t, rendering{
		postgres: `DELETE FROM "jobs" WHERE EXISTS (SELECT 1 FROM "jobs" AS "o" WHERE "o"."id" = "jobs"."next");`,
		mysql: "DELETE FROM `jobs` WHERE EXISTS (SELECT 1 FROM (SELECT * FROM `jobs` LIMIT 18446744073709551615) " +
			"AS `o` WHERE `o`.`id` = `jobs`.`next`) ORDER BY RAND() LIMIT 18446744073709551615;",
		sqlite: "DELETE FROM `jobs` WHERE EXISTS (SELECT 1 FROM `jobs` AS `o` WHERE `o`.`id` = `jobs`.`next`);",
		mssql:  "DELETE FROM [jobs] WHERE EXISTS (SELECT 1 FROM [jobs] AS [o] WHERE [o].[id] = [jobs].[next]);",
	}, nil, func(db *v1.FluentDB) querier {
		return db.Delete().From("jobs").Where(cdt.Exists(db.Select("jobs").As("o").ColumnRaw("1").
			Where(eq("o.id", cdt.Col("jobs.next"))).Subquery()))
	})
}

// MySQL reads a copy of the changed table where a name without a qualifier may
// belong to a query around it, so also in a lateral join but not in FROM.
func TestUnqualifiedNameInANestedQueryOnMySQL(t *testing.T) {
	const table, aCopy = "FROM `jobs` AS `o`", "FROM (SELECT * FROM `jobs` LIMIT 18446744073709551615) AS `o`"
	db := rendererFor("mysql")
	open := db.Select("jobs", "o.id").As("o").Where(eq("grp", 1)).Subquery()
	for name, tc := range map[string]struct {
		query cdt.Query
		want  string
	}{
		"one level":          {open, table},
		"two levels":         {db.Select("groups").Where(cdt.Exists(open)).Subquery(), aCopy},
		"from":               {db.SelectFrom(open, "x").Subquery(), table},
		"from in two levels": {db.Select("groups").Where(cdt.Exists(db.SelectFrom(open, "x").Subquery())).Subquery(), aCopy},
		"with":               {db.Select("x").With("x", open).Subquery(), table},
		"with in two levels": {db.Select("groups").Where(cdt.Exists(db.Select("x").With("x", open).Subquery())).Subquery(), aCopy},
		"lateral":            {db.Select("groups", "x.id").JoinLateral(open, "x").Subquery(), aCopy},
	} {
		sql, _, err := db.Update("jobs").Set("n", 1).Where(cdt.Exists(tc.query)).Query()
		require.NoError(t, err)
		assert.Contains(t, sql, tc.want, name)
	}

	// Where a copy is of no use, the error says how to be clear.
	next := func(column string) cdt.Query {
		return db.Select("groups", "id").Where(cdt.In("id",
			db.Select("jobs", "o.id").As("o").Where(eq(column, 1)).ForUpdate().Subquery())).Subquery()
	}
	_, _, err := db.Delete().From("jobs").Where(cdt.In("id", next("grp"))).Query()
	require.ErrorContains(t, err, "qualify its columns")
	_, _, err = db.Delete().From("jobs").Where(cdt.In("id", next("o.grp"))).Query()
	require.NoError(t, err)
	_, _, err = db.Insert().Into("jobs").Values(map[string]any{"id": 1}).OnConflict("id").
		DoUpdateSet(map[string]any{"n": db.Select("groups").ColumnExpr(cdt.Max(cdt.Col("n")), "").
			Where(cdt.In("id", open)).Subquery()}).Query()
	require.ErrorContains(t, err, "qualify its columns")
}

// A subquery on the changed table that MySQL or SQLite could only run on rows
// already changed is refused, never run with another result.
func TestSubqueryOnTheChangedTableRefused(t *testing.T) {
	total := func(db *v1.FluentDB, cond cdt.Condition) cdt.Query {
		return db.Select("jobs").As("o").ColumnExpr(cdt.Sum(cdt.Col("o.n")), "").Where(cond).Subquery()
	}
	rows := []map[string]any{{"id": 1, "n": 1}, {"id": 2, "n": 2}}
	ofRow := eq("o.grp", cdt.Col("jobs.grp"))
	for _, tc := range []struct {
		name    string
		refused map[string]bool
		build   func(db *v1.FluentDB) querier
	}{
		{"limited update", map[string]bool{"mysql": true}, func(db *v1.FluentDB) querier {
			return db.Update("jobs").Set("n", total(db, nil)).OrderByAsc("id").Limit(1)
		}},
		{"joined delete", map[string]bool{"mysql": true}, func(db *v1.FluentDB) querier {
			return db.Delete().From("jobs").
				Join(cdt.Join{Table: "g", Conditions: cdt.JoinCdts{{Left: "grp", Right: "id"}}}).
				Where(cdt.Compare(total(db, nil), ">", 1))
		}},
		{"bulk insert", map[string]bool{"mysql": true}, func(db *v1.FluentDB) querier {
			return db.Insert().Into("jobs").ValuesBulk([]map[string]any{{"id": 1, "n": total(db, nil)}, {"id": 2, "n": 1}})
		}},
		{"bulk upsert", map[string]bool{"mysql": true, "sqlite": true}, func(db *v1.FluentDB) querier {
			return db.Insert().Into("jobs").ValuesBulk(rows).OnConflict("id").DoUpdateSet(map[string]any{"n": total(db, nil)})
		}},
		{"correlated upsert", map[string]bool{"mysql": true}, func(db *v1.FluentDB) querier {
			return db.Insert().Into("jobs").Values(rows[0]).OnConflict("id").
				DoUpdateSet(map[string]any{"a": 1, "n": total(db, ofRow), "z": total(db, nil)})
		}},
		{"upsert with the incoming row", map[string]bool{"mysql": true}, func(db *v1.FluentDB) querier {
			return db.Insert().Into("jobs").Values(rows[0]).OnConflict("id").
				DoUpdateSet(map[string]any{"n": total(db, eq("o.grp", cdt.Incoming("grp")))})
		}},
	} {
		for _, database := range []string{"postgres", "mysql", "sqlite", "mssql"} {
			_, _, err := tc.build(rendererFor(database)).Query()
			switch {
			case tc.refused[database]:
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, "%s on %s", tc.name, database)
			case database == "mssql" || (database != "mysql" && tc.name == "limited update"):
				// refused for what it is, before the subquery matters
			default:
				require.NoError(t, err, "%s on %s", tc.name, database)
			}
		}
	}
}

// MSSQL allows no subquery inside an aggregate or a grouping key.
func TestSubqueryInAnAggregateOrGroup(t *testing.T) {
	for _, database := range []string{"postgres", "mysql", "sqlite", "mssql"} {
		db := rendererFor(database)
		one := db.Select("b", "id").Where(eq("id", 1)).Subquery()
		for name, q := range map[string]querier{
			"aggregate": db.Select("a").ColumnExpr(cdt.Sum(one), "n"),
			"group by":  db.Select("a").ColumnRaw("1").GroupByExpr(one),
		} {
			_, _, err := q.Query()
			if database == "mssql" {
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, name)
			} else {
				require.NoError(t, err, "%s on %s", name, database)
			}
		}
	}
}

// Subquery copies the builder, which may go on changing.
func TestSubqueryIsACopy(t *testing.T) {
	db := rendererFor("sqlite")
	b := db.Select("b", "id").Where(eq("id", 1)).OrderByAsc("id").Limit(1)
	q := b.Subquery()
	b.As("x").Column("name").Where(eq("id", 2)).OrderByAsc("name").Limit(9).GroupBy("id").
		InnerJoinOn("c", "", eq("c.id", cdt.Col("b.id")))
	sql, args, err := db.Select("a").Where(cdt.Exists(q)).Query()
	require.NoError(t, err)
	assert.Equal(t, "SELECT * FROM `a` WHERE EXISTS (SELECT `id` FROM `b` WHERE `id` = ? ORDER BY `id` ASC LIMIT ?);", sql)
	assert.Equal(t, []any{1, 1}, args)
}

// An invalid or missing query is an error of the statement around it.
func TestSubqueryErrors(t *testing.T) {
	db := rendererFor("postgres")
	for name, cond := range map[string]cdt.Condition{
		"nil exists":     cdt.Exists(nil),
		"nil not exists": cdt.NotExists(nil),
		"no table":       cdt.In("id", db.Select("").Subquery()),
		"bad limit":      cdt.Exists(db.Select("b").Limit(-1).Subquery()),
		"bad order":      eq("id", db.Select("b", "id").OrderBy("id", "up").Subquery()),
		"bad column":     cdt.NotIn("id", db.Select("b", "id, name").Subquery()),
	} {
		_, _, err := db.Select("a").Where(cond).Query()
		assert.Error(t, err, name)
	}
	_, _, err := db.Select("a").Where(cdt.Exists(ownQuery{})).Query()
	assert.NoError(t, err)
}

// ownQuery is a caller's own Query.
type ownQuery struct{}

func (ownQuery) QuerySQL(cdt.SQLDialect, int) (string, []any, error) { return "SELECT 1", nil, nil }

func (ownQuery) ToSQL(cdt.SQLDialect, int) (string, []any, error) { return "(SELECT 1)", nil, nil }
