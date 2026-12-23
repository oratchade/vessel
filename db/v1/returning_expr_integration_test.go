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

// ReturningExpr gives a computed value for each changed row, its bound values
// numbered after the statement's own.
func TestReturningExprAcrossDatabases(t *testing.T) {
	type row struct {
		ID    int    `db:"id"`
		Label string `db:"label"`
		Next  int    `db:"next"`
	}
	label := cdt.Coalesce(cdt.Col("note"), "none")
	next := cdt.Compare(cdt.Col("n"), "+", 1)
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_returning_expr"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, n INTEGER, note VARCHAR(20))")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })

			fdb := v1.NewFluentDB(db)
			read := func(rows *v1.RowsAdapter, err error) row {
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[row](ctx, rows)
				require.NoError(t, err)
				require.Len(t, got, 1)
				return got[0]
			}
			one := cdt.Compare(cdt.Col("id"), "=", 1)
			insert := fdb.Insert().Into(table).Values(map[string]any{"id": 1, "n": 4}).
				Returning("id").ReturningExpr(label, "label").ReturningExpr(next, "next")
			update := fdb.Update(table).Set("note", "hi").Set("n", 7).Where(one).
				Returning("id").ReturningExpr(label, "label").ReturningExpr(cdt.Param(8), "next")
			remove := fdb.Delete().From(table).Where(one).
				Returning("id").ReturningExpr(label, "label").ReturningExpr(next, "next")
			if testDB.name != "PostgreSQL" {
				_, err := insert.ExecReturning(ctx)
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				_, err = update.ExecReturning(ctx)
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				_, err = remove.ExecReturning(ctx)
				require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
				return
			}
			assert.Equal(t, row{ID: 1, Label: "none", Next: 5}, read(insert.ExecReturning(ctx)))
			assert.Equal(t, row{ID: 1, Label: "hi", Next: 8}, read(update.ExecReturning(ctx)))
			assert.Equal(t, row{ID: 1, Label: "hi", Next: 8}, read(remove.ExecReturning(ctx)))
		})
	}
}
