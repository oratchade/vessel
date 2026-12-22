package condition

import (
	"cmp"
	"fmt"
	"strings"

	"tounilab.com/vessel/internal/pkg/operator"
)

// JoinCdt represents a pair of columns used for JOIN conditions.
type JoinCdt struct {
	Left  string // Column from the left table, generally the main table
	Right string // Column from the right table, generally the joined table
}

// JoinCdts is a slice of JoinCdt and provides helpers for JOIN condition rendering.
type JoinCdts []JoinCdt

// on generates the ON or USING clause for this join condition.
func (j JoinCdts) on(table string, joinTable string, dialect SQLDialect) string {
	similar := true
	columns := []string{}
	for _, cdt := range j {
		if cdt.Left != cdt.Right {
			similar = false
			break
		}
		columns = append(columns, dialect.QuoteIdentifier(cdt.Left))
	}

	// MSSQL has no USING and spells the columns out below.
	if similar && dialect.Name() != DialectMSSQL {
		return fmt.Sprintf("%s (%s)", dialect.Operator(operator.Using), strings.Join(columns, ", "))
	}

	return "ON " + strings.Join(j.equalities(table, joinTable, dialect), " AND ")
}

// equalities renders each pair as `table.left = joinTable.right`.
func (j JoinCdts) equalities(table string, joinTable string, dialect SQLDialect) []string {
	parts := make([]string, len(j))
	for i, cdt := range j {
		parts[i] = fmt.Sprintf(
			"%s.%s = %s.%s",
			dialect.QuoteIdentifier(table), dialect.QuoteIdentifier(cdt.Left),
			dialect.QuoteIdentifier(joinTable), dialect.QuoteIdentifier(cdt.Right),
		)
	}
	return parts
}

// Reverse returns a new JoinCdts with Left and Right columns swapped.
func (j JoinCdts) Reverse() JoinCdts {
	reversed := make(JoinCdts, len(j))
	for i, cdt := range j {
		reversed[i] = JoinCdt{
			Left:  cdt.Right,
			Right: cdt.Left,
		}
	}
	return reversed
}

// Join describes a SQL JOIN clause including type, table, alias and join conditions.
type Join struct {
	Type       string // INNER (also when empty), LEFT, RIGHT or FULL, in any case; MySQL has no FULL
	Table      string // Table to join
	Alias      string // Optional alias
	Conditions JoinCdts
	On         Condition // Optional extra ON condition

	// Query joins the rows of a query instead of Table. It needs an Alias.
	Query Query
}

// Name is what the joined columns are qualified with.
func (j *Join) Name() string { return cmp.Or(j.Alias, j.Table) }

// Source renders what is joined, a table or a query, with its alias.
func (j *Join) Source(dialect SQLDialect, paramBase int) (string, []any, error) {
	if (j.Table == "") == (j.Query == nil) {
		return "", nil, fmt.Errorf("join takes either a table or a query")
	}
	if j.Query == nil {
		return TableSQL(dialect, j.Table, j.Alias), nil, nil
	}
	return DerivedSQL(dialect, j.Query, j.Alias, paramBase)
}

// ToSQL converts this Join to a SQL JOIN clause for the specified table.
func (j *Join) ToSQL(table string, dialect SQLDialect) string {
	sql, _, err := j.ToSQLWithArgs(table, dialect, 1)
	if err != nil {
		return fmt.Sprintf("%s JOIN %s", dialect.Operator(j.Type), dialect.QuoteIdentifier(j.Table))
	}
	return sql
}

// ToSQLWithArgs converts this Join to a SQL JOIN clause and returns the
// arguments of its query and its ON.
func (j *Join) ToSQLWithArgs(table string, dialect SQLDialect, paramBase int) (string, []any, error) {
	joinType, err := j.Keyword(dialect)
	if err != nil {
		return "", nil, err
	}
	source, args, err := j.Source(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("join: %w", err)
	}
	jn := joinType + " JOIN " + source
	if len(j.Conditions) > 0 && j.On == nil {
		return jn + " " + j.Conditions.on(table, j.Name(), dialect), args, nil
	}
	predicate, onArgs, err := j.Predicate(table, dialect, paramBase+len(args))
	if err != nil {
		return "", nil, err
	}
	return jn + " ON " + predicate, append(args, onArgs...), nil
}

// Predicate renders what pairs the rows of table with the joined ones, for an
// ON or for the WHERE of a statement that lists its joined tables.
func (j *Join) Predicate(table string, dialect SQLDialect, paramBase int) (string, []any, error) {
	parts := j.Conditions.equalities(table, j.Name(), dialect)
	if j.On == nil {
		if len(parts) == 0 {
			return "", nil, fmt.Errorf("join requires conditions or ON condition")
		}
		return strings.Join(parts, " AND "), nil, nil
	}
	sql, args, err := j.On.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("join ON condition: %w", err)
	}
	if sql == "" {
		return "", nil, fmt.Errorf("join ON condition is empty")
	}
	if len(parts) > 0 {
		sql = "(" + sql + ")" // an OR must not escape the pairs
	}
	return strings.Join(append(parts, sql), " AND "), args, nil
}

// Keyword returns the join's type as SQL, such as LEFT, refusing one the
// dialect lacks: a join left out would change which rows come back.
func (j *Join) Keyword(dialect SQLDialect) (string, error) {
	switch kind := strings.ToUpper(strings.Join(strings.Fields(j.Type), " ")); kind {
	case "":
		return "INNER", nil
	case "INNER", "LEFT", "LEFT OUTER", "RIGHT", "RIGHT OUTER":
		return kind, nil
	case "FULL", "FULL OUTER":
		if dialect.Name() == DialectMySQL {
			return "", fmt.Errorf("%s FULL JOIN: %w", dialect.Name(), ErrUnsupportedFeature)
		}
		return kind, nil
	default:
		return "", fmt.Errorf("join type %q is not INNER, LEFT, RIGHT or FULL", j.Type)
	}
}
