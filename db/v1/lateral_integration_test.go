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

func TestLateralJoin(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillRoutes(t, db)
		fdb := v1.NewFluentDB(db)
		best := fdb.Select("vessel_stops", "s.id", "s.points").As("s").Where(cdt.NewAnd().Conditions(
			cdt.Compare(cdt.Col("s.route_id"), "=", cdt.Col("r.id")), cmpr("s.points", ">", 5))).
			OrderByDesc("s.points").Limit(1).Subquery()
		q := func() *v1.SelectBuilder {
			return fdb.Select("vessel_routes").As("r").ColumnAs("r.id", "route").ColumnAs("best.id", "stop").
				Where(cmpr("r.total", "<", 35)).OrderByAsc("r.id")
		}
		if driver == "sqlite" {
			_, err := q().JoinLateral(best, "best").Get(context.Background())
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
			return
		}
		assert.Equal(t, []string{"1|2", "3|3"}, read(t, q().JoinLateral(best, "best"), "route", "stop"))
		assert.Equal(t, []string{"1|2", "2|NULL", "3|3"}, read(t, q().LeftJoinLateral(best, "best"), "route", "stop"))

		// The second query refers to the first.
		below := fdb.Select("vessel_stops").As("o").ColumnExpr(cdt.Count(cdt.Col("*")), "n").
			Where(cdt.Compare(cdt.Col("o.points"), "<", cdt.Col("best.points"))).Subquery()
		assert.Equal(t, []string{"1|2|2", "3|3|3"}, read(t, q().Column("below.n").JoinLateral(best, "best").
			JoinLateral(below, "below"), "route", "stop", "n"))

		// It reads the table the statement changes.
		points := fdb.Select("vessel_stops").As("x").ColumnExpr(cdt.Sum(cdt.Col("near.total")), "").
			JoinLateral(fdb.Select("vessel_routes", "n.total").As("n").
				Where(cdt.Compare(cdt.Col("n.id"), "=", cdt.Col("x.route_id"))).Subquery(), "near").Subquery()
		_, err := fdb.Update("vessel_routes").Set("total", points).Where(cmpr("id", "<", 3)).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"1|open|50", "2|open|50", "3|done|30", "4|done|40"}, routes(t, db))
	})
}
