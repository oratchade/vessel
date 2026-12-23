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

// oneOf checks that q returns want, or is refused before it runs on the
// databases that cannot run it.
func oneOf(t *testing.T, driver string, q *v1.SelectBuilder, want []string, refusedOn ...string) {
	t.Helper()
	rows, err := q.Get(context.Background())
	for _, name := range refusedOn {
		if name == driver {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
	}
	require.NoError(t, err)
	assert.Equal(t, want, flatten(rows, "id"))
}

// Two result columns of one name are of no matter to Exists, but MySQL has to
// be asked differently when the query reads the changed table.
func TestRepeatedColumnNamesInExists(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fdb := v1.NewFluentDB(db)
		for name, columns := range map[string][]string{
			"names": {"o.id", "p.id"}, "stars": {"o.*", "p.*"}, "star and name": {"o.*", "o.id"}, "star and alias": {"o.*"},
		} {
			fillRoutes(t, db)
			pairs := fdb.Select("vessel_routes", columns...).As("o").InnerJoinOn("vessel_routes", "p", same("p.status", "o.status"))
			if name == "star and alias" {
				pairs.ColumnAs("p.total", "ID")
			}
			_, err := fdb.Update("vessel_routes").Set("total", 0).Where(cdt.Exists(pairs.Subquery())).Exec(context.Background())
			require.NoError(t, err, name)
			assert.Equal(t, []string{"1|open|0", "2|open|0", "3|done|0", "4|done|0"}, routes(t, db), name)
		}
	})
}

// A union member with a limit needs a name of its own for each column where
// the database wants it in FROM.
func TestUnionMemberColumnNames(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		first := fdb.Select("vessel_routes", "id", "total").Where(cdt.Compare(cdt.Col("id"), "=", 4))
		second := func(columns ...string) *v1.SelectBuilder {
			return fdb.Select("vessel_routes", columns...).As("a").
				InnerJoinOn("vessel_routes", "b", same("a.id", "b.id")).OrderByAsc("a.id").Limit(1)
		}
		want := []string{"1", "4"}
		oneOf(t, driver, v1.UnionAll(first, second("a.id", "b.total")).OrderByAsc("id"), want)
		oneOf(t, driver, v1.UnionAll(first, second("a.id", "b.id")).OrderByAsc("id"), want, "mysql", "sqlserver")
		oneOf(t, driver, v1.UnionAll(first, second("a.id").ColumnExpr(cdt.Abs(cdt.Col("b.total")), "")).
			OrderByAsc("id"), want, "sqlserver")
	})
}

// So does a query in FROM or With, and the first member of a union, which
// names the columns of all.
func TestDerivedColumnNames(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		twice := func() *v1.SelectBuilder { return fdb.Select("vessel_routes", "id", "status", "status") }
		unnamed := func() *v1.SelectBuilder {
			return fdb.Select("vessel_routes", "id", "status").ColumnExpr(cdt.Abs(cdt.Col("total")), "")
		}
		named := fdb.Select("vessel_routes", "id", "status", "total").Where(cdt.Compare(cdt.Col("id"), "=", 4))
		text := fdb.Select("vessel_routes", "id", "status").ColumnAs("status", "again")
		for _, wrap := range []func(*v1.SelectBuilder) *v1.SelectBuilder{
			func(q *v1.SelectBuilder) *v1.SelectBuilder { return fdb.SelectFrom(q.Subquery(), "q", "id") },
			func(q *v1.SelectBuilder) *v1.SelectBuilder { return fdb.Select("q", "id").With("q", q.Subquery()) },
		} {
			want := []string{"1", "2", "3", "4"}
			oneOf(t, driver, wrap(twice()).OrderByAsc("id"), want, "mysql", "sqlserver")
			oneOf(t, driver, wrap(unnamed()).OrderByAsc("id"), want, "sqlserver")
		}
		five := []string{"1", "2", "3", "4", "4"}
		oneOf(t, driver, v1.UnionAll(named, unnamed()).OrderByAsc("id"), five)
		oneOf(t, driver, v1.UnionAll(unnamed(), named).OrderByAsc("id"), five, "sqlserver")
		oneOf(t, driver, v1.UnionAll(text, twice()).OrderByAsc("id"), []string{"1", "1", "2", "2", "3", "3", "4", "4"})
	})
}

// A query named like the table it reads means that table where the database
// can tell the two apart.
func TestWithNamedLikeItsTable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		open := fdb.Select("vessel_routes", "id").Where(cdt.Compare(cdt.Col("status"), "=", "open"))
		want := []string{"1", "2"}
		oneOf(t, driver, fdb.Select("vessel_routes").With("vessel_routes", open.Subquery()).OrderByAsc("id"),
			want, "sqlite", "sqlserver")
		deeper := fdb.Select("vessel_stops", "route_id").Where(cdt.In("route_id", open.Subquery()))
		oneOf(t, driver, fdb.Select("vessel_routes").ColumnAs("route_id", "id").
			With("vessel_routes", deeper.Subquery()).Limit(1), []string{"1"}, "sqlite", "sqlserver")
		// Nor may it read a table named like a query after it where the database
		// would give it that query's rows, without an error.
		done := fdb.Select("vessel_routes", "id").Where(cdt.Compare(cdt.Col("status"), "=", "done"))
		oneOf(t, driver, fdb.Select("first", "id").With("first", fdb.Select("vessel_stops", "id").Subquery()).
			With("vessel_stops", done.Subquery()).OrderByAsc("id"), []string{"1", "2", "3", "4"}, "sqlite")
		// WITH RECURSIVE lets every query in it see its own name.
		one := fdb.Select("vessel_stops", "id").Where(cdt.Compare(cdt.Col("id"), "=", 1))
		again := fdb.Select("up", "id").Where(cdt.Compare(cdt.Col("id"), ">", 1))
		oneOf(t, driver, fdb.Select("vessel_routes").With("vessel_routes", open.Subquery()).
			WithRecursive(v1.Recursive("up", []string{"id"}, one.Subquery(), again.Subquery())),
			nil, "sqlite", "sqlserver", "mysql", "postgres")
		oneOf(t, driver, fdb.Select("first", "id").With("first", fdb.Select("vessel_stops", "id").Subquery()).
			With("vessel_stops", done.Subquery()).
			WithRecursive(v1.Recursive("up", []string{"id"}, fdb.Select("vessel_routes", "id").Subquery(), again.Subquery())).
			OrderByAsc("id"), []string{"1", "2", "3", "4"}, "sqlite", "postgres")
	})
}

// A union with a missing member says so.
func TestUnionOfANilBuilder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		ids := v1.NewFluentDB(db).Select("vessel_routes", "id")
		for _, q := range []*v1.SelectBuilder{v1.Union(ids, nil), v1.UnionAll(nil, ids)} {
			_, err := q.Get(context.Background())
			require.ErrorContains(t, err, "table not specified")
		}
	})
}

// Returning can name a column of a joined table where the statement can return
// anything.
func TestReturningOfAJoinedTable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "sqlite" || driver == "mysql" {
			return
		}
		fillRoutes(t, db)
		stop := cdt.Join{Type: "INNER", Table: "vessel_stops", Alias: "s", On: same("s.route_id", "r.id")}
		nine := cdt.Compare(cdt.Col("s.points"), "=", 9)
		fdb := v1.NewFluentDB(db)
		returned := func(rows *v1.RowsAdapter, err error) {
			t.Helper()
			require.NoError(t, err)
			type row struct {
				ID     int `db:"id"`
				Points int `db:"points"`
			}
			got, err := v1.ScanAll[row](context.Background(), rows)
			require.NoError(t, err)
			assert.Equal(t, []row{{3, 9}}, got)
		}
		returned(fdb.Update("vessel_routes").As("r").Join(stop).Set("total", 0).Where(nine).
			Returning("r.id", "s.points").ExecReturning(context.Background()))
		returned(fdb.Delete().From("vessel_routes").As("r").Join(stop).Where(nine).
			Returning("id", "s.points").ExecReturning(context.Background()))
	})
}
