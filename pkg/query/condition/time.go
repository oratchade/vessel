package condition

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

var errFractionalInterval = errors.New("an interval must be a whole number of seconds")

// Now is the database's current time in UTC: now() on PostgreSQL (the
// transaction's start), UTC_TIMESTAMP(6) on MySQL, SYSUTCDATETIME() on MSSQL,
// and on SQLite the text layout its DSN stores times in, to millisecond
// precision, so it compares with stored times as text.
//
//	cdt.Compare(cdt.Col("expires_at"), ">", cdt.Now())
func Now() Expression { return now{} }

type now struct{}

func (now) ToSQL(dialect SQLDialect, _ int) (string, []any, error) {
	switch dialect.Name() {
	case DialectPostgres:
		return "now()", nil, nil
	case DialectMySQL:
		return "UTC_TIMESTAMP(6)", nil, nil
	case DialectMSSQL:
		return "SYSUTCDATETIME()", nil, nil
	case DialectSQLite:
		return sqliteTime("'now'"), nil, nil
	default:
		return "", nil, fmt.Errorf("%s has no Now: %w", dialect.Name(), ErrUnsupportedFeature)
	}
}

// AddInterval is expr moved by d, a whole number of seconds, which is bound.
// A day is 24 hours on every database: daylight saving never changes it.
//
//	cdt.AddInterval(cdt.Now(), 30*time.Second)
func AddInterval(expr Expression, d time.Duration) Expression {
	return addInterval{expr: expr, d: d}
}

type addInterval struct {
	expr Expression
	d    time.Duration
}

func (a addInterval) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if a.expr == nil {
		return "", nil, fmt.Errorf("AddInterval: %w", errNilCondition)
	}
	if a.d%time.Second != 0 {
		return "", nil, fmt.Errorf("AddInterval %v: %w", a.d, errFractionalInterval)
	}
	secs := int64(a.d / time.Second)
	name := dialect.Name()
	a.expr = timeOperand(name, a.expr)
	if name == DialectMSSQL {
		return a.dateAdd(dialect, paramBase, secs)
	}
	sql, args, err := a.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("AddInterval: %w", err)
	}
	ph := dialect.Placeholder(paramBase + len(args))
	switch name {
	case DialectPostgres:
		return "(" + sql + " + " + ph + " * INTERVAL '1 second')", append(args, float64(secs)), nil
	case DialectMySQL:
		return "DATE_ADD(" + sql + ", INTERVAL " + ph + " SECOND)", append(args, secs), nil
	case DialectSQLite:
		return sqliteTime(sql, ph+" || ' seconds'"), append(args, secs), nil
	default:
		return "", nil, fmt.Errorf("%s has no AddInterval: %w", name, ErrUnsupportedFeature)
	}
}

// dateAdd renders MSSQL's DATEADD, which takes the amount first and as an int.
func (a addInterval) dateAdd(dialect SQLDialect, paramBase int, secs int64) (string, []any, error) {
	if secs > math.MaxInt32 || secs < math.MinInt32 {
		return "", nil, fmt.Errorf("mssql AddInterval %v: beyond DATEADD's int: %w", a.d, ErrUnsupportedFeature)
	}
	sql, args, err := a.expr.ToSQL(dialect, paramBase+1)
	if err != nil {
		return "", nil, fmt.Errorf("AddInterval: %w", err)
	}
	return "DATEADD(SECOND, " + dialect.Placeholder(paramBase) + ", " + sql + ")", append([]any{secs}, args...), nil
}

// sqliteTime renders strftime over args in the layout the SQLite DSN stores
// times in, "2006-01-02 15:04:05.999999999+00:00": trailing zeros of the
// fraction trimmed, as Go writes them, so the text compares with stored times.
func sqliteTime(args ...string) string {
	return "(rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', " + strings.Join(args, ", ") + "), '0'), '.') || '+00:00')"
}

// PostgreSQL can infer interval + interval and DATEADD interprets text as DATETIME.
func timeOperand(dialect string, expr Expression) Expression {
	if _, bound := expr.(param); bound && (dialect == DialectPostgres || dialect == DialectMSSQL) {
		return Cast(expr, TypeTimestamp)
	}
	return expr
}
