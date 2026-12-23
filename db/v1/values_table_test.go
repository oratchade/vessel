//go:build test

package v1_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "tounilab.com/vessel/db/v1"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// PostgreSQL takes a column's type from its first cell, so that one is cast to
// what the column holds.
func TestValuesTableSQL(t *testing.T) {
	const id = "0b1f7a52-6c1d-4a43-9d39-1c5f5a3f0a11"
	expectSQL(t, rendering{
		postgres: `SELECT * FROM (SELECT * FROM (VALUES (CAST($1 AS UUID), CAST($2 AS DOUBLE PRECISION), $3), ` +
			`($4, $5, $6)) AS "vessel_values" ("id", "n", "s")) AS "v" WHERE "n" > $7;`,
		mysql: "SELECT * FROM (SELECT * FROM (VALUES ROW(?, ?, ?), ROW(?, ?, ?)) AS `vessel_values` " +
			"(`id`, `n`, `s`)) AS `v` WHERE `n` > ?;",
		sqlite: "SELECT * FROM (SELECT column1 AS `id`, column2 AS `n`, column3 AS `s` FROM " +
			"(VALUES (?, ?, ?), (?, ?, ?)) AS `vessel_values`) AS `v` WHERE `n` > ?;",
		mssql: `SELECT * FROM (SELECT * FROM (VALUES (@p1, @p2, @p3), (@p4, @p5, @p6)) AS [vessel_values] ` +
			`([id], [n], [s])) AS [v] WHERE [n] > @p7;`,
	}, []any{nil, 1, "a", id, 2.5, nil, 3}, func(db *v1.FluentDB) querier {
		return db.SelectFrom(cdt.ValuesTable([]string{"id", "n", "s"}, [][]any{{nil, 1, "a"}, {cdt.UUID(id), 2.5, nil}}), "v").
			Where(cdt.Compare(cdt.Col("n"), ">", 3))
	})
}

func TestValuesTableRefusals(t *testing.T) {
	for name, table := range map[string]cdt.Query{
		"no rows":        cdt.ValuesTable([]string{"a"}, nil),
		"no columns":     cdt.ValuesTable(nil, [][]any{{}}),
		"unnamed column": cdt.ValuesTable([]string{""}, [][]any{{1}}),
		"short row":      cdt.ValuesTable([]string{"a", "b"}, [][]any{{1, 2}, {1}}),
		"mixed types":    cdt.ValuesTable([]string{"a"}, [][]any{{1}, {"x"}}),
		"a bad uuid":     cdt.ValuesTable([]string{"a"}, [][]any{{cdt.UUID("x")}}),
	} {
		_, _, err := rendererFor("mysql").SelectFrom(table, "v").Query()
		require.ErrorContains(t, err, "values table", name)
	}
}

// The caller's cast decides over the type of the values.
func TestValuesTableCallerCast(t *testing.T) {
	var none *int
	query, args, err := rendererFor("postgres").SelectFrom(cdt.ValuesTable([]string{"a", "b"},
		[][]any{{cdt.Cast(cdt.Param("1"), cdt.TypeText), none}, {2, 3}}), "v").Query()
	require.NoError(t, err)
	assert.Equal(t, `SELECT * FROM (SELECT * FROM (VALUES (CAST($1 AS TEXT), CAST($2 AS BIGINT)), ($3, $4)) `+
		`AS "vessel_values" ("a", "b")) AS "v";`, query)
	assert.Equal(t, []any{"1", none, 2, 3}, args)
}
