//go:build integration

package tests

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/manager/v1/config"
	"tounilab.com/vessel/pkg/query/options"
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

func TestIntegration_ManagerCreatesAndDropsADatabase(t *testing.T) {
	const name = "vessel_managed"
	force := &options.DropDatabase{IfExists: true, Force: true}
	for _, testDB := range getFilteredDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			dm, _ := startIntegrationManager(t, testDB, func(entry *config.ConfigEntry) {
				if entry.SQLite != nil {
					entry.SQLite = &v1.SQLiteConfig{FilePath: filepath.Join(t.TempDir(), "own.db")}
				}
			})
			ctx := context.Background()
			require.NoError(t, dm.DropDatabase(ctx, name, force))
			t.Cleanup(func() { _ = dm.DropDatabase(ctx, name, force) })
			for _, want := range []bool{true, false} {
				if want {
					require.NoError(t, dm.CreateDatabase(ctx, name, nil))
				} else {
					require.NoError(t, dm.DropDatabase(ctx, name, nil))
				}
				found, err := dm.DatabaseExists(ctx, name)
				require.NoError(t, err)
				assert.Equal(t, want, found)
			}
			require.ErrorContains(t, dm.CreateDatabase(ctx, "a;b", nil), "invalid database name")
			dm.Stop()
			require.Error(t, dm.DropDatabase(ctx, name, force))
		})
	}
}
