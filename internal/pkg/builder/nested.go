package builder

import (
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// nestedAlias names the derived tables vessel wraps around a query.
const nestedAlias = "vessel_rows"

// Nested renders the SELECT inside another statement, without parentheses.
func (q Select) Nested(dialect cdt.SQLDialect, paramBase int) (string, []any, error) {
	outer := cdt.ScopeOf(dialect)
	if err := q.nestable(dialect, outer); err != nil {
		return "", nil, err
	}
	q.Opts = withoutPointlessOrder(dialect, q.Opts)
	used := &references{own: q.names()}
	inner := cdt.WithScope(dialect, func(s *scope.Scope) {
		s.Nested, s.InList, s.Derived, s.Named = true, false, false, false
		s.Joined, s.JoinedOutside = true, outer.Joined
		s.UnionMember, s.RecursiveStep, s.Copy = false, false, ""
		s.Locked, s.LockHint, s.Aggregate = nil, "", nil
		s.Column, s.Raw = used.column, used.raw
	})
	sql, args, err := q.sql(inner, paramBase)
	if err != nil {
		return "", nil, err
	}
	used.report(outer)
	if q.reads(outer.Target) && outer.TargetRead != nil {
		outer.TargetRead(used.mayReachOut(outer.Joined))
	}
	if isMySQLDialect(dialect) {
		if sql, args, err = q.mysqlNested(inner, outer, used, sql, args, paramBase); err != nil {
			return "", nil, err
		}
	}
	return q.asMember(dialect, outer, q.computedOnce(dialect, outer, sql)), args, nil
}

// wrapped reports whether a member of a union needs asMember.
func (q Select) wrapped(outer scope.Scope) bool {
	return outer.UnionMember && (q.ordersOrLimits() || len(withOf(q.Opts)) > 0 || lockOf(q.Opts) != nil)
}

// asMember wraps a member of a union whose own clauses would otherwise belong
// to the whole union.
func (q Select) asMember(dialect cdt.SQLDialect, outer scope.Scope, sql string) string {
	if !q.wrapped(outer) {
		return sql
	}
	return "SELECT * FROM (" + sql + ") AS " + dialect.QuoteIdentifier(nestedAlias)
}

// nestable refuses a query its place does not allow.
func (q Select) nestable(dialect cdt.SQLDialect, outer scope.Scope) error {
	switch {
	case outer.NoSubqueries:
		return fmt.Errorf("%s subquery in an aggregate or GROUP BY: %w", dialect.Name(), cdt.ErrUnsupportedFeature)
	case isMSSQLDialect(dialect) && len(withOf(q.Opts)) > 0 && outer.Insert == nil:
		return fmt.Errorf(
			"mssql With inside a nested query; put it on the outermost statement: %w", cdt.ErrUnsupportedFeature,
		)
	case outer.RecursiveStep && (q.ordersOrLimits() || lockOf(q.Opts) != nil):
		return fmt.Errorf("OrderBy, Limit, Offset or a lock in a recursive step: %w", cdt.ErrUnsupportedFeature)
	case q.readsPending(outer):
		return fmt.Errorf(
			"%s With query that reads a table named like itself or a later one; name the query differently: %w",
			dialect.Name(), cdt.ErrUnsupportedFeature,
		)
	}
	return q.nameable(dialect, q.wrapped(outer) || outer.Named)
}

// readsPending reports whether the query reads a name of WithPending that its
// own WITH does not define.
func (q Select) readsPending(outer scope.Scope) bool {
	return slices.ContainsFunc(outer.WithPending, func(name string) bool {
		return q.reads(name) && !slices.ContainsFunc(withOf(q.Opts), func(cte options.CTE) bool {
			return strings.EqualFold(cte.Name, name)
		})
	})
}

// nameable refuses a query in FROM or WITH, which is named, when MySQL or MSSQL
// could not tell its columns apart: each needs a name of its own there.
func (q Select) nameable(dialect cdt.SQLDialect, named bool) error {
	if !named || (!isMySQLDialect(dialect) && !isMSSQLDialect(dialect)) {
		return nil
	}
	seen := map[string]bool{}
	for i, column := range q.Columns {
		name := strings.ToLower(resultName(column))
		switch {
		case name == "" && isMSSQLDialect(dialect):
			return fmt.Errorf("mssql query in FROM, With or a union: column %d needs a name, as from ColumnExpr: %w",
				i+1, cdt.ErrUnsupportedFeature)
		case name != "" && name != "*" && seen[name]:
			return fmt.Errorf("%s query in FROM, With or a union: two columns named %q, use ColumnAs: %w",
				dialect.Name(), name, cdt.ErrUnsupportedFeature)
		}
		seen[name] = true
	}
	return nil
}

// resultName is what the result calls a column, "" when the database chooses
// and "*" when it can be anything.
func resultName(column cdt.Expression) string {
	switch c := column.(type) {
	case cdt.Column:
		return c.Name()[strings.LastIndex(c.Name(), ".")+1:]
	case interface{ Alias() string }:
		return c.Alias()
	case cdt.RawExpr:
		return "*"
	default:
		return ""
	}
}

func (q Select) ordersOrLimits() bool {
	return q.Opts != nil && (len(q.Opts.OrderBy) > 0 || q.Opts.Limit != nil || q.Opts.Offset != nil)
}

// mysqlNested rewrites the rendered query where MySQL refuses it as it is.
func (q Select) mysqlNested(
	dialect cdt.SQLDialect, outer scope.Scope, used *references, sql string, args []any, paramBase int,
) (string, []any, error) {
	limited := q.Opts != nil && (q.Opts.Limit != nil || q.Opts.Offset != nil)
	if q.reads(outer.Target) {
		if q.derivable(outer, used) {
			return mysqlDerived(dialect, sql), args, nil
		}
		if lockOf(q.Opts) != nil {
			return "", nil, lockRefused("the changed table, in a query that may refer to a row around it, on mysql; " +
				"qualify its columns if it does not")
		}
		var err error
		copied := cdt.WithScope(dialect, func(s *scope.Scope) { s.Copy = outer.Target })
		if sql, args, err = q.sql(copied, paramBase); err != nil {
			return "", nil, err
		}
	}
	if outer.InList && limited { // MySQL has no LIMIT directly inside IN (...)
		sql = mysqlDerived(dialect, sql)
	}
	return sql, args, nil
}

// derivable reports whether the query can go in a derived table: it needs none
// of the statement around it, its columns have names of their own, and it is no
// recursive step, which may not name its own query in there.
func (q Select) derivable(outer scope.Scope, used *references) bool {
	// A raw name or a qualifier differing only in case can belong to an enclosing row.
	// Prefer copying just the table where a lock does not require the original.
	if (used.caseMismatch || (outer.Joined && len(used.fragments) > 0)) && lockOf(q.Opts) == nil {
		return false
	}
	return !outer.RecursiveStep && !used.mayReachOut(outer.Joined) && !q.repeatsNames()
}

// mysqlDerived puts a query in a derived table MySQL must run on its own. MySQL
// refuses a subquery that reads the table the statement changes (error 1093)
// unless its rows are computed first. A query that refers to the statement
// around it must not be wrapped this way for that purpose: MySQL then picks
// wrong rows without an error, so it reads a copy of the table instead.
func mysqlDerived(dialect cdt.SQLDialect, sql string) string {
	name := dialect.QuoteIdentifier(nestedAlias)
	return "SELECT /*+ NO_MERGE(" + name + ") */ * FROM (" + sql + ") AS " + name
}

// withoutPointlessOrder drops an ORDER BY that picks no rows: it has no effect
// inside another statement, and MSSQL refuses it there.
func withoutPointlessOrder(dialect cdt.SQLDialect, opts *options.QueryOptions) *options.QueryOptions {
	if !isMSSQLDialect(dialect) || opts == nil || len(opts.OrderBy) == 0 || opts.Limit != nil || opts.Offset != nil {
		return opts
	}
	unordered := *opts
	unordered.OrderBy = nil
	return &unordered
}

// names lists what the query's own columns can be qualified with.
func (q Select) names() []string {
	names := make([]string, 0, 1+len(q.Joins))
	names = append(names, tableRef{q.Table, aliasOf(q.Opts)}.name())
	for _, j := range q.Joins {
		names = append(names, j.Name())
	}
	return names
}

// reads reports whether the query itself reads the table; a query it reads from
// answers for its own tables.
func (q Select) reads(table string) bool {
	return table != "" && ((fromOf(q.Opts) == nil && strings.EqualFold(q.Table, table)) ||
		slices.ContainsFunc(q.Joins, func(j cdt.Join) bool { return strings.EqualFold(j.Table, table) }))
}

// repeatsNames reports whether two result columns may share a name, which a
// derived table does not allow.
func (q Select) repeatsNames() bool {
	seen := map[string]bool{}
	for _, column := range q.Columns {
		name := strings.ToLower(resultName(column))
		if seen[name] || (name == "*" && len(q.Columns) > 1) || (column == cdt.Col("*") && len(q.Joins) > 0) {
			return true
		}
		seen[name] = true
	}
	return false
}

// references notes the columns a nested query mentions.
type references struct {
	own          []string
	free         []string // qualified with a name of the statement around it
	bare         []string // without a qualifier
	fragments    []string // raw SQL
	caseMismatch bool     // MySQL may distinguish table aliases by case
}

func (r *references) column(name string) {
	dot := strings.LastIndex(name, ".")
	switch {
	case dot < 0:
		r.bare = append(r.bare, name)
	case !slices.ContainsFunc(r.own, func(own string) bool { return strings.EqualFold(own, name[:dot]) }):
		r.free = append(r.free, name)
	case !slices.Contains(r.own, name[:dot]):
		r.caseMismatch = true
	}
}

func (r *references) raw(sql string) { r.fragments = append(r.fragments, sql) }

// report passes what the query takes from the statement around it to that
// statement's own notes.
func (r *references) report(outer scope.Scope) {
	if outer.Column != nil {
		for _, name := range slices.Concat(r.free, r.bare) {
			outer.Column(name)
		}
	}
	if outer.Raw != nil {
		for _, sql := range r.fragments {
			outer.Raw(sql)
		}
	}
}

// mayReachOut reports whether the query, which reads the changed table, may
// refer to the statement around it. A bare name means the query's own table,
// unless there are other tables around it that it could belong to.
func (r *references) mayReachOut(joined bool) bool {
	return len(r.free) > 0 || (joined && len(r.bare) > 0) ||
		slices.ContainsFunc(r.fragments, func(sql string) bool { return strings.Contains(sql, ".") })
}
