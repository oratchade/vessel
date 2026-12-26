//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

func TestCopyToWriterPanicAllowsRollback(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		tx := begin(t, db)
		require.PanicsWithValue(t, "writer", func() { _, _ = tx.CopyTo(ctx, panickingWriter{}, "COPY (SELECT 1) TO STDOUT") })
		require.NoError(t, tx.Rollback(ctx))
	})
}
