//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// When a transaction's context ends, its changes and its locks go, even while
// the pool it came from stays idle. Another pool watches, because the abandoned
// connection would clean up when it is used again.
func TestCancelledTransactionIsRolledBack(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.driver == "sqlite" {
			continue // in memory: another pool is another database
		}
		t.Run(testDB.name, func(t *testing.T) {
			db, other := connectFluentMatrixDB(t, testDB), connectFluentMatrixDB(t, testDB)
			t.Cleanup(func() { _ = other.Close() })
			fillTable(t, other, "vessel_cancelled", "id INTEGER PRIMARY KEY, n INTEGER", "(1, 1)")
			t.Cleanup(func() { _ = db.Close() }) // before the table is dropped, which waits for its locks

			for range 10 { // whether the driver finished its rollback was a race
				ctx, cancel := context.WithCancel(context.Background())
				tx, err := db.Begin(ctx)
				require.NoError(t, err)
				_, err = tx.Exec(ctx, "UPDATE vessel_cancelled SET n = 1000 WHERE id = 1")
				require.NoError(t, err)
				cancel()
				_ = tx.Rollback(ctx)

				update, stop := context.WithTimeout(context.Background(), 2*time.Second)
				_, err = other.Exec(update, "UPDATE vessel_cancelled SET n = n + 1 WHERE id = 1")
				stop()
				require.NoError(t, err)
			}
			rows, err := other.Query(context.Background(), "SELECT n FROM vessel_cancelled")
			require.NoError(t, err)
			assert.Equal(t, []string{"11"}, flatten(rows, "n"))
		})
	}
}
