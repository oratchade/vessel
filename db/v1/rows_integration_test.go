//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type keysetRow struct {
	T  int64 `db:"t"`
	ID int64 `db:"id"`
}

// Paging a keyset with RowLess and RowGreater visits every row once, in the
// expected order, on all four databases; MSSQL runs the expansion.
func TestRowComparisonKeysetPagesAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_keyset_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (t INTEGER NOT NULL, id INTEGER NOT NULL, n INTEGER NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (t, id, n) VALUES "+
				"(3, 1, 1), (3, 2, 1), (2, 5, NULL), (2, 3, 2), (2, 4, 2), (1, 6, 3), (1, 7, 3)")
			require.NoError(t, err)

			nulls := "" // the database's own placement, unless set
			page := func(keys []string, dir string, after cdt.Condition, limit int) []keysetRow {
				s := v1.NewFluentDB(db).Select(table, "t", "id")
				if after != nil {
					s = s.Where(after)
				}
				for _, k := range keys {
					s = s.OrderByNulls(cdt.Col(k), dir, nulls)
				}
				if limit > 0 {
					s = s.Limit(limit)
				}
				rows, err := s.GetRaw(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[keysetRow](ctx, rows)
				require.NoError(t, err)
				return got
			}
			walk := func(keys []string, dir string, next func(keysetRow) cdt.Condition) []int64 {
				var ids []int64
				var after cdt.Condition
				for range 10 {
					rows := page(keys, dir, after, 2)
					if len(rows) == 0 {
						return ids
					}
					for _, r := range rows {
						ids = append(ids, r.ID)
					}
					after = next(rows[len(rows)-1])
				}
				t.Fatal("paging did not end")
				return nil
			}
			keys := []string{"t", "id"}
			cols := cdt.Cols(keys...)

			assert.Equal(t, []int64{2, 1, 5, 4, 3, 7, 6}, walk(keys, v1.DescDirection, func(r keysetRow) cdt.Condition {
				return cdt.RowLess(cols, []any{r.T, r.ID})
			}), "descending")
			assert.Equal(t, []int64{6, 7, 3, 4, 5, 1, 2}, walk(keys, v1.AscDirection, func(r keysetRow) cdt.Condition {
				return cdt.RowGreater(cols, []any{r.T, r.ID})
			}), "ascending")

			ids := func(rows []keysetRow) []int64 {
				out := make([]int64, len(rows))
				for i, r := range rows {
					out[i] = r.ID
				}
				return out
			}
			assert.Equal(t, []int64{4, 3, 7, 6}, ids(page(keys, v1.DescDirection, cdt.RowLessOrEqual(cols, []any{2, 4}), 0)))
			assert.Equal(t, []int64{4, 5, 1, 2}, ids(page(keys, v1.AscDirection, cdt.RowGreaterOrEqual(cols, []any{2, 4}), 0)))

			// Why keyset columns must be NOT NULL: on a nullable key sorted
			// with NULLs last, the row whose key is NULL (id 5) comes after the
			// last cursor, and comparing with it is unknown: it is on no page.
			nulls = v1.NullsLast
			got := walk([]string{"n", "id"}, v1.AscDirection, func(r keysetRow) cdt.Condition {
				var n int64
				for _, row := range []struct{ id, n int64 }{{1, 1}, {2, 1}, {3, 2}, {4, 2}, {6, 3}, {7, 3}} {
					if row.id == r.ID {
						n = row.n
					}
				}
				return cdt.RowGreater(cdt.Cols("n", "id"), []any{n, r.ID})
			})
			assert.NotContains(t, got, int64(5), "a NULL key is skipped")
			assert.Len(t, got, 6)
		})
	}
}
