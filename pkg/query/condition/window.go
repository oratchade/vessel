package condition

import (
	"fmt"
	"slices"
	"strings"
)

// Window is the OVER clause of a window function: rows grouped by
// PartitionBy, ordered by OrderBy. Build one with NewWindow.
type Window struct {
	partition []Expression
	order     []windowOrder
}

type windowOrder struct {
	expr      Expression
	direction string
}

// NewWindow returns an empty window: the whole result, unordered.
func NewWindow() Window { return Window{} }

// PartitionBy restarts the function for each distinct value of exprs.
func (w Window) PartitionBy(exprs ...Expression) Window {
	w.partition = append(slices.Clip(w.partition), exprs...)
	return w
}

// OrderBy orders the rows within each partition: direction is ASC or DESC.
// NULLs sort first ascending and last descending.
func (w Window) OrderBy(expr Expression, direction string) Window {
	w.order = append(slices.Clip(w.order), windowOrder{expr: expr, direction: direction})
	return w
}

// RowNumber numbers each partition's rows 1, 2, 3 in the window's order.
func RowNumber() Expression { return windowFn{name: "ROW_NUMBER"} }

// Rank numbers each partition's rows in the window's order, ties sharing a
// rank and leaving a gap after them: 1, 1, 3.
func Rank() Expression { return windowFn{name: "RANK"} }

// Lag is expr on the partition's previous row in the window's order, NULL on
// the first.
func Lag(expr Expression) Expression { return windowFn{name: "LAG", expr: expr, takesArg: true} }

// Lead is expr on the partition's next row in the window's order, NULL on
// the last.
func Lead(expr Expression) Expression { return windowFn{name: "LEAD", expr: expr, takesArg: true} }

// FirstValue is expr on the partition's first row in the window's order.
// (LAST_VALUE is not offered: its default frame ends at the current row, so
// it returns the current row's value.)
func FirstValue(expr Expression) Expression {
	return windowFn{name: "FIRST_VALUE", expr: expr, takesArg: true}
}

// Count is COUNT(expr), the number of rows where expr is not NULL;
// Count(Col("*")) counts every row.
func Count(expr Expression) Expression { return aggregate{name: "COUNT", expr: expr} }

type windowFn struct {
	name     string
	expr     Expression
	takesArg bool // LAG, LEAD and FIRST_VALUE; ROW_NUMBER and RANK take none
}

func (f windowFn) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if !f.takesArg {
		return f.name + "()", nil, nil
	}
	if f.expr == nil {
		return "", nil, fmt.Errorf("%s: %w", strings.ToLower(f.name), errNilCondition)
	}
	sql, args, err := standaloneParam(dialect, f.expr).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", strings.ToLower(f.name), err)
	}
	return f.name + "(" + sql + ")", args, nil
}

// Over applies fn over window: `fn OVER (PARTITION BY ... ORDER BY ...)`.
// fn is RowNumber, Rank, Lag, Lead or FirstValue, which need the window
// ordered (MSSQL refuses them otherwise, and elsewhere the order would be
// arbitrary); Sum, Min, Max, Avg or Count, which give a running value when
// the window is ordered and the partition's when it is not; or RawExpr.
// CountDistinct and StringAgg are refused: PostgreSQL, MySQL and MSSQL
// reject DISTINCT in a window, and string aggregation has no window form on
// all four. Filtering on the result, such as keeping each
// partition's first row, needs a subquery around the query.
//
//	cdt.As(cdt.Over(cdt.Lag(cdt.Col("lat")), cdt.NewWindow().
//		PartitionBy(cdt.Col("session_id")).OrderBy(cdt.Col("time"), "ASC")), "prev_lat")
func Over(fn Expression, window Window) Expression { return over{fn: fn, window: window} }

type over struct {
	fn     Expression
	window Window
}

func (o over) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	noteAggregate(dialect)
	switch fn := o.fn.(type) {
	case windowFn:
		if len(o.window.order) == 0 {
			return "", nil, fmt.Errorf("over: %s needs the window ordered", strings.ToLower(fn.name))
		}
	case aggregate:
		if fn.distinct {
			return "", nil, fmt.Errorf("over: DISTINCT in a window: %w", ErrUnsupportedFeature)
		}
	case RawExpr:
	case nil:
		return "", nil, fmt.Errorf("over: %w", errNilCondition)
	default:
		return "", nil, fmt.Errorf("over: %T is not a window or aggregate function", o.fn)
	}
	sql, args, err := o.fn.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("over: %w", err)
	}
	clause, clauseArgs, err := o.window.toSQL(dialect, paramBase+len(args))
	if err != nil {
		return "", nil, err
	}
	return sql + " OVER (" + clause + ")", append(args, clauseArgs...), nil
}

func (w Window) toSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	var parts []string
	var args []any
	if len(w.partition) > 0 {
		keys := make([]string, len(w.partition))
		for i, expr := range w.partition {
			if expr == nil {
				return "", nil, fmt.Errorf("over: PARTITION BY entry %d: %w", i, errNilCondition)
			}
			sql, exprArgs, err := standaloneParam(dialect, expr).ToSQL(dialect, paramBase+len(args))
			if err != nil {
				return "", nil, fmt.Errorf("over: PARTITION BY: %w", err)
			}
			keys[i] = sql
			args = append(args, exprArgs...)
		}
		parts = append(parts, "PARTITION BY "+strings.Join(keys, ", "))
	}
	if len(w.order) > 0 {
		keys := make([]string, len(w.order))
		for i, o := range w.order {
			sql, exprArgs, err := orderEntry(dialect, o.expr, o.direction, paramBase+len(args))
			if err != nil {
				return "", nil, fmt.Errorf("over: ORDER BY entry %d: %w", i, err)
			}
			keys[i] = sql
			args = append(args, exprArgs...)
		}
		parts = append(parts, "ORDER BY "+strings.Join(keys, ", "))
	}
	return strings.Join(parts, " "), args, nil
}

// orderEntry renders `expr ASC|DESC`, an empty direction being ASC.
func orderEntry(dialect SQLDialect, expr Expression, direction string, paramBase int) (string, []any, error) {
	if expr == nil {
		return "", nil, errNilCondition
	}
	dir := strings.ToUpper(strings.TrimSpace(direction))
	if dir == "" {
		dir = "ASC"
	}
	if dir != "ASC" && dir != "DESC" {
		return "", nil, fmt.Errorf("direction %q is not ASC or DESC", direction)
	}
	sql, args, err := standaloneParam(dialect, expr).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("order key: %w", err)
	}
	return sql + " " + orderDirection(dialect, dir), args, nil
}
