//go:build test

package builder_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// An Expression with its own arguments in SET, VALUES or an upsert's
// UpdateValues renders in place, and the placeholders after it continue
// from its last one.
func TestExpressionValuesCarryTheirArguments(t *testing.T) {
	plusTwo := cdt.Compare(cdt.Col("attempts"), "+", cdt.Param(2))
	for _, d := range rawExprDialects() {
		t.Run(d.name, func(t *testing.T) {
			t.Run("update", func(t *testing.T) {
				query, args, err := d.qb.Update("jobs", map[string]any{
					"attempts": plusTwo,
					"status":   "retry",
				}, nil, idIsOne(), nil)
				require.NoError(t, err)
				assert.Equal(t, d.expect(`UPDATE "jobs" SET "attempts" = "attempts" + $1, "status" = $2 WHERE "id" = $3;`), query)
				assert.Equal(t, []any{2, "retry", 1}, args)
			})
			t.Run("insert", func(t *testing.T) {
				query, args, err := d.qb.Insert("jobs", map[string]any{
					"a": cdt.Param("x"),
					"b": cdt.Compare(cdt.Param(1), "+", cdt.Param(2)),
					"c": 3,
				}, nil)
				require.NoError(t, err)
				assert.Equal(t, d.expect(`INSERT INTO "jobs" ("a", "b", "c") VALUES ($1, $2 + $3, $4);`), query)
				assert.Equal(t, []any{"x", 1, 2, 3}, args)
			})
			t.Run("inserts", func(t *testing.T) {
				query, args, err := d.qb.Inserts("jobs", []map[string]any{
					{"a": cdt.Compare(cdt.Param(1), "*", cdt.Param(2))},
					{"a": 3},
				}, nil)
				require.NoError(t, err)
				assert.Equal(t, d.expect(`INSERT INTO "jobs" ("a") VALUES ($1 * $2), ($3);`), query)
				assert.Equal(t, []any{1, 2, 3}, args)
			})
			if !d.upsert {
				return
			}
			t.Run("upsert", func(t *testing.T) {
				query, args, err := d.qb.Upsert("counters", map[string]any{"id": 7, "n": 1}, &options.UpsertOptions{
					ConflictColumns: []string{"id"},
					Action:          options.UpsertDoUpdate,
					UpdateValues:    map[string]any{"n": cdt.Compare(cdt.Col("n"), "+", cdt.Param(5))},
				}, nil)
				require.NoError(t, err)
				assert.Contains(t, query, d.expect(`"n" + $3`))
				assert.Equal(t, []any{7, 1, 5}, args)
			})
		})
	}
}

func TestExpressionValueErrorsReachTheCaller(t *testing.T) {
	for _, d := range rawExprDialects() {
		t.Run(d.name, func(t *testing.T) {
			_, _, err := d.qb.Update("jobs", map[string]any{"a": cdt.Col("not a name")}, nil, idIsOne(), nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), `column "a"`)
			assert.Contains(t, err.Error(), "is not an identifier")
		})
	}
}

func idIsOne() cdt.Condition { return cdt.NewExpr().Column("id").Op("=").Value(1) }

// A typed nil expression as a SET value or in the select list is an error,
// not a panic.
func TestTypedNilExpressionValuesAreErrors(t *testing.T) {
	var nilExpr *cdt.Expr
	for _, d := range rawExprDialects() {
		t.Run(d.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				_, _, err := d.qb.Update("jobs", map[string]any{"a": nilExpr}, nil, idIsOne(), nil)
				require.Error(t, err)
				_, _, err = d.qb.Select("jobs", []cdt.Expression{nilExpr}, nil, nil, nil)
				require.Error(t, err)
			})
		})
	}
}
