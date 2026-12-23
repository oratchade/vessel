package condition

import (
	"fmt"
	"strings"
)

// Expr represents a simple `left operator value` expression, e.g. `age > 30`.
// It implements the Condition interface and can be converted to SQL with placeholders.
type Expr struct {
	left     Expression
	operator string
	value    any
}

// NewExpr constructs an empty Expr that can be populated via fluent setters.
func NewExpr() *Expr {
	return &Expr{}
}

// Column sets the left side to a column reference. The name must be an
// identifier (`name`, `table.name`); SQL goes through ColumnRaw or Compare.
func (e *Expr) Column(col string) *Expr {
	e.left = Col(col)
	return e
}

// ColumnRaw sets the left side to a trusted SQL fragment, rendered as written.
// Only pass trusted, allowlisted SQL; never route user input into it.
func (e *Expr) ColumnRaw(sql string) *Expr {
	e.left = RawExpr(sql)
	return e
}

// Op sets the operator for this Expr condition.
func (e *Expr) Op(op string) *Expr {
	e.operator = op
	return e
}

// Value sets the value for this Expr condition.
func (e *Expr) Value(val any) *Expr {
	e.value = val
	return e
}

// isUnaryOperator returns true for SQL operators that take no value (IS NULL, IS NOT NULL).
func isUnaryOperator(op string) bool {
	upper := strings.ToUpper(strings.TrimSpace(op))
	return upper == "IS NULL" || upper == "IS NOT NULL"
}

// quoteColumn quotes a column reference, refusing anything but an identifier.
func quoteColumn(dialect SQLDialect, column string) (string, error) {
	sql, _, err := Col(column).ToSQL(dialect, 0)
	return sql, err
}

func requireOperator(dialect SQLDialect, op string) (string, error) {
	sqlOp := dialect.Operator(op)
	if strings.TrimSpace(sqlOp) == "" {
		return "", fmt.Errorf("unsupported operator %q", op)
	}
	return sqlOp, nil
}

// ToSQL converts this Expr condition to a parameterized SQL fragment.
func (e *Expr) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if e == nil {
		return "", nil, errNilCondition
	}
	if e.left == nil || e.operator == "" {
		return "", nil, fmt.Errorf("invalid expression")
	}

	op, err := requireOperator(dialect, e.operator)
	if err != nil {
		return "", nil, err
	}
	left, args, err := e.left.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("invalid expression: %w", err)
	}
	left = operand(e.left, left)

	if isUnaryOperator(e.operator) {
		return fmt.Sprintf("%s %s", left, op), args, nil
	}

	if e.value == nil {
		return "", nil, fmt.Errorf("invalid expression")
	}
	// An Expression renders in place; any other value is one bound parameter.
	right, ok := e.value.(Expression)
	if !ok {
		right = Param(e.value)
	}
	rightSQL, rightArgs, err := right.ToSQL(dialect, paramBase+len(args))
	if err != nil {
		return "", nil, fmt.Errorf("invalid expression: %w", err)
	}
	rightSQL = operand(right, rightSQL)
	return fmt.Sprintf("%s %s %s", left, op, rightSQL), append(args, rightArgs...), nil
}

// operand returns the rendered side of an Expr, parenthesised when expr is
// one of vessel's compound conditions, so it keeps its meaning beside the
// operator: `v - (w - 1)`, not `v - w - 1`. Anything else (a column, a
// parameter, a raw fragment or a caller's own Expression) is rendered as
// written: wrapping ANY(...) or a subquery would change what it means.
func operand(expr Expression, sql string) string {
	switch expr.(type) {
	case *Expr, *And, *Not, *InCondition, *Between, *insensitiveLike, nullSafe, rowCompare, exists:
		return "(" + sql + ")"
	default:
		return sql
	}
}

// renderValue renders a value of In or Between as one operand: an
// Expression in place, parenthesised when compound, and any other value as
// one bound parameter.
func renderValue(dialect SQLDialect, value any, paramBase int) (string, []any, error) {
	expr, ok := value.(Expression)
	if !ok {
		return dialect.Placeholder(paramBase), []any{value}, nil
	}
	sql, args, err := expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("invalid expression: %w", err)
	}
	return operand(expr, sql), args, nil
}
