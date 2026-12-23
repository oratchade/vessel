//go:build integration

package v1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// Every value in SET is computed from the row as it was before the UPDATE,
// also from a column the same UPDATE changes.
func TestSetReadsTheOldRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		_, err := fdb.Update("vessel_routes").
			Set("status", "seen").
			Set("total", cdt.Case().When(cdt.Compare(cdt.Col("status"), "=", "open"), 1).Else(0)).
			Where(cdt.Compare(cdt.Col("id"), "<=", 3)).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|seen|1", "2|seen|1", "3|seen|0", "4|done|40"}, routes(t, db))

		// Two columns that read each other have no order that works on MySQL.
		_, err = fdb.Update("vessel_stops").Set("id", cdt.Col("points")).Set("points", cdt.Col("id")).
			Where(cdt.Compare(cdt.Col("id"), "=", 3)).Exec(ctx)
		if driver == "mysql" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
		require.NoError(t, err)
		assert.Equal(t, []string{"9|3"}, read(t, fdb.Select("vessel_stops").
			Where(cdt.Compare(cdt.Col("route_id"), "=", 3)), "id", "points"))
	})
}

// Raw SQL in SET reads the old row too, whatever way it writes the column.
func TestRawSetReadsTheOldRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		for _, raw := range []cdt.RawExpr{"points", "POINTS + 0", "COALESCE(vessel_stops.points, 0)"} {
			fillRoutes(t, db)
			_, err := fdb.Update("vessel_stops").Set("route_id", raw).Set("points", 0).
				Where(cdt.Compare(cdt.Col("id"), "=", 3)).Exec(ctx)
			require.NoError(t, err)
			assert.Equal(t, []string{"9|0"}, read(t, fdb.Select("vessel_stops").
				Where(cdt.Compare(cdt.Col("id"), "=", 3)), "route_id", "points"), string(raw))
		}
		_, err := fdb.Update("vessel_stops").Set("route_id", cdt.RawExpr("points")).Set("points", cdt.RawExpr("route_id")).
			Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(ctx)
		if driver == "mysql" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
		require.NoError(t, err)
	})
}

// An upsert's updates read the existing row the same way.
func TestUpsertReadsTheOldRow(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "sqlserver" {
			t.Skip("MSSQL has no upsert")
		}
		fillRoutes(t, db)
		_, err := v1.NewFluentDB(db).Insert().Into("vessel_routes").
			Values(map[string]any{"id": 1, "status": "seen", "total": 5}).
			OnConflict("id").DoUpdate("status").DoUpdateSet(map[string]any{
			"total": cdt.Case().When(cdt.Compare(cdt.Col("vessel_routes.status"), "=", "open"), 1).Else(0),
		}).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, "1|seen|1", routes(t, db)[0])
	})
}

func TestMySQLRawSetReadsQuotedNames(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			return
		}
		for column, quoted := range map[string]string{
			"a.b": "`a.b`", "a`b": "`a``b`", "a VALUES(n)": "`a VALUES(n)`",
		} {
			fillTable(t, db, "vessel_quoted", "id INTEGER PRIMARY KEY, "+quoted+" INTEGER, z INTEGER", "(1, 9, 0)")
			fdb := v1.NewFluentDB(db)
			_, err := fdb.Update("vessel_quoted").Set(column, 0).Set("z", cdt.RawExpr(quoted)).
				Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(context.Background())
			require.NoError(t, err)
			assert.Equal(t, []string{"9"}, read(t, fdb.Select("vessel_quoted", "z"), "z"), column)
		}
	})
}

func TestRawSetWithBackticksInText(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" && driver != "postgres" {
			return
		}
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		_, err := fdb.Update("vessel_stops").Set("points", 0).
			Set("route_id", cdt.RawExpr("LENGTH('`') + points + LENGTH('`')")).
			Where(cdt.Compare(cdt.Col("id"), "=", 3)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"11|0"}, read(t, fdb.Select("vessel_stops").
			Where(cdt.Compare(cdt.Col("id"), "=", 3)), "route_id", "points"))
	})
}

// Where a comment, an escape or a double quote hides which backtick begins a
// name, every name one of them may begin counts.
func TestMySQLRawSetWithHiddenBackticks(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			return
		}
		for _, raw := range []cdt.RawExpr{
			"/* ` */ points + LENGTH('`') - 1",
			"LENGTH(\"`\") + points - LENGTH(\"`\")",
			"LENGTH('\\'`') + points + LENGTH('`')",
			"GREATEST(1, # see x.\n points)",
			"VALUES(`a)b`) + points + LENGTH('`')",
		} {
			fillRoutes(t, db)
			fdb := v1.NewFluentDB(db)
			sql, _, err := fdb.Update("vessel_stops").Set("points", 0).Set("route_id", raw).Query()
			require.NoError(t, err)
			assert.Less(t, strings.Index(sql, "`route_id` ="), strings.Index(sql, "`points` ="), string(raw))
		}
	})
}

// A query whose alias differs only in case from the table's still reads the row
// around it.
func TestSetReadsTheOldRowThroughAnotherCase(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if !aliasesDifferByCase(t, db, driver) {
			return
		}
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		count := fdb.Select("vessel_routes").As("S").ColumnExpr(cdt.Count(cdt.Col("*")), "n").
			Where(cdt.Compare(cdt.Col("s.points"), ">", 5)).Subquery()
		_, err := fdb.Update("vessel_stops").As("s").Set("points", 0).Set("route_id", count).
			Where(cdt.Compare(cdt.Col("s.id"), "=", 3)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"4|0"}, read(t, fdb.Select("vessel_stops").
			Where(cdt.Compare(cdt.Col("id"), "=", 3)), "route_id", "points"))
	})
}

func TestRawSetReadsCurrencyColumn(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" && driver != "postgres" {
			return
		}
		fillTable(t, db, "vessel_prices", "id INTEGER PRIMARY KEY, price€ INTEGER, saved INTEGER", "(1, 9, 0)")
		fdb := v1.NewFluentDB(db)
		_, err := fdb.Update("vessel_prices").Set("price€", 0).Set("saved", cdt.RawExpr("price€")).
			Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"9"}, read(t, fdb.Select("vessel_prices", "saved"), "saved"))
	})
}
