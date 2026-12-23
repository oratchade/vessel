//go:build test

package condition

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SQLite compares an IN list under the column's collation alone, so a value
// that brings its own is compared by itself.
func TestInWithACollatedValue(t *testing.T) {
	in := In("name", Collate(Param("ann"), "NOCASE"), "bob")
	notIn := NotIn("name", Collate(Param("ann"), "NOCASE"), "bob")
	for _, tc := range []struct {
		cond    Condition
		dialect string
		want    string
	}{
		{in, DialectSQLite, `("name" = (($3) COLLATE "NOCASE") OR "name" = $4)`},
		{notIn, DialectSQLite, `("name" <> (($3) COLLATE "NOCASE") AND "name" <> $4)`},
		{in, DialectPostgres, `"name" IN ((($3) COLLATE "NOCASE"), $4)`},
		{In("name", "ann", "bob"), DialectSQLite, `"name" IN ($3, $4)`},
	} {
		sql, args, err := tc.cond.ToSQL(named{name: tc.dialect}, 3)
		require.NoError(t, err)
		assert.Equal(t, tc.want, sql)
		assert.Equal(t, []any{"ann", "bob"}, args)
	}
}
