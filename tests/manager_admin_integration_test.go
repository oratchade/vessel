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

func TestIntegration_ManagerReadsTheSchema(t *testing.T) {
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, _ := startIntegrationManager(t, testDB)
			ctx := context.Background()
			found, err := dm.TableExists(ctx, managerTxTable)
			require.NoError(t, err)
			assert.True(t, found)
			columns, err := dm.Columns(ctx, managerTxTable)
			require.NoError(t, err)
			require.Len(t, columns, 2)
			assert.Equal(t, "balance", columns[1].Name)
			found, err = dm.DatabaseExists(ctx, "vessel_missing")
			if testDB.name == "SQLite" { // in memory
				require.ErrorIs(t, err, dberror.ErrUnsupported)
				return
			}
			require.NoError(t, err)
			assert.False(t, found)
		})
	}
}
