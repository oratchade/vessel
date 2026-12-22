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

func TestUnion(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		routesBelow := func(total int) *v1.SelectBuilder {
			return fdb.Select("vessel_routes", "id").ColumnExpr(cdt.Param("route"), "kind").
				ColumnExpr(cdt.Param(7), "n").Where(cmpr("total", "<", total))
		}
		stops := fdb.Select("vessel_stops", "id").ColumnExpr(cdt.Param("stop"), "kind").Column("points").
			Where(cmpr("points", ">", 6))
		latest := fdb.Select("vessel_routes", "id").ColumnExpr(cdt.Param("last"), "kind").
			ColumnExpr(cdt.Cast(cdt.Param(nil), cdt.TypeBigInt), "n").OrderByDesc("id").Limit(1)

		all := func() *v1.SelectBuilder { return v1.UnionAll(routesBelow(25), stops, latest) }
		assert.Equal(t, []string{"4|last|NULL", "3|stop|9", "2|route|7", "2|stop|7", "1|route|7"},
			read(t, all().OrderByDesc("id").OrderByAsc("kind"), "id", "kind", "n"))
		assert.Equal(t, []string{"2|route|7", "2|stop|7"}, read(t, all().Where(cmpr("n", "=", 7)).
			OrderByDesc("id").OrderByAsc("kind").Limit(2), "id", "kind", "n"))
		assert.Equal(t, []string{"1|route|7"}, read(t, all().As("u").Where(cmpr("u.n", "=", 7)).
			OrderByDesc("u.id").OrderByAsc("u.kind").Limit(5).Offset(2), "id", "kind", "n"))
		count, err := all().Count(context.Background())
		require.NoError(t, err)
		assert.EqualValues(t, 5, count)

		ids := func(table string) *v1.SelectBuilder { return fdb.Select(table, "id") }
		assert.Equal(t, []string{"1", "2", "3", "4"}, read(t,
			v1.Union(ids("vessel_routes"), ids("vessel_stops")).OrderByAsc("id"), "id"))
		assert.Equal(t, []string{"1", "2", "3", "3", "4"}, read(t, v1.UnionAll(
			v1.Union(ids("vessel_routes"), ids("vessel_stops")), ids("vessel_stops").Where(cmpr("id", "=", 3)),
		).OrderByAsc("id"), "id"), "a union of a union")
		assert.Equal(t, []string{"1|10", "1|NULL"}, read(t, v1.UnionAll(
			fdb.Select("vessel_routes", "id", "total").Where(cmpr("id", "=", 1)),
			fdb.Select("vessel_routes", "id").ColumnExpr(cdt.Param(nil), "total").Where(cmpr("id", "=", 1)),
		).OrderByNulls(cdt.Col("total"), "ASC", v1.NullsLast), "id", "total"), "a bare nil")
		assert.Equal(t, []string{"1", "2"}, read(t, v1.UnionAll(ids("vessel_routes").Where(cmpr("id", "<", 3))).
			OrderByAsc("id"), "id"), "a single member")
	})
}

// A union goes wherever a query does, and its members can read named queries.
func TestUnionInsideAStatement(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		either := v1.UnionAll(
			fdb.Select("vessel_routes", "id").Where(cmpr("status", "=", "done")).OrderByAsc("id").Limit(1),
			fdb.Select("vessel_stops", "route_id").Where(cmpr("points", "=", 5)))
		_, err := fdb.Update("vessel_routes").Set("total", 0).Where(cdt.In("id", either.Subquery())).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|0", "2|open|20", "3|done|0", "4|done|40"}, routes(t, db))

		small := fdb.Select("vessel_routes", "id").Where(cmpr("total", "<", 30)).Subquery()
		assert.Equal(t, []string{"1", "2", "3", "12"}, read(t, v1.UnionAll(
			fdb.Select("small", "id"),
			fdb.Select("small").ColumnExpr(cdt.Compare(cdt.Col("id"), "+", 10), "id").Where(cmpr("id", "=", 2)),
		).With("small", small).OrderByAsc("id"), "id"))

		own := v1.UnionAll(fdb.Select("vessel_routes", "id"),
			fdb.Select("small", "id").With("small", small)).OrderByAsc("id")
		_, err = own.Get(ctx)
		if driver == "sqlserver" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		} else {
			assert.Equal(t, []string{"1", "1", "2", "2", "3", "3", "4"}, read(t, own, "id"))
		}

		_, err = fdb.Insert().Into("vessel_stops").Columns("id", "route_id").FromSelect(v1.UnionAll(
			fdb.Select("vessel_routes").ColumnExpr(cdt.Param(50), "").Column("id").Where(cmpr("id", "=", 1)),
			fdb.Select("vessel_routes").ColumnExpr(cdt.Param(51), "").Column("id").Where(cmpr("id", "=", 2)),
		).Subquery()).Exec(ctx)
		if driver == "sqlserver" {
			require.Error(t, err, "MSSQL wants a name for each column of a derived table")
			return
		}
		require.NoError(t, err)
		assert.Equal(t, []string{"50|1", "51|2"}, read(t, fdb.Select("vessel_stops", "id", "route_id").
			Where(cmpr("id", ">", 10)).OrderByAsc("id"), "id", "route_id"))
	})
}
