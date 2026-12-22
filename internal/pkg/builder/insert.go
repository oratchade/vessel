package builder

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// insertion is one INSERT, with conflict handling when upsert is set.
type insertion struct {
	dialect cdt.SQLDialect
	table   string
	rows    []map[string]any
	upsert  *options.UpsertOptions
	opts    *options.QueryOptions
	columns []string // set by sql
}

func (i insertion) sql() (string, []any, error) {
	if err := validateInsertOptions(i.opts); err != nil {
		return "", nil, err
	}
	query, err := i.source()
	if err != nil {
		return "", nil, err
	}
	if query != nil {
		i.columns = i.opts.Select.Columns
	} else {
		// The first row names the columns, sorted for a deterministic statement.
		i.columns = slices.Sorted(maps.Keys(i.rows[0]))
	}
	quoted := make([]string, len(i.columns))
	for n, col := range i.columns {
		quoted[n] = i.dialect.QuoteIdentifier(col)
	}
	around := &scope.InsertSource{}
	returning := func(n int) (string, []any, error) {
		return sqldialect.SupportedOptions(i.dialect, definition.QueryTypeInsert, i.opts, n)
	}
	w := newWriter(1)
	w.text("INSERT INTO ", i.dialect.QuoteIdentifier(i.table), " (", strings.Join(quoted, ", "), ")")
	if isMSSQLDialect(i.dialect) {
		w.part(" ", returning)
	}
	if query != nil {
		w.part(" ", func(n int) (string, []any, error) { return i.selected(query, around, n) })
	} else {
		w.part(" VALUES ", i.values)
	}
	if i.upsert != nil {
		w.part(" ", i.conflict)
	}
	if !isMSSQLDialect(i.dialect) {
		w.part(" ", returning)
	}
	sql, args, err := w.done()
	if err != nil {
		return "", nil, err
	}
	return around.With + sql + around.Option + ";", args, nil
}

// source returns the query the rows come from, nil when they are given.
func (i insertion) source() (cdt.Query, error) {
	if i.opts == nil || i.opts.Select == nil {
		if len(i.rows) == 0 {
			return nil, fmt.Errorf("no data provided for insertion")
		}
		return nil, nil
	}
	from := i.opts.Select
	switch {
	case len(i.rows) > 0:
		return nil, fmt.Errorf("an INSERT takes its rows from values or from a query, not both")
	case from.Query == nil || len(from.Columns) == 0:
		return nil, fmt.Errorf("an INSERT from a query needs the query and the columns it fills")
	}
	return from.Query, nil
}

// selected renders the query the rows come from. What handles a conflict could
// be read as part of that query on SQLite, and as naming its columns on MySQL,
// so there the query goes into a derived table.
func (i insertion) selected(query cdt.Query, around *scope.InsertSource, paramBase int) (string, []any, error) {
	dialect := cdt.WithScope(i.dialect, func(s *scope.Scope) { s.Insert = around })
	sql, args, err := query.QuerySQL(dialect, paramBase)
	if err != nil || i.upsert == nil || isPostgresDialect(i.dialect) {
		return sql, args, err //nolint:wrapcheck // the query names itself
	}
	sql = "SELECT * FROM (" + sql + ") AS " + i.dialect.QuoteIdentifier(nestedAlias)
	if isSQLiteDialect(i.dialect) {
		return sql + " WHERE 1 = 1", args, nil
	}
	names := make([]string, len(i.columns))
	for n := range names {
		names[n] = i.dialect.QuoteIdentifier(fmt.Sprintf("vessel_%d", n+1))
	}
	return sql + " (" + strings.Join(names, ", ") + ")", args, nil
}

// values renders the rows of VALUES.
func (i insertion) values(paramBase int) (string, []any, error) {
	var refused error
	dialect := changing(i.dialect, i.table, false, func(bool) {
		// MySQL inserts each row before it computes the next.
		if isMySQLDialect(i.dialect) && len(i.rows) > 1 {
			refused = fmt.Errorf(
				"mysql bulk INSERT with a subquery on the same table: %w", cdt.ErrUnsupportedFeature,
			)
		}
	})
	w := newWriter(paramBase)
	for n, row := range i.rows {
		if n > 0 {
			w.text(", ")
		}
		w.part("", func(n int) (string, []any, error) { return rowValues(dialect, row, i.columns, n) })
	}
	w.fail(refused)
	return w.done()
}

// rowValues renders one row's values, NULL for a column it lacks.
func rowValues(
	dialect cdt.SQLDialect, row map[string]any, columns []string, paramBase int,
) (string, []any, error) {
	w := newWriter(paramBase)
	w.text("(")
	for i, col := range columns {
		if i > 0 {
			w.text(", ")
		}
		value, ok := row[col]
		if !ok {
			w.text("NULL")
			continue
		}
		w.part("", func(n int) (string, []any, error) {
			sql, args, err := bindValue(dialect, value, n)
			if err != nil {
				return "", nil, fmt.Errorf("column %q: %w", col, err)
			}
			return sql, args, nil
		})
	}
	w.text(")")
	return w.done()
}

func validateUpsert(dialect cdt.SQLDialect, up *options.UpsertOptions) error {
	if up == nil {
		return fmt.Errorf("upsert options are required")
	}
	switch up.Action {
	case options.UpsertDoNothing, options.UpsertDoUpdate:
	case "":
		return fmt.Errorf("upsert action is required")
	default:
		return fmt.Errorf("unsupported upsert action %q", up.Action)
	}
	if isMSSQLDialect(dialect) {
		return fmt.Errorf(
			"MSSQL upsert is not supported; use an explicit transaction or raw SQL: %w", cdt.ErrUnsupportedFeature,
		)
	}
	return validateUpsertPredicates(dialect, up)
}

// validateUpsertPredicates rejects conflict predicates the action or dialect cannot render.
func validateUpsertPredicates(dialect cdt.SQLDialect, up *options.UpsertOptions) error {
	if up.TargetWhere == nil && up.UpdateWhere == nil {
		return nil
	}
	if up.UpdateWhere != nil && up.Action != options.UpsertDoUpdate {
		return fmt.Errorf("UpdateWhere requires DO UPDATE")
	}
	if isMySQLDialect(dialect) {
		return fmt.Errorf(
			"MySQL does not support conflict predicates (TargetWhere/UpdateWhere) with ON DUPLICATE KEY UPDATE: %w",
			cdt.ErrUnsupportedFeature,
		)
	}
	return nil
}

// conflict renders the clause that handles an existing row.
func (i insertion) conflict(paramBase int) (string, []any, error) {
	var refused error
	updating := i
	updating.dialect = cdt.WithScope(i.dialect, func(s *scope.Scope) {
		s.Upsert, s.Target = true, i.table
		s.TargetRead = func(correlated bool) { refused = errors.Join(refused, i.updateReadsTarget(correlated)) }
	})
	updates := i.upsert.Action == options.UpsertDoUpdate
	w := newWriter(paramBase)
	if isMySQLDialect(i.dialect) {
		if updates {
			w.part("ON DUPLICATE KEY UPDATE ", updating.conflictUpdates)
			w.fail(refused)
			return w.done()
		}
		// Assigning a column to itself is MySQL's DO NOTHING.
		if _, _, err := conflictTarget(i.dialect, i.upsert, paramBase); err != nil {
			return "", nil, err
		}
		noOp := i.dialect.QuoteIdentifier(i.upsert.ConflictColumns[0])
		return "ON DUPLICATE KEY UPDATE " + noOp + " = " + noOp, nil, nil
	}
	w.part("ON CONFLICT ", func(n int) (string, []any, error) { return conflictTarget(i.dialect, i.upsert, n) })
	if !updates {
		w.text(" DO NOTHING")
		return w.done()
	}
	w.part(" DO UPDATE SET ", updating.conflictUpdates)
	w.part("", func(n int) (string, []any, error) {
		return conflictPredicate(updating.dialect, i.upsert.UpdateWhere, n)
	})
	w.fail(refused)
	return w.done()
}

// updateReadsTarget refuses an upsert whose update has a subquery on the same
// table where that could see rows the statement has already written, which
// PostgreSQL never does, or where MySQL has no way to run it.
func (i insertion) updateReadsTarget(correlated bool) error {
	if isPostgresDialect(i.dialect) || (len(i.rows) == 1 && (!correlated || isSQLiteDialect(i.dialect))) {
		return nil
	}
	return fmt.Errorf(
		"%s upsert of several rows, or with a subquery on the same table that may refer to a row around it; "+
			"qualify its columns if it does not: %w",
		i.dialect.Name(), cdt.ErrUnsupportedFeature,
	)
}

func (i insertion) conflictUpdates(paramBase int) (string, []any, error) {
	return upsertUpdateFragment(i.dialect, i.table, i.columns, i.upsert, paramBase)
}

// conflictTarget renders "(cols)" plus the optional TargetWhere predicate starting at paramBase.
func conflictTarget(dialect cdt.SQLDialect, upsertOpts *options.UpsertOptions, paramBase int) (string, []any, error) {
	if len(upsertOpts.ConflictColumns) == 0 {
		return "", nil, fmt.Errorf("conflict columns are required")
	}
	quoted := make([]string, 0, len(upsertOpts.ConflictColumns))
	for _, col := range upsertOpts.ConflictColumns {
		if col == "" {
			return "", nil, fmt.Errorf("conflict column cannot be empty")
		}
		quoted = append(quoted, dialect.QuoteIdentifier(col))
	}
	where, args, err := conflictPredicate(dialect, upsertOpts.TargetWhere, paramBase)
	if err != nil {
		return "", nil, err
	}
	if len(args) > 0 && isSQLiteDialect(dialect) {
		return "", nil, fmt.Errorf(
			"SQLite cannot match a bound TargetWhere value against a partial index predicate; "+
				"use a predicate without bound values, such as IS NULL: %w", cdt.ErrUnsupportedFeature,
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
		return "", nil, fmt.Errorf("conflict predicate: %w", err)
	}
	return " WHERE " + sql, args, nil
}

func upsertUpdateFragment(
	dialect cdt.SQLDialect,
	table string,
	inserted []string,
	upsertOpts *options.UpsertOptions,
	startIndex int,
) (string, []any, error) {
	columns, err := upsertUpdateColumns(inserted, upsertOpts)
	if err != nil {
		return "", nil, err
	}
	incoming := "excluded.%s"
	if isMySQLDialect(dialect) {
		incoming = "VALUES(%s)"
	}
	sets := assignments{dialect: dialect, table: table}
	for _, col := range columns {
		if _, ok := upsertOpts.UpdateValues[col]; ok {
			continue
		}
		quoted := dialect.QuoteIdentifier(col)
		sets.list = append(sets.list, assignment{column: col, sql: quoted + " = " + fmt.Sprintf(incoming, quoted)})
	}
	if err := sets.add("", upsertOpts.UpdateValues, startIndex); err != nil {
		return "", nil, fmt.Errorf("update %w", err)
	}
	if len(sets.list) == 0 {
		return "", nil, fmt.Errorf("no update columns provided")
	}
	return sets.sql()
}

func upsertUpdateColumns(inserted []string, upsertOpts *options.UpsertOptions) ([]string, error) {
	columns := append([]string(nil), upsertOpts.UpdateColumns...)
	if len(columns) == 0 {
		for _, col := range inserted {
			if !slices.Contains(upsertOpts.ConflictColumns, col) {
				columns = append(columns, col)
			}
		}
	}
	sort.Strings(columns)
	for _, col := range columns {
		if col == "" {
			return nil, fmt.Errorf("update column cannot be empty")
		}
		if !slices.Contains(inserted, col) {
			return nil, fmt.Errorf("update column %q is not present in insert data", col)
		}
	}
	return columns, nil
}

// validateInsertOptions refuses options an INSERT would otherwise ignore.
func validateInsertOptions(opts *options.QueryOptions) error {
	if aliasOf(opts) != "" {
		return fmt.Errorf("INSERT does not support Alias")
	}
	return validateChangeOptions(opts)
}
