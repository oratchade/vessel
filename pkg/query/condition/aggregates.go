package condition

import (
	"fmt"
	"strings"
	"unicode"
)

// Sum is SUM(expr). Its type follows each database: an integer sum can come
// back as a decimal on MySQL, and overflows INT on MSSQL past 2^31 where the
// others widen it.
func Sum(expr Expression) Expression { return aggregate{name: "SUM", expr: expr} }

// Min is MIN(expr).
func Min(expr Expression) Expression { return aggregate{name: "MIN", expr: expr} }

// Max is MAX(expr).
func Max(expr Expression) Expression { return aggregate{name: "MAX", expr: expr} }

// CountDistinct counts the distinct values of expr that are not NULL.
func CountDistinct(expr Expression) Expression {
	return aggregate{name: "COUNT", expr: expr, distinct: true}
}

// Avg is the mean of expr as a float on every database: MSSQL's AVG over an
// integer column is an integer, truncated.
func Avg(expr Expression) Expression { return aggregate{name: "AVG", expr: expr, float: true} }

type aggregate struct {
	name     string
	expr     Expression
	distinct bool
	float    bool
}

func (a aggregate) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	name := strings.ToLower(a.name)
	if a.expr == nil {
		return "", nil, fmt.Errorf("%s: %w", name, errNilCondition)
	}
	expr := standaloneParam(dialect, a.expr)
	if a.float {
		expr = Cast(expr, TypeFloat)
	}
	sql, args, err := expr.ToSQL(WithoutSubqueries(dialect), paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", name, err)
	}
	if a.distinct {
		sql = "DISTINCT " + sql
	}
	return a.name + "(" + sql + ")", args, nil
}

// StringAgg joins the values of expr that are not NULL with separator, as
// text: NULL over no rows. The separator is written into the SQL, as MySQL's
// SEPARATOR takes no parameter; a backslash or control character in it is
// refused, since MySQL reads a backslash as an escape.
//
//	cdt.StringAgg(cdt.Col("role"), ", ").OrderBy(cdt.Col("role"), "ASC")
func StringAgg(expr Expression, separator string) StringAggExpr {
	return StringAggExpr{expr: expr, separator: separator}
}

// StringAggExpr is a string aggregation, built by StringAgg.
type StringAggExpr struct {
	expr      Expression
	separator string
	order     Expression
	direction string
}

// OrderBy joins the values in the order of expr, "ASC" or "DESC".
func (s StringAggExpr) OrderBy(expr Expression, direction string) StringAggExpr {
	s.order, s.direction = expr, direction
	return s
}

// ToSQL renders the aggregation in the dialect's own form.
func (s StringAggExpr) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if s.expr == nil {
		return "", nil, fmt.Errorf("string agg: %w", errNilCondition)
	}
	if strings.ContainsFunc(s.separator, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return "", nil, fmt.Errorf("string agg: the separator holds a backslash or a control character")
	}
	dialect = WithoutSubqueries(dialect)
	value, args, err := Cast(s.expr, TypeText).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("string agg: %w", err)
	}
	order, orderArgs, err := s.orderBy(dialect, paramBase+len(args))
	if err != nil {
		return "", nil, err
	}
	sql := stringAgg(dialect, value, dialect.QuoteString(s.separator), order)
	if sql == "" {
		return "", nil, fmt.Errorf("%s string agg: %w", dialect.Name(), ErrUnsupportedFeature)
	}
	return sql, append(args, orderArgs...), nil
}

// stringAgg assembles the dialect's string aggregation from its rendered
// value, quoted separator and ` ORDER BY ...` clause (or "").
func stringAgg(dialect SQLDialect, value, sep, order string) string {
	switch dialect.Name() {
	case DialectMySQL:
		return "GROUP_CONCAT(" + value + order + " SEPARATOR " + sep + ")"
	case DialectSQLite:
		return "group_concat(" + value + ", " + sep + order + ")"
	case DialectMSSQL:
		if order != "" {
			order = " WITHIN GROUP (" + strings.TrimSpace(order) + ")"
		}
		return "STRING_AGG(" + value + ", N" + sep + ")" + order
	case DialectPostgres:
		return "string_agg(" + value + ", " + sep + order + ")"
	default:
		return ""
	}
}

// orderBy renders ` ORDER BY expr DIR`, or "" without an order.
func (s StringAggExpr) orderBy(dialect SQLDialect, paramBase int) (string, []any, error) {
	if s.order == nil {
		return "", nil, nil
	}
	direction := strings.ToUpper(strings.TrimSpace(s.direction))
	if direction == "" {
		direction = "ASC"
	}
	if direction != "ASC" && direction != "DESC" {
		return "", nil, fmt.Errorf("string agg: order direction %q is not ASC or DESC", s.direction)
	}
	sql, args, err := standaloneParam(dialect, s.order).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("string agg: order: %w", err)
	}
	return " ORDER BY " + sql + " " + orderDirection(dialect, direction), args, nil
}

// PostgreSQL alone sorts NULL above all non-NULL values.
func orderDirection(dialect SQLDialect, direction string) string {
	if dialect.Name() != DialectPostgres {
		return direction
	}
	if direction == "DESC" {
		return "DESC NULLS LAST"
	}
	return "ASC NULLS FIRST"
}
