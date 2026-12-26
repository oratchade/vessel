//go:build integration

package v1_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

func TestMSSQLDropPriority(t *testing.T) {
	for _, entry := range fluentMatrixDatabases() {
		if entry.driver != "sqlserver" {
			continue
		}
		cfg := entry.cfg.(v1.MSSQLConfig)
		cfg.MaxOpenConns = 1
		cfg.MaxIdleConns = 1
		entry.cfg = cfg
		db := connectFluentMatrixDB(t, entry)
		t.Cleanup(func() { _ = db.Close() })
		ctx := context.Background()
		const name = "vessel_priority_probe"
		dropAtEnd(t, db, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		require.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{Force: true}))
		rows, err := db.Query(ctx, "SELECT deadlock_priority AS priority FROM sys.dm_exec_sessions WHERE session_id=@@SPID")
		require.NoError(t, err)
		require.Equal(t, "0", fmt.Sprint(rows[0]["priority"]))
	}
}
