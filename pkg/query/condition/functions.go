package condition

import (
	"cmp"
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
)

var errTooFewValues = errors.New("needs at least two values")

// Case starts a searched CASE expression: `CASE WHEN c THEN v ... ELSE e END`.
// Values are bound unless they are Expressions. Without Else, a row no When
// matches yields NULL.
//
// PostgreSQL receives explicit types for numeric, boolean and time parameters.
//
//	cdt.Case().When(cdt.Compare(cdt.Col("done"), "=", cdt.Col("total")), "complete").Else("partial")
func Case() CaseExpr { return CaseExpr{} }

// CaseExpr is a searched CASE expression, built by Case.
type CaseExpr struct {
	whens   []caseWhen
	els     any
	hasElse bool
}

type caseWhen struct {
	cond Condition
	then any
}

// When adds a branch: value where cond holds.
func (c CaseExpr) When(cond Condition, value any) CaseExpr {
	c.whens = append(slices.Clip(c.whens), caseWhen{cond: cond, then: value})
	return c
}

// Else sets the value of a row no branch matches.
func (c CaseExpr) Else(value any) CaseExpr {
	c.els, c.hasElse = value, true
	return c
}

// ToSQL renders the CASE expression.
func (c CaseExpr) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if len(c.whens) == 0 {
		return "", nil, errors.New("case: needs at least one When")
	}
	var b strings.Builder
	var args []any
	b.WriteString("CASE")
	for i, w := range c.whens {
		if w.cond == nil {
			return "", nil, fmt.Errorf("case: When %d: %w", i, errNilCondition)
		}
		cond, condArgs, err := w.cond.ToSQL(dialect, paramBase+len(args))
		if err != nil {
			return "", nil, fmt.Errorf("case: When %d: %w", i, err)
		}
		args = append(args, condArgs...)
		then, thenArgs, err := renderValue(dialect, conditionalValue(dialect, w.then), paramBase+len(args))
		if err != nil {
			return "", nil, fmt.Errorf("case: When %d: %w", i, err)
		}
		args = append(args, thenArgs...)
		b.WriteString(" WHEN " + cond + " THEN " + then)
	}
	if c.hasElse {
		els, elsArgs, err := renderValue(dialect, conditionalValue(dialect, c.els), paramBase+len(args))
		if err != nil {
			return "", nil, fmt.Errorf("case: Else: %w", err)
		}
		args = append(args, elsArgs...)
		b.WriteString(" ELSE " + els)
	}
	b.WriteString(" END")
	return b.String(), args, nil
}

// Flag is 1 where cond holds and 0 where it does not or is unknown, the 1 and
// 0 written as literals so PostgreSQL types the result as an integer. It makes
// a condition a sort key on every database, MSSQL included, which refuses a
// condition in ORDER BY; false sorts before true.
//
//	opts.OrderBy = []options.OrderBy{{Expr: cdt.Flag(inProgress), Direction: "DESC"}}
func Flag(cond Condition) Expression {
	return Case().When(cond, RawExpr("1")).Else(RawExpr("0"))
}

// CountIf counts the rows where cond holds: 0 over no rows, an integer on
// every database, as COUNT(*) FILTER (WHERE cond) is on PostgreSQL.
func CountIf(cond Condition) Expression { return countIf{cond: cond} }

type countIf struct{ cond Condition }

func (c countIf) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	sql, args, err := Case().When(c.cond, RawExpr("1")).ToSQL(WithoutSubqueries(dialect), paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("count if: %w", err)
	}
	return "COUNT(" + sql + ")", args, nil
}

// Coalesce is the first of its values that is not NULL. Values are bound
// unless they are Expressions.
//
//	cdt.Coalesce(cdt.Col("employee_id"), id)
func Coalesce(values ...any) Expression { return function{name: "COALESCE", values: values} }

// function is a call taking two or more values: `NAME(a, b, ...)`.
type function struct {
	name   string
	values []any
}

func (f function) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	parts, args, err := renderList(dialect, f.name, f.values, paramBase)
	if err != nil {
		return "", nil, err
	}
	return f.name + "(" + strings.Join(parts, ", ") + ")", args, nil
}

// renderList renders two or more values as operands, numbering placeholders
// in order.
func renderList(dialect SQLDialect, name string, values []any, paramBase int) ([]string, []any, error) {
	if len(values) < 2 {
		return nil, nil, fmt.Errorf("%s: %w", strings.ToLower(name), errTooFewValues)
	}
	parts := make([]string, len(values))
	var args []any
	for i, value := range values {
		sql, valueArgs, err := renderValue(dialect, conditionalValue(dialect, value), paramBase+len(args))
		if err != nil {
			return nil, nil, fmt.Errorf("%s value %d: %w", strings.ToLower(name), i, err)
		}
		parts[i] = sql
		args = append(args, valueArgs...)
	}
	return parts, args, nil
}

// Greatest is the largest of its values, skipping NULLs: NULL only when all
// are NULL, on every database.
func Greatest(values ...any) Expression { return extreme{greatest: true, values: values} }

// Least is the smallest of its values, skipping NULLs: NULL only when all are
// NULL, on every database.
func Least(values ...any) Expression { return extreme{values: values} }

type extreme struct {
	greatest bool
	values   []any
}

func (e extreme) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	name, sqliteName := "LEAST", "min"
	if e.greatest {
		name, sqliteName = "GREATEST", "max"
	}
	switch dialect.Name() {
	case DialectPostgres, DialectMSSQL:
		return function{name: name, values: e.values}.ToSQL(dialect, paramBase)
	case DialectSQLite:
		name = sqliteName
	case DialectMySQL:
		// Native GREATEST and LEAST propagate NULL.
	default:
		return "", nil, fmt.Errorf("%s %s: %w", dialect.Name(), name, ErrUnsupportedFeature)
	}
	if len(e.values) < 2 {
		return "", nil, fmt.Errorf("%s: %w", strings.ToLower(name), errTooFewValues)
	}
	// MySQL and SQLite yield NULL when any value is NULL. Each value falls
	// back to the others in turn, so a NULL one takes another's value, which
	// cannot change the result, and all NULL stays NULL.
	coalesced := make([]any, len(e.values))
	for i := range e.values {
		coalesced[i] = Coalesce(append(slices.Clone(e.values[i:]), e.values[:i]...)...)
	}
	return function{name: name, values: coalesced}.ToSQL(dialect, paramBase)
}

// Lower and Upper use the database's case mapping for columns and bound
// strings alike, so equal inputs still match under the database locale.
//
// Lower folds a text expression to lower case. What it folds follows the
// collation: PostgreSQL's C locale folds ASCII letters only, so there "École"
// keeps its É unless Collate names another. SQLite's lower() folds ASCII only,
// so for every Unicode letter it calls
// vessel_lower, which vessel registers on the SQLite connections it opens; an
// index that serves it on SQLite is built on vessel_lower(col), and only a
// connection with the function registered can then write to that table.
//
//	cdt.Compare(cdt.Lower(cdt.Col("name")), "=", cdt.Lower(cdt.Param(q)))
func Lower(expr Expression) Expression { return fold{expr: expr, name: "LOWER"} }

// Upper folds a text expression to upper case, as Lower does to lower case.
func Upper(expr Expression) Expression { return fold{expr: expr, name: "UPPER"} }

type fold struct {
	expr Expression
	name string
}

func (f fold) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	name := strings.ToLower(f.name)
	if f.expr == nil {
		return "", nil, fmt.Errorf("%s: %w", name, errNilCondition)
	}
	sql, args, err := f.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", name, err)
	}
	switch dialect.Name() {
	case DialectSQLite:
		return "vessel_" + name + "(" + sql + ")", args, nil
	case DialectMySQL, DialectPostgres, DialectMSSQL:
		return f.name + "(" + sql + ")", args, nil
	default:
		return "", nil, fmt.Errorf("%s %s: %w", dialect.Name(), name, ErrUnsupportedFeature)
	}
}

// Collate reads a text expression under a named collation, which decides how it
// is compared, sorted and folded. Collations belong to a database, so the name
// does too. An index serves the expression only when it was built with the same
// collation.
//
//	cdt.Lower(cdt.Collate(cdt.Col("name"), "und-x-icu")) // PostgreSQL
//	cdt.Compare(cdt.Collate(cdt.Col("code"), "utf8mb4_bin"), "=", code) // MySQL
func Collate(expr Expression, collation string) Expression {
	return collated{expr: expr, collation: collation}
}

type collated struct {
	expr      Expression
	collation string
}

func (c collated) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if c.expr == nil {
		return "", nil, fmt.Errorf("collate: %w", errNilCondition)
	}
	if c.collation == "" || strings.ContainsFunc(c.collation, unicode.IsControl) {
		return "", nil, fmt.Errorf("collation %q is empty or holds a control character", c.collation)
	}
	sql, args, err := c.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("collate: %w", err)
	}
	if mark := ScopeOf(dialect).Collate; mark != nil {
		mark()
	}
	name := c.collation
	switch dialect.Name() {
	case DialectPostgres, DialectSQLite, DialectMySQL:
		name = dialect.QuoteIdentifier(name)
	case DialectMSSQL: // takes no quoted name
		if strings.ContainsFunc(name, notCollationRune) {
			return "", nil, fmt.Errorf("collation %q is not an MSSQL name", name)
		}
	default:
		return "", nil, fmt.Errorf("%s collate: %w", dialect.Name(), ErrUnsupportedFeature)
	}
	return "((" + sql + ") COLLATE " + name + ")", args, nil
}

func notCollationRune(r rune) bool {
	return r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
}

// Concat joins two or more text values, NULL when any of them is NULL, as
// `||` is: MSSQL's CONCAT treats NULL as empty, so there the values are
// joined with +. Bind text or whole numbers: the databases write a float, a
// boolean and a time as different text.
//
//	cdt.Lower(cdt.Concat(cdt.Col("first_name"), " ", cdt.Col("last_name")))
func Concat(values ...any) Expression { return concat{values: values} }

type concat struct{ values []any }

func (c concat) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	values := slices.Clone(c.values)
	for i, value := range values {
		// PostgreSQL has no || for two numbers.
		if typed, ok := conditionalValue(dialect, value).(cast); ok {
			values[i] = Cast(typed, TypeText)
		}
	}
	parts, args, err := renderList(dialect, "CONCAT", values, paramBase)
	if err != nil {
		return "", nil, err
	}
	switch dialect.Name() {
	case DialectMySQL:
		return "CONCAT(" + strings.Join(parts, ", ") + ")", args, nil
	case DialectMSSQL:
		for i, part := range parts {
			parts[i] = "CAST(" + part + " AS NVARCHAR(MAX))"
		}
		return "(" + strings.Join(parts, " + ") + ")", args, nil
	case DialectSQLite, DialectPostgres:
		return "(" + strings.Join(parts, " || ") + ")", args, nil
	default:
		return "", nil, fmt.Errorf("%s concat: %w", dialect.Name(), ErrUnsupportedFeature)
	}
}

// PostgreSQL cannot infer a lone parameter's type in an overloaded function.
func standaloneParam(dialect SQLDialect, expr Expression) Expression {
	p, ok := expr.(param)
	if !ok || dialect.Name() != DialectPostgres {
		return expr
	}
	return Cast(expr, parameterType(p.value))
}

// PostgreSQL resolves a list of unknown parameters as text, even for numbers.
func conditionalValue(dialect SQLDialect, value any) any {
	if dialect.Name() != DialectPostgres {
		return value
	}
	// Inspect the payload for typing, but preserve the explicit Param wrapper.
	bound := value
	switch v := value.(type) {
	case param:
		if v.typ != 0 && ScopeOf(dialect).Nested {
			return Cast(v, v.typ) // Keep UUIDs comparable inside queries and readable as text in results.
		}
		bound = v.value
	case Expression: // whatever its Go type, it brings its own
		return value
	}
	if typ := parameterType(bound); typ != TypeText {
		return Cast(Param(bound), typ)
	}
	return value
}

// Selected returns an entry of a select list, a bare Param cast to the type of
// its value: PostgreSQL would read the parameter as text. It is for vessel's own
// builders.
func Selected(dialect SQLDialect, expr Expression) Expression {
	if a, ok := expr.(aliased); ok {
		if a.expr != nil {
			a.expr = Selected(dialect, a.expr)
		}
		return a
	}
	if p, ok := expr.(param); ok && dialect.Name() == DialectPostgres && isBinary(p.value) {
		if s := ScopeOf(dialect); !s.Nested && !s.UnionMember { // else what surrounds it says what the bytes are
			return Cast(p, typeBytes)
		}
	}
	if typed, ok := conditionalValue(dialect, expr).(Expression); ok {
		return typed
	}
	return expr
}

// isBinary tells bytes from a type of bytes that has a text form, such as
// json.RawMessage, or that says itself what is sent.
func isBinary(value any) bool {
	value = unwrapPointers(value)
	switch value.(type) {
	case json.Marshaler, encoding.TextMarshaler, driver.Valuer:
		return false
	}
	t := reflect.TypeOf(value)
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t != nil && t.Kind() == reflect.Slice && t.Elem() == reflect.TypeFor[byte]()
}

// parameterType is the type of what the driver sends for value, TypeText for nil.
func parameterType(value any) SQLType { return cmp.Or(sentType(value), TypeText) }

// sentType is parameterType with zero for nil. The value can be of a named
// type, a pointer or a driver.Valuer. A duration, which PostgreSQL gets as an
// interval, counts as text: it is not cast.
func sentType(value any) SQLType {
	value = unwrapPointers(value)
	switch value.(type) {
	case time.Duration, *time.Duration:
		return TypeText
	}
	sent, err := driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return TypeText
	}
	switch sent.(type) {
	case nil:
		return 0
	case int64:
		return TypeBigInt
	case float64:
		return TypeFloat
	case bool:
		return TypeBoolean
	case time.Time:
		switch value.(type) {
		case time.Time, *time.Time, sql.NullTime, *sql.NullTime, sql.Null[time.Time], *sql.Null[time.Time]:
			return TypeTimestamp
		}
		return TypeText // another type can be a day, which as an instant may be the day before
	default:
		return TypeText
	}
}

// unwrapPointers keeps the last pointer for types with a Value method on it.
func unwrapPointers(value any) any {
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Pointer && v.Type().Elem().Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
		value = v.Interface()
	}
	return value
}
