package sqldialect

import (
	"fmt"
	"strings"

	"tounilab.com/vessel/internal/pkg/operator"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// SupportedOptions builds SQL fragments for query options like ORDER BY, LIMIT, OFFSET, and RETURNING
// according to the specified query type and dialect-specific implementations.
//
//nolint:cyclop,gocognit
func SupportedOptions(
	dialect condition.SQLDialect,
	queryType definition.QueryType,
	opts *options.QueryOptions,
	paramBase int,
) (string, []any, error) {
	if opts == nil {
		return "", nil, nil
	}

	var parts []string
	var args []any
	next := paramBase

	switch queryType {
	case definition.QueryTypeSelect:
		// Build fragments in SQL-correct order: GROUP BY -> HAVING -> ORDER BY
		if len(opts.GroupBy) > 0 {
			groupDialect := condition.WithoutSubqueries(dialect)
			groups, groupArgs, err := renderExpressions(groupDialect, "GROUP BY", opts.GroupBy, next)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, fmt.Sprintf("%s %s", dialect.Operator(operator.GroupBy), strings.Join(groups, ", ")))
			args = append(args, groupArgs...)
			next += len(groupArgs)
		}

		if opts.HavingCondition != nil {
			having, havingArgs, err := opts.HavingCondition.ToSQL(dialect, next)
			if err != nil {
				return "", nil, fmt.Errorf("HAVING condition: %w", err)
			}
			parts = append(parts, fmt.Sprintf("%s %s", dialect.Operator(operator.Having), having))
			args = append(args, havingArgs...)
			next += len(havingArgs)
		}

		if len(opts.OrderBy) > 0 {
			orderByFragments, orderArgs, err := getOrderByFragment(dialect, opts.OrderBy, next)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, fmt.Sprintf(
				"%s %s",
				dialect.Operator(operator.OrderBy),
				strings.Join(orderByFragments, ", "),
			))
			args = append(args, orderArgs...)
			next += len(orderArgs)
		}

		// LIMIT/OFFSET (tail) should appear after ORDER BY/HAVING/GROUP BY.
		// MSSQL requires OFFSET before FETCH (limit), so handle dialect-specific ordering.
		switch dialect.Name() {
		case condition.DialectMSSQL:
			// MSSQL requires ORDER BY when using OFFSET/FETCH pagination.
			if (opts.Offset != nil || opts.Limit != nil) && len(opts.OrderBy) == 0 {
				return "", nil, fmt.Errorf("MSSQL pagination requires ORDER BY clause")
			}
			if opts.Offset != nil {
				parts = append(parts, formatOperator(dialect, dialect.Operator(operator.Offset), next))
				args = append(args, *opts.Offset)
				next++
			} else if opts.Limit != nil {
				parts = append(parts, "OFFSET 0 ROWS")
			}
			if opts.Limit != nil {
				parts = append(parts, formatOperator(dialect, dialect.Operator(operator.Limit), next))
				args = append(args, *opts.Limit)
			}
		default:
			if opts.Limit != nil {
				parts = append(parts, formatOperator(dialect, dialect.Operator(operator.Limit), next))
				args = append(args, *opts.Limit)
				next++
			}
			if opts.Offset != nil {
				parts = append(parts, formatOperator(dialect, dialect.Operator(operator.Offset), next))
				args = append(args, *opts.Offset)
			}
		}
	case definition.QueryTypeInsert, definition.QueryTypeUpdate, definition.QueryTypeDelete:
		if len(opts.Returning) > 0 {
			op := dialect.Operator(operator.Returning)
			if op == "" {
				return "", nil, nil
			}
			returning, err := returningFragments(dialect, queryType, opts.Returning)
			if err != nil {
				return "", nil, err
			}
			parts = append(parts, fmt.Sprintf("%s %s", op, strings.Join(returning, ", ")))
		}
		if queryType == definition.QueryTypeUpdate || queryType == definition.QueryTypeDelete {
			if len(opts.OrderBy) > 0 {
				orderByFragments, orderArgs, err := getOrderByFragment(dialect, opts.OrderBy, next)
				if err != nil {
					return "", nil, err
				}
				parts = append(parts, fmt.Sprintf(
					"%s %s",
					dialect.Operator(operator.OrderBy),
					strings.Join(orderByFragments, ", "),
				))
				args = append(args, orderArgs...)
				next += len(orderArgs)
			}
			if opts.Limit != nil {
				parts = append(parts, formatOperator(dialect, dialect.Operator(operator.Limit), next))
				args = append(args, *opts.Limit)
			}
		}
	}

	return strings.Join(parts, " "), args, nil
}

func getOrderByFragment(
	dialect condition.SQLDialect, orderBy []options.OrderBy, next int,
) ([]string, []any, error) {
	orderByFragments := make([]string, 0, len(orderBy))
	var args []any
	for i, order := range orderBy {
		direction, err := normalizeOrderDirection(order.Direction)
		if err != nil {
			return nil, nil, err
		}
		if order.Expr == nil {
			return nil, nil, fmt.Errorf("ORDER BY entry %d has no expression", i)
		}
		fragment, keyArgs, err := orderKey(dialect, order, direction, next)
		if err != nil {
			return nil, nil, err
		}
		orderByFragments = append(orderByFragments, fragment)
		args = append(args, keyArgs...)
		next += len(keyArgs)
	}
	return orderByFragments, args, nil
}

// orderKey renders one ORDER BY entry. NULLS FIRST/LAST is native on
// PostgreSQL and SQLite; MySQL and MSSQL get a CASE key on the same
// expression first, so the expression is rendered, and bound, twice.
func orderKey(dialect condition.SQLDialect, order options.OrderBy, direction string, next int) (string, []any, error) {
	key, args, err := order.Expr.ToSQL(dialect, next)
	if err != nil {
		return "", nil, fmt.Errorf("ORDER BY: %w", err)
	}
	nulls := strings.ToUpper(strings.TrimSpace(order.Nulls))
	switch nulls {
	case "":
		return key + " " + direction, args, nil
	case "FIRST", "LAST":
	default:
		return "", nil, fmt.Errorf("invalid ORDER BY nulls %q, must be FIRST or LAST", order.Nulls)
	}
	switch dialect.Name() {
	case condition.DialectPostgres, condition.DialectSQLite:
		return key + " " + direction + " NULLS " + nulls, args, nil
	case condition.DialectMySQL, condition.DialectMSSQL:
		// Emulate NULL placement with a leading CASE key.
	default:
		return "", nil, fmt.Errorf("%s NULL placement: %w", dialect.Name(), condition.ErrUnsupportedFeature)
	}
	first, last := "0", "1"
	if nulls == "LAST" {
		first, last = last, first
	}
	again, againArgs, err := order.Expr.ToSQL(dialect, next+len(args))
	if err != nil {
		return "", nil, fmt.Errorf("ORDER BY: %w", err)
	}
	return "CASE WHEN (" + key + ") IS NULL THEN " + first + " ELSE " + last + " END, " + again + " " + direction,
		append(args, againArgs...), nil
}

// renderExpressions renders a clause's entries in order, numbering their
// placeholders from next.
func renderExpressions(
	dialect condition.SQLDialect, clause string, exprs []condition.Expression, next int,
) ([]string, []any, error) {
	out := make([]string, len(exprs))
	var args []any
	for i, expr := range exprs {
		if expr == nil {
			return nil, nil, fmt.Errorf("%s entry %d is nil", clause, i)
		}
		sql, exprArgs, err := expr.ToSQL(dialect, next)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", clause, err)
		}
		out[i] = sql
		args = append(args, exprArgs...)
		next += len(exprArgs)
	}
	return out, args, nil
}

// returningFragments renders RETURNING/OUTPUT entries. The builders place
// this clause where its arguments could not be numbered (MSSQL's OUTPUT
// precedes VALUES and SET), so an entry with arguments is refused rather
// than bound out of order. OUTPUT names a pseudo-table (inserted, deleted)
// before each column, so it takes plain columns only.
func returningFragments(
	dialect condition.SQLDialect, queryType definition.QueryType, exprs []condition.Expression,
) ([]string, error) {
	prefix := getPrefix(dialect, queryType)
	out := make([]string, len(exprs))
	for i, expr := range exprs {
		if expr == nil {
			return nil, fmt.Errorf("RETURNING entry %d is nil", i)
		}
		column, isColumn := expr.(condition.Column)
		if prefix != "" && !isColumn {
			return nil, fmt.Errorf(
				"%s OUTPUT entry %d: only columns can be returned: %w",
				dialect.Name(), i, condition.ErrUnsupportedFeature,
			)
		}
		sql, args, err := expr.ToSQL(dialect, 1)
		if err != nil {
			return nil, fmt.Errorf("RETURNING: %w", err)
		}
		if len(args) > 0 {
			return nil, fmt.Errorf("RETURNING entry %d cannot carry arguments", i)
		}
		out[i] = prefix + sql
		if strings.Contains(column.Name(), ".") { // a joined table's, not the changed one's
			out[i] = sql
		}
	}
	return out, nil
}

// normalizeOrderDirection validates an ORDER BY direction and returns its
// canonical uppercase form. An empty direction defaults to ASC. Any value
// other than ASC or DESC is rejected so it cannot be concatenated raw into
// the generated SQL. This holds for every entry point (fluent API, direct DB
// calls, and manager queries), not just callers that pre-validate options.
func normalizeOrderDirection(direction string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(direction)) {
	case "", "ASC":
		return "ASC", nil
	case "DESC":
		return "DESC", nil
	default:
		return "", fmt.Errorf("invalid ORDER BY direction %q, must be ASC or DESC", direction)
	}
}

// getPrefix returns the prefix to use for column names in RETURNING/OUTPUT clauses
// based on the query type (e.g., "inserted." for INSERT, "deleted." for DELETE).
func getPrefix(dialect condition.SQLDialect, qt definition.QueryType) string {
	if dialect.Name() != condition.DialectMSSQL {
		return ""
	}
	switch qt {
	case definition.QueryTypeInsert, definition.QueryTypeUpdate:
		return "inserted."
	case definition.QueryTypeDelete:
		return "deleted."
	default:
		return ""
	}
}

// formatOperator formats an operator string with a placeholder, treating operators
// containing '%' as format strings (e.g., "OFFSET %s ROWS" for MSSQL).
func formatOperator(
	dialect condition.SQLDialect,
	op string,
	paramBase int,
) string {
	ph := dialect.Placeholder(paramBase)
	if strings.Contains(op, "%") {
		// treat operator as format string (e.g. "OFFSET %s ROWS")
		return fmt.Sprintf(op, ph)
	}

	return fmt.Sprintf("%s %s", op, ph)
}
