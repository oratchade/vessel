//go:build test

package condition

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The amount is bound, numbered after expr's own arguments, except on MSSQL
// where DATEADD takes it first.
func TestAddIntervalRendersPerDialect(t *testing.T) {
	at := Param("t")
	cases := map[string]struct {
		sql  string
		args []any
	}{
		DialectPostgres: {"(CAST($2 AS TIMESTAMPTZ) + $3 * INTERVAL '1 second')", []any{"t", float64(90)}},
		DialectMySQL:    {"DATE_ADD($2, INTERVAL $3 SECOND)", []any{"t", int64(90)}},
		DialectMSSQL:    {"DATEADD(SECOND, $2, CAST(SWITCHOFFSET(CAST($3 AS DATETIMEOFFSET), '+00:00') AS DATETIME2))", []any{int64(90), "t"}},
		DialectSQLite: {
			"(rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', $2, $3 || ' seconds'), '0'), '.') || '+00:00')",
			[]any{"t", int64(90)},
		},
	}
	for dialect, want := range cases {
		sql, args, err := AddInterval(at, 90*time.Second).ToSQL(named{name: dialect}, 2)
		require.NoError(t, err, dialect)
		assert.Equal(t, want.sql, sql, dialect)
		assert.Equal(t, want.args, args, dialect)
	}
}

func TestNowRendersPerDialect(t *testing.T) {
	for dialect, want := range map[string]string{
		DialectPostgres: "now()",
		DialectMySQL:    "UTC_TIMESTAMP(6)",
		DialectMSSQL:    "SYSUTCDATETIME()",
		DialectSQLite:   "(rtrim(rtrim(strftime('%Y-%m-%d %H:%M:%f', 'now'), '0'), '.') || '+00:00')",
	} {
		sql, args, err := Now().ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want, sql)
		assert.Empty(t, args)
	}
	_, _, err := Now().ToSQL(named{name: "cockroachdb"}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
}

func TestAddIntervalRefusals(t *testing.T) {
	pg := named{name: DialectPostgres}
	_, _, err := AddInterval(Now(), 1500*time.Millisecond).ToSQL(pg, 1)
	require.ErrorIs(t, err, errFractionalInterval)

	_, _, err = AddInterval(Now(), 70*365*24*time.Hour).ToSQL(named{name: DialectMSSQL}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
	_, _, err = AddInterval(Now(), -70*365*24*time.Hour).ToSQL(named{name: DialectMSSQL}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)

	_, _, err = AddInterval(nil, time.Second).ToSQL(pg, 1)
	require.ErrorIs(t, err, errNilCondition)
	_, _, err = AddInterval(UUID("bad"), time.Second).ToSQL(pg, 1)
	require.ErrorIs(t, err, ErrInvalidUUID)
	_, _, err = AddInterval(Now(), time.Second).ToSQL(named{name: "cockroachdb"}, 1)
	require.ErrorIs(t, err, ErrUnsupportedFeature)
}
