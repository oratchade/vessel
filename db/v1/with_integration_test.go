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

// Two named queries, the second reading the first, with values in each and in
// the statement.
func TestWith(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		late := fdb.Select("vessel_stops", "id", "route_id", "points").
			Where(cdt.Compare(cdt.Col("points"), ">", 1)).OrderByAsc("id").Subquery()
		sums := fdb.Select("late", "route_id").ColumnExpr(cdt.Sum(cdt.Col("points")), "points").
			Where(cdt.Compare(cdt.Col("points"), "<", 9)).GroupBy("route_id").Subquery()
		q := func() *v1.SelectBuilder {
			return fdb.Select("vessel_routes", "r.id").As("r").With("late", late).With("sums", sums).
				ColumnExpr(cdt.Cast(cdt.Col("s.points"), cdt.TypeInteger), "points").
				LeftJoinOn("sums", "s", same("s.route_id", "r.id")).
				Where(cdt.Compare(cdt.Col("r.total"), "<", 40)).OrderByAsc("r.id")
		}
		assert.Equal(t, []string{"1|12", "2|NULL", "3|NULL"}, read(t, q(), "id", "points"))
		count, err := q().Count(context.Background())
		require.NoError(t, err)
		assert.EqualValues(t, 3, count)

		inside := fdb.Select("late", "route_id").With("late", late).Subquery()
		rows, err := fdb.Select("vessel_routes", "id").Where(cdt.In("id", inside)).OrderByAsc("id").
			Get(context.Background())
		if driver == "sqlserver" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
		require.NoError(t, err)
		assert.Equal(t, []string{"1", "3"}, flatten(rows, "id"))

		// The query inside the WITH reads the table being changed.
		_, err = fdb.Update("vessel_stops").Set("points", 0).Where(cdt.In("route_id", inside)).
			Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"0", "0", "0", "1"},
			read(t, fdb.Select("vessel_stops").OrderByAsc("id"), "points"))
	})
}

// Up a tree from one row, with a value in the anchor, in the step and in the
// statement, and further than the 100 levels MSSQL allows on its own.
func TestWithRecursive(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_places", "id INTEGER PRIMARY KEY, parent_id INTEGER",
			"(1, NULL)", "(2, 1)", "(3, 2)", "(4, 3)", "(9, NULL)")
		fdb := v1.NewFluentDB(db)
		up := func(from, notAbove int) *v1.SelectBuilder {
			return fdb.Select("up", "id", "depth").OrderByAsc("depth").WithRecursive(v1.Recursive(
				"up", []string{"id", "parent_id", "depth"},
				fdb.Select("vessel_places", "id", "parent_id").
					ColumnExpr(cdt.Cast(cdt.Param(0), cdt.TypeInteger), "depth").
					Where(cdt.Compare(cdt.Col("id"), "=", from)).Subquery(),
				fdb.Select("vessel_places", "p.id", "p.parent_id").As("p").
					ColumnExpr(cdt.Compare(cdt.Col("u.depth"), "+", cdt.Cast(cdt.Param(1), cdt.TypeInteger)), "").
					InnerJoinOn("up", "u", same("p.id", "u.parent_id")).
					Where(cdt.Compare(cdt.Col("p.id"), ">", notAbove)).Subquery(),
			))
		}
		assert.Equal(t, []string{"4|0", "3|1", "2|2", "1|3"}, read(t, up(4, 0), "id", "depth"))
		assert.Equal(t, []string{"3|1", "2|2"}, read(t, up(4, 1).Where(cdt.Compare(cdt.Col("depth"), ">", 0)),
			"id", "depth"))

		numbers := v1.Recursive("numbers", []string{"n"},
			fdb.Select("vessel_places", "id").OrderByAsc("id").Limit(1).Subquery(),
			fdb.Select("numbers").ColumnExpr(cdt.Compare(cdt.Col("n"), "+", cdt.Cast(cdt.Param(1), cdt.TypeInteger)), "").
				Where(cdt.Compare(cdt.Col("n"), "<", 500)).Subquery())
		assert.Equal(t, []string{"500"}, read(t, fdb.Select("numbers").WithRecursive(numbers).
			ColumnExpr(cdt.Max(cdt.Col("n")), "n"), "n"))
	})
}

// The first row of each group, by a window function in a named query.
func TestFirstRowPerGroup(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ranked := fdb.Select("vessel_stops", "id", "route_id", "points").ColumnExpr(cdt.Over(cdt.RowNumber(),
			cdt.NewWindow().PartitionBy(cdt.Col("route_id")).OrderBy(cdt.Col("points"), "DESC")), "rn").
			Where(cdt.IsNotNull("route_id")).Subquery()
		assert.Equal(t, []string{"2|1|7", "3|3|9"}, read(t, fdb.Select("ranked").With("ranked", ranked).
			Where(cdt.Compare(cdt.Col("rn"), "=", 1)).OrderByAsc("route_id"), "id", "route_id", "points"))
	})
}
