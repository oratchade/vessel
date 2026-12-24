//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

type delayedFailure struct{ failed time.Time }

func (w *delayedFailure) Write([]byte) (int, error) {
	// Give the server time to enter the sleep after filling its output buffer.
	time.Sleep(100 * time.Millisecond)
	w.failed = time.Now()
	return 0, errDiskFull
}

func TestCopyToBoundsDrainAfterCancel(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		tx := begin(t, db)
		// Simulate a cancellation acknowledged on the wire while COPY keeps going.
		_, err := tx.Exec(ctx, `CREATE FUNCTION pg_temp.slow_copy() RETURNS text LANGUAGE plpgsql AS $$
 BEGIN
  PERFORM pg_sleep(7);
  RETURN 'late';
 EXCEPTION WHEN query_canceled THEN
  PERFORM pg_sleep(7);
  RETURN 'ignored';
 END $$`)
		require.NoError(t, err)
		w := &delayedFailure{}
		_, err = tx.CopyTo(ctx, w, "COPY (SELECT repeat('x',4096) FROM generate_series(1,8) UNION ALL SELECT pg_temp.slow_copy()) TO STDOUT")
		require.ErrorIs(t, err, errDiskFull)
		require.Less(t, time.Since(w.failed), 6*time.Second)
	})
}
