//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

func TestPostgresNestedDomainNullability(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("PostgreSQL only")
		}
		ctx := context.Background()
		tx := begin(t, db)
		for _, q := range []string{"CREATE DOMAIN vessel_required AS int NOT NULL", "CREATE DOMAIN vessel_child AS vessel_required", "CREATE TABLE vessel_domain_test (x vessel_child)"} {
			_, err := tx.Exec(ctx, q)
			require.NoError(t, err)
		}
		cols, err := tx.Columns(ctx, "vessel_domain_test")
		require.NoError(t, err)
		_, err = tx.Exec(ctx, "INSERT INTO vessel_domain_test VALUES (NULL)")
		require.Error(t, err)
		require.Len(t, cols, 1)
		require.False(t, cols[0].Nullable)
	})
}
