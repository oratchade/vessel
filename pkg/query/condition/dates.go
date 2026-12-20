package condition

import (
	"fmt"
	"strings"
	"unicode"
)

// DatePart is a part of a time for Extract. It is written into the SQL from a
// fixed list, never bound, so the same part groups on every database.
type DatePart int

// The parts Extract reads, each an integer but PartEpoch.
const (
	PartYear DatePart = iota + 1
	PartMonth
	PartDay
	PartHour
	PartMinute
	PartSecond       // whole seconds
	PartISODayOfWeek // 1 for Monday to 7 for Sunday, whatever MSSQL's SET DATEFIRST says
	PartEpoch        // seconds since 1970-01-01 UTC as a float, fraction included
)

// partSQL is the keyword and SQLite strftime format of an integer part, or ""
// for the parts each dialect renders its own way.
func partSQL(part DatePart) (string, string) {
	switch part {
	case PartYear:
		return "YEAR", "%Y"
	case PartMonth:
		return "MONTH", "%m"
	case PartDay:
		return "DAY", "%d"
	case PartHour:
		return "HOUR", "%H"
	case PartMinute:
		return "MINUTE", "%M"
	case PartSecond:
		return "SECOND", "%S"
	default:
		return "", ""
	}
}

// Extract reads a part of a time, in the time's own zone: UTC for a stored
// time, the zone's wall clock for InZone. Durations are differences of
// PartEpoch.
//
//	end, start := cdt.Extract(cdt.PartEpoch, cdt.Col("ended_at")), cdt.Extract(cdt.PartEpoch, cdt.Col("started_at"))
//	cdt.Compare(end, "-", start)
func Extract(part DatePart, expr Expression) Expression { return extract{part: part, expr: expr} }

type extract struct {
	part DatePart
	expr Expression
}

func (e extract) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if e.expr == nil {
		return "", nil, fmt.Errorf("extract: %w", errNilCondition)
	}
	sql, args, err := timeOperand(dialect.Name(), e.expr).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("extract: %w", err)
	}
	out := extractSQL(dialect.Name(), e.part, sql)
	if out == "" {
		return "", nil, fmt.Errorf("%s cannot extract date part %d: %w", dialect.Name(), e.part, ErrUnsupportedFeature)
	}
	return out, args, nil
}

func extractSQL(dialect string, part DatePart, x string) string {
	switch part {
	case PartEpoch:
		return epochSQL(dialect, x)
	case PartISODayOfWeek:
		return isoDayOfWeekSQL(dialect, x)
	}
	name, format := partSQL(part)
	if name == "" {
		return ""
	}
	switch dialect {
	case DialectPostgres:
		if part == PartSecond {
			return "CAST(FLOOR(EXTRACT(SECOND FROM " + x + ")) AS INTEGER)"
		}
		return "CAST(EXTRACT(" + name + " FROM " + x + ") AS INTEGER)"
	case DialectMySQL:
		return "EXTRACT(" + name + " FROM " + x + ")"
	case DialectMSSQL:
		return "DATEPART(" + name + ", " + x + ")"
	case DialectSQLite:
		return "CAST(strftime('" + format + "', " + x + ") AS INTEGER)"
	}
	return ""
}

func epochSQL(dialect, x string) string {
	switch dialect {
	case DialectPostgres:
		return "CAST(EXTRACT(EPOCH FROM " + x + ") AS DOUBLE PRECISION)"
	case DialectMySQL:
		// UNIX_TIMESTAMP stops at 2038 before MySQL 8.0.28. Cast before dividing:
		// a decimal division keeps only div_precision_increment places.
		return "(CAST(TIMESTAMPDIFF(MICROSECOND, '1970-01-01 00:00:00', " + x + ") AS DOUBLE) / 1000000)"
	case DialectMSSQL:
		return "(CAST(DATEDIFF_BIG(MICROSECOND, '1970-01-01', " + x + ") AS FLOAT) / 1000000)"
	case DialectSQLite:
		return "unixepoch(" + x + ", 'subsec')"
	}
	return ""
}

func isoDayOfWeekSQL(dialect, x string) string {
	switch dialect {
	case DialectPostgres:
		return "CAST(EXTRACT(ISODOW FROM " + x + ") AS INTEGER)"
	case DialectMySQL:
		return "(WEEKDAY(" + x + ") + 1)"
	case DialectMSSQL:
		return "((DATEPART(WEEKDAY, " + x + ") + @@DATEFIRST - 2) % 7 + 1)"
	case DialectSQLite:
		return "((CAST(strftime('%w', " + x + ") AS INTEGER) + 6) % 7 + 1)"
	}
	return ""
}

// TimeUnit is the unit Truncate cuts a time to, written into the SQL.
type TimeUnit int

// The units Truncate accepts.
const (
	UnitMinute TimeUnit = iota + 1
	UnitHour
	UnitDay
	UnitMonth
	UnitYear
)

// unitSQL is the unit's keyword, MySQL DATE_FORMAT format and SQLite strftime
// format, or "" for an unknown unit.
func unitSQL(unit TimeUnit) (string, string, string) {
	switch unit {
	case UnitMinute:
		return "MINUTE", "%Y-%m-%d %H:%i:00", "%Y-%m-%d %H:%M:00"
	case UnitHour:
		return "HOUR", "%Y-%m-%d %H:00:00", "%Y-%m-%d %H:00:00"
	case UnitDay:
		return "DAY", "%Y-%m-%d", "%Y-%m-%d 00:00:00"
	case UnitMonth:
		return "MONTH", "%Y-%m-01", "%Y-%m-01 00:00:00"
	case UnitYear:
		return "YEAR", "%Y-01-01", "%Y-01-01 00:00:00"
	default:
		return "", "", ""
	}
}

// Truncate cuts a time down to the start of its minute, hour, day, month or
// year, in the time's own zone, as a time: on SQLite in the stored UTC text
// layout, so it still compares with stored times. Truncate a parameter only
// through Cast: PostgreSQL cannot choose a date_trunc for an untyped one.
//
//	opts.GroupBy = []cdt.Expression{cdt.Truncate(cdt.UnitDay, cdt.InZone(cdt.Col("time"), zone))}
func Truncate(unit TimeUnit, expr Expression) Expression { return truncate{unit: unit, expr: expr} }

type truncate struct {
	unit TimeUnit
	expr Expression
}

func (t truncate) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	name, mysqlFormat, sqliteFormat := unitSQL(t.unit)
	if name == "" {
		return "", nil, fmt.Errorf("truncate: unknown time unit %d", t.unit)
	}
	if t.expr == nil {
		return "", nil, fmt.Errorf("truncate: %w", errNilCondition)
	}
	x, args, err := timeOperand(dialect.Name(), t.expr).ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("truncate: %w", err)
	}
	switch dialect.Name() {
	case DialectPostgres:
		return "date_trunc('" + strings.ToLower(name) + "', " + x + ")", args, nil
	case DialectMySQL:
		return "CAST(DATE_FORMAT(" + x + ", '" + mysqlFormat + "') AS DATETIME(6))", args, nil
	case DialectMSSQL:
		return "DATETRUNC(" + name + ", " + x + ")", args, nil
	case DialectSQLite:
		return "(strftime('" + sqliteFormat + "', " + x + ") || '+00:00')", args, nil
	}
	return "", nil, fmt.Errorf("%s cannot truncate a time: %w", dialect.Name(), ErrUnsupportedFeature)
}

// InZone is a time's wall clock in an IANA zone, such as "Europe/Paris", so
// Truncate and Extract see the zone's day and hour. The result is a wall
// clock, not an instant: it reads back as that clock labeled UTC, for
// grouping and comparing by. The zone is written into the SQL and must have
// the form of an IANA name: a POSIX string such as "UTC+3" is refused, since
// PostgreSQL would read it as UTC-3. An IANA-shaped name the database does
// not know is refused by the database. Note that IANA's own Etc/GMT+3 is
// UTC-3 too, by IANA's definition.
//
// PostgreSQL only: MySQL's CONVERT_TZ yields NULL unless the server's zone
// tables are loaded, SQLite has no zones, and MSSQL names zones its own way.
// Elsewhere it is ErrUnsupportedFeature.
func InZone(expr Expression, zone string) Expression { return inZone{expr: expr, zone: zone} }

type inZone struct {
	expr Expression
	zone string
}

func (z inZone) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if !ianaName(z.zone) {
		return "", nil, fmt.Errorf("in zone: %q is not an IANA zone name", z.zone)
	}
	if dialect.Name() != DialectPostgres {
		return "", nil, fmt.Errorf("%s cannot convert a time to a zone: %w", dialect.Name(), ErrUnsupportedFeature)
	}
	if z.expr == nil {
		return "", nil, fmt.Errorf("in zone: %w", errNilCondition)
	}
	x, args, err := z.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("in zone: %w", err)
	}
	// Through TIMESTAMPTZ first: AT TIME ZONE turns a timestamptz into the
	// zone's wall clock but reads a timestamp as that wall clock, the
	// opposite. The cast reads a timestamp in the session's zone, UTC.
	return "(CAST(" + x + " AS TIMESTAMPTZ) AT TIME ZONE '" + z.zone + "')", args, nil
}

// ianaName accepts the characters of IANA zone names, such as
// "America/Argentina/Buenos_Aires", refusing "Local", which names the host's
// zone, and anything that could leave the quoted literal. Digits appear only
// in Etc/GMT±N and the four US rule names: PostgreSQL reads any other string
// with an offset, such as "UTC+3", as a POSIX zone, sign reversed, without an
// error.
func ianaName(zone string) bool {
	if zone == "" || zone == "Local" || strings.HasPrefix(zone, "/") || strings.Contains(zone, "..") ||
		strings.ContainsFunc(zone, notIANARune) {
		return false
	}
	return !strings.ContainsAny(zone, "0123456789") || ianaNameWithDigits(zone)
}

// ianaNameWithDigits accepts the IANA names that hold digits: Etc/GMT±N and
// the four US rule names.
func ianaNameWithDigits(zone string) bool {
	switch zone {
	case "EST5EDT", "CST6CDT", "MST7MDT", "PST8PDT":
		return true
	}
	offset, ok := strings.CutPrefix(zone, "Etc/GMT")
	offset = strings.TrimLeft(offset, "+-")
	return ok && len(offset) >= 1 && len(offset) <= 2 && !strings.ContainsFunc(offset, notDigit)
}

func notDigit(r rune) bool { return r < '0' || r > '9' }

func notIANARune(r rune) bool {
	return r > unicode.MaxASCII || !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/_+-", r)
}
