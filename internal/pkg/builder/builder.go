package builder

import (
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

//go:generate mockgen -source=builder.go -destination=builder_mocks.go -package=builder

// QueryBuilder defines methods for building SQL queries, including support for SQL joins.
// Each method returns the SQL string, its arguments, and an error if building fails.
type QueryBuilder interface {
	// Select builds a SELECT query for the given table, columns, joins, and conditions.
	//
	// Parameters:
	//   table: Name of the table to query.
	//   columns: List of columns to select.
	//   joins: Slice of Join structs describing SQL JOIN clauses (e.g., INNER, LEFT).
	//   opts: Optional query parameters (limit, offset, order, etc.).
	//   cond: Query conditions for filtering results.
	//
	// Returns:
	//   string: The generated SQL query.
	//   []any: Arguments for parameterized query.
	//   error: Error if query building fails.
	Select(
		table string,
		columns []cdt.Expression,
		joins []cdt.Join,
		opts *options.QueryOptions,
		cond cdt.Condition,
	) (string, []any, error)

	// Insert builds an INSERT query for the given table and data.
	//
	// Parameters:
	//   table: Name of the table to insert into.
	//   data: Map of column names to values for the new row.
	//
	// Returns:
	//   string: The generated SQL query.
	//   []any: Arguments for parameterized query.
	//   error: Error if query building fails.
	Insert(table string, data map[string]any, opts *options.QueryOptions) (string, []any, error)

	// Inserts builds an INSERT query for the given table and multiple rows of data.
	//
	// Parameters:
	//   table: Name of the table to insert into.
	//   data: Slice of maps, each representing a row to insert with column names as keys and values as values.
	//
	// Returns:
	//   string: The generated SQL query.
	//   []any: Arguments for parameterized query.
	//   error: Error if query building fails.
	Inserts(table string, data []map[string]any, opts *options.QueryOptions) (string, []any, error)

	// Upsert builds a single-row INSERT with conflict handling.
	Upsert(
		table string,
		data map[string]any,
		upsertOpts *options.UpsertOptions,
		opts *options.QueryOptions,
	) (string, []any, error)

	// Upserts builds a bulk INSERT with conflict handling.
	Upserts(
		table string,
		data []map[string]any,
		upsertOpts *options.UpsertOptions,
		opts *options.QueryOptions,
	) (string, []any, error)

	// Update builds an UPDATE query for the given table, data, joins, and conditions.
	//
	// Parameters:
	//   table: Name of the table to update.
	//   data: Map of column names to new values.
	//   joins: Slice of Join structs describing SQL JOIN clauses (optional, may be nil or empty).
	//   cond: Query conditions to select rows to update.
	//
	// Returns:
	//   string: The generated SQL query.
	//   []any: Arguments for parameterized query.
	//   error: Error if query building fails.
	//
	// Note: JOIN support varies by database driver. SQLite UPDATE with JOINs is supported,
	// but not all complex join patterns may be supported across all drivers.
	Update(
		table string,
		data map[string]any,
		joins []cdt.Join,
		cond cdt.Condition,
		opts *options.QueryOptions,
	) (string, []any, error)

	// Delete builds a DELETE query for the given table, joins, and conditions.
	//
	// Parameters:
	//   table: Name of the table to delete from.
	//   joins: Slice of Join structs describing SQL JOIN clauses (optional, may be nil or empty).
	//          Note: SQLite does not support DELETE with JOINs and will return an error if joins are provided.
	//   cond: Query conditions to select rows to delete.
	//
	// Returns:
	//   string: The generated SQL query.
	//   []any: Arguments for parameterized query.
	//   error: Error if query building fails, or if DELETE with JOINs is attempted on unsupported databases.
	Delete(table string, joins []cdt.Join, cond cdt.Condition, opts *options.QueryOptions) (string, []any, error)
}
