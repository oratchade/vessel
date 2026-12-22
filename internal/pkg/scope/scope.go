// Package scope describes where in a statement an expression is being
// rendered, for the few expressions whose SQL depends on it.
package scope

// Scope is passed down from the builder with the dialect. The zero value is a
// plain position: nothing restricted, nothing recorded.
type Scope struct {
	// NoSubqueries marks a position where MSSQL accepts no subquery: inside an
	// aggregate or a grouping key.
	NoSubqueries bool

	// Upsert marks the part of an upsert that sees the incoming row.
	Upsert bool
	// Column, when set, is told the name of every column rendered, as the
	// caller wrote it.
	Column func(name string)
}
