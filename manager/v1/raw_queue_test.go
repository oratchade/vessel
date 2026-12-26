//go:build test

package v1

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/condition"
)

func TestQueryRawForBoundsQueueWait(t *testing.T) {
	previous := defaultTimeout
	defaultTimeout = 50 * time.Millisecond
	t.Cleanup(func() { defaultTimeout = previous })
	entry, worker, stop := newReturningTestEntry(&db.SQLITE{}, false)
	t.Cleanup(stop)
	counter, err := NewAtomicWrapCounter(1)
	require.NoError(t, err)
	entry.readQueue, entry.readWorkerIdx = []*dbEntryWorker{worker}, counter
	entry.lifecycle.store(lifecycleStarted)
	dm := &DBManager{readOnlyEntries: map[string]*DBEntry{entry.name: entry}}
	dm.lifecycle.store(lifecycleStarted)
	for range cap(worker.queue) {
		worker.queue <- &Query{}
	}
	watchdog := time.AfterFunc(time.Second, stop)
	defer watchdog.Stop()
	_, err = dm.QueryRawFor(context.Background(), db.RawBy{condition.DialectSQLite: "SELECT 1"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
