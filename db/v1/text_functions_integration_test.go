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

type textRow struct {
	ID       int64   `db:"id"`
	Full     *string `db:"full_name"`
	Shouting string  `db:"shouting"`
}

// Lower and Upper fold beyond ASCII and Concat yields NULL for a NULL value on
// all four databases, so the folded search kavemba-api writes as
// LOWER(a || ' ' || b) finds the same rows everywhere.
func TestTextFunctionsAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_text_probe"
			text := "VARCHAR(50)"
			if testDB.name == "MSSQL" {
				text = "NVARCHAR(50)"
			}
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, first_name "+text+", last_name "+text+" NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = v1.NewFluentDB(db).Insert().Into(table).ValuesBulk([]map[string]any{
				{"id": 1, "first_name": "Élodie", "last_name": "Ñúñez"},
				{"id": 2, "first_name": "élodie", "last_name": nil},
				{"id": 4, "first_name": "Straße", "last_name": nil},
				{"id": 3, "first_name": "Ada", "last_name": "Lovelace"},
			}).Exec(ctx)
			require.NoError(t, err)

			full := cdt.Concat(cdt.Col("first_name"), " ", cdt.Col("last_name"))
			rows, err := v1.NewFluentDB(db).Select(table, "id").
				ColumnExpr(full, "full_name").
				ColumnExpr(cdt.Upper(cdt.Col("first_name")), "shouting").
				Where(cdt.Compare(cdt.Lower(cdt.Col("first_name")), "=", cdt.Lower(cdt.Param("ÉLODIE")))).
				OrderByAsc("id").GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[textRow](ctx, rows)
			require.NoError(t, err)
			name := "Élodie Ñúñez"
			assert.Equal(t, []textRow{
				{ID: 1, Full: &name, Shouting: "ÉLODIE"},
				{ID: 2, Full: nil, Shouting: "ÉLODIE"},
			}, got)

			rows, err = v1.NewFluentDB(db).Select(table, "id").
				Where(cdt.Compare(cdt.Lower(full), "LIKE", "%ñúñez%")).GetRaw(ctx)
			require.NoError(t, err)
			ids, err := v1.ScanRowsTo[struct {
				ID int64 `db:"id"`
			}](ctx, rows)
			require.NoError(t, err)
			assert.Len(t, ids, 1)

			// A column and an identical parameter must use the same case mapping.
			for _, fold := range []func(cdt.Expression) cdt.Expression{cdt.Upper, cdt.Lower} {
				names, err := v1.NewFluentDB(db).Select(table, "id").
					Where(cdt.Compare(fold(cdt.Col("first_name")), "=", fold(cdt.Param("Straße")))).Get(ctx)
				require.NoError(t, err)
				assert.Len(t, names, 1)
			}
		})
	}
}
