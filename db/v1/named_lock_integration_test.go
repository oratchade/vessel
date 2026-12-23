//go:build integration

package v1_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// free reports whether another transaction could take key now.
func free(t *testing.T, db v1.DB, key string) bool {
	t.Helper()
	tx, err := db.Begin(context.Background())
	require.NoError(t, err)
	defer func() { require.NoError(t, tx.Rollback(context.Background())) }()
	granted, err := tx.TryLockNamed(context.Background(), key)
	require.NoError(t, err)
	return granted
}

func TestNamedLock(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		long := strings.Repeat("k", 300)
		keys := []string{"tenant:1", long + "a", `it's "é"\`}
		for name, end := range map[string]func(tx v1.Tx) error{
			"commit":   func(tx v1.Tx) error { return tx.Commit(ctx) },
			"rollback": func(tx v1.Tx) error { return tx.Rollback(ctx) },
		} {
			holder, err := db.Begin(ctx)
			require.NoError(t, err)
			for _, key := range keys {
				require.NoError(t, holder.LockNamed(ctx, key))
				require.NoError(t, holder.LockNamed(ctx, key), "again")
				granted, err := holder.TryLockNamed(ctx, key)
				require.NoError(t, err)
				assert.True(t, granted)
			}
			if driver != "sqlite" {
				for _, key := range keys {
					assert.False(t, free(t, db, key), key)
				}
				assert.True(t, waits(t, db, func(ctx context.Context, tx v1.Tx) error { return tx.LockNamed(ctx, keys[0]) }))
			}
			for _, other := range []string{"tenant:2", "Tenant:1", long + "b"} {
				assert.True(t, free(t, db, other), other)
			}
			require.NoError(t, end(holder))
			for _, key := range keys {
				assert.True(t, free(t, db, key), "after %s: %s", name, key)
			}
		}

		tx := begin(t, db)
		require.Error(t, tx.LockNamed(ctx, ""))
		_, err := tx.TryLockNamed(ctx, "")
		require.Error(t, err)
	})
}

// The waiting transaction gets the lock after the holder's commit, and sees
// what that wrote.
func TestNamedLockSerialises(t *testing.T) {
	onLockingDatabases(t, func(t *testing.T, db v1.DB, _ string) {
		ctx := context.Background()
		add := func(pause time.Duration) error {
			return db.WithTransaction(ctx, func(tx v1.Tx) error {
				if err := tx.LockNamed(ctx, "total"); err != nil {
					return err
				}
				row, err := jobs(tx, 1).Column("total").OrderByAsc("id").One(ctx)
				if err != nil {
					return err
				}
				time.Sleep(pause)
				var total int
				if _, err := fmt.Sscan(fmt.Sprint(row["total"]), &total); err != nil {
					return err
				}
				_, err = v1.NewFluentDB(tx).Update("vessel_jobs").Set("total", total+1).
					Where(cdt.Compare(cdt.Col("id"), "=", 1)).Exec(ctx)
				return err
			})
		}
		done := make(chan error, 5)
		for range cap(done) {
			go func() { done <- add(10 * time.Millisecond) }()
		}
		for range cap(done) {
			require.NoError(t, <-done)
		}
		assert.Equal(t, []string{"15"},
			read(t, v1.NewFluentDB(db).Select("vessel_jobs", "total").Limit(1).OrderByAsc("id"), "total"))
	})
}

// A transaction whose context ends is rolled back by database/sql, which puts
// the connection back in the pool; a lock must not stay with it.
func TestNamedLockIsReleasedWhenTheContextEnds(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		ctx, cancel := context.WithCancel(context.Background())
		tx, err := db.Begin(ctx)
		require.NoError(t, err)
		require.NoError(t, tx.LockNamed(ctx, "abandoned"))
		cancel()
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		if driver == "postgres" { // pgx leaves it to the caller
			_ = tx.Rollback(ctx)
		}
		assert.Eventually(t, func() bool { return free(t, db, "abandoned") }, 3*time.Second, 20*time.Millisecond)
	})
}

// A context that ends while MySQL commits a transaction with a named lock does
// not make a commit that succeeded look like one that failed: the caller would
// do the work again.
func TestNamedLockCommitReportsWhatHappened(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			t.Skip("only MySQL commits and then gives the lock back")
		}
		fillTable(t, db, "vessel_commits", "id INTEGER PRIMARY KEY")
		failed, stored := map[int]bool{}, map[int]bool{}
		const rounds = 100
		for id := range rounds {
			ctx, cancel := context.WithCancel(context.Background())
			tx, err := db.Begin(ctx)
			require.NoError(t, err)
			require.NoError(t, tx.LockNamed(ctx, "commits"))
			_, err = v1.NewFluentDB(tx).Insert().Into("vessel_commits").Set("id", id).Exec(ctx)
			require.NoError(t, err)
			stop := time.AfterFunc(time.Duration(id)*20*time.Microsecond, cancel)
			failed[id] = tx.Commit(ctx) != nil
			stop.Stop()
			cancel()
		}
		time.Sleep(50 * time.Millisecond) // a cancelled transaction rolls back on its own
		rows, err := v1.NewFluentDB(db).Select("vessel_commits", "id").Get(context.Background())
		require.NoError(t, err)
		for _, row := range rows {
			stored[int(row["id"].(int64))] = true //nolint:forcetypeassert // a driver returning anything else fails the test
		}
		for id := range rounds {
			assert.Equal(t, !failed[id], stored[id], "commit %d", id)
		}
	})
}

func TestMySQLConcurrentNamedLocks(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			return
		}
		tx := begin(t, db)
		keys := []string{"concurrent-a", "concurrent-b"}
		done := make(chan error, len(keys))
		for _, key := range keys {
			go func() { done <- tx.LockNamed(context.Background(), key) }()
		}
		for range keys {
			require.NoError(t, <-done)
		}
		require.NoError(t, tx.Rollback(context.Background()))
		for _, key := range keys {
			assert.True(t, free(t, db, key), key)
		}
	})
}

func TestMySQLQueuedNamedLockHonorsDeadline(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "mysql" {
			return
		}
		ctx := context.Background()
		holder, waiter := begin(t, db), begin(t, db)
		require.NoError(t, holder.LockNamed(ctx, "held"))
		waiting := make(chan error, 1)
		go func() { waiting <- waiter.LockNamed(ctx, "held") }()
		defer func() {
			require.NoError(t, holder.Rollback(ctx))
			require.NoError(t, <-waiting)
		}()
		require.Eventually(t, func() bool {
			rows, err := db.Query(ctx, "SELECT ID FROM information_schema.PROCESSLIST WHERE INFO LIKE 'SELECT GET_LOCK(%'")
			return err == nil && len(rows) > 0
		}, 2*time.Second, 10*time.Millisecond)
		short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := waiter.TryLockNamed(short, "other")
			done <- err
		}()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.DeadlineExceeded)
		case <-time.After(time.Second):
			t.Fatal("30ms deadline still blocked after 1s")
		}
	})
}
