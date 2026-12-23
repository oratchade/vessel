package condition

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
)

// Query is a SELECT inside another statement, made by the FluentDB builder's
// Subquery. As an Expression it is a scalar subquery in parentheses: one
// column and at most one row, NULL when there is none. A second row is an
// error on PostgreSQL, MySQL and MSSQL, while SQLite uses the first, so limit
// the query or aggregate it.
//
// A name without a qualifier means the query's own table when that has such a
// column, so qualify the columns of the statement around it.
type Query interface {
	Expression
	// QuerySQL renders the SELECT without parentheses.
	QuerySQL(dialect SQLDialect, paramBase int) (string, []any, error)
}

// Exists holds when q returns at least one row.
//
//	cdt.Exists(fdb.Select("stops").As("s").
//	    Where(cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("r.id"))).Subquery())
func Exists(q Query) Condition { return exists{query: q} }

// NotExists holds when q returns no row. Prefer it to NotIn over a query: one
// NULL among the values makes NOT IN hold for no row at all.
func NotExists(q Query) Condition { return exists{query: q, not: true} }

type exists struct {
	query Query
	not   bool
}

func (e exists) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if e.query == nil {
		return "", nil, errNilCondition
	}
	sql, args, err := e.query.QuerySQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("exists: %w", err)
	}
	if e.not {
		return "NOT EXISTS (" + sql + ")", args, nil
	}
	return "EXISTS (" + sql + ")", args, nil
}

// inQuery renders the list of an IN that takes its values from a query.
func inQuery(dialect SQLDialect, q Query, paramBase int) (string, []any, error) {
	listed := WithScope(dialect, func(s *scope.Scope) { s.InList = true })
	sql, args, err := q.QuerySQL(listed, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("in: %w", err)
	}
	return sql, args, nil
}

// DerivedSQL renders a query in FROM or JOIN under the name its columns are
// qualified with. It is for vessel's own builders.
func DerivedSQL(dialect SQLDialect, q Query, alias string, paramBase int) (string, []any, error) {
	if alias == "" {
		return "", nil, fmt.Errorf("a query in FROM or JOIN needs an alias")
	}
	derived := WithScope(dialect, func(s *scope.Scope) {
		s.Derived, s.Named, s.Joined = true, true, s.JoinedOutside
		if !s.Nested {
			// Joined to the changed table, it cannot refer to that table's row, and
			// its rows are computed before the first change.
			s.TargetRead = nil
		}
	})
	sql, args, err := q.QuerySQL(derived, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("%q: %w", alias, err)
	}
	return "(" + sql + ") AS " + dialect.QuoteIdentifier(alias), args, nil
}

// TableSQL renders a table in FROM or JOIN with its alias, if any. It is for
// vessel's own builders: the scope may ask for a copy of the table, which MySQL
// needs to read the table a statement is changing. The LIMIT, larger than any
// table, keeps MySQL from merging the copy away.
func TableSQL(dialect SQLDialect, table, alias string) string {
	sql := dialect.QuoteIdentifier(table)
	if copied := ScopeOf(dialect).Copy; copied != "" && strings.EqualFold(copied, table) {
		sql = "(SELECT * FROM " + sql + " LIMIT 18446744073709551615)"
		if alias == "" {
			alias = table
		}
	}
	if scope := ScopeOf(dialect); slices.ContainsFunc(scope.Locked, func(name string) bool {
		return strings.EqualFold(name, cmp.Or(alias, table))
	}) {
		// MSSQL locks what the query reads: when an index holds every column it
		// needs, the index entry and not the row, which others then still change.
		// The checksum of all columns makes it read the row.
		sql = "(SELECT * FROM " + sql + " WITH (" + scope.LockHint + ") WHERE BINARY_CHECKSUM(*) IS NOT NULL)"
		alias = cmp.Or(alias, table)
	}
	if alias == "" {
		return sql
	}
	return sql + " AS " + dialect.QuoteIdentifier(alias)
}
