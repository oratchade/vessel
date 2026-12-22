package builder

import (
	"fmt"
	"sort"
	"strings"

	cdt "tounilab.com/vessel/pkg/query/condition"
)

// setClauses renders "column = value" assignments in sorted column order,
// numbering placeholders from paramBase. A target other than "" qualifies each
// assigned column.
func setClauses(dialect cdt.SQLDialect, target string, data map[string]any, paramBase int) (string, []any, error) {
	columns := make([]string, 0, len(data))
	for col := range data {
		columns = append(columns, col)
	}
	sort.Strings(columns)

	if target != "" {
		target = dialect.QuoteIdentifier(target) + "."
	}
	index := paramBase
	sets, values := make([]string, 0, len(columns)), make([]any, 0, len(columns))
	for _, col := range columns {
		placeholder, args, err := bindValue(dialect, data[col], index)
		if err != nil {
			return "", nil, fmt.Errorf("column %q: %w", col, err)
		}
		sets = append(sets, target+dialect.QuoteIdentifier(col)+" = "+placeholder)
		values = append(values, args...)
		index += len(args)
	}
	return strings.Join(sets, ", "), values, nil
}

// bindValue renders value as the placeholder at index, or in place when it is
// a cdt.Expression (a trusted cdt.RawExpr included), numbering that
// expression's own placeholders from index. Callers advance their placeholder
// index by len(args).
func bindValue(dialect cdt.SQLDialect, value any, index int) (string, []any, error) {
	expr, ok := value.(cdt.Expression)
	if !ok {
		return dialect.Placeholder(index), []any{value}, nil
	}
	sql, args, err := expr.ToSQL(dialect, index)
	if err != nil {
		return "", nil, fmt.Errorf("value: %w", err)
	}
	return sql, args, nil
}
