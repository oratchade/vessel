package v1

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"tounilab.com/vessel/db/v1/dberror"
	cdt "tounilab.com/vessel/pkg/query/condition"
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
	path, _, err := m.databaseFile(ctx, name)
	if err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	_, err = os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("DatabaseExists: %w", err)
	}
	return true, nil
}

// databaseFile returns the file of the database called name, which sits beside the
// connection's own and has its extension, and the connection's own. SQLite says where
// that is: FilePath can be relative or a URI.
func (m *SQLITE) databaseFile(ctx context.Context, name string) (path, own string, err error) {
	if err := checkDatabaseName(name); err != nil {
		return "", "", err
	}
	rows, err := m.QueryRaw(ctx, "SELECT file FROM pragma_database_list WHERE name = 'main'")
	if err != nil {
		return "", "", err
	}
	found, err := ScanRowsTo[struct{ File string }](ctx, rows)
	if err != nil {
		return "", "", err
	}
	if len(found) != 1 || found[0].File == "" {
		return "", "", fmt.Errorf("sqlite: a database in memory has no folder for others: %w", dberror.ErrUnsupported)
	}
	own = found[0].File
	return filepath.Join(filepath.Dir(own), name+filepath.Ext(own)), own, nil
}
