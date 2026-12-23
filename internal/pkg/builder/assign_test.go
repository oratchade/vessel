//go:build test

package builder_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/internal/pkg/builder"
	"tounilab.com/vessel/internal/pkg/sqldialect"
	cdt "tounilab.com/vessel/pkg/query/condition"
)

// MySQL assigns left to right, so a column follows the values that read it,
// whatever the case or qualifier it is read with, and the arguments follow the
// assignments. The other databases keep the sorted order.
func TestUpdateOrdersAssignmentsOnMySQL(t *testing.T) {
	data := map[string]any{
		"a": 1,
		"b": cdt.Coalesce(cdt.Col("A"), 2),
		"c": cdt.Coalesce(cdt.Col("t.b"), 3),
		"d": cdt.Coalesce(cdt.Col("d"), 4),
	}
	where := cdt.Compare(cdt.Col("id"), "=", 9)

	sql, args, err := builder.NewMySQLQueryBuilder(&sqldialect.MySQLDialect{}).Update("t", data, nil, where, nil)
	require.NoError(t, err)
	assert.Equal(t, "UPDATE `t` SET `c` = COALESCE(`t`.`b`, ?), `b` = COALESCE(`A`, ?), `a` = ?, "+
		"`d` = COALESCE(`d`, ?) WHERE `id` = ?;", sql)
	assert.Equal(t, []any{3, 2, 1, 4, 9}, args)

	sql, args, err = builder.NewSQLiteQueryBuilder(&sqldialect.SQLiteDialect{}).Update("t", data, nil, where, nil)
	require.NoError(t, err)
	assert.Equal(t, "UPDATE `t` SET `a` = ?, `b` = COALESCE(`A`, ?), `c` = COALESCE(`t`.`b`, ?), "+
		"`d` = COALESCE(`d`, ?) WHERE `id` = ?;", sql)
	assert.Equal(t, []any{1, 2, 3, 4, 9}, args)
}

// A joined table's column of the same name is not the assigned one.
func TestJoinedUpdateIgnoresTheOtherTablesColumns(t *testing.T) {
	joins := []cdt.Join{{Table: "s", Conditions: cdt.JoinCdts{{Left: "id", Right: "t_id"}}}}
	sql, _, err := builder.NewMySQLQueryBuilder(&sqldialect.MySQLDialect{}).
		Update("t", map[string]any{"a": cdt.Col("s.b"), "b": cdt.Col("s.a")}, joins, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "UPDATE `t` INNER JOIN `s` ON `t`.`id` = `s`.`t_id` SET `t`.`a` = `s`.`b`, `t`.`b` = `s`.`a`;", sql)
}

// Raw SQL names columns too: with or without quotes, a qualifier or capitals,
// but not those of another table.
func TestUpdateOrdersRawAssignmentsOnMySQL(t *testing.T) {
	for raw, ordered := range map[string]bool{
		"b": true, "B + 1": true, "`b`": true, "`t` . `b`": true, "db.t.b": true, "f(x,b)": true,
		"s.b": false, "`s`.`b`": false, "bb": false,
		// Text and the incoming row are not the old row, where that is certain.
		"'b'": false, "'it''s b'": false, "VALUES(b)": false, "values ( `b` )": false,
		"concat('b', b)": true, `'\\' + b + ''`: true, `"it's" + b + 'x'`: true, "1 /* ' */ + b + 'x'": true,
		"1 -- '\n + b + 'x'": true, "`it's` + b + 'x'": true,
	} {
		sql, _, err := builder.NewMySQLQueryBuilder(&sqldialect.MySQLDialect{}).
			Update("t", map[string]any{"b": 1, "c": cdt.RawExpr(raw)}, nil, nil, nil)
		require.NoError(t, err)
		want := "UPDATE `t` SET `b` = ?, `c` = " + raw + ";"
		if ordered {
			want = "UPDATE `t` SET `c` = " + raw + ", `b` = ?;"
		}
		assert.Equal(t, want, sql)
	}
}
