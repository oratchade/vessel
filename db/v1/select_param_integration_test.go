//go:build integration

package v1_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

func TestSelectedParamKeepsItsType(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY", "(1), (2)")
		rows, err := v1.NewFluentDB(db).Select("vessel_params", "id").
			ColumnExpr(cdt.Param(7), "level").ColumnExpr(cdt.Param("tag"), "kind").
			ColumnExpr(cdt.Param(1.5), "ratio").
			Where(cdt.In("id", v1.NewFluentDB(db).Select("vessel_params").ColumnExpr(cdt.Param(2), "").Subquery())).
			Get(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"2|7|tag|1.5"}, flatten(rows, "id", "level", "kind", "ratio"))
	})
}

// A parameter's type is that of the value the driver sends, whether Go holds it
// in a named type, behind a pointer or in a driver.Valuer.
func TestParamTypeSeesThroughGoTypes(t *testing.T) {
	type level int
	seven := 7
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_params", "id INTEGER PRIMARY KEY, n INTEGER", "(1, NULL)")
		for name, value := range map[string]any{
			"named": level(7), "pointer": &seven, "valuer": sql.NullInt64{Int64: 7, Valid: true},
		} {
			rows, err := v1.NewFluentDB(db).Select("vessel_params").ColumnExpr(cdt.Param(value), "bare").
				ColumnExpr(cdt.Coalesce(cdt.Param(nil), value), "coalesced").
				ColumnExpr(cdt.Max(cdt.Param(value)), "largest").Get(context.Background())
			require.NoError(t, err, name)
			assert.Equal(t, []string{"7|7|7"}, flatten(rows, "bare", "coalesced", "largest"), name)
		}
	})
}
