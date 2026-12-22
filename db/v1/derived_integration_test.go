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

func cmpr(left string, op string, right any) cdt.Condition {
	return cdt.Compare(cdt.Col(left), op, right)
}

// pointsPerRoute: 1 has 12 points over 2 stops, 3 has 9 over 1.
func pointsPerRoute(fdb *v1.FluentDB, atLeast int) cdt.Query {
	return fdb.Select("vessel_stops", "route_id").ColumnExpr(cdt.Sum(cdt.Col("points")), "points").
		Where(cdt.NewAnd().Conditions(cdt.IsNotNull("route_id"), cmpr("points", ">", atLeast))).
		GroupBy("route_id").Subquery()
}

func TestSelectFromAQuery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		assert.Equal(t, []string{"3|9"}, read(t, fdb.SelectFrom(pointsPerRoute(fdb, 0), "p", "p.route_id", "points").
			Where(cmpr("p.points", "<", 10)), "route_id", "points"))
		assert.Equal(t, []string{"1|12", "3|9"}, read(t, fdb.SelectFrom(pointsPerRoute(fdb, 0), "p").As("q").
			OrderByAsc("q.route_id"), "route_id", "points"))
		count, err := fdb.SelectFrom(pointsPerRoute(fdb, 0), "p").Where(cmpr("p.points", ">", 1)).Count(context.Background())
		require.NoError(t, err)
		assert.EqualValues(t, 2, count)
	})
}

func TestJoinSubquery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		on := cdt.NewAnd().Conditions(
			cdt.Compare(cdt.Col("p.route_id"), "=", cdt.Col("r.id")), cmpr("p.points", ">", 10))
		q := func() *v1.SelectBuilder {
			return fdb.Select("vessel_routes").As("r").ColumnExpr(cdt.Param(5), "five").Column("r.id").
				Column("p.points").Where(cmpr("r.total", "<", 35)).OrderByAsc("r.id")
		}
		assert.Equal(t, []string{"5|1|12"}, read(t, q().JoinSubquery(pointsPerRoute(fdb, 1), "p", on), "five", "id", "points"))
		assert.Equal(t, []string{"5|1|12", "5|2|NULL", "5|3|NULL"},
			read(t, q().LeftJoinSubquery(pointsPerRoute(fdb, 1), "p", on), "five", "id", "points"))
		assert.Equal(t, []string{"1|9"}, read(t, fdb.Select("vessel_routes").As("r").ColumnAs("r.id", "id").Column("s.points").
			Join(cdt.Join{Alias: "s", Conditions: cdt.JoinCdts{{Left: "id", Right: "id"}},
				Query: fdb.Select("vessel_stops", "id").ColumnExpr(cdt.Param(9), "points").
					Where(cmpr("id", "=", 1)).Subquery()}), "id", "points"))
	})
}

// A query may be read inside a subquery that refers to the row around it.
func TestQueryInACorrelatedSubquery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		points := fdb.SelectFrom(pointsPerRoute(fdb, 0), "p", "p.points").
			Where(cdt.Compare(cdt.Col("p.route_id"), "=", cdt.Col("r.id"))).Subquery()
		assert.Equal(t, []string{"1|12", "2|NULL", "3|9", "4|NULL"}, read(t, fdb.Select("vessel_routes", "r.id").
			As("r").ColumnExpr(points, "points").OrderByAsc("r.id"), "id", "points"))
	})
}

// The joined query may read the changed table: its rows are from before the
// change.
func TestUpdateJoinsAQuery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		_, err := fdb.Update("vessel_routes").As("r").Set("total", cdt.Compare(cdt.Col("p.points"), "+", 100)).
			Join(cdt.Join{Query: pointsPerRoute(fdb, 5), Alias: "p", On: cdt.NewAnd().Conditions(
				cdt.Compare(cdt.Col("p.route_id"), "=", cdt.Col("r.id")), cmpr("p.points", ">", 6))}).
			Where(cmpr("r.status", "=", "open")).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|107", "2|open|20", "3|done|30", "4|done|40"}, routes(t, db))

		top := fdb.Select("vessel_routes", "status").ColumnExpr(cdt.Max(cdt.Col("total")), "total").
			GroupBy("status").Subquery()
		_, err = fdb.Update("vessel_routes").As("r").Set("total", cdt.Compare(cdt.Col("top.total"), "+", cdt.Col("r.total"))).
			Join(cdt.Join{Query: top, Alias: "top", On: cdt.Compare(cdt.Col("top.status"), "=", cdt.Col("r.status"))}).
			Where(cmpr("r.id", ">", 0)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|214", "2|open|127", "3|done|70", "4|done|80"}, routes(t, db))

		if driver == "sqlite" {
			return
		}
		// Keep the lowest id of each status.
		first := fdb.Select("vessel_routes", "status").ColumnExpr(cdt.Min(cdt.Col("id")), "id").
			GroupBy("status").Subquery()
		_, err = fdb.Delete().From("vessel_routes").As("r").Join(cdt.Join{
			Query: first, Alias: "f", On: cdt.NewAnd().Conditions(
				cdt.Compare(cdt.Col("f.status"), "=", cdt.Col("r.status")),
				cdt.Compare(cdt.Col("f.id"), "<", cdt.Col("r.id"))),
		}).Where(cmpr("r.total", ">", 0)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|214", "3|done|70"}, routes(t, db))
	})
}

// A joined query that locks takes the rows it returns, no more.
func TestUpdateJoinsALockingQuery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		for _, want := range [][]string{
			{"1|taken|10", "2|open|20", "3|done|30", "4|done|40"},
			{"1|taken|10", "2|taken|20", "3|done|30", "4|done|40"},
			{"1|taken|10", "2|taken|20", "3|done|30", "4|done|40"},
		} {
			next := fdb.Select("vessel_routes", "id").Where(cmpr("status", "=", "open")).OrderByAsc("id").Limit(1).
				ForUpdate().SkipLocked().Subquery()
			_, err := fdb.Update("vessel_routes").As("r").Set("status", "taken").
				Join(cdt.Join{Query: next, Alias: "n", On: cdt.Compare(cdt.Col("n.id"), "=", cdt.Col("r.id"))}).
				Where(cmpr("r.id", ">", 0)).Exec(context.Background())
			require.NoError(t, err)
			assert.Equal(t, want, routes(t, db))
		}
	})
}
