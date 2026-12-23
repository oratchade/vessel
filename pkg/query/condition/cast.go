package condition

import "fmt"

// SQLType is a portable type for Cast. Each database gets its own name for it,
// or the cast is refused where the database has no cast target that keeps the
// meaning.
type SQLType int

// The portable types.
const (
	TypeText SQLType = iota + 1
	TypeInteger
	TypeBigInt
	TypeFloat
	TypeBoolean   // refused on MySQL and SQLite, which have no boolean cast target
	TypeTimestamp // an instant in UTC; SQLite keeps milliseconds, as Now does
	TypeUUID
	typeBytes // PostgreSQL's alone, for a bound value
)

const (
	sqlText    = "TEXT"
	sqlInteger = "INTEGER"
)

// castType is the dialect's name for typ, or "" where the cast is refused:
// MySQL's CAST accepts only CHAR, SIGNED, UNSIGNED, DECIMAL, DOUBLE, DATETIME
// and JSON; SQLite gives an unknown type name NUMERIC affinity, so
// CAST(x AS uuid) or AS boolean silently yields a number.
func castType(dialect string, typ SQLType) string {
	var names []string
	switch dialect {
	case DialectPostgres:
		names = []string{
			TypeText: sqlText, TypeInteger: sqlInteger, TypeBigInt: "BIGINT", TypeFloat: "DOUBLE PRECISION",
			TypeBoolean: "BOOLEAN", TypeTimestamp: "TIMESTAMPTZ", TypeUUID: "UUID", typeBytes: "BYTEA",
		}
	case DialectMySQL:
		names = []string{
			TypeText: "CHAR", TypeInteger: "SIGNED", TypeBigInt: "SIGNED", TypeFloat: "DOUBLE",
			TypeTimestamp: "DATETIME(6)", TypeUUID: "CHAR(36)",
		}
	case DialectMSSQL:
		names = []string{
			TypeText: "NVARCHAR(MAX)", TypeInteger: "INT", TypeBigInt: "BIGINT", TypeFloat: "FLOAT",
			TypeBoolean: "BIT", TypeTimestamp: "DATETIME2", TypeUUID: "UNIQUEIDENTIFIER",
		}
	case DialectSQLite:
		names = []string{
			TypeText: sqlText, TypeInteger: sqlInteger, TypeBigInt: sqlInteger, TypeFloat: "REAL",
			TypeTimestamp: sqlText, TypeUUID: sqlText,
		}
	}
	if typ < 0 || int(typ) >= len(names) {
		return ""
	}
	return names[typ]
}

// Cast renders CAST(expr AS <type>) in the dialect's own type name. Its main
// use is typing a parameter where PostgreSQL cannot infer one; cast the
// parameter, not the column, so the column's index still serves. Pair a
// parameter cast to TypeUUID with UUID(s): a malformed id then fails while
// the query is built instead of as a database error.
//
// An integer cast is the database's own, so a fraction rounds on PostgreSQL
// and MySQL and truncates on SQLite and MSSQL: cast whole numbers.
//
//	cdt.Compare(cdt.Cast(cdt.UUID(id), cdt.TypeUUID), "IS NULL", nil)
func Cast(expr Expression, typ SQLType) Expression {
	return cast{expr: expr, typ: typ}
}

type cast struct {
	expr Expression
	typ  SQLType
}

func (c cast) ToSQL(dialect SQLDialect, paramBase int) (string, []any, error) {
	if c.expr == nil {
		return "", nil, fmt.Errorf("cast: %w", errNilCondition)
	}
	name := castType(dialect.Name(), c.typ)
	if name == "" {
		return "", nil, fmt.Errorf("%s cannot cast to type %d: %w", dialect.Name(), c.typ, ErrUnsupportedFeature)
	}
	sql, args, err := c.expr.ToSQL(dialect, paramBase)
	if err != nil {
		return "", nil, fmt.Errorf("cast: %w", err)
	}
	if c.typ == TypeTimestamp {
		switch dialect.Name() {
		case DialectMSSQL:
			// Through DATETIMEOFFSET to UTC first: DATETIME2 alone keeps the
			// wall clock and drops the offset, 11:00+01:00 becoming 11:00.
			return "CAST(SWITCHOFFSET(CAST(" + sql + " AS DATETIMEOFFSET), '+00:00') AS DATETIME2)", args, nil
		case DialectSQLite:
			// Text in the stored UTC layout, so it compares with stored times.
			return sqliteTime(sql), args, nil
		}
	}
	return "CAST(" + sql + " AS " + name + ")", args, nil
}
