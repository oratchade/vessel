//go:build integration

package v1_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

func TestSQLiteCreateRefusesUnusableExistingFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(dir, "own.db")}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, os.Symlink("missing", filepath.Join(dir, "link.db")))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "directory.db"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "text.db"), []byte("not a database"), 0o600))
	for _, name := range []string{"link", "directory", "text"} {
		t.Run(name, func(t *testing.T) {
			found, err := db.DatabaseExists(ctx, name)
			require.False(t, found)
			require.Error(t, err)
			require.Error(t, db.CreateDatabase(ctx, name, &options.CreateDatabase{IfNotExists: true}))
		})
	}
}
