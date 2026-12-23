//go:build test

package v1

import (
	"context"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/db/v1/dberror"
)

// These drivers have no connection: sending anything would panic.
func TestRawForSendsNothingWithoutAStatement(t *testing.T) {
	ctx := context.Background()
	for dialect, driver := range map[string]dialectRunner{
		"postgres": &Postgres{}, "mysql": &MySQL{}, "sqlite": &SQLITE{}, "mssql": &MSSQL{},
	} {
		t.Run(dialect, func(t *testing.T) {
			assert.Equal(t, dialect, driver.Dialect())
			others := RawBy{"postgres": "1", "mysql": "2", "sqlite": "3", "mssql": "4"}
			maps.DeleteFunc(others, func(key, _ string) bool { return key == dialect })
			for name, by := range map[string]RawBy{"others": others, "none": {}, "nil": nil} {
				_, err := driver.QueryRawFor(ctx, by)
				require.ErrorIs(t, err, dberror.ErrUnsupportedDialect, name)
				require.ErrorIs(t, err, dberror.ErrUnsupported, name)
				require.ErrorContains(t, err, dialect, name)
				_, err = driver.ExecFor(ctx, by)
				require.ErrorIs(t, err, dberror.ErrUnsupportedDialect, name)
			}

			// A key no database answers to is a mistake wherever it runs, not a
			// statement for another database.
			for _, key := range []string{"sqlserver", "postgresql", "Postgres", ""} {
				_, err := driver.ExecFor(ctx, RawBy{dialect: "SELECT 1", key: "SELECT 1"})
				require.ErrorContains(t, err, "is not a dialect", key)
				require.NotErrorIs(t, err, dberror.ErrUnsupported, key)
			}
		})
	}
}
