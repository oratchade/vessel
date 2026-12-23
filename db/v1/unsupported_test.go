//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// What a database cannot do is refused with one error, so a caller that runs
// on several can test for it.
func TestUnsupportedStatementsAreRecognisable(t *testing.T) {
	upsert := func(db *v1.FluentDB) *v1.InsertBuilder {
		return db.Insert().Into("t").Set("id", 1).Set("n", 2).OnConflict("id").DoUpdate("n")
	}
	for name, test := range map[string]struct {
		database string
		build    func(db *v1.FluentDB) querier
	}{
		"upsert": {"mssql", func(db *v1.FluentDB) querier { return upsert(db) }},
		"conflict predicate": {"mysql", func(db *v1.FluentDB) querier {
			return upsert(db).UpdateWhere(cdt.IsNull("t.n"))
		}},
		"bound conflict target": {"sqlite", func(db *v1.FluentDB) querier {
			return upsert(db).TargetWhere(eq("n", 1))
		}},
		"limited delete": {"postgres", func(db *v1.FluentDB) querier {
			return db.Delete().From("t").Where(eq("id", 1)).Limit(1)
		}},
		"limited joined update": {"mysql", func(db *v1.FluentDB) querier {
			return db.Update("t").Set("n", 1).Join(cdt.Join{
				Table: "u", Type: "INNER", On: eq("u.id", cdt.Col("t.id")),
			}).
				Where(eq("t.id", 1)).Limit(1)
		}},
	} {
		_, _, err := test.build(rendererFor(test.database)).Query()
		require.ErrorIs(t, err, cdt.ErrUnsupportedFeature, name)
	}
}
