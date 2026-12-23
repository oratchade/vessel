//go:build integration

package v1_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type digest []byte

// Bound bytes come back as they went in, whatever they hold. JSON text held in
// bytes stays text, as do bytes beside a text column in a UNION ALL.
func TestBoundBytesComeBackAsBytes(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, dialect string) {
		if dialect != "postgres" {
			return // the others type a parameter by its value
		}
		ctx := context.Background()
		fdb := v1.NewFluentDB(db)
		fillTable(t, db, "vessel_bytes", "id INTEGER, label TEXT, body JSONB", "(1, 'ann', '{}')")
		binary := []byte{0xff, 0x00}
		one := cdt.Compare(cdt.Col("id"), "=", 1)
		returned := func(value any) any {
			rows, err := fdb.Update("vessel_bytes").Set("id", 1).Where(one).
				ReturningExpr(cdt.Param(value), "v").ExecReturning(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct{ V any }](ctx, rows)
			require.NoError(t, err)
			return got[0].V
		}
		selected := func(value any) any {
			rows, err := fdb.Select("vessel_bytes").ColumnExpr(cdt.Param(value), "v").Get(ctx)
			require.NoError(t, err)
			return rows[0]["v"]
		}
		for _, value := range []any{binary, &binary, digest(binary)} { // an untyped read gives any bytes as a string
			assert.Equal(t, string(binary), returned(value), "%T", value)
			assert.Equal(t, string(binary), selected(value), "%T", value)
		}
		assert.Nil(t, selected([]byte(nil)))
		assert.Equal(t, `{"a":1}`, returned(json.RawMessage(`{"a":1}`)))
		assert.Equal(t, `{"a":1}`, selected(json.RawMessage(`{"a":1}`)))

		text := []byte("bob")
		both := v1.UnionAll(
			fdb.Select("vessel_bytes").ColumnAs("label", "v"),
			fdb.Select("vessel_bytes").ColumnExpr(cdt.Param(text), "v"),
		)
		rows, err := fdb.SelectFrom(both.Subquery(), "u").Column("v").OrderByAsc("v").Get(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"ann", "bob"}, flatten(rows, "v"))

		_, err = fdb.Insert().Into("vessel_bytes").Columns("id", "label", "body").FromSelect(
			fdb.Select("vessel_bytes").ColumnExpr(cdt.Param(2), "a").ColumnExpr(cdt.Param(text), "b").
				ColumnExpr(cdt.Param([]byte(`{"b":2}`)), "c").Subquery()).Exec(ctx)
		require.NoError(t, err)
	})
}

func TestBoundBytesInGroupAndOrder(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, dialect string) {
		if dialect != "postgres" {
			return
		}
		fillTable(t, db, "byte_keys", "id INTEGER", "(1)")
		fdb := v1.NewFluentDB(db)
		binary := []byte{0xff, 0x00}
		key := cdt.Param(binary)
		for name, q := range map[string]*v1.SelectBuilder{
			"order": fdb.Select("byte_keys").ColumnExpr(key, "v").OrderByExpr(key, "ASC"),
			"group": fdb.Select("byte_keys").ColumnExpr(cdt.Count(cdt.Col("id")), "n").GroupByExpr(key),
			"both":  fdb.Select("byte_keys").ColumnExpr(key, "v").GroupByExpr(key).OrderByExpr(key, "ASC"),
		} {
			t.Run(name, func(t *testing.T) {
				rows, err := q.Get(context.Background())
				require.NoError(t, err)
				require.Len(t, rows, 1)
				if name == "group" {
					assert.EqualValues(t, 1, rows[0]["n"])
				} else {
					assert.Equal(t, string(binary), rows[0]["v"])
				}
			})
		}
	})
}
