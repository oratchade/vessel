package v1

import (
	"context"
	"fmt"

	"tounilab.com/vessel/db/v1/dberror"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// RawBy holds one raw statement per database it is written for, keyed by
// condition.DialectPostgres, DialectMySQL, DialectSQLite and DialectMSSQL. Leaving
// a database out says the statement is not meant for it.
type RawBy map[string]string

// For returns the statement for dialect, or an error wrapping
// dberror.ErrUnsupportedDialect when there is none. A key that names no dialect,
// such as the driver name "sqlserver", is an error on every database: its statement
// would never run.
func (r RawBy) For(dialect string) (string, error) {
	for key := range r {
		switch key {
		case cdt.DialectPostgres, cdt.DialectMySQL, cdt.DialectSQLite, cdt.DialectMSSQL:
		default:
			return "", fmt.Errorf("RawBy: %q is not a dialect", key)
		}
	}
	query, ok := r[dialect]
	if !ok {
		return "", fmt.Errorf("RawBy: %s: %w", dialect, dberror.ErrUnsupportedDialect)
	}
	return query, nil
}

// rawRunner is what QueryRawFor and ExecFor need of a driver.
type rawRunner interface {
	Dialect() string
	QueryRaw(ctx context.Context, query string, args ...any) (*RowsAdapter, error)
	Exec(ctx context.Context, query string, args ...any) (*ExecResult, error)
}

func queryRawFor(ctx context.Context, db rawRunner, by RawBy, args []any) (*RowsAdapter, error) {
	query, err := by.For(db.Dialect())
	if err != nil {
		return nil, fmt.Errorf("QueryRawFor: %w", err)
	}
	rows, err := db.QueryRaw(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("QueryRawFor: %w", err)
	}
	return rows, nil
}

func execFor(ctx context.Context, db rawRunner, by RawBy, args []any) (*ExecResult, error) {
	query, err := by.For(db.Dialect())
	if err != nil {
		return nil, fmt.Errorf("ExecFor: %w", err)
	}
	result, err := db.Exec(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("ExecFor: %w", err)
	}
	return result, nil
}

// Dialect implements DB and Tx.
func (pg *Postgres) Dialect() string { return cdt.DialectPostgres }

// QueryRawFor implements DB and Tx.
func (pg *Postgres) QueryRawFor(ctx context.Context, by RawBy, args ...any) (*RowsAdapter, error) {
	return queryRawFor(ctx, pg, by, args)
}

// ExecFor implements DB and Tx.
func (pg *Postgres) ExecFor(ctx context.Context, by RawBy, args ...any) (*ExecResult, error) {
	return execFor(ctx, pg, by, args)
}

// Dialect implements DB and Tx.
func (m *MySQL) Dialect() string { return cdt.DialectMySQL }

// QueryRawFor implements DB and Tx.
func (m *MySQL) QueryRawFor(ctx context.Context, by RawBy, args ...any) (*RowsAdapter, error) {
	return queryRawFor(ctx, m, by, args)
}

// ExecFor implements DB and Tx.
func (m *MySQL) ExecFor(ctx context.Context, by RawBy, args ...any) (*ExecResult, error) {
	return execFor(ctx, m, by, args)
}

// Dialect implements DB and Tx.
func (m *SQLITE) Dialect() string { return cdt.DialectSQLite }

// QueryRawFor implements DB and Tx.
func (m *SQLITE) QueryRawFor(ctx context.Context, by RawBy, args ...any) (*RowsAdapter, error) {
	return queryRawFor(ctx, m, by, args)
}

// ExecFor implements DB and Tx.
func (m *SQLITE) ExecFor(ctx context.Context, by RawBy, args ...any) (*ExecResult, error) {
	return execFor(ctx, m, by, args)
}

// Dialect implements DB and Tx.
func (m *MSSQL) Dialect() string { return cdt.DialectMSSQL }

// QueryRawFor implements DB and Tx.
func (m *MSSQL) QueryRawFor(ctx context.Context, by RawBy, args ...any) (*RowsAdapter, error) {
	return queryRawFor(ctx, m, by, args)
}

// ExecFor implements DB and Tx.
func (m *MSSQL) ExecFor(ctx context.Context, by RawBy, args ...any) (*ExecResult, error) {
	return execFor(ctx, m, by, args)
}
