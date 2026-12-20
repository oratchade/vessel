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

// OrderByNulls places NULLs the same way on all four databases, whose own
// placements differ, in both directions and on an expression that binds a
// value.
func TestOrderByNullsAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_order_nulls_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, done INTEGER NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (id, done) VALUES (1, 20), (2, NULL), (3, 10), (4, NULL), (5, 30)")
			require.NoError(t, err)

			done := cdt.Col("done")
			for name, tc := range map[string]struct {
				key       cdt.Expression
				direction string
				nulls     string
				want      []int64
			}{
				"asc nulls first":  {done, v1.AscDirection, v1.NullsFirst, []int64{2, 4, 3, 1, 5}},
				"asc nulls last":   {done, v1.AscDirection, v1.NullsLast, []int64{3, 1, 5, 2, 4}},
				"desc nulls first": {done, v1.DescDirection, v1.NullsFirst, []int64{2, 4, 5, 1, 3}},
				"desc nulls last":  {done, v1.DescDirection, v1.NullsLast, []int64{5, 1, 3, 2, 4}},
				"expression":       {cdt.Compare(done, "-", cdt.Param(15)), v1.DescDirection, v1.NullsLast, []int64{5, 1, 3, 2, 4}},
			} {
				rows, err := v1.NewFluentDB(db).Select(table, "id").
					OrderByNulls(tc.key, tc.direction, tc.nulls).OrderByAsc("id").GetRaw(ctx)
				require.NoError(t, err, name)
				got, err := v1.ScanRowsTo[struct {
					ID int64 `db:"id"`
				}](ctx, rows)
				require.NoError(t, err, name)
				ids := make([]int64, len(got))
				for i, r := range got {
					ids[i] = r.ID
				}
				assert.Equal(t, tc.want, ids, name)
			}
		})
	}
}

// A NULLs-placed key may name a select-list alias, as a plain ORDER BY key
// may: MSSQL accepts an alias only as a bare ORDER BY item, not inside the
// CASE key vessel adds there.
func TestOrderByNullsOnAnAliasAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_order_alias_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, done INTEGER NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (id, done) VALUES (1, 20), (2, NULL), (3, 10), (4, NULL), (5, 30)")
			require.NoError(t, err)

			rows, err := v1.NewFluentDB(db).Select(table, "id").
				ColumnExpr(cdt.Compare(cdt.Col("done"), "-", cdt.Param(15)), "late").
				OrderByNulls(cdt.Col("late"), v1.DescDirection, v1.NullsLast).OrderByAsc("id").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[struct {
				ID   int64  `db:"id"`
				Late *int64 `db:"late"`
			}](ctx, rows)
			require.NoError(t, err)
			ids := make([]int64, len(got))
			for i, r := range got {
				ids[i] = r.ID
			}
			assert.Equal(t, []int64{5, 1, 3, 2, 4}, ids)
		})
	}
}
