//go:build integration

package v1_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// A JSON column read into a text field holds the document itself on every
// database: PostgreSQL's driver decodes it, and what was decoded and printed
// again had changed its numbers, lost its quotes, or was no JSON at all.
func TestJSONColumnsReadAsTheirText(t *testing.T) {
	type texts struct {
		ID     int             `db:"id"`
		Doc    string          `db:"doc"`
		Ptr    *string         `db:"ptr"`
		Raw    json.RawMessage `db:"raw"`
		Bytes  []byte          `db:"bytes"`
		Null   sql.NullString  `db:"nullable"`
		Custom scannedJSON     `db:"custom"`
	}
	docs := []string{
		`{"id": 9007199254740993}`, `{"n": 1.10}`, `{"h": "<a>&"}`,
		`"open"`, `[1, "a", null]`, `12345678901234567890`, `true`, `{}`,
	}
	column := map[string][]string{
		"SQLite": {"TEXT"}, "MySQL": {"JSON"}, "PostgreSQL": {"JSONB", "JSON"}, "MSSQL": {"NVARCHAR(MAX)"},
	}
	for _, testDB := range fluentMatrixDatabases() {
		for _, columnType := range column[testDB.name] {
			t.Run(testDB.name+"/"+columnType, func(t *testing.T) {
				db := jsonReadTable(t, testDB, columnType)
				ctx := context.Background()
				for i, doc := range docs {
					// As text, so the column gets the document as written.
					_, err := v1.NewFluentDB(db).Insert().Into("vessel_json_read").
						Values(map[string]any{"id": i, "doc": doc}).Exec(ctx)
					require.NoError(t, err)
				}
				d := cdt.Col("doc")
				rows, err := v1.NewFluentDB(db).Select("vessel_json_read", "id", "doc").
					ColumnExpr(d, "ptr").ColumnExpr(d, "raw").ColumnExpr(d, "bytes").
					ColumnExpr(d, "nullable").ColumnExpr(d, "custom").
					OrderBy("id", "ASC").GetRaw(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[texts](ctx, rows)
				require.NoError(t, err)
				require.Len(t, got, len(docs))
				for i, want := range docs {
					row := got[i]
					require.NotNil(t, row.Ptr)
					for field, text := range map[string]string{
						"string": row.Doc, "*string": *row.Ptr, "json.RawMessage": string(row.Raw),
						"[]byte": string(row.Bytes), "sql.NullString": row.Null.String, "sql.Scanner": row.Custom.text,
					} {
						// MySQL normalises a document it stores, so the
						// number may be written another way there.
						if testDB.name == "MySQL" {
							assert.JSONEq(t, want, text, field)
							continue
						}
						assert.Equal(t, want, text, field)
					}
				}
			})
		}
	}
}

type scannedJSON struct{ text string }

func (s *scannedJSON) Scan(src any) error {
	if b, ok := src.([]byte); ok {
		s.text = string(b)
	}
	return nil
}

// Every other field takes the document's value, without a detour through
// float64, and a map keeps what encoding/json makes of it.
func TestJSONColumnsReadIntoValues(t *testing.T) {
	type point struct {
		ID  int64           `json:"id"`
		Raw json.RawMessage `json:"raw"`
	}
	type values struct {
		Point   point           `db:"point"`
		Any     any             `db:"any_doc"`
		Map     map[string]any  `db:"map_doc"`
		Words   []string        `db:"words"`
		Digits  []string        `db:"digits"`
		Points  []point         `db:"points"`
		Big     int64           `db:"big"`
		Round   int             `db:"round"`
		Ratio   float64         `db:"ratio"`
		Yes     bool            `db:"yes"`
		NullInt sql.NullInt64   `db:"null_int"`
		NoDoc   *string         `db:"no_doc"`
		NoRaw   json.RawMessage `db:"no_doc_raw"`
		JNull   *string         `db:"json_null"`
		JNullS  map[string]any  `db:"json_null_map"`
	}
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.name != "PostgreSQL" {
			continue // the only driver that names a JSON column
		}
		t.Run(testDB.name, func(t *testing.T) {
			db := jsonReadTable(t, testDB, "JSONB")
			ctx := context.Background()
			rows, err := db.QueryRaw(ctx, `SELECT
				'{"id":9007199254740993,"raw":{"n":1.10}}'::json AS point,
				'{"a":[1,"b"]}'::jsonb AS any_doc, '{"a":[1,"b"]}'::jsonb AS map_doc,
				'["x","y"]'::jsonb AS words, '[1.10,9007199254740993]'::jsonb AS digits, '[{"id":9007199254740993}]'::jsonb AS points,
				'9007199254740993'::jsonb AS big, '1000000'::jsonb AS round, '0.25'::jsonb AS ratio,
				'true'::jsonb AS yes, '9007199254740993'::jsonb AS null_int,
				NULL::jsonb AS no_doc, NULL::json AS no_doc_raw,
				'null'::jsonb AS json_null, 'null'::jsonb AS json_null_map`)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[values](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 1)
			row := got[0]
			doc := map[string]any{"a": []any{float64(1), "b"}}
			assert.Equal(t, int64(9007199254740993), row.Point.ID)
			assert.JSONEq(t, `{"n":1.10}`, string(row.Point.Raw))
			assert.Contains(t, string(row.Point.Raw), "1.10")
			assert.Equal(t, doc, row.Any)
			assert.Equal(t, doc, row.Map)
			assert.Equal(t, []string{"x", "y"}, row.Words)
			assert.Equal(t, []string{"1.10", "9007199254740993"}, row.Digits)
			assert.Equal(t, int64(9007199254740993), row.Points[0].ID)
			assert.Equal(t, int64(9007199254740993), row.Big)
			assert.Equal(t, 1000000, row.Round)
			assert.InDelta(t, 0.25, row.Ratio, 0)
			assert.True(t, row.Yes)
			assert.Equal(t, sql.NullInt64{Int64: 9007199254740993, Valid: true}, row.NullInt)
			assert.Nil(t, row.NoDoc)
			assert.Nil(t, row.NoRaw)
			assert.Nil(t, row.JNull)
			assert.Nil(t, row.JNullS)
		})
	}
}

// A document is as forgiving as a column: each element of a list is read by the
// rules of its type, and a whole number may be written with a fraction.
func TestJSONColumnsReadByTheirFieldsRules(t *testing.T) {
	type counted struct {
		N   int   `json:"n"`
		Big int64 `json:"big"`
	}
	type embedded struct{ *v1.RowsAdapter }
	type row struct {
		Scanners []scannedJSON     `db:"scanners"`
		Bytes    [][]byte          `db:"bytes"`
		Raws     []json.RawMessage `db:"raws"`
		Ptrs     []*string         `db:"ptrs"`
		Nulls    []sql.NullInt64   `db:"nulls"`
		Ints     []int             `db:"ints"`
		Times    []time.Time       `db:"times"`
		Anys     []any             `db:"anys"`
		Nested   [][]string        `db:"nested"`
		Count    counted           `db:"count"`
		Counts   []counted         `db:"counts"`
		ByName   map[string]int    `db:"by_name"`
		Whole    int               `db:"whole"`
		Power    int               `db:"power"`
		Text     counted           `db:"text_doc"`
		TextList []string          `db:"text_list"`
		Any      any               `db:"any_doc"`
		Late     string            `db:"late"`
	}
	for _, testDB := range fluentMatrixDatabases() {
		if testDB.name != "PostgreSQL" {
			continue // the only driver that names a JSON column
		}
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			t.Cleanup(func() { db.Close() })
			ctx := context.Background()
			rows, err := db.QueryRaw(ctx, `SELECT
				'[{"id":1},7,"open"]'::jsonb AS scanners, '["open","shut"]'::jsonb AS bytes,
				'["a",2.00]'::jsonb AS raws, '["a",null,3]'::jsonb AS ptrs,
				'[9007199254740993,null,2.0]'::jsonb AS nulls, '[1.0,2,"3"]'::jsonb AS ints,
				'["2026-01-02T03:04:05Z"]'::jsonb AS times, '[1,"a",{"n":2}]'::jsonb AS anys,
				'[["a"],[1.10]]'::jsonb AS nested, '{"n":1.0,"big":9007199254740993}'::jsonb AS count,
				'[{"n":2.00,"big":9007199254740993}]'::jsonb AS counts, '{"a":2.00}'::jsonb AS by_name,
				'5.0'::jsonb AS whole, '1e3'::json AS power,
				to_jsonb('{"n":4}'::text) AS text_doc, to_jsonb('["a","b"]'::text) AS text_list,
				'7'::jsonb AS any_doc, NULL::jsonb AS late
				UNION ALL SELECT
				'[]', '[]', '[]', '[]', '[]', '[]', '[]', '[]', '[]', ' null ', '[]', '{}', '0', '0', '{}', '[]', NULL, '"x"'
				ORDER BY late NULLS FIRST`)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[row](ctx, embedded{rows})
			require.NoError(t, err)
			require.Len(t, got, 2)
			first, a, three := got[0], "a", "3"
			assert.Equal(t, []scannedJSON{{`{"id": 1}`}, {"7"}, {"open"}}, first.Scanners)
			assert.Equal(t, [][]byte{[]byte("open"), []byte("shut")}, first.Bytes)
			assert.Equal(t, []json.RawMessage{json.RawMessage(`"a"`), json.RawMessage("2.00")}, first.Raws)
			assert.Equal(t, []*string{&a, nil, &three}, first.Ptrs)
			assert.Equal(t, []sql.NullInt64{{Int64: 9007199254740993, Valid: true}, {}, {Int64: 2, Valid: true}}, first.Nulls)
			assert.Equal(t, []int{1, 2, 3}, first.Ints)
			assert.Equal(t, []time.Time{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, first.Times)
			assert.Equal(t, []any{float64(1), "a", map[string]any{"n": float64(2)}}, first.Anys)
			assert.Equal(t, [][]string{{"a"}, {"1.10"}}, first.Nested)
			assert.Equal(t, counted{N: 1, Big: 9007199254740993}, first.Count)
			assert.Equal(t, []counted{{N: 2, Big: 9007199254740993}}, first.Counts)
			assert.Equal(t, map[string]int{"a": 2}, first.ByName)
			assert.Equal(t, 5, first.Whole)
			assert.Equal(t, 1000, first.Power)
			assert.Equal(t, counted{N: 4}, first.Text)
			assert.Equal(t, []string{"a", "b"}, first.TextList)
			assert.InDelta(t, 7.0, first.Any, 0)
			assert.Empty(t, first.Late)
			second := got[1]
			assert.Equal(t, `"x"`, second.Late)
			assert.Nil(t, second.Any, "a NULL after a document")
			assert.Equal(t, []int{}, second.Ints)
			assert.Equal(t, counted{}, second.Count)

			when, err := scanJSONValue[time.Time](t, db, `"2026-01-02 03:04:05+00:00"`)
			require.NoError(t, err)
			assert.True(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Equal(when), when)
			null, err := scanJSONValue[string](t, db, ` null `)
			require.NoError(t, err)
			assert.Empty(t, null)
			// A number a float64 cannot hold exactly is not rounded.
			exact, err := scanJSONValue[int](t, db, `9007199254740993e0`)
			require.NoError(t, err)
			assert.Equal(t, 9007199254740993, exact)
			for _, doc := range []string{`1.5`, `1.5e0`, `4503599627370497.4e0`, `4503599627370497.4`, `1.00000000000000000001`} {
				_, err := scanJSONValue[int](t, db, doc)
				require.Error(t, err, doc)
			}
			_, err = scanJSONValue[[]int](t, db, `[1.5,2]`)
			require.Error(t, err)
			_, err = scanJSONValue[counted](t, db, `{"n":1.5}`)
			require.Error(t, err)
			_, err = scanJSONValue[[]string](t, db, `{"a":1}`)
			require.Error(t, err)
		})
	}
}

func scanJSONValue[V any](t *testing.T, db v1.DB, doc string) (V, error) {
	t.Helper()
	type value struct {
		V V `db:"v"`
	}
	rows, err := db.QueryRaw(context.Background(), "SELECT $1::text::json AS v", doc)
	require.NoError(t, err)
	got, err := v1.ScanRowsTo[value](context.Background(), rows)
	if err != nil {
		var none V
		return none, err
	}
	return got[0].V, nil
}

func jsonReadTable(t *testing.T, testDB fluentMatrixDB, columnType string) v1.DB {
	t.Helper()
	db := connectFluentMatrixDB(t, testDB)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS vessel_json_read")
	_, err := db.Exec(ctx, "CREATE TABLE vessel_json_read (id INTEGER, doc "+columnType+")")
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE vessel_json_read") })
	return db
}
