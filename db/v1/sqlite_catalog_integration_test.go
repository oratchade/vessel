//go:build integration

package v1_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

func TestSQLiteDatabaseFolderCannotBeShadowed(t *testing.T) {
	ctx := context.Background()
	own, other := t.TempDir(), t.TempDir()
	db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(own, "own.db")}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(ctx, "CREATE TABLE pragma_database_list (name TEXT, file TEXT)")
	require.NoError(t, err)
	_, err = db.Exec(ctx, "INSERT INTO pragma_database_list VALUES ('main', ?)", filepath.Join(other, "unrelated.db"))
	require.NoError(t, err)
	require.NoError(t, db.CreateDatabase(ctx, "tenant", nil))
	require.NoFileExists(t, filepath.Join(other, "tenant.db"))
	require.FileExists(t, filepath.Join(own, "tenant.db"))
	require.NoError(t, os.WriteFile(filepath.Join(other, "tenant.db"), nil, 0o600))
	require.NoError(t, db.DropDatabase(ctx, "tenant", nil))
	require.FileExists(t, filepath.Join(other, "tenant.db"))
}
