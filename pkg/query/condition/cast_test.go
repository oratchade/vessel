//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// named is the numbered dialect reporting another name, for renderings that
// differ per database.
type named struct {
	numbered
	name string
}

func (n named) Name() string { return n.name }

func TestCastRendersEachDialectsType(t *testing.T) {
	want := map[string]map[SQLType]string{
		DialectPostgres: {
			TypeText: "TEXT", TypeInteger: "INTEGER", TypeBigInt: "BIGINT", TypeFloat: "DOUBLE PRECISION",
			TypeBoolean: "BOOLEAN", TypeTimestamp: "TIMESTAMPTZ", TypeUUID: "UUID",
		},
		DialectMySQL: {
			TypeText: "CHAR", TypeInteger: "SIGNED", TypeBigInt: "SIGNED", TypeFloat: "DOUBLE",
			TypeTimestamp: "DATETIME(6)", TypeUUID: "CHAR(36)",
		},
		DialectMSSQL: {
			TypeText: "NVARCHAR(MAX)", TypeInteger: "INT", TypeBigInt: "BIGINT", TypeFloat: "FLOAT",
			TypeBoolean: "BIT", TypeUUID: "UNIQUEIDENTIFIER",
		},
		DialectSQLite: {
			TypeText: "TEXT", TypeInteger: "INTEGER", TypeBigInt: "INTEGER", TypeFloat: "REAL",
			TypeUUID: "TEXT",
		},
	}
	for dialect, types := range want {
		for typ, sqlType := range types {
			sql, args, err := Cast(Param(7), typ).ToSQL(named{name: dialect}, 2)
			require.NoError(t, err, "%s %v", dialect, typ)
			assert.Equal(t, "CAST($2 AS "+sqlType+")", sql, "%s %v", dialect, typ)
			assert.Equal(t, []any{7}, args)
		}
	}
}

// A timestamp is the instant in UTC: MSSQL goes through DATETIMEOFFSET, whose
// offset DATETIME2 alone would drop, and SQLite renders its stored layout.
func TestCastTimestampIsTheUTCInstant(t *testing.T) {
	sql, _, err := Cast(Param("t"), TypeTimestamp).ToSQL(named{name: DialectMSSQL}, 1)
	require.NoError(t, err)
	assert.Equal(t, "CAST(SWITCHOFFSET(CAST($1 AS DATETIMEOFFSET), '+00:00') AS DATETIME2)", sql)
	sql, _, err = Cast(Param("t"), TypeTimestamp).ToSQL(named{name: DialectSQLite}, 1)
	require.NoError(t, err)
	assert.Equal(t, "(rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', $1), '0'), '.') || '+00:00')", sql)
}

// A type a database has no cast target for is refused when the query is
// built, never approximated: MySQL and SQLite would turn 'true' into 0.
func TestCastRefusesWhatADialectCannotExpress(t *testing.T) {
	for _, dialect := range []string{DialectMySQL, DialectSQLite} {
		_, _, err := Cast(Param(true), TypeBoolean).ToSQL(named{name: dialect}, 1)
		require.ErrorIs(t, err, ErrUnsupportedFeature, dialect)
		assert.Contains(t, err.Error(), dialect)
	}
	_, _, err := Cast(Param(1), TypeText).ToSQL(named{name: "cockroachdb"}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
	_, _, err = Cast(Param(1), SQLType(99)).ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
}

func TestCastWrapsCompoundsAndPropagatesErrors(t *testing.T) {
	sql, args, err := Cast(Col("users.id"), TypeText).ToSQL(named{name: DialectPostgres}, 1)
	require.NoError(t, err)
	assert.Equal(t, `CAST("users"."id" AS TEXT)`, sql)
	assert.Empty(t, args)

	_, _, err = Cast(UUID("nope"), TypeUUID).ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorIs(t, err, ErrInvalidUUID)

	_, _, err = Cast(nil, TypeText).ToSQL(named{name: DialectPostgres}, 1)
	require.Error(t, err)
}
