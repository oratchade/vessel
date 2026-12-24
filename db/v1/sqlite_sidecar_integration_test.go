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

func TestSQLiteDropKeepsIndependentSideFiles(t *testing.T) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		t.Run(suffix, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(dir, "own.db")}, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			require.NoError(t, db.CreateDatabase(ctx, "other", nil))
			file := filepath.Join(dir, "other.db"+suffix)
			other, err := v1.NewDB(v1.SQLiteConfig{FilePath: file}, nil)
			require.NoError(t, err)
			_, err = other.Exec(ctx, "CREATE TABLE kept (id INTEGER)")
			require.NoError(t, err)
			require.NoError(t, other.Close())

			require.Error(t, db.DropDatabase(ctx, "other", nil))
			require.FileExists(t, file)
			require.FileExists(t, filepath.Join(dir, "other.db"))
		})
	}
}

func TestSQLiteDropRefusesUnrelatedSideFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(dir, "own.db")}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, suffix := range []string{"-wal", "-journal", "-shm"} {
		t.Run(suffix, func(t *testing.T) {
			name := "tenant" + suffix
			require.NoError(t, db.CreateDatabase(ctx, name, nil))
			path := filepath.Join(dir, name+".db")
			require.NoError(t, os.WriteFile(path+suffix, []byte("independent data"), 0o600))
			require.Error(t, db.DropDatabase(ctx, name, nil))
			require.FileExists(t, path+suffix)
			require.FileExists(t, path)
		})
	}
}
