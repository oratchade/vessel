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

// Collate decides how a comparison and a case mapping read text, whatever the
// column's own collation, for columns and bound values.
func TestCollateAcrossDatabases(t *testing.T) {
	exact := map[string]string{
		"SQLite": "BINARY", "MySQL": "utf8mb4_bin", "PostgreSQL": "C", "MSSQL": "Latin1_General_BIN2",
	}
	folding := map[string]string{
		"SQLite": "NOCASE", "MySQL": "utf8mb4_0900_as_ci", "MSSQL": "Latin1_General_CI_AS",
	}
	for _, testDB := range fluentMatrixDatabases() {
		t.Run(testDB.name, func(t *testing.T) {
			db := connectFluentMatrixDB(t, testDB)
			defer db.Close()
			ctx := context.Background()
			table := "vessel_collate"
			_, _ = db.Exec(ctx, "DROP TABLE IF EXISTS "+table)
			text := "VARCHAR(20)"
			if testDB.name == "MSSQL" {
				text = "NVARCHAR(20)" // VARCHAR holds no É under every collation
			}
			_, err := db.Exec(ctx, "CREATE TABLE "+table+" (id INTEGER, name "+text+")")
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(context.Background(), "DROP TABLE "+table) })
			fdb := v1.NewFluentDB(db)
			for i, name := range []string{"Ann", "ann", "École"} {
				_, err := fdb.Insert().Into(table).Values(map[string]any{"id": i, "name": name}).Exec(ctx)
				require.NoError(t, err)
			}
			count := func(where cdt.Condition) int64 {
				n, err := fdb.Select(table).Where(where).Count(ctx)
				require.NoError(t, err)
				return n
			}
			name := cdt.Col("name")
			assert.EqualValues(t, 1, count(cdt.Compare(cdt.Collate(name, exact[testDB.name]), "=", "ann")))
			assert.EqualValues(t, 1, count(cdt.Compare(name, "=", cdt.Collate(cdt.Param("ann"), exact[testDB.name]))))
			if ci := folding[testDB.name]; ci != "" {
				assert.EqualValues(t, 2, count(cdt.Compare(cdt.Collate(name, ci), "=", "ann")))
				ann := cdt.Collate(cdt.Param("ann"), ci)
				assert.EqualValues(t, 2, count(cdt.In("name", ann)))
				assert.EqualValues(t, 3, count(cdt.In("name", ann, "École")))
				assert.EqualValues(t, 1, count(cdt.NotIn("name", ann, "bob")))
				assert.EqualValues(t, 0, count(cdt.NotIn("name", ann, nil)), "nothing is known not to be NULL")
				return
			}
			// On PostgreSQL the collation also decides what LOWER folds: C folds
			// ASCII alone, so a database in that locale misses the accented name.
			lower := func(collation string) cdt.Condition {
				return cdt.Compare(cdt.Lower(cdt.Collate(name, collation)), "=", cdt.Lower(cdt.Collate(cdt.Param("école"), collation)))
			}
			assert.EqualValues(t, 0, count(lower("C")))
			assert.EqualValues(t, 1, count(lower("und-x-icu")))
		})
	}
}

func TestCollateLongList(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlite" {
			return
		}
		fillTable(t, db, "long_list", "name TEXT", "('Ann')", "('Bob')", "(NULL)")
		fdb := v1.NewFluentDB(db)
		values := make([]any, 1100)
		for i := range values {
			values[i] = cdt.Collate(cdt.Param("absent"), "NOCASE")
		}
		values[len(values)-1] = cdt.Collate(cdt.Param("ann"), "NOCASE")
		names := func(cond cdt.Condition) []string {
			return read(t, fdb.Select("long_list", "name").Where(cond), "name")
		}
		assert.Equal(t, []string{"Ann"}, names(cdt.In("name", values...)))
		assert.Equal(t, []string{"Bob"}, names(cdt.NotIn("name", values...)))
		values[0] = nil
		assert.Empty(t, names(cdt.NotIn("name", values...)))
	})
}

func TestCollatePreservesListAffinity(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlite" {
			return
		}
		fillTable(t, db, "list_values", "label TEXT, n INTEGER", "('01', 1)", "('1', 1)", "('Ann', 2)")
		fdb := v1.NewFluentDB(db)
		labels := func(cond cdt.Condition) []string {
			return read(t, fdb.Select("list_values", "label").Where(cond).OrderByAsc("label"), "label")
		}
		n := cdt.Col("n")
		ann := cdt.Collate(cdt.Param("ann"), "NOCASE")
		assert.Equal(t, []string{"1"}, labels(cdt.In("label", n)))
		assert.Equal(t, []string{"1"}, labels(cdt.In("label", cdt.Collate(n, "NOCASE"))))
		assert.Equal(t, []string{"1", "Ann"}, labels(cdt.In("label", n, ann)))
		assert.Equal(t, []string{"01"}, labels(cdt.NotIn("label", ann, n)))
	})
}

func TestCollateInsideListExpression(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "sqlite" {
			return
		}
		fillTable(t, db, "list_expr", "name TEXT", "('Ann')", "('ann')", "('Bob')", "(NULL)")
		fdb := v1.NewFluentDB(db)
		ann := cdt.Collate(cdt.Param("ann"), "NOCASE")
		for _, expr := range []cdt.Expression{cdt.Cast(ann, cdt.TypeText), cdt.Coalesce(ann, "x")} {
			names := func(cond cdt.Condition) []string {
				return read(t, fdb.Select("list_expr", "name").Where(cond).OrderByAsc("name"), "name")
			}
			assert.Equal(t, []string{"Ann", "ann"}, names(cdt.In("name", expr, "x", "y")))
			assert.Equal(t, []string{"Bob"}, names(cdt.NotIn("name", expr, "x", "y")))
		}
	})
}
