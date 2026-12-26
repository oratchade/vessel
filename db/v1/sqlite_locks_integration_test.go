//go:build integration

package v1_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

const otherProcessFile = "VESSEL_TEST_SQLITE_FILE"

// Closing a file ends every POSIX lock the process has on it, so looking at a database
// must not let another process write during a transaction of this one.
func TestSQLiteAdminKeepsLocks(t *testing.T) {
	ctx := context.Background()
	if file := os.Getenv(otherProcessFile); file != "" {
		db, err := v1.NewDB(v1.SQLiteConfig{FilePath: file}, nil)
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		_, err = db.Exec(ctx, "INSERT INTO t VALUES (2)")
		require.ErrorContains(t, err, "locked")
		return
	}
	// Each mode with the name of a file it does not keep itself.
	for mode, side := range map[string]string{"DELETE": "-shm", "WAL": "-journal"} {
		for call, run := range map[string]func(t *testing.T, own v1.DB, file string){
			"exists": func(t *testing.T, own v1.DB, _ string) {
				found, err := own.DatabaseExists(ctx, "tenant")
				require.NoError(t, err)
				require.True(t, found)
			},
			"create": func(t *testing.T, own v1.DB, _ string) {
				require.NoError(t, own.CreateDatabase(ctx, "tenant", &options.CreateDatabase{IfNotExists: true}))
			},
			"refused drop": func(t *testing.T, own v1.DB, file string) {
				require.NoError(t, os.WriteFile(file+side, []byte("independent data"), 0o600))
				require.Error(t, own.DropDatabase(ctx, "tenant", nil))
				require.NoError(t, os.Remove(file+side))
			},
		} {
			t.Run(mode+"/"+call, func(t *testing.T) {
				dir := t.TempDir()
				own, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(dir, "own.db")}, nil)
				require.NoError(t, err)
				t.Cleanup(func() { _ = own.Close() })
				file := filepath.Join(dir, "tenant.db")
				tenant, err := v1.NewDB(v1.SQLiteConfig{FilePath: file, MaxOpenConns: 1, MaxIdleConns: 1}, nil)
				require.NoError(t, err)
				t.Cleanup(func() { _ = tenant.Close() })
				rows, err := tenant.Query(ctx, "PRAGMA journal_mode = "+mode)
				require.NoError(t, err)
				require.Len(t, rows, 1)
				_, err = tenant.Exec(ctx, "CREATE TABLE t (id INTEGER)")
				require.NoError(t, err)
				tx := begin(t, tenant)
				_, err = tx.Exec(ctx, "INSERT INTO t VALUES (1)")
				require.NoError(t, err)

				run(t, own, file)

				other := exec.Command(os.Args[0], "-test.run=^TestSQLiteAdminKeepsLocks$")
				other.Env = append(os.Environ(), otherProcessFile+"="+file)
				out, err := other.CombinedOutput()
				assert.NoError(t, err, "%s", out)
				require.NoError(t, tx.Commit(ctx))
			})
		}
	}
}
