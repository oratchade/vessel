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

// An upsert adds the incoming row to the stored one, and keeps the newer of
// two versions, in single and bulk form.
func TestIncoming(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillTable(t, db, "vessel_counters", "id INTEGER PRIMARY KEY, hits INTEGER, version INTEGER, note VARCHAR(20)",
			"(1, 10, 5, 'old')", "(2, 20, 5, 'old')")
		counters := func() []string {
			return read(t, v1.NewFluentDB(db).Select("vessel_counters").OrderByAsc("id"), "id", "hits", "version", "note")
		}
		row := func(id, hits, version int) map[string]any {
			return map[string]any{"id": id, "hits": hits, "version": version, "note": "new"}
		}
		add := cdt.Compare(cdt.Col("vessel_counters.hits"), "+", cdt.Incoming("hits"))
		ctx := context.Background()

		_, err := v1.NewFluentDB(db).Insert().Into("vessel_counters").
			ValuesBulk([]map[string]any{row(1, 1, 1), row(3, 3, 3)}).
			OnConflict("id").DoUpdate("hits").DoUpdateSet(map[string]any{"hits": add}).Exec(ctx)
		if driver == "sqlserver" {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		assert.Equal(t, []string{"1|11|5|old", "2|20|5|old", "3|3|3|new"}, counters())

		// Portable "only when newer": every column keeps itself otherwise.
		newer := cdt.Compare(cdt.Incoming("version"), ">", cdt.Col("vessel_counters.version"))
		ifNewer := func(column string) cdt.Expression {
			return cdt.Case().When(newer, cdt.Incoming(column)).Else(cdt.Col("vessel_counters." + column))
		}
		for _, r := range []map[string]any{row(1, 0, 4), row(2, 0, 6)} {
			_, err = v1.NewFluentDB(db).Insert().Into("vessel_counters").Values(r).OnConflict("id").
				DoUpdateSet(map[string]any{
					"hits": ifNewer("hits"), "note": ifNewer("note"), "version": ifNewer("version"),
				}).Exec(ctx)
			require.NoError(t, err)
		}
		assert.Equal(t, []string{"1|11|5|old", "2|0|6|new", "3|3|3|new"}, counters())
		if driver == "mysql" {
			return
		}
		for _, r := range []map[string]any{row(1, 7, 4), row(3, 7, 4)} {
			_, err = v1.NewFluentDB(db).Insert().Into("vessel_counters").Values(r).OnConflict("id").
				DoUpdate("hits").UpdateWhere(newer).Exec(ctx)
			require.NoError(t, err)
		}
		assert.Equal(t, []string{"1|11|5|old", "2|0|6|new", "3|7|3|new"}, counters())
	})
}
