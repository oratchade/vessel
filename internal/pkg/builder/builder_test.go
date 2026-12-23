//go:build test

package builder_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
	"tounilab.com/vessel/pkg/query/options"
)

func convertQuotedExpected(base, left, right string) string {
	parts := strings.Split(base, `"`)
	if len(parts) == 1 {
		return base
	}
	var b strings.Builder
	for i, p := range parts {
		b.WriteString(p)
		if i < len(parts)-1 {
			// even index -> left quote, odd -> right quote (we alternate)
			if i%2 == 0 {
				b.WriteString(left)
			} else {
				b.WriteString(right)
			}
		}
	}
	return b.String()
}

func TestSelectRawProjectionJoinOnAndPagination(t *testing.T) {
	b := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	limit := 10
	offset := 20
	query, args, err := b.Select(
		"employees",
		[]cdt.Expression{
			cdt.Col("id"),
			cdt.As(cdt.Col("name"), "employee_name"),
			cdt.As(cdt.RawExpr("ip_address::text"), "ip_address"),
		},
		[]cdt.Join{{
			Type:       "LEFT",
			Table:      "team_users",
			Alias:      "tu",
			Conditions: cdt.JoinCdts{{Left: "id", Right: "employee_id"}},
			On:         cdt.IsNull("tu.deleted_at"),
		}},
		&options.QueryOptions{
			OrderBy: []options.OrderBy{{Expr: cdt.Col("employees.id"), Direction: "ASC"}},
			Limit:   &limit,
			Offset:  &offset,
		},
		cdt.NewExpr().Column("employees.active").Op("=").Value(true),
	)

	require.NoError(t, err)
	assert.Equal(t, `SELECT "id", "name" AS "employee_name", ip_address::text AS "ip_address" FROM "employees" LEFT JOIN "team_users" AS "tu" ON "employees"."id" = "tu"."employee_id" AND ("tu"."deleted_at" IS NULL) WHERE "employees"."active" = $1 ORDER BY "employees"."id" ASC LIMIT $2 OFFSET $3;`, query)
	assert.Equal(t, []any{true, 10, 20}, args)
}

func TestJoinOnBindsValues(t *testing.T) {
	b := builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{})
	query, args, err := b.Select(
		"employees",
		cdt.Cols("id"),
		[]cdt.Join{{Type: "LEFT", Table: "team_users", Alias: "tu", On: cdt.NewExpr().Column("tu.kind").Op("=").Value("owner")}},
		nil,
		cdt.NewExpr().Column("id").Op("=").Value(7),
	)
	require.NoError(t, err)
	assert.Equal(t, "SELECT `id` FROM `employees` LEFT JOIN `team_users` AS `tu` ON `tu`.`kind` = ? WHERE `id` = ?;", query)
	assert.Equal(t, []any{"owner", 7}, args)
}

func TestPostgresUpsertDoUpdate(t *testing.T) {
	b := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	query, args, err := b.Upsert(
		"users",
		map[string]any{"email": "a@example.com", "name": "Alice"},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(t, `INSERT INTO "users" ("email", "name") VALUES ($1, $2) ON CONFLICT ("email") DO UPDATE SET "name" = excluded."name";`, query)
	assert.Equal(t, []any{"a@example.com", "Alice"}, args)
}

func TestPostgresUpsertsDoUpdate(t *testing.T) {
	b := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	query, args, err := b.Upserts(
		"users",
		[]map[string]any{
			{"email": "a@example.com", "name": "Alice"},
			{"email": "b@example.com", "name": "Bob"},
		},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(
		t,
		`INSERT INTO "users" ("email", "name") VALUES ($1, $2), ($3, $4) ON CONFLICT ("email") DO UPDATE SET "name" = excluded."name";`,
		query,
	)
	assert.Equal(t, []any{"a@example.com", "Alice", "b@example.com", "Bob"}, args)
}

func TestSQLiteUpsertDoNothing(t *testing.T) {
	b := builder.NewSQLiteQueryBuilder(sqldialect.SQLiteDialect{})
	query, args, err := b.Upsert(
		"users",
		map[string]any{"email": "a@example.com", "name": "Alice"},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoNothing,
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(t, "INSERT INTO `users` (`email`, `name`) VALUES (?, ?) ON CONFLICT (`email`) DO NOTHING;", query)
	assert.Equal(t, []any{"a@example.com", "Alice"}, args)
}

func TestSQLiteUpsertsDoNothing(t *testing.T) {
	b := builder.NewSQLiteQueryBuilder(sqldialect.SQLiteDialect{})
	query, args, err := b.Upserts(
		"users",
		[]map[string]any{
			{"email": "a@example.com", "name": "Alice"},
			{"email": "b@example.com", "name": "Bob"},
		},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoNothing,
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(
		t,
		"INSERT INTO `users` (`email`, `name`) VALUES (?, ?), (?, ?) ON CONFLICT (`email`) DO NOTHING;",
		query,
	)
	assert.Equal(t, []any{"a@example.com", "Alice", "b@example.com", "Bob"}, args)
}

func TestMySQLUpsertDoUpdateWithExplicitValue(t *testing.T) {
	b := builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{})
	query, args, err := b.Upsert(
		"users",
		map[string]any{"email": "a@example.com", "name": "Alice"},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
			UpdateValues:    map[string]any{"name": "Updated"},
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(t, "INSERT INTO `users` (`email`, `name`) VALUES (?, ?) ON DUPLICATE KEY UPDATE `name` = ?;", query)
	assert.Equal(t, []any{"a@example.com", "Alice", "Updated"}, args)
}

func TestMySQLUpsertsDoUpdateWithExplicitValue(t *testing.T) {
	b := builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{})
	query, args, err := b.Upserts(
		"users",
		[]map[string]any{
			{"email": "a@example.com", "name": "Alice"},
			{"email": "b@example.com", "name": "Bob"},
		},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
			UpdateValues:    map[string]any{"name": "Updated"},
		},
		nil,
	)

	require.NoError(t, err)
	assert.Equal(
		t,
		"INSERT INTO `users` (`email`, `name`) VALUES (?, ?), (?, ?) ON DUPLICATE KEY UPDATE `name` = ?;",
		query,
	)
	assert.Equal(t, []any{"a@example.com", "Alice", "b@example.com", "Bob", "Updated"}, args)
}

func TestMSSQLUpsertUnsupported(t *testing.T) {
	b := builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})
	_, _, err := b.Upsert(
		"users",
		map[string]any{"email": "a@example.com"},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
		},
		nil,
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "MSSQL upsert is not supported")
}

func TestMSSQLUpsertsUnsupported(t *testing.T) {
	b := builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})
	_, _, err := b.Upserts(
		"users",
		[]map[string]any{{"email": "a@example.com"}},
		&options.UpsertOptions{
			ConflictColumns: []string{"email"},
			Action:          options.UpsertDoUpdate,
		},
		nil,
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "MSSQL upsert is not supported")
}

// The select list renders each Expression per dialect: names quoted part by
// part, `*` left bare, aliases quoted, raw SQL as written.
func TestSelectListAcrossDialects(t *testing.T) {
	cases := []struct {
		name     string
		column   cdt.Expression
		expected string // PostgreSQL quoting; converted per dialect
	}{
		{"simple column", cdt.Col("col"), `"col"`},
		{"qualified column", cdt.Col("table.col"), `"table"."col"`},
		{"qualified wildcard", cdt.Col("table.*"), `"table".*`},
		{"multiple parts", cdt.Col("db.schema.table.col"), `"db"."schema"."table"."col"`},
		{"all columns", cdt.Col("*"), "*"},
		{"with alias", cdt.As(cdt.Col("col"), "alias"), `"col" AS "alias"`},
		{"qualified with alias", cdt.As(cdt.Col("table.col"), "alias"), `"table"."col" AS "alias"`},
		{"raw with alias", cdt.As(cdt.RawExpr("COUNT(*)"), "count"), `COUNT(*) AS "count"`},
	}
	dialects := []struct {
		name        string
		qb          builder.QueryBuilder
		left, right string
	}{
		{"postgres", builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{}), `"`, `"`},
		{"mysql", builder.NewMySQLQueryBuilder(sqldialect.MySQLDialect{}), "`", "`"},
		{"sqlite", builder.NewSQLiteQueryBuilder(sqldialect.SQLiteDialect{}), "`", "`"},
		{"mssql", builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{}), "[", "]"},
	}
	for _, d := range dialects {
		for _, tc := range cases {
			t.Run(d.name+"/"+tc.name, func(t *testing.T) {
				query, args, err := d.qb.Select("t", []cdt.Expression{tc.column}, nil, nil, nil)
				require.NoError(t, err)
				want := "SELECT " + convertQuotedExpected(tc.expected, d.left, d.right) + " FROM " +
					convertQuotedExpected(`"t"`, d.left, d.right) + ";"
				assert.Equal(t, want, query)
				assert.Empty(t, args)
			})
		}
	}
}

// A quote inside a name or alias is doubled, not taken as its end. Per
// dialect, since the delimiter differs: MySQL's backtick is covered by
// TestBuilderEscapedIdentifiersInSelectClauses.
func TestSelectListEscapesDelimiters(t *testing.T) {
	qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	query, _, err := qb.Select("t", []cdt.Expression{cdt.As(cdt.Col(`weird"col`), `alias"name`)}, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, `SELECT "weird""col" AS "alias""name" FROM "t";`, query)
}

// Text that is not a name is refused instead of reaching the SQL unquoted.
func TestSelectListRefusesSQLInNames(t *testing.T) {
	qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	for _, name := range []string{"COUNT(*)", "col AS alias", "a, b", "  table .  col  ", "x; DROP TABLE t"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := qb.Select("t", []cdt.Expression{cdt.Col(name)}, nil, nil, nil)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "is not an identifier")
		})
	}
	for _, columns := range [][]cdt.Expression{nil, {nil}} {
		_, _, err := qb.Select("t", columns, nil, nil, nil)
		require.Error(t, err)
	}
}

// Arguments in the select list come first: its placeholders are numbered
// before the joins', WHERE's and the options'.
func TestSelectListArgumentsLead(t *testing.T) {
	qb := builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})
	limit := 5
	query, args, err := qb.Select(
		"items",
		[]cdt.Expression{
			cdt.Col("id"),
			cdt.As(cdt.Compare(cdt.Col("price"), "*", cdt.Param(1.2)), "gross"),
		},
		nil,
		&options.QueryOptions{Limit: &limit},
		cdt.NewExpr().Column("price").Op(">").Value(10),
	)
	require.NoError(t, err)
	assert.Equal(t, `SELECT "id", "price" * $1 AS "gross" FROM "items" WHERE "price" > $2 LIMIT $3;`, query)
	assert.Equal(t, []any{1.2, 10, 5}, args)
}

func TestBuilderEscapedIdentifiersInSelectClauses(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)
	having := "COUNT(*) > 1"

	sql, args, err := qb.Select(
		"user`table",
		[]cdt.Expression{
			cdt.As(cdt.Col("user`table.id`col"), "alias`name"),
			cdt.As(cdt.RawExpr("COUNT(*)"), "total"),
			cdt.Col("user`table.*"),
		},
		[]cdt.Join{{
			Type:  "INNER",
			Table: "org`table",
			Alias: "o`alias",
			Conditions: cdt.JoinCdts{{
				Left:  "org`id",
				Right: "id`col",
			}},
		}},
		&options.QueryOptions{
			GroupBy:         cdt.Cols("user`table.id`col"),
			HavingCondition: cdt.RawExpr(having),
			OrderBy:         []options.OrderBy{{Expr: cdt.Col("user`table.id`col"), Direction: "DESC"}},
		},
		cdt.NewExpr().Column("user`table.id`col").Op("=").Value(10),
	)

	require.NoError(t, err)
	assert.Equal(t, "SELECT `user``table`.`id``col` AS `alias``name`, COUNT(*) AS `total`, `user``table`.* FROM `user``table` INNER JOIN `org``table` AS `o``alias` ON `user``table`.`org``id` = `o``alias`.`id``col` WHERE `user``table`.`id``col` = ? GROUP BY `user``table`.`id``col` HAVING COUNT(*) > 1 ORDER BY `user``table`.`id``col` DESC;", sql)
	assert.Equal(t, []any{10}, args)
}

func TestSelectParameterizedHavingCondition(t *testing.T) {
	dialect := sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	sql, args, err := qb.Select(
		"users",
		[]cdt.Expression{cdt.Col("department"), cdt.As(cdt.RawExpr("COUNT(*)"), "total")},
		nil,
		&options.QueryOptions{
			GroupBy: cdt.Cols("department"),
			HavingCondition: cdt.NewExpr().
				ColumnRaw("COUNT(*)").
				Op(">").
				Value(3),
			OrderBy: []options.OrderBy{{Expr: cdt.Col("department"), Direction: "ASC"}},
		},
		cdt.NewExpr().Column("active").Op("=").Value(true),
	)

	require.NoError(t, err)
	assert.Equal(t, `SELECT "department", COUNT(*) AS "total" FROM "users" WHERE "active" = $1 GROUP BY "department" HAVING COUNT(*) > $2 ORDER BY "department" ASC;`, sql)
	assert.Equal(t, []any{true, 3}, args)
}

func TestMySQLMutationOrderByLimitWithoutJoins(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)
	limit := 5
	opts := &options.QueryOptions{
		Limit:   &limit,
		OrderBy: []options.OrderBy{{Expr: cdt.Col("created_at"), Direction: "DESC"}},
	}

	updateSQL, updateArgs, err := qb.Update(
		"users",
		map[string]any{"name": "Ada"},
		nil,
		cdt.NewExpr().Column("id").Op("=").Value(1),
		opts,
	)
	require.NoError(t, err)
	assert.Equal(t, "UPDATE `users` SET `name` = ? WHERE `id` = ? ORDER BY `created_at` DESC LIMIT ?;", updateSQL)
	assert.Equal(t, []any{"Ada", 1, 5}, updateArgs)

	deleteSQL, deleteArgs, err := qb.Delete(
		"users",
		nil,
		cdt.NewExpr().Column("active").Op("=").Value(false),
		opts,
	)
	require.NoError(t, err)
	assert.Equal(t, "DELETE FROM `users` WHERE `active` = ? ORDER BY `created_at` DESC LIMIT ?;", deleteSQL)
	assert.Equal(t, []any{false, 5}, deleteArgs)
}

func TestMutationOrderByLimitUnsupportedDialects(t *testing.T) {
	limit := 5
	opts := &options.QueryOptions{Limit: &limit}

	cases := []struct {
		name string
		qb   builder.QueryBuilder
	}{
		{name: "postgres", qb: builder.NewPostgresQueryBuilder(sqldialect.PostgresDialect{})},
		{name: "sqlite", qb: builder.NewSQLiteQueryBuilder(sqldialect.SQLiteDialect{})},
		{name: "mssql", qb: builder.NewMSSQLQueryBuilder(sqldialect.MSSQLDialect{})},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := tc.qb.Update(
				"users",
				map[string]any{"name": "Ada"},
				nil,
				cdt.NewExpr().Column("id").Op("=").Value(1),
				opts,
			)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "does not support OrderBy or Limit")
		})
	}
}

func TestMySQLMutationOrderByLimitWithJoinReturnsError(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)
	limit := 5

	_, _, err := qb.Update(
		"users",
		map[string]any{"name": "Ada"},
		[]cdt.Join{{
			Type:  "INNER",
			Table: "profiles",
			Conditions: cdt.JoinCdts{{
				Left:  "id",
				Right: "user_id",
			}},
		}},
		cdt.NewExpr().Column("active").Op("=").Value(true),
		&options.QueryOptions{Limit: &limit},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support OrderBy or Limit with joined")
}

func TestMutationOffsetReturnsExplicitError(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)
	offset := 10

	_, _, err := qb.Delete(
		"users",
		nil,
		cdt.NewExpr().Column("active").Op("=").Value(false),
		&options.QueryOptions{Offset: &offset},
	)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not support Offset")
}

func TestInserts_MySQL(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	tests := []struct {
		name          string
		table         string
		data          []map[string]any
		expectedQuery string
		expectedArgs  []any
	}{
		{
			name:          "single row",
			table:         "users",
			data:          []map[string]any{{"id": 1, "name": "Alice"}},
			expectedQuery: "INSERT INTO `users` (`id`, `name`) VALUES (?, ?);",
			expectedArgs:  []any{1, "Alice"},
		},
		{
			name:  "multiple rows",
			table: "users",
			data: []map[string]any{
				{"id": 1, "name": "Alice"},
				{"id": 2, "name": "Bob"},
			},
			expectedQuery: "INSERT INTO `users` (`id`, `name`) VALUES (?, ?), (?, ?);",
			expectedArgs:  []any{1, "Alice", 2, "Bob"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query, args, err := qb.Inserts(tt.table, tt.data, nil)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedQuery, query)
			assert.Equal(t, tt.expectedArgs, args)
		})
	}
}

func TestInserts_Postgres(t *testing.T) {
	dialect := sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	tests := []struct {
		name          string
		table         string
		data          []map[string]any
		expectedQuery string
		expectedArgs  []any
	}{
		{
			name:  "multiple rows",
			table: "users",
			data: []map[string]any{
				{"id": 1, "name": "Alice"},
				{"id": 2, "name": "Bob"},
			},
			expectedQuery: `INSERT INTO "users" ("id", "name") VALUES ($1, $2), ($3, $4);`,
			expectedArgs:  []any{1, "Alice", 2, "Bob"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query, args, err := qb.Inserts(tt.table, tt.data, nil)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedQuery, query)
			assert.Equal(t, tt.expectedArgs, args)
		})
	}
}

func TestInserts_MSSQL(t *testing.T) {
	dialect := sqldialect.MSSQLDialect{}
	qb := builder.NewMSSQLQueryBuilder(dialect)

	tests := []struct {
		name          string
		table         string
		data          []map[string]any
		expectedQuery string
		expectedArgs  []any
	}{
		{
			name:  "multiple rows",
			table: "users",
			data: []map[string]any{
				{"id": 1, "name": "Alice"},
				{"id": 2, "name": "Bob"},
			},
			expectedQuery: "INSERT INTO [users] ([id], [name]) VALUES (@p1, @p2), (@p3, @p4);",
			expectedArgs:  []any{1, "Alice", 2, "Bob"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query, args, err := qb.Inserts(tt.table, tt.data, nil)
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedQuery, query)
			assert.Equal(t, tt.expectedArgs, args)
		})
	}
}

func TestInserts_EmptyDataError(t *testing.T) {
	dialect := sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	_, _, err := qb.Inserts("users", []map[string]any{}, nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "no data provided")
}

// SQLiteTestDialect is a test helper that implements cdt.SQLDialect for SQLite testing.
type SQLiteTestDialect struct {
	*sqldialect.MySQLDialect
}

// _ ensures SQLiteTestDialect implements cdt.SQLDialect
var _ cdt.SQLDialect = (*SQLiteTestDialect)(nil)

// ==================== MySQL JOIN Tests ====================

// TestMysqlUpdateWithJoinAndCondition tests UPDATE with JOIN and WHERE condition
func TestMysqlUpdateWithJoinAndCondition(t *testing.T) {
	dialect := &sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	data := map[string]any{
		"status": "active",
	}
	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "orders",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("orders.amount").Op(">").Value(100)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"UPDATE `users` INNER JOIN `orders` ON `users`.`id` = `orders`.`user_id` SET `users`.`status` = ? WHERE `orders`.`amount` > ?;",
		query,
	)
	assert.Len(t, args, 2) // 1 for SET, 1 for WHERE condition
}

// TestMysqlDeleteWithJoinAndCondition tests DELETE with JOIN and WHERE condition
func TestMysqlDeleteWithJoinAndCondition(t *testing.T) {
	dialect := &sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	joins := []cdt.Join{
		{
			Type:  "LEFT",
			Table: "subscriptions",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("subscriptions.status").Op("=").Value("canceled")

	query, args, err := qb.Delete("users", joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"DELETE `users` FROM `users` LEFT JOIN `subscriptions` ON `users`.`id` = `subscriptions`.`user_id` WHERE `subscriptions`.`status` = ?;",
		query,
	)
	assert.Len(t, args, 1)
}

// ==================== PostgreSQL JOIN Tests ====================

// TestPostgresUpdateWithJoin tests PostgreSQL UPDATE with JOIN using FROM clause
func TestPostgresUpdateWithJoin(t *testing.T) {
	dialect := &sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	data := map[string]any{
		"status": "verified",
	}
	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "accounts",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("accounts.verified").Op("=").Value(true)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		`UPDATE "users" SET "status" = $1 FROM "accounts" WHERE "users"."id" = "accounts"."user_id" AND ("accounts"."verified" = $2);`,
		query,
	)
	assert.Len(t, args, 2)
}

func TestPostgresUpdateWithJoinOnCondition(t *testing.T) {
	dialect := &sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	data := map[string]any{"status": "verified"}
	joins := []cdt.Join{
		{
			Type:       "INNER",
			Table:      "accounts",
			Alias:      "a",
			Conditions: cdt.JoinCdts{{Left: "id", Right: "user_id"}},
			On:         cdt.IsNull("a.deleted_at"),
		},
	}
	condition := cdt.NewExpr().Column("a.verified").Op("=").Value(true)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		`UPDATE "users" SET "status" = $1 FROM "accounts" AS "a" WHERE "users"."id" = "a"."user_id" AND ("a"."deleted_at" IS NULL) AND ("a"."verified" = $2);`,
		query,
	)
	assert.Equal(t, []any{"verified", true}, args)
}

func TestPostgresUpdateWithJoinOnOnlyCondition(t *testing.T) {
	dialect := &sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	data := map[string]any{"status": "archived"}
	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "accounts",
			Alias: "a",
			On:    cdt.IsNull("a.deleted_at"),
		},
	}
	condition := cdt.NewExpr().Column("users.account_id").Op("=").Value(10)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		`UPDATE "users" SET "status" = $1 FROM "accounts" AS "a" WHERE ("a"."deleted_at" IS NULL) AND ("users"."account_id" = $2);`,
		query,
	)
	assert.Equal(t, []any{"archived", 10}, args)
}

// TestPostgresDeleteWithJoin tests PostgreSQL DELETE with JOIN using USING clause
func TestPostgresDeleteWithJoin(t *testing.T) {
	dialect := &sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "logs",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("logs.action").Op("=").Value("delete_request")

	query, args, err := qb.Delete("users", joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		`DELETE FROM "users" USING "logs" WHERE "users"."id" = "logs"."user_id" AND ("logs"."action" = $1);`,
		query,
	)
	assert.Len(t, args, 1)
}

func TestPostgresDeleteWithJoinOnCondition(t *testing.T) {
	dialect := &sqldialect.PostgresDialect{}
	qb := builder.NewPostgresQueryBuilder(dialect)

	joins := []cdt.Join{
		{
			Type:       "INNER",
			Table:      "logs",
			Alias:      "l",
			Conditions: cdt.JoinCdts{{Left: "id", Right: "user_id"}},
			On:         cdt.IsNull("l.deleted_at"),
		},
	}
	condition := cdt.NewExpr().Column("l.action").Op("=").Value("delete_request")

	query, args, err := qb.Delete("users", joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		`DELETE FROM "users" USING "logs" AS "l" WHERE "users"."id" = "l"."user_id" AND ("l"."deleted_at" IS NULL) AND ("l"."action" = $1);`,
		query,
	)
	assert.Equal(t, []any{"delete_request"}, args)
}

// ==================== MSSQL JOIN Tests ====================

// TestMSSQLUpdateWithJoin tests MSSQL UPDATE with JOIN
func TestMSSQLUpdateWithJoin(t *testing.T) {
	dialect := &sqldialect.MSSQLDialect{}
	qb := builder.NewMSSQLQueryBuilder(dialect)

	data := map[string]any{
		"department": "Sales",
	}
	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "teams",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("teams.active").Op("=").Value(true)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"UPDATE [users] SET [department] = @p1 FROM [users] INNER JOIN [teams] ON [users].[id] = [teams].[user_id] WHERE [teams].[active] = @p2;",
		query,
	)
	assert.Len(t, args, 2)
}

// TestMSSQLDeleteWithJoin tests MSSQL DELETE with JOIN
func TestMSSQLDeleteWithJoin(t *testing.T) {
	dialect := &sqldialect.MSSQLDialect{}
	qb := builder.NewMSSQLQueryBuilder(dialect)

	joins := []cdt.Join{
		{
			Type:  "LEFT",
			Table: "departments",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "dept_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("departments.status").Op("=").Value("inactive")

	query, args, err := qb.Delete("users", joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"DELETE [users] FROM [users] LEFT JOIN [departments] ON [users].[id] = [departments].[dept_id] WHERE [departments].[status] = @p1;",
		query,
	)
	assert.Len(t, args, 1)
}

// ==================== SQLite JOIN Tests ====================

// TestSQLiteUpdateWithJoin tests SQLite UPDATE with JOIN (should work)
func TestSQLiteUpdateWithJoin(t *testing.T) {
	dialect := &sqldialect.SQLiteDialect{}
	qb := builder.NewSQLiteQueryBuilder(dialect)

	data := map[string]any{
		"active": 1,
	}
	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "profiles",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("profiles.verified").Op("=").Value(1)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"UPDATE `users` SET `active` = ? FROM `profiles` WHERE `users`.`id` = `profiles`.`user_id` AND (`profiles`.`verified` = ?);",
		query,
	)
	assert.Len(t, args, 2)
}

func TestSQLiteUpdateWithJoinOnCondition(t *testing.T) {
	dialect := &sqldialect.SQLiteDialect{}
	qb := builder.NewSQLiteQueryBuilder(dialect)

	data := map[string]any{"active": 1}
	joins := []cdt.Join{
		{
			Type:       "INNER",
			Table:      "profiles",
			Alias:      "p",
			Conditions: cdt.JoinCdts{{Left: "id", Right: "user_id"}},
			On:         cdt.IsNull("p.deleted_at"),
		},
	}
	condition := cdt.NewExpr().Column("p.verified").Op("=").Value(1)

	query, args, err := qb.Update("users", data, joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(
		t,
		"UPDATE `users` SET `active` = ? FROM `profiles` AS `p` WHERE `users`.`id` = `p`.`user_id` AND (`p`.`deleted_at` IS NULL) AND (`p`.`verified` = ?);",
		query,
	)
	assert.Equal(t, []any{1, 1}, args)
}

// SQLite's DELETE cannot join, so the rows come from a subquery that does.
func TestSQLiteDeleteWithJoin(t *testing.T) {
	dialect := &sqldialect.SQLiteDialect{}
	qb := builder.NewSQLiteQueryBuilder(dialect)

	joins := []cdt.Join{
		{
			Type:  "INNER",
			Table: "archive",
			Conditions: cdt.JoinCdts{
				{Left: "id", Right: "user_id"},
			},
		},
	}
	condition := cdt.NewExpr().Column("archive.status").Op("=").Value("old")

	query, args, err := qb.Delete("users", joins, condition, nil)

	require.NoError(t, err)
	assert.Equal(t, "DELETE FROM `users` WHERE _rowid_ IN (SELECT `users`._rowid_ FROM `users` "+
		"INNER JOIN `archive` ON `users`.`id` = `archive`.`user_id` WHERE `archive`.`status` = ?);", query)
	assert.Equal(t, []any{"old"}, args)
}

// TestSQLiteDeleteWithoutJoinWorks tests SQLite DELETE without JOINs still works
func TestSQLiteDeleteWithoutJoinWorks(t *testing.T) {
	dialect := &sqldialect.SQLiteDialect{}
	qb := builder.NewSQLiteQueryBuilder(dialect)

	condition := cdt.NewExpr().Column("id").Op("=").Value(123)

	query, args, err := qb.Delete("users", nil, condition, nil)

	require.NoError(t, err)
	assert.Contains(t, query, "DELETE FROM `users`")
	assert.Contains(t, query, "WHERE")
	assert.Len(t, args, 1)
}

// ==================== Backwards Compatibility Tests ====================

// TestUpdateBackwardsCompatibilityWithNilJoins tests UPDATE with nil joins works
func TestUpdateBackwardsCompatibilityWithNilJoins(t *testing.T) {
	dialect := &sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	data := map[string]any{
		"email": "new@example.com",
	}
	condition := cdt.NewExpr().Column("id").Op("=").Value(42)

	query, args, err := qb.Update("users", data, nil, condition, nil)

	require.NoError(t, err)
	assert.Contains(t, query, "UPDATE `users`")
	assert.NotContains(t, query, "JOIN")
	assert.Len(t, args, 2)
}

// TestDeleteBackwardsCompatibilityWithNilJoins tests DELETE with nil joins works
func TestDeleteBackwardsCompatibilityWithNilJoins(t *testing.T) {
	dialect := &sqldialect.MySQLDialect{}
	qb := builder.NewMySQLQueryBuilder(dialect)

	condition := cdt.NewExpr().Column("status").Op("=").Value("inactive")

	query, args, err := qb.Delete("users", nil, condition, nil)

	require.NoError(t, err)
	assert.Contains(t, query, "DELETE FROM `users`")
	assert.NotContains(t, query, "JOIN")
	assert.Len(t, args, 1)
}
