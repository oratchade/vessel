//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func TestValuesTable(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		list := cdt.ValuesTable([]string{"id", "note", "n"},
			[][]any{{nil, "none", nil}, {1, "one", 1}, {3, nil, 2.5}, {9, "nine", 3}})
		on := cdt.Compare(cdt.Col("v.id"), "=", cdt.Col("r.id"))

		assert.Equal(t, []string{"1|one|1", "3|NULL|2.5"}, read(t, fdb.Select("vessel_routes", "r.id", "v.note", "v.n").
			As("r").JoinSubquery(list, "v", on).Where(cmpr("r.total", ">", 5)).OrderByAsc("r.id"), "id", "note", "n"))
		assert.Equal(t, []string{"9"}, read(t, fdb.SelectFrom(list, "v", "v.id").Where(cdt.NewAnd().Conditions(
			cdt.IsNotNull("v.id"), cdt.NotExists(fdb.Select("vessel_routes", "r.id").As("r").Where(on).Subquery()))), "id"),
			"the values no row has")
		assert.Equal(t, []string{"1", "3"}, read(t, fdb.Select("vessel_routes", "id").Where(cdt.In("id",
			fdb.Select("v", "id").Where(cdt.IsNotNull("id")).Subquery())).With("v", list).OrderByAsc("id"), "id"))
	})
}

func TestValuesTableInAChange(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		ctx := context.Background()
		totals := cdt.ValuesTable([]string{"id", "total"}, [][]any{{1, 11}, {4, 44}, {5, 55}})
		_, err := fdb.Update("vessel_routes").As("r").Set("total", cdt.Col("v.total")).
			Join(cdt.Join{Query: totals, Alias: "v", On: cdt.Compare(cdt.Col("v.id"), "=", cdt.Col("r.id"))}).
			Where(cmpr("r.status", "<>", "gone")).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|11", "2|open|20", "3|done|30", "4|done|44"}, routes(t, db))

		_, err = fdb.Insert().Into("vessel_routes").Columns("id", "total").
			FromSelect(cdt.ValuesTable([]string{"id", "total"}, [][]any{{8, 80}, {9, nil}})).Exec(ctx)
		require.NoError(t, err)
		insert := fdb.Insert().Into("vessel_routes").Columns("id", "total").FromSelect(totals).
			OnConflict("id").DoUpdate()
		if driver != "sqlserver" {
			_, err = insert.Exec(ctx)
			require.NoError(t, err)
			assert.Equal(t, []string{"1|open|11", "2|open|20", "3|done|30", "4|done|44", "5|NULL|55", "8|NULL|80", "9|NULL|NULL"},
				routes(t, db))
		}
		_, err = fdb.Delete().From("vessel_routes").Where(cdt.In("id",
			cdt.ValuesTable([]string{"id"}, [][]any{{2}, {3}, {8}}))).Exec(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|11", "4|done|44"}, routes(t, db)[:2])
	})
}

// Each column joins one of its own type.
func TestValuesTableTypes(t *testing.T) {
	const id = "0b1f7a52-6c1d-4a43-9d39-1c5f5a3f0a11"
	at := time.Date(2026, 3, 1, 10, 30, 0, 0, time.UTC)
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		types := map[string][]string{
			"postgres":  {"UUID", "TIMESTAMPTZ", "DOUBLE PRECISION", "NUMERIC(10,2)"},
			"mysql":     {"CHAR(36)", "DATETIME(6)", "DOUBLE", "DECIMAL(10,2)"},
			"sqlite":    {"TEXT", "DATETIME", "REAL", "NUMERIC"},
			"sqlserver": {"UNIQUEIDENTIFIER", "DATETIME2", "FLOAT", "DECIMAL(10,2)"},
		}[driver]
		fillTable(t, db, "vessel_typed",
			"id "+types[0]+", at "+types[1]+", ratio "+types[2]+", price "+types[3]+", code VARCHAR(20)")
		fdb := v1.NewFluentDB(db)
		row := map[string]any{"id": cdt.UUID(id), "at": at, "ratio": 1.5, "price": 12, "code": "x"}
		_, err := fdb.Insert().Into("vessel_typed").Values(row).Exec(context.Background())
		require.NoError(t, err)
		for column, value := range row {
			list := cdt.ValuesTable([]string{column}, [][]any{{nil}, {value}})
			assert.Equal(t, []string{"x"}, read(t, fdb.Select("vessel_typed", "t.code").As("t").
				JoinSubquery(list, "v", cdt.Compare(cdt.Col("v."+column), "=", cdt.Col("t."+column))), "code"), column)
		}
		_, err = fdb.Insert().Into("vessel_typed").Columns("id", "at", "ratio").FromSelect(cdt.ValuesTable(
			[]string{"id", "at", "ratio"}, [][]any{{cdt.UUID(id), at, 2}, {nil, nil, nil}})).Exec(context.Background())
		require.NoError(t, err)
	})
}

// A list may be as long as the database takes, and one value more is refused
// before it is sent.
func TestValuesTableLimit(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		most := map[string]int{"sqlserver": 2098, "sqlite": 32766, "mysql": 65535, "postgres": 65535}[driver]
		count := func(n int) (int64, error) {
			rows := make([][]any, n)
			for i := range rows {
				rows[i] = []any{i}
			}
			return v1.NewFluentDB(db).SelectFrom(cdt.ValuesTable([]string{"i"}, rows), "v").Count(context.Background())
		}
		n, err := count(most)
		require.NoError(t, err)
		assert.EqualValues(t, most, n)
		_, err = count(most + 1)
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
	})
}
