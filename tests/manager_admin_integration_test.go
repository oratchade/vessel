//go:build integration

package tests

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
)

func TestIntegration_ManagerRawFor(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, raw := startIntegrationManager(t, testDB)
			ctx := context.Background()
			dialect := raw.Dialect()
			result, err := dm.ExecFor(ctx, v1.RawBy{dialect: "INSERT INTO " + managerTxTable + " (id, balance) VALUES (1, 5)"})
			require.NoError(t, err)
			assert.Equal(t, int64(1), result.RowsAffected)
			rows, err := dm.QueryRawFor(ctx, v1.RawBy{dialect: "SELECT balance FROM " + managerTxTable})
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct{ Balance int }](ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, []struct{ Balance int }{{5}}, got)
			_, err = dm.ExecFor(ctx, v1.RawBy{})
			require.ErrorIs(t, err, dberror.ErrUnsupportedDialect)
		})
	}
}
