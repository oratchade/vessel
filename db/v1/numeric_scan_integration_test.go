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

// A decimal column, and an integer Sum, which PostgreSQL and MySQL return as
// a decimal, read into Go's number and text fields on every database.
func TestScanDecimalAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_decimal_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (price DECIMAL(12,2), units BIGINT)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (price, units) VALUES (19.99, 3)")
			require.NoError(t, err)

			rows, err := v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.Max(cdt.Col("price")), "number").
				ColumnExpr(cdt.Max(cdt.Col("price")), "text").
				ColumnExpr(cdt.Max(cdt.Coalesce(cdt.Col("price"), "0.5")), "fallback").
				ColumnExpr(cdt.Sum(cdt.Col("units")), "units").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct {
				Number   float64  `db:"number"`
				Text     string   `db:"text"`
				Fallback *float64 `db:"fallback"`
				Units    int64    `db:"units"`
			}](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.InDelta(t, 19.99, got[0].Number, 0)
			assert.Equal(t, "19.99", got[0].Text)
			assert.InDelta(t, 19.99, *got[0].Fallback, 0)
			assert.Equal(t, int64(3), got[0].Units)
		})
	}
}
