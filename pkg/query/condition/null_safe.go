package condition

import "fmt"

// NullSafeEq is true when both sides are equal or both are NULL, where `=` is
// never true beside a NULL. right is an Expression, or a value to bind; a nil
// value binds NULL.
//
//	cdt.NullSafeEq(cdt.Col("company_id"), companyID) // a nil companyID matches NULL
func NullSafeEq(left Expression, right any) Condition {
	return nullSafe{left: left, right: right}
}

// NullSafeNotEq is the negation of NullSafeEq: true when one side is NULL and
// the other is not, or both are values that differ.
func NullSafeNotEq(left Expression, right any) Condition {
	return nullSafe{left: left, right: right, not: true}
}

type nullSafe struct {
	left  Expression
	right any
	not   bool
}

func (n nullSafe) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if n.left == nil {
		return "", nil, fmt.Errorf("null-safe comparison: %w", errNilCondition)
	}
	if _, ok := n.left.(param); ok {
		n.right = conditionalValue(dialect, n.right)
	}
	left, args, err := renderValue(dialect, conditionalValue(dialect, n.left), paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("null-safe comparison: %w", err)
	}
	right, rightArgs, err := renderValue(dialect, n.right, paramBase+len(args))
	if err != nil {
		return "", nil, fmt.Errorf("null-safe comparison: %w", err)
	}
	eq, notEq := nullSafeForms(dialect.Name())
	if eq == "" {
		return "", nil, fmt.Errorf("%s null-safe comparison: %w", dialect.Name(), ErrUnsupportedFeature)
	}
	if n.not {
		eq = notEq
	}
	return fmt.Sprintf(eq, left, right), append(args, rightArgs...), nil
}

// nullSafeForms returns each dialect's null-safe equality and its negation.
func nullSafeForms(dialect string) (string, string) {
	switch dialect {
	case DialectMySQL:
		return "%s <=> %s", "NOT (%s <=> %s)"
	case DialectSQLite:
		return "%s IS %s", "%s IS NOT %s"
	case DialectPostgres, DialectMSSQL: // MSSQL has it from 2022, the version vessel tests
		return "%s IS NOT DISTINCT FROM %s", "%s IS DISTINCT FROM %s"
	default:
		return "", ""
	}
}
