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

var stopsOfRoute = cdt.Join{
	Type: "INNER", Table: "vessel_stops", Alias: "s", Conditions: cdt.JoinCdts{{Left: "id", Right: "route_id"}},
}

func routes(t *testing.T, db v1.DB) []string {
	t.Helper()
	return read(t, v1.NewFluentDB(db).Select("vessel_routes").OrderByAsc("id"), "id", "status", "total")
}

// An OR in the caller's condition stays inside the join: only joined rows can
// match, in SELECT, UPDATE and DELETE.
func TestOrStaysInsideTheJoin(t *testing.T) {
	either := cdt.NewOr().Conditions(
		cdt.Compare(cdt.Col("s.points"), ">", 100),
		cdt.Compare(cdt.Col("vessel_routes.total"), ">", 0),
	)
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()

		onEither := stopsOfRoute
		onEither.On = cdt.NewOr().Conditions(cdt.IsNull("s.id"), cdt.IsNotNull("s.points"))
		assert.Equal(t, []string{"1|1", "1|2", "3|3"}, read(t, fdb.Select("vessel_routes").
			ColumnAs("vessel_routes.id", "route").ColumnAs("s.id", "stop").
			Join(onEither).OrderByAsc("vessel_routes.id").OrderByAsc("s.id"), "route", "stop"))

		_, err := fdb.Update("vessel_routes").Set("total", 99).Join(stopsOfRoute).Where(either).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|99", "2|open|20", "3|done|99", "4|done|40"}, routes(t, db))

		_, err = fdb.Delete().From("vessel_routes").Join(stopsOfRoute).Where(either).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"2|open|20", "4|done|40"}, routes(t, db))
	})
}

// A joined UPDATE can set a column both tables have.
func TestJoinedUpdateSetsASharedColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		_, err := v1.NewFluentDB(db).Update("vessel_routes").Set("status", "seen").Join(stopsOfRoute).
			Where(cdt.Compare(cdt.Col("s.points"), ">", 5)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|seen|10", "2|open|20", "3|seen|30", "4|done|40"}, routes(t, db))
	})
}

// An outer join keeps the rows without a match, or is refused: PostgreSQL and
// SQLite write the join as FROM/USING, which can only be an inner join.
func TestOuterJoinInAMutation(t *testing.T) {
	outer := stopsOfRoute
	outer.Type = "LEFT"
	unmatched := cdt.IsNull("s.id")
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		_, err := fdb.Update("vessel_routes").Set("total", 0).Join(outer).Where(unmatched).Exec(ctx)
		if driver == "postgres" || driver == "sqlite" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		} else {
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|10", "2|open|0", "3|done|30", "4|done|0"}, routes(t, db))
		}
		_, err = fdb.Delete().From("vessel_routes").Join(outer).Where(unmatched).Exec(ctx)
		switch driver {
		case "postgres":
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		default:
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|10", "3|done|30"}, routes(t, db))
		}
	})
}

// Values bound in a join's ON arrive in the right place next to those of SET
// and WHERE, which come before or after it depending on the database.
func TestJoinOnBoundValues(t *testing.T) {
	on := cdt.NewOr().Conditions(
		cdt.NewAnd().Conditions(cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("vessel_routes.id")),
			cdt.Compare(cdt.Col("s.points"), "<", 6)),
		cdt.NewAnd().Conditions(cdt.Compare(cdt.Col("s.id"), "=", 4),
			cdt.Compare(cdt.Col("vessel_routes.id"), "=", 2)),
	)
	join := cdt.Join{Table: "vessel_stops", Alias: "s", On: on}
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		assert.Equal(t, []string{"1|1|x", "2|4|x"}, read(t, fdb.Select("vessel_routes").
			ColumnAs("vessel_routes.id", "route").ColumnAs("s.id", "stop").ColumnExpr(cdt.Param("x"), "mark").
			Join(join).Where(cdt.Compare(cdt.Col("vessel_routes.total"), "<", 25)).
			OrderByAsc("vessel_routes.id"), "route", "stop", "mark"))

		_, err := fdb.Update("vessel_routes").Set("status", "hit").Set("total", 7).Join(join).
			Where(cdt.Compare(cdt.Col("vessel_routes.total"), "<", 15)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|hit|7", "2|open|20", "3|done|30", "4|done|40"}, routes(t, db))
		_, err = fdb.Delete().From("vessel_routes").Join(join).
			Where(cdt.Compare(cdt.Col("vessel_routes.total"), "=", 20)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|hit|7", "3|done|30", "4|done|40"}, routes(t, db))
	})
}

// Without a qualifier, a returned column is the changed table's, also when a
// joined one has a column of that name.
func TestJoinedReturning(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" && driver != "sqlserver" {
			t.Skip("no RETURNING")
		}
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		type route struct {
			ID     int    `db:"id"`
			Status string `db:"status"`
		}
		onStop := cdt.Join{Table: "vessel_stops", Alias: "s", On: cdt.NewAnd().Conditions(
			cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("r.id")), cdt.Compare(cdt.Col("s.points"), "=", 9))}
		updated, err := fdb.Update("vessel_routes").As("r").Set("status", "seen").Join(onStop).
			Where(cdt.Compare(cdt.Col("r.total"), ">", 1)).Returning("id", "status").ExecReturning(ctx)
		require.NoError(t, err)
		rows, err := v1.ScanAll[route](ctx, updated)
		require.NoError(t, err)
		assert.Equal(t, []route{{3, "seen"}}, rows)
		deleted, err := fdb.Delete().From("vessel_routes").As("r").Join(onStop).
			Where(cdt.Compare(cdt.Col("r.total"), ">", 1)).Returning("id", "r.status").ExecReturning(ctx)
		require.NoError(t, err)
		rows, err = v1.ScanAll[route](ctx, deleted)
		require.NoError(t, err)
		assert.Equal(t, []route{{3, "seen"}}, rows)
	})
}
