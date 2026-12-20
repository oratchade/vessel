package builder

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

type optionDialect interface {
	cdt.SQLDialect
	SupportedOptions(definition.QueryType, *options.QueryOptions, int) (string, []any, error)
}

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

// selectQ builds a SELECT query with support for columns, joins, conditions, and options.
//
//nolint:cyclop
func selectQ(
	dialect optionDialect,
	table string,
	columns []cdt.Expression,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
	joinFn func(table string, join *cdt.Join, paramBase int) (string, []any, error),
) (string, []any, error) {
	if len(columns) == 0 {
		return "", nil, fmt.Errorf("builder.selectQ: select list cannot be empty")
	}
	// The select list comes first in the statement, so its placeholders are
	// numbered first and its arguments lead.
	nextParam := 1
	cols := make([]string, len(columns))
	var colValues []any
	for i, col := range columns {
		if col == nil {
			return "", nil, fmt.Errorf("builder.selectQ: select list entry %d is nil", i)
		}
		colSQL, colArgs, err := col.ToSQL(dialect, nextParam)
		if err != nil {
			return "", nil, fmt.Errorf("builder.selectQ: select list: %w", err)
		}
		cols[i] = colSQL
		colValues = append(colValues, colArgs...)
		nextParam += len(colArgs)
	}

	sql := "SELECT " + strings.Join(cols, ", ") + " FROM " + dialect.QuoteIdentifier(table)

	join := make([]string, 0, len(joins))
	var joinValues []any
	for _, j := range joins {
		joinSQL, joinArgs, err := joinFn(table, &j, nextParam)
		if err != nil {
			return "", nil, fmt.Errorf("builder.selectQ: %w", err)
		}
		if joinSQL != "" {
			join = append(join, joinSQL)
		}
		joinValues = append(joinValues, joinArgs...)
		nextParam += len(joinArgs)
	}

	// Build condition fragment (if any)
	var where string
	var values []any
	if cond != nil {
		w, v, err := cond.ToSQL(dialect, nextParam)
		if err != nil {
			return "", nil, fmt.Errorf("builder.selectQ: %w", err)
		}
		where = w
		values = v
	}

	// compute param base for options: placeholders used so far + starting index (1-based)
	nextParam += len(values)

	opts, err := groupBySelected(dialect, columns, opts)
	if err != nil {
		return "", nil, fmt.Errorf("builder.selectQ: %w", err)
	}
	opts = nullsOnAlias(dialect, columns, opts)

	// Ask dialect to render supported options with placeholders starting at nextParam
	optFragment, optArgs, err := dialect.SupportedOptions(definition.QueryTypeSelect, opts, nextParam)
	if err != nil {
		return "", nil, fmt.Errorf("builder.selectQ: %w", err)
	}

	// assemble SQL parts
	var b strings.Builder
	b.WriteString(sql)

	if len(join) > 0 {
		b.WriteString(" ")
		b.WriteString(strings.Join(join, " "))
	}

	if where != "" {
		b.WriteString(" WHERE ")
		b.WriteString(where)
	}

	if optFragment != "" {
		b.WriteString(" ")
		b.WriteString(optFragment)
	}

	b.WriteString(";")

	// merge args: condition args first, then options args
	allArgs := make([]any, 0, len(colValues)+len(joinValues)+len(values)+len(optArgs))
	allArgs = append(allArgs, colValues...)
	allArgs = append(allArgs, joinValues...)
	allArgs = append(allArgs, values...)
	allArgs = append(allArgs, optArgs...)

	return b.String(), allArgs, nil
}

// insert builds an INSERT query for the given table and data.
func insert(
	dialect optionDialect,
	table string,
	data map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	if len(data) == 0 {
		return "", nil, fmt.Errorf("builder.insert: no data provided for insertion")
	}

	// Extract and sort column names for deterministic ordering
	columns := make([]string, 0, len(data))
	for col := range data {
		columns = append(columns, col)
	}
	sort.Strings(columns)

	index := 1
	placeholders, values := make([]string, 0), make([]any, 0)

	for _, col := range columns {
		placeholder, args, err := bindValue(dialect, data[col], index)
		if err != nil {
			return "", nil, fmt.Errorf("builder.insert: column %q: %w", col, err)
		}
		placeholders = append(placeholders, placeholder)
		values = append(values, args...)
		index += len(args)
	}

	// Quote column names
	var quotedColumns []string
	for _, col := range columns {
		quotedColumns = append(quotedColumns, dialect.QuoteIdentifier(col))
	}

	outputFragment, _, err := dialect.SupportedOptions(definition.QueryTypeInsert, opts, index)
	if err != nil {
		return "", nil, fmt.Errorf("builder.insert: %w", err)
	}

	outputPrefix, outputSuffix := "", ""
	if outputFragment != "" && isMSSQLDialect(dialect) {
		outputPrefix = " " + outputFragment
	} else if outputFragment != "" {
		outputSuffix = " " + outputFragment
	}

	return fmt.Sprintf(
		"INSERT INTO %s (%s)%s VALUES (%s)%s;",
		dialect.QuoteIdentifier(table),
		strings.Join(quotedColumns, ", "),
		outputPrefix,
		strings.Join(placeholders, ", "),
		outputSuffix,
	), values, nil
}

//nolint:cyclop
func upsert(
	dialect optionDialect,
	table string,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	if upsertOpts == nil {
		return "", nil, fmt.Errorf("builder.upsert: upsert options are required")
	}
	if upsertOpts.Action == "" {
		return "", nil, fmt.Errorf("builder.upsert: upsert action is required")
	}
	if isMSSQLDialect(dialect) {
		return "", nil, fmt.Errorf(
			"builder.upsert: MSSQL upsert is not supported; use an explicit transaction or raw SQL",
		)
	}
	if err := validateUpsertPredicates(dialect, upsertOpts); err != nil {
		return "", nil, fmt.Errorf("builder.upsert: %w", err)
	}

	baseSQL, values, err := insert(dialect, table, data, opts)
	if err != nil {
		return "", nil, fmt.Errorf("builder.upsert: %w", err)
	}
	baseSQL = strings.TrimSuffix(baseSQL, ";")

	switch upsertOpts.Action {
	case options.UpsertDoNothing:
		conflict, conflictValues, err := conflictTarget(dialect, upsertOpts, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		if isMySQLDialect(dialect) {
			noOpColumn := dialect.QuoteIdentifier(upsertOpts.ConflictColumns[0])
			return baseSQL + " ON DUPLICATE KEY UPDATE " + noOpColumn + " = " + noOpColumn + ";", values, nil
		}
		return baseSQL + " ON CONFLICT " + conflict + " DO NOTHING;", append(values, conflictValues...), nil
	case options.UpsertDoUpdate:
		var conflict string
		if !isMySQLDialect(dialect) {
			var conflictValues []any
			conflict, conflictValues, err = conflictTarget(dialect, upsertOpts, len(values)+1)
			if err != nil {
				return "", nil, err
			}
			values = append(values, conflictValues...)
		}
		fragment, extraValues, err := upsertUpdateFragment(dialect, data, upsertOpts, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		values = append(values, extraValues...)
		if isMySQLDialect(dialect) {
			return baseSQL + " ON DUPLICATE KEY UPDATE " + fragment + ";", values, nil
		}
		updateWhere, whereValues, err := conflictPredicate(dialect, upsertOpts.UpdateWhere, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		return baseSQL + " ON CONFLICT " + conflict + " DO UPDATE SET " + fragment + updateWhere + ";",
			append(values, whereValues...), nil
	default:
		return "", nil, fmt.Errorf("builder.upsert: unsupported upsert action %q", upsertOpts.Action)
	}
}

//nolint:cyclop
func upserts(
	dialect optionDialect,
	table string,
	data []map[string]any,
	upsertOpts *options.UpsertOptions,
	opts *options.QueryOptions,
) (string, []any, error) {
	if len(data) == 0 {
		return "", nil, fmt.Errorf("builder.upserts: no data provided for insertion")
	}
	if upsertOpts == nil {
		return "", nil, fmt.Errorf("builder.upserts: upsert options are required")
	}
	if upsertOpts.Action == "" {
		return "", nil, fmt.Errorf("builder.upserts: upsert action is required")
	}
	if isMSSQLDialect(dialect) {
		return "", nil, fmt.Errorf(
			"builder.upserts: MSSQL upsert is not supported; use an explicit transaction or raw SQL",
		)
	}
	if err := validateUpsertPredicates(dialect, upsertOpts); err != nil {
		return "", nil, fmt.Errorf("builder.upserts: %w", err)
	}

	baseSQL, values, err := inserts(dialect, table, data, opts)
	if err != nil {
		return "", nil, fmt.Errorf("builder.upserts: %w", err)
	}
	baseSQL = strings.TrimSuffix(baseSQL, ";")

	switch upsertOpts.Action {
	case options.UpsertDoNothing:
		conflict, conflictValues, err := conflictTarget(dialect, upsertOpts, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		if isMySQLDialect(dialect) {
			noOpColumn := dialect.QuoteIdentifier(upsertOpts.ConflictColumns[0])
			return baseSQL + " ON DUPLICATE KEY UPDATE " + noOpColumn + " = " + noOpColumn + ";", values, nil
		}
		return baseSQL + " ON CONFLICT " + conflict + " DO NOTHING;", append(values, conflictValues...), nil
	case options.UpsertDoUpdate:
		var conflict string
		if !isMySQLDialect(dialect) {
			var conflictValues []any
			conflict, conflictValues, err = conflictTarget(dialect, upsertOpts, len(values)+1)
			if err != nil {
				return "", nil, err
			}
			values = append(values, conflictValues...)
		}
		fragment, extraValues, err := upsertUpdateFragment(dialect, data[0], upsertOpts, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		values = append(values, extraValues...)
		if isMySQLDialect(dialect) {
			return baseSQL + " ON DUPLICATE KEY UPDATE " + fragment + ";", values, nil
		}
		updateWhere, whereValues, err := conflictPredicate(dialect, upsertOpts.UpdateWhere, len(values)+1)
		if err != nil {
			return "", nil, err
		}
		return baseSQL + " ON CONFLICT " + conflict + " DO UPDATE SET " + fragment + updateWhere + ";",
			append(values, whereValues...), nil
	default:
		return "", nil, fmt.Errorf("builder.upserts: unsupported upsert action %q", upsertOpts.Action)
	}
}

// validateUpsertPredicates rejects conflict predicates the action or dialect cannot render.
func validateUpsertPredicates(dialect optionDialect, upsertOpts *options.UpsertOptions) error {
	if upsertOpts.TargetWhere == nil && upsertOpts.UpdateWhere == nil {
		return nil
	}
	if upsertOpts.UpdateWhere != nil && upsertOpts.Action != options.UpsertDoUpdate {
		return fmt.Errorf("UpdateWhere requires DO UPDATE")
	}
	if isMySQLDialect(dialect) {
		return fmt.Errorf(
			"MySQL does not support conflict predicates (TargetWhere/UpdateWhere) with ON DUPLICATE KEY UPDATE",
		)
	}
	return nil
}

// conflictTarget renders "(cols)" plus the optional TargetWhere predicate starting at paramBase.
func conflictTarget(dialect optionDialect, upsertOpts *options.UpsertOptions, paramBase int) (string, []any, error) {
	if len(upsertOpts.ConflictColumns) == 0 {
		return "", nil, fmt.Errorf("builder.upsert: conflict columns are required")
	}
	quoted := make([]string, 0, len(upsertOpts.ConflictColumns))
	for _, col := range upsertOpts.ConflictColumns {
		if col == "" {
			return "", nil, fmt.Errorf("builder.upsert: conflict column cannot be empty")
		}
		quoted = append(quoted, dialect.QuoteIdentifier(col))
	}
	where, args, err := conflictPredicate(dialect, upsertOpts.TargetWhere, paramBase)
	if err != nil {
		return "", nil, err
	}
	if len(args) > 0 && isSQLiteDialect(dialect) {
		return "", nil, fmt.Errorf(
			"builder.upsert: SQLite cannot match a bound TargetWhere value against a partial index predicate; " +
				"use a predicate without bound values, such as IS NULL",
		)
	}
	return "(" + strings.Join(quoted, ", ") + ")" + where, args, nil
}

// conflictPredicate renders an optional " WHERE <cond>" fragment for an ON CONFLICT clause.
func conflictPredicate(dialect optionDialect, cond cdt.Condition, paramBase int) (string, []any, error) {
	if cond == nil {
		return "", nil, nil
	}
	sql, args, err := cond.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("builder.upsert: conflict predicate: %w", err)
	}
	return " WHERE " + sql, args, nil
}

//nolint:cyclop
func upsertUpdateFragment(
	dialect optionDialect,
	data map[string]any,
	upsertOpts *options.UpsertOptions,
	startIndex int,
) (string, []any, error) {
	columns, err := upsertUpdateColumns(data, upsertOpts)
	if err != nil {
		return "", nil, err
	}
	if len(upsertOpts.UpdateValues) > 0 {
		filtered := columns[:0]
		for _, col := range columns {
			if _, ok := upsertOpts.UpdateValues[col]; ok {
				continue
			}
			filtered = append(filtered, col)
		}
		columns = filtered
	}
	setParts := make([]string, 0, len(columns)+len(upsertOpts.UpdateValues))
	values := make([]any, 0, len(upsertOpts.UpdateValues))
	index := startIndex

	for _, col := range columns {
		quoted := dialect.QuoteIdentifier(col)
		switch {
		case isMySQLDialect(dialect):
			setParts = append(setParts, fmt.Sprintf("%s = VALUES(%s)", quoted, quoted))
		default:
			setParts = append(setParts, fmt.Sprintf("%s = excluded.%s", quoted, quoted))
		}
	}

	if len(upsertOpts.UpdateValues) > 0 {
		valueColumns := make([]string, 0, len(upsertOpts.UpdateValues))
		for col := range upsertOpts.UpdateValues {
			valueColumns = append(valueColumns, col)
		}
		sort.Strings(valueColumns)
		for _, col := range valueColumns {
			placeholder, args, err := bindValue(dialect, upsertOpts.UpdateValues[col], index)
			if err != nil {
				return "", nil, fmt.Errorf("builder.upsert: update column %q: %w", col, err)
			}
			setParts = append(setParts, fmt.Sprintf("%s = %s", dialect.QuoteIdentifier(col), placeholder))
			values = append(values, args...)
			index += len(args)
		}
	}

	if len(setParts) == 0 {
		return "", nil, fmt.Errorf("builder.upsert: no update columns provided")
	}
	return strings.Join(setParts, ", "), values, nil
}

func upsertUpdateColumns(data map[string]any, upsertOpts *options.UpsertOptions) ([]string, error) {
	columns := append([]string(nil), upsertOpts.UpdateColumns...)
	if len(columns) == 0 {
		conflict := make(map[string]struct{}, len(upsertOpts.ConflictColumns))
		for _, col := range upsertOpts.ConflictColumns {
			conflict[col] = struct{}{}
		}
		for col := range data {
			if _, ok := conflict[col]; ok {
				continue
			}
			columns = append(columns, col)
		}
	}
	sort.Strings(columns)
	for _, col := range columns {
		if col == "" {
			return nil, fmt.Errorf("builder.upsert: update column cannot be empty")
		}
		if _, ok := data[col]; !ok {
			return nil, fmt.Errorf("builder.upsert: update column %q is not present in insert data", col)
		}
	}
	return columns, nil
}

// insert builds an INSERT query for the given table and multiple rows of data.
func inserts(
	dialect optionDialect,
	table string,
	data []map[string]any,
	opts *options.QueryOptions,
) (string, []any, error) {
	if len(data) == 0 {
		return "", nil, fmt.Errorf("builder.inserts: no data provided for insertion")
	}

	// Get column names from the first row and sort them for deterministic ordering
	columns := make([]string, 0)
	for col := range data[0] {
		columns = append(columns, col)
	}
	sort.Strings(columns)

	// Build placeholders for each row
	index := 1
	var rowPlaceholders []string
	var values []any

	for _, row := range data {
		i, rowValues, rowVals, err := rowValues(dialect, row, columns, index)
		if err != nil {
			return "", nil, fmt.Errorf("builder.inserts: %w", err)
		}
		rowPlaceholders = append(rowPlaceholders, fmt.Sprintf("(%s)", strings.Join(rowValues, ", ")))
		values = append(values, rowVals...)
		index = i
	}

	// Quote column names
	var quotedColumns []string
	for _, col := range columns {
		quotedColumns = append(quotedColumns, dialect.QuoteIdentifier(col))
	}

	outputFragment, _, err := dialect.SupportedOptions(definition.QueryTypeInsert, opts, index)
	if err != nil {
		return "", nil, fmt.Errorf("builder.inserts: %w", err)
	}

	outputPrefix, outputSuffix := "", ""
	if outputFragment != "" && isMSSQLDialect(dialect) {
		outputPrefix = " " + outputFragment
	} else if outputFragment != "" {
		outputSuffix = " " + outputFragment
	}

	return fmt.Sprintf(
		"INSERT INTO %s (%s)%s VALUES %s%s;",
		dialect.QuoteIdentifier(table),
		strings.Join(quotedColumns, ", "),
		outputPrefix,
		strings.Join(rowPlaceholders, ", "),
		outputSuffix,
	), values, nil
}

func rowValues(
	dialect cdt.SQLDialect,
	row map[string]any,
	columns []string,
	index int,
) (int, []string, []any, error) {
	var rowValues []string
	var values []any
	for _, col := range columns {
		val, ok := row[col]
		if !ok {
			rowValues = append(rowValues, "NULL")
			continue
		}
		placeholder, args, err := bindValue(dialect, val, index)
		if err != nil {
			return 0, nil, nil, fmt.Errorf("column %q: %w", col, err)
		}
		rowValues = append(rowValues, placeholder)
		values = append(values, args...)
		index += len(args)
	}

	return index, rowValues, values, nil
}

// update builds an UPDATE query for the given table, data, joins, and conditions.
// The joins parameter is optional and may be nil or empty.
//
//nolint:cyclop,gocognit
func update(
	dialect optionDialect,
	table string,
	data map[string]any,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
	joinFn func(table string, join *cdt.Join, paramBase int) (string, []any, error),
) (string, []any, error) {
	sets, values, index, err := setClauses(dialect, data)
	if err != nil {
		return "", nil, fmt.Errorf("builder.update: %w", err)
	}

	sql := fmt.Sprintf("UPDATE %s", dialect.QuoteIdentifier(table))

	// Build JOIN clauses if provided
	var joinParts []string
	if len(joins) > 0 {
		for _, j := range joins {
			joinSQL, joinArgs, err := joinFn(table, &j, index)
			if err != nil {
				return "", nil, fmt.Errorf("builder.update: %w", err)
			}
			if len(joinArgs) > 0 {
				return "", nil, fmt.Errorf("builder.update: joined mutation predicates with values are not supported")
			}
			joinParts = append(joinParts, joinSQL)
		}
	}

	if err := validateMutationOptions(dialect, definition.QueryTypeUpdate, joins, opts); err != nil {
		return "", nil, fmt.Errorf("builder.update: %w", err)
	}

	outputFragment, _, err := dialect.SupportedOptions(definition.QueryTypeUpdate, returningOptions(opts), index)
	if err != nil {
		return "", nil, fmt.Errorf("builder.update: %w", err)
	}

	// Build the WHERE clause and its arguments
	var whereClause string
	if cond != nil {
		where, condValues, err := cond.ToSQL(dialect, index)
		if err != nil {
			return "", nil, fmt.Errorf("builder.update: %w", err)
		}
		whereClause = where
		values = append(values, condValues...)
		index += len(condValues)
	}

	tailFragment, tailArgs, err := dialect.SupportedOptions(
		definition.QueryTypeUpdate,
		mutationTailOptions(opts),
		index,
	)
	if err != nil {
		return "", nil, fmt.Errorf("builder.update: %w", err)
	}

	// Assemble the final query
	var b strings.Builder
	switch {
	case isMySQLDialect(dialect):
		b.WriteString(sql)
		if len(joinParts) > 0 {
			b.WriteString(" ")
			b.WriteString(strings.Join(joinParts, " "))
		}
		b.WriteString(" SET ")
		b.WriteString(strings.Join(sets, ", "))
	case isMSSQLDialect(dialect):
		b.WriteString(sql)
		b.WriteString(" SET ")
		b.WriteString(strings.Join(sets, ", "))
		if outputFragment != "" {
			b.WriteString(" ")
			b.WriteString(outputFragment)
		}
		if len(joinParts) > 0 {
			b.WriteString(" FROM ")
			b.WriteString(dialect.QuoteIdentifier(table))
			b.WriteString(" ")
			b.WriteString(strings.Join(joinParts, " "))
		}
	default:
		b.WriteString(sql)
		b.WriteString(" SET ")
		b.WriteString(strings.Join(sets, ", "))
		if len(joins) > 0 {
			b.WriteString(" FROM ")
			b.WriteString(strings.Join(joinTableRefs(dialect, joins), ", "))
		}
	}

	if whereClause != "" {
		b.WriteString(" WHERE ")
		if len(joins) > 0 && (isPostgresDialect(dialect) || isSQLiteDialect(dialect)) {
			predicates, err := joinPredicates(dialect, table, joins)
			if err != nil {
				return "", nil, fmt.Errorf("builder.update: %w", err)
			}
			b.WriteString(strings.Join(predicates, " AND "))
			b.WriteString(" AND ")
		}
		b.WriteString(whereClause)
	} else if len(joins) > 0 && (isPostgresDialect(dialect) || isSQLiteDialect(dialect)) {
		b.WriteString(" WHERE ")
		predicates, err := joinPredicates(dialect, table, joins)
		if err != nil {
			return "", nil, fmt.Errorf("builder.update: %w", err)
		}
		b.WriteString(strings.Join(predicates, " AND "))
	}

	if outputFragment != "" && !isMSSQLDialect(dialect) {
		b.WriteString(" ")
		b.WriteString(outputFragment)
	}
	if tailFragment != "" {
		b.WriteString(" ")
		b.WriteString(tailFragment)
		values = append(values, tailArgs...)
	}

	b.WriteString(";")

	return b.String(), values, nil
}

// delete builds a DELETE query for the given table, joins, and conditions.
// The joins parameter is optional and may be nil or empty.
// Note: SQLite does not support DELETE with JOINs and will return an error.
//
//nolint:cyclop,gocognit
func delete(
	dialect optionDialect,
	table string,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
	joinFn func(table string, join *cdt.Join, paramBase int) (string, []any, error),
) (string, []any, error) {
	// Check if SQLite is trying to use DELETE with JOINs
	if len(joins) > 0 {
		if dialectName := fmt.Sprintf("%T", dialect); strings.Contains(dialectName, "SQLite") {
			return "", nil, fmt.Errorf("DELETE with JOINs is not supported in SQLite")
		}
	}

	// Build JOIN clauses if provided
	var joinParts []string
	if len(joins) > 0 {
		for _, j := range joins {
			joinSQL, joinArgs, err := joinFn(table, &j, 1)
			if err != nil {
				return "", nil, fmt.Errorf("builder.delete: %w", err)
			}
			if len(joinArgs) > 0 {
				return "", nil, fmt.Errorf("builder.delete: joined mutation predicates with values are not supported")
			}
			joinParts = append(joinParts, joinSQL)
		}
	}

	if err := validateMutationOptions(dialect, definition.QueryTypeDelete, joins, opts); err != nil {
		return "", nil, fmt.Errorf("builder.delete: %w", err)
	}

	outputFragment, _, err := dialect.SupportedOptions(definition.QueryTypeDelete, returningOptions(opts), 1)
	if err != nil {
		return "", nil, fmt.Errorf("builder.delete: %w", err)
	}

	var values []any
	var whereClause string

	// Build the WHERE clause and its arguments
	if cond != nil {
		where, condValues, err := cond.ToSQL(dialect, 1)
		if err != nil {
			return "", nil, fmt.Errorf("builder.delete: %w", err)
		}
		whereClause = where
		values = condValues
	}
	nextParam := 1 + len(values)
	tailFragment, tailArgs, err := dialect.SupportedOptions(
		definition.QueryTypeDelete,
		mutationTailOptions(opts),
		nextParam,
	)
	if err != nil {
		return "", nil, fmt.Errorf("builder.delete: %w", err)
	}

	// Assemble the final query
	var b strings.Builder
	switch {
	case isMySQLDialect(dialect):
		if len(joinParts) > 0 {
			b.WriteString("DELETE ")
			b.WriteString(dialect.QuoteIdentifier(table))
			b.WriteString(" FROM ")
			b.WriteString(dialect.QuoteIdentifier(table))
			b.WriteString(" ")
			b.WriteString(strings.Join(joinParts, " "))
		} else {
			b.WriteString("DELETE FROM ")
			b.WriteString(dialect.QuoteIdentifier(table))
		}
	case isMSSQLDialect(dialect):
		if len(joinParts) > 0 {
			b.WriteString("DELETE ")
			b.WriteString(dialect.QuoteIdentifier(table))
			if outputFragment != "" {
				b.WriteString(" ")
				b.WriteString(outputFragment)
			}
			b.WriteString(" FROM ")
			b.WriteString(dialect.QuoteIdentifier(table))
			b.WriteString(" ")
			b.WriteString(strings.Join(joinParts, " "))
		} else {
			b.WriteString("DELETE FROM ")
			b.WriteString(dialect.QuoteIdentifier(table))
			if outputFragment != "" {
				b.WriteString(" ")
				b.WriteString(outputFragment)
			}
		}
	default:
		b.WriteString("DELETE FROM ")
		b.WriteString(dialect.QuoteIdentifier(table))
		if len(joins) > 0 {
			b.WriteString(" USING ")
			b.WriteString(strings.Join(joinTableRefs(dialect, joins), ", "))
		}
	}

	if whereClause != "" {
		b.WriteString(" WHERE ")
		if len(joins) > 0 && isPostgresDialect(dialect) {
			predicates, err := joinPredicates(dialect, table, joins)
			if err != nil {
				return "", nil, fmt.Errorf("builder.delete: %w", err)
			}
			b.WriteString(strings.Join(predicates, " AND "))
			b.WriteString(" AND ")
		}
		b.WriteString(whereClause)
	} else if len(joins) > 0 && isPostgresDialect(dialect) {
		b.WriteString(" WHERE ")
		predicates, err := joinPredicates(dialect, table, joins)
		if err != nil {
			return "", nil, fmt.Errorf("builder.delete: %w", err)
		}
		b.WriteString(strings.Join(predicates, " AND "))
	}

	if outputFragment != "" && !isMSSQLDialect(dialect) {
		b.WriteString(" ")
		b.WriteString(outputFragment)
	}
	if tailFragment != "" {
		b.WriteString(" ")
		b.WriteString(tailFragment)
		values = append(values, tailArgs...)
	}

	b.WriteString(";")

	return b.String(), values, nil
}

func validateMutationOptions(
	dialect cdt.SQLDialect,
	queryType definition.QueryType,
	joins []cdt.Join,
	opts *options.QueryOptions,
) error {
	if opts == nil {
		return nil
	}
	if opts.Offset != nil {
		return fmt.Errorf("%s does not support Offset", queryType)
	}
	if len(opts.OrderBy) == 0 && opts.Limit == nil {
		return nil
	}
	caps := sqldialect.CapabilitiesFor(dialect)
	if !caps.MutationOrderLimit {
		return fmt.Errorf("%s does not support OrderBy or Limit for %s", dialectTypeName(dialect), queryType)
	}
	if len(joins) > 0 {
		return fmt.Errorf("%s does not support OrderBy or Limit with joined %s", dialectTypeName(dialect), queryType)
	}
	return nil
}

func returningOptions(opts *options.QueryOptions) *options.QueryOptions {
	if opts == nil || len(opts.Returning) == 0 {
		return nil
	}
	return &options.QueryOptions{Returning: opts.Returning}
}

func mutationTailOptions(opts *options.QueryOptions) *options.QueryOptions {
	if opts == nil || (len(opts.OrderBy) == 0 && opts.Limit == nil) {
		return nil
	}
	return &options.QueryOptions{
		OrderBy: opts.OrderBy,
		Limit:   opts.Limit,
	}
}

func dialectTypeName(dialect cdt.SQLDialect) string {
	return fmt.Sprintf("%T", dialect)
}

func isMySQLDialect(dialect cdt.SQLDialect) bool {
	return dialect.Name() == cdt.DialectMySQL
}

func isPostgresDialect(dialect cdt.SQLDialect) bool {
	return dialect.Name() == cdt.DialectPostgres
}

func isSQLiteDialect(dialect cdt.SQLDialect) bool {
	return dialect.Name() == cdt.DialectSQLite
}

func isMSSQLDialect(dialect cdt.SQLDialect) bool {
	return dialect.Name() == cdt.DialectMSSQL
}

func joinTableRefs(dialect cdt.SQLDialect, joins []cdt.Join) []string {
	refs := make([]string, 0, len(joins))
	for _, join := range joins {
		ref := dialect.QuoteIdentifier(join.Table)
		if join.Alias != "" {
			ref += " AS " + dialect.QuoteIdentifier(join.Alias)
		}
		refs = append(refs, ref)
	}
	return refs
}

func joinPredicates(dialect cdt.SQLDialect, table string, joins []cdt.Join) ([]string, error) {
	predicates := make([]string, 0)
	for _, join := range joins {
		rightTable := join.Table
		if join.Alias != "" {
			rightTable = join.Alias
		}
		for _, cdt := range join.Conditions {
			predicates = append(predicates, fmt.Sprintf(
				"%s.%s = %s.%s",
				dialect.QuoteIdentifier(table), dialect.QuoteIdentifier(cdt.Left),
				dialect.QuoteIdentifier(rightTable), dialect.QuoteIdentifier(cdt.Right),
			))
		}
		if join.On != nil {
			onSQL, onArgs, err := join.On.ToSQL(dialect, 1)
			if err != nil {
				return nil, fmt.Errorf("join ON condition: %w", err)
			}
			if len(onArgs) > 0 {
				return nil, fmt.Errorf("join ON condition values are not supported")
			}
			predicates = append(predicates, onSQL)
		}
	}
	if len(predicates) == 0 {
		return nil, fmt.Errorf("joined mutation requires conditions or ON condition")
	}
	return predicates, nil
}

// groupBySelected makes a GROUP BY entry that repeats a select-list expression
// binding values the same expression to the database. PostgreSQL and MSSQL
// compare grouping expressions by structure, placeholder numbers included, so
// the entry reuses the select list's placeholders. MySQL compares two `?` as
// different expressions, and no placeholder can be reused, so it is refused.
// SQLite accepts separate placeholders. The caller's options are not changed.
func groupBySelected(
	dialect optionDialect, columns []cdt.Expression, opts *options.QueryOptions,
) (*options.QueryOptions, error) {
	if opts == nil || len(opts.GroupBy) == 0 || dialect.Name() == cdt.DialectSQLite {
		return opts, nil
	}
	groups := slices.Clone(opts.GroupBy)
	orders := slices.Clone(opts.OrderBy)
	for i, group := range groups {
		j, base := selectedAt(dialect, columns, group)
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
			if selected, _ := selectedAt(dialect, columns, order.Expr); selected == j {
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
func selectedAt(dialect optionDialect, columns []cdt.Expression, group cdt.Expression) (int, int) {
	if group == nil {
		return -1, 0
	}
	sql, args, err := group.ToSQL(dialect, 1)
	if err != nil || len(args) == 0 {
		return -1, 0
	}
	base := 1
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
func nullsOnAlias(dialect optionDialect, columns []cdt.Expression, opts *options.QueryOptions) *options.QueryOptions {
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
