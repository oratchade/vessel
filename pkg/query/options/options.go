package options

import "tounilab.com/vessel/pkg/query/condition"

// UpsertAction describes what an upsert should do when a uniqueness conflict occurs.
type UpsertAction string

const (
	// UpsertDoNothing skips conflicting rows.
	UpsertDoNothing UpsertAction = "DO NOTHING"
	// UpsertDoUpdate updates existing rows on conflict.
	UpsertDoUpdate UpsertAction = "DO UPDATE"
)

// UpsertOptions describes conflict behavior for an INSERT ... ON CONFLICT style statement.
type UpsertOptions struct {
	// ConflictColumns identifies the uniqueness target for PostgreSQL and SQLite.
	// MySQL ignores this field and uses the table's duplicate-key constraints.
	ConflictColumns []string

	// Action controls whether conflicts are ignored or updated.
	Action UpsertAction

	// UpdateColumns lists inserted columns to copy into the existing row for DoUpdate.
	// If empty and Action is UpsertDoUpdate, all insert columns except conflict columns are updated.
	UpdateColumns []string

	// UpdateValues contains explicit values to set on conflict.
	// These values are parameterized. If provided, they are appended after insert
	// values and any TargetWhere values.
	UpdateValues map[string]any

	// TargetWhere is an optional predicate on the conflict target, rendered as
	// ON CONFLICT (cols) WHERE <predicate>. PostgreSQL and SQLite require it to
	// infer a partial unique index. SQLite rejects a predicate that binds values,
	// because it can't match them against the index predicate. MySQL rejects it
	// with an error.
	TargetWhere condition.Condition

	// UpdateWhere is an optional predicate that makes DO UPDATE conditional,
	// rendered as DO UPDATE SET ... WHERE <predicate>. Conflicting rows that do
	// not match are left unchanged. Requires Action UpsertDoUpdate. Qualify
	// columns with the table name: PostgreSQL treats unqualified names as
	// ambiguous with the excluded row. MySQL rejects it with an error.
	UpdateWhere condition.Condition
}

// OrderBy specifies a column and its sort direction for result ordering.
// Column is the column name, and Direction is either "ASC" or "DESC".
// If Direction is empty, it defaults to "ASC".
type OrderBy struct {
	// Expr is the sort key: condition.Col("name") for a column, or any
	// expression, such as condition.RawExpr("LOWER(name)").
	Expr condition.Expression

	// Direction specifies the sort direction: "ASC" or "DESC".
	// Defaults to "ASC" if empty.
	Direction string

	// Nulls places NULLs "FIRST" or "LAST" (case-insensitive) on every
	// database. Empty keeps the database's own placement, which differs:
	// PostgreSQL sorts NULL as larger than any value, MySQL, SQLite and MSSQL
	// as smaller. MySQL and MSSQL have no NULLS clause, so a CASE sort key on
	// the same expression is rendered before it.
	Nulls string
}

// InsertSelect is the query an INSERT takes its rows from. Its result columns
// fill Columns in order.
type InsertSelect struct {
	Columns []string
	Query   condition.Query
}

// CTE is one named query of a WITH clause.
type CTE struct {
	Name string

	// Columns renames the query's columns. Required when Step is set.
	Columns []string

	Query condition.Query

	// Step makes the CTE recursive: it reads the CTE by name and runs, adding
	// its rows, until it returns none.
	Step condition.Query
}

// LockMode is how strongly Lock holds rows.
type LockMode string

const (
	// LockUpdate lets no other transaction change or lock the rows.
	LockUpdate LockMode = "UPDATE"
	// LockShare lets others take LockShare too, and change nothing.
	LockShare LockMode = "SHARE"
)

// Lock locks the rows a SELECT reads. The builder's ForUpdate describes it.
type Lock struct {
	Mode LockMode

	// Tables to lock, by alias where they have one; the main table when empty.
	Tables []string

	// SkipLocked leaves out rows another transaction holds, and NoWait fails
	// with dberror.ErrLockNotAvailable. Without either, the read waits.
	SkipLocked bool
	NoWait     bool
}

// QueryOptions holds optional parameters for SQL queries.
// Each field is documented with its intended usage and applicable query types.
//
// Mutual Exclusivity & Interactions:
//   - GroupBy and HavingCondition should be used together: HAVING without
//     GROUP BY is semantically invalid. (Some databases may tolerate this; others will error.
//     Always pair them.)
//   - Limit and Offset can be used independently, but Offset without Limit may
//     behave unexpectedly on some engines (e.g., MySQL requires Limit to honor
//     Offset).
//   - OrderBy is optional and can be combined with any other clause.
//   - Returning is database-specific: PostgreSQL renders RETURNING, MSSQL
//     renders OUTPUT, and SQLite/MySQL ignore it in preview SQL. Mutation
//     methods that return ExecResult reject Returning to avoid silently
//     dropping returned rows; the builders' ExecReturning executes it and
//     returns the rows.
type QueryOptions struct {
	// Alias names the main table, as in `FROM routes AS r`. Columns, the pairs
	// of a join and Returning then use it instead of the table's name.
	// Applies to: SELECT, UPDATE, DELETE.
	Alias string

	// From reads the rows of a query instead of a table. The table passed beside
	// the options is then the name its columns are qualified with, unless Alias
	// gives another.
	// Applies to: SELECT.
	From condition.Query

	// With names queries ahead of the statement, which reads them like tables.
	// Applies to: SELECT.
	With []CTE

	// Lock keeps the rows read from other transactions until this one ends.
	// Applies to: SELECT, inside a transaction.
	Lock *Lock

	// Select takes the rows to insert from a query.
	// Applies to: INSERT, without values.
	Select *InsertSelect

	// Limit specifies the maximum number of rows to return.
	// Applies to: SELECT, UPDATE, DELETE.
	// Must be non-negative (enforced at builder level).
	Limit *int

	// Offset specifies the number of rows to skip before starting to return rows.
	// Applies to: SELECT.
	// Must be non-negative (enforced at builder level).
	// Note: Most engines require Limit when using Offset; refer to your database documentation.
	Offset *int

	// OrderBy specifies the expressions and directions to order the results by.
	// Applies to: SELECT, UPDATE, DELETE.
	// Direction must be "ASC" or "DESC" (enforced at builder level, case-insensitive).
	OrderBy []OrderBy

	// HavingCondition specifies the HAVING condition for grouped queries;
	// condition.RawExpr for trusted raw SQL.
	// Applies to: SELECT (with GROUP BY).
	HavingCondition condition.Condition

	// GroupBy specifies the expressions to group the results by:
	// condition.Cols for columns.
	// Applies to: SELECT.
	GroupBy []condition.Expression

	// Returning specifies columns to return after INSERT, UPDATE, or DELETE.
	// Supported in generated SQL by: PostgreSQL (RETURNING), MSSQL (OUTPUT).
	// Ignored in generated SQL by: SQLite, MySQL.
	// Mutation Exec methods reject Returning because they return ExecResult, not rows;
	// use the builders' ExecReturning to execute it and read the returned rows.
	// An entry cannot carry arguments, and MSSQL's OUTPUT takes columns
	// (condition.Col) only.
	Returning []condition.Expression
}
