//go:build integration

package v1_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

type groupRow struct {
	Bucket int64 `db:"bucket"`
	Trips  int64 `db:"trips"`
}

// An expression that binds a value, selected and grouped by, runs on every
// database that can group by it, and is refused before the query runs on
// MySQL, which cannot.
func TestGroupByASelectedExpressionThatBindsValues(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_group_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (km INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (km) VALUES (1), (1), (2)")
			require.NoError(t, err)

			bucket := func() cdt.Expression { return cdt.Compare(cdt.Col("km"), "+", cdt.Param(100)) }
			rows, err := v1.NewFluentDB(db).Select(table).
				ColumnExpr(bucket(), "bucket").ColumnExpr(cdt.RawExpr("COUNT(*)"), "trips").
				GroupByExpr(bucket()).OrderByAsc("bucket").GetRaw(ctx)
			if testDB.name == "MySQL" {
				require.True(t, errors.Is(err, cdt.ErrUnsupportedFeature), "got %v", err)
				return
			}
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[groupRow](ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, []groupRow{{101, 2}, {102, 1}}, got)
			rows, err = v1.NewFluentDB(db).Select(table).
				ColumnExpr(bucket(), "bucket").ColumnExpr(cdt.RawExpr("COUNT(*)"), "trips").
				Where(cdt.Compare(cdt.Col("km"), ">", 0)).
				GroupByExpr(bucket()).Having(cdt.Compare(cdt.RawExpr("COUNT(*)"), ">", 1)).
				OrderByExpr(bucket(), "ASC").Limit(1).GetRaw(ctx)
			require.NoError(t, err)
			got, err = v1.ScanRowsTo[groupRow](ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, []groupRow{{101, 2}}, got)

			rows, err = v1.NewFluentDB(db).Select(table).
				ColumnExpr(bucket(), "bucket").ColumnExpr(cdt.RawExpr("COUNT(*)"), "trips").
				GroupByExpr(bucket()).Having(cdt.Compare(cdt.RawExpr("COUNT(*)"), ">", 0)).
				OrderByNulls(cdt.Col("bucket"), v1.AscDirection, v1.NullsLast).GetRaw(ctx)
			require.NoError(t, err)
			got, err = v1.ScanRowsTo[groupRow](ctx, rows)
			require.NoError(t, err)
			assert.Equal(t, []groupRow{{101, 2}, {102, 1}}, got)
		})
	}
}
