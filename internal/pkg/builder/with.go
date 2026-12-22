package builder

import (
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

func withOf(opts *options.QueryOptions) []options.CTE {
	if opts == nil {
		return nil
	}
	return opts.With
}

func isRecursive(cte options.CTE) bool { return cte.Step != nil }

// withSQL renders `WITH a AS (...), b AS (...) `.
func withSQL(dialect cdt.SQLDialect, ctes []options.CTE, paramBase int) (string, []any, error) {
	if len(ctes) == 0 {
		return "", nil, nil
	}
	w := newWriter(paramBase)
	w.text("WITH ")
	if slices.ContainsFunc(ctes, isRecursive) && !isMSSQLDialect(dialect) {
		w.text("RECURSIVE ")
	}
	for i, cte := range ctes {
		if i > 0 {
			w.text(", ")
		}
		w.part("", func(n int) (string, []any, error) {
			sql, args, err := cteSQL(defining(dialect, ctes, i), cte, n)
			if err != nil {
				return "", nil, fmt.Errorf("with %q: %w", cte.Name, err)
			}
			return sql, args, nil
		})
	}
	w.text(" ")
	return w.done()
}

// defining returns the dialect to render ctes[i] with, which sees the names
// before it. After WITH RECURSIVE, and always on SQLite and MSSQL, it also sees
// itself, and SQLite and PostgreSQL then let it see those after it.
func defining(dialect cdt.SQLDialect, ctes []options.CTE, i int) cdt.SQLDialect {
	recursive := slices.ContainsFunc(ctes, isRecursive)
	seesItself := recursive || isSQLiteDialect(dialect) || isMSSQLDialect(dialect)
	seesLater := isSQLiteDialect(dialect) || (recursive && isPostgresDialect(dialect))
	return cdt.WithScope(withNames(dialect, ctes[:i]), func(s *scope.Scope) {
		if isRecursive(ctes[i]) {
			s.WithPending = without(s.WithPending, ctes[i].Name)
		} else if seesItself {
			s.WithPending = append(slices.Clip(s.WithPending), ctes[i].Name)
		}
		if seesLater {
			for _, later := range ctes[i+1:] {
				s.WithPending = append(slices.Clip(s.WithPending), later.Name)
			}
		}
	})
}

func without(names []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return strings.EqualFold(n, name) })
}

// withNames puts the names of ctes in reach of what is rendered with the
// returned dialect.
func withNames(dialect cdt.SQLDialect, ctes []options.CTE) cdt.SQLDialect {
	if len(ctes) == 0 {
		return dialect
	}
	return cdt.WithScope(dialect, func(s *scope.Scope) {
		s.WithNames = slices.Clone(s.WithNames)
		for _, cte := range ctes {
			s.WithNames = append(s.WithNames, cte.Name)
			s.WithPending = without(s.WithPending, cte.Name)
		}
	})
}

func cteSQL(dialect cdt.SQLDialect, cte options.CTE, paramBase int) (string, []any, error) {
	if cte.Name == "" || cte.Query == nil {
		return "", nil, fmt.Errorf("needs a name and a query")
	}
	// Like a query in FROM, it does not see the tables of its own statement.
	dialect = cdt.WithScope(dialect, func(s *scope.Scope) { s.Joined = s.JoinedOutside })
	w := newWriter(paramBase)
	w.text(dialect.QuoteIdentifier(cte.Name))
	if len(cte.Columns) > 0 {
		quoted := make([]string, len(cte.Columns))
		for i, column := range cte.Columns {
			quoted[i] = dialect.QuoteIdentifier(column)
		}
		w.text(" (", strings.Join(quoted, ", "), ")")
	}
	if !isRecursive(cte) {
		dialect = cdt.WithScope(dialect, func(s *scope.Scope) { s.Named = len(cte.Columns) == 0 })
		w.part(" AS (", func(n int) (string, []any, error) { return cte.Query.QuerySQL(dialect, n) })
		w.text(")")
		return w.done()
	}
	if len(cte.Columns) == 0 {
		return "", nil, fmt.Errorf("a recursive query needs its column names")
	}
	member := cdt.WithScope(dialect, func(s *scope.Scope) { s.UnionMember = true })
	step := cdt.WithScope(member, func(s *scope.Scope) { s.RecursiveStep = true })
	w.part(" AS (", func(n int) (string, []any, error) { return cte.Query.QuerySQL(member, n) })
	w.part(" UNION ALL ", func(n int) (string, []any, error) { return cte.Step.QuerySQL(step, n) })
	w.text(")")
	return w.done()
}

// recursionLimit lets MSSQL recurse as deep as MySQL does by default; it stops
// with an error after 100 levels otherwise.
func recursionLimit(dialect cdt.SQLDialect, ctes []options.CTE) string {
	if isMSSQLDialect(dialect) && slices.ContainsFunc(ctes, isRecursive) {
		return " OPTION (MAXRECURSION 1000)"
	}
	return ""
}
