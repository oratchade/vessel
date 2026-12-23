//go:build integration

package v1_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
)

// onEveryServer is onEveryDatabase with SQLite in a file, which has a folder to hold
// other databases.
func onEveryServer(t *testing.T, fn func(t *testing.T, db v1.DB, driver string)) {
	t.Helper()
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			if testDB.driver == "sqlite" {
				testDB.cfg = v1.SQLiteConfig{FilePath: filepath.Join(t.TempDir(), "own.db"), MaxOpenConns: 4}
			}
			db := connectFluentMatrixDB(t, testDB)
			t.Cleanup(func() { _ = db.Close() })
			fn(t, db, testDB.driver)
		})
	}
}

func ownDatabase(driver string) string {
	if driver == "sqlite" {
		return "own"
	}
	return fluentEnv(map[string]string{
		"postgres": "DB_POSTGRES_DATABASE", "mysql": "DB_MYSQL_DATABASE", "sqlserver": "DB_MSSQL_DATABASE",
	}[driver], "test_db")
}

func invalidDatabaseNames() []string {
	return []string{
		"", "a b", "a;b", `a"b`, "a'b", "a`b", "a]b", "a.b", "a/b", "../own", `a\b`, "a\n", "\na", "a\x00", "é", "a%",
		"1234567890123456789012345678901234567890123456789012345678901234", // 64 of them
	}
}

func TestDatabaseExists(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		found, err := db.DatabaseExists(ctx, ownDatabase(driver))
		require.NoError(t, err)
		assert.True(t, found)
		found, err = db.DatabaseExists(ctx, "vessel-missing_1")
		require.NoError(t, err)
		assert.False(t, found)
		for _, name := range invalidDatabaseNames() {
			_, err := db.DatabaseExists(ctx, name)
			require.ErrorContains(t, err, "invalid database name", "%q", name)
		}
	})
}

func TestDatabaseExistsNeedsAFolder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlite" {
			t.Skip("only SQLite runs in memory")
		}
		_, err := db.DatabaseExists(context.Background(), "other")
		require.ErrorIs(t, err, dberror.ErrUnsupported)
	})
}
