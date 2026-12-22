package condition

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// ValuesTable is a query over rows given as values, to join a list to a table,
// insert from it, or pair two lists: one row per pair.
//
//	moved := cdt.ValuesTable([]string{"id", "total"}, [][]any{{cdt.UUID(a), 10}, {cdt.UUID(b), 20}})
//	fdb.Update("routes").As("r").Set("total", cdt.Col("m.total")).
//	    JoinSubquery(moved, "m", cdt.Compare(cdt.Col("m.id"), "=", cdt.Col("r.id")))
//
// A cell is a value to bind or an Expression. On PostgreSQL a column has the
// type of its Go values, a cdt.UUID that of a uuid column; for another type, or
// a column with only nil, cast its cell in the first row with Cast.
//
// Building fails without rows, so handle an empty list before, and when the
// list takes more parameters than the database allows in one statement: about
// 2,100 on MSSQL, 32,766 on SQLite and 65,535 on PostgreSQL and MySQL.
func ValuesTable(columns []string, rows [][]any) Query {
	return valuesTable{columns: columns, rows: rows}
}

type valuesTable struct {
	columns []string
	rows    [][]any
}

// valuesName is what the derived table of values goes by inside the query.
const valuesName = "vessel_values"

// maxParameters is how many parameters one statement can have. MSSQL's driver
// uses two of the 2,100 itself.
func maxParameters(dialect SQLDialect) int {
	switch dialect.Name() {
	case DialectMSSQL:
		return 2098
	case DialectSQLite:
		return 32766
	default:
		return 65535
	}
}

// QuerySQL implements Query. Every database gets a SELECT that names the
// columns, so the query goes wherever another does.
func (v valuesTable) QuerySQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	rows, args, err := v.rowsSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("values table: %w", err)
	}
	if most := maxParameters(dialect); paramBase-1+len(args) > most {
		return "", nil, fmt.Errorf("values table: %s allows %d parameters in a statement, use a shorter list: %w",
			dialect.Name(), most, ErrUnsupportedFeature)
	}
	names := make([]string, len(v.columns))
	for i, column := range v.columns {
		names[i] = dialect.QuoteIdentifier(column)
	}
	values := " FROM (VALUES " + strings.Join(rows, ", ") + ") AS " + dialect.QuoteIdentifier(valuesName)
	if dialect.Name() == DialectSQLite { // no column list; it names them itself
		for i := range names {
			names[i] = fmt.Sprintf("column%d AS %s", i+1, names[i])
		}
		return "SELECT " + strings.Join(names, ", ") + values, args, nil
	}
	return "SELECT *" + values + " (" + strings.Join(names, ", ") + ")", args, nil
}

// rowsSQL renders each row in its parentheses.
func (v valuesTable) rowsSQL(dialect SQLDialect, paramBase int) ([]string, []any, error) {
	if err := v.validate(); err != nil {
		return nil, nil, err
	}
	first, err := v.firstRow(dialect)
	if err != nil {
		return nil, nil, err
	}
	open := "("
	if dialect.Name() == DialectMySQL {
		open = "ROW("
	}
	rows := make([]string, len(v.rows))
	var args []any
	for i, row := range v.rows {
		if i == 0 {
			row = first
		}
		cells := make([]string, len(row))
		for j, value := range row {
			sql, cellArgs, err := asExpression(value).ToSQL(dialect, paramBase+len(args))
			if err != nil {
				return nil, nil, fmt.Errorf("row %d column %q: %w", i+1, v.columns[j], err)
			}
			cells[j] = sql
			args = append(args, cellArgs...)
		}
		rows[i] = open + strings.Join(cells, ", ") + ")"
	}
	return rows, args, nil
}

// ToSQL renders the table as a scalar subquery.
func (v valuesTable) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	sql, args, err := v.QuerySQL(dialect, paramBase)
	if err != nil {
		return "", nil, err
	}
	return "(" + sql + ")", args, nil
}

func asExpression(value any) Expression {
	if expr, ok := value.(Expression); ok {
		return expr
	}
	return Param(value)
}

func (v valuesTable) validate() error {
	if len(v.columns) == 0 || len(v.rows) == 0 {
		return fmt.Errorf("needs columns and at least one row")
	}
	if slices.Contains(v.columns, "") {
		return fmt.Errorf("a column has no name")
	}
	for i, row := range v.rows {
		if len(row) != len(v.columns) {
			return fmt.Errorf("row %d has %d values for %d columns", i+1, len(row), len(v.columns))
		}
	}
	return nil
}

// firstRow returns the first row, which gives PostgreSQL the types of the
// columns: a bound cell is cast there to the type of its column's values.
func (v valuesTable) firstRow(dialect SQLDialect) ([]any, error) {
	first := slices.Clone(v.rows[0])
	for j := range first {
		if _, bound := asExpression(first[j]).(param); !bound {
			continue // an expression brings its own type
		}
		typ, err := v.columnType(j)
		if err != nil {
			return nil, err
		}
		if dialect.Name() == DialectPostgres && typ != 0 && typ != TypeText {
			first[j] = Cast(asExpression(first[j]), typ)
		}
	}
	return first, nil
}

// columnType returns the type of a column's bound values, zero when all are nil.
func (v valuesTable) columnType(j int) (SQLType, error) {
	var typ SQLType
	for i, row := range v.rows {
		cell, bound := asExpression(row[j]).(param)
		if !bound {
			continue
		}
		wider, ok := widest(typ, cmp.Or(cell.typ, sentType(cell.value)))
		if !ok {
			return 0, fmt.Errorf("column %q row %d has another type than the rows before; "+
				"cast the cell in the first row", v.columns[j], i+1)
		}
		typ = wider
	}
	return typ, nil
}

// widest returns the type that holds both, zero standing for nil.
func widest(a, b SQLType) (SQLType, bool) {
	switch {
	case a == 0 || a == b:
		return b, true
	case b == 0:
		return a, true
	case (a == TypeBigInt && b == TypeFloat) || (a == TypeFloat && b == TypeBigInt):
		return TypeFloat, true
	default:
		return 0, false
	}
}
