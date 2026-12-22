//go:build test

package builder_test

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

var anyPlaceholder = regexp.MustCompile(`\$(\d+)|@p(\d+)|\?`)

// Every dialect in the repository keeps the numbering invariant across a
// SELECT whose every clause carries an argument, GROUP BY and ORDER BY two
// entries each: one placeholder per argument, numbered 1..n in text order,
// the arguments in that order.
func TestDialectsKeepTheNumberingInvariant(t *testing.T) {
	limit := 10
	for _, d := range rawExprDialects() {
		t.Run(d.name, func(t *testing.T) {
			query, args, err := d.qb.Select(
				"orders",
				[]cdt.Expression{cdt.Col("id"), cdt.As(cdt.Compare(cdt.Col("total"), "*", cdt.Param("a")), "gross")},
				nil,
				&options.QueryOptions{
					GroupBy: []cdt.Expression{
						cdt.Col("id"), cdt.Compare(cdt.Col("total"), ">", cdt.Param("c")),
						cdt.Compare(cdt.Col("total"), "<", cdt.Param("c2")),
					},
					HavingCondition: cdt.NewExpr().ColumnRaw("COUNT(*)").Op(">").Value("d"),
					OrderBy: []options.OrderBy{
						{Expr: cdt.Compare(cdt.Col("total"), "-", cdt.Param("e"))},
						{Expr: cdt.Compare(cdt.Col("total"), "+", cdt.Param("e2"))},
					},
					Limit: &limit,
				},
				cdt.NewIn().Column("status").Values("b"),
			)
			require.NoError(t, err)
			assert.Equal(t, []any{"a", "b", "c", "c2", "d", "e", "e2", 10}, args)

			found := anyPlaceholder.FindAllStringSubmatch(query, -1)
			require.Len(t, found, len(args), query)
			for i, m := range found {
				if n := m[1] + m[2]; n != "" {
					assert.Equal(t, strconv.Itoa(i+1), n, "placeholder %d in %s", i, query)
				}
			}
		})
	}
}
