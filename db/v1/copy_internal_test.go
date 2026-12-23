//go:build test

package v1

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tounilab.com/vessel/db/v1/dberror"
)

// These drivers have no connection: sending anything would panic.
func TestCopyToSendsNothingWhenUnsupported(t *testing.T) {
	for name, driver := range map[string]copier{"mysql": &MySQL{}, "sqlite": &SQLITE{}, "mssql": &MSSQL{}} {
		n, err := driver.CopyTo(context.Background(), io.Discard, "COPY t TO STDOUT")
		require.ErrorIs(t, err, dberror.ErrUnsupported)
		require.ErrorContains(t, err, name+".CopyTo")
		require.Zero(t, n)
	}
}

var errFull = errors.New("full")

type fullWriter struct{ calls int }

func (w *fullWriter) Write([]byte) (int, error) {
	w.calls++
	return 0, errFull
}

// An error from Write makes pgx close the connection, so it is the last resort.
func TestCopyWriterStops(t *testing.T) {
	chunk := make([]byte, 1<<20)
	full, stops := &fullWriter{}, 0
	w := &copyWriter{w: full, stop: func() error { stops++; return nil }}
	for range copyStopBytes/len(chunk) + 1 {
		n, err := w.Write(chunk)
		require.NoError(t, err)
		require.Len(t, chunk, n)
	}
	_, err := w.Write(chunk)
	require.ErrorContains(t, err, "did not stop")
	require.ErrorIs(t, w.err, errFull, "what the caller is told")
	assert.Equal(t, 1, stops)
	assert.Equal(t, 1, full.calls)

	w = &copyWriter{w: &fullWriter{}, stop: func() error { return io.EOF }}
	_, err = w.Write(chunk)
	require.ErrorIs(t, err, io.EOF)
	require.ErrorIs(t, w.err, errFull)

	var out bytes.Buffer
	w = &copyWriter{w: &out, stop: func() error { return errors.New("not called") }}
	n, err := w.Write([]byte("row"))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.Equal(t, "row", out.String())
}
