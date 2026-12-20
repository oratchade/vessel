//go:build test

package condition

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExtractRendersEachDialectsForm(t *testing.T) {
	want := map[string][4]string{ // hour, second, ISO day of week, epoch
		DialectPostgres: {
			`CAST(EXTRACT(HOUR FROM "t") AS INTEGER)`, `CAST(FLOOR(EXTRACT(SECOND FROM "t")) AS INTEGER)`,
			`CAST(EXTRACT(ISODOW FROM "t") AS INTEGER)`, `CAST(EXTRACT(EPOCH FROM "t") AS DOUBLE PRECISION)`,
		},
		DialectMySQL: {
			`EXTRACT(HOUR FROM "t")`, `EXTRACT(SECOND FROM "t")`, `(WEEKDAY("t") + 1)`,
			`(CAST(TIMESTAMPDIFF(MICROSECOND, '1970-01-01 00:00:00', "t") AS DOUBLE) / 1000000)`,
		},
		DialectMSSQL: {
			`DATEPART(HOUR, "t")`, `DATEPART(SECOND, "t")`, `((DATEPART(WEEKDAY, "t") + @@DATEFIRST - 2) % 7 + 1)`,
			`(CAST(DATEDIFF_BIG(MICROSECOND, '1970-01-01', "t") AS FLOAT) / 1000000)`,
		},
		DialectSQLite: {
			`CAST(strftime('%H', "t") AS INTEGER)`, `CAST(strftime('%S', "t") AS INTEGER)`,
			`((CAST(strftime('%w', "t") AS INTEGER) + 6) % 7 + 1)`, `unixepoch("t", 'subsec')`,
		},
	}
	for dialect, w := range want {
		for i, part := range []DatePart{PartHour, PartSecond, PartISODayOfWeek, PartEpoch} {
			sql, args, err := Extract(part, Col("t")).ToSQL(named{name: dialect}, 1)
			require.NoError(t, err)
			assert.Equal(t, w[i], sql, dialect)
			assert.Empty(t, args)
		}
	}
	_, _, err := Extract(DatePart(99), Col("t")).ToSQL(named{name: DialectPostgres}, 1)
	require.True(t, errors.Is(err, ErrUnsupportedFeature), "got %v", err)
	_, _, err = Extract(PartYear, nil).ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorIs(t, err, errNilCondition)
}

func TestTruncateRendersEachDialectsForm(t *testing.T) {
	for dialect, want := range map[string]string{
		DialectPostgres: `date_trunc('day', "t")`,
		DialectMySQL:    `CAST(DATE_FORMAT("t", '%Y-%m-%d') AS DATETIME(6))`,
		DialectMSSQL:    `DATETRUNC(DAY, "t")`,
		DialectSQLite:   `(strftime('%Y-%m-%d 00:00:00', "t") || '+00:00')`,
	} {
		sql, _, err := Truncate(UnitDay, Col("t")).ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
	}
	_, _, err := Truncate(TimeUnit(0), Col("t")).ToSQL(named{name: DialectPostgres}, 1)
	require.ErrorContains(t, err, "unknown time unit")
}

func TestInZone(t *testing.T) {
	sql, args, err := InZone(Param("2026-12-20"), "America/Argentina/Buenos_Aires").ToSQL(named{name: DialectPostgres}, 2)
	require.NoError(t, err)
	assert.Equal(t, `(CAST($2 AS TIMESTAMPTZ) AT TIME ZONE 'America/Argentina/Buenos_Aires')`, sql)
	assert.Equal(t, []any{"2026-12-20"}, args)
	_, _, err = InZone(Col("t"), "Etc/GMT+3").ToSQL(named{name: DialectPostgres}, 1)
	require.NoError(t, err)

	// IANA names that hold digits or signs stay accepted.
	for _, zone := range []string{"Etc/GMT-14", "Etc/GMT0", "EST5EDT", "PST8PDT", "America/Port-au-Prince", "UTC"} {
		_, _, err := InZone(Col("t"), zone).ToSQL(named{name: DialectPostgres}, 1)
		require.NoError(t, err, zone)
	}
	// PostgreSQL reads a POSIX zone such as UTC+3 with the sign reversed, as
	// UTC-3, without an error: anything that is not an IANA name is refused.
	for _, zone := range []string{
		"", "Local", "/etc/localtime", "../x", "Europe/Paris'--", "Europe/Paris ", "Éurope/Paris",
		"UTC+3", "GMT+2", "FOO+3", "-5", "+3", "EST5", "Etc/GMT+3a", "Etc/GMT+123", "Europe/Paris1",
	} {
		_, _, err := InZone(Col("t"), zone).ToSQL(named{name: DialectPostgres}, 1)
		require.ErrorContains(t, err, "is not an IANA zone name", "%q", zone)
	}
	for _, dialect := range []string{DialectMySQL, DialectSQLite, DialectMSSQL} {
		_, _, err := InZone(Col("t"), "Europe/Paris").ToSQL(named{name: dialect}, 1)
		require.True(t, errors.Is(err, ErrUnsupportedFeature), "%s: got %v", dialect, err)
	}
}
