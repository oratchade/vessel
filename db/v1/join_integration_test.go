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

// Two routes of four have stops; stop 4 belongs to none.
func fillRoutes(t *testing.T, db v1.DB) {
	t.Helper()
	fillTable(t, db, "vessel_routes", "id INTEGER PRIMARY KEY, status VARCHAR(20), total INTEGER",
		"(1, 'open', 10)", "(2, 'open', 20)", "(3, 'done', 30)", "(4, 'done', 40)")
	fillTable(t, db, "vessel_stops", "id INTEGER PRIMARY KEY, route_id INTEGER, status VARCHAR(20), points INTEGER",
		"(1, 1, 'late', 5)", "(2, 1, 'late', 7)", "(3, 3, 'ok', 9)", "(4, NULL, 'ok', 1)")
}

// A join of each type returns the same rows on every database, whether its
// columns are given as pairs or as a condition.
func TestJoinTypes(t *testing.T) {
	pairs := cdt.JoinCdts{{Left: "id", Right: "route_id"}}
	for _, tc := range []struct {
		joinType string
		want     []string
	}{
		{"INNER", []string{"1|1", "1|2", "3|3"}},
		{"left", []string{"1|1", "1|2", "2|NULL", "3|3", "4|NULL"}},
		{"RIGHT", []string{"1|1", "1|2", "3|3", "NULL|4"}},
	} {
		t.Run(tc.joinType, func(t *testing.T) {
			onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
				fillRoutes(t, db)
				q := func() *v1.SelectBuilder {
					return v1.NewFluentDB(db).Select("vessel_routes").
						ColumnAs("vessel_routes.id", "route").ColumnAs("s.id", "stop").
						OrderByNulls(cdt.Col("vessel_routes.id"), "ASC", v1.NullsLast).OrderByAsc("s.id")
				}
				assert.Equal(t, tc.want, read(t, q().
					Join(cdt.Join{Type: tc.joinType, Table: "vessel_stops", Alias: "s", Conditions: pairs}),
					"route", "stop"))
				assert.Equal(t, tc.want, read(t, q().JoinOn(tc.joinType, "vessel_stops", "s",
					cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("vessel_routes.id"))), "route", "stop"))
			})
		})
	}
}

// Pairs naming the same column on both sides join on every database.
func TestJoinOnTheSameColumnName(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		got := read(t, v1.NewFluentDB(db).Select("vessel_routes", "vessel_routes.id", "s.points").
			Join(cdt.Join{
				Type: "INNER", Table: "vessel_stops", Alias: "s",
				Conditions: cdt.JoinCdts{{Left: "id", Right: "id"}, {Left: "status", Right: "status"}},
			}).OrderByAsc("vessel_routes.id"), "id", "points")
		assert.Empty(t, got)
		got = read(t, v1.NewFluentDB(db).Select("vessel_routes", "s.points").
			Join(cdt.Join{
				Type: "INNER", Table: "vessel_stops", Alias: "s", Conditions: cdt.JoinCdts{{Left: "id", Right: "id"}},
			}).OrderByAsc("s.points"), "points")
		assert.Equal(t, []string{"1", "5", "7", "9"}, got)
	})
}

// FULL joins run where the database has them; MySQL does not, and says so
// when the query is built.
func TestFullJoin(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		rows, err := v1.NewFluentDB(db).Select("vessel_routes").
			ColumnAs("vessel_routes.id", "route").ColumnAs("s.id", "stop").
			JoinOn("FULL", "vessel_stops", "s", cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("vessel_routes.id"))).
			OrderByNulls(cdt.Col("vessel_routes.id"), "ASC", v1.NullsLast).OrderByAsc("s.id").
			Get(context.Background())
		if driver == "mysql" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
		require.NoError(t, err)
		assert.Equal(t, []string{"1|1", "1|2", "2|NULL", "3|3", "4|NULL", "NULL|4"}, flatten(rows, "route", "stop"))
	})
}
