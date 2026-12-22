//go:build integration

package v1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type jsonRow struct {
	Long      *string `db:"long_text"`
	BadIndex  *string `db:"bad_index"`
	ObjectKey *string `db:"object_key"`
	Kind      *string `db:"kind"`
	Expires   *string `db:"expires"`
	Count     *string `db:"count"`
	Active    *string `db:"active"`
	Gone      *string `db:"gone"`
	Missing   *string `db:"missing"`
	NullKey   *string `db:"null_key"`
}

// A JSON value inserted and updated through JSON, and read and filtered
// through JSONText, gives the same text on all four databases: NULL for a
// JSON null and a missing path, "true" for a boolean.
func TestJSONAcrossDatabases(t *testing.T) {
	column := map[string]string{
		"SQLite": "TEXT", "MySQL": "JSON", "PostgreSQL": "JSONB", "MSSQL": "NVARCHAR(MAX)",
	}
	doc := map[string]any{
		"long_text": strings.Repeat("x", 4001), "0": "object",
		"kind": "Site", "admin": []any{map[string]any{"expires_at": "2026-12-31"}},
		"count": 3, "active": true, "gone": nil,
		"null": "a key, not SQL NULL", // PostgreSQL reads an unquoted null in an array literal as NULL
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_json_probe"
			columns := "id INTEGER, metadata " + column[testDB.name]
			if testDB.name == "PostgreSQL" {
				columns += ", plain JSON" // json, not jsonb: the same paths read the same
			}
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" ("+columns+")")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			values := map[string]any{"id": 1, "metadata": cdt.JSON(doc)}
			if testDB.name == "PostgreSQL" {
				values["plain"] = cdt.JSON(doc)
			}
			_, err = v1.NewFluentDB(db).Insert().Into(table).Values(values).Exec(ctx)
			require.NoError(t, err)

			read := func(col string) jsonRow {
				m := cdt.Col(col)
				rows, err := v1.NewFluentDB(db).Select(table).
					ColumnExpr(cdt.JSONText(m, "long_text"), "long_text").
					ColumnExpr(cdt.JSONText(m, 0, "kind"), "bad_index").
					ColumnExpr(cdt.JSONText(m, 0), "object_key").
					ColumnExpr(cdt.JSONText(m, "kind"), "kind").
					ColumnExpr(cdt.JSONText(m, "admin", 0, "expires_at"), "expires").
					ColumnExpr(cdt.JSONText(m, "count"), "count").
					ColumnExpr(cdt.JSONText(m, "active"), "active").
					ColumnExpr(cdt.JSONText(m, "gone"), "gone").
					ColumnExpr(cdt.JSONText(m, "nowhere"), "missing").
					ColumnExpr(cdt.JSONText(m, "null"), "null_key").
					Where(cdt.Compare(cdt.JSONText(m, "kind"), "=", "Site")).
					GetRaw(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[jsonRow](ctx, rows)
				require.NoError(t, err)
				require.Len(t, got, 1, col)
				return got[0]
			}
			s := func(v string) *string { return &v }
			want := jsonRow{Long: s(strings.Repeat("x", 4001)), Kind: s("Site"), Expires: s("2026-12-31"), Count: s("3"), Active: s("true"), NullKey: s("a key, not SQL NULL")}
			assert.Equal(t, want, read("metadata"))
			if testDB.name == "PostgreSQL" {
				assert.Equal(t, want, read("plain"))
			}

			_, err = v1.NewFluentDB(db).Update(table).
				Set("metadata", cdt.JSON(map[string]any{"kind": "Depot"})).
				Where(cdt.Compare(cdt.JSONText(cdt.Col("metadata"), "kind"), "=", "Site")).
				Exec(ctx)
			require.NoError(t, err)
			// Compared as JSON, not as text against a JSON column (MySQL), and
			// read from a bound document, which has no column to type it
			// (PostgreSQL).
			rows, err := v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.JSONText(cdt.Col("metadata"), "kind"), "kind").
				ColumnExpr(cdt.JSONText(cdt.JSON(doc), "admin", 0, "expires_at"), "expires").
				Where(cdt.Compare(cdt.Col("metadata"), "=", cdt.JSON(map[string]any{"kind": "Depot"}))).
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[jsonRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, jsonRow{Kind: s("Depot"), Expires: s("2026-12-31")}, got[0])
		})
	}
}
