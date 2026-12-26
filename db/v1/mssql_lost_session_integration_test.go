//go:build integration

package v1_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

// The session that closed the database to everyone can be lost before it reopens it.
func TestRefusedDropRestoresAccessAfterItsSessionIsLost(t *testing.T) {
	for _, entry := range fluentMatrixDatabases() {
		if entry.driver != "sqlserver" {
			continue
		}
		db := connectFluentMatrixDB(t, entry)
		t.Cleanup(func() { _ = db.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		const name, snapshot = "vessel_lost", "vessel_lost_snapshot"
		dropAtEnd(t, db, snapshot, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		_, err := db.Exec(ctx, `DECLARE @sql nvarchar(max) = (SELECT 'CREATE DATABASE `+snapshot+` ON (NAME = [`+name+
			`], FILENAME = ''' + physical_name + '.ss'') AS SNAPSHOT OF `+name+`' FROM `+name+`.sys.database_files WHERE type = 0);
 EXEC (@sql)`)
		require.NoError(t, err)

		barrier := &dropBarrier{
			Logger: v1.NewSlogAdapter(slog.New(slog.DiscardHandler)),
			failed: make(chan struct{}), resume: make(chan struct{}), ctx: ctx,
		}
		client, err := v1.NewDB(entry.cfg, barrier)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		done := make(chan error, 1)
		go func() { done <- client.DropDatabase(ctx, name, &options.DropDatabase{Force: true}) }()
		select {
		case <-barrier.failed:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		_, err = db.Exec(ctx, `DECLARE @kill nvarchar(max) = (SELECT CONCAT('KILL ', request_session_id) FROM sys.dm_tran_locks
WHERE resource_type = 'APPLICATION' AND resource_description LIKE '%vessel.drop.`+name+`%');
IF @kill IS NULL THROW 50000, 'no session holds the lock', 1; EXEC (@kill)`)
		close(barrier.resume)
		require.NoError(t, err)

		err = <-done
		require.ErrorContains(t, err, "snapshot")
		require.NotContains(t, err.Error(), "SINGLE_USER mode")
		rows, err := db.Query(ctx, "SELECT user_access_desc AS mode FROM sys.databases WHERE name = @p1", name)
		require.NoError(t, err)
		require.Equal(t, "MULTI_USER", rows[0]["mode"])
	}
}
