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

func TestRawFor(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		ctx := context.Background()
		fillTable(t, db, "vessel_raw", "id INTEGER PRIMARY KEY, label VARCHAR(20)")
		insert := v1.RawBy{
			cdt.DialectPostgres: "INSERT INTO vessel_raw VALUES ($1, $2)",
			cdt.DialectMySQL:    "INSERT INTO vessel_raw VALUES (?, ?)",
			cdt.DialectSQLite:   "INSERT INTO vessel_raw VALUES (?, ?)",
			cdt.DialectMSSQL:    "INSERT INTO vessel_raw VALUES (@p1, @p2)",
		}
		own := v1.RawBy{
			cdt.DialectPostgres: "SELECT label, version() AS v FROM vessel_raw",
			cdt.DialectMySQL:    "SELECT label, version() AS v FROM vessel_raw",
			cdt.DialectSQLite:   "SELECT label, sqlite_version() AS v FROM vessel_raw",
			cdt.DialectMSSQL:    "SELECT label, @@VERSION AS v FROM vessel_raw",
		}
		tx := begin(t, db)
		assert.Equal(t, db.Dialect(), tx.Dialect())
		result, err := tx.ExecFor(ctx, insert, 1, "in the transaction")
		require.NoError(t, err)
		assert.Equal(t, int64(1), result.RowsAffected)
		count := func(run interface {
			QueryRawFor(ctx context.Context, by v1.RawBy, args ...any) (*v1.RowsAdapter, error)
		},
		) int {
			rows, err := run.QueryRawFor(ctx, own)
			require.NoError(t, err)
			found, err := v1.ScanRowsTo[struct{ Label, V string }](ctx, rows)
			require.NoError(t, err)
			for _, row := range found {
				assert.NotEmpty(t, row.V)
			}
			return len(found)
		}
		assert.Equal(t, 1, count(tx))
		require.NoError(t, tx.Rollback(ctx))
		assert.Equal(t, 0, count(db))
		_, err = db.ExecFor(ctx, insert, 2, "outside")
		require.NoError(t, err)
		assert.Equal(t, 1, count(db))
	})
}
