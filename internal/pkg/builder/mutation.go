package builder

import (
	"fmt"
	"slices"
	"strings"

	"tounilab.com/vessel/internal/pkg/scope"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

// mutation is what an UPDATE and a DELETE share: the table they change, the
// tables joined to it and the rows they pick.
type mutation struct {
	dialect cdt.SQLDialect
	kind    definition.QueryType
	target  tableRef
	joins   []cdt.Join
	where   cdt.Condition
	opts    *options.QueryOptions

	// readFirst writes the statement so that MySQL and SQLite find every row and
	// compute every value before they change the first: an UPDATE joins a table
	// of one row, and MySQL sorts the rows of a DELETE.
	readFirst bool
}

// update builds an UPDATE query for the given table, data, joins, and conditions.
// The joins parameter is optional and may be nil or empty.
func update(
	dialect cdt.SQLDialect,
	table string,
	data map[string]any,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	if len(data) == 0 {
		return "", nil, fmt.Errorf("builder.update: no data provided")
	}
	m := mutation{
		dialect: dialect, kind: definition.QueryTypeUpdate, target: tableRef{table, aliasOf(opts)},
		joins: joins, where: cond, opts: opts,
	}
	return m.render(func(m mutation, w *writer) { m.writeUpdate(w, data) })
}

func (m mutation) writeUpdate(w *writer, data map[string]any) {
	prefix := ""
	switch {
	case isMSSQLDialect(m.dialect):
		w.text("UPDATE ", m.dialect.QuoteIdentifier(m.target.name()))
	case isMySQLDialect(m.dialect) && (len(m.joins) > 0 || m.readFirst):
		w.text("UPDATE ", m.target.sql(m.dialect))
		m.writeJoins(w)
		// MySQL also looks for the column in the joined tables.
		prefix = m.dialect.QuoteIdentifier(m.target.name()) + "."
	default:
		w.text("UPDATE ", m.target.sql(m.dialect))
	}
	w.part(" SET ", func(n int) (string, []any, error) {
		sets := assignments{dialect: m.dialect, table: m.target.name()}
		if err := sets.add(prefix, data, n); err != nil {
			return "", nil, err
		}
		return sets.sql()
	})
}

// delete builds a DELETE query for the given table, joins, and conditions.
// The joins parameter is optional and may be nil or empty.
func delete(
	dialect cdt.SQLDialect,
	table string,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	m := mutation{
		dialect: dialect, kind: definition.QueryTypeDelete, target: tableRef{table, aliasOf(opts)},
		joins: joins, where: cond, opts: opts,
	}
	return m.render(mutation.writeDelete)
}

func (m mutation) writeDelete(w *writer) {
	target := m.dialect.QuoteIdentifier(m.target.name())
	switch {
	case isMSSQLDialect(m.dialect) && m.hasFrom():
		w.text("DELETE ", target)
	case isMySQLDialect(m.dialect) && len(m.joins) > 0:
		w.text("DELETE ", target, " FROM ", m.target.sql(m.dialect))
		m.writeJoins(w)
	case m.deletesByRowID():
		w.text("DELETE FROM ", m.dialect.QuoteIdentifier(m.target.table))
	default:
		w.text("DELETE FROM ", m.target.sql(m.dialect))
	}
}

// deletesByRowID reports whether the rows come from a subquery that joins:
// SQLite's DELETE has neither JOIN nor USING.
func (m mutation) deletesByRowID() bool {
	return len(m.joins) > 0 && isSQLiteDialect(m.dialect) && m.kind == definition.QueryTypeDelete
}

// render writes the statement, its head by writeHead. When a subquery reads
// the changed table, MySQL and SQLite may compute it after changing some rows,
// while PostgreSQL and MSSQL never do, so the statement is written again to
// read first.
func (m mutation) render(writeHead func(mutation, *writer)) (string, []any, error) {
	if err := m.validate(); err != nil {
		return "", nil, fmt.Errorf("builder.%s: %w", m.kind, err)
	}
	readsTarget := false
	m.dialect = changing(m.dialect, m.target.table, len(m.joins) > 0, func(bool) { readsTarget = true })
	write := func(m mutation) (string, []any, error) {
		w := newWriter(1)
		writeHead(m, w)
		return m.finish(w)
	}
	sql, args, err := write(m)
	if err != nil || !readsTarget || !m.changesWhileReading() {
		return sql, args, err
	}
	if m.opts != nil && (len(m.opts.OrderBy) > 0 || m.opts.Limit != nil) {
		return "", nil, fmt.Errorf(
			"builder.%s: %s OrderBy or Limit with a subquery on the changed table; "+
				"order and limit the subquery instead: %w", m.kind, m.dialect.Name(), cdt.ErrUnsupportedFeature,
		)
	}
	if len(m.joins) > 0 && m.kind == definition.QueryTypeDelete {
		return "", nil, fmt.Errorf(
			"builder.%s: %s join with a subquery on the changed table; "+
				"use Exists instead of the join: %w", m.kind, m.dialect.Name(), cdt.ErrUnsupportedFeature,
		)
	}
	m.readFirst = len(m.joins) == 0 // a joined UPDATE already reads first
	return write(m)
}

// changesWhileReading reports whether a subquery may see rows the statement
// has already changed. SQLite finds the rows of a DELETE first.
func (m mutation) changesWhileReading() bool {
	return isMySQLDialect(m.dialect) || (isSQLiteDialect(m.dialect) && m.kind == definition.QueryTypeUpdate)
}

// changing tells the statement's subqueries which table it changes.
func changing(
	dialect cdt.SQLDialect, table string, joined bool, targetRead func(correlated bool),
) cdt.SQLDialect {
	return cdt.WithScope(dialect, func(s *scope.Scope) {
		s.Target, s.Joined, s.TargetRead = table, joined, targetRead
	})
}

// hasFrom reports whether MSSQL needs a FROM clause: it names an alias and the
// joins there, not beside the changed table.
func (m mutation) hasFrom() bool { return len(m.joins) > 0 || m.target.alias != "" }

// finish writes what follows the assignments or the deleted table: MSSQL's
// OUTPUT and FROM, PostgreSQL's and SQLite's FROM or USING, WHERE, RETURNING,
// ORDER BY and LIMIT.
func (m mutation) finish(w *writer) (string, []any, error) {
	returning := func(n int) (string, []any, error) {
		return sqldialect.SupportedOptions(m.dialect, m.kind, m.returning(), n)
	}
	if isMSSQLDialect(m.dialect) {
		w.part(" ", returning)
	}
	m.writeFrom(w)
	w.part(" WHERE ", m.condition)
	if m.deletesByRowID() {
		w.text(")")
	}
	if !isMSSQLDialect(m.dialect) {
		w.part(" ", returning)
	}
	w.part(" ", func(n int) (string, []any, error) {
		return sqldialect.SupportedOptions(m.dialect, m.kind, mutationTailOptions(m.opts), n)
	})
	if m.readFirst && isMySQLDialect(m.dialect) && m.kind == definition.QueryTypeDelete {
		w.text(" ORDER BY RAND() LIMIT 18446744073709551615")
	}
	w.text(";")
	sql, args, err := w.done()
	if err != nil {
		return "", nil, fmt.Errorf("builder.%s: %w", m.kind, err)
	}
	return sql, args, nil
}

// joinsInWhere reports whether the joined tables are listed in FROM or USING,
// with what joins them in WHERE.
func (m mutation) joinsInWhere() bool {
	return len(m.joins) > 0 && !m.deletesByRowID() &&
		(isPostgresDialect(m.dialect) || isSQLiteDialect(m.dialect))
}

// writeFrom writes the FROM or USING clause that follows the changed table.
func (m mutation) writeFrom(w *writer) {
	switch {
	case m.deletesByRowID():
		w.text(" WHERE _rowid_ IN (SELECT ", m.dialect.QuoteIdentifier(m.target.name()), "._rowid_ FROM ",
			m.target.sql(m.dialect))
		m.writeJoins(w)
	case isMSSQLDialect(m.dialect) && m.hasFrom():
		w.text(" FROM ", m.target.sql(m.dialect))
		m.writeJoins(w)
	case m.joinsInWhere():
		keyword := " FROM "
		if m.kind == definition.QueryTypeDelete {
			keyword = " USING "
		}
		for i, j := range m.joins {
			if i > 0 {
				keyword = ", "
			}
			w.part(keyword, func(n int) (string, []any, error) { return j.Source(m.dialect, n) })
		}
	case m.readFirst && isSQLiteDialect(m.dialect):
		w.text(" FROM ", m.oneRow())
	}
}

// writeJoins writes the joins as JOIN clauses.
func (m mutation) writeJoins(w *writer) {
	if m.readFirst {
		w.text(" INNER JOIN ", m.oneRow())
	}
	for _, j := range m.joins {
		w.part(" ", func(n int) (string, []any, error) { return j.ToSQLWithArgs(m.target.name(), m.dialect, n) })
	}
}

func (m mutation) oneRow() string {
	return "(SELECT 1) AS " + m.dialect.QuoteIdentifier(nestedAlias)
}

// condition renders the WHERE clause: the caller's condition, behind the join
// predicates where the joined tables are listed in FROM or USING.
func (m mutation) condition(paramBase int) (string, []any, error) {
	w := newWriter(paramBase)
	if m.joinsInWhere() {
		for i, join := range m.joins {
			if i > 0 {
				w.text(" AND ")
			}
			w.part("", func(n int) (string, []any, error) { return m.joinPredicate(join, n) })
		}
	}
	if m.where == nil {
		return w.done()
	}
	where := newWriter(w.next())
	where.part("", func(n int) (string, []any, error) { return m.where.ToSQL(m.dialect, n) })
	sql, args, err := where.done()
	if err != nil {
		return "", nil, fmt.Errorf("condition: %w", err)
	}
	if m.joinsInWhere() && sql != "" {
		sql = " AND (" + sql + ")" // an OR in the caller's condition must not escape the join
	}
	w.text(sql)
	w.args = append(w.args, args...)
	return w.done()
}

// validateChangeOptions refuses, on a statement that changes a table, options
// only a SELECT has.
func validateChangeOptions(opts *options.QueryOptions) error {
	if len(withOf(opts)) > 0 {
		return fmt.Errorf("%s belongs on a SELECT: %w", "With", cdt.ErrUnsupportedFeature)
	}
	if fromOf(opts) != nil {
		return fmt.Errorf("%s belongs on a SELECT: %w", "From", cdt.ErrUnsupportedFeature)
	}
	if lockOf(opts) != nil {
		return fmt.Errorf("%s belongs on a SELECT: %w", "Lock", cdt.ErrUnsupportedFeature)
	}
	return nil
}

func (m mutation) validate() error {
	if slices.ContainsFunc(m.joins, func(j cdt.Join) bool { return j.Lateral }) {
		return fmt.Errorf("a lateral join belongs on a SELECT: %w", cdt.ErrUnsupportedFeature)
	}
	if m.opts == nil {
		return nil
	}
	if err := validateChangeOptions(m.opts); err != nil {
		return err
	}
	if m.opts.Select != nil {
		return fmt.Errorf("%s does not support Select", m.kind)
	}
	if m.opts.Offset != nil {
		return fmt.Errorf("%s does not support Offset", m.kind)
	}
	if len(m.opts.OrderBy) == 0 && m.opts.Limit == nil {
		return nil
	}
	if !sqldialect.CapabilitiesFor(m.dialect).MutationOrderLimit {
		return fmt.Errorf(
			"%T does not support OrderBy or Limit for %s: %w", m.dialect, m.kind, cdt.ErrUnsupportedFeature,
		)
	}
	if len(m.joins) > 0 {
		return fmt.Errorf(
			"%T does not support OrderBy or Limit with joined %s: %w", m.dialect, m.kind, cdt.ErrUnsupportedFeature,
		)
	}
	return nil
}

// returning returns the options holding only the Returning columns. MSSQL names
// them after inserted or deleted, where the table's own name has no place.
// PostgreSQL also looks for them in the joined tables, so there they get the
// changed table's name.
func (m mutation) returning() *options.QueryOptions {
	if m.opts == nil || len(m.opts.Returning) == 0 {
		return nil
	}
	columns := slices.Clone(m.opts.Returning)
	for i, expr := range columns {
		column, ok := expr.(cdt.Column)
		if !ok {
			continue
		}
		name, own := strings.CutPrefix(column.Name(), m.target.name()+".")
		switch {
		case own && isMSSQLDialect(m.dialect):
			columns[i] = cdt.Col(name)
		case !strings.Contains(name, ".") && isPostgresDialect(m.dialect) && len(m.joins) > 0:
			columns[i] = cdt.Col(m.target.name() + "." + name)
		}
	}
	return &options.QueryOptions{Returning: columns}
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

// joinPredicate renders one join for the WHERE of a statement that lists its
// joined tables in FROM or USING.
func (m mutation) joinPredicate(join cdt.Join, paramBase int) (string, []any, error) {
	keyword, err := join.Keyword(m.dialect)
	if err != nil {
		return "", nil, fmt.Errorf("join: %w", err)
	}
	if keyword != "INNER" {
		return "", nil, fmt.Errorf(
			"%s joins a mutation's tables in FROM or USING, which has no %s JOIN: %w",
			m.dialect.Name(), keyword, cdt.ErrUnsupportedFeature,
		)
	}
	sql, args, err := join.Predicate(m.target.name(), m.dialect, paramBase)
	if err != nil {
		return "", nil, err //nolint:wrapcheck // names the join itself
	}
	if len(join.Conditions) == 0 {
		sql = "(" + sql + ")" // an OR must not escape the join
	}
	return sql, args, nil
}
