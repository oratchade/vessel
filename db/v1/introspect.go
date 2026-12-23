package v1

import (
	"context"
	"fmt"

	cdt "tounilab.com/vessel/pkg/query/condition"
)

// Column describes one column of a table or view.
type Column struct {
	Name string

	// Type is the database's own name for the type, in lower case and without a
	// length or precision: "character varying" on PostgreSQL is "varchar" on the
	// others, and any PostgreSQL array is "array".
	Type string

	// Nullable is false when the column refuses NULL, as a primary key does. SQLite
	// accepts NULL in a primary key that is neither INTEGER nor declared NOT NULL,
	// unless the table is WITHOUT ROWID.
	Nullable bool
}

func tableExistsSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: `SELECT 1 AS found FROM information_schema.tables
WHERE table_schema = current_schema() AND table_name = $1`,
		cdt.DialectMySQL: `SELECT 1 AS found FROM information_schema.tables
WHERE table_schema = DATABASE() AND table_name = ?`,
		cdt.DialectMSSQL: `SELECT 1 AS found FROM INFORMATION_SCHEMA.TABLES
WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = @p1`,
		cdt.DialectSQLite: `SELECT 1 AS found FROM main.sqlite_master
WHERE type IN ('table', 'view') AND name = ? COLLATE NOCASE`,
	}
}

// columnsSQL reads table_xinfo on SQLite: table_info leaves generated columns out. It
// also lists the hidden columns of a virtual table (1). A lone INTEGER primary key is
// the row's own number and refuses NULL, which "notnull" does not say.
func columnsSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: `SELECT column_name AS name, LOWER(data_type) AS type,
CASE is_nullable WHEN 'YES' THEN 1 ELSE 0 END AS nullable
FROM information_schema.columns
WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`,
		cdt.DialectMySQL: `SELECT column_name AS name, LOWER(data_type) AS type,
CASE is_nullable WHEN 'YES' THEN 1 ELSE 0 END AS nullable
FROM information_schema.columns
WHERE table_schema = DATABASE() AND table_name = ? ORDER BY ordinal_position`,
		cdt.DialectMSSQL: `SELECT COLUMN_NAME AS name, LOWER(DATA_TYPE) AS type,
CASE IS_NULLABLE WHEN 'YES' THEN 1 ELSE 0 END AS nullable
FROM INFORMATION_SCHEMA.COLUMNS
WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = @p1 ORDER BY ORDINAL_POSITION`,
		cdt.DialectSQLite: `WITH c AS (SELECT * FROM pragma_table_xinfo(?, 'main') WHERE hidden <> 1)
SELECT name, LOWER(TRIM(SUBSTR(type, 1, INSTR(type || '(', '(') - 1))) AS type,
CASE WHEN "notnull" = 1 OR pk = 1 AND UPPER(type) = 'INTEGER' AND (SELECT COUNT(*) FROM c WHERE pk > 0) = 1
THEN 0 ELSE 1 END AS nullable
FROM c ORDER BY cid`,
	}
}

func tableExists(ctx context.Context, db rawRunner, table string) (bool, error) {
	found, err := catalog[struct{ Found int }](ctx, db, tableExistsSQL(), table)
	if err != nil {
		return false, fmt.Errorf("TableExists: %w", err)
	}
	return len(found) > 0, nil
}

func columnsOf(ctx context.Context, db rawRunner, table string) ([]Column, error) {
	found, err := catalog[struct {
		Name, Type string
		Nullable   int
	}](ctx, db, columnsSQL(), table)
	if err != nil {
		return nil, fmt.Errorf("Columns: %w", err)
	}
	columns := make([]Column, len(found))
	for i, c := range found {
		columns[i] = Column{Name: c.Name, Type: c.Type, Nullable: c.Nullable == 1}
	}
	return columns, nil
}

// catalog reads the rows of a catalog query about name.
func catalog[T any](ctx context.Context, db rawRunner, by RawBy, name string) ([]T, error) {
	rows, err := queryRawFor(ctx, db, by, []any{name})
	if err != nil {
		return nil, err
	}
	return ScanRowsTo[T](ctx, rows)
}

// TableExists implements DB and Tx.
func (pg *Postgres) TableExists(ctx context.Context, table string) (bool, error) {
	return tableExists(ctx, pg, table)
}

// Columns implements DB and Tx.
func (pg *Postgres) Columns(ctx context.Context, table string) ([]Column, error) {
	return columnsOf(ctx, pg, table)
}

// TableExists implements DB and Tx.
func (m *MySQL) TableExists(ctx context.Context, table string) (bool, error) {
	return tableExists(ctx, m, table)
}

// Columns implements DB and Tx.
func (m *MySQL) Columns(ctx context.Context, table string) ([]Column, error) {
	return columnsOf(ctx, m, table)
}

// TableExists implements DB and Tx.
func (m *SQLITE) TableExists(ctx context.Context, table string) (bool, error) {
	return tableExists(ctx, m, table)
}

// Columns implements DB and Tx.
func (m *SQLITE) Columns(ctx context.Context, table string) ([]Column, error) {
	return columnsOf(ctx, m, table)
}

// TableExists implements DB and Tx.
func (m *MSSQL) TableExists(ctx context.Context, table string) (bool, error) {
	return tableExists(ctx, m, table)
}

// Columns implements DB and Tx.
func (m *MSSQL) Columns(ctx context.Context, table string) ([]Column, error) {
	return columnsOf(ctx, m, table)
}
