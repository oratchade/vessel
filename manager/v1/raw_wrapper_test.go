//go:build test

package v1

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	db "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/condition"
)

type wrappedDriver struct{ db.DB }

func TestRawByChecksWrappedDialects(t *testing.T) {
	dm := &DBManager{readWriteEntries: map[string]*DBEntry{"a": {db: wrappedDriver{&db.Postgres{}}}, "b": {db: wrappedDriver{&db.SQLITE{}}}}}
	by := db.RawBy{condition.DialectPostgres: "SELECT $1::int", condition.DialectSQLite: "SELECT ?"}
	_, err := dm.QueryRawFor(context.Background(), by, 1)
	require.ErrorIs(t, err, errSeveralKinds)
	_, err = dm.ExecFor(context.Background(), by, 1)
	require.ErrorIs(t, err, errSeveralKinds)
}
