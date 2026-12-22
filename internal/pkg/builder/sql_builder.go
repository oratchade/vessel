package builder

import (
	"fmt"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// SQLBuilder implements QueryBuilder for any dialect; the dialect decides the
// syntax.
type SQLBuilder struct {
	dialect cdt.SQLDialect
}

// The builders of the four databases.
type (
	MSSQLQueryBuilder    = SQLBuilder
	MySQLQueryBuilder    = SQLBuilder
	PostgresQueryBuilder = SQLBuilder
	SQLiteQueryBuilder   = SQLBuilder
)

// NewMSSQLQueryBuilder returns a builder of MSSQL statements.
func NewMSSQLQueryBuilder(dialect cdt.SQLDialect) *MSSQLQueryBuilder { return &SQLBuilder{dialect} }

// NewMySQLQueryBuilder returns a builder of MySQL statements.
func NewMySQLQueryBuilder(dialect cdt.SQLDialect) *MySQLQueryBuilder { return &SQLBuilder{dialect} }

// NewPostgresQueryBuilder returns a builder of PostgreSQL statements.
func NewPostgresQueryBuilder(dialect cdt.SQLDialect) *PostgresQueryBuilder {
	return &SQLBuilder{dialect}
}

// NewSQLiteQueryBuilder returns a builder of SQLite statements.
func NewSQLiteQueryBuilder(dialect cdt.SQLDialect) *SQLiteQueryBuilder { return &SQLBuilder{dialect} }

// WithoutLocks returns b refusing every SELECT with a lock in it, for one that
// runs outside a transaction: the lock would end with the statement and protect
// nothing.
func WithoutLocks(b QueryBuilder) QueryBuilder {
	own, ok := b.(*SQLBuilder)
	if !ok {
		return b
	}
	return &SQLBuilder{cdt.WithScope(own.dialect, func(s *scope.Scope) { s.NoLocks = true })}
}

// Select implements the QueryBuilder interface.
func (b *SQLBuilder) Select(
	table string,
	columns []cdt.Expression,
	joins []cdt.Join,
	opts *options.QueryOptions,
	cond cdt.Condition,
) (string, []any, error) {
	q, v, err := Select{table, columns, joins, cond, opts}.sql(b.dialect, 1)
	if err != nil {
		return "", nil, fmt.Errorf("select %s Builder: error building select query: %w", b.dialect.Name(), err)
	}
	return q + recursionLimit(b.dialect, withOf(opts)) + ";", v, nil
}

// Insert implements the QueryBuilder interface.
func (b *SQLBuilder) Insert(
	table string,
	data map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := insertion{dialect: b.dialect, table: table, rows: oneRow(data), opts: opts}.sql()
	if err != nil {
		return "", nil, fmt.Errorf("insert %s Builder: error building insert query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// oneRow returns data as the only row, none when it is empty.
func oneRow(data map[string]any) []map[string]any {
	if len(data) == 0 {
		return nil
	}
	return []map[string]any{data}
}

// Inserts implements the QueryBuilder interface.
func (b *SQLBuilder) Inserts(
	table string,
	data []map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := insertion{dialect: b.dialect, table: table, rows: data, opts: opts}.sql()
	if err != nil {
		return "", nil, fmt.Errorf("inserts %s Builder: error building insert query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// Upsert implements the QueryBuilder interface.
func (b *SQLBuilder) Upsert(
	table string,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	if err := validateUpsert(b.dialect, upsertOpts); err != nil {
		return "", nil, fmt.Errorf("upsert %s Builder: %w", b.dialect.Name(), err)
	}
	q, v, err := insertion{
		dialect: b.dialect, table: table, rows: oneRow(data), upsert: upsertOpts, opts: opts,
	}.sql()
	if err != nil {
		return "", nil, fmt.Errorf("upsert %s Builder: error building upsert query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// Upserts implements the QueryBuilder interface.
func (b *SQLBuilder) Upserts(
	table string,
	data []map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	if err := validateUpsert(b.dialect, upsertOpts); err != nil {
		return "", nil, fmt.Errorf("upserts %s Builder: %w", b.dialect.Name(), err)
	}
	q, v, err := insertion{dialect: b.dialect, table: table, rows: data, upsert: upsertOpts, opts: opts}.sql()
	if err != nil {
		return "", nil, fmt.Errorf("upserts %s Builder: error building upsert query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// Update implements the QueryBuilder interface.
func (b *SQLBuilder) Update(
	table string,
	data map[string]any,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := update(b.dialect, table, data, joins, cond, opts)
	if err != nil {
		return "", nil, fmt.Errorf("update %s Builder: error building update query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// Delete implements the QueryBuilder interface.
func (b *SQLBuilder) Delete(
	table string,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := delete(b.dialect, table, joins, cond, opts)
	if err != nil {
		return "", nil, fmt.Errorf("delete %s Builder: error building delete query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}
