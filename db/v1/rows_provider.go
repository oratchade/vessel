package v1

import (
	"database/sql"
	"fmt"
	"reflect"

	"github.com/jackc/pgx/v5"
)

// RowsProvider is the contract that any rows implementation must satisfy.
// It enables support for multiple database drivers (sql.Rows, pgx.Rows) and
// allows plugins to provide custom row implementations without modifying RowsAdapter.
//
// Plugins implementing custom rows should implement all five methods with their own logic.
// The package provides built-in adapters for sql.Rows and pgx.Rows.
//
// Example for a plugin with custom rows:
//
//	type CustomRows struct { ... }
//	func (c *CustomRows) columns() ([]string, error) { ... }
//	func (c *CustomRows) next() bool { ... }
//	func (c *CustomRows) scan(dest ...any) error { ... }
//	func (c *CustomRows) close() error { ... }
//	func (c *CustomRows) err() error { ... }
type RowsProvider interface {
	columns() ([]string, error)
	next() bool
	scan(dest ...any) error
	close() error
	err() error
}

// sqlRowsProvider wraps *sql.Rows to implement RowsProvider.
type sqlRowsProvider struct {
	rows *sql.Rows
	// uuidCols marks the MSSQL UNIQUEIDENTIFIER columns, read on the first scan.
	uuidCols  []bool
	typesRead bool
}

func (s *sqlRowsProvider) columns() ([]string, error) {
	c, err := s.rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("sqlRowsProvider.columns: %w", err)
	}
	return c, nil
}

func (s *sqlRowsProvider) next() bool {
	return s.rows.Next()
}

func (s *sqlRowsProvider) scan(dest ...any) error {
	if !s.typesRead {
		s.uuidCols = uniqueIdentifierColumns(s.rows)
		s.typesRead = true
	}
	if s.uuidCols != nil {
		wrapped := make([]any, len(dest))
		for i, d := range dest {
			wrapped[i] = d
			if i < len(s.uuidCols) && s.uuidCols[i] {
				wrapped[i] = mssqlUUID{dest: d}
			}
		}
		dest = wrapped
	}
	if err := s.rows.Scan(dest...); err != nil {
		return fmt.Errorf("sqlRowsProvider.scan: %w", err)
	}
	return nil
}

func (s *sqlRowsProvider) close() error {
	if err := s.rows.Close(); err != nil {
		return fmt.Errorf("sqlRowsProvider.close: %w", err)
	}
	return nil
}

func (s *sqlRowsProvider) err() error {
	if err := s.rows.Err(); err != nil {
		return fmt.Errorf("sqlRowsProvider.err: %w", err)
	}
	return nil
}

// uniqueIdentifierColumns reports which columns are MSSQL UNIQUEIDENTIFIER,
// or nil when none is (and on every other database).
func uniqueIdentifierColumns(rows *sql.Rows) []bool {
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil // rows.Scan reports the same failure
	}
	var cols []bool
	for i, t := range types {
		if t.DatabaseTypeName() == "UNIQUEIDENTIFIER" {
			if cols == nil {
				cols = make([]bool, len(types))
			}
			cols[i] = true
		}
	}
	return cols
}

// mssqlUUID scans an MSSQL UNIQUEIDENTIFIER into dest. The driver returns SQL
// Server's byte order, the first three groups little-endian, which read as
// text is a different UUID; it is reordered here so every destination sees
// what a PostgreSQL uuid gives: canonical lowercase text, a Scanner fed that
// text, or [16]byte in network order for an any.
type mssqlUUID struct{ dest any }

func (m mssqlUUID) Scan(src any) error {
	b, ok := src.([]byte)
	if !ok || len(b) != 16 {
		return scanNull(m.dest, src)
	}
	u := [16]byte{b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6]}
	copy(u[8:], b[8:])
	switch d := m.dest.(type) {
	case *string:
		*d = uuidString(u)
	case *[]byte:
		*d = append([]byte(nil), u[:]...)
	case *any:
		*d = u
	case sql.Scanner:
		if err := d.Scan(uuidString(u)); err != nil {
			return fmt.Errorf("mssqlUUID: %w", err)
		}
	default:
		return setFieldFromValue(reflect.ValueOf(m.dest).Elem(), u)
	}
	return nil
}

// scanNull stores a NULL the way database/sql would: nil for a pointer,
// slice or interface, the Scanner's own answer, an error for anything else.
func scanNull(dest, src any) error {
	if src != nil {
		return fmt.Errorf("mssqlUUID: unexpected UNIQUEIDENTIFIER value %T", src)
	}
	if sc, ok := dest.(sql.Scanner); ok {
		if err := sc.Scan(nil); err != nil {
			return fmt.Errorf("mssqlUUID: %w", err)
		}
		return nil
	}
	v := reflect.ValueOf(dest).Elem()
	switch v.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Interface:
		v.SetZero()
		return nil
	default:
		return fmt.Errorf("mssqlUUID: converting NULL to %s is unsupported", v.Type())
	}
}

// pgxRowsProvider wraps pgx.Rows to implement RowsProvider.
type pgxRowsProvider struct {
	rows pgx.Rows
}

func (p *pgxRowsProvider) columns() ([]string, error) {
	fds := p.rows.FieldDescriptions()
	cols := make([]string, len(fds))
	for i, fd := range fds {
		cols[i] = fd.Name
	}
	return cols, nil
}

func (p *pgxRowsProvider) next() bool {
	return p.rows.Next()
}

func (p *pgxRowsProvider) scan(dest ...any) error {
	if err := p.rows.Scan(dest...); err != nil {
		return fmt.Errorf("pgxRowsProvider.scan: %w", err)
	}
	return nil
}

func (p *pgxRowsProvider) close() error {
	p.rows.Close()
	return nil
}

func (p *pgxRowsProvider) err() error {
	if err := p.rows.Err(); err != nil {
		return fmt.Errorf("pgxRowsProvider.err: %w", err)
	}
	return nil
}
