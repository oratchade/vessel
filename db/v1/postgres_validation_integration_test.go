//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/pkg/query/options"
)

func TestPostgresCreateValidatesBeforeLookup(t *testing.T) {
	onEveryServer(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("PostgreSQL only")
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		require.ErrorContains(t, db.CreateDatabase(ctx, "invalid.name", &options.CreateDatabase{IfNotExists: true}), "invalid database name")
	})
}
