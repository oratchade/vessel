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

// A table joined to itself, by pairs and by a condition, with the alias in
// every clause and in the counts.
func TestAliasInSelect(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_staff", "id INTEGER PRIMARY KEY, manager_id INTEGER, name VARCHAR(20)",
			"(1, NULL, 'ana')", "(2, 1, 'ben')", "(3, 1, 'cy')", "(4, 2, 'dee')")
		ctx := context.Background()
		q := func() *v1.SelectBuilder {
			return v1.NewFluentDB(db).Select("vessel_staff").As("e").
				ColumnAs("e.name", "name").ColumnAs("m.name", "manager").
				Join(cdt.Join{Table: "vessel_staff", Alias: "m", Conditions: cdt.JoinCdts{{Left: "manager_id", Right: "id"}}}).
				Where(cdt.Compare(cdt.Col("e.id"), ">", 2)).OrderByAsc("e.id")
		}
		want := []string{"cy|ana", "dee|ben"}
		assert.Equal(t, want, read(t, q(), "name", "manager"))
		assert.Equal(t, want[:1], read(t, q().Limit(1), "name", "manager"))

		count, err := q().Count(ctx)
		require.NoError(t, err)
		assert.EqualValues(t, 2, count)
		rows, err := q().CountRaw(ctx)
		require.NoError(t, err)
		counted, err := v1.ScanOne[struct {
			N int `db:"cnt"`
		}](ctx, rows)
		require.NoError(t, err)
		assert.Equal(t, 2, counted.N)

		groups := v1.NewFluentDB(db).Select("vessel_staff").As("e").ColumnAs("m.name", "manager").
			ColumnExpr(cdt.Count(cdt.Col("e.id")), "reports").
			InnerJoinOn("vessel_staff", "m", cdt.Compare(cdt.Col("m.id"), "=", cdt.Col("e.manager_id"))).
			GroupBy("m.name").OrderByAsc("m.name")
		assert.Equal(t, []string{"ana|2", "ben|1"}, read(t, groups, "manager", "reports"))
	})
}

type routeRow struct {
	ID    int `db:"id"`
	Total int `db:"total"`
}

// UPDATE and DELETE of an aliased table, alone and joined, returning its
// columns by alias where the database returns rows.
func TestAliasInMutations(t *testing.T) {
	stops := cdt.Join{Table: "vessel_stops", Alias: "s", Conditions: cdt.JoinCdts{{Left: "id", Right: "route_id"}}}
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		_, err := fdb.Update("vessel_routes").As("r").Set("total", cdt.Coalesce(cdt.Col("r.id"), 0)).
			Where(cdt.Compare(cdt.Col("r.status"), "=", "open")).Exec(ctx)
		require.NoError(t, err)
		_, err = fdb.Update("vessel_routes").As("r").Set("status", cdt.Col("s.status")).Join(stops).
			Where(cdt.Compare(cdt.Col("r.id"), "=", 3)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|1", "2|open|2", "3|ok|30", "4|done|40"}, routes(t, db))

		_, err = fdb.Delete().From("vessel_routes").As("r").Where(cdt.Compare(cdt.Col("r.id"), "=", 4)).Exec(ctx)
		require.NoError(t, err)
		if driver != "sqlite" {
			_, err = fdb.Delete().From("vessel_routes").As("r").Join(stops).
				Where(cdt.Compare(cdt.Col("s.points"), "=", 9)).Exec(ctx)
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|1", "2|open|2"}, routes(t, db))
		}
		if driver == "sqlite" || driver == "mysql" {
			return
		}
		updated, err := fdb.Update("vessel_routes").As("r").Set("total", 7).Returning("r.id", "total").
			Where(cdt.Compare(cdt.Col("r.id"), "=", 1)).ExecReturning(ctx)
		require.NoError(t, err)
		rows, err := v1.ScanAll[routeRow](ctx, updated)
		require.NoError(t, err)
		assert.Equal(t, []routeRow{{ID: 1, Total: 7}}, rows)
		deleted, err := fdb.Delete().From("vessel_routes").As("r").Returning("r.id").
			Where(cdt.Compare(cdt.Col("r.id"), "=", 1)).ExecReturning(ctx)
		require.NoError(t, err)
		rows, err = v1.ScanAll[routeRow](ctx, deleted)
		require.NoError(t, err)
		assert.Equal(t, []routeRow{{ID: 1}}, rows)
	})
}
