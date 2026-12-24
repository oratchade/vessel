//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
)

func TestServerNamesWithEmbeddedQuotes(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		ctx := context.Background()
		sql := map[string]string{
			"postgres":  `SELECT 'bad"query timeout'::integer`,
			"mysql":     "SELECT * FROM `bad'query timeout`",
			"sqlserver": "SELECT * FROM [bad'query timeout]",
			"sqlite":    `CREATE TABLE vessel_message (x INTEGER CONSTRAINT "query timeout" CHECK (x > 0))`,
		}[driver]
		_, err := db.Exec(ctx, sql)
		if driver == "sqlite" {
			require.NoError(t, err)
			t.Cleanup(func() { _, _ = db.Exec(ctx, "DROP TABLE vessel_message") })
			_, err = db.Exec(ctx, "INSERT INTO vessel_message VALUES (0)")
		}
		require.Error(t, err)
		require.NotErrorIs(t, err, dberror.ErrQueryTimeout)
	})
}
