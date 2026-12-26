//go:build integration

package v1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

type schemaReader interface {
	TableExists(ctx context.Context, table string) (bool, error)
	Columns(ctx context.Context, table string) ([]v1.Column, error)
}

// One schema, the same answers everywhere: only the types' names differ.
func TestSchema(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		fillTable(t, db, "vessel_schema", `id INTEGER PRIMARY KEY, label VARCHAR(20) NOT NULL,
			amount DECIMAL(10, 2), created_at DATE NOT NULL`)
		fillTable(t, db, "vessel_pair", "a INTEGER NOT NULL, b INTEGER NOT NULL, PRIMARY KEY (b, a)")
		_, _ = db.Exec(ctx, "DROP VIEW vessel_view")
		_, err := db.Exec(ctx, "CREATE VIEW vessel_view AS SELECT label, amount FROM vessel_schema")
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.Exec(ctx, "DROP VIEW vessel_view") })

		number, text, decimal := "int", "varchar", "decimal"
		switch driver {
		case "postgres":
			number, text, decimal = "integer", "character varying", "numeric"
		case "sqlite":
			number = "integer"
		}
		for name, reader := range map[string]schemaReader{"db": db, "tx": begin(t, db)} {
			t.Run(name, func(t *testing.T) {
				for table, want := range map[string]bool{
					"vessel_schema": true, "vessel_pair": true, "vessel_view": true,
					"vessel_missing": false, "": false, "vessel_schem%": false, "vessel-schema": false,
					`"vessel_schema"`: false, "vessel_schema'; DROP TABLE vessel_schema; --": false,
					"information_schema.tables": false,
				} {
					got, err := reader.TableExists(ctx, table)
					require.NoError(t, err)
					assert.Equal(t, want, got, table)
					columns, err := reader.Columns(ctx, table)
					require.NoError(t, err)
					assert.Equal(t, want, len(columns) > 0, table)
					assert.NotNil(t, columns)
				}
				columns, err := reader.Columns(ctx, "vessel_schema")
				require.NoError(t, err)
				assert.Equal(t, []v1.Column{
					{"id", number, false}, {"label", text, false}, {"amount", decimal, true}, {"created_at", "date", false},
				}, columns)
				columns, err = reader.Columns(ctx, "vessel_pair")
				require.NoError(t, err)
				assert.Equal(t, []v1.Column{{"a", number, false}, {"b", number, false}}, columns)
				columns, err = reader.Columns(ctx, "vessel_view")
				require.NoError(t, err)
				require.Len(t, columns, 2)
				assert.Equal(t, "label", columns[0].Name)
			})
		}
	})
}

// A transaction sees the tables it made, before anyone else does.
func TestSchemaInATransaction(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "mysql" {
			t.Skip("MySQL commits when it creates a table")
		}
		ctx := context.Background()
		tx := begin(t, db)
		_, err := tx.Exec(ctx, "CREATE TABLE vessel_new (id INTEGER)")
		require.NoError(t, err)
		found, err := tx.TableExists(ctx, "vessel_new")
		require.NoError(t, err)
		assert.True(t, found)
		require.NoError(t, tx.Rollback(ctx))
		found, err = db.TableExists(ctx, "vessel_new")
		require.NoError(t, err)
		assert.False(t, found)
	})
}

// Another schema or database of the server, and a session's temporary table, are
// not the connection's own.
func TestSchemaIgnoresOthers(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		statements := map[string][]string{
			"postgres":  {"CREATE SCHEMA vessel_other", "CREATE TABLE vessel_other.vessel_elsewhere (id INT)", "DROP SCHEMA vessel_other CASCADE"},
			"mysql":     {"CREATE DATABASE vessel_other", "CREATE TABLE vessel_other.vessel_elsewhere (id INT)", "DROP DATABASE vessel_other"},
			"sqlserver": {"CREATE SCHEMA vessel_other", "CREATE TABLE vessel_other.vessel_elsewhere (id INT)", "DROP TABLE vessel_other.vessel_elsewhere; DROP SCHEMA vessel_other"},
			"sqlite":    {"CREATE TEMP TABLE vessel_elsewhere (id INT)", "SELECT 1", "DROP TABLE temp.vessel_elsewhere"},
		}[driver]
		tx := begin(t, db) // one connection, for the temporary table
		run := tx.Exec
		if driver == "mysql" {
			run = db.Exec
		}
		_, _ = db.Exec(ctx, statements[2])
		for _, statement := range statements[:2] {
			_, err := run(ctx, statement)
			require.NoError(t, err)
		}
		if driver == "mysql" {
			t.Cleanup(func() { _, _ = db.Exec(ctx, statements[2]) })
		}
		found, err := tx.TableExists(ctx, "vessel_elsewhere")
		require.NoError(t, err)
		assert.False(t, found)
		columns, err := tx.Columns(ctx, "vessel_elsewhere")
		require.NoError(t, err)
		assert.Empty(t, columns)
	})
}

func TestSchemaSQLiteColumns(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlite" {
			t.Skip("SQLite's own rules")
		}
		ctx := context.Background()
		for definition, want := range map[string][]v1.Column{
			"code VARCHAR(9) PRIMARY KEY":                        {{"code", "varchar", true}},
			"id INT PRIMARY KEY":                                 {{"id", "int", true}},
			"id INTEGER PRIMARY KEY":                             {{"id", "integer", false}},
			"id INTEGER PRIMARY KEY DESC":                        {{"id", "integer", true}},
			"id INTEGER, PRIMARY KEY (id DESC)":                  {{"id", "integer", false}},
			"a INTEGER, b INTEGER, PRIMARY KEY (a, b)":           {{"a", "integer", true}, {"b", "integer", true}},
			"code TEXT PRIMARY KEY) WITHOUT ROWID; SELECT (1":    {{"code", "text", false}},
			"n INTEGER, twice INTEGER GENERATED ALWAYS AS (n*2)": {{"n", "integer", true}, {"twice", "integer", true}},
			"untyped, big UNSIGNED BIG INT, d DOUBLE PRECISION":  {{"untyped", "", true}, {"big", "unsigned big int", true}, {"d", "double precision", true}},
		} {
			fillTable(t, db, "vessel_lite", definition)
			columns, err := db.Columns(ctx, strings.ToUpper("vessel_lite")) // SQLite ignores case
			require.NoError(t, err)
			assert.Equal(t, want, columns, definition)
			// What Nullable says is what the table does: the row's own number is filled in.
			_, _ = db.Exec(ctx, "INSERT INTO vessel_lite ("+want[0].Name+") VALUES (NULL)")
			nulls, err := db.Query(ctx, "SELECT 1 FROM vessel_lite WHERE "+want[0].Name+" IS NULL")
			require.NoError(t, err)
			assert.Equal(t, want[0].Nullable, len(nulls) == 1, definition)
		}
		found, err := db.TableExists(ctx, "VESSEL_LITE")
		require.NoError(t, err)
		assert.True(t, found)

		// SQLite's own tables and functions are not the database's.
		for _, name := range []string{"sqlite_master", "json_each", "pragma_table_info"} {
			columns, err := db.Columns(ctx, name)
			require.NoError(t, err)
			assert.Empty(t, columns, name)
		}
		_, _ = db.Exec(ctx, "DROP TABLE vessel_search")
		_, err = db.Exec(ctx, "CREATE VIRTUAL TABLE vessel_search USING fts5(body)")
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = db.Exec(ctx, "DROP TABLE vessel_search") })
		columns, err := db.Columns(ctx, "vessel_search")
		require.NoError(t, err)
		assert.Equal(t, []v1.Column{{"body", "", true}}, columns, "without the hidden ones")
	})
}

func TestSchemaPostgresRelations(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		tx := begin(t, db)
		for _, statement := range []string{
			"CREATE DOMAIN vessel_code AS TEXT NOT NULL",
			"CREATE TABLE vessel_wide (id INT, gone INT, code vessel_code, tags TEXT[], short VARCHAR(5)) PARTITION BY RANGE (id)",
			"ALTER TABLE vessel_wide DROP COLUMN gone",
			"CREATE MATERIALIZED VIEW vessel_report AS SELECT id, tags FROM vessel_wide",
			"CREATE INDEX vessel_index ON vessel_report (id)",
			"CREATE SEQUENCE vessel_sequence",
		} {
			_, err := tx.Exec(ctx, statement)
			require.NoError(t, err, statement)
		}
		for name, want := range map[string][]v1.Column{
			"vessel_wide": {
				{"id", "integer", true},
				{"code", "vessel_code", false},
				{"tags", "text[]", true},
				{"short", "character varying", true},
			},
			"vessel_report":   {{"id", "integer", true}, {"tags", "text[]", true}},
			"vessel_index":    {},
			"vessel_sequence": {},
		} {
			found, err := tx.TableExists(ctx, name)
			require.NoError(t, err)
			assert.Equal(t, len(want) > 0, found, name)
			columns, err := tx.Columns(ctx, name)
			require.NoError(t, err)
			assert.Equal(t, want, columns, name)
		}
	})
}
