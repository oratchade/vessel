package builder

import (
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

func lockOf(opts *options.QueryOptions) *options.Lock {
	if opts == nil {
		return nil
	}
	return opts.Lock
}

// checkLock refuses, on every database, a lock that one of them would refuse.
func (q Select) checkLock(dialect cdt.SQLDialect, lock *options.Lock) error {
	switch {
	case cdt.ScopeOf(dialect).NoLocks:
		return fmt.Errorf("ForUpdate and ForShare need a transaction: use WithTx")
	case lock.Mode != options.LockUpdate && lock.Mode != options.LockShare:
		return fmt.Errorf("SkipLocked and NoWait need ForUpdate or ForShare")
	case lock.SkipLocked && lock.NoWait:
		return fmt.Errorf("SkipLocked and NoWait exclude each other")
	case len(q.Opts.GroupBy) > 0 || q.Opts.HavingCondition != nil:
		return lockRefused("a grouped query")
	}
	return nil
}

// lockScope checks the lock and returns the dialect to render its SELECT with.
// It refuses, on every database, what one of them would refuse or, worse, run
// without locking a row.
func (q Select) lockScope(dialect cdt.SQLDialect, refused *error) (cdt.SQLDialect, error) {
	lock := lockOf(q.Opts)
	if lock == nil {
		return dialect, nil
	}
	if err := q.checkLock(dialect, lock); err != nil {
		return nil, err
	}
	tables, err := q.lockedTables(dialect)
	if err != nil {
		return nil, err
	}
	return cdt.WithScope(dialect, func(s *scope.Scope) {
		s.Aggregate = func() { *refused = lockRefused("an aggregate or window function") }
		if isMSSQLDialect(dialect) {
			s.Locked, s.LockHint = tables, mssqlLockHint(lock)
		}
	}), nil
}

func lockRefused(what string) error {
	return fmt.Errorf("ForUpdate or ForShare on %s: %w", what, cdt.ErrUnsupportedFeature)
}

// lockedTables returns the names the locked tables go by in the statement: the
// main table when none was given.
func (q Select) lockedTables(dialect cdt.SQLDialect) ([]string, error) {
	names := q.names()
	wanted := lockOf(q.Opts).Tables
	if len(wanted) == 0 {
		wanted = names[:1]
	}
	locked := make([]string, len(wanted))
	for n, name := range wanted {
		i := slices.Index(names, name)
		if i < 0 {
			i = slices.IndexFunc(names, func(own string) bool { return strings.EqualFold(own, name) })
		}
		if i < 0 {
			return nil, fmt.Errorf("lock: %q is not a table of this query, or has an alias", name)
		}
		table, query := q.Table, q.Opts.From
		if i > 0 {
			table, query = q.Joins[i-1].Table, q.Joins[i-1].Query
		}
		if query != nil {
			return nil, lockRefused(fmt.Sprintf("%q, a query; lock inside that query", name))
		}
		// The database accepts this and locks nothing.
		if namedByWith(dialect, table) {
			return nil, lockRefused(fmt.Sprintf("%q, a query named by With; lock inside that query", table))
		}
		if isPostgresDialect(dialect) && q.optional(i) {
			return nil, lockRefused(fmt.Sprintf("%q, the optional side of an outer join, on postgres", name))
		}
		locked[n] = names[i]
	}
	return locked, nil
}

// namedByWith reports whether the name is a With query's; MSSQL ignores case.
func namedByWith(dialect cdt.SQLDialect, name string) bool {
	return slices.ContainsFunc(cdt.ScopeOf(dialect).WithNames, func(with string) bool {
		return with == name || (isMSSQLDialect(dialect) && strings.EqualFold(with, name))
	})
}

// optional reports whether an outer join can leave names()[i] without a row.
func (q Select) optional(i int) bool {
	kind := func(j cdt.Join, side string) bool {
		joinType := strings.ToUpper(j.Type)
		return strings.Contains(joinType, side) || strings.Contains(joinType, "FULL")
	}
	if i > 0 && kind(q.Joins[i-1], "LEFT") {
		return true
	}
	return slices.ContainsFunc(q.Joins[i:], func(j cdt.Join) bool { return kind(j, "RIGHT") })
}

// lockClause is what follows the statement on PostgreSQL and MySQL. SQLite has
// no row locks and needs none: only one transaction writes at a time, and one
// whose reads are out of date by then fails.
func (q Select) lockClause(dialect cdt.SQLDialect) (string, error) {
	lock := lockOf(q.Opts)
	if lock == nil || isMSSQLDialect(dialect) || isSQLiteDialect(dialect) {
		return "", nil
	}
	sql := " FOR " + string(lock.Mode)
	if len(q.Joins) > 0 {
		tables, err := q.lockedTables(dialect)
		if err != nil {
			return "", err
		}
		for i, table := range tables {
			tables[i] = dialect.QuoteIdentifier(table)
		}
		sql += " OF " + strings.Join(tables, ", ")
	}
	switch {
	case lock.SkipLocked:
		sql += " SKIP LOCKED"
	case lock.NoWait:
		sql += " NOWAIT"
	}
	return sql, nil
}

// mssqlLockHint is the table hint for lock. XLOCK, not the usual UPDLOCK: an
// update lock is granted beside a shared one, so ForUpdate would not wait for
// ForShare. REPEATABLEREAD keeps a shared lock until the transaction ends, and
// unlike HOLDLOCK goes with READPAST.
func mssqlLockHint(lock *options.Lock) string {
	hint := "XLOCK, ROWLOCK"
	if lock.Mode == options.LockShare {
		hint = "REPEATABLEREAD, ROWLOCK"
	}
	switch {
	case lock.SkipLocked:
		hint += ", READPAST"
	case lock.NoWait:
		hint += ", NOWAIT"
	}
	return hint
}

// computedOnce keeps PostgreSQL from running a locking query again for each row
// it is compared with. With SKIP LOCKED, every run would lock further rows, so
// an UPDATE could take the whole queue where the query is limited to one row.
// The same goes for a locking query the statement joins.
func (q Select) computedOnce(dialect cdt.SQLDialect, outer scope.Scope, sql string) string {
	if !isPostgresDialect(dialect) || (!outer.InList && !outer.Derived) || lockOf(q.Opts) == nil {
		return sql
	}
	name := dialect.QuoteIdentifier(nestedAlias)
	return "WITH " + name + " AS MATERIALIZED (" + sql + ") SELECT * FROM " + name
}
