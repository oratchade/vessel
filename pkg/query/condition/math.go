package condition

import (
	"fmt"
	"strconv"
	"strings"
)

// Sin, Cos, Radians, Asin, Sqrt and Power compute in floating point on every
// database: their argument is cast to a float, since MSSQL keeps an integer
// argument's type (RADIANS(180) is 3 there). Arithmetic between them goes
// through Compare: `cdt.Compare(cdt.Sin(x), "*", cdt.Cos(y))`.

// Sin is the sine of an angle in radians.
func Sin(x Expression) Expression { return floatFn{name: "SIN", expr: x} }

// Cos is the cosine of an angle in radians.
func Cos(x Expression) Expression { return floatFn{name: "COS", expr: x} }

// Radians converts degrees to radians.
func Radians(x Expression) Expression { return floatFn{name: "RADIANS", expr: x} }

// Sqrt is the square root, NULL for a negative value on every database
// (PostgreSQL and MSSQL would fail the query, MySQL and SQLite yield NULL).
func Sqrt(x Expression) Expression {
	return floatFn{name: "SQRT", expr: x, domain: func(f Expression) Condition {
		return Compare(f, ">=", RawExpr("0"))
	}}
}

// Asin is the arc sine in radians, NULL outside [-1, 1] on every database
// (PostgreSQL and MSSQL would fail the query, MySQL and SQLite yield NULL).
func Asin(x Expression) Expression {
	return floatFn{name: "ASIN", expr: x, domain: func(f Expression) Condition {
		return Compare(Abs(f), "<=", RawExpr("1"))
	}}
}

// Power raises x to a whole, non-negative exponent. A negative or fractional
// one is not offered: the databases disagree on its domain errors (a negative
// base, zero to a negative power), failing the query on three of them while
// SQLite yields NULL or infinity.
func Power(x Expression, exponent int) Expression {
	if exponent < 0 {
		return failed{err: fmt.Errorf("power: exponent %d is negative", exponent)}
	}
	return floatFn{name: "POWER", expr: x, extra: ", " + strconv.Itoa(exponent)}
}

// Abs is the absolute value, of the argument's own type.
func Abs(x Expression) Expression { return abs{expr: x} }

type floatFn struct {
	name   string
	expr   Expression
	extra  string                       // written after the argument, such as an exponent
	domain func(f Expression) Condition // when set, the argument outside it becomes NULL
}

func (f floatFn) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	name := strings.ToLower(f.name)
	if f.expr == nil {
		return "", nil, fmt.Errorf("%s: %w", name, errNilCondition)
	}
	arg := Cast(f.expr, TypeFloat)
	if f.domain != nil {
		arg = Case().When(f.domain(arg), arg)
	}
	sql, args, err := arg.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", name, err)
	}
	return f.name + "(" + sql + f.extra + ")", args, nil
}

type abs struct{ expr Expression }

func (a abs) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if a.expr == nil {
		return "", nil, fmt.Errorf("abs: %w", errNilCondition)
	}
	sql, args, err := renderValue(dialect, a.expr, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("abs: %w", err)
	}
	return "ABS(" + sql + ")", args, nil
}
