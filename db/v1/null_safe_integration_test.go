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

// NullSafeEq and NullSafeNotEq treat NULL as a value on all four databases:
// NULL/NULL, NULL/value and value/value, against a bound value (nil included)
// and against another column.
func TestNullSafeComparisonAcrossDatabases(t *testing.T) {
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_null_safe_probe"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, a INTEGER NULL, b INTEGER NULL)")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			_, err = db.Exec(ctx, "INSERT INTO "+table+" (id, a, b) VALUES (1, NULL, NULL), (2, 1, 1), (3, 2, NULL), (4, NULL, 5)")
			require.NoError(t, err)

			a, b := cdt.Col("a"), cdt.Col("b")
			for name, tc := range map[string]struct {
				where cdt.Condition
				want  []int64
			}{
				"a = NULL":           {cdt.NullSafeEq(a, nil), []int64{1, 4}},
				"a = 1":              {cdt.NullSafeEq(a, 1), []int64{2}},
				"a <> NULL":          {cdt.NullSafeNotEq(a, nil), []int64{2, 3}},
				"a <> 1":             {cdt.NullSafeNotEq(a, 1), []int64{1, 3, 4}},
				"a = b":              {cdt.NullSafeEq(a, b), []int64{1, 2}},
				"a <> b":             {cdt.NullSafeNotEq(a, b), []int64{3, 4}},
				"a = NULL and b = 5": {cdt.NewAnd().Conditions(cdt.NullSafeEq(a, nil), cdt.NullSafeEq(b, 5)), []int64{4}},
			} {
				rows, err := v1.NewFluentDB(db).Select(table, "id").Where(tc.where).OrderByAsc("id").GetRaw(ctx)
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
