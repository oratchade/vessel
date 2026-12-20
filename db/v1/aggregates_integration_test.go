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

type aggregateRow struct {
	Tenant string  `db:"tenant"`
	Total  int64   `db:"total"`
	Least  int64   `db:"least"`
	Most   int64   `db:"most"`
	Mean   float64 `db:"mean"`
	Roles  int64   `db:"roles"`
	Joined *string `db:"joined"`
}

// The aggregates give the same values on all four databases, the string
// aggregation in its requested order, skipping NULLs, NULL over no rows, and
// whole past MySQL's default 1024-byte cut.
func TestAggregatesAcrossDatabases(t *testing.T) {
	long := strings.Repeat("x", 600)
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_aggregate_probe"
			text := "VARCHAR(700)"
			if testDB.name == "MSSQL" {
				text = "NVARCHAR(700)"
			}
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (tenant VARCHAR(10), role "+text+" NULL, km INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = v1.NewFluentDB(db).Insert().Into(table).ValuesBulk([]map[string]any{
				{"tenant": "t1", "role": "admin", "km": 10},
				{"tenant": "t1", "role": "viewer", "km": 20},
				{"tenant": "t1", "role": nil, "km": 1},
				{"tenant": "t2", "role": "owner", "km": 5},
				{"tenant": "t3", "role": long + "a", "km": 1},
				{"tenant": "t3", "role": long + "b", "km": 1},
			}).Exec(ctx)
			require.NoError(t, err)

			agg := func(sel *v1.SelectBuilder) *v1.SelectBuilder {
				return sel.
					ColumnExpr(cdt.Sum(cdt.Col("km")), "total").
					ColumnExpr(cdt.Min(cdt.Col("km")), "least").
					ColumnExpr(cdt.Max(cdt.Col("km")), "most").
					ColumnExpr(cdt.Avg(cdt.Col("km")), "mean").
					ColumnExpr(cdt.CountDistinct(cdt.Col("role")), "roles").
					ColumnExpr(cdt.StringAgg(cdt.Col("role"), ", ").OrderBy(cdt.Col("role"), "DESC"), "joined")
			}
			rows, err := agg(v1.NewFluentDB(db).Select(table, "tenant")).GroupBy("tenant").OrderByAsc("tenant").GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[aggregateRow](ctx, rows)
			require.NoError(t, err)
			require.Len(t, got, 3)
			s := func(v string) *string { return &v }
			assert.Equal(t, aggregateRow{"t1", 31, 1, 20, got[0].Mean, 2, s("viewer, admin")}, got[0])
			assert.InDelta(t, 31.0/3, got[0].Mean, 1e-9)
			assert.Equal(t, aggregateRow{"t2", 5, 5, 5, 5, 1, s("owner")}, got[1])
			assert.Equal(t, s(long+"b, "+long+"a"), got[2].Joined)

			rows, err = v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.StringAgg(cdt.Col("role"), ", "), "joined").
				Where(cdt.NewExpr().Column("tenant").Op("=").Value("none")).GetRaw(ctx)
			require.NoError(t, err)
			none, err := v1.ScanRowsTo[struct {
				Joined *string `db:"joined"`
			}](ctx, rows)
			require.NoError(t, err)
			require.Len(t, none, 1)
			assert.Nil(t, none[0].Joined)

			_, err = db.Exec(ctx, "INSERT INTO "+table+" (tenant, role, km) VALUES ('t2', 'first', NULL)")
			require.NoError(t, err)
			rows, err = v1.NewFluentDB(db).Select(table).
				ColumnExpr(cdt.StringAgg(cdt.Col("role"), ",").OrderBy(cdt.Col("km"), "ASC"), "joined").
				Where(cdt.Compare(cdt.Col("tenant"), "=", "t2")).GetRaw(ctx)
			require.NoError(t, err)
			defer rows.Close()
			require.True(t, rows.Next())
			var joined string
			require.NoError(t, rows.Scan(&joined))
			assert.Equal(t, "first,owner", joined)
		})
	}
}
