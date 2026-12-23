//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// An error PostgreSQL reports only once the rows are read, here a statement
// that runs too long, maps to its sentinel through every read.
func TestReadErrorsAreMapped(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("needs statement_timeout and pg_sleep")
		}
		fillTable(t, db, "vessel_slow", "id INTEGER PRIMARY KEY", "(1)")
		ctx := context.Background()
		_, err := db.Exec(ctx, "CREATE OR REPLACE VIEW vessel_slow_view AS SELECT 1 AS id, pg_sleep(5)::text AS slept")
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.Exec(ctx, "DROP VIEW vessel_slow_view") })

		slow := []cdt.Expression{cdt.RawExpr("pg_sleep(5)")}
		drain := func(rows *v1.RowsAdapter, err error) error {
			if err != nil {
				return err
			}
			_, err = v1.ScanRowsTo[struct {
				ID int `db:"id"`
			}](ctx, rows)
			return err
		}
		_, err = db.Get(ctx, "vessel_slow", []cdt.Expression{cdt.RawExpr("1 1")}, nil, nil, nil)
		require.ErrorIs(t, err, dberror.ErrSyntaxError)
		for name, run := range map[string]func(tx v1.Tx) error{
			"Get":        func(tx v1.Tx) error { _, err := tx.Get(ctx, "vessel_slow", slow, nil, nil, nil); return err },
			"GetRaw":     func(tx v1.Tx) error { return drain(tx.GetRaw(ctx, "vessel_slow", slow, nil, nil, nil)) },
			"GetByID":    func(tx v1.Tx) error { _, err := tx.GetByID(ctx, "vessel_slow_view", 1, nil, nil); return err },
			"GetByIDRaw": func(tx v1.Tx) error { return drain(tx.GetByIDRaw(ctx, "vessel_slow_view", 1, nil, nil)) },
			"Query":      func(tx v1.Tx) error { _, err := tx.Query(ctx, "SELECT pg_sleep(5)"); return err },
			"QueryRaw":   func(tx v1.Tx) error { return drain(tx.QueryRaw(ctx, "SELECT pg_sleep(5)")) },
		} {
			tx, err := db.Begin(ctx)
			require.NoError(t, err)
			_, err = tx.Exec(ctx, "SET LOCAL statement_timeout = 50")
			require.NoError(t, err)
			err = run(tx)
			require.NoError(t, tx.Rollback(ctx))
			require.ErrorIs(t, err, dberror.ErrQueryTimeout, name)
		}
	})
}
