//go:build integration

package v1_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// haversine is the great-circle distance in meters, as kavemba-api computes it
// in SQL between two fixes.
func haversine(lat1, lon1, lat2, lon2 cdt.Expression) cdt.Expression {
	half := func(a, b cdt.Expression) cdt.Expression {
		return cdt.Power(cdt.Sin(cdt.Compare(cdt.Radians(cdt.Compare(b, "-", a)), "/", cdt.RawExpr("2"))), 2)
	}
	cosines := cdt.Compare(cdt.Cos(cdt.Radians(lat1)), "*", cdt.Cos(cdt.Radians(lat2)))
	a := cdt.Compare(half(lat1, lat2), "+", cdt.Compare(cosines, "*", half(lon1, lon2)))
	return cdt.Compare(cdt.RawExpr("2 * 6371000"), "*", cdt.Asin(cdt.Sqrt(a)))
}

func haversineGo(lat1, lon1, lat2, lon2 float64) float64 {
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	a := math.Pow(math.Sin(rad(lat2-lat1)/2), 2) + math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Pow(math.Sin(rad(lon2-lon1)/2), 2)
	return 2 * 6371000 * math.Asin(math.Sqrt(a))
}

type mathRow struct {
	ID       int64    `db:"id"`
	Distance float64  `db:"distance"`
	Radians  float64  `db:"radians"`
	Cube     float64  `db:"cube"`
	Abs      int64    `db:"abs"`
	Sqrt     *float64 `db:"sqrt"`
	Asin     *float64 `db:"asin"`
}

// The haversine distance agrees with Go's on all four databases, integer
// arguments compute in floating point, and Sqrt and Asin are NULL out of
// their domain instead of failing the query on some databases.
func TestNumericFunctionsAcrossDatabases(t *testing.T) {
	points := [][4]float64{
		{0, 0, 1, 0},                            // one degree of latitude
		{48.8566, 2.3522, 51.5074, -0.1278},     // Paris to London
		{-33.8688, 151.2093, 35.6762, 139.6503}, // Sydney to Tokyo
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_math_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, lat1 DOUBLE PRECISION, lon1 DOUBLE PRECISION, "+
				"lat2 DOUBLE PRECISION, lon2 DOUBLE PRECISION, deg INTEGER, n INTEGER)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			rows := make([]map[string]any, len(points))
			for i, p := range points {
				rows[i] = map[string]any{
					"id": i + 1, "lat1": p[0], "lon1": p[1], "lat2": p[2], "lon2": p[3],
					"deg": 180, "n": []int{-3, 4, -1}[i],
				}
			}
			_, err = v1.NewFluentDB(db).Insert().Into(table).ValuesBulk(rows).Exec(ctx)
			require.NoError(t, err)

			col := cdt.Col
			raw, err := v1.NewFluentDB(db).Select(table, "id").
				ColumnExpr(haversine(col("lat1"), col("lon1"), col("lat2"), col("lon2")), "distance").
				ColumnExpr(cdt.Radians(col("deg")), "radians").
				ColumnExpr(cdt.Power(col("n"), 3), "cube").
				ColumnExpr(cdt.Abs(col("n")), "abs").
				ColumnExpr(cdt.Sqrt(col("n")), "sqrt").
				ColumnExpr(cdt.Asin(col("n")), "asin").
				OrderByAsc("id").GetRaw(ctx)
			require.NoError(t, err)
			got, err := v1.ScanRowsTo[mathRow](ctx, raw)
			require.NoError(t, err)
			require.Len(t, got, len(points))
			for i, p := range points {
				assert.InDelta(t, haversineGo(p[0], p[1], p[2], p[3]), got[i].Distance, 1e-3, "distance %d", i+1)
				assert.InDelta(t, math.Pi, got[i].Radians, 1e-12)
			}
			assert.InDelta(t, 111194.93, got[0].Distance, 0.01)
			p := func(f float64) *float64 { return &f }
			for i, want := range []struct {
				cube       float64
				abs        int64
				sqrt, asin *float64
			}{
				{-27, 3, nil, nil},
				{64, 4, p(2), nil},
				{-1, 1, nil, p(-math.Pi / 2)},
			} {
				assert.InDelta(t, want.cube, got[i].Cube, 1e-9)
				assert.Equal(t, want.abs, got[i].Abs)
				for name, pair := range map[string][2]*float64{"sqrt": {want.sqrt, got[i].Sqrt}, "asin": {want.asin, got[i].Asin}} {
					if pair[0] == nil {
						assert.Nil(t, pair[1], "%s of row %d", name, i+1)
					} else if assert.NotNil(t, pair[1], "%s of row %d", name, i+1) {
						assert.InDelta(t, *pair[0], *pair[1], 1e-12, "%s of row %d", name, i+1)
					}
				}
			}
		})
	}
}
