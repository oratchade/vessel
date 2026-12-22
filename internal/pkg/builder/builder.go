package builder

import (
	"fmt"
	"sort"
	"strings"

	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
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

// insert builds an INSERT query for the given table and data.
func insert(
	dialect cdt.SQLDialect,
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

	outputFragment, _, err := sqldialect.SupportedOptions(dialect, definition.QueryTypeInsert, opts, index)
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
	dialect cdt.SQLDialect,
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
	dialect cdt.SQLDialect,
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
func validateUpsertPredicates(dialect cdt.SQLDialect, upsertOpts *options.UpsertOptions) error {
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
func conflictTarget(dialect cdt.SQLDialect, upsertOpts *options.UpsertOptions, paramBase int) (string, []any, error) {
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
func conflictPredicate(dialect cdt.SQLDialect, cond cdt.Condition, paramBase int) (string, []any, error) {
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
	dialect cdt.SQLDialect,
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
	dialect cdt.SQLDialect,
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

	outputFragment, _, err := sqldialect.SupportedOptions(dialect, definition.QueryTypeInsert, opts, index)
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
