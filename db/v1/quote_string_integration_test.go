//go:build integration

package v1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// A quoted literal reads back as exactly the value it was given, whatever
// quotes and backslashes it holds: on MySQL a backslash is an escape, so an
// unescaped `\'` would end the literal and let the rest run as SQL.
func TestQuotedLiteralsReadBackAsWritten(t *testing.T) {
	dialects := map[string]cdt.SQLDialect{
		"SQLite": sqldialect.SQLiteDialect{}, "MySQL": sqldialect.MySQLDialect{},
		"PostgreSQL": sqldialect.PostgresDialect{}, "MSSQL": sqldialect.MSSQLDialect{},
	}
	values := []string{`plain`, `it's`, `a\'b`, `\`, `x\\y`, `\'; SELECT 1; --`, `\n not a newline`}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			readBack(t, testDB, dialects[testDB.name], values)
		})
	}
	// PostgreSQL reads a backslash as an escape too when a server turns
	// standard_conforming_strings off: one connection, so the setting holds.
	// PostgreSQL 19 no longer lets it be turned off.
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.name != "PostgreSQL" {
			continue
		}
		cfg := testDB.cfg.(v1.PostgresConfig)
		cfg.PoolMaxConns, cfg.PoolMinConns = 1, 1
		testDB.cfg = cfg
		t.Run("PostgreSQL without standard_conforming_strings", func(t *testing.T) {
			readBack(t, testDB, dialects[testDB.name], values, "SET standard_conforming_strings = off")
		})
	}
}

func readBack(t *testing.T, testDB fluentMatrixDB, dialect cdt.SQLDialect, values []string, setup ...string) {
	t.Helper()
	db := connectFluentMatrixDB(t, testDB)
	defer db.Close()
	for _, stmt := range setup {
		_, err := db.Exec(context.Background(), stmt)
		if err != nil && strings.Contains(err.Error(), "SQLSTATE 0A000") {
			t.Skipf("this server does not support %q", stmt)
		}
		require.NoError(t, err)
	}
	for _, value := range values {
		rows, err := db.QueryRaw(context.Background(), "SELECT "+dialect.QuoteString(value)+" AS v")
		require.NoError(t, err, "%q", value)
		var got []string
		for rows.Next() {
			var v string
			require.NoError(t, rows.Scan(&v))
			got = append(got, v)
		}
		require.NoError(t, rows.Close())
		assert.Equal(t, []string{value}, got, "%q", value)
	}
}
