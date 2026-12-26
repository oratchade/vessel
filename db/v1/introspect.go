package v1

import (
	"context"
	"fmt"

	cdt "tounilab.com/vessel/pkg/query/condition"
)

// Column describes one column of a table or view.
type Column struct {
	Name string

	// Type is the database's own name for the type, without a length or precision:
	// "character varying" on PostgreSQL is "varchar" on the others.
	Type string

	// Nullable is false when the column never holds NULL, as a primary key. SQLite
	// accepts NULL in a primary key that is neither INTEGER nor declared NOT NULL,
	// unless the table is WITHOUT ROWID, and in an INTEGER PRIMARY KEY DESC.
	Nullable bool
}

func tableExistsSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: `SELECT 1 AS found FROM pg_class AS c JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relname = $1::text AND c.relkind IN ('r', 'p', 'v', 'm', 'f')`,
		cdt.DialectMySQL: `SELECT 1 AS found FROM information_schema.tables
WHERE table_schema = DATABASE() AND table_name = ?`,
		cdt.DialectMSSQL: `SELECT 1 AS found FROM INFORMATION_SCHEMA.TABLES
WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = @p1`,
		cdt.DialectSQLite: `SELECT 1 AS found FROM main.sqlite_master
WHERE type IN ('table', 'view') AND name = ? COLLATE NOCASE`,
	}
}

// columnsSQL reads pg_class on PostgreSQL: information_schema leaves materialized views
// out, and tables the user has no right to. On SQLite it reads table_xinfo, because
// table_info leaves generated columns out; that also lists the hidden columns of a
// virtual table (1), and what SQLite has of its own, such as json_each. A primary key
// without an index is the row's own number, which is never NULL; "notnull" does not
// say so.
func columnsSQL() RawBy {
	return RawBy{
		cdt.DialectPostgres: `SELECT a.attname AS name, format_type(a.atttypid, NULL) AS type,
CASE WHEN a.attnotnull OR t.typnotnull OR (t.typtype = 'd' AND EXISTS (
  WITH RECURSIVE bases AS (
    SELECT typbasetype, typnotnull FROM pg_type WHERE oid = t.typbasetype
    UNION ALL
    SELECT p.typbasetype, p.typnotnull FROM pg_type p JOIN bases b ON p.oid = b.typbasetype
  )
  SELECT 1 FROM bases WHERE typnotnull
)) THEN 0 ELSE 1 END AS nullable
FROM pg_attribute AS a JOIN pg_type AS t ON t.oid = a.atttypid
JOIN pg_class AS c ON c.oid = a.attrelid JOIN pg_namespace AS n ON n.oid = c.relnamespace
WHERE n.nspname = current_schema() AND c.relname = $1::text AND c.relkind IN ('r', 'p', 'v', 'm', 'f')
AND a.attnum > 0 AND NOT a.attisdropped ORDER BY a.attnum`,
		cdt.DialectMySQL: `SELECT column_name AS name, LOWER(data_type) AS type,
CASE is_nullable WHEN 'YES' THEN 1 ELSE 0 END AS nullable
FROM information_schema.columns
WHERE table_schema = DATABASE() AND table_name = ? ORDER BY ordinal_position`,
		cdt.DialectMSSQL: `SELECT COLUMN_NAME AS name, LOWER(DATA_TYPE) AS type,
CASE IS_NULLABLE WHEN 'YES' THEN 1 ELSE 0 END AS nullable
FROM INFORMATION_SCHEMA.COLUMNS
WHERE TABLE_SCHEMA = SCHEMA_NAME() AND TABLE_NAME = @p1 ORDER BY ORDINAL_POSITION`,
		cdt.DialectSQLite: `SELECT name, LOWER(TRIM(SUBSTR(type, 1, INSTR(type || '(', '(') - 1))) AS type,
CASE WHEN "notnull" = 1 OR pk = 1 AND NOT EXISTS (SELECT 1 FROM pragma_index_list(?1, 'main') WHERE origin = 'pk')
THEN 0 ELSE 1 END AS nullable
FROM pragma_table_xinfo(?1, 'main') WHERE hidden <> 1 AND EXISTS (SELECT 1 FROM main.sqlite_master
WHERE type IN ('table', 'view') AND name = ?1 COLLATE NOCASE) ORDER BY cid`,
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
