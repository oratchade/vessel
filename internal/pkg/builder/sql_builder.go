package builder

import (
	"fmt"
	"strings"

	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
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
	return q + ";", v, nil
}

// Insert implements the QueryBuilder interface.
func (b *SQLBuilder) Insert(
	table string,
	data map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := insert(b.dialect, table, data, opts)
	if err != nil {
		return "", nil, fmt.Errorf("insert %s Builder: error building insert query: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// Inserts implements the QueryBuilder interface.
func (b *SQLBuilder) Inserts(
	table string,
	data []map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	q, v, err := inserts(b.dialect, table, data, opts)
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
	q, v, err := upsert(b.dialect, table, data, upsertOpts, withoutReturning(opts))
	if err != nil {
		return "", nil, fmt.Errorf("upsert %s Builder: error building upsert query: %w", b.dialect.Name(), err)
	}
	q, err = appendInsertReturning(b.dialect, q, opts)
	if err != nil {
		return "", nil, fmt.Errorf("upsert %s Builder: error building returning clause: %w", b.dialect.Name(), err)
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
	q, v, err := upserts(b.dialect, table, data, upsertOpts, withoutReturning(opts))
	if err != nil {
		return "", nil, fmt.Errorf("upserts %s Builder: error building upsert query: %w", b.dialect.Name(), err)
	}
	q, err = appendInsertReturning(b.dialect, q, opts)
	if err != nil {
		return "", nil, fmt.Errorf("upserts %s Builder: error building returning clause: %w", b.dialect.Name(), err)
	}
	return q, v, nil
}

// withoutReturning drops Returning so it can be rendered after the conflict
// clause; the INSERT renderer would emit the invalid RETURNING ... ON CONFLICT.
func withoutReturning(opts *options.QueryOptions) *options.QueryOptions {
	if opts == nil || len(opts.Returning) == 0 {
		return opts
	}
	stripped := *opts
	stripped.Returning = nil
	return &stripped
}

func appendInsertReturning(dialect cdt.SQLDialect, query string, opts *options.QueryOptions) (string, error) {
	fragment, _, err := sqldialect.SupportedOptions(dialect, definition.QueryTypeInsert, returningOptions(opts), 0)
	if err != nil {
		return "", fmt.Errorf("render RETURNING: %w", err)
	}
	if fragment == "" {
		return query, nil
	}
	return strings.TrimSuffix(query, ";") + " " + fragment + ";", nil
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
