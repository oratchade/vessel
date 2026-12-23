//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func same(left, right string) cdt.Condition { return cdt.Compare(cdt.Col(left), "=", cdt.Col(right)) }

// Subqueries in every place of a SELECT, each binding values between those of
// the statement around it.
func TestSubqueryInSelect(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		late := fdb.Select("vessel_stops", "s.route_id").As("s").
			Where(cdt.Compare(cdt.Col("s.status"), "=", "late")).OrderByAsc("s.id")
		ofRoute := func() *v1.SelectBuilder {
			return fdb.Select("vessel_stops").As("s").Where(same("s.route_id", "r.id"))
		}
		ids := func(cond cdt.Condition) []string {
			return read(t, fdb.Select("vessel_routes", "r.id").As("r").
				Where(cdt.Compare(cdt.Col("r.total"), "<", 40)).Where(cond).
				Where(cdt.Compare(cdt.Col("r.total"), ">", 1)).OrderByAsc("r.id"), "id")
		}
		assert.Equal(t, []string{"1"}, ids(cdt.In("r.id", late.Subquery())), "in")
		assert.Equal(t, []string{"2", "3"}, ids(cdt.NotIn("r.id", late.Subquery())), "not in")
		assert.Equal(t, []string{"1", "3"}, ids(cdt.Exists(ofRoute().Subquery())), "exists")
		assert.Equal(t, []string{"2"}, ids(cdt.NotExists(ofRoute().Subquery())), "not exists")
		assert.Equal(t, []string{"3"}, ids(cdt.Exists(ofRoute().
			Where(cdt.Compare(cdt.Col("s.points"), ">", 8)).Subquery())), "exists with a value")
		assert.Equal(t, []string{"3"}, ids(cdt.In("r.id", fdb.Select("vessel_stops", "route_id").
			Where(cdt.IsNotNull("route_id")).OrderByDesc("points").Limit(1).Subquery())), "in with a limit")
		assert.Equal(t, []string{"3"}, ids(cdt.In("r.id", ofRoute().Column("s.route_id").
			Where(cdt.Compare(cdt.Col("s.status"), "=", "ok")).OrderByDesc("s.points").Limit(1).Subquery())),
			"in with a limit, correlated")
		assert.Equal(t, []string{"2"}, ids(cdt.Compare(cdt.Col("r.id"), "=", fdb.Select("vessel_routes").
			ColumnExpr(cdt.Max(cdt.Col("id")), "").Where(cdt.Compare(cdt.Col("status"), "=", "open")).Subquery())),
			"scalar")

		points := ofRoute().ColumnExpr(cdt.Coalesce(cdt.Sum(cdt.Col("s.points")), 0), "").
			Where(cdt.Compare(cdt.Col("s.points"), ">", 5)).Subquery()
		assert.Equal(t, []string{"3|9", "1|7", "2|0"}, read(t, fdb.Select("vessel_routes", "r.id").As("r").
			ColumnExpr(cdt.Cast(points, cdt.TypeInteger), "points").Where(cdt.Compare(cdt.Col("r.id"), "<", 4)).
			OrderByExpr(points, "DESC").OrderByAsc("r.id"), "id", "points"), "select list and order by")

		busy := fdb.Select("vessel_routes", "status").ColumnExpr(cdt.Count(cdt.Col("id")), "n").GroupBy("status").
			Having(cdt.Compare(cdt.Sum(cdt.Col("total")), ">", fdb.Select("vessel_stops").
				ColumnExpr(cdt.Sum(cdt.Col("points")), "").Where(cdt.Compare(cdt.Col("points"), "<", 100)).Subquery())).
			OrderByAsc("status")
		assert.Equal(t, []string{"done|2", "open|2"}, read(t, busy, "status", "n"), "having")

		// Two levels: routes with a stop scoring above their own average.
		above := ofRoute().Where(cdt.Compare(cdt.Col("s.points"), ">", fdb.Select("vessel_stops").As("i").
			ColumnExpr(cdt.Avg(cdt.Col("i.points")), "").Where(same("i.route_id", "r.id")).Subquery()))
		assert.Equal(t, []string{"1"}, ids(cdt.Exists(above.Subquery())), "two levels")

		count, err := fdb.Select("vessel_routes").As("r").Where(cdt.Exists(ofRoute().Subquery())).
			Count(context.Background())
		require.NoError(t, err)
		assert.EqualValues(t, 2, count)
	})
}

// A scalar subquery without a row is NULL.
func TestScalarSubqueryWithoutARow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		last := fdb.Select("vessel_stops", "s.status").As("s").Where(same("s.route_id", "r.id")).
			OrderByDesc("s.points").Limit(1).Subquery()
		assert.Equal(t, []string{"1|late", "2|NULL", "3|ok", "4|NULL"}, read(t, fdb.Select("vessel_routes", "r.id").
			As("r").ColumnExpr(last, "last").OrderByAsc("r.id"), "id", "last"))
	})
}

// A mutation whose subquery reads another table, and the table being changed:
// alone, referring to the changed row, limited, nested and joined to itself.
func TestSubqueryInMutations(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		start := func() {
			fillTable(t, db, "vessel_jobs", "id INTEGER PRIMARY KEY, grp INTEGER, n INTEGER",
				"(1, 1, 10)", "(2, 1, 20)", "(3, 2, 30)", "(4, 2, 40)", "(5, 3, 50)")
		}
		jobs := func() []string { return read(t, fdb.Select("vessel_jobs").OrderByAsc("id"), "id", "grp", "n") }
		update := func(set any, cond cdt.Condition) []string {
			t.Helper()
			start()
			_, err := fdb.Update("vessel_jobs").As("j").Set("n", set).Where(cond).Exec(ctx)
			require.NoError(t, err)
			return jobs()
		}
		remove := func(cond cdt.Condition) []string {
			t.Helper()
			start()
			_, err := fdb.Delete().From("vessel_jobs").As("j").Where(cond).Exec(ctx)
			require.NoError(t, err)
			return jobs()
		}
		other := func() *v1.SelectBuilder { return fdb.Select("vessel_jobs").As("o") }
		top := other().ColumnExpr(cdt.Max(cdt.Col("o.n")), "")
		biggerInGroup := other().Where(same("o.grp", "j.grp")).Where(cdt.Compare(cdt.Col("o.n"), ">", cdt.Col("j.n")))

		// The next job, as a queue takes it.
		next := other().Column("o.id").Where(cdt.Compare(cdt.Col("o.n"), ">", 15)).OrderByAsc("o.n").Limit(1).Subquery()
		want := []string{"1|1|10", "2|1|0", "3|2|30", "4|2|40", "5|3|50"}
		assert.Equal(t, want, update(0, cdt.Compare(cdt.Col("j.id"), "=", next)), "scalar, limited")
		assert.Equal(t, want, update(0, cdt.In("j.id", next)), "in, limited")
		assert.Equal(t, []string{"1|1|10", "3|2|30", "4|2|40", "5|3|50"}, remove(cdt.In("j.id", next)))

		// Every row that is not the largest of its group.
		assert.Equal(t, []string{"1|1|0", "2|1|20", "3|2|0", "4|2|40", "5|3|50"},
			update(0, cdt.Exists(biggerInGroup.Subquery())), "correlated")
		assert.Equal(t, []string{"2|1|20", "4|2|40", "5|3|50"}, remove(cdt.Exists(biggerInGroup.Subquery())))
		assert.Equal(t, []string{"1|1|10", "3|2|30"}, remove(cdt.NotExists(biggerInGroup.Subquery())))

		// The group's total, computed from the rows as they were.
		sum := other().ColumnExpr(cdt.Sum(cdt.Col("o.n")), "").Where(same("o.grp", "j.grp")).Subquery()
		assert.Equal(t, []string{"1|1|30", "2|1|30", "3|2|70", "4|2|70", "5|3|50"},
			update(sum, cdt.Compare(cdt.Col("j.id"), ">", 0)), "correlated set")
		assert.Equal(t, []string{"1|1|50", "2|1|20", "3|2|30", "4|2|40", "5|3|50"},
			update(top.Subquery(), cdt.Compare(cdt.Col("j.id"), "=", 1)), "set")

		// A value first needed after the first row has changed.
		total := top.Subquery()
		late := func(value any) any {
			return cdt.Case().When(cdt.Compare(cdt.Col("j.id"), "=", 1), 0).Else(value)
		}
		all := cdt.Compare(cdt.Col("j.id"), ">", 0)
		assert.Equal(t, []string{"1|1|0", "2|1|50", "3|2|50", "4|2|50", "5|3|50"}, update(late(total), all), "late set")
		assert.Equal(t, []string{"1|1|0", "2|1|30", "3|2|70", "4|2|70", "5|3|50"}, update(late(sum), all),
			"late correlated set")
		before := cdt.Exists(other().Where(cdt.Compare(cdt.Col("o.id"), "=",
			cdt.Compare(cdt.Col("j.id"), "-", 1))).Where(cdt.Compare(cdt.Col("o.n"), ">", 0)).Subquery())
		chain := cdt.NewOr().Conditions(cdt.Compare(cdt.Col("j.id"), "=", 1),
			cdt.NewAnd().Conditions(cdt.Compare(cdt.Col("j.id"), ">", 1), before))
		assert.Equal(t, []string{"1|1|0", "2|1|0", "3|2|0", "4|2|0", "5|3|0"}, update(0, chain), "late where")
		assert.Equal(t, []string{}, remove(chain), "late delete")

		// Read through another query, and joined to itself.
		groups := other().Column("o.grp").Where(cdt.Compare(cdt.Col("o.n"), "=", 40)).Subquery()
		fillTable(t, db, "vessel_groups", "id INTEGER PRIMARY KEY", "(1)", "(2)", "(3)")
		through := fdb.Select("vessel_groups", "g.id").As("g").Where(cdt.In("g.id", groups)).Subquery()
		assert.Equal(t, []string{"1|1|10", "2|1|20", "5|3|50"}, remove(cdt.In("j.grp", through)), "two levels")
		pairs := other().InnerJoinOn("vessel_jobs", "p", cdt.NewAnd().Conditions(
			same("p.grp", "o.grp"), cdt.Compare(cdt.Col("p.id"), "<", cdt.Col("o.id")))).
			Where(same("o.id", "j.id"))
		assert.Equal(t, []string{"1|1|10", "3|2|30", "5|3|50"}, remove(cdt.Exists(pairs.Subquery())), "self join")
		assert.Equal(t, []string{}, remove(cdt.Exists(other().InnerJoinOn(
			"vessel_jobs", "p", same("p.grp", "o.grp")).Subquery())), "self join, repeated names")
	})
}

// A subquery reads the changed table through a join too.
func TestSubqueryThatJoinsTheChangedTable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		stopped := fdb.Select("vessel_stops", "s.route_id").As("s").
			InnerJoinOn("vessel_routes", "r", same("r.id", "s.route_id")).
			Where(cdt.Compare(cdt.Col("r.total"), ">", 0)).Subquery()
		_, err := fdb.Update("vessel_routes").Set("total", 0).Where(cdt.In("id", stopped)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|0", "2|open|20", "3|done|0", "4|done|40"}, routes(t, db))
	})
}

// An offset alone still needs the order that says which rows it skips.
func TestSubqueryWithOnlyAnOffset(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "sqlite" || driver == "mysql" {
			t.Skip("no OFFSET without a LIMIT")
		}
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		others := fdb.Select("vessel_routes", "id").OrderByDesc("total").Offset(1).Subquery()
		assert.Equal(t, []string{"1", "2", "3"},
			read(t, fdb.Select("vessel_routes", "id").Where(cdt.In("id", others)).OrderByAsc("id"), "id"))
	})
}

// An INSERT computes a value from the table it inserts into.
func TestSubqueryInInsert(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		next := fdb.Select("vessel_routes").
			ColumnExpr(cdt.Compare(cdt.Max(cdt.Col("id")), "+", cdt.Cast(cdt.Param(1), cdt.TypeInteger)), "").Subquery()
		_, err := fdb.Insert().Into("vessel_routes").Set("id", next).Set("status", "new").Set("total", 1).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, "5|new|1", routes(t, db)[4])
		if driver == "sqlserver" {
			return
		}
		total := fdb.Select("vessel_routes").As("o").ColumnExpr(cdt.Sum(cdt.Col("o.total")), "").
			Where(cdt.Compare(cdt.Col("o.id"), "<=", 4)).Subquery()
		_, err = fdb.Insert().Into("vessel_routes").Set("id", 5).Set("status", "x").Set("total", 0).
			OnConflict("id").DoUpdate("status").DoUpdateSet(map[string]any{"total": total}).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, "5|x|100", routes(t, db)[4])
	})
}

// A joined UPDATE whose subquery names a column of the joined table without a
// qualifier still updates the right rows.
func TestSubqueryInAJoinedUpdate(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		sameStatus := fdb.Select("vessel_routes").As("o").ColumnExpr(cdt.Count(cdt.Col("o.id")), "").
			Where(cdt.Compare(cdt.Col("o.total"), ">", cdt.Col("points"))).
			Where(same("o.id", "vessel_routes.id")).Subquery()
		_, err := fdb.Update("vessel_routes").Set("total", sameStatus).Join(stopsOfRoute).
			Where(cdt.Compare(cdt.Col("s.points"), ">", 5)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|1", "2|open|20", "3|done|1", "4|done|40"}, routes(t, db))
	})
}

// A joined UPDATE computes every value from the rows as they were, also one
// first needed after the first row has changed.
func TestLateSubqueryInAJoinedUpdate(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		before := fdb.Select("vessel_routes", "o.total").As("o").
			Where(cdt.Compare(cdt.Col("o.id"), "=", cdt.Compare(cdt.Col("vessel_routes.id"), "-", 2))).Subquery()
		_, err := fdb.Update("vessel_routes").
			Set("total", cdt.Case().When(cdt.Compare(cdt.Col("vessel_routes.id"), "=", 1), 0).Else(before)).
			Join(stopsOfRoute).Where(cdt.Compare(cdt.Col("s.points"), ">", 5)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|0", "2|open|20", "3|done|10", "4|done|40"}, routes(t, db))
	})
}

// The same holds when the changed table is the one MySQL reads first, here for
// want of an index on its status.
func TestLateSubqueryWhereTheChangedTableIsReadFirst(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fillTable(t, db, "vessel_statuses", "name VARCHAR(20) PRIMARY KEY", "('open')", "('done')")
		fdb := v1.NewFluentDB(db)
		before := fdb.Select("vessel_routes").As("o").ColumnExpr(cdt.Sum(cdt.Col("o.total")), "").
			Where(cdt.Compare(cdt.Col("o.id"), "<", cdt.Col("vessel_routes.id"))).Subquery()
		_, err := fdb.Update("vessel_routes").
			Set("total", cdt.Case().When(cdt.Compare(cdt.Col("vessel_routes.id"), "=", 1), 0).Else(before)).
			Join(cdt.Join{Table: "vessel_statuses", Alias: "w", On: same("w.name", "vessel_routes.status")}).
			Where(cdt.Compare(cdt.Col("vessel_routes.id"), ">", 0)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|0", "2|open|10", "3|done|30", "4|done|60"}, routes(t, db))
	})
}

// A query two levels down names a column of the query around it, with or
// without its qualifier.
func TestSubqueryNamesTheQueryAroundIt(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fdb := v1.NewFluentDB(db)
		for _, points := range []cdt.Expression{
			cdt.Col("points"), cdt.Col("s.points"), cdt.RawExpr("points"), cdt.RawExpr("s.points"),
		} {
			fillRoutes(t, db)
			route := fdb.Select("vessel_routes", "r.id").As("r").Where(cdt.Compare(points, ">=", 5)).Subquery()
			best := fdb.Select("vessel_stops", "s.points").As("s").Where(cdt.Exists(route)).
				OrderByAsc("s.points").Limit(1).Subquery()
			_, err := fdb.Update("vessel_routes").Set("total", best).
				Where(cdt.Compare(cdt.Col("id"), "<", 3)).Exec(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|5", "2|open|5", "3|done|30", "4|done|40"}, routes(t, db), "%#v", points)
		}
	})
}

func TestMySQLCaseSensitiveOuterAlias(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			return
		}
		rows, err := db.Query(context.Background(), "SELECT @@lower_case_table_names AS folded")
		require.NoError(t, err)
		if flatten(rows, "folded")[0] != "0" {
			t.Skip("requires case-sensitive aliases")
		}
		fdb := v1.NewFluentDB(db)
		fillRoutes(t, db)
		route := fdb.Select("vessel_routes", "S.id").As("S").Where(cdt.Compare(cdt.Col("s.points"), ">=", 5)).Subquery()
		best := fdb.Select("vessel_stops", "s.points").As("s").Where(cdt.Exists(route)).
			OrderByAsc("s.points").Limit(1).Subquery()
		_, err = fdb.Update("vessel_routes").Set("total", best).
			Where(cdt.Compare(cdt.Col("id"), "<", 3)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|5", "2|open|5", "3|done|30", "4|done|40"}, routes(t, db))
	})
}

// A statement changes a tree of its own rows, its columns qualified or not.
func TestChangeASubtree(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fdb := v1.NewFluentDB(db)
		for name, parent := range map[string]string{"qualified": "p.parent", "not qualified": "parent"} {
			fillTable(t, db, "vessel_places", "id INTEGER PRIMARY KEY, parent INTEGER",
				"(1, NULL)", "(2, 1)", "(3, 2)", "(4, NULL)", "(5, 4)")
			tree := v1.Recursive("tree", []string{"tree_id"},
				fdb.Select("vessel_places", "id").Where(cdt.Compare(cdt.Col("id"), "=", 1)).Subquery(),
				fdb.Select("vessel_places", "p.id").As("p").InnerJoinOn("tree", "t", same(parent, "t.tree_id")).Subquery())
			_, err := fdb.Delete().From("vessel_places").
				Where(cdt.In("id", fdb.Select("tree", "tree_id").WithRecursive(tree).Subquery())).Exec(context.Background())
			if driver == "sqlserver" { // takes With only on the outermost statement
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				return
			}
			require.NoError(t, err, name)
			assert.Equal(t, []string{"4", "5"}, read(t, fdb.Select("vessel_places", "id").OrderByAsc("id"), "id"), name)
		}
	})
}

// aliasesDifferByCase reports whether s and S name two tables here.
func aliasesDifferByCase(t *testing.T, db v1.DB, driver string) bool {
	if driver != "mysql" {
		return driver == "postgres"
	}
	rows, err := db.Query(context.Background(), "SELECT @@lower_case_table_names AS folded")
	require.NoError(t, err)
	return flatten(rows, "folded")[0] == "0"
}

// The innermost query names S and reads s, two levels up.
func TestOuterReferenceThroughAnotherCase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if !aliasesDifferByCase(t, db, driver) {
			return
		}
		for _, locked := range []bool{false, true} {
			fillRoutes(t, db)
			fdb := v1.NewFluentDB(db)
			check := fdb.Select("vessel_stops", "S.id").As("S").Where(cdt.Compare(cdt.Col("s.points"), ">=", 5))
			route := fdb.Select("vessel_routes", "r.id").As("r").Where(cdt.Exists(check.Subquery()))
			if locked {
				route.ForUpdate()
			}
			best := fdb.Select("vessel_stops", "s.points").As("s").Where(cdt.Exists(route.Subquery())).
				OrderByAsc("s.points").Limit(1).Subquery()
			_, err := fdb.Update("vessel_routes").Set("total", best).
				Where(cdt.Compare(cdt.Col("id"), "<", 3)).Exec(context.Background())
			if locked && driver == "mysql" {
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				continue
			}
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|5", "2|open|5", "3|done|30", "4|done|40"}, routes(t, db))
		}
	})
}

// A number in raw SQL cannot name a row around the query.
func TestLockedQueryThatSelectsANumber(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" && driver != "postgres" {
			return
		}
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		route := fdb.Select("vessel_routes").As("r").ColumnExpr(cdt.RawExpr("1"), "one").
			Where(cdt.Compare(cdt.Col("r.id"), "=", 1)).ForUpdate()
		first := fdb.Select("vessel_stops", "s.points").As("s").Where(cdt.Exists(route.Subquery())).
			OrderByAsc("s.points").Limit(1).Subquery()
		_, err := fdb.Update("vessel_routes").Set("total", first).
			Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "1|open|1", routes(t, db)[0])
	})
}
