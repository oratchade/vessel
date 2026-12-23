package v1

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/primary"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// Direction constants for ORDER BY clauses.
const (
	// AscDirection specifies ascending sort order.
	AscDirection = "ASC"
	// DescDirection specifies descending sort order.
	DescDirection = "DESC"
	// NullsFirst sorts NULLs before every value, whatever the direction.
	NullsFirst = "FIRST"
	// NullsLast sorts NULLs after every value, whatever the direction.
	NullsLast = "LAST"
)

// validateQueryOptions checks query options for validity and returns an error if invalid.
// Returns nil if all options are valid.
// This is exported for testing validation logic independently.
func validateQueryOptions(opts *options.QueryOptions) error {
	if opts == nil {
		return nil
	}

	// Validate Limit is non-negative
	if opts.Limit != nil && *opts.Limit < 0 {
		return fmt.Errorf("Limit: cannot be negative, got %d", *opts.Limit)
	}

	// Validate Offset is non-negative
	if opts.Offset != nil && *opts.Offset < 0 {
		return fmt.Errorf("Offset: cannot be negative, got %d", *opts.Offset)
	}

	// Validate OrderBy directions
	if opts.OrderBy != nil {
		for i, ob := range opts.OrderBy {
			if ob.Direction != AscDirection && ob.Direction != DescDirection {
				return fmt.Errorf(
					"OrderBy: invalid direction %q for entry %d, must be ASC or DESC",
					ob.Direction, i,
				)
			}
		}
	}

	return nil
}

func ensureQueryOptions(opts **options.QueryOptions) {
	if *opts == nil {
		*opts = &options.QueryOptions{}
	}
}

// DBActions defines the interface required by FluentDB to execute all types of database operations.
// It combines read, write, and query building capabilities.
type DBActions interface {
	reader
	writer
	upserter
	introspector
}

// ReturningExecutor is an optional extension of DBActions that executes a
// mutation returning rows: INSERT, UPDATE, or DELETE with PostgreSQL RETURNING
// or MSSQL OUTPUT. The built-in drivers and their transactions implement it,
// and the mutation builders' ExecReturning requires it. Implementations must
// run the statement on a writable connection, never a read replica.
type ReturningExecutor interface {
	ExecReturning(ctx context.Context, query string, args ...any) (*RowsAdapter, error)
}

func requireReturningColumns(operation string, opts *options.QueryOptions) error {
	if opts == nil || len(opts.Returning) == 0 {
		return fmt.Errorf("%s: Returning columns not specified", operation)
	}
	return nil
}

func execReturning(
	ctx context.Context,
	actions DBActions,
	operation string,
	query string,
	args []any,
) (*RowsAdapter, error) {
	executor, ok := actions.(ReturningExecutor)
	if !ok {
		return nil, fmt.Errorf("%s: %T does not implement ReturningExecutor", operation, actions)
	}
	rows, err := executor.ExecReturning(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: failed to execute mutation: %w", operation, err)
	}
	return rows, nil
}

// FluentDB provides a fluent/builder interface for constructing and executing database queries.
// It acts as an entry point for building SELECT, INSERT, UPDATE, and DELETE operations
// with a chainable, ergonomic API while reusing the database operation interfaces.
type FluentDB struct {
	db DBActions
}

// NewFluentDB creates a new FluentDB instance that wraps the provided DB interface.
//
// Parameters:
//
//	db: The underlying database interface to execute queries.
//
// Returns:
//
//	*FluentDB: A new fluent database builder.
//
// Example:
//
//	result, err := NewFluentDB(db).
//	    Select("users", "id", "name", "email").
//	    Where(cdt.NewExpr().Column("age").Op(">").Value(18)).
//	    Get()
func NewFluentDB(db DBActions) *FluentDB {
	return &FluentDB{db: db}
}

// Select begins a SELECT query by specifying the table and columns.
//
// Parameters:
//
//	table: The name of the table to query.
//	columns: The column names to select (use "*" or omit for all columns). Each
//	         must be an identifier; expressions go through ColumnExpr.
//
// Returns:
//
//	*SelectBuilder: A builder for chaining additional query parameters.
//
// Example:
//
//	NewFluentDB(db).
//	    Select("users", "id", "name").
//	    Where(...).
//	    Get()
func (f *FluentDB) Select(table string, columns ...string) *SelectBuilder {
	if len(columns) == 0 {
		columns = []string{"*"}
	}
	return &SelectBuilder{
		db:      f.db,
		table:   table,
		columns: cdt.Cols(columns...),
	}
}

// SelectFrom is Select on the rows of a query instead of a table. alias is what
// their columns are qualified with.
//
//	perDay := fdb.Select("stops", "day").ColumnExpr(cdt.Count(cdt.Col("*")), "n").GroupBy("day").Subquery()
//	fdb.SelectFrom(perDay, "d").ColumnExpr(cdt.Max(cdt.Col("d.n")), "busiest")
func (f *FluentDB) SelectFrom(q cdt.Query, alias string, columns ...string) *SelectBuilder {
	s := f.Select(alias, columns...)
	if q == nil {
		q = subquery{} // fails when built, instead of reading a table named alias
	}
	s.opts = &options.QueryOptions{From: q}
	return s
}

// Insert begins an INSERT query.
//
// Returns:
//
//	*InsertBuilder: A builder for specifying table and values.
//
// Example:
//
//	NewFluentDB(db).
//	    Insert().
//	    Into("users").
//	    Values(map[string]any{"name": "John", "age": 30}).
//	    Exec()
func (f *FluentDB) Insert() *InsertBuilder {
	return &InsertBuilder{
		db: f.db,
	}
}

// Update begins an UPDATE query by specifying the table.
//
// Parameters:
//
//	table: The name of the table to update.
//
// Returns:
//
//	*UpdateBuilder: A builder for specifying values and conditions.
//
// Example:
//
//	NewFluentDB(db).
//	    Update("users").
//	    Set("age", 31).
//	    Where(cdt.NewExpr().Column("id").Op("=").Value(1)).
//	    Exec()
func (f *FluentDB) Update(table string) *UpdateBuilder {
	return &UpdateBuilder{
		db:    f.db,
		table: table,
		data:  make(map[string]any),
	}
}

// Delete begins a DELETE query.
//
// Returns:
//
//	*DeleteBuilder: A builder for specifying the table and conditions.
//
// Example:
//
//	NewFluentDB(db).
//	    Delete().
//	    From("users").
//	    Where(cdt.NewExpr().Column("id").Op("=").Value(1)).
//	    Exec()
func (f *FluentDB) Delete() *DeleteBuilder {
	return &DeleteBuilder{
		db: f.db,
	}
}

// SelectBuilder is a fluent builder for SELECT queries.
// It allows chainable method calls to construct complex queries with
// joins, conditions, ordering, and pagination.
type SelectBuilder struct {
	db         DBActions
	table      string
	columns    []cdt.Expression
	joins      []cdt.Join
	conditions cdt.Condition
	opts       *options.QueryOptions
}

// WithTx specifies a transaction to execute this query within.
// If a transaction is provided, the query will use the transaction's database operations
// instead of the original database connection.
//
// Parameters:
//
//	tx: A Tx interface (typically from DB.Begin()).
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
func (s *SelectBuilder) WithTx(tx Tx) *SelectBuilder {
	if tx != nil {
		s.db = tx
	}
	return s
}

// As gives the table an alias, needed to join a table to itself. Columns are
// then qualified with the alias.
//
//	Select("employees", "e.name", "m.name").As("e").
//	    LeftJoinOn("employees", "m", cdt.Compare(cdt.Col("m.id"), "=", cdt.Col("e.manager_id")))
func (s *SelectBuilder) As(alias string) *SelectBuilder {
	ensureQueryOptions(&s.opts)
	s.opts.Alias = alias
	return s
}

// With names a query the SELECT can read like a table, in Select itself or in a
// join. A later With can read an earlier one.
//
//	open := fdb.Select("routes", "id", "asset_id").Where(isOpen).Subquery()
//	fdb.Select("open").With("open", open)
func (s *SelectBuilder) With(name string, q cdt.Query) *SelectBuilder {
	return s.withCTE(options.CTE{Name: name, Query: q})
}

// WithRecursive adds a recursive query built by Recursive.
func (s *SelectBuilder) WithRecursive(cte options.CTE) *SelectBuilder { return s.withCTE(cte) }

func (s *SelectBuilder) withCTE(cte options.CTE) *SelectBuilder {
	ensureQueryOptions(&s.opts)
	s.opts.With = append(s.opts.With, cte)
	return s
}

// Recursive is a query over rows that point to each other, such as a tree:
// anchor returns the first rows, and step, which reads the query by its name,
// the rows next to those of the round before, until it finds none.
//
//	up := v1.Recursive("up", []string{"id", "parent_id"},
//	    fdb.Select("places", "id", "parent_id").Where(isStart).Subquery(),
//	    fdb.Select("places", "p.id", "p.parent_id").As("p").
//	        InnerJoinOn("up", "u", cdt.Compare(cdt.Col("p.id"), "=", cdt.Col("u.parent_id"))).Subquery())
//	fdb.Select("up", "id").WithRecursive(up)
//
// Rows that point in a circle never end: MySQL and MSSQL stop with an error
// after 1000 rounds, PostgreSQL and SQLite do not stop. Count the rounds in a
// column and compare it in step when the data can hold a circle. MSSQL wants
// that column to have one type in both queries, so give it to each with cdt.Cast.
func Recursive(name string, columns []string, anchor, step cdt.Query) options.CTE {
	return options.CTE{Name: name, Columns: columns, Query: anchor, Step: step}
}

// ForUpdate locks the rows read until the transaction ends: no other can change
// them or lock them, and reading them without a lock stays possible. It needs
// WithTx, except in a Subquery of a statement that changes rows, where the lock
// guards that statement. It locks the main table, or those named, by alias
// where they have one.
//
//	job, err := fdb.Select("jobs").Where(isQueued).OrderByAsc("id").
//	    ForUpdate().SkipLocked().WithTx(tx).One(ctx)
//
// MySQL and MSSQL lock every row they look at, so give a limited query an
// index that finds its rows in order: without one they lock the whole table,
// and a second SkipLocked finds nothing. For the same reason, compare with "="
// rather than In when an UPDATE takes one row from such a Subquery: for In,
// MySQL can look at every row of the table and wait for a locked one. MSSQL can
// make plain reads wait too, unless the database uses READ_COMMITTED_SNAPSHOT.
//
// SQLite has no row locks, so there it changes nothing. Only one transaction
// can write at a time, and one that writes after another has changed what it
// read fails instead of overwriting it.
func (s *SelectBuilder) ForUpdate(tables ...string) *SelectBuilder {
	return s.lock(options.LockUpdate, tables)
}

// ForShare is ForUpdate for rows that must only stay as they are: several
// transactions can hold it at once, and none can change the rows meanwhile.
//
// On MySQL, find the rows by primary key or select a column that the index used
// does not hold: when the index answers the whole query, MySQL's shared lock is
// on the index entry alone, and the row's other columns can still change.
func (s *SelectBuilder) ForShare(tables ...string) *SelectBuilder {
	return s.lock(options.LockShare, tables)
}

// SkipLocked makes ForUpdate or ForShare leave out rows another transaction
// has locked, so that several workers can each take the next job of a queue.
func (s *SelectBuilder) SkipLocked() *SelectBuilder {
	s.ensureLock().SkipLocked = true
	return s
}

// NoWait makes ForUpdate or ForShare fail with dberror.ErrLockNotAvailable when
// another transaction has locked a row, instead of waiting for it.
func (s *SelectBuilder) NoWait() *SelectBuilder {
	s.ensureLock().NoWait = true
	return s
}

func (s *SelectBuilder) lock(mode options.LockMode, tables []string) *SelectBuilder {
	lock := s.ensureLock()
	lock.Mode, lock.Tables = mode, slices.Clone(tables)
	return s
}

func (s *SelectBuilder) ensureLock() *options.Lock {
	ensureQueryOptions(&s.opts)
	if s.opts.Lock == nil {
		s.opts.Lock = &options.Lock{}
	}
	return s.opts.Lock
}

// Where adds a WHERE condition to the SELECT query.
// Conditions are combined with any existing conditions using AND logic.
//
// Parameters:
//
//	cond: A Condition object (e.g., from cdt.NewExpr(), cdt.NewAnd(), etc.).
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
func (s *SelectBuilder) Where(cond cdt.Condition) *SelectBuilder {
	if cond == nil {
		return s
	}
	if s.conditions == nil {
		s.conditions = cond
	} else {
		s.conditions = cdt.NewAnd().Conditions(s.conditions, cond)
	}
	return s
}

// Join adds a single JOIN clause to the SELECT query.
//
// Parameters:
//
//	join: A Join struct describing the join operation.
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
func (s *SelectBuilder) Join(join cdt.Join) *SelectBuilder {
	if s.joins == nil {
		s.joins = make([]cdt.Join, 0)
	}
	s.joins = append(s.joins, join)
	return s
}

// Joins adds multiple JOIN clauses to the SELECT query.
//
// Parameters:
//
//	joins: A slice of Join structs.
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
func (s *SelectBuilder) Joins(joins []cdt.Join) *SelectBuilder {
	if len(joins) == 0 {
		return s
	}
	if s.joins == nil {
		s.joins = make([]cdt.Join, 0, len(joins))
	}
	s.joins = append(s.joins, joins...)
	return s
}

// JoinOn adds a JOIN with a condition-based ON clause.
//
// The ON condition is rendered by Vessel. Conditions with values are rejected
// by the current join builder; use this for column predicates and unary checks
// such as condition.IsNull("tu.deleted_at").
func (s *SelectBuilder) JoinOn(joinType, table, alias string, on cdt.Condition) *SelectBuilder {
	return s.Join(cdt.Join{Type: joinType, Table: table, Alias: alias, On: on})
}

// LeftJoinOn adds a LEFT JOIN with a condition-based ON clause.
func (s *SelectBuilder) LeftJoinOn(table, alias string, on cdt.Condition) *SelectBuilder {
	return s.JoinOn("LEFT", table, alias, on)
}

// InnerJoinOn adds an INNER JOIN with a condition-based ON clause.
func (s *SelectBuilder) InnerJoinOn(table, alias string, on cdt.Condition) *SelectBuilder {
	return s.JoinOn("INNER", table, alias, on)
}

// JoinSubquery adds an INNER JOIN with the rows of a query. A column the query
// computes needs an alias to be named here.
//
//	last := fdb.Select("fixes", "asset_id").ColumnExpr(cdt.Max(cdt.Col("fixed_at")), "at").
//	    GroupBy("asset_id").Subquery()
//	fdb.Select("assets", "a.id", "last.at").As("a").
//	    JoinSubquery(last, "last", cdt.Compare(cdt.Col("last.asset_id"), "=", cdt.Col("a.id")))
func (s *SelectBuilder) JoinSubquery(q cdt.Query, alias string, on cdt.Condition) *SelectBuilder {
	return s.Join(cdt.Join{Query: q, Alias: alias, On: on})
}

// LeftJoinSubquery is JoinSubquery as a LEFT JOIN.
func (s *SelectBuilder) LeftJoinSubquery(q cdt.Query, alias string, on cdt.Condition) *SelectBuilder {
	return s.Join(cdt.Join{Type: "LEFT", Query: q, Alias: alias, On: on})
}

// JoinLateral joins each row with those of a query that can refer to it, such
// as the latest event of each member. Rows without any are left out.
//
//	last := fdb.Select("fixes", "f.speed").As("f").
//	    Where(cdt.Compare(cdt.Col("f.asset_id"), "=", cdt.Col("a.id"))).
//	    OrderByDesc("f.fixed_at").Limit(1).Subquery()
//	fdb.Select("assets", "a.id", "last.speed").As("a").LeftJoinLateral(last, "last")
//
// SQLite has no lateral join. For the first row of each group, a RowNumber
// over a window, filtered with SelectFrom, runs on every database.
func (s *SelectBuilder) JoinLateral(q cdt.Query, alias string) *SelectBuilder {
	return s.Join(cdt.Join{Query: q, Alias: alias, Lateral: true})
}

// LeftJoinLateral is JoinLateral keeping the rows without any, with NULLs.
func (s *SelectBuilder) LeftJoinLateral(q cdt.Query, alias string) *SelectBuilder {
	return s.Join(cdt.Join{Type: "LEFT", Query: q, Alias: alias, Lateral: true})
}

// Column appends a safely quoted projection column. The name must be an
// identifier (`name`, `table.name`, `table.*`); expressions go through
// ColumnExpr.
func (s *SelectBuilder) Column(column string) *SelectBuilder {
	if column == "" {
		return s
	}
	s.appendColumn(cdt.Col(column))
	return s
}

// ColumnAs appends a safely quoted projection column with an alias.
func (s *SelectBuilder) ColumnAs(column, alias string) *SelectBuilder {
	if column == "" {
		return s
	}
	return s.ColumnExpr(cdt.Col(column), alias)
}

// ColumnExpr appends an expression to the select list, with an alias unless
// alias is empty. The expression's arguments are bound ahead of the WHERE
// clause's, in the order its placeholders appear.
//
//	Select("route_stops").
//	    Column("route_id").
//	    ColumnExpr(cdt.RawExpr("COUNT(*)"), "stops")
func (s *SelectBuilder) ColumnExpr(expr cdt.Expression, alias string) *SelectBuilder {
	if expr == nil {
		return s
	}
	if alias != "" {
		expr = cdt.As(expr, alias)
	}
	s.appendColumn(expr)
	return s
}

// ColumnRaw appends a trusted raw projection fragment.
//
// The SQL fragment is caller-owned and is not quoted or parameterized. Only pass
// trusted, allowlisted SQL syntax here; values should still be supplied through
// parameterized conditions where possible.
func (s *SelectBuilder) ColumnRaw(sql string) *SelectBuilder {
	if sql == "" {
		return s
	}
	s.appendColumn(cdt.RawExpr(sql))
	return s
}

// ColumnRawAs appends a trusted raw projection fragment with a safely quoted alias.
func (s *SelectBuilder) ColumnRawAs(sql, alias string) *SelectBuilder {
	if sql == "" {
		return s
	}
	if alias == "" {
		return s.ColumnRaw(sql)
	}
	return s.ColumnExpr(cdt.RawExpr(sql), alias)
}

// appendColumn adds to the select list, replacing the default `*` that
// Select puts there when no columns are given.
func (s *SelectBuilder) appendColumn(column cdt.Expression) {
	if len(s.columns) == 1 && s.columns[0] == cdt.Col("*") {
		s.columns = []cdt.Expression{column}
		return
	}
	s.columns = append(s.columns, column)
}

// OrderBy adds an ORDER BY clause to the SELECT query.
// Can be called multiple times to order by multiple columns.
//
// Parameters:
//
//	column: The column name to order by.
//	direction: The sort direction ("ASC" or "DESC", case-insensitive).
//	           Defaults to "ASC" if empty.
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
//
// Note: Direction validation is deferred to execution time (Get, GetRaw, etc.).
func (s *SelectBuilder) OrderBy(column, direction string) *SelectBuilder {
	return s.OrderByExpr(cdt.Col(column), direction)
}

// OrderByExpr adds an ORDER BY entry for any expression, such as
// cdt.RawExpr("LOWER(name)"). Its arguments are bound after HAVING's.
func (s *SelectBuilder) OrderByExpr(expr cdt.Expression, direction string) *SelectBuilder {
	ensureQueryOptions(&s.opts)
	if s.opts.OrderBy == nil {
		s.opts.OrderBy = make([]options.OrderBy, 0)
	}
	dir := direction
	if dir == "" {
		dir = AscDirection
	} else {
		dir = strings.ToUpper(dir)
	}
	s.opts.OrderBy = append(s.opts.OrderBy, options.OrderBy{
		Expr:      expr,
		Direction: dir,
	})
	return s
}

// OrderByNulls adds an ORDER BY entry that places NULLs first or last
// (NullsFirst, NullsLast) on every database, which otherwise disagree.
//
//	OrderByNulls(cdt.Col("completed_at"), v1.DescDirection, v1.NullsLast)
func (s *SelectBuilder) OrderByNulls(expr cdt.Expression, direction, nulls string) *SelectBuilder {
	s.OrderByExpr(expr, direction)
	s.opts.OrderBy[len(s.opts.OrderBy)-1].Nulls = nulls
	return s
}

// OrderByAsc adds an ascending ORDER BY clause to the SELECT query.
func (s *SelectBuilder) OrderByAsc(column string) *SelectBuilder {
	return s.OrderBy(column, AscDirection)
}

// OrderByDesc adds a descending ORDER BY clause to the SELECT query.
func (s *SelectBuilder) OrderByDesc(column string) *SelectBuilder {
	return s.OrderBy(column, DescDirection)
}

// Limit sets the maximum number of rows to return.
//
// Parameters:
//
//	limit: Maximum number of rows (can be any value; validation occurs at execution time).
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
//
// Note: Limit validation is deferred to execution time (Get, GetRaw, etc.).
func (s *SelectBuilder) Limit(limit int) *SelectBuilder {
	ensureQueryOptions(&s.opts)
	s.opts.Limit = &limit
	return s
}

// Offset sets the number of rows to skip before returning results.
//
// Parameters:
//
//	offset: The number of rows to skip (can be any value; validation occurs at execution time).
//
// Returns:
//
//	*SelectBuilder: The builder for method chaining.
//
// Note: Offset validation is deferred to execution time (Get, GetRaw, etc.).
func (s *SelectBuilder) Offset(offset int) *SelectBuilder {
	ensureQueryOptions(&s.opts)
	s.opts.Offset = &offset
	return s
}

// GroupBy adds one or more GROUP BY columns to the SELECT query.
func (s *SelectBuilder) GroupBy(columns ...string) *SelectBuilder {
	return s.GroupByExpr(cdt.Cols(columns...)...)
}

// GroupByExpr adds GROUP BY entries for any expressions, such as
// cdt.RawExpr("DATE(created_at)"). Their arguments are bound after WHERE's.
func (s *SelectBuilder) GroupByExpr(exprs ...cdt.Expression) *SelectBuilder {
	if len(exprs) == 0 {
		return s
	}
	ensureQueryOptions(&s.opts)
	s.opts.GroupBy = append(s.opts.GroupBy, exprs...)
	return s
}

// HavingRaw adds a raw HAVING condition to the SELECT query, ANDed with any
// other, as Having does.
//
// The SQL fragment is caller-owned and is not quoted or parameterized. Only pass
// trusted, allowlisted SQL syntax here; values should still be supplied through
// parameterized conditions where possible.
func (s *SelectBuilder) HavingRaw(sql string) *SelectBuilder {
	return s.Having(cdt.RawExpr(sql))
}

// Having adds a parameterized HAVING condition for the SELECT query.
func (s *SelectBuilder) Having(cond cdt.Condition) *SelectBuilder {
	if cond == nil {
		return s
	}
	ensureQueryOptions(&s.opts)
	if s.opts.HavingCondition == nil {
		s.opts.HavingCondition = cond
	} else {
		s.opts.HavingCondition = cdt.NewAnd().Conditions(s.opts.HavingCondition, cond)
	}
	return s
}

// Get executes the SELECT query and returns all matching rows as a slice of maps.
//
// Returns:
//
//	[]map[string]any: A slice of rows, each as a map of column names to values.
//	error: An error if the query fails or the table/columns are invalid.
//
// Example:
//
//	rows, err := NewFluentDB(db).
//	    Select("users", "id", "name").
//	    Where(cdt.NewExpr().Column("age").Op(">").Value(18)).
//	    Get()
func (s *SelectBuilder) Get(ctx context.Context) ([]map[string]any, error) {
	if s.table == "" {
		return nil, fmt.Errorf("SelectBuilder.Get: table not specified")
	}
	if err := validateQueryOptions(s.opts); err != nil {
		return nil, fmt.Errorf("SelectBuilder.Get: invalid query options: %w", err)
	}
	rows, err := s.db.Get(ctx, s.table, s.columns, s.joins, s.conditions, s.opts)
	if err != nil {
		return nil, fmt.Errorf("SelectBuilder.Get: failed to get rows: %w", err)
	}
	return rows, nil
}

// Subquery returns the SELECT for use inside another statement: with
// cdt.Exists or cdt.In, as a value in Set or Values, compared to a column, or
// in the select list with ColumnExpr. It is a copy: the builder may go on
// changing afterwards. An invalid SELECT fails when the statement around it is
// built.
//
//	latest := fdb.Select("fixes", "f.speed").As("f").
//	    Where(cdt.Compare(cdt.Col("f.asset_id"), "=", cdt.Col("a.id"))).
//	    OrderByDesc("f.fixed_at").Limit(1).Subquery()
//	fdb.Select("assets", "a.id").As("a").ColumnExpr(latest, "speed")
func (s *SelectBuilder) Subquery() cdt.Query {
	var opts *options.QueryOptions
	if s.opts != nil {
		frozen := *s.opts
		frozen.GroupBy = slices.Clone(frozen.GroupBy)
		frozen.OrderBy = slices.Clone(frozen.OrderBy)
		frozen.With = slices.Clone(frozen.With)
		if frozen.Lock != nil {
			lock := *frozen.Lock
			frozen.Lock = &lock
		}
		opts = &frozen
	}
	return subquery{builder.Select{
		Table: s.table, Columns: slices.Clone(s.columns), Joins: slices.Clone(s.joins), Where: s.conditions, Opts: opts,
	}}
}

// GetRaw executes the SELECT query and returns a RowsAdapter for streaming access.
// This is useful for large result sets that should not be materialized into memory all at once.
//
// Returns:
//
//	*RowsAdapter: An adapter for iterating over result rows.
//	error: An error if the query fails or the table/columns are invalid.
func (s *SelectBuilder) GetRaw(ctx context.Context) (*RowsAdapter, error) {
	if s.table == "" {
		return nil, fmt.Errorf("SelectBuilder.GetRaw: table not specified")
	}
	if err := validateQueryOptions(s.opts); err != nil {
		return nil, fmt.Errorf("SelectBuilder.GetRaw: invalid query options: %w", err)
	}
	rows, err := s.db.GetRaw(ctx, s.table, s.columns, s.joins, s.conditions, s.opts)
	if err != nil {
		return nil, fmt.Errorf("SelectBuilder.GetRaw: failed to get raw rows: %w", err)
	}
	return rows, nil
}

// SelectQuery returns the generated SELECT SQL and arguments without executing it.
func (s *SelectBuilder) SelectQuery() (string, []any, error) {
	if s.table == "" {
		return "", nil, fmt.Errorf("SelectBuilder.SelectQuery: table not specified")
	}
	if err := validateQueryOptions(s.opts); err != nil {
		return "", nil, fmt.Errorf("SelectBuilder.SelectQuery: invalid query options: %w", err)
	}
	query, args, err := s.db.GetQuery(s.table, s.columns, s.joins, s.conditions, s.opts)
	if err != nil {
		return "", nil, fmt.Errorf("SelectBuilder.SelectQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// Query returns the generated SELECT SQL and arguments without executing it.
func (s *SelectBuilder) Query() (string, []any, error) {
	return s.SelectQuery()
}

// One executes the SELECT query with Limit(1) and returns the first matching row.
// Returns an error if no rows are found.
//
// Returns:
//
//	map[string]any: The first matching row as a map of column names to values.
//	error: An error if the query fails, table/columns are invalid, or no rows are found.
//
// Example:
//
//	user, err := NewFluentDB(db).
//	    Select("users", "id", "name", "email").
//	    Where(cdt.NewExpr().Column("id").Op("=").Value(42)).
//	    One(ctx)
func (s *SelectBuilder) One(ctx context.Context) (map[string]any, error) {
	if s.table == "" {
		return nil, fmt.Errorf("SelectBuilder.One: table not specified")
	}
	if err := validateQueryOptions(s.opts); err != nil {
		return nil, fmt.Errorf("SelectBuilder.One: invalid query options: %w", err)
	}

	// Clone options and set limit to 1
	opts := s.opts
	if opts == nil {
		limit := 1
		opts = &options.QueryOptions{Limit: &limit}
	} else {
		// Make a copy to avoid modifying the original
		optsCopy := *opts
		limit := 1
		optsCopy.Limit = &limit
		opts = &optsCopy
	}

	rows, err := s.db.Get(ctx, s.table, s.columns, s.joins, s.conditions, opts)
	if err != nil {
		return nil, fmt.Errorf("SelectBuilder.One: failed to get row: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("SelectBuilder.One: no rows found")
	}
	return rows[0], nil
}

// Count executes a COUNT(*) query on the specified table with the same
// WHERE conditions and JOINs as the current builder.
//
// Returns:
//
//	int64: The number of matching rows.
//	error: An error if the query fails.
//
// Example:
//
//	count, err := NewFluentDB(db).
//	    Select("users").
//	    Where(cdt.NewExpr().Column("active").Op("=").Value(true)).
//	    Count(ctx)
func (s *SelectBuilder) Count(ctx context.Context) (int64, error) {
	if s.table == "" {
		return 0, fmt.Errorf("SelectBuilder.Count: table not specified")
	}

	counted := []cdt.Expression{countProjection("count")}
	rows, err := s.db.Get(ctx, s.table, counted, s.joins, s.conditions, s.countOptions())
	if err != nil {
		return 0, fmt.Errorf("SelectBuilder.Count: failed to count rows: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}

	countVal, exists := rows[0]["count"]
	if !exists {
		return 0, fmt.Errorf("SelectBuilder.Count: count query did not return a count value")
	}

	// Drivers deliver COUNT(*) as int64, int, uint, float, or (text protocols)
	// as string/[]byte. cvToInt64 coerces all of them.
	count, err := cvToInt64(countVal)
	if err != nil {
		return 0, fmt.Errorf("SelectBuilder.Count: unexpected count value: %w", err)
	}
	return count, nil
}

// CountRaw executes a COUNT(*) query and returns a RowsAdapter.
func (s *SelectBuilder) CountRaw(ctx context.Context, alias ...string) (*RowsAdapter, error) {
	if s.table == "" {
		return nil, fmt.Errorf("SelectBuilder.CountRaw: table not specified")
	}
	count := []cdt.Expression{countProjection(alias...)}
	rows, err := s.db.GetRaw(ctx, s.table, count, s.joins, s.conditions, s.countOptions())
	if err != nil {
		return nil, fmt.Errorf("SelectBuilder.CountRaw: failed to count rows: %w", err)
	}
	return rows, nil
}

// CountQuery returns the generated COUNT(*) SQL and arguments without executing it.
func (s *SelectBuilder) CountQuery(alias ...string) (string, []any, error) {
	if s.table == "" {
		return "", nil, fmt.Errorf("SelectBuilder.CountQuery: table not specified")
	}
	count := []cdt.Expression{countProjection(alias...)}
	query, args, err := s.db.GetQuery(s.table, count, s.joins, s.conditions, s.countOptions())
	if err != nil {
		return "", nil, fmt.Errorf("SelectBuilder.CountQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// countOptions keeps the options that say which rows there are to count.
func (s *SelectBuilder) countOptions() *options.QueryOptions {
	if s.opts == nil ||
		(s.opts.Alias == "" && s.opts.From == nil && len(s.opts.With) == 0 && s.opts.Lock == nil) {
		return nil
	}
	return &options.QueryOptions{Alias: s.opts.Alias, From: s.opts.From, With: s.opts.With, Lock: s.opts.Lock}
}

func countProjection(alias ...string) cdt.Expression {
	name := "cnt"
	if len(alias) > 0 && strings.TrimSpace(alias[0]) != "" {
		name = strings.TrimSpace(alias[0])
	}
	return cdt.As(cdt.Count(cdt.Col("*")), name)
}

// InsertBuilder is a fluent builder for INSERT queries.
// It allows specification of the table and values to insert, either as
// single or bulk operations.
type InsertBuilder struct {
	db         DBActions
	table      string
	data       map[string]any
	bulk       []map[string]any
	opts       *options.QueryOptions
	upsertOpts *options.UpsertOptions
}

// WithTx specifies a transaction to execute this query within.
// If a transaction is provided, the query will use the transaction's database operations
// instead of the original database connection.
//
// Parameters:
//
//	tx: A Tx interface (typically from DB.Begin()).
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) WithTx(tx Tx) *InsertBuilder {
	if tx != nil {
		i.db = tx
	}
	return i
}

// Into specifies the table to insert into.
//
// Parameters:
//
//	table: The name of the table.
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) Into(table string) *InsertBuilder {
	i.table = table
	return i
}

// Values sets the values for a single INSERT operation.
// Subsequent calls replace previous values.
//
// Parameters:
//
//	data: A map of column names to values.
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) Values(data map[string]any) *InsertBuilder {
	i.data = data
	i.bulk = nil // Clear bulk data when setting single values
	return i
}

// ValuesBulk sets multiple rows for a bulk INSERT operation.
// Subsequent calls replace previous bulk data.
//
// Parameters:
//
//	data: A slice of maps, each representing a row to insert.
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) ValuesBulk(data []map[string]any) *InsertBuilder {
	i.bulk = data
	i.data = nil // Clear single data when setting bulk values
	return i
}

// Set sets an individual column value for the INSERT operation.
// Multiple calls accumulate values.
//
// Parameters:
//
//	column: The column name.
//	value: The value to insert.
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) Set(column string, value any) *InsertBuilder {
	if i.data == nil {
		i.data = make(map[string]any)
	}
	i.data[column] = value
	return i
}

// SetMap sets multiple column values for the INSERT operation.
// Values from this call are merged with any existing values.
//
// Parameters:
//
//	data: A map of column names to values.
//
// Returns:
//
//	*InsertBuilder: The builder for method chaining.
func (i *InsertBuilder) SetMap(data map[string]any) *InsertBuilder {
	if i.data == nil {
		i.data = make(map[string]any)
	}
	for k, v := range data {
		i.data[k] = v
	}
	return i
}

// Columns names the columns FromSelect fills, in the order of its select list.
func (i *InsertBuilder) Columns(columns ...string) *InsertBuilder {
	i.fromSelect().Columns = slices.Clone(columns)
	return i
}

// FromSelect inserts the rows a query returns, instead of Values. It works with
// OnConflict and Returning.
//
//	fdb.Insert().Into("member_tags").Columns("member_id", "tag_id").
//	    FromSelect(fdb.Select("invited_tags").ColumnExpr(cdt.Param(member), "").Column("tag_id").
//	        Where(isInvitation).Subquery()).
//	    OnConflict("member_id", "tag_id").DoNothing().Exec(ctx)
//
// The query may read the table it fills: it sees the rows from before.
func (i *InsertBuilder) FromSelect(q cdt.Query) *InsertBuilder {
	i.fromSelect().Query = q
	return i
}

func (i *InsertBuilder) fromSelect() *options.InsertSelect {
	ensureQueryOptions(&i.opts)
	if i.opts.Select == nil {
		i.opts.Select = &options.InsertSelect{}
	}
	return i.opts.Select
}

// manyRows returns the rows of ValuesBulk, and whether the statement may insert
// several: those, or what a query returns. Rows of Values given beside a query
// are returned too, for the query builder to refuse.
func (i *InsertBuilder) manyRows() ([]map[string]any, bool) {
	selects := i.opts != nil && i.opts.Select != nil
	if selects && len(i.data) > 0 {
		return []map[string]any{i.data}, true
	}
	return i.bulk, selects || len(i.bulk) > 0
}

// Returning requests mutation RETURNING/OUTPUT columns.
//
// Returning is rendered on PostgreSQL and MSSQL. ExecReturning executes the
// mutation and returns these columns as rows; methods that return ExecResult
// reject Returning. MySQL and SQLite ignore Returning in generated preview SQL.
func (i *InsertBuilder) Returning(columns ...string) *InsertBuilder {
	if len(columns) == 0 {
		return i
	}
	ensureQueryOptions(&i.opts)
	i.opts.Returning = append(i.opts.Returning, cdt.Cols(columns...)...)
	return i
}

// ReturningExpr appends an expression to the columns Returning requests, with
// an alias unless alias is empty. It may bind values. PostgreSQL only: MSSQL's
// OUTPUT gives columns alone, so there it is refused with
// condition.ErrUnsupportedFeature.
func (i *InsertBuilder) ReturningExpr(expr cdt.Expression, alias string) *InsertBuilder {
	if expr != nil && alias != "" {
		expr = cdt.As(expr, alias)
	}
	ensureQueryOptions(&i.opts)
	i.opts.Returning = append(i.opts.Returning, expr)
	return i
}

// OnConflict configures the uniqueness target for a portable upsert.
//
// PostgreSQL and SQLite render ON CONFLICT with these columns. MySQL uses the
// table's duplicate-key constraints but still accepts the columns so Vessel can
// choose default update columns and no-op update behavior.
func (i *InsertBuilder) OnConflict(columns ...string) *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.ConflictColumns = append([]string(nil), columns...)
	return i
}

// DoNothing makes the upsert skip conflicting rows.
func (i *InsertBuilder) DoNothing() *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.Action = options.UpsertDoNothing
	return i
}

// DoUpdate makes the upsert copy inserted column values into the conflicting row.
// If columns are omitted, all inserted columns except conflict columns are updated.
func (i *InsertBuilder) DoUpdate(columns ...string) *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.Action = options.UpsertDoUpdate
	i.upsertOpts.UpdateColumns = append([]string(nil), columns...)
	return i
}

// DoUpdateSet makes the upsert set explicit values on conflict. A value can be
// computed from the existing row (its columns qualified with the table's name)
// and from the row being inserted, through cdt.Incoming. The other inserted
// columns are copied as well, unless DoUpdate names the ones to update.
func (i *InsertBuilder) DoUpdateSet(data map[string]any) *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.Action = options.UpsertDoUpdate
	i.upsertOpts.UpdateValues = data
	return i
}

// TargetWhere adds a predicate to the conflict target, rendered as
// ON CONFLICT (cols) WHERE <cond>. PostgreSQL and SQLite need it to infer a
// partial unique index (e.g. uniqueness among rows where deleted_at IS NULL).
// SQLite can't match bound values against the index predicate, so a predicate
// that binds values returns an error there. MySQL returns an error.
func (i *InsertBuilder) TargetWhere(cond cdt.Condition) *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.TargetWhere = cond
	return i
}

// UpdateWhere makes the conflict update conditional, rendered as
// DO UPDATE SET ... WHERE <cond>. Conflicting rows that don't match are left
// unchanged. Qualify columns with the table name; cdt.Incoming names the row
// being inserted. Requires DoUpdate or DoUpdateSet; MySQL returns an error.
func (i *InsertBuilder) UpdateWhere(cond cdt.Condition) *InsertBuilder {
	if i.upsertOpts == nil {
		i.upsertOpts = &options.UpsertOptions{}
	}
	i.upsertOpts.UpdateWhere = cond
	return i
}

// InsertQuery returns the generated single-row INSERT SQL and arguments without executing it.
func (i *InsertBuilder) InsertQuery() (string, []any, error) {
	if i.table == "" {
		return "", nil, fmt.Errorf("InsertBuilder.InsertQuery: table not specified")
	}
	if len(i.data) == 0 {
		return "", nil, fmt.Errorf("InsertBuilder.InsertQuery: no data provided")
	}
	if err := validateQueryOptions(i.opts); err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.InsertQuery: invalid query options: %w", err)
	}
	query, args, err := i.db.InsertQuery(i.table, i.data, i.opts)
	if err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.InsertQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// InsertsQuery returns the generated bulk INSERT SQL and arguments without executing it.
func (i *InsertBuilder) InsertsQuery() (string, []any, error) {
	if i.table == "" {
		return "", nil, fmt.Errorf("InsertBuilder.InsertsQuery: table not specified")
	}
	rows, many := i.manyRows()
	if !many {
		return "", nil, fmt.Errorf("InsertBuilder.InsertsQuery: no bulk data provided")
	}
	if err := validateQueryOptions(i.opts); err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.InsertsQuery: invalid query options: %w", err)
	}
	query, args, err := i.db.InsertsQuery(i.table, rows, i.opts)
	if err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.InsertsQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// UpsertQuery returns the generated UPSERT SQL and arguments without executing it.
func (i *InsertBuilder) UpsertQuery() (string, []any, error) {
	if i.table == "" {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertQuery: table not specified")
	}
	if len(i.data) == 0 {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertQuery: no data provided")
	}
	if i.upsertOpts == nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertQuery: upsert options not specified")
	}
	if err := validateQueryOptions(i.opts); err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertQuery: invalid query options: %w", err)
	}
	query, args, err := i.db.UpsertQuery(i.table, i.data, i.upsertOpts, i.opts)
	if err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// UpsertsQuery returns the generated bulk UPSERT SQL and arguments without executing it.
func (i *InsertBuilder) UpsertsQuery() (string, []any, error) {
	if i.table == "" {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertsQuery: table not specified")
	}
	rows, many := i.manyRows()
	if !many {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertsQuery: no bulk data provided")
	}
	if i.upsertOpts == nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertsQuery: upsert options not specified")
	}
	if err := validateQueryOptions(i.opts); err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertsQuery: invalid query options: %w", err)
	}
	query, args, err := i.db.UpsertsQuery(i.table, rows, i.upsertOpts, i.opts)
	if err != nil {
		return "", nil, fmt.Errorf("InsertBuilder.UpsertsQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// Query returns the generated INSERT SQL and arguments without executing it.
// It uses bulk insert SQL when ValuesBulk or FromSelect was called, otherwise single insert SQL.
func (i *InsertBuilder) Query() (string, []any, error) {
	_, many := i.manyRows()
	if i.upsertOpts != nil {
		if many {
			return i.UpsertsQuery()
		}
		return i.UpsertQuery()
	}
	if many {
		return i.InsertsQuery()
	}
	return i.InsertQuery()
}

// Exec executes the INSERT query and returns the result.
// Uses bulk insert if ValuesBulk was called, otherwise uses single insert.
//
// Returns:
//
//	*ExecResult: The result of the insert operation (LastInsertID, RowsAffected).
//	error: An error if the insert fails or required parameters are missing.
//
// Example:
//
//	result, err := NewFluentDB(db).
//	    Insert().
//	    Into("users").
//	    Set("name", "John").
//	    Set("email", "john@example.com").
//	    Exec(ctx)
func (i *InsertBuilder) Exec(ctx context.Context) (*ExecResult, error) {
	if i.table == "" {
		return nil, fmt.Errorf("InsertBuilder.Exec: table not specified")
	}

	rows, many := i.manyRows()
	if i.upsertOpts != nil {
		if many {
			result, err := i.Upserts(ctx)
			if err != nil {
				return nil, fmt.Errorf("InsertBuilder.Exec: failed to upsert bulk data: %w", err)
			}
			return result, nil
		}
		result, err := i.Upsert(ctx)
		if err != nil {
			return nil, fmt.Errorf("InsertBuilder.Exec: failed to upsert data: %w", err)
		}
		return result, nil
	}

	// Use bulk insert if data was provided via ValuesBulk or FromSelect
	if many {
		result, err := i.db.Inserts(ctx, i.table, rows, i.opts)
		if err != nil {
			return nil, fmt.Errorf("InsertBuilder.Exec: failed to insert bulk data: %w", err)
		}
		return result, nil
	}

	// Use single insert
	if len(i.data) == 0 {
		return nil, fmt.Errorf("InsertBuilder.Exec: no data provided")
	}
	result, err := i.db.Insert(ctx, i.table, i.data, i.opts)
	if err != nil {
		return nil, fmt.Errorf("InsertBuilder.Exec: failed to insert data: %w", err)
	}
	return result, nil
}

// Upsert executes the configured single-row upsert.
func (i *InsertBuilder) Upsert(ctx context.Context) (*ExecResult, error) {
	if i.table == "" {
		return nil, fmt.Errorf("InsertBuilder.Upsert: table not specified")
	}
	if _, many := i.manyRows(); many {
		return nil, fmt.Errorf("InsertBuilder.Upsert: several rows, or a query's, need Upserts")
	}
	if len(i.data) == 0 {
		return nil, fmt.Errorf("InsertBuilder.Upsert: no data provided")
	}
	if i.upsertOpts == nil {
		return nil, fmt.Errorf("InsertBuilder.Upsert: upsert options not specified")
	}
	result, err := i.db.Upsert(ctx, i.table, i.data, i.upsertOpts, i.opts)
	if err != nil {
		return nil, fmt.Errorf("InsertBuilder.Upsert: failed to execute upsert: %w", err)
	}
	return result, nil
}

// Upserts executes the configured bulk upsert.
func (i *InsertBuilder) Upserts(ctx context.Context) (*ExecResult, error) {
	if i.table == "" {
		return nil, fmt.Errorf("InsertBuilder.Upserts: table not specified")
	}
	rows, many := i.manyRows()
	if !many {
		return nil, fmt.Errorf("InsertBuilder.Upserts: no bulk data provided")
	}
	if i.upsertOpts == nil {
		return nil, fmt.Errorf("InsertBuilder.Upserts: upsert options not specified")
	}
	result, err := i.db.Upserts(ctx, i.table, rows, i.upsertOpts, i.opts)
	if err != nil {
		return nil, fmt.Errorf("InsertBuilder.Upserts: failed to execute upserts: %w", err)
	}
	return result, nil
}

// InsertAndFetch inserts one row and fetches it by an application-provided key.
//
// The insert and follow-up select are separate statements unless this builder is
// bound to a transaction with WithTx. For atomic create-and-fetch workflows,
// call InsertAndFetch inside WithTransaction and pass that transaction via WithTx.
// A manager runs the select on the read-write entry that got the row.
func (i *InsertBuilder) InsertAndFetch(
	ctx context.Context,
	keyColumn string,
	columns ...string,
) (map[string]any, error) {
	keyValue, err := i.validateInsertAndFetch(keyColumn)
	if err != nil {
		return nil, err
	}
	ctx = primary.Pin(ctx)
	if _, err := i.Exec(ctx); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		columns = []string{"*"}
	}
	byKey := cdt.NewExpr().Column(keyColumn).Op("=").Value(keyValue)
	rows, err := i.db.Get(ctx, i.table, cdt.Cols(columns...), nil, byKey, nil)
	if err != nil {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: failed to fetch inserted row: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: inserted row was not found")
	}
	return rows[0], nil
}

func (i *InsertBuilder) validateInsertAndFetch(keyColumn string) (any, error) {
	if i.table == "" {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: table not specified")
	}
	if keyColumn == "" {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: key column not specified")
	}
	if len(i.bulk) > 0 {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: bulk inserts are not supported")
	}
	if len(i.data) == 0 {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: no data provided")
	}
	if i.upsertOpts != nil {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: upsert is not supported")
	}
	if i.opts != nil && len(i.opts.Returning) > 0 {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: Returning is not supported; fetch by key instead")
	}
	keyValue, ok := i.data[keyColumn]
	if !ok {
		return nil, fmt.Errorf("InsertBuilder.InsertAndFetch: key column %q missing from insert data", keyColumn)
	}
	// The key is read back as a value: an expression computed by the database
	// (a RawExpr included) has no value to fetch by.
	if _, expr := keyValue.(cdt.Expression); expr {
		return nil, fmt.Errorf(
			"InsertBuilder.InsertAndFetch: key column %q must be a bound value, not an expression", keyColumn,
		)
	}
	return keyValue, nil
}

// ExecReturning executes the INSERT, or the upsert when OnConflict is configured,
// as one statement and returns the rows selected by Returning. Uses bulk insert
// SQL when ValuesBulk was called.
//
// It requires Returning columns and a dialect that executes mutation RETURNING
// (PostgreSQL) or OUTPUT (MSSQL); MySQL and SQLite return an error without
// executing the statement. ScanAll, ScanOne, and ScanRowsTo close the returned
// rows; otherwise the caller must close them.
//
// Example:
//
//	rows, err := NewFluentDB(db).
//	    Insert().
//	    Into("users").
//	    Set("email", "john@example.com").
//	    Returning("id", "created_at").
//	    ExecReturning(ctx)
func (i *InsertBuilder) ExecReturning(ctx context.Context) (*RowsAdapter, error) {
	const operation = "InsertBuilder.ExecReturning"
	if err := requireReturningColumns(operation, i.opts); err != nil {
		return nil, err
	}
	query, args, err := i.Query()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", operation, err)
	}
	return execReturning(ctx, i.db, operation, query, args)
}

// UpdateBuilder is a fluent builder for UPDATE queries.
// It allows specification of the table, values to update, conditions to filter rows,
// and optional joins for complex updates.
type UpdateBuilder struct {
	db         DBActions
	table      string
	data       map[string]any
	joins      []cdt.Join
	conditions cdt.Condition
	opts       *options.QueryOptions
}

// WithTx specifies a transaction to execute this query within.
// If a transaction is provided, the query will use the transaction's DBActions
// instead of the original database connection.
//
// Parameters:
//
//	tx: A Tx interface (typically from DB.Begin()).
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) WithTx(tx Tx) *UpdateBuilder {
	if tx != nil {
		u.db = tx
	}
	return u
}

// As gives the table an alias, to tell its columns from those of a joined
// table or subquery. The columns passed to Set are not qualified.
func (u *UpdateBuilder) As(alias string) *UpdateBuilder {
	ensureQueryOptions(&u.opts)
	u.opts.Alias = alias
	return u
}

// Set sets an individual column value for the UPDATE operation.
// Multiple calls accumulate values.
//
// Parameters:
//
//	column: The column name.
//	value: The new value.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) Set(column string, value any) *UpdateBuilder {
	if u.data == nil {
		u.data = make(map[string]any)
	}
	u.data[column] = value
	return u
}

// SetMap sets multiple column values for the UPDATE operation.
// Values from this call are merged with any existing values.
//
// Parameters:
//
//	data: A map of column names to new values.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) SetMap(data map[string]any) *UpdateBuilder {
	if u.data == nil {
		u.data = make(map[string]any)
	}
	for k, v := range data {
		u.data[k] = v
	}
	return u
}

// Where adds a WHERE condition to the UPDATE query.
// Conditions are combined with any existing conditions using AND logic.
//
// Parameters:
//
//	cond: A Condition object.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) Where(cond cdt.Condition) *UpdateBuilder {
	if cond == nil {
		return u
	}
	if u.conditions == nil {
		u.conditions = cond
	} else {
		u.conditions = cdt.NewAnd().Conditions(u.conditions, cond)
	}
	return u
}

// Join adds a single JOIN clause to the UPDATE query.
// Note: Not all databases support UPDATE with JOINs (SQLite does not).
//
// Parameters:
//
//	join: A Join struct describing the join operation.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) Join(join cdt.Join) *UpdateBuilder {
	if u.joins == nil {
		u.joins = make([]cdt.Join, 0)
	}
	u.joins = append(u.joins, join)
	return u
}

// Joins adds multiple JOIN clauses to the UPDATE query.
//
// Parameters:
//
//	joins: A slice of Join structs.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
func (u *UpdateBuilder) Joins(joins []cdt.Join) *UpdateBuilder {
	if len(joins) == 0 {
		return u
	}
	if u.joins == nil {
		u.joins = make([]cdt.Join, 0, len(joins))
	}
	u.joins = append(u.joins, joins...)
	return u
}

// JoinSubquery updates the rows that match one a query returns. The query may read
// the changed table, and lock what it reads with ForUpdate.
func (u *UpdateBuilder) JoinSubquery(q cdt.Query, alias string, on cdt.Condition) *UpdateBuilder {
	return u.Join(cdt.Join{Query: q, Alias: alias, On: on})
}

// OrderBy adds an ORDER BY clause to the UPDATE query.
// Can be called multiple times to order by multiple columns.
//
// Parameters:
//
//	column: The column name to order by.
//	direction: The sort direction ("ASC" or "DESC"). Defaults to "ASC" if empty.
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
//
// Note: Direction validation is deferred to execution time (Exec, UpdateAll).
func (u *UpdateBuilder) OrderBy(column, direction string) *UpdateBuilder {
	ensureQueryOptions(&u.opts)
	if u.opts.OrderBy == nil {
		u.opts.OrderBy = make([]options.OrderBy, 0)
	}
	dir := direction
	if dir == "" {
		dir = AscDirection
	} else {
		dir = strings.ToUpper(dir)
	}
	u.opts.OrderBy = append(u.opts.OrderBy, options.OrderBy{
		Expr:      cdt.Col(column),
		Direction: dir,
	})
	return u
}

// OrderByAsc adds an ascending ORDER BY clause to the UPDATE query.
func (u *UpdateBuilder) OrderByAsc(column string) *UpdateBuilder {
	return u.OrderBy(column, AscDirection)
}

// OrderByDesc adds a descending ORDER BY clause to the UPDATE query.
func (u *UpdateBuilder) OrderByDesc(column string) *UpdateBuilder {
	return u.OrderBy(column, DescDirection)
}

// Limit sets the maximum number of rows to update.
//
// Parameters:
//
//	limit: The maximum number of rows to update (can be any value; validation occurs at execution time).
//
// Returns:
//
//	*UpdateBuilder: The builder for method chaining.
//
// Note: Limit validation is deferred to execution time (Exec, UpdateAll).
func (u *UpdateBuilder) Limit(limit int) *UpdateBuilder {
	ensureQueryOptions(&u.opts)
	u.opts.Limit = &limit
	return u
}

// Returning requests mutation RETURNING/OUTPUT columns.
//
// Returning is rendered on PostgreSQL and MSSQL. ExecReturning executes the
// mutation and returns these columns as rows; methods that return ExecResult
// reject Returning. MySQL and SQLite ignore Returning in generated preview SQL.
func (u *UpdateBuilder) Returning(columns ...string) *UpdateBuilder {
	if len(columns) == 0 {
		return u
	}
	ensureQueryOptions(&u.opts)
	u.opts.Returning = append(u.opts.Returning, cdt.Cols(columns...)...)
	return u
}

// ReturningExpr appends an expression to the columns Returning requests, with
// an alias unless alias is empty. It may bind values. PostgreSQL only: MSSQL's
// OUTPUT gives columns alone, so there it is refused with
// condition.ErrUnsupportedFeature. In a joined statement, qualify the columns
// the expression names.
func (u *UpdateBuilder) ReturningExpr(expr cdt.Expression, alias string) *UpdateBuilder {
	if expr != nil && alias != "" {
		expr = cdt.As(expr, alias)
	}
	ensureQueryOptions(&u.opts)
	u.opts.Returning = append(u.opts.Returning, expr)
	return u
}

// UpdateQuery returns the generated UPDATE SQL and arguments without executing it.
func (u *UpdateBuilder) UpdateQuery() (string, []any, error) {
	if u.table == "" {
		return "", nil, fmt.Errorf("UpdateBuilder.UpdateQuery: table not specified")
	}
	if len(u.data) == 0 {
		return "", nil, fmt.Errorf("UpdateBuilder.UpdateQuery: no data to update")
	}
	if err := validateQueryOptions(u.opts); err != nil {
		return "", nil, fmt.Errorf("UpdateBuilder.UpdateQuery: invalid query options: %w", err)
	}
	query, args, err := u.db.UpdateQuery(u.table, u.data, u.joins, u.conditions, u.opts)
	if err != nil {
		return "", nil, fmt.Errorf("UpdateBuilder.UpdateQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// Query returns the generated UPDATE SQL and arguments without executing it.
func (u *UpdateBuilder) Query() (string, []any, error) {
	return u.UpdateQuery()
}

// Exec executes the UPDATE query and returns the result.
//
// Returns:
//
//	*ExecResult: The result of the update operation (RowsAffected).
//	error: An error if the update fails or required parameters are missing.
//
// Example:
//
//	result, err := NewFluentDB(db).
//	    Update("users").
//	    Set("age", 31).
//	    Set("updated_at", time.Now()).
//	    Where(cdt.NewExpr().Column("id").Op("=").Value(42)).
//	    Exec(ctx)
func (u *UpdateBuilder) Exec(ctx context.Context) (*ExecResult, error) {
	if u.table == "" {
		return nil, fmt.Errorf("UpdateBuilder.Exec: table not specified")
	}
	if len(u.data) == 0 {
		return nil, fmt.Errorf("UpdateBuilder.Exec: no data to update")
	}
	if u.conditions == nil {
		return nil, fmt.Errorf(
			"UpdateBuilder.Exec: WHERE condition required (use Where method or call UpdateAll for unfiltered update)")
	}
	if err := validateQueryOptions(u.opts); err != nil {
		return nil, fmt.Errorf("UpdateBuilder.Exec: invalid query options: %w", err)
	}
	result, err := u.db.Update(ctx, u.table, u.data, u.joins, u.conditions, u.opts)
	if err != nil {
		return nil, fmt.Errorf("UpdateBuilder.Exec: failed to update rows: %w", err)
	}
	return result, nil
}

// UpdateAll executes an UPDATE query without a WHERE condition.
// ⚠️ WARNING: This updates ALL rows in the table. Use with extreme caution.
// Requires explicit method call to prevent accidental data loss.
//
// Returns:
//
//	*ExecResult: The result of the update operation (RowsAffected).
//	error: An error if the update fails.
//
// Example:
//
//	// Update all users' status field
//	result, err := NewFluentDB(db).
//	    Update("users").
//	    Set("status", "inactive").
//	    UpdateAll(ctx)  // No WHERE clause
func (u *UpdateBuilder) UpdateAll(ctx context.Context) (*ExecResult, error) {
	if u.table == "" {
		return nil, fmt.Errorf("UpdateBuilder.UpdateAll: table not specified")
	}
	if err := validateQueryOptions(u.opts); err != nil {
		return nil, fmt.Errorf("UpdateBuilder.UpdateAll: invalid query options: %w", err)
	}
	if len(u.data) == 0 {
		return nil, fmt.Errorf("UpdateBuilder.UpdateAll: no data to update")
	}
	result, err := u.db.Update(ctx, u.table, u.data, u.joins, u.conditions, u.opts)
	if err != nil {
		return nil, fmt.Errorf("UpdateBuilder.UpdateAll: failed to update rows: %w", err)
	}
	return result, nil
}

// ExecReturning executes the UPDATE as one statement and returns the rows
// selected by Returning. Like Exec, it requires a WHERE condition.
//
// It requires Returning columns and a dialect that executes mutation RETURNING
// (PostgreSQL) or OUTPUT (MSSQL); MySQL and SQLite return an error without
// executing the statement. ScanAll, ScanOne, and ScanRowsTo close the returned
// rows; otherwise the caller must close them.
//
// Example:
//
//	rows, err := NewFluentDB(db).
//	    Update("jobs").
//	    Set("status", "leased").
//	    Where(cdt.NewExpr().Column("status").Op("=").Value("queued")).
//	    Returning("id", "payload").
//	    ExecReturning(ctx)
func (u *UpdateBuilder) ExecReturning(ctx context.Context) (*RowsAdapter, error) {
	const operation = "UpdateBuilder.ExecReturning"
	if err := requireReturningColumns(operation, u.opts); err != nil {
		return nil, err
	}
	if u.conditions == nil {
		return nil, fmt.Errorf("%s: WHERE condition required", operation)
	}
	query, args, err := u.UpdateQuery()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", operation, err)
	}
	return execReturning(ctx, u.db, operation, query, args)
}

// DeleteBuilder is a fluent builder for DELETE queries.
// It allows specification of the table, conditions to filter rows,
// and optional joins for complex deletes.
type DeleteBuilder struct {
	db         DBActions
	table      string
	joins      []cdt.Join
	conditions cdt.Condition
	opts       *options.QueryOptions
}

// WithTx specifies a transaction to execute this query within.
// If a transaction is provided, the query will use the transaction's DBActions
// instead of the original database connection.
//
// Parameters:
//
//	tx: A Tx interface (typically from DB.Begin()).
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
func (d *DeleteBuilder) WithTx(tx Tx) *DeleteBuilder {
	if tx != nil {
		d.db = tx
	}
	return d
}

// From specifies the table to delete from.
//
// Parameters:
//
//	table: The name of the table.
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
func (d *DeleteBuilder) From(table string) *DeleteBuilder {
	d.table = table
	return d
}

// As gives the table an alias, to tell its columns from those of a joined
// table or subquery.
func (d *DeleteBuilder) As(alias string) *DeleteBuilder {
	ensureQueryOptions(&d.opts)
	d.opts.Alias = alias
	return d
}

// Where adds a WHERE condition to the DELETE query.
// Conditions are combined with any existing conditions using AND logic.
//
// Parameters:
//
//	cond: A Condition object.
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
func (d *DeleteBuilder) Where(cond cdt.Condition) *DeleteBuilder {
	if cond == nil {
		return d
	}
	if d.conditions == nil {
		d.conditions = cond
	} else {
		d.conditions = cdt.NewAnd().Conditions(d.conditions, cond)
	}
	return d
}

// Join adds a single JOIN clause to the DELETE query.
// Note: SQLite finds the rows by _rowid_, which a WITHOUT ROWID table lacks.
//
// Parameters:
//
//	join: A Join struct describing the join operation.
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
func (d *DeleteBuilder) Join(join cdt.Join) *DeleteBuilder {
	if d.joins == nil {
		d.joins = make([]cdt.Join, 0)
	}
	d.joins = append(d.joins, join)
	return d
}

// Joins adds multiple JOIN clauses to the DELETE query.
//
// Parameters:
//
//	joins: A slice of Join structs.
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
func (d *DeleteBuilder) Joins(joins []cdt.Join) *DeleteBuilder {
	if len(joins) == 0 {
		return d
	}
	if d.joins == nil {
		d.joins = make([]cdt.Join, 0, len(joins))
	}
	d.joins = append(d.joins, joins...)
	return d
}

// JoinSubquery deletes the rows that match one a query returns. The query may read
// the changed table, and lock what it reads with ForUpdate.
func (d *DeleteBuilder) JoinSubquery(q cdt.Query, alias string, on cdt.Condition) *DeleteBuilder {
	return d.Join(cdt.Join{Query: q, Alias: alias, On: on})
}

// OrderBy adds an ORDER BY clause to the DELETE query.
// Can be called multiple times to order by multiple columns.
//
// Parameters:
//
//	column: The column name to order by.
//	direction: The sort direction ("ASC" or "DESC"). Defaults to "ASC" if empty.
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
//
// Note: Direction validation is deferred to execution time (Exec, DeleteAll).
func (d *DeleteBuilder) OrderBy(column, direction string) *DeleteBuilder {
	ensureQueryOptions(&d.opts)
	if d.opts.OrderBy == nil {
		d.opts.OrderBy = make([]options.OrderBy, 0)
	}
	dir := direction
	if dir == "" {
		dir = AscDirection
	} else {
		dir = strings.ToUpper(dir)
	}
	d.opts.OrderBy = append(d.opts.OrderBy, options.OrderBy{
		Expr:      cdt.Col(column),
		Direction: dir,
	})
	return d
}

// OrderByAsc adds an ascending ORDER BY clause to the DELETE query.
func (d *DeleteBuilder) OrderByAsc(column string) *DeleteBuilder {
	return d.OrderBy(column, AscDirection)
}

// OrderByDesc adds a descending ORDER BY clause to the DELETE query.
func (d *DeleteBuilder) OrderByDesc(column string) *DeleteBuilder {
	return d.OrderBy(column, DescDirection)
}

// Limit sets the maximum number of rows to delete.
//
// Parameters:
//
//	limit: The maximum number of rows to delete (can be any value; validation occurs at execution time).
//
// Returns:
//
//	*DeleteBuilder: The builder for method chaining.
//
// Note: Limit validation is deferred to execution time (Exec, DeleteAll).
func (d *DeleteBuilder) Limit(limit int) *DeleteBuilder {
	ensureQueryOptions(&d.opts)
	d.opts.Limit = &limit
	return d
}

// Returning requests mutation RETURNING/OUTPUT columns.
//
// Returning is rendered on PostgreSQL and MSSQL. ExecReturning executes the
// mutation and returns these columns as rows; methods that return ExecResult
// reject Returning. MySQL and SQLite ignore Returning in generated preview SQL.
func (d *DeleteBuilder) Returning(columns ...string) *DeleteBuilder {
	if len(columns) == 0 {
		return d
	}
	ensureQueryOptions(&d.opts)
	d.opts.Returning = append(d.opts.Returning, cdt.Cols(columns...)...)
	return d
}

// ReturningExpr appends an expression to the columns Returning requests, with
// an alias unless alias is empty. It may bind values. PostgreSQL only: MSSQL's
// OUTPUT gives columns alone, so there it is refused with
// condition.ErrUnsupportedFeature. In a joined statement, qualify the columns
// the expression names.
func (d *DeleteBuilder) ReturningExpr(expr cdt.Expression, alias string) *DeleteBuilder {
	if expr != nil && alias != "" {
		expr = cdt.As(expr, alias)
	}
	ensureQueryOptions(&d.opts)
	d.opts.Returning = append(d.opts.Returning, expr)
	return d
}

// DeleteQuery returns the generated DELETE SQL and arguments without executing it.
func (d *DeleteBuilder) DeleteQuery() (string, []any, error) {
	if d.table == "" {
		return "", nil, fmt.Errorf("DeleteBuilder.DeleteQuery: table not specified")
	}
	if err := validateQueryOptions(d.opts); err != nil {
		return "", nil, fmt.Errorf("DeleteBuilder.DeleteQuery: invalid query options: %w", err)
	}
	query, args, err := d.db.DeleteQuery(d.table, d.joins, d.conditions, d.opts)
	if err != nil {
		return "", nil, fmt.Errorf("DeleteBuilder.DeleteQuery: failed to build query: %w", err)
	}
	return query, args, nil
}

// Query returns the generated DELETE SQL and arguments without executing it.
func (d *DeleteBuilder) Query() (string, []any, error) {
	return d.DeleteQuery()
}

// Exec executes the DELETE query and returns the result.
//
// Returns:
//
//	*ExecResult: The result of the delete operation (RowsAffected).
//	error: An error if the delete fails or required parameters are missing.
//
// Example:
//
//	result, err := NewFluentDB(db).
//	    Delete().
//	    From("users").
//	    Where(cdt.NewExpr().Column("id").Op("=").Value(42)).
//	    Exec(ctx)
func (d *DeleteBuilder) Exec(ctx context.Context) (*ExecResult, error) {
	if d.table == "" {
		return nil, fmt.Errorf("DeleteBuilder.Exec: table not specified")
	}
	if d.conditions == nil {
		return nil, fmt.Errorf(
			"DeleteBuilder.Exec: WHERE condition required (use Where method or call DeleteAll for unfiltered delete)")
	}
	if err := validateQueryOptions(d.opts); err != nil {
		return nil, fmt.Errorf("DeleteBuilder.Exec: invalid query options: %w", err)
	}
	result, err := d.db.Delete(ctx, d.table, d.joins, d.conditions, d.opts)
	if err != nil {
		return nil, fmt.Errorf("DeleteBuilder.Exec: failed to delete rows: %w", err)
	}
	return result, nil
}

// DeleteAll executes a DELETE query without a WHERE condition.
// ⚠️ WARNING: This deletes ALL rows in the table. Use with extreme caution.
// Requires explicit method call to prevent accidental data loss.
//
// Returns:
//
//	*ExecResult: The result of the delete operation (RowsAffected).
//	error: An error if the delete fails.
//
// Example:
//
//	// Delete all inactive users
//	result, err := NewFluentDB(db).
//	    Delete().
//	    From("users").
//	    Where(cdt.NewExpr().Column("status").Op("=").Value("inactive")).
//	    Exec(ctx)
//	// For truly unfiltered delete:
//	result, err := NewFluentDB(db).
//	    Delete().
//	    From("users").
//	    DeleteAll(ctx)  // No WHERE clause
func (d *DeleteBuilder) DeleteAll(ctx context.Context) (*ExecResult, error) {
	if d.table == "" {
		return nil, fmt.Errorf("DeleteBuilder.DeleteAll: table not specified")
	}
	if err := validateQueryOptions(d.opts); err != nil {
		return nil, fmt.Errorf("DeleteBuilder.DeleteAll: invalid query options: %w", err)
	}
	result, err := d.db.Delete(ctx, d.table, d.joins, d.conditions, d.opts)
	if err != nil {
		return nil, fmt.Errorf("DeleteBuilder.DeleteAll: failed to delete rows: %w", err)
	}
	return result, nil
}

// ExecReturning executes the DELETE as one statement and returns the rows
// selected by Returning. Like Exec, it requires a WHERE condition.
//
// It requires Returning columns and a dialect that executes mutation RETURNING
// (PostgreSQL) or OUTPUT (MSSQL); MySQL and SQLite return an error without
// executing the statement. ScanAll, ScanOne, and ScanRowsTo close the returned
// rows; otherwise the caller must close them.
//
// Example:
//
//	rows, err := NewFluentDB(db).
//	    Delete().
//	    From("sessions").
//	    Where(cdt.NewExpr().Column("expires_at").Op("<").Value(now)).
//	    Returning("id").
//	    ExecReturning(ctx)
func (d *DeleteBuilder) ExecReturning(ctx context.Context) (*RowsAdapter, error) {
	const operation = "DeleteBuilder.ExecReturning"
	if err := requireReturningColumns(operation, d.opts); err != nil {
		return nil, err
	}
	if d.conditions == nil {
		return nil, fmt.Errorf("%s: WHERE condition required", operation)
	}
	query, args, err := d.DeleteQuery()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", operation, err)
	}
	return execReturning(ctx, d.db, operation, query, args)
}
