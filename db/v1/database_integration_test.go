//go:build integration

package v1_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/pkg/query/options"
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

// dropAtEnd leaves the server as it was, whatever the test did.
func dropAtEnd(t *testing.T, db v1.DB, names ...string) {
	t.Helper()
	drop := func() {
		for _, name := range names {
			require.NoError(t, db.DropDatabase(context.Background(), name, &options.DropDatabase{IfExists: true, Force: true}))
		}
	}
	drop()
	t.Cleanup(drop)
}

func exists(t *testing.T, db v1.DB, name string) bool {
	t.Helper()
	found, err := db.DatabaseExists(context.Background(), name)
	require.NoError(t, err)
	return found
}

// connectTo opens the database called name on db's server.
func connectTo(t *testing.T, db v1.DB, driver, name string) v1.DB {
	t.Helper()
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.driver != driver {
			continue
		}
		switch cfg := testDB.cfg.(type) {
		case v1.PostgresConfig:
			cfg.Database = name
			testDB.cfg = cfg
		case v1.MysqlConfig:
			cfg.Database = name
			testDB.cfg = cfg
		case v1.MSSQLConfig:
			cfg.Database = name
			testDB.cfg = cfg
		case v1.SQLiteConfig:
			testDB.cfg = v1.SQLiteConfig{FilePath: filepath.Join(sqliteFolder(t, db), name+".db")}
		}
		other, err := v1.NewDB(testDB.cfg, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = other.Close() })
		return other
	}
	t.Fatal("no such driver: " + driver)
	return nil
}

func sqliteFolder(t *testing.T, db v1.DB) string {
	t.Helper()
	rows, err := db.Query(context.Background(), "SELECT file FROM pragma_database_list WHERE name = 'main'")
	require.NoError(t, err)
	file, ok := rows[0]["file"].(string)
	require.True(t, ok)
	return filepath.Dir(file)
}

func TestCreateAndDropDatabase(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		// Without quotes a hyphen, a leading digit or a keyword is a syntax error.
		for _, name := range []string{"vessel-Tenant_1", "1vessel", "select"} {
			dropAtEnd(t, db, name)
			require.False(t, exists(t, db, name), name)
			require.Error(t, db.DropDatabase(ctx, name, nil), name)
			require.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{IfExists: true}), name)

			require.NoError(t, db.CreateDatabase(ctx, name, nil), name)
			assert.True(t, exists(t, db, name), name)
			require.Error(t, db.CreateDatabase(ctx, name, nil), name)
			require.Error(t, db.CreateDatabase(ctx, name, &options.CreateDatabase{}), name)

			other := connectTo(t, db, driver, name)
			_, err := other.Exec(ctx, "CREATE TABLE kept (id INTEGER)")
			require.NoError(t, err)
			require.NoError(t, db.CreateDatabase(ctx, name, &options.CreateDatabase{IfNotExists: true}), name)
			found, err := other.TableExists(ctx, "kept")
			require.NoError(t, err)
			assert.True(t, found, "IfNotExists leaves the database alone")
			require.NoError(t, other.Close())

			require.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{Force: true}), name)
			assert.False(t, exists(t, db, name), name)
			require.NoError(t, db.CreateDatabase(ctx, name, nil), name)
			found, err = connectTo(t, db, driver, name).TableExists(ctx, "kept")
			require.NoError(t, err)
			assert.False(t, found, "a new database is empty")
		}
	})
}

func TestDropDatabaseInUse(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		const name = "vessel_in_use"
		dropAtEnd(t, db, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		other := connectTo(t, db, driver, name)
		_, err := other.Exec(ctx, "CREATE TABLE work (id INTEGER)")
		require.NoError(t, err)
		tx := begin(t, other)
		_, err = tx.Exec(ctx, "INSERT INTO work VALUES (1)")
		require.NoError(t, err)

		if driver == "postgres" || driver == "sqlserver" {
			// They refuse after 5 and 20 seconds; without a session it takes none.
			short, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			require.Error(t, db.DropDatabase(short, name, &options.DropDatabase{IfExists: true}))
			assert.True(t, exists(t, db, name))
		}
		if driver == "mysql" { // it waits for the transaction
			require.NoError(t, tx.Rollback(ctx))
		}
		require.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{Force: true}))
		assert.False(t, exists(t, db, name))
	})
}

func TestDropDatabaseRefusesItsOwn(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		name := ownDatabase(driver)
		for _, opts := range []*options.DropDatabase{nil, {}, {IfExists: true, Force: true}} {
			require.ErrorContains(t, db.DropDatabase(ctx, name, opts), "own database")
		}
		assert.True(t, exists(t, db, name))
		_, err := connectTo(t, db, driver, name).Exec(ctx, "SELECT 1") // still open to others
		require.NoError(t, err)
	})
}

func TestDatabaseNamesAreChecked(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, _ string) {
		ctx := context.Background()
		for _, name := range invalidDatabaseNames() {
			require.ErrorContains(t, db.CreateDatabase(ctx, name, nil), "invalid database name", "%q", name)
			require.ErrorContains(t, db.DropDatabase(ctx, name, nil), "invalid database name", "%q", name)
		}
	})
}

// Several processes creating one tenant at once all succeed.
func TestCreateDatabaseTogether(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, _ string) {
		const name = "vessel_together"
		dropAtEnd(t, db, name)
		done := make(chan error, 4)
		for range cap(done) {
			go func() {
				done <- db.CreateDatabase(context.Background(), name, &options.CreateDatabase{IfNotExists: true})
			}()
		}
		for range cap(done) {
			require.NoError(t, <-done)
		}
		assert.True(t, exists(t, db, name))
	})
}

func TestSQLiteDropsOnlyDatabases(t *testing.T) {
	ctx := context.Background()
	folder := t.TempDir()
	db, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(folder, "own")}, nil) // no extension
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(ctx, "CREATE TABLE t (id INTEGER)")
	require.NoError(t, err)
	write := func(name, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(folder, name), []byte(content), 0o600))
	}
	write("LICENSE", "some terms, longer than a header")
	write("short", "x")
	require.NoError(t, os.Mkdir(filepath.Join(folder, "folder"), 0o700))
	require.NoError(t, os.Link(filepath.Join(folder, "own"), filepath.Join(folder, "alias")))
	require.NoError(t, os.Symlink("own", filepath.Join(folder, "link")))
	for _, name := range []string{"LICENSE", "short", "folder", "alias", "link"} {
		require.Error(t, db.DropDatabase(ctx, name, &options.DropDatabase{IfExists: true, Force: true}), name)
		assert.FileExists(t, filepath.Join(folder, "LICENSE"))
		_, err := os.Stat(filepath.Join(folder, name))
		require.NoError(t, err, name)
	}

	require.NoError(t, db.CreateDatabase(ctx, "gone", nil))
	// WAL version 3007000, rollback journal magic and a cleared shared index.
	write("gone-wal", "\x37\x7f\x06\x82\x00\x2d\xe2\x18")
	write("gone-journal", "\xd9\xd5\x05\xf9\x20\xa1\x63\xd7")
	write("gone-shm", "\x00\x00\x00\x00\x00\x00\x00\x00")
	require.NoError(t, db.DropDatabase(ctx, "gone", nil))
	left, err := filepath.Glob(filepath.Join(folder, "gone*"))
	require.NoError(t, err)
	assert.Empty(t, left)

	// Dropping "main" would remove "main-wal", which could then be a database, or ours.
	for _, name := range []string{"main-wal", "main-shm", "main-journal", "main-WAL"} {
		require.ErrorContains(t, db.CreateDatabase(ctx, name, nil), "beside another database", name)
	}
	side, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(folder, "main-wal")}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = side.Close() })
	_, err = side.Exec(ctx, "CREATE TABLE t (id INTEGER)")
	require.NoError(t, err)
	require.Error(t, side.DropDatabase(ctx, "main", &options.DropDatabase{IfExists: true}))
	assert.FileExists(t, filepath.Join(folder, "main-wal"))

	// Without its own file it cannot tell which one that is. A connection that is kept
	// does not make the file again.
	folder = t.TempDir()
	kept, err := v1.NewDB(v1.SQLiteConfig{FilePath: filepath.Join(folder, "own"), MaxOpenConns: 1, MaxIdleConns: 1}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = kept.Close() })
	_, err = kept.Exec(ctx, "CREATE TABLE t (id INTEGER)")
	require.NoError(t, err)
	require.NoError(t, kept.CreateDatabase(ctx, "other", nil))
	require.NoError(t, os.Remove(filepath.Join(folder, "own")))
	require.Error(t, kept.DropDatabase(ctx, "other", &options.DropDatabase{IfExists: true}))
	assert.FileExists(t, filepath.Join(folder, "other"))
}

// A forced drop closes the database to everyone first, and can still be refused.
func TestDropDatabaseRefusedReopensIt(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlserver" {
			t.Skip("the others drop in one step")
		}
		ctx := context.Background()
		const name, snapshot = "vessel_kept", "vessel_kept_snapshot"
		dropAtEnd(t, db, snapshot, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		_, err := db.Exec(ctx, `DECLARE @sql nvarchar(max) = (SELECT 'CREATE DATABASE `+snapshot+` ON (NAME = [' + name +
			'], FILENAME = ''' + physical_name + '.ss'') AS SNAPSHOT OF `+name+`' FROM `+name+`.sys.database_files WHERE type = 0);
			EXEC (@sql)`)
		require.NoError(t, err)

		err = db.DropDatabase(ctx, name, &options.DropDatabase{Force: true})
		require.ErrorContains(t, err, "snapshot")
		rows, err := db.Query(ctx, "SELECT user_access_desc AS mode FROM sys.databases WHERE name = @p1", name)
		require.NoError(t, err)
		assert.Equal(t, []map[string]any{{"mode": "MULTI_USER"}}, rows)
		require.NoError(t, db.DropDatabase(ctx, snapshot, nil))
	})
}

// The clients of a running application reconnect while the drop is under way. MSSQL
// ended the drop rather than a client in about one of four, so there are eight.
func TestDropDatabaseInUseByAnApplication(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" && driver != "sqlserver" {
			t.Skip("Force changes nothing")
		}
		ctx := context.Background()
		var drops sync.WaitGroup
		for i := range 8 {
			name := "vessel_busy_" + strconv.Itoa(i)
			dropAtEnd(t, db, name)
			require.NoError(t, db.CreateDatabase(ctx, name, nil))
			other := connectTo(t, db, driver, name)
			_, err := other.Exec(ctx, "SELECT 1")
			require.NoError(t, err)
			running, stop := context.WithCancel(ctx)
			t.Cleanup(stop)
			for range 4 {
				go func() {
					for running.Err() == nil {
						_, _ = other.Exec(running, "SELECT 1")
					}
				}()
			}
			drops.Go(func() {
				time.Sleep(50 * time.Millisecond)
				assert.NoError(t, db.DropDatabase(ctx, name, &options.DropDatabase{Force: true}))
				stop()
			})
		}
		drops.Wait()
	})
}

// Several processes dropping one tenant at once all succeed.
func TestDropDatabaseTogether(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, _ string) {
		const name = "vessel_drop_together"
		dropAtEnd(t, db, name)
		for _, force := range []bool{false, true} {
			require.NoError(t, db.CreateDatabase(context.Background(), name, nil))
			done := make(chan error, 4)
			for range cap(done) {
				go func() {
					done <- db.DropDatabase(context.Background(), name, &options.DropDatabase{IfExists: true, Force: force})
				}()
			}
			for range cap(done) {
				assert.NoError(t, <-done, "force: %t", force)
			}
			assert.False(t, exists(t, db, name))
		}
	})
}

// PostgreSQL marks a database whose DROP was interrupted, and lets nobody in.
func TestCreateDatabaseAfterAnInterruptedDrop(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("PostgreSQL's own state")
		}
		ctx := context.Background()
		const name = "vessel_interrupted"
		dropAtEnd(t, db, name)
		require.NoError(t, db.CreateDatabase(ctx, name, nil))
		_, err := db.Exec(ctx, "UPDATE pg_database SET datconnlimit = -2 WHERE datname = $1", name)
		require.NoError(t, err)
		err = db.CreateDatabase(ctx, name, &options.CreateDatabase{IfNotExists: true})
		require.ErrorContains(t, err, "drop it again")
		require.NoError(t, db.DropDatabase(ctx, name, nil))
		require.NoError(t, db.CreateDatabase(ctx, name, &options.CreateDatabase{IfNotExists: true}))
	})
}

// The server's message quotes the name, digits and all.
func TestDatabaseNameIsNoErrorCode(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, _ string) {
		ctx := context.Background()
		for _, name := range []string{"tenant-2", "tenant_1547", "tenant_1062", "tenant_23505"} {
			dropAtEnd(t, db, name)
			missing := db.DropDatabase(ctx, name, nil)
			require.NoError(t, db.CreateDatabase(ctx, name, nil))
			for _, err := range []error{missing, db.CreateDatabase(ctx, name, nil)} {
				require.Error(t, err)
				for _, sentinel := range []error{
					dberror.ErrQueryTimeout, dberror.ErrForeignKeyViolation, dberror.ErrDuplicateKey, dberror.ErrSyntaxError,
				} {
					assert.NotErrorIs(t, err, sentinel)
				}
			}
		}
	})
}
