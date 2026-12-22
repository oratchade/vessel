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

type windowRow struct {
	Session int64  `db:"session"`
	T       int64  `db:"t"`
	RN      int64  `db:"rn"`
	Prev    *int64 `db:"prev"`
	Next    *int64 `db:"next"`
	First   int64  `db:"first"`
	Running int64  `db:"running"`
	Points  int64  `db:"points"`
	Rank    int64  `db:"rnk"`
}

// Window functions give the same rows on all four databases: numbering,
// previous and next values, the first value, a running sum, a partition count
// and a rank with ties.
func TestWindowFunctionsAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_window_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (session INTEGER, t INTEGER, lat INTEGER, km INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (session, t, lat, km) VALUES "+
				"(1, 2, 20, 5), (2, 1, 40, 2), (1, 3, 30, 7), (1, 1, 10, 5), (2, 2, 50, 9)")
			require.NoError(t, err)

			session, lat := cdt.Col("session"), cdt.Col("lat")
			byTime := cdt.NewWindow().PartitionBy(session).OrderBy(cdt.Col("t"), "ASC")
			rows, err := v1.NewFluentDB(db).Select(table, "session", "t").
				ColumnExpr(cdt.Over(cdt.RowNumber(), byTime), "rn").
				ColumnExpr(cdt.Over(cdt.Lag(lat), byTime), "prev").
				ColumnExpr(cdt.Over(cdt.Lead(lat), byTime), "next").
				ColumnExpr(cdt.Over(cdt.FirstValue(lat), byTime), "first").
				ColumnExpr(cdt.Over(cdt.Sum(cdt.Col("km")), byTime), "running").
				ColumnExpr(cdt.Over(cdt.Count(cdt.Col("*")), cdt.NewWindow().PartitionBy(session)), "points").
				ColumnExpr(cdt.Over(cdt.Rank(), cdt.NewWindow().PartitionBy(session).OrderBy(cdt.Col("km"), "ASC")), "rnk").
				OrderByAsc("session").OrderByAsc("t").
				GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[windowRow](ctx, rows)
			require.NoError(t, err)
			p := func(n int64) *int64 { return &n }
			assert.Equal(t, []windowRow{
				{Session: 1, T: 1, RN: 1, Next: p(20), First: 10, Running: 5, Points: 3, Rank: 1},
				{Session: 1, T: 2, RN: 2, Prev: p(10), Next: p(30), First: 10, Running: 10, Points: 3, Rank: 1},
				{Session: 1, T: 3, RN: 3, Prev: p(20), First: 10, Running: 17, Points: 3, Rank: 3},
				{Session: 2, T: 1, RN: 1, Next: p(50), First: 40, Running: 2, Points: 2, Rank: 1},
				{Session: 2, T: 2, RN: 2, Prev: p(40), First: 40, Running: 11, Points: 2, Rank: 2},
			}, got)

			_, err = db.Exec(ctx, "INSERT INTO "+table+" (session, t, lat, km) VALUES (1, NULL, 99, 0)")
			require.NoError(t, err)
			for name, expr := range map[string]cdt.Expression{
				"null first":  cdt.Over(cdt.FirstValue(lat), byTime),
				"bound lag":   cdt.Over(cdt.Lag(cdt.Param(99)), byTime),
				"bound lead":  cdt.Over(cdt.Lead(cdt.Param(99)), byTime),
				"bound value": cdt.Over(cdt.FirstValue(cdt.Param(99)), byTime),
				"bound order": cdt.Over(cdt.FirstValue(lat), cdt.NewWindow().OrderBy(cdt.Param(1), "ASC").OrderBy(lat, "DESC")),
				"bound key":   cdt.Over(cdt.FirstValue(lat), cdt.NewWindow().PartitionBy(cdt.Param(1)).OrderBy(cdt.Col("lat"), "DESC")),
			} {
				t.Run(name, func(t *testing.T) {
					rows, err := v1.NewFluentDB(db).Select(table).ColumnExpr(expr, "v").
						Where(cdt.Compare(session, "=", 1)).OrderByAsc("lat").GetRaw(ctx)
					require.NoError(t, err)
					defer rows.Close()
					require.True(t, rows.Next())
					var v int
					require.NoError(t, rows.Scan(&v))
					assert.Equal(t, 99, v)
				})
			}
		})
	}
}
