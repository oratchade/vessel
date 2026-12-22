package builder

import (
	"fmt"
	"slices"
	"strings"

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
	m := mutation{dialect, definition.QueryTypeUpdate, tableRef{table, aliasOf(opts)}, joins, cond, opts}
	if err := m.validate(); err != nil {
		return "", nil, fmt.Errorf("builder.update: %w", err)
	}
	w := newWriter(1)
	if isMSSQLDialect(dialect) {
		w.text("UPDATE ", dialect.QuoteIdentifier(m.target.name()))
	} else {
		w.text("UPDATE ", m.target.sql(dialect))
	}
	prefix := ""
	if isMySQLDialect(dialect) && len(joins) > 0 {
		m.writeJoins(w)
		// MySQL also looks for the column in the joined tables.
		prefix = dialect.QuoteIdentifier(m.target.name()) + "."
	}
	w.part(" SET ", func(n int) (string, []any, error) {
		sets := assignments{dialect: dialect, table: m.target.name()}
		if err := sets.add(prefix, data, n); err != nil {
			return "", nil, err
		}
		return sets.sql()
	})
	return m.finish(w)
}

// delete builds a DELETE query for the given table, joins, and conditions.
// The joins parameter is optional and may be nil or empty.
// Note: SQLite does not support DELETE with JOINs and will return an error.
func delete(
	dialect cdt.SQLDialect,
	table string,
	joins []cdt.Join,
	cond cdt.Condition,
	opts *options.QueryOptions,
) (string, []any, error) {
	if len(joins) > 0 && isSQLiteDialect(dialect) {
		return "", nil, fmt.Errorf("DELETE with JOINs is not supported in SQLite")
	}
	m := mutation{dialect, definition.QueryTypeDelete, tableRef{table, aliasOf(opts)}, joins, cond, opts}
	if err := m.validate(); err != nil {
		return "", nil, fmt.Errorf("builder.delete: %w", err)
	}
	w := newWriter(1)
	target := dialect.QuoteIdentifier(m.target.name())
	switch {
	case isMSSQLDialect(dialect) && m.hasFrom():
		w.text("DELETE ", target)
	case len(joins) > 0 && isMySQLDialect(dialect):
		w.text("DELETE ", target, " FROM ", m.target.sql(dialect))
		m.writeJoins(w)
	default:
		w.text("DELETE FROM ", m.target.sql(dialect))
	}
	return m.finish(w)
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
	fromList := isPostgresDialect(m.dialect) || isSQLiteDialect(m.dialect)
	if isMSSQLDialect(m.dialect) {
		w.part(" ", returning)
		if m.hasFrom() {
			w.text(" FROM ", m.target.sql(m.dialect))
			m.writeJoins(w)
		}
	}
	if len(m.joins) > 0 && fromList {
		keyword := " FROM "
		if m.kind == definition.QueryTypeDelete {
			keyword = " USING "
		}
		w.text(keyword, strings.Join(joinTableRefs(m.dialect, m.joins), ", "))
	}
	w.part(" WHERE ", func(n int) (string, []any, error) { return m.condition(n, fromList) })
	if !isMSSQLDialect(m.dialect) {
		w.part(" ", returning)
	}
	w.part(" ", func(n int) (string, []any, error) {
		return sqldialect.SupportedOptions(m.dialect, m.kind, mutationTailOptions(m.opts), n)
	})
	w.text(";")
	sql, args, err := w.done()
	if err != nil {
		return "", nil, fmt.Errorf("builder.%s: %w", m.kind, err)
	}
	return sql, args, nil
}

// writeJoins writes the joins as JOIN clauses.
func (m mutation) writeJoins(w *writer) {
	for _, j := range m.joins {
		w.part(" ", func(n int) (string, []any, error) { return j.ToSQLWithArgs(m.target.name(), m.dialect, n) })
	}
}

// condition renders the WHERE clause: the caller's condition, behind the join
// predicates where the joined tables are listed in FROM or USING.
func (m mutation) condition(paramBase int, fromList bool) (string, []any, error) {
	var predicates []string
	if len(m.joins) > 0 && fromList {
		var err error
		if predicates, err = joinPredicates(m.dialect, m.target.name(), m.joins); err != nil {
			return "", nil, err
		}
	}
	if m.where == nil {
		return strings.Join(predicates, " AND "), nil, nil
	}
	sql, args, err := m.where.ToSQL(m.dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("condition: %w", err)
	}
	if len(predicates) > 0 && sql != "" {
		sql = "(" + sql + ")" // an OR in the caller's condition must not escape the join
	}
	if sql != "" {
		predicates = append(predicates, sql)
	}
	return strings.Join(predicates, " AND "), args, nil
}

func (m mutation) validate() error {
	if m.opts == nil {
		return nil
	}
	if m.opts.Offset != nil {
		return fmt.Errorf("%s does not support Offset", m.kind)
	}
	if len(m.opts.OrderBy) == 0 && m.opts.Limit == nil {
		return nil
	}
	if !sqldialect.CapabilitiesFor(m.dialect).MutationOrderLimit {
		return fmt.Errorf("%T does not support OrderBy or Limit for %s", m.dialect, m.kind)
	}
	if len(m.joins) > 0 {
		return fmt.Errorf("%T does not support OrderBy or Limit with joined %s", m.dialect, m.kind)
	}
	return nil
}

// returning returns the options holding only the Returning columns. MSSQL names
// them after inserted or deleted, where the table's own name has no place.
func (m mutation) returning() *options.QueryOptions {
	if m.opts == nil || len(m.opts.Returning) == 0 {
		return nil
	}
	columns := slices.Clone(m.opts.Returning)
	for i, expr := range columns {
		column, ok := expr.(cdt.Column)
		if !ok || !isMSSQLDialect(m.dialect) {
			continue
		}
		if name, own := strings.CutPrefix(column.Name(), m.target.name()+"."); own {
			columns[i] = cdt.Col(name)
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
		keyword, err := join.Keyword(dialect)
		if err != nil {
			return nil, fmt.Errorf("join: %w", err)
		}
		if keyword != "INNER" {
			return nil, fmt.Errorf(
				"%s joins a mutation's tables in FROM or USING, which has no %s JOIN: %w",
				dialect.Name(), keyword, cdt.ErrUnsupportedFeature,
			)
		}
		rightTable := join.Table
		if join.Alias != "" {
			rightTable = join.Alias
		}
		for _, pair := range join.Conditions {
			predicates = append(predicates, fmt.Sprintf(
				"%s.%s = %s.%s",
				dialect.QuoteIdentifier(table), dialect.QuoteIdentifier(pair.Left),
				dialect.QuoteIdentifier(rightTable), dialect.QuoteIdentifier(pair.Right),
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
			predicates = append(predicates, "("+onSQL+")")
		}
	}
	if len(predicates) == 0 {
		return nil, fmt.Errorf("joined mutation requires conditions or ON condition")
	}
	return predicates, nil
}
