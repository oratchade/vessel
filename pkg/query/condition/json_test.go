//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJSONBindsTheMarshalledValue(t *testing.T) {
	for dialect, want := range map[string]string{
		DialectPostgres: `CAST($2 AS JSONB)`, DialectMySQL: `CAST($2 AS JSON)`,
		DialectSQLite: `$2`, DialectMSSQL: `$2`,
	} {
		sql, args, err := JSON(map[string]any{"kind": "site"}).ToSQL(named{name: dialect}, 2)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
		assert.Equal(t, []any{`{"kind":"site"}`}, args, dialect)
	}
	_, _, err := JSON(make(chan int)).ToSQL(numbered{}, 1)
	require.ErrorContains(t, err, "condition.JSON")
}

func TestJSONTextRendersEachDialectsPath(t *testing.T) {
	doc := Compare(Col("doc"), "||", "{}") // binds a value, to see it repeated where the path is read twice
	for dialect, want := range map[string]string{
		DialectPostgres: `(("doc" || $1) -> 'admin' -> 0 ->> 'expires_at')`,
		DialectMSSQL:    `(SELECT [v] FROM OPENJSON(N'[' + CAST("doc" || $1 AS NVARCHAR(MAX)) + N']') WITH ([v] NVARCHAR(MAX) '$.admin[0].expires_at'))`,
		DialectMySQL: `CASE WHEN JSON_TYPE(JSON_EXTRACT("doc" || $1, '$.admin')) <> 'ARRAY' THEN NULL ` +
			`WHEN JSON_TYPE(JSON_EXTRACT("doc" || $1, '$.admin[0].expires_at')) = 'NULL' THEN NULL ` +
			`ELSE JSON_UNQUOTE(JSON_EXTRACT("doc" || $1, '$.admin[0].expires_at')) END`,
		DialectSQLite: `CASE json_type("doc" || $1, '$.admin[0].expires_at') WHEN 'true' THEN 'true' ` +
			`WHEN 'false' THEN 'false' ELSE CAST(json_extract("doc" || $1, '$.admin[0].expires_at') AS TEXT) END`,
	} {
		sql, args, err := JSONText(doc, "admin", 0, "expires_at").ToSQL(named{name: dialect}, 1)
		require.NoError(t, err)
		assert.Equal(t, want, sql, dialect)
		if dialect == DialectMySQL {
			assert.Equal(t, []any{"{}", "{}", "{}"}, args, dialect)
		} else if dialect == DialectSQLite {
			assert.Equal(t, []any{"{}", "{}"}, args, dialect)
		} else {
			assert.Equal(t, []any{"{}"}, args, dialect)
		}
	}
}

func TestJSONTextRefusesPathsThatAreNotKeysOrIndexes(t *testing.T) {
	for _, path := range [][]any{
		{}, {"a'b"}, {"a.b"}, {"a b"}, {"1a"}, {""}, {"a}"}, {"a\"b"}, {-1}, {1.5}, {"é"},
	} {
		_, _, err := JSONText(Col("doc"), path...).ToSQL(named{name: DialectPostgres}, 1)
		require.Error(t, err, "%v", path)
	}
}
