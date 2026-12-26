//go:build integration

package v1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

func TestPostgresCatalogLongLookup(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("PostgreSQL only")
		}
		ctx := context.Background()
		name := "vessel_" + strings.Repeat("a", 56)
		fillTable(t, db, name, "id INTEGER")
		found, err := db.TableExists(ctx, name+"b")
		require.NoError(t, err)
		require.False(t, found)
		cols, err := db.Columns(ctx, name+"b")
		require.NoError(t, err)
		require.Empty(t, cols)
	})
}
