// Package scope describes where in a statement an expression is being
// rendered, for the few expressions whose SQL depends on it.
package scope

import "tounilab.com/vessel/pkg/query/definition"

// MaxParameters is how many parameters one statement can have. MSSQL's driver
// uses two of the 2,100 itself.
func MaxParameters(dialect string) int {
	switch dialect {
	case definition.DriverMSSQLAlias:
		return 2098
	case definition.DriverSQLite:
		return 32766
	default:
		return 65535
	}
}

// Scope is passed down from the builder with the dialect. The zero value is a
// plain position: nothing restricted, nothing recorded.
type Scope struct {
	// NoSubqueries marks a position where MSSQL accepts no subquery: inside an
	// aggregate or a grouping key.
	NoSubqueries bool
	// Upsert marks the part of an upsert that sees the incoming row.
	Upsert bool
	// InList marks a query directly inside IN (...), and Derived one in FROM or
	// JOIN.
	InList  bool
	Derived bool
	// Named marks a query whose result columns each need a name of their own.
	Named bool
	// Nested is set inside a query that is itself inside a statement.
	Nested bool
	// UnionMember marks a query between UNION ALLs, and RecursiveStep the one
	// that refers to its own recursive WITH.
	UnionMember   bool
	RecursiveStep bool
	// Target is the table the statement changes. Joined says that a query here
	// can also name the columns of other tables around it, and JoinedOutside the
	// same for a query in FROM, which does not see the tables beside it.
	Target        string
	Joined        bool
	JoinedOutside bool
	// TargetRead, when set, is told that a subquery reads Target, and whether it
	// may also refer to the statement around it.
	TargetRead func(correlated bool)
	// Insert is set on the query an INSERT takes its rows from.
	Insert *InsertSource
	// Copy is a table to read through a derived copy of itself.
	Copy string
	// WithPending names the WITH query being defined and those after it, where a
	// table of that name would mean the query.
	WithPending []string
	// WithNames lists the queries named by the WITH clauses in reach.
	WithNames []string
	// Locked names the tables of a SELECT that MSSQL locks, and LockHint how.
	Locked   []string
	LockHint string
	// NoLocks refuses every lock, for a SELECT outside a transaction.
	NoLocks bool
	// Collate reports an explicit collation inside a SQLite list value.
	Collate func()
	// Aggregate, when set, is told of every aggregate and window function.
	Aggregate func()
	// Column, when set, is told the name of every column rendered, as the
	// caller wrote it, and Raw every raw fragment.
	Column func(name string)
	Raw    func(sql string)
}

// InsertSource takes the parts of a query that MSSQL wants around the whole
// INSERT: its WITH clause, which goes first, and its OPTION, which goes last.
type InsertSource struct{ With, Option string }
