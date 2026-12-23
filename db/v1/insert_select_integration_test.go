//go:build integration

package v1_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

const (
	tagColumns = "member_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, n INTEGER, note VARCHAR(20), given DATE, " +
		"PRIMARY KEY (member_id, tag_id)"
	tagRows = "(1, 10, 1, 'a', NULL), (1, 20, 2, NULL, NULL), (2, 10, 3, 'c', NULL)"
)

func tagsOf(t *testing.T, db v1.DB) []string {
	t.Helper()
	return read(t, v1.NewFluentDB(db).Select("vessel_tags", "member_id", "tag_id", "n", "note").
		OrderByAsc("member_id").OrderByAsc("tag_id"), "member_id", "tag_id", "n", "note")
}

// tagsFor selects member 1's tags as rows of another member.
func tagsFor(db v1.DB, member int) *v1.SelectBuilder {
	return v1.NewFluentDB(db).Select("vessel_tags").ColumnExpr(cdt.Param(member), "").
		Column("tag_id").ColumnExpr(cdt.Compare(cdt.Col("n"), "+", 100), "").
		Where(cdt.Compare(cdt.Col("member_id"), "=", 1))
}

func TestInsertFromSelect(t *testing.T) {
	ctx := context.Background()
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		insert := func() *v1.InsertBuilder {
			return v1.NewFluentDB(db).Insert().Into("vessel_tags").Columns("member_id", "tag_id", "n")
		}
		for name, test := range map[string]struct {
			insert *v1.InsertBuilder
			rows   int64
			want   []string
		}{
			"from the table it fills": {
				insert().FromSelect(tagsFor(db, 3).Subquery()), 2,
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c", "3|10|101|NULL", "3|20|102|NULL"},
			},
			"ordered and limited": {
				insert().FromSelect(tagsFor(db, 3).OrderByDesc("tag_id").Limit(1).Subquery()), 1,
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c", "3|20|102|NULL"},
			},
			"with a named query, arguments in both": {
				insert().FromSelect(v1.NewFluentDB(db).Select("own").ColumnExpr(cdt.Param(4), "").Column("tag_id").
					ColumnExpr(cdt.Param(9), "").Where(cdt.Compare(cdt.Col("tag_id"), "<", 15)).
					With("own", v1.NewFluentDB(db).Select("vessel_tags", "tag_id").
						Where(cdt.Compare(cdt.Col("member_id"), "=", 1)).Subquery()).Subquery()), 1,
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c", "4|10|9|NULL"},
			},
			"a subquery in the query": {
				insert().FromSelect(tagsFor(db, 3).Where(cdt.Compare(cdt.Col("n"), "=",
					v1.NewFluentDB(db).Select("vessel_tags").ColumnExpr(cdt.Min(cdt.Col("n")), "").Subquery())).
					Subquery()), 1,
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c", "3|10|101|NULL"},
			},
			"no row": {
				insert().FromSelect(tagsFor(db, 3).Where(cdt.Compare(cdt.Col("n"), ">", 50)).Subquery()), 0,
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c"},
			},
		} {
			t.Run(name, func(t *testing.T) {
				fillTable(t, db, "vessel_tags", tagColumns, tagRows)
				result, err := test.insert.Exec(ctx)
				require.NoError(t, err)
				assert.Equal(t, test.rows, result.RowsAffected)
				assert.Equal(t, test.want, tagsOf(t, db))
			})
		}
	})
}

func TestInsertFromSelectOnConflict(t *testing.T) {
	ctx := context.Background()
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		insert := func(source *v1.SelectBuilder) *v1.InsertBuilder {
			return v1.NewFluentDB(db).Insert().Into("vessel_tags").Columns("member_id", "tag_id", "n").
				FromSelect(source.Subquery()).OnConflict("member_id", "tag_id")
		}
		for name, test := range map[string]struct {
			insert *v1.InsertBuilder
			want   []string
		}{
			"do nothing": {insert(tagsFor(db, 2)).DoNothing(), []string{"1|10|1|a", "1|20|2|NULL", "2|10|3|c", "2|20|102|NULL"}},
			"copy":       {insert(tagsFor(db, 2)).DoUpdate(), []string{"1|10|1|a", "1|20|2|NULL", "2|10|101|c", "2|20|102|NULL"}},
			"computed from both rows": {
				insert(tagsFor(db, 2)).DoUpdate("n").DoUpdateSet(map[string]any{
					"n": cdt.Compare(cdt.Col("vessel_tags.n"), "+", cdt.Incoming("n")), "note": "met",
				}),
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|104|met", "2|20|102|NULL"},
			},
			"a query joining tables of the same columns": {
				insert(v1.NewFluentDB(db).Select("vessel_tags").As("a").ColumnExpr(cdt.Param(2), "").Column("a.tag_id").
					ColumnExpr(cdt.Compare(cdt.Col("a.n"), "+", cdt.Col("b.n")), "").
					InnerJoinOn("vessel_tags", "b", cdt.NewAnd().Conditions(
						cdt.Compare(cdt.Col("b.tag_id"), "=", cdt.Col("a.tag_id")),
						cdt.Compare(cdt.Col("b.member_id"), ">", cdt.Col("a.member_id"))))).DoUpdate(),
				[]string{"1|10|1|a", "1|20|2|NULL", "2|10|4|c"},
			},
		} {
			t.Run(name, func(t *testing.T) {
				fillTable(t, db, "vessel_tags", tagColumns, tagRows)
				_, err := test.insert.Exec(ctx)
				if driver == "sqlserver" {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, test.want, tagsOf(t, db))
			})
		}
	})
}

func TestInsertFromSelectTypes(t *testing.T) {
	ctx := context.Background()
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		fillTable(t, db, "vessel_tags", tagColumns, tagRows)
		_, err := v1.NewFluentDB(db).Insert().Into("vessel_tags").
			Columns("member_id", "tag_id", "n", "note", "given").
			FromSelect(v1.NewFluentDB(db).Select("vessel_tags").ColumnExpr(cdt.Param(5), "member_id").
				ColumnExpr(cdt.Col("tag_id"), "").ColumnExpr(cdt.Param(nil), "").ColumnExpr(cdt.Param("x"), "note").
				ColumnExpr(cdt.Param(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)), "given").
				Where(cdt.Compare(cdt.Col("note"), "=", "a")).Subquery()).Exec(ctx)
		require.NoError(t, err)
		rows, err := v1.NewFluentDB(db).Select("vessel_tags", "n", "note", "given").
			Where(cdt.Compare(cdt.Col("member_id"), "=", 5)).Get(ctx)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		assert.Nil(t, rows[0]["n"])
		assert.Equal(t, "x", rows[0]["note"])
		assert.Equal(t, time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), rows[0]["given"].(time.Time).UTC())
	})
}

func TestInsertFromSelectReturning(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" && driver != "sqlserver" {
			t.Skip("no RETURNING")
		}
		fillTable(t, db, "vessel_tags", tagColumns, tagRows)
		named := v1.NewFluentDB(db).Select("own").ColumnExpr(cdt.Param(7), "").Column("tag_id").
			With("own", v1.NewFluentDB(db).Select("vessel_tags", "tag_id").
				Where(cdt.Compare(cdt.Col("member_id"), "=", 1)).Subquery())
		adapter, err := v1.NewFluentDB(db).Insert().Into("vessel_tags").Columns("member_id", "tag_id").
			FromSelect(named.Subquery()).Returning("member_id", "tag_id").ExecReturning(context.Background())
		require.NoError(t, err)
		type tag struct {
			Member int `db:"member_id"`
			Tag    int `db:"tag_id"`
		}
		rows, err := v1.ScanAll[tag](context.Background(), adapter)
		require.NoError(t, err)
		assert.ElementsMatch(t, []tag{{7, 10}, {7, 20}}, rows)
	})
}

func TestInsertFromRecursiveQuery(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, _ string) {
		fillTable(t, db, "vessel_tags", tagColumns, tagRows)
		fdb := v1.NewFluentDB(db)
		count := v1.Recursive("count_up", []string{"i"},
			fdb.Select("vessel_tags").ColumnExpr(cdt.Param(100), "i").
				Where(cdt.Compare(cdt.Col("n"), "=", 1)).Subquery(),
			fdb.Select("count_up").ColumnExpr(cdt.Compare(cdt.Col("i"), "+", 1), "i").
				Where(cdt.Compare(cdt.Col("i"), "<", 300)).Subquery())
		_, err := fdb.Insert().Into("vessel_tags").Columns("member_id", "tag_id").
			FromSelect(fdb.Select("count_up").ColumnExpr(cdt.Param(8), "").Column("i").
				Where(cdt.Compare(cdt.Col("i"), ">", 298)).WithRecursive(count).Subquery()).Exec(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{"8|299|NULL|NULL", "8|300|NULL|NULL"}, tagsOf(t, db)[3:])
	})
}
