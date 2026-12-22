//go:build test

package builder_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

type selectBuilder interface {
	Select(string, []cdt.Expression, []cdt.Join, *options.QueryOptions, cdt.Condition) (string, []any, error)
}

// A GROUP BY entry that repeats a select-list expression binding values must
// be the same expression to the database. PostgreSQL and MSSQL compare
// placeholders by number, so the entry reuses the select list's; MySQL
// compares two `?` as different expressions, so it is refused; SQLite accepts
// separate placeholders.
func TestGroupByRepeatingASelectedExpression(t *testing.T) {
	long := func() cdt.Expression { return cdt.Compare(cdt.Col("km"), ">", cdt.Param(100)) }
	cols := []cdt.Expression{cdt.As(long(), "long"), cdt.RawExpr("COUNT(*)")}
	opts := &options.QueryOptions{GroupBy: []cdt.Expression{long()}}
	where := cdt.NewExpr().Column("tenant").Op("=").Value("t1")

	for name, tc := range map[string]struct {
		qb    selectBuilder
		query string
		args  []any
	}{
		"postgres": {
			builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{}),
			`SELECT "km" > $1 AS "long", COUNT(*) FROM "trips" WHERE "tenant" = $2 GROUP BY "km" > $1;`,
			[]any{100, "t1"},
		},
		"mssql": {
			builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{}),
			`SELECT [km] > @p1 AS [long], COUNT(*) FROM [trips] WHERE [tenant] = @p2 GROUP BY [km] > @p1;`,
			[]any{100, "t1"},
		},
		"sqlite": {
			builder.NewSQLiteQueryBuilder(sqldialect.SQLiteDialect{}),
			"SELECT `km` > ? AS `long`, COUNT(*) FROM `trips` WHERE `tenant` = ? GROUP BY `km` > ?;",
			[]any{100, "t1", 100},
		},
	} {
		t.Run(name, func(t *testing.T) {
			query, args, err := tc.qb.Select("trips", cols, nil, opts, where)
			require.NoError(t, err)
			assert.Equal(t, tc.query, query)
			assert.Equal(t, tc.args, args)
		})
	}

	t.Run("mysql refuses", func(t *testing.T) {
		qb := builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{})
		_, _, err := qb.Select("trips", cols, nil, opts, where)
		require.True(t, errors.Is(err, cdt.ErrUnsupportedFeature), "got %v", err)
		assert.Contains(t, err.Error(), "GROUP BY entry 0 repeats select-list entry 0")
	})

	t.Run("a different value is not the same expression", func(t *testing.T) {
		qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
		other := &options.QueryOptions{GroupBy: []cdt.Expression{cdt.Compare(cdt.Col("km"), ">", cdt.Param(200))}}
		query, args, err := qb.Select("trips", cols, nil, other, nil)
		require.NoError(t, err)
		assert.Equal(t, `SELECT "km" > $1 AS "long", COUNT(*) FROM "trips" GROUP BY "km" > $2;`, query)
		assert.Equal(t, []any{100, 200}, args)
	})

	t.Run("the caller's options are left as they were", func(t *testing.T) {
		qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
		_, _, err := qb.Select("trips", cols, nil, opts, nil)
		require.NoError(t, err)
		_, groupArgs, err := opts.GroupBy[0].ToSQL(sqldialect.PostgresDialect{}, 1)
		require.NoError(t, err)
		assert.Equal(t, []any{100}, groupArgs)
	})
}
