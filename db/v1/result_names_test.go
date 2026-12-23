//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// Only what is sure to fail is refused for its column names.
func TestColumnNamesNotRefused(t *testing.T) {
	for _, database := range []string{"postgres", "mysql", "sqlite", "mssql"} {
		db := rendererFor(database)
		twice := db.Select("jobs", "id", "id")
		for name, q := range map[string]querier{
			"two stars": db.SelectFrom(db.Select("jobs", "j.*", "o.*").As("j").
				InnerJoinOn("owners", "o", eq("o.job", cdt.Col("j.id"))).Subquery(), "q"),
			"raw":              db.SelectFrom(db.Select("jobs").ColumnRaw("MIN(id) AS a").ColumnRaw("MAX(id) AS b").Subquery(), "q"),
			"in a nested list": db.SelectFrom(db.Select("jobs", "id").Where(cdt.Exists(twice.Subquery())).Subquery(), "q"),
			"named by the list": db.Select("q").WithRecursive(
				options.CTE{Name: "q", Columns: []string{"a", "b"}, Query: twice.Subquery()}),
		} {
			_, _, err := q.Query()
			require.NoError(t, err, "%s on %s", name, database)
		}
		if database == "mysql" { // which names them after their text
			_, _, err := db.SelectFrom(db.Select("jobs").ColumnExpr(cdt.Min(cdt.Col("id")), "").
				ColumnExpr(cdt.Max(cdt.Col("id")), "").Subquery(), "q").Query()
			require.NoError(t, err)
		}
	}
}

// An inner With hides the outer one of the same name.
func TestWithInsideAWithOfItsName(t *testing.T) {
	for _, database := range []string{"postgres", "mysql", "sqlite"} {
		db := rendererFor(database)
		of := func(q *v1.SelectBuilder) *v1.SelectBuilder { return q.With("a", db.Select("c", "id").Subquery()) }
		for name, inner := range map[string]*v1.SelectBuilder{
			"read":        of(db.Select("a", "id")),
			"read deeper": of(db.Select("b", "id")).Where(cdt.In("id", db.Select("a", "id").Subquery())),
		} {
			_, _, err := db.Select("a").With("a", inner.Subquery()).Query()
			require.NoError(t, err, "%s on %s", name, database)
		}
		tree := v1.Recursive("a", []string{"id"}, db.Select("c", "id").Subquery(),
			db.Select("c", "c.id").InnerJoinOn("a", "up", eq("up.id", cdt.Col("c.parent"))).Subquery())
		_, _, err := db.Select("a").With("a", db.Select("a", "id").WithRecursive(tree).Subquery()).Query()
		require.NoError(t, err, "recursive on %s", database)
		early := db.Select("b", "id").With("b", db.Select("a", "id").Subquery()).With("a", db.Select("c", "id").Subquery())
		_, _, err = db.Select("a").With("a", early.Subquery()).Query()
		if database == "sqlite" { // b still means the outer one
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		} else {
			require.NoError(t, err, database)
		}
		outer := db.Select("b", "id").With("b", db.Select("a", "id").Subquery())
		_, _, err = db.Select("a").With("a", outer.Subquery()).Query()
		if database == "sqlite" {
			require.ErrorIs(t, err, cdt.ErrUnsupportedFeature)
		} else {
			require.NoError(t, err, database)
		}
	}
}
