//go:build integration

package v1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
)

type cancelFirstRow struct {
	cancel context.CancelFunc
	writes int
}

func (w *cancelFirstRow) Write(p []byte) (int, error) {
	w.writes++
	w.cancel()
	return len(p), nil
}

func TestCopyToStopsWritingBufferedRowsOnCancel(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w := &cancelFirstRow{cancel: cancel}
		n, err := db.CopyTo(ctx, w, "COPY (SELECT generate_series(1,100)) TO STDOUT")
		require.Zero(t, n)
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, 1, w.writes)
	})
}
