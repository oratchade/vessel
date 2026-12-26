package v1

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlitelib "modernc.org/sqlite/lib"

	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// databaseName is what every database takes, once quoted, and a file name can hold
// without leaving its folder. PostgreSQL cuts a longer name at 63 bytes.
var databaseName = regexp.MustCompile(`\A[A-Za-z0-9_-]{1,63}\z`)

func checkDatabaseName(name string) error {
	if !databaseName.MatchString(name) {
		return fmt.Errorf("invalid database name %q: use 1 to 63 letters, digits, '_' and '-'", name)
	}
	return nil
}

func databaseExistsSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: "SELECT 1 AS found FROM pg_database WHERE datname = $1",
		cdt.DialectMySQL:    "SELECT 1 AS found FROM information_schema.schemata WHERE schema_name = ?",
		cdt.DialectMSSQL:    "SELECT 1 AS found FROM sys.databases WHERE name = @p1",
	}
}

func databaseExists(ctx context.Context, db rawRunner, name string) (bool, error) {
	if err := checkDatabaseName(name); err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	found, err := catalog[struct{ Found int }](ctx, db, databaseExistsSQL(), name)
	if err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	return len(found) > 0, nil
}

// DatabaseExists implements DB.
func (pg *Postgres) DatabaseExists(ctx context.Context, name string) (bool, error) {
	return databaseExists(ctx, pg, name)
}

// DatabaseExists implements DB.
func (m *MySQL) DatabaseExists(ctx context.Context, name string) (bool, error) {
	return databaseExists(ctx, m, name)
}

// DatabaseExists implements DB.
func (m *MSSQL) DatabaseExists(ctx context.Context, name string) (bool, error) {
	return databaseExists(ctx, m, name)
}

// DatabaseExists implements DB.
func (m *SQLITE) DatabaseExists(ctx context.Context, name string) (bool, error) {
	folder, file, _, err := m.databaseFile(ctx, name)
	if err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	defer func() { _ = folder.Close() }()
	err = checkSQLiteFile(folder, file, "")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	return true, nil
}

// databaseFile returns the folder of the connection's own database, the name of the
// file there for the database called name, and the path of its own. SQLite says where
// that is: FilePath can be relative or a URI. The caller closes the folder.
func (m *SQLITE) databaseFile(ctx context.Context, name string) (folder *os.Root, file, own string, err error) {
	if err := checkDatabaseName(name); err != nil {
		return nil, "", "", err
	}
	own, err = m.mainFile(ctx)
	if err != nil {
		return nil, "", "", err
	}
	if own == "" {
		return nil, "", "", fmt.Errorf(
			"sqlite: a database in memory has no folder for others: %w", dberror.ErrUnsupported)
	}
	if filepath.Ext(own) == "" && (sqliteSideFile(name) || sqliteSideFile(filepath.Base(own))) {
		return nil, "", "", fmt.Errorf("sqlite: without a file extension, a name ending in %s is the name of "+
			"a file SQLite keeps beside another database", strings.Join(sqliteSuffixes(), ", "))
	}
	folder, err = os.OpenRoot(filepath.Dir(own))
	if err != nil {
		return nil, "", "", fmt.Errorf("sqlite: %w", err)
	}
	return folder, name + filepath.Ext(own), own, nil
}

func (m *SQLITE) mainFile(ctx context.Context) (string, error) {
	// A table named pragma_database_list can shadow the table-valued function.
	rows, err := m.QueryRaw(ctx, "PRAGMA database_list")
	if err != nil {
		return "", err
	}
	found, err := ScanRowsTo[struct{ Name, File string }](ctx, rows)
	if err != nil {
		return "", err
	}
	for _, row := range found {
		if row.Name == "main" {
			return row.File, nil
		}
	}
	return "", nil
}

// sqliteSuffixes are what SQLite adds to a database's file name for its own files.
func sqliteSuffixes() []string { return []string{"-journal", "-wal", "-shm"} }

// sqliteSideFile ignores case, as some file systems do.
func sqliteSideFile(name string) bool {
	return slices.ContainsFunc(sqliteSuffixes(), func(suffix string) bool {
		return strings.HasSuffix(strings.ToLower(name), suffix)
	})
}

var errOwnDatabase = errors.New("this connection's own database cannot be dropped")

func createDatabase(ctx context.Context, db databaseServer, name string, opts *options.CreateDatabase) error {
	if err := checkDatabaseName(name); err != nil {
		return fmt.Errorf("CreateDatabase: %w", err)
	}
	ifNotExists := opts != nil && opts.IfNotExists
	exists := func() bool {
		found, err := db.DatabaseExists(ctx, name)
		return err == nil && found
	}
	// Asked first only so that a database that is there is not logged as an error.
	if ifNotExists && exists() {
		return nil
	}
	_, err := db.Exec(ctx, "CREATE DATABASE "+db.quote(name))
	// Another caller may have created it since; the databases have no common error for that.
	if err != nil && (!ifNotExists || !exists()) {
		return fmt.Errorf("CreateDatabase: %w", err)
	}
	return nil
}

type databaseServer interface {
	rawRunner
	DatabaseExists(ctx context.Context, name string) (bool, error)
	quote(identifier string) string
}

func (pg *Postgres) quote(name string) string {
	return sqldialect.PostgresDialect{}.QuoteIdentifier(name)
}
func (m *MySQL) quote(name string) string { return sqldialect.MySQLDialect{}.QuoteIdentifier(name) }
func (m *MSSQL) quote(name string) string { return sqldialect.MSSQLDialect{}.QuoteIdentifier(name) }

// CreateDatabase implements DB.
func (pg *Postgres) CreateDatabase(ctx context.Context, name string, opts *options.CreateDatabase) error {
	if opts != nil && opts.IfNotExists {
		if err := checkDatabaseName(name); err != nil {
			return fmt.Errorf("CreateDatabase: %w", err)
		}
		// An interrupted DROP leaves the database there, and closed to everyone.
		found, err := catalog[struct{ Found int }](ctx, pg, RawBy{
			cdt.DialectPostgres: "SELECT 1 AS found FROM pg_database WHERE datname = $1 AND datconnlimit = -2",
		}, name)
		if err != nil {
			return fmt.Errorf("CreateDatabase: %w", err)
		}
		if len(found) > 0 {
			return fmt.Errorf("CreateDatabase: a DROP DATABASE of %q was interrupted: drop it again", name)
		}
	}
	return createDatabase(ctx, pg, name, opts)
}

// CreateDatabase implements DB.
func (m *MySQL) CreateDatabase(ctx context.Context, name string, opts *options.CreateDatabase) error {
	return createDatabase(ctx, m, name, opts)
}

// CreateDatabase implements DB.
func (m *MSSQL) CreateDatabase(ctx context.Context, name string, opts *options.CreateDatabase) error {
	return createDatabase(ctx, m, name, opts)
}

// CreateDatabase implements DB. An empty file is an empty SQLite database.
func (m *SQLITE) CreateDatabase(ctx context.Context, name string, opts *options.CreateDatabase) error {
	folder, file, _, err := m.databaseFile(ctx, name)
	if err != nil {
		return fmt.Errorf("CreateDatabase: %w", err)
	}
	defer func() { _ = folder.Close() }()
	created, err := folder.OpenFile(file, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) && opts != nil && opts.IfNotExists {
		if err := checkSQLiteFile(folder, file, ""); err != nil {
			return fmt.Errorf("CreateDatabase: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("CreateDatabase: %w", err)
	}
	if err := created.Close(); err != nil {
		return fmt.Errorf("CreateDatabase: %w", err)
	}
	return nil
}

// ownDatabaseSQL asks whether a name is the connection's own database, as the server
// compares names: MySQL ignores case only where its file system does. MySQL would drop
// it without a word, and MSSQL fail after the FORCE step had closed it to everyone.
func ownDatabaseSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: "SELECT 1 AS found WHERE $1 = current_database()",
		cdt.DialectMySQL: `SELECT 1 AS found FROM (SELECT ? AS name) AS asked WHERE BINARY name = BINARY DATABASE()
OR @@lower_case_table_names > 0 AND LOWER(name) = LOWER(DATABASE())`,
		cdt.DialectMSSQL: "SELECT 1 AS found WHERE DB_ID(@p1) = DB_ID()",
	}
}

// checkDrop refuses a name no database can have, and the connection's own database.
func checkDrop(ctx context.Context, db databaseServer, name string) error {
	if err := checkDatabaseName(name); err != nil {
		return err
	}
	own, err := catalog[struct{ Found int }](ctx, db, ownDatabaseSQL(), name)
	if err != nil {
		return err
	}
	if len(own) > 0 {
		return fmt.Errorf("%q: %w", name, errOwnDatabase)
	}
	return nil
}

// dropDatabase runs before, DROP DATABASE and after in one round trip, and so in one
// session.
func dropDatabase(
	ctx context.Context, db databaseServer, name string, opts *options.DropDatabase, before, after string,
) error {
	drop := "DROP DATABASE "
	if opts != nil && opts.IfExists {
		drop += "IF EXISTS "
	}
	if _, err := db.Exec(ctx, before+drop+db.quote(name)+after); err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	return nil
}

// DropDatabase implements DB.
func (pg *Postgres) DropDatabase(ctx context.Context, name string, opts *options.DropDatabase) error {
	if err := checkDrop(ctx, pg, name); err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	force := ""
	if opts != nil && opts.Force {
		force = " WITH (FORCE)"
	}
	return dropDatabase(ctx, pg, name, opts, "", force)
}

// DropDatabase implements DB.
func (m *MySQL) DropDatabase(ctx context.Context, name string, opts *options.DropDatabase) error {
	if err := checkDrop(ctx, m, name); err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	return dropDatabase(ctx, m, name, opts, "", "")
}

// DropDatabase implements DB.
func (m *MSSQL) DropDatabase(ctx context.Context, name string, opts *options.DropDatabase) error {
	if err := checkDrop(ctx, m, name); err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	var err error
	if opts != nil && opts.Force {
		err = m.forceDrop(ctx, name, opts)
	} else {
		err = dropDatabase(ctx, m, name, opts, "", "")
	}
	if err == nil || opts == nil || !opts.IfExists {
		return err
	}
	// Another caller may have dropped it since, which IF EXISTS does not cover.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), reopenTimeout)
	defer cancel()
	if found, existsErr := m.DatabaseExists(c, name); existsErr == nil && !found {
		return nil
	}
	return err
}

// forceDrop closes the database to everyone else, then drops it.
func (m *MSSQL) forceDrop(ctx context.Context, name string, opts *options.DropDatabase) error {
	var closedFrom string
	err := m.withDropLock(ctx, name, func(session *MSSQL) (err error) {
		closedFrom, err = session.dropLocked(ctx, name, opts)
		return err
	})
	if closedFrom == "" {
		return err
	}
	// The session was lost before it could reopen the database: another one does.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), reopenTimeout)
	defer cancel()
	reopenErr := m.withDropLock(c, name, func(session *MSSQL) error { return session.reopen(c, name, closedFrom) })
	if reopenErr != nil {
		return errors.Join(err, fmt.Errorf("DropDatabase: %q may still be in SINGLE_USER mode: %w", name, reopenErr))
	}
	return err
}

// withDropLock runs fn on a session that holds the lock on dropping the database. It
// serializes the access change, DROP and recovery across pools: these statements cannot
// share a transaction, so the lock belongs to the session.
func (m *MSSQL) withDropLock(ctx context.Context, name string, fn func(session *MSSQL) error) error {
	pool, ok := m.querier.(*sql.DB)
	if !ok {
		return errors.New("DropDatabase: a forced drop needs a connection pool")
	}
	conn, err := pool.Conn(ctx)
	if err != nil {
		return fmt.Errorf("DropDatabase: get session: %w", err)
	}
	defer func() {
		// End the session even on cancellation. Neither the application lock
		// nor the elevated deadlock priority may follow it back to the pool.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
	}()
	var granted int
	err = conn.QueryRowContext(ctx, `DECLARE @result int;
EXEC @result = master.sys.sp_getapplock @Resource = @p1, @LockMode = 'Exclusive',
 @LockOwner = 'Session', @LockTimeout = -1; SELECT @result`, "vessel.drop."+strings.ToLower(name)).Scan(&granted)
	if err != nil {
		return fmt.Errorf("DropDatabase: lock: %w", err)
	}
	if granted < 0 {
		return fmt.Errorf("DropDatabase: sp_getapplock returned %d", granted)
	}
	session := *m
	session.querier = conn
	return fn(&session)
}

// dropLocked returns the access mode to put back when it closed a database that lives on
// and could not reopen it.
func (m *MSSQL) dropLocked(ctx context.Context, name string, opts *options.DropDatabase) (string, error) {
	mode, err := m.accessMode(ctx, name)
	if err != nil {
		return "", fmt.Errorf("DropDatabase: %w", err)
	}
	if mode == "" { // nobody to disconnect
		return "", dropDatabase(ctx, m, name, opts, "", "")
	}
	// The clients of a running application reconnect, and MSSQL ends one side of the
	// deadlock that makes: theirs.
	err = dropDatabase(ctx, m, name, opts, "SET DEADLOCK_PRIORITY HIGH; ALTER DATABASE "+m.quote(name)+
		" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; ", "")
	// If it was already SINGLE_USER, this call changed no access mode.
	// Restoring that observation could undo another caller's recovery.
	if err == nil || mode == "SINGLE_USER" {
		return "", err
	}
	// The drop can still be refused, by a snapshot or replication, or ctx end between
	// the two: do not leave a database that lives on closed to everyone.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), reopenTimeout)
	defer cancel()
	if m.reopen(c, name, mode) != nil {
		return mode, err
	}
	return "", err
}

// reopen puts the access mode back. It only undoes the change to SINGLE_USER, never a
// later one.
func (m *MSSQL) reopen(ctx context.Context, name, mode string) error {
	_, err := m.Exec(ctx, "IF EXISTS (SELECT 1 FROM sys.databases WHERE name = @p1 AND user_access = 1) "+
		"ALTER DATABASE "+m.quote(name)+" SET "+mode, name)
	return err
}

// accessMode returns who may connect to the database, and "" when there is none.
func (m *MSSQL) accessMode(ctx context.Context, name string) (string, error) {
	found, err := catalog[struct{ Mode string }](ctx, m, RawBy{
		cdt.DialectMSSQL: "SELECT user_access_desc AS mode FROM sys.databases WHERE name = @p1",
	}, name)
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0].Mode, nil
}

const reopenTimeout = 10 * time.Second

// DropDatabase implements DB. It removes the file and the ones SQLite keeps beside it.
func (m *SQLITE) DropDatabase(ctx context.Context, name string, opts *options.DropDatabase) error {
	folder, file, own, err := m.databaseFile(ctx, name)
	if err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	defer func() { _ = folder.Close() }()
	err = removeSQLiteFile(folder, file, own)
	if errors.Is(err, fs.ErrNotExist) && opts != nil && opts.IfExists {
		return nil
	}
	if err != nil {
		return fmt.Errorf("DropDatabase: %w", err)
	}
	return nil
}

func removeSQLiteFile(folder *os.Root, file, own string) error {
	if err := checkSQLiteFile(folder, file, own); err != nil {
		return err
	}
	// Check every side file before removing any of them.
	for _, suffix := range sqliteSuffixes() {
		if err := checkSQLiteSideFile(folder, file+suffix, suffix); err != nil {
			return err
		}
	}
	// The database last: a journal left behind would be played into the next file of
	// that name.
	for _, suffix := range sqliteSuffixes() {
		if err := folder.Remove(file + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the file: %w", err)
		}
	}
	if err := folder.Remove(file); err != nil {
		return fmt.Errorf("remove the file: %w", err)
	}
	return nil
}

// checkSQLiteFile refuses the connection's own file on drop, and any non-database: when
// its own has no extension, a name can be that of any file beside it.
func checkSQLiteFile(folder *os.Root, file, own string) error {
	info, err := folder.Lstat(file)
	if err != nil {
		return fmt.Errorf("find the file: %w", err)
	}
	if own != "" {
		ownInfo, err := os.Stat(own)
		if err != nil {
			// IfExists only excuses a missing target.
			return fmt.Errorf("find this connection's file: %s", err.Error())
		}
		if os.SameFile(info, ownInfo) {
			return errOwnDatabase
		}
	}
	switch {
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a file", file)
	case info.Size() == 0:
		return nil
	case info.Size() < 512: // the smallest page; SQLite takes a file of one byte for an empty one
		return fmt.Errorf("%s is not a SQLite database", file)
	}
	return checkSQLiteHeader(filepath.Join(folder.Name(), file))
}

// checkSQLiteHeader has SQLite read the header. Closing a file ends every POSIX lock this
// process has on it, and only SQLite knows whether one of its connections needs them.
// Immutable, it takes no lock, and leaves the files beside the database alone.
func checkSQLiteHeader(path string) error {
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return fmt.Errorf("read the file: %w", err)
	}
	defer func() { _ = db.Close() }()
	var version int
	err = db.QueryRow("PRAGMA schema_version").Scan(&version)
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code() == sqlitelib.SQLITE_CORRUPT {
		return nil // a database all the same, as a crash can leave one
	}
	if err != nil {
		return fmt.Errorf("%s is not a readable SQLite database: %w", filepath.Base(path), err)
	}
	return nil
}

// A suffix alone does not distinguish a journal from an independent database.
func checkSQLiteSideFile(folder *os.Root, file, suffix string) error {
	info, err := folder.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect %s: %w", file, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", file)
	}
	if info.Size() == 0 {
		return nil
	}
	f, err := folder.Open(file)
	if err != nil {
		return fmt.Errorf("open %s: %w", file, err)
	}
	defer func() { _ = f.Close() }()
	var header [8]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || !sqliteSideHeader(suffix, header) {
		return fmt.Errorf("%s has no SQLite %s header", file, suffix)
	}
	return nil
}

func sqliteSideHeader(suffix string, header [8]byte) bool {
	const walVersion = 3007000
	switch suffix {
	case "-wal":
		return binary.BigEndian.Uint32(header[:4])&^1 == 0x377f0682 && binary.BigEndian.Uint32(header[4:]) == walVersion
	case "-shm":
		// Unlike the WAL, the shared index uses the machine's byte order.
		return binary.NativeEndian.Uint32(header[:4]) == walVersion || header == [8]byte{}
	case "-journal":
		// PERSIST mode clears the header on commit.
		return string(header[:]) == "\xd9\xd5\x05\xf9\x20\xa1\x63\xd7" || header == [8]byte{}
	}
	return false
}
