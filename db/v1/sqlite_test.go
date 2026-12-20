//go:build test

package v1_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/definition"
)

// TestSQLiteNewDB tests SQLite database initialization
func TestSQLiteNewDB(t *testing.T) {
	cfg := &v1.SQLiteConfig{
		FilePath: "/tmp/test.db",
	}

	assert.NotNil(t, cfg)
	assert.Equal(t, definition.DriverSQLite, cfg.Driver())
}

// TestSQLiteDSNGeneration tests SQLite DSN creation
func TestSQLiteDSNGeneration(t *testing.T) {
	testCases := []struct {
		name     string
		cfg      *v1.SQLiteConfig
		validate func(t *testing.T, dsn string)
	}{
		{
			name: "file-based database",
			cfg: &v1.SQLiteConfig{
				FilePath: "/tmp/myapp.db",
			},
			validate: func(t *testing.T, dsn string) {
				assert.Contains(t, dsn, "file:")
				assert.Contains(t, dsn, "/tmp/myapp.db")
			},
		},
		{
			name: "in-memory database",
			cfg: &v1.SQLiteConfig{
				FilePath: ":memory:",
			},
			validate: func(t *testing.T, dsn string) {
				assert.Contains(t, dsn, ":memory:")
			},
		},
		{
			name: "with cache mode",
			cfg: &v1.SQLiteConfig{
				FilePath:  "/tmp/test.db",
				CacheMode: "shared",
			},
			validate: func(t *testing.T, dsn string) {
				assert.Contains(t, dsn, "cache=shared")
			},
		},
		{
			name: "with foreign keys enabled",
			cfg: &v1.SQLiteConfig{
				FilePath:    "/tmp/test.db",
				ForeignKeys: true,
			},
			validate: func(t *testing.T, dsn string) {
				assert.Contains(t, dsn, "_pragma=foreign_keys%281%29")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			dsn := tc.cfg.DSN()
			assert.NotEmpty(t, dsn)
			tc.validate(t, dsn)
		})
	}
}

// TestSQLiteInMemory tests in-memory database configuration
func TestSQLiteInMemory(t *testing.T) {
	cfg := &v1.SQLiteConfig{
		FilePath:  ":memory:",
		CacheMode: "private",
	}
	dsn := cfg.DSN()
	assert.Contains(t, dsn, ":memory:")
	assert.Contains(t, dsn, "cache=private")
}

// TestSQLiteFilePaths tests various file path configurations
func TestSQLiteFilePaths(t *testing.T) {
	paths := []string{
		"/tmp/test.db",
		"./local.db",
		"../data/app.db",
		"/var/lib/app/data.db",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			cfg := &v1.SQLiteConfig{
				FilePath: path,
			}
			dsn := cfg.DSN()
			assert.Contains(t, dsn, path)
		})
	}
}

// TestSQLiteCacheModes tests different cache modes
func TestSQLiteCacheModes(t *testing.T) {
	modes := []string{"shared", "private", "memory"}

	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			cfg := &v1.SQLiteConfig{
				FilePath:  ":memory:",
				CacheMode: mode,
			}
			dsn := cfg.DSN()
			assert.Contains(t, dsn, "cache="+mode)
		})
	}
}

// TestSQLiteMode tests different file open modes
func TestSQLiteMode(t *testing.T) {
	modes := []string{"ro", "rw", "rwc", "memory"}

	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			cfg := &v1.SQLiteConfig{
				FilePath: ":memory:",
				Mode:     mode,
			}
			dsn := cfg.DSN()
			assert.Contains(t, dsn, "mode="+mode)
		})
	}
}

// TestSQLiteForeignKeys tests foreign key constraint configuration
func TestSQLiteForeignKeys(t *testing.T) {
	testCases := []struct {
		name     string
		enabled  bool
		expected string
	}{
		{"enabled", true, "_pragma=foreign_keys%281%29"},
		{"disabled", false, "_pragma=foreign_keys%281%29"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &v1.SQLiteConfig{
				FilePath:    "/tmp/test.db",
				ForeignKeys: tc.enabled,
			}
			dsn := cfg.DSN()
			if tc.enabled {
				assert.Contains(t, dsn, tc.expected)
			} else {
				assert.NotContains(t, dsn, tc.expected)
			}
		})
	}
}

// TestSQLiteMinimal tests minimal configuration
func TestSQLiteMinimal(t *testing.T) {
	cfg := &v1.SQLiteConfig{
		FilePath: "/tmp/test.db",
	}
	dsn := cfg.DSN()
	assert.NotEmpty(t, dsn)
	assert.Contains(t, dsn, "/tmp/test.db")
}

// TestSQLiteJournal tests journal mode configuration
func TestSQLiteJournal(t *testing.T) {
	cfg := &v1.SQLiteConfig{
		FilePath: "/tmp/test.db",
	}
	dsn := cfg.DSN()
	assert.NotEmpty(t, dsn)
}

// TestSQLiteStoresTimesAsUTCText pins how a time.Time is written: one UTC
// layout, whatever the value's zone, and never Go's monotonic clock reading,
// so stored times compare as text in time order and match SQLite's own
// date functions.
func TestSQLiteStoresTimesAsUTCText(t *testing.T) {
	db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(t.TempDir(), "times.db"), MaxOpenConns: 1}, nil)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()

	_, err = db.Exec(ctx, `CREATE TABLE t (id INTEGER, ts DATETIME)`)
	require.NoError(t, err)
	paris, err := time.LoadLocation("Europe/Paris")
	require.NoError(t, err)
	values := map[int]time.Time{
		1: time.Date(2026, 12, 20, 11, 0, 0, 500_000_000, paris), // 10:00:00.5 UTC
		2: time.Date(2026, 12, 20, 10, 30, 0, 0, time.UTC),
		3: time.Now().Add(365 * 24 * time.Hour), // Add keeps the monotonic reading
	}
	for id, ts := range values {
		_, err = db.Exec(ctx, `INSERT INTO t VALUES (?, ?)`, id, ts)
		require.NoError(t, err)
	}

	rows, err := db.QueryRaw(ctx, `SELECT id, CAST(ts AS TEXT) FROM t ORDER BY ts`)
	require.NoError(t, err)
	defer rows.Close()
	var order []int
	text := map[int]string{}
	for rows.Next() {
		var id int
		var s string
		require.NoError(t, rows.Scan(&id, &s))
		order = append(order, id)
		text[id] = s
	}
	require.NoError(t, rows.Err())

	assert.Equal(t, []int{1, 2, 3}, order)
	assert.Equal(t, "2026-12-20 10:00:00.5+00:00", text[1])
	assert.Equal(t, "2026-12-20 10:30:00+00:00", text[2])
	assert.NotContains(t, text[3], "m=")
}
