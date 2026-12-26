//go:build test

package sqldialect_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	sd "tounilab.com/vessel/internal/pkg/sqldialect"
	"tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/definition"
	"tounilab.com/vessel/pkg/query/options"
)

func intPtr(v int) *int { return &v }

func TestQuoteIdentifierEscapesDelimiters(t *testing.T) {
	cases := []struct {
		name    string
		dialect condition.SQLDialect
		input   string
		want    string
	}{
		{
			name:    "mysql backtick",
			dialect: sd.MySQLDialect{},
			input:   "user`name",
			want:    "`user``name`",
		},
		{
			name:    "sqlite backtick",
			dialect: sd.SQLiteDialect{},
			input:   "user`name",
			want:    "`user``name`",
		},
		{
			name:    "postgres double quote",
			dialect: sd.PostgresDialect{},
			input:   `user"name`,
			want:    `"user""name"`,
		},
		{
			name:    "mssql closing bracket",
			dialect: sd.MSSQLDialect{},
			input:   "user]name",
			want:    "[user]]name]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.dialect.QuoteIdentifier(tc.input))
		})
	}
}

func TestCapabilitiesForDialects(t *testing.T) {
	cases := []struct {
		name string
		d    condition.SQLDialect
		want sd.Capabilities
	}{
		{
			name: "mysql",
			d:    sd.MySQLDialect{},
			want: sd.Capabilities{
				SelectPagination:       true,
				MutationOrderLimit:     true,
				Upsert:                 true,
				JoinedUpdate:           true,
				JoinedDelete:           true,
				MutationOrderLimitName: "MySQL",
			},
		},
		{
			name: "postgres",
			d:    sd.PostgresDialect{},
			want: sd.Capabilities{
				SelectPagination:      true,
				MutationReturning:     true,
				Upsert:                true,
				JoinedUpdate:          true,
				JoinedDelete:          true,
				JoinedDeleteWithUsing: true,
				CopyTo:                true,
			},
		},
		{
			name: "sqlite",
			d:    sd.SQLiteDialect{},
			want: sd.Capabilities{
				SelectPagination: true,
				JoinedUpdate:     true,
				Upsert:           true,
			},
		},
		{
			name: "mssql",
			d:    sd.MSSQLDialect{},
			want: sd.Capabilities{
				SelectPagination:  true,
				MutationOutput:    true,
				MutationReturning: true,
				JoinedUpdate:      true,
				JoinedDelete:      true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, sd.CapabilitiesFor(tc.d))
		})
	}
}

func TestCapabilitiesForUsesProvider(t *testing.T) {
	dialect := capabilityProviderDialect{
		SQLDialect: sd.MySQLDialect{},
		caps: sd.Capabilities{
			SelectPagination:  true,
			MutationReturning: true,
		},
	}

	assert.Equal(t, dialect.caps, sd.CapabilitiesFor(dialect))
}

type capabilityProviderDialect struct {
	condition.SQLDialect
	caps sd.Capabilities
}

func (c capabilityProviderDialect) Capabilities() sd.Capabilities {
	return c.caps
}

func TestSupportedOptions_SelectLimitOffsetOrderBy(t *testing.T) {
	cases := []struct {
		name    string
		dialect interface {
			condition.SQLDialect
			SupportedOptions(definition.QueryType, *options.QueryOptions, int) (string, []any, error)
		}
		opts     *options.QueryOptions
		wantFrag string
		wantArgs []any
	}{
		{
			name:    "mysql",
			dialect: sd.MySQLDialect{},
			opts: &options.QueryOptions{
				Limit:   intPtr(10),
				Offset:  intPtr(5),
				OrderBy: []options.OrderBy{{Expr: condition.Col("name"), Direction: "ASC"}},
			},
			wantFrag: "ORDER BY `name` ASC LIMIT ? OFFSET ?",
			wantArgs: []any{10, 5},
		},
		{
			name:    "postgres",
			dialect: sd.PostgresDialect{},
			opts: &options.QueryOptions{
				Limit:   intPtr(20),
				Offset:  intPtr(7),
				OrderBy: []options.OrderBy{{Expr: condition.Col("username"), Direction: "ASC"}},
			},
			wantFrag: "ORDER BY \"username\" ASC LIMIT $1 OFFSET $2",
			wantArgs: []any{20, 7},
		},
		{
			name:    "mssql",
			dialect: sd.MSSQLDialect{},
			opts: &options.QueryOptions{
				Limit:   intPtr(3),
				Offset:  intPtr(2),
				OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Direction: "ASC"}},
			},
			wantFrag: "ORDER BY [id] ASC OFFSET @p1 ROWS FETCH NEXT @p2 ROWS ONLY",
			wantArgs: []any{2, 3},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frag, args, err := tc.dialect.SupportedOptions(definition.QueryTypeSelect, tc.opts, 1)
			assert.NoError(t, err)
			assert.Equal(t, tc.wantFrag, frag)
			assert.Equal(t, tc.wantArgs, args)
		})
	}
}

func TestReturningOutput_PrefixQuoting(t *testing.T) {
	cases := []struct {
		name    string
		dialect interface {
			SupportedOptions(definition.QueryType, *options.QueryOptions, int) (string, []any, error)
		}
		qt       definition.QueryType
		wantFrag string
	}{
		{
			name:     "postgres-insert",
			dialect:  sd.PostgresDialect{},
			qt:       definition.QueryTypeInsert,
			wantFrag: `RETURNING "id", "name"`,
		},
		{
			name:     "postgres-delete",
			dialect:  sd.PostgresDialect{},
			qt:       definition.QueryTypeDelete,
			wantFrag: `RETURNING "id", "name"`,
		},
		{
			name:     "mssql-insert",
			dialect:  sd.MSSQLDialect{},
			qt:       definition.QueryTypeInsert,
			wantFrag: `OUTPUT inserted.[id], inserted.[name]`,
		},
		{
			name:     "mssql-delete",
			dialect:  sd.MSSQLDialect{},
			qt:       definition.QueryTypeDelete,
			wantFrag: `OUTPUT deleted.[id], deleted.[name]`,
		},
	}

	opts := &options.QueryOptions{Returning: condition.Cols("id", "name")}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frag, args, err := tc.dialect.SupportedOptions(tc.qt, opts, 1)
			assert.NoError(t, err)
			assert.Equal(t, tc.wantFrag, frag)
			assert.Empty(t, args)
		})
	}
}

func TestSupportedOptions_GroupByHavingAndMultipleOrderBy(t *testing.T) {
	count := "COUNT(*) > 10"
	cases := []struct {
		name    string
		dialect interface {
			condition.SQLDialect
			SupportedOptions(definition.QueryType, *options.QueryOptions, int) (string, []any, error)
		}
		opts     *options.QueryOptions
		wantFrag string
	}{
		{
			name:    "mysql-groupby-having-orderby",
			dialect: sd.MySQLDialect{},
			opts: &options.QueryOptions{
				GroupBy:         condition.Cols("country", "city"),
				HavingCondition: condition.RawExpr(count),
				OrderBy: []options.OrderBy{
					{Expr: condition.Col("country"), Direction: "ASC"},
					{Expr: condition.Col("city"), Direction: "ASC"},
				},
			},
			wantFrag: "GROUP BY `country`, `city` HAVING COUNT(*) > 10 ORDER BY `country` ASC, `city` ASC",
		},
		{
			name:    "postgres-groupby-having-orderby",
			dialect: sd.PostgresDialect{},
			opts: &options.QueryOptions{
				GroupBy:         condition.Cols("country", "city"),
				HavingCondition: condition.RawExpr(count),
				OrderBy: []options.OrderBy{
					{Expr: condition.Col("country"), Direction: "ASC"},
					{Expr: condition.Col("city"), Direction: "ASC"},
				},
			},
			wantFrag: "GROUP BY \"country\", \"city\" HAVING COUNT(*) > 10 ORDER BY \"country\" ASC, \"city\" ASC",
		},
		{
			name:    "mssql-groupby-having-orderby",
			dialect: sd.MSSQLDialect{},
			opts: &options.QueryOptions{
				GroupBy:         condition.Cols("country", "city"),
				HavingCondition: condition.RawExpr(count),
				OrderBy: []options.OrderBy{
					{Expr: condition.Col("country"), Direction: "ASC"},
					{Expr: condition.Col("city"), Direction: "ASC"},
				},
			},
			wantFrag: "GROUP BY [country], [city] HAVING COUNT(*) > 10 ORDER BY [country] ASC, [city] ASC",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Note: supportedOptions returns parts in order: Limit/Offset then OrderBy, Having, GroupBy
			frag, _, err := tc.dialect.SupportedOptions(definition.QueryTypeSelect, tc.opts, 1)
			assert.NoError(t, err)
			// normalize spacing for comparison
			assert.Equal(t, tc.wantFrag, frag)
		})
	}
}

func TestSupportedOptions_ParameterizedHavingUsesParamBase(t *testing.T) {
	opts := &options.QueryOptions{
		GroupBy: condition.Cols("department"),
		HavingCondition: condition.NewExpr().
			ColumnRaw("COUNT(*)").
			Op(">").
			Value(2),
	}

	frag, args, err := sd.PostgresDialect{}.SupportedOptions(definition.QueryTypeSelect, opts, 3)

	assert.NoError(t, err)
	assert.Equal(t, `GROUP BY "department" HAVING COUNT(*) > $3`, frag)
	assert.Equal(t, []any{2}, args)
}

func TestReturningOutput_UpdateCase(t *testing.T) {
	// Ensure Postgres Update uses unprefixed RETURNING columns.
	d := sd.PostgresDialect{}
	opts := &options.QueryOptions{Returning: condition.Cols("id")}
	frag, args, err := d.SupportedOptions(definition.QueryTypeUpdate, opts, 1)
	assert.NoError(t, err)
	assert.Equal(t, "RETURNING \"id\"", frag)
	assert.Empty(t, args)
}

func TestMSSQLOffsetRequiresOrderBy(t *testing.T) {
	// Test that MSSQL requires ORDER BY when using OFFSET
	d := sd.MSSQLDialect{}

	testCases := []struct {
		name      string
		opts      *options.QueryOptions
		expectErr bool
	}{
		{
			name: "OFFSET with ORDER BY - should succeed",
			opts: &options.QueryOptions{
				Offset:  intPtr(10),
				OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Direction: "ASC"}},
			},
			expectErr: false,
		},
		{
			name: "OFFSET without ORDER BY - should error",
			opts: &options.QueryOptions{
				Offset: intPtr(10),
			},
			expectErr: true,
		},
		{
			name: "ORDER BY without OFFSET - should succeed",
			opts: &options.QueryOptions{
				OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Direction: "ASC"}},
			},
			expectErr: false,
		},
		{
			name: "LIMIT with OFFSET without ORDER BY - should error",
			opts: &options.QueryOptions{
				Limit:  intPtr(5),
				Offset: intPtr(10),
			},
			expectErr: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := d.SupportedOptions(definition.QueryTypeSelect, tc.opts, 1)
			if tc.expectErr {
				assert.Error(t, err)
				assert.Equal(t, "MSSQL pagination requires ORDER BY clause", err.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestMSSQLLimitWithoutOffsetAddsZeroOffset(t *testing.T) {
	d := sd.MSSQLDialect{}
	opts := &options.QueryOptions{
		Limit:   intPtr(5),
		OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Direction: "ASC"}},
	}

	frag, args, err := d.SupportedOptions(definition.QueryTypeSelect, opts, 1)

	assert.NoError(t, err)
	assert.Equal(t, "ORDER BY [id] ASC OFFSET 0 ROWS FETCH NEXT @p1 ROWS ONLY", frag)
	assert.Equal(t, []any{5}, args)
}

// TestSupportedOptions_OrderByDirectionValidation ensures ORDER BY directions
// are validated and normalized at the builder layer, so an invalid direction
// (e.g. from a caller that bypasses the fluent API) cannot be concatenated raw
// into the generated SQL.
func TestSupportedOptions_OrderByDirectionValidation(t *testing.T) {
	cases := []struct {
		name      string
		direction string
		wantFrag  string
		wantErr   bool
	}{
		{name: "empty defaults to ASC", direction: "", wantFrag: "ORDER BY \"id\" ASC"},
		{name: "uppercase ASC", direction: "ASC", wantFrag: "ORDER BY \"id\" ASC"},
		{name: "uppercase DESC", direction: "DESC", wantFrag: "ORDER BY \"id\" DESC"},
		{name: "lowercase normalized", direction: "desc", wantFrag: "ORDER BY \"id\" DESC"},
		{name: "mixed case with spaces", direction: "  Asc  ", wantFrag: "ORDER BY \"id\" ASC"},
		{name: "injection rejected", direction: "ASC; DROP TABLE users; --", wantErr: true},
		{name: "garbage rejected", direction: "SIDEWAYS", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := &options.QueryOptions{
				OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Direction: tc.direction}},
			}
			frag, _, err := sd.PostgresDialect{}.SupportedOptions(definition.QueryTypeSelect, opts, 1)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.wantFrag, frag)
		})
	}
}

// nameRecorder renders as the dialect name it was rendered with.
type nameRecorder struct{}

func (nameRecorder) ToSQL(d condition.SQLDialect, _ int) (string, []any, error) {
	return d.Name(), nil, nil
}

// SQLite shares MySQL's clause rendering, but an expression in GROUP BY,
// HAVING or ORDER BY must still see SQLite, as it does in the select list.
func TestSupportedOptions_SQLiteRendersExpressionsAsSQLite(t *testing.T) {
	opts := &options.QueryOptions{
		GroupBy:         []condition.Expression{nameRecorder{}},
		HavingCondition: nameRecorder{},
		OrderBy:         []options.OrderBy{{Expr: nameRecorder{}}},
	}
	frag, _, err := sd.SQLiteDialect{}.SupportedOptions(definition.QueryTypeSelect, opts, 1)
	assert.NoError(t, err)
	assert.Equal(t, "GROUP BY sqlite HAVING sqlite ORDER BY sqlite ASC", frag)
}

// NULLS FIRST/LAST is native on PostgreSQL and SQLite; MySQL and MSSQL get a
// CASE key on the same expression, bound a second time.
func TestSupportedOptions_OrderByNulls(t *testing.T) {
	key := condition.Compare(condition.Col("a"), "+", condition.Param(1))
	opts := &options.QueryOptions{OrderBy: []options.OrderBy{
		{Expr: key, Direction: "DESC", Nulls: "last"},
		{Expr: condition.Col("id"), Direction: "ASC", Nulls: "FIRST"},
	}}
	for name, tc := range map[string]struct {
		dialect interface {
			SupportedOptions(definition.QueryType, *options.QueryOptions, int) (string, []any, error)
		}
		want string
		args []any
	}{
		"postgres": {sd.PostgresDialect{}, `ORDER BY "a" + $2 DESC NULLS LAST, "id" ASC NULLS FIRST`, []any{1}},
		"sqlite":   {sd.SQLiteDialect{}, "ORDER BY `a` + ? DESC NULLS LAST, `id` ASC NULLS FIRST", []any{1}},
		"mysql": {
			sd.MySQLDialect{},
			"ORDER BY CASE WHEN (`a` + ?) IS NULL THEN 1 ELSE 0 END, `a` + ? DESC, " +
				"CASE WHEN (`id`) IS NULL THEN 0 ELSE 1 END, `id` ASC",
			[]any{1, 1},
		},
		"mssql": {
			sd.MSSQLDialect{},
			"ORDER BY CASE WHEN ([a] + @p2) IS NULL THEN 1 ELSE 0 END, [a] + @p3 DESC, " +
				"CASE WHEN ([id]) IS NULL THEN 0 ELSE 1 END, [id] ASC",
			[]any{1, 1},
		},
	} {
		frag, args, err := tc.dialect.SupportedOptions(definition.QueryTypeSelect, opts, 2)
		assert.NoError(t, err, name)
		assert.Equal(t, tc.want, frag, name)
		assert.Equal(t, tc.args, args, name)
	}

	bad := &options.QueryOptions{OrderBy: []options.OrderBy{{Expr: condition.Col("id"), Nulls: "MIDDLE"}}}
	_, _, err := sd.PostgresDialect{}.SupportedOptions(definition.QueryTypeSelect, bad, 1)
	assert.ErrorContains(t, err, `invalid ORDER BY nulls "MIDDLE"`)
}
