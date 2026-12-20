//go:build test

package builder_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

// On MSSQL a NULLs-placed key naming a select-list alias is replaced by the
// aliased expression, which MSSQL accepts inside the CASE key; a plain key
// keeps the alias, and the caller's options are left as they were.
func TestOrderByNullsOnAnAliasOnMSSQL(t *testing.T) {
	prev := cdt.Over(cdt.Lag(cdt.Col("lat")), cdt.NewWindow().OrderBy(cdt.Col("t"), "ASC"))
	cols := []cdt.Expression{cdt.Col("id"), cdt.As(prev, "prev")}
	opts := &options.QueryOptions{OrderBy: []options.OrderBy{
		{Expr: cdt.Col("prev"), Direction: "ASC", Nulls: "LAST"},
		{Expr: cdt.Col("prev"), Direction: "DESC"},
	}}
	qb := builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})
	query, _, err := qb.Select("points", cols, nil, opts, nil)
	require.NoError(t, err)
	lag := "LAG([lat]) OVER (ORDER BY [t] ASC)"
	assert.Equal(t, "SELECT [id], "+lag+" AS [prev] FROM [points] ORDER BY "+
		"CASE WHEN ("+lag+") IS NULL THEN 1 ELSE 0 END, "+lag+" ASC, [prev] DESC;", query)
	assert.Equal(t, cdt.Col("prev"), opts.OrderBy[0].Expr, "the caller's options are unchanged")

	pg := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	query, _, err = pg.Select("points", cols, nil, opts, nil)
	require.NoError(t, err)
	assert.Contains(t, query, `ORDER BY "prev" ASC NULLS LAST, "prev" DESC;`)
}
