package condition

import (
	"fmt"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
)

// InCondition represents a SQL IN condition (column IN (...)).
type InCondition struct {
	column   string
	operator string
	values   []any
}

// NewIn constructs an In condition builder.
func NewIn() *InCondition {
	return &InCondition{
		operator: "IN",
	}
}

// In creates a column IN (...) condition, over values or over one Query.
func In(column string, values ...any) Condition {
	return NewIn().Column(column).Values(values...)
}

// NotIn creates a column NOT IN (...) condition, over values or over one
// Query. It holds for no row when one of them is NULL; see NotExists.
func NotIn(column string, values ...any) Condition {
	return (&InCondition{operator: "NOT IN"}).Column(column).Values(values...)
}

// Column sets the column name for this In condition.
func (i *InCondition) Column(col string) *InCondition {
	i.column = col
	return i
}

// Values sets the values for this In condition.
func (i *InCondition) Values(vals ...any) *InCondition {
	i.values = vals
	return i
}

// ToSQL converts this In condition to a parameterized SQL fragment.
func (i *InCondition) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if i == nil {
		return "", nil, errNilCondition
	}
	if i.column == "" || i.operator == "" || len(i.values) == 0 {
		return "", nil, fmt.Errorf("invalid expression")
	}

	op, err := requireOperator(dialect, i.operator)
	if err != nil {
		return "", nil, err
	}

	column, err := quoteColumn(dialect, i.column)
	if err != nil {
		return "", nil, err
	}

	if q, ok := i.values[0].(Query); ok && len(i.values) == 1 {
		query, args, err := inQuery(dialect, q, paramBase)
		if err != nil {
			return "", nil, err
		}
		return fmt.Sprintf("%s %s (%s)", column, op, query), args, nil
	}
	return i.list(dialect, column, op, paramBase)
}

func (i *InCondition) list(dialect SQLDialect, column, op string, paramBase int) (string, []any, error) {
	var hasCollation bool
	if dialect.Name() == DialectSQLite {
		dialect = WithScope(dialect, func(s *scope.Scope) {
			s.Collate = func() { hasCollation = true }
		})
	}
	list := make([]string, len(i.values))
	var args []any
	for n, value := range i.values {
		sql, valueArgs, err := renderValue(dialect, value, paramBase)
		if err != nil {
			return "", nil, err
		}
		list[n] = sql
		args = append(args, valueArgs...)
		paramBase += len(valueArgs)
	}
	// SQLite compares a list under the column's collation and ignores a value's own.
	if hasCollation {
		// SQLite gives the right side of IN no type affinity, as in x = +y.
		for n, value := range i.values {
			expr, ok := value.(Expression)
			if !ok {
				continue
			}
			if c, ok := expr.(collated); ok {
				expr = c.expr
			}
			if _, bound := expr.(param); !bound {
				list[n] = "+(" + list[n] + ")"
			}
		}
		compare, join := column+" = ", " OR "
		if i.operator == "NOT IN" {
			compare, join = column+" <> ", " AND "
		}
		return compareList(list, compare, join), args, nil
	}
	return fmt.Sprintf("%s %s (%s)", column, op, strings.Join(list, ", ")), args, nil
}

// Keep long lists below SQLite's expression depth limit.
func compareList(list []string, compare, join string) string {
	if len(list) <= 32 {
		return "(" + compare + strings.Join(list, join+compare) + ")"
	}
	mid := len(list) / 2
	return "(" + compareList(list[:mid], compare, join) + join + compareList(list[mid:], compare, join) + ")"
}
