//go:build integration

package v1_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

type dropBarrier struct {
	v1.Logger
	failed chan struct{}
	resume chan struct{}
	once   sync.Once
	ctx    context.Context
}

// Pause after SQL Server rejects the DROP and before the recovery query.
func (b *dropBarrier) Error(_ string, _ ...any) {
	b.once.Do(func() {
		close(b.failed)
		select {
		case <-b.resume:
		case <-b.ctx.Done():
		}
	})
}

func TestConcurrentRefusedDropsRestoreAccess(t *testing.T) {
	for _, entry := range fluentMatrixDatabases() {
		if entry.driver != "sqlserver" {
			continue
		}
		db := connectFluentMatrixDB(t, entry)
		t.Cleanup(func() { _ = db.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		const name, snapshot = "vessel_overlap", "vessel_overlap_snapshot"
		dropAtEnd(t, db, snapshot, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		_, err := db.Exec(ctx, `DECLARE @sql nvarchar(max) = (SELECT 'CREATE DATABASE `+snapshot+` ON (NAME = [`+name+
			`], FILENAME = ''' + physical_name + '.ss'') AS SNAPSHOT OF `+name+`' FROM `+name+`.sys.database_files WHERE type = 0);
 EXEC (@sql)`)
		require.NoError(t, err)
		start := func() func() {
			barrier := &dropBarrier{Logger: v1.NewSlogAdapter(slog.New(slog.DiscardHandler)), failed: make(chan struct{}), resume: make(chan struct{}), ctx: ctx}
			client, err := v1.NewDB(entry.cfg, barrier)
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			done := make(chan error, 1)
			go func() { done <- client.DropDatabase(ctx, name, &options.DropDatabase{IfExists: true, Force: true}) }()
			select {
			case <-barrier.failed:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			return func() { close(barrier.resume); require.Error(t, <-done) }
		}
		// A caller outside Vessel can still overlap our application lock.
		_, err = db.Exec(ctx, "ALTER DATABASE "+name+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+name)
		require.ErrorContains(t, err, "snapshot")
		finishSecond := start()
		_, err = db.Exec(ctx, "ALTER DATABASE "+name+" SET MULTI_USER")
		require.NoError(t, err)
		finishSecond()
		rows, err := db.Query(ctx, "SELECT user_access_desc AS mode FROM sys.databases WHERE name = @p1", name)
		require.NoError(t, err)
		require.Equal(t, "MULTI_USER", rows[0]["mode"])
	}
}
