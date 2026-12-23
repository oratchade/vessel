package condition

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// Dialect names reported by SQLDialect.Name.
const (
	DialectPostgres = "postgres"
	DialectMySQL    = "mysql"
	DialectSQLite   = "sqlite"
	DialectMSSQL    = "mssql"
)

// ErrUnsupportedFeature reports an expression the current dialect cannot
// render. It is returned when the query is built, before anything reaches the
// database, and names the dialect and where the expression sits (such as
// "mssql OUTPUT entry 0"), never a bound value.
var ErrUnsupportedFeature = errors.New("unsupported feature")

// errNilCondition is returned by a condition rendered through a nil pointer,
// such as an unset *Expr, rather than panicking.
var errNilCondition = errors.New("condition is nil")

// ErrInvalidUUID is returned when a query holding a malformed UUID is built.
// The error never carries the value: a caller maps it to a 400 or a 404.
var ErrInvalidUUID = errors.New("invalid UUID")

// Expression is a piece of SQL that renders itself for a dialect, numbering
// its placeholders from paramBase, and returns its bound arguments in the
// order its placeholders appear. Conditions have the same shape, so every
// Condition is also an Expression.
//
// Anything that yields or compares a value takes an Expression: the select
// list, RETURNING, ORDER BY, GROUP BY, both sides of a condition, and the
// values of SET, VALUES and upserts. Table names and target columns stay
// plain strings: they are names, never values.
type Expression interface {
	ToSQL(dialect SQLDialect, paramBase int) (string, []any, error)
}

// Column is a quoted column reference: `name`, `table.name`, `*` or
// `table.*`. It binds no parameter.
type Column struct {
	name string
}

// Col returns a column reference. The name must be an identifier, optionally
// qualified (`table.name`), or `*`; anything else is an error when the query
// is built. Raw SQL goes through RawExpr instead.
//
//	cdt.Compare(cdt.Col("orders.total"), ">", cdt.Col("orders.paid"))
func Col(name string) Column {
	return Column{name: strings.TrimSpace(name)}
}

// Cols returns a column reference for each name, in order.
//
//	opts.GroupBy = cdt.Cols("department", "role")
func Cols(names ...string) []Expression {
	cols := make([]Expression, len(names))
	for i, name := range names {
		cols[i] = Col(name)
	}
	return cols
}

// Name returns the column's name as written.
func (c Column) Name() string {
	return c.name
}

// ToSQL renders the quoted reference.
func (c Column) ToSQL(dialect SQLDialect, _ int) (string, []any, error) {
	if err := validIdentifier(c.name); err != nil {
		return "", nil, err
	}
	if record := ScopeOf(dialect).Column; record != nil {
		record(c.name)
	}
	return quoteParts(dialect, c.name), nil, nil
}

// quoteParts quotes each dot-separated part of a validated identifier.
func quoteParts(dialect SQLDialect, name string) string {
	parts := strings.Split(name, ".")
	for i, part := range parts {
		if part != "*" {
			parts[i] = dialect.QuoteIdentifier(part)
		}
	}
	return strings.Join(parts, ".")
}

// validIdentifier accepts `name`, `qualifier.name`, `*` and `qualifier.*`.
// Every part is quoted, with the dialect escaping any quote character in it,
// so a part may hold any character except those that only an expression
// would: whitespace, parentheses, commas and semicolons. Those mean SQL was
// passed where a name belongs, which is refused rather than quoted into a
// column that does not exist.
func validIdentifier(name string) error {
	if name == "" {
		return fmt.Errorf("column name cannot be empty")
	}
	parts := strings.Split(name, ".")
	for i, part := range parts {
		if part == "*" && i == len(parts)-1 {
			continue
		}
		if part == "" || part == "*" || strings.IndexFunc(part, notIdentifierRune) >= 0 {
			return fmt.Errorf("column %q is not an identifier: use RawExpr for SQL", name)
		}
	}
	return nil
}

func notIdentifierRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("(),;", r)
}

// Param returns a bound value. Plain values passed where an Expression or a
// value is accepted are bound the same way; Param is for composing them
// inside other expressions.
func Param(value any) Expression {
	return param{value: value}
}

type param struct {
	value any
	typ   SQLType // what value stands for, where its Go type does not say
}

func (p param) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	return dialect.Placeholder(paramBase), []any{p.value}, nil
}

// UUID binds a UUID as canonical lowercase text, the form every database
// accepts for its UUID type and the one vessel reads back. Any case, braces
// and the urn:uuid: prefix are accepted; anything else fails with
// ErrInvalidUUID when the query is built, so a client's malformed id never
// reaches the database as a type error.
//
//	cdt.Compare(cdt.Col("id"), "=", cdt.UUID(r.PathValue("id")))
func UUID(s string) Expression {
	s = strings.TrimSpace(s)
	// Parse alone ignores the two outer characters of a 38-byte input.
	if err := uuid.Validate(s); err != nil {
		return failed{err: fmt.Errorf("condition.UUID: %w", ErrInvalidUUID)}
	}
	u, err := uuid.Parse(s)
	if err != nil {
		return failed{err: fmt.Errorf("condition.UUID: %w", ErrInvalidUUID)}
	}
	return param{value: u.String(), typ: TypeUUID}
}

// failed is an expression that could not be built; it reports why on render.
type failed struct{ err error }

func (f failed) ToSQL(SQLDialect, int) (string, []any, error) { return "", nil, f.err }

// As names an expression in the select list: `expr AS "alias"`.
//
//	cdt.As(cdt.RawExpr("COUNT(*)"), "total")
func As(expr Expression, alias string) Expression {
	return aliased{expr: expr, alias: strings.TrimSpace(alias)}
}

type aliased struct {
	expr  Expression
	alias string
}

// Unaliased returns the named expression, so a GROUP BY that repeats it can be
// matched against the select list.
func (a aliased) Unaliased() Expression { return a.expr }

// Alias returns the name given to the expression.
func (a aliased) Alias() string { return a.alias }

func (a aliased) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if a.expr == nil {
		return "", nil, fmt.Errorf("aliased expression cannot be nil")
	}
	// The alias is always one quoted name, so any text is safe in it; only
	// control characters, which no dialect quotes, are refused.
	if a.alias == "" || strings.ContainsFunc(a.alias, unicode.IsControl) {
		return "", nil, fmt.Errorf("alias %q is empty or holds a control character", a.alias)
	}
	sql, args, err := a.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("alias %q: %w", a.alias, err)
	}
	return sql + " AS " + dialect.QuoteIdentifier(a.alias), args, nil
}

// Compare returns the condition `left op right`, for a left side that is not
// a plain column: `cdt.Compare(cdt.RawExpr("COUNT(*)"), ">", 1)`. right is an
// Expression, or a value to bind.
func Compare(left Expression, op string, right any) *Expr {
	return &Expr{left: left, operator: op, value: right}
}
