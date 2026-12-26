//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

func TestMSSQLForceDropWaitsForOtherOwner(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlserver" {
			t.Skip("MSSQL only")
		}
		ctx := context.Background()
		const name = "vessel_drop_wait"
		dropAtEnd(t, db, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		tx := begin(t, db)
		_, err := tx.Exec(ctx, "EXEC master.sys.sp_getapplock @Resource='vessel.drop.vessel_drop_wait', @LockOwner='Transaction', @LockMode='Exclusive'")
		require.NoError(t, err)
		short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		defer cancel()
		err = db.DropDatabase(short, name, &options.DropDatabase{Force: true, IfExists: true})
		require.Error(t, err)
		require.True(t, exists(t, db, name))
		require.NoError(t, tx.Rollback(ctx))
		require.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{Force: true}))
	})
}
