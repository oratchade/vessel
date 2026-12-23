//go:build test

package v1

import (
	"testing"

	"github.com/stretchr/testify/require"

	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/condition"
)

// A statement is built before the entry that runs it is chosen, so databases
// of several kinds have no one statement.
func TestBuildersRefuseAManagerOfSeveralKinds(t *testing.T) {
	where := condition.NewExpr().Column("id").Op("=").Value(1)
	build := func(dm *DBManager) error {
		_, _, err := db.NewFluentDB(dm).Update("users").Set("name", "Ada").Where(where).UpdateQuery()
		return err
	}
	kinds := map[string]*DBEntry{"a": {db: &batchDB{}}, "b": {db: &returningBatchDB{}}}
	require.ErrorIs(t, build(&DBManager{readWriteEntries: kinds}), errSeveralKinds)
	_, _, err := db.NewFluentDB(&DBManager{readWriteEntries: kinds}).Select("users", "id").SelectQuery()
	require.ErrorIs(t, err, errSeveralKinds, "reads fall back to the read-write entries")
	require.ErrorContains(t, build(&DBManager{}), "no database entries available")
}
