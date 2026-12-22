package builder

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// Select is one SELECT: what it reads and how.
type Select struct {
	Table   string
	Columns []cdt.Expression
	Joins   []cdt.Join
	Where   cdt.Condition
	Opts    *options.QueryOptions
}

// tableRef is a statement's main table and the alias it goes by, if any.
type tableRef struct{ table, alias string }

// name is what the statement's columns are qualified with.
func (t tableRef) name() string {
	if t.alias != "" {
		return t.alias
	}
	return t.table
}

func (t tableRef) sql(dialect cdt.SQLDialect) string { return cdt.TableSQL(dialect, t.table, t.alias) }

func aliasOf(opts *options.QueryOptions) string {
	if opts == nil {
		return ""
	}
	return opts.Alias
}

func fromOf(opts *options.QueryOptions) cdt.Query {
	if opts == nil {
		return nil
	}
	return opts.From
}

// writer assembles a statement part by part, numbering each part's
// placeholders after those already written, so the arguments always follow the
// order of the text. After an error it writes nothing more; done reports it.
type writer struct {
	sql  strings.Builder
	args []any
	base int // number of the first placeholder
	err  error
}

func newWriter(paramBase int) *writer { return &writer{base: paramBase, args: []any{}} }

func (w *writer) next() int { return w.base + len(w.args) }

// text writes trusted SQL without arguments.
func (w *writer) text(parts ...string) {
	for _, part := range parts {
		_, _ = w.sql.WriteString(part)
	}
}

// part writes prefix and what render returns for the next placeholder, or
// nothing when that is empty.
func (w *writer) part(prefix string, render func(paramBase int) (string, []any, error)) {
	if w.err != nil {
		return
	}
	sql, args, err := render(w.next())
	if err != nil {
		w.err = err
		return
	}
	if sql != "" {
		w.text(prefix, sql)
		w.args = append(w.args, args...)
	}
}

// fail makes done report err, if any.
func (w *writer) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

func (w *writer) done() (string, []any, error) {
	if w.err != nil {
		return "", nil, w.err
	}
	return w.sql.String(), w.args, nil
}

// sql renders the SELECT without a final semicolon, its placeholders numbered
// from paramBase, so it can stand alone or inside another statement.
func (q Select) sql(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	if q.Opts != nil && q.Opts.Select != nil {
		return "", nil, fmt.Errorf("builder.selectQ: options.Select belongs on an INSERT")
	}
	source := cdt.ScopeOf(dialect).Insert
	dialect = cdt.WithScope(dialect, func(s *scope.Scope) { s.Insert = nil })
	w := newWriter(paramBase)
	w.part("", func(n int) (string, []any, error) { return withSQL(dialect, withOf(q.Opts), n) })
	if source != nil && isMSSQLDialect(dialect) {
		// Its arguments still come first: nothing before the query has any.
		source.With, source.Option = w.sql.String(), recursionLimit(dialect, withOf(q.Opts))
		w.sql.Reset()
	}
	var refused error
	dialect, err := q.lockScope(withNames(dialect, withOf(q.Opts)), &refused)
	if err != nil {
		return "", nil, fmt.Errorf("builder.selectQ: %w", err)
	}
	w.part("", func(n int) (string, []any, error) { return q.body(dialect, source != nil, n) })
	w.fail(refused)
	w.part("", func(int) (string, []any, error) {
		clause, err := q.lockClause(dialect)
		return clause, nil, err
	})
	sql, args, err := w.done()
	if err != nil {
		return "", nil, fmt.Errorf("builder.selectQ: %w", err)
	}
	return sql, args, nil
}

// body renders the SELECT from its columns to its limit. A bare parameter that
// is inserted gets its type from the column it goes to.
func (q Select) body(dialect cdt.SQLDialect, inserted bool, paramBase int) (string, []any, error) {
	w := newWriter(paramBase)
	columns := q.Columns
	if !inserted {
		columns = make([]cdt.Expression, len(q.Columns))
		for i, column := range q.Columns {
			columns[i] = cdt.Selected(dialect, column)
		}
	}
	w.part("SELECT ", func(n int) (string, []any, error) { return selectList(dialect, columns, n) })
	main := tableRef{q.Table, aliasOf(q.Opts)}
	w.part(" FROM ", func(n int) (string, []any, error) {
		if from := fromOf(q.Opts); from != nil {
			return cdt.DerivedSQL(dialect, from, main.name(), n)
		}
		return main.sql(dialect), nil, nil
	})
	for _, j := range q.Joins {
		w.part(" ", func(n int) (string, []any, error) { return j.ToSQLWithArgs(main.name(), dialect, n) })
	}
	if q.Where != nil {
		w.part(" WHERE ", func(n int) (string, []any, error) { return q.Where.ToSQL(dialect, n) })
	}
	w.part(" ", func(n int) (string, []any, error) {
		opts, err := groupBySelected(dialect, q.Columns, nullsOnAlias(dialect, q.Columns, q.Opts), paramBase)
		if err != nil {
			return "", nil, err
		}
		return sqldialect.SupportedOptions(dialect, definition.QueryTypeSelect, opts, n)
	})
	return w.done()
}

func selectList(dialect cdt.SQLDialect, columns []cdt.Expression, paramBase int) (string, []any, error) {
	if len(columns) == 0 {
		return "", nil, fmt.Errorf("select list cannot be empty")
	}
	w := newWriter(paramBase)
	for i, col := range columns {
		if col == nil {
			return "", nil, fmt.Errorf("select list entry %d is nil", i)
		}
		if i > 0 {
			w.text(", ")
		}
		w.part("", func(n int) (string, []any, error) { return col.ToSQL(dialect, n) })
	}
	sql, args, err := w.done()
	if err != nil {
		return "", nil, fmt.Errorf("select list: %w", err)
	}
	return sql, args, nil
}

// groupBySelected makes a GROUP BY entry that repeats a select-list expression
// binding values the same expression to the database. PostgreSQL and MSSQL
// compare grouping expressions by structure, placeholder numbers included, so
// the entry reuses the select list's placeholders. MySQL compares two `?` as
// different expressions, and no placeholder can be reused, so it is refused.
// SQLite accepts separate placeholders. first is the select list's first
// placeholder. The caller's options are not changed.
func groupBySelected(
	dialect cdt.SQLDialect, columns []cdt.Expression, opts *options.QueryOptions, first int,
) (*options.QueryOptions, error) {
	if opts == nil || len(opts.GroupBy) == 0 || dialect.Name() == cdt.DialectSQLite {
		return opts, nil
	}
	groups := slices.Clone(opts.GroupBy)
	orders := slices.Clone(opts.OrderBy)
	for i, group := range groups {
		j, base := selectedAt(dialect, columns, group, first)
		if j < 0 {
			continue
		}
		if dialect.Name() == cdt.DialectMySQL {
			return nil, fmt.Errorf("%w: mysql GROUP BY entry %d repeats select-list entry %d, which binds values: "+
				"MySQL compares the two as different expressions", cdt.ErrUnsupportedFeature, i, j)
		}
		sql, _, err := unaliased(columns[j]).ToSQL(cdt.WithoutSubqueries(dialect), base)
		if err != nil {
			return nil, fmt.Errorf("select list: %w", err)
		}
		groups[i] = cdt.RawExpr(sql)
		// A fresh placeholder in ORDER BY makes this an ungrouped expression.
		for n, order := range orders {
			if selected, _ := selectedAt(dialect, columns, order.Expr, first); selected == j {
				orders[n].Expr = groups[i]
			}
		}
	}
	reused := *opts
	reused.GroupBy = groups
	reused.OrderBy = orders
	return &reused, nil
}

// selectedAt finds the select-list entry a GROUP BY entry repeats, comparing
// both rendered from the same placeholder number, and returns its index and
// the number its placeholders start at; -1 when it repeats none or binds
// nothing. A render error is left for the clause that renders it.
func selectedAt(dialect cdt.SQLDialect, columns []cdt.Expression, group cdt.Expression, first int) (int, int) {
	if group == nil {
		return -1, 0
	}
	sql, args, err := group.ToSQL(dialect, 1)
	if err != nil || len(args) == 0 {
		return -1, 0
	}
	base := first
	for j, col := range columns {
		colSQL, colArgs, err := unaliased(col).ToSQL(dialect, 1)
		if err != nil {
			return -1, 0
		}
		if colSQL == sql && reflect.DeepEqual(colArgs, args) {
			return j, base
		}
		base += len(colArgs)
	}
	return -1, 0
}

// nullsOnAlias replaces, on MSSQL, a NULLs-placed ORDER BY key that names a
// select-list alias with the aliased expression: MSSQL accepts an alias only
// as a bare ORDER BY item, and placing NULLs there writes the key into a CASE.
// The caller's options are left as they were.
func nullsOnAlias(dialect cdt.SQLDialect, columns []cdt.Expression, opts *options.QueryOptions) *options.QueryOptions {
	if opts == nil || dialect.Name() != cdt.DialectMSSQL {
		return opts
	}
	var orders []options.OrderBy
	for i, order := range opts.OrderBy {
		key, isColumn := order.Expr.(cdt.Column)
		if !isColumn || strings.TrimSpace(order.Nulls) == "" {
			continue
		}
		if expr := aliasedAs(columns, key.Name()); expr != nil {
			if orders == nil {
				orders = slices.Clone(opts.OrderBy)
			}
			orders[i].Expr = expr
		}
	}
	if orders == nil {
		return opts
	}
	replaced := *opts
	replaced.OrderBy = orders
	return &replaced
}

// aliasedAs returns the select-list expression named alias, or nil.
func aliasedAs(columns []cdt.Expression, alias string) cdt.Expression {
	for _, col := range columns {
		named, ok := col.(interface {
			Alias() string
			Unaliased() cdt.Expression
		})
		if ok && named.Alias() == alias {
			return named.Unaliased()
		}
	}
	return nil
}

func unaliased(expr cdt.Expression) cdt.Expression {
	if a, ok := expr.(interface{ Unaliased() cdt.Expression }); ok {
		return a.Unaliased()
	}
	return expr
}
