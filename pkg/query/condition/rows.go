package condition

import (
	"fmt"
	"strings"
)

// RowLess is the row-value comparison `(a, b) < (x, y)`: true when the first
// differing pair is less, the condition for the next page of a keyset sorted
// descending on every column:
//
//	cdt.RowLess(cdt.Cols("created_at", "id"), []any{cursor.CreatedAt, cursor.ID})
//
// It is native on PostgreSQL, MySQL and SQLite, and expanded on MSSQL, which
// has no row values: `a < x OR (a = x AND b < y)`, binding a value once per
// use. Keyset columns must be NOT NULL: a NULL at the first undecided pair
// makes the comparison unknown. All columns share one direction; a keyset sorted
// in mixed directions is not covered.
func RowLess(columns []Expression, values []any) Condition {
	return rowCompare{op: "<", columns: columns, values: values}
}

// RowLessOrEqual is RowLess that also holds when every pair is equal.
func RowLessOrEqual(columns []Expression, values []any) Condition {
	return rowCompare{op: "<=", columns: columns, values: values}
}

// RowGreater is the row-value comparison `(a, b) > (x, y)`, for a keyset
// sorted ascending on every column. See RowLess.
func RowGreater(columns []Expression, values []any) Condition {
	return rowCompare{op: ">", columns: columns, values: values}
}

// RowGreaterOrEqual is RowGreater that also holds when every pair is equal.
func RowGreaterOrEqual(columns []Expression, values []any) Condition {
	return rowCompare{op: ">=", columns: columns, values: values}
}

type rowCompare struct {
	op      string
	columns []Expression
	values  []any
}

func (r rowCompare) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if len(r.columns) == 0 || len(r.columns) != len(r.values) {
		return "", nil, fmt.Errorf("row comparison: %d columns and %d values", len(r.columns), len(r.values))
	}
	for i, col := range r.columns {
		if col == nil {
			return "", nil, fmt.Errorf("row comparison column %d: %w", i, errNilCondition)
		}
	}
	switch dialect.Name() {
	case DialectMSSQL:
		sql, args, err := r.expand(dialect, 0, paramBase)
		return "(" + sql + ")", args, err
	case DialectMySQL, DialectPostgres, DialectSQLite:
		return r.native(dialect, paramBase)
	default:
		return "", nil, fmt.Errorf("%s row comparison: %w", dialect.Name(), ErrUnsupportedFeature)
	}
}

func (r rowCompare) native(dialect SQLDialect, paramBase int) (string, []any, error) {
	n := len(r.columns)
	items := make([]any, 2*n)
	for i, col := range r.columns {
		items[i], items[n+i] = col, r.values[i]
		if _, ok := col.(param); ok {
			items[i] = conditionalValue(dialect, col)
			items[n+i] = conditionalValue(dialect, r.values[i])
		}
	}
	parts := make([]string, len(items))
	var args []any
	for i, item := range items {
		sql, itemArgs, err := renderValue(dialect, item, paramBase+len(args))
		if err != nil {
			return "", nil, fmt.Errorf("row comparison: %w", err)
		}
		parts[i] = sql
		args = append(args, itemArgs...)
	}
	return "(" + strings.Join(parts[:n], ", ") + ") " + r.op + " (" + strings.Join(parts[n:], ", ") + ")", args, nil
}

// expand renders `c[i] op v[i]` for the last pair, and otherwise
// `c[i] strict v[i] OR (c[i] = v[i] AND <the rest>)`.
func (r rowCompare) expand(dialect SQLDialect, i, paramBase int) (string, []any, error) {
	op := r.op
	if i < len(r.columns)-1 {
		op = op[:1] // strict
	}
	cmp, args, err := Compare(r.columns[i], op, r.value(i)).ToSQL(dialect, paramBase)
	if err != nil || i == len(r.columns)-1 {
		return cmp, args, err
	}
	eq, eqArgs, err := Compare(r.columns[i], "=", r.value(i)).ToSQL(dialect, paramBase+len(args))
	if err != nil {
		return "", nil, err
	}
	args = append(args, eqArgs...)
	rest, restArgs, err := r.expand(dialect, i+1, paramBase+len(args))
	if err != nil {
		return "", nil, err
	}
	return cmp + " OR (" + eq + " AND (" + rest + "))", append(args, restArgs...), nil
}

// value returns the i-th value as an Expression, so a nil binds NULL rather
// than failing Compare.
func (r rowCompare) value(i int) Expression {
	if expr, ok := r.values[i].(Expression); ok {
		return expr
	}
	return Param(r.values[i])
}
