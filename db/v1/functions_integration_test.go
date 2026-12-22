//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type functionRow struct {
	ID       int64  `db:"id"`
	State    string `db:"state"`
	Greatest *int64 `db:"greatest"`
	Least    *int64 `db:"least"`
	Floor    int64  `db:"floor"`
	First    int64  `db:"first"`
	Label    string `db:"label"`
}

// Case, Flag, CountIf, Coalesce, Greatest and Least give the same rows on all
// four databases: in the select list, in SET and as a sort key.
func TestConditionalFunctionsAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_function_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+
				" (id INTEGER, status VARCHAR(20), a INTEGER NULL, b INTEGER NULL, label VARCHAR(20) NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (id, status, a, b) VALUES "+
				"(1, 'done', NULL, NULL), (2, 'done', 2, 7), (3, 'in_progress', 5, NULL)")
			require.NoError(t, err)
			fdb := v1.NewFluentDB(db)

			_, err = fdb.Update(table).
				Set("label", cdt.Case().When(cdt.Compare(cdt.Col("a"), ">", 3), "big").
					Else(cdt.Coalesce(cdt.Col("label"), "small"))).
				Where(cdt.NewExpr().Column("id").Op(">").Value(0)).
				Exec(ctx)
			require.NoError(t, err)

			inProgress := cdt.Compare(cdt.Col("status"), "=", "in_progress")
			rows, err := fdb.Select(table, "id", "label").
				ColumnExpr(cdt.Case().When(cdt.Compare(cdt.Col("status"), "=", "done"), "finished").Else("open"), "state").
				ColumnExpr(cdt.Greatest(cdt.Col("a"), cdt.Col("b")), "greatest").
				ColumnExpr(cdt.Least(cdt.Col("a"), cdt.Col("b")), "least").
				ColumnExpr(cdt.Greatest(cdt.Col("a"), 3), "floor").
				ColumnExpr(cdt.Coalesce(cdt.Col("a"), cdt.Col("b"), 0), "first").
				OrderByExpr(cdt.Flag(inProgress), "DESC").OrderByAsc("id").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[functionRow](ctx, rows)
			require.NoError(t, err)
			p := func(n int64) *int64 { return &n }
			assert.Equal(t, []functionRow{
				{ID: 3, State: "open", Greatest: p(5), Least: p(5), Floor: 5, First: 5, Label: "big"},
				{ID: 1, State: "finished", Floor: 3, First: 0, Label: "small"},
				{ID: 2, State: "finished", Greatest: p(7), Least: p(2), Floor: 3, First: 2, Label: "small"},
			}, got)

			type countRow struct {
				Matching int64 `db:"matching"`
			}
			for want, where := range map[int64]cdt.Condition{
				2: cdt.NewExpr().Column("id").Op(">").Value(0),
				0: cdt.NewExpr().Column("id").Op(">").Value(100), // no rows: 0, not NULL
			} {
				rows, err = fdb.Select(table).
					ColumnExpr(cdt.CountIf(cdt.Compare(cdt.Col("a"), ">", 1)), "matching").
					Where(where).GetRaw(ctx)
				require.NoError(t, err)
				counts, err := v1.ScanRowsTo[countRow](ctx, rows)
				require.NoError(t, err)
				assert.Equal(t, []countRow{{want}}, counts)
			}
		})
	}
}

// Parameters alone must not turn a numeric comparison into a text comparison.
func TestBoundFunctionsAcrossDatabases(t *testing.T) {
	for _, td := range fluentMatrixDatabases() {
		t.Run(td.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, td)
			defer db.Close()
			ctx := context.Background()
			const table = "vessel_bound_functions"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (n INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (n) VALUES (1)")
			require.NoError(t, err)
			instant := time.Date(2025, 1, 5, 0, 5, 0, 0, time.UTC)
			for _, tc := range []struct {
				name string
				expr cdt.Expression
				want int
			}{
				{"null-safe", cdt.Flag(cdt.NullSafeEq(cdt.Param(1), nil)), 0},
				{"row", cdt.Flag(cdt.RowLess([]cdt.Expression{cdt.Param(2), cdt.Param(9)}, []any{10, nil})), 1},
				{"sum", cdt.Sum(cdt.Param(3)), 3},
				{"greatest", cdt.Greatest(2, 10, nil), 10},
				{"least", cdt.Least(2, 10, nil), 2},
				{"coalesce", cdt.Coalesce(nil, 12), 12},
				{"concat", cdt.Cast(cdt.Concat("1", 2), cdt.TypeInteger), 12},
				{"concat numbers", cdt.Cast(cdt.Concat(1, cdt.Param(2)), cdt.TypeInteger), 12},
				{"case", cdt.Case().When(cdt.Compare(cdt.Col("n"), "=", 1), 20).Else(0), 20},
				{"weekday", cdt.Extract(cdt.PartISODayOfWeek, cdt.Param(instant)), 7},
				{"hour", cdt.Extract(cdt.PartMinute, cdt.Truncate(cdt.UnitHour, cdt.Param(instant))), 0},
			} {
				t.Run(tc.name, func(t *testing.T) {
					rows, err := v1.NewFluentDB(db).Select(table).ColumnExpr(tc.expr, "v").GetRaw(ctx)
					require.NoError(t, err)
					defer rows.Close()
					require.True(t, rows.Next())
					var got int
					require.NoError(t, rows.Scan(&got))
					assert.Equal(t, tc.want, got)
				})
			}
		})
	}
}

// Greatest and Least compute a new value in SET and order rows, and a counter
// is raised from its own column (`n + 1`), on every database.
func TestFunctionsInSetAndOrderBy(t *testing.T) {
	type row struct {
		ID int64 `db:"id"`
		A  int64 `db:"a"`
		B  int64 `db:"b"`
		N  int64 `db:"n"`
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			const table = "vessel_function_set"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, a INTEGER, b INTEGER, n INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			fdb := v1.NewFluentDB(db)
			_, err = fdb.Insert().Into(table).ValuesBulk([]map[string]any{
				{"id": 1, "a": 1, "b": 9, "n": 0},
				{"id": 2, "a": 8, "b": 2, "n": 5},
				{"id": 3, "a": 4, "b": 3, "n": 7},
			}).Exec(ctx)
			require.NoError(t, err)

			ids := func(expr cdt.Expression) []int64 {
				t.Helper()
				rows, err := fdb.Select(table).OrderByExpr(expr, "ASC").GetRaw(ctx)
				require.NoError(t, err)
				got, err := v1.ScanRowsTo[row](ctx, rows)
				require.NoError(t, err)
				out := make([]int64, len(got))
				for i, r := range got {
					out[i] = r.ID
				}
				return out
			}
			assert.Equal(t, []int64{3, 2, 1}, ids(cdt.Greatest(cdt.Col("a"), cdt.Col("b"))))
			assert.Equal(t, []int64{1, 2, 3}, ids(cdt.Least(cdt.Col("a"), cdt.Col("b"))))

			_, err = fdb.Update(table).
				Set("a", cdt.Greatest(cdt.Col("a"), 5)).
				Set("b", cdt.Least(cdt.Col("b"), 2)).
				Set("n", cdt.Compare(cdt.Col("n"), "+", 1)).
				Where(cdt.Compare(cdt.Col("id"), "<", 3)).
				Exec(ctx)
			require.NoError(t, err)
			rows, err := fdb.Select(table).OrderByAsc("id").GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[row](ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, []row{{1, 5, 2, 1}, {2, 8, 2, 6}, {3, 4, 3, 7}}, got)
		})
	}
}
