//go:build integration

package v1_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "tounilab.com/vessel/db/v1"
	"tounilab.com/vessel/db/v1/dberror"
)

const copyCSV = "COPY (SELECT * FROM vessel_copy ORDER BY id) TO STDOUT WITH (FORMAT csv, HEADER true)"

type copier interface {
	CopyTo(ctx context.Context, w io.Writer, sql string) (int64, error)
}

// onPostgres runs fn with an empty vessel_copy table.
func onPostgres(t *testing.T, fn func(t *testing.T, db v1.DB)) {
	t.Helper()
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver != "postgres" {
			t.Skip("COPY is PostgreSQL's")
		}
		fillTable(t, db, "vessel_copy", "id INTEGER PRIMARY KEY, note TEXT, doc JSONB, at TIMESTAMPTZ")
		fn(t, db)
	})
}

func TestCopyToUnsupported(t *testing.T) {
	onEveryDatabase(t, func(t *testing.T, db v1.DB, driver string) {
		if driver == "postgres" {
			t.Skip("PostgreSQL has COPY")
		}
		for name, c := range map[string]copier{"db": db, "tx": begin(t, db)} {
			var out bytes.Buffer
			// Any of them would run this statement if it were sent.
			n, err := c.CopyTo(context.Background(), &out, "SELECT 1")
			require.ErrorIs(t, err, dberror.ErrUnsupported, name)
			assert.Zero(t, n)
			assert.Zero(t, out.Len())
		}
	})
}

// The transaction's own rows, locks and settings: what an archive that drops the
// rows afterwards depends on.
func TestCopyToSeesTheTransaction(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		tx := begin(t, db)
		for _, statement := range []string{
			"LOCK TABLE vessel_copy IN ACCESS EXCLUSIVE MODE",
			"INSERT INTO vessel_copy VALUES (1, 'a', NULL, '2026-01-01 12:00:00+05')",
			"SET LOCAL TIME ZONE 'Asia/Tokyo'",
		} {
			_, err := tx.Exec(ctx, statement)
			require.NoError(t, err)
		}
		var out bytes.Buffer
		n, err := tx.CopyTo(ctx, &out, copyCSV)
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
		assert.Equal(t, "id,note,doc,at\n1,a,,2026-01-01 16:00:00+09\n", out.String())

		_, err = tx.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'")
		require.NoError(t, err)
		out.Reset()
		_, err = tx.CopyTo(ctx, &out, copyCSV)
		require.NoError(t, err)
		assert.Contains(t, out.String(), "2026-01-01 07:00:00+00")
		require.NoError(t, tx.Commit(ctx))

		out.Reset()
		n, err = db.CopyTo(ctx, &out, copyCSV)
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
	})
}

func TestCopyToLoadsBack(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		_, err := db.Exec(ctx, `INSERT INTO vessel_copy VALUES
			(1, NULL, NULL, NULL),
			(2, '', '{"n": 9007199254740993, "s": "a,\"b\""}', '2026-06-30 23:59:59.123456+00'),
			(3, E'two\nlines, "quoted" \\ é', '"text"', 'infinity')`)
		require.NoError(t, err)
		var out bytes.Buffer
		n, err := db.CopyTo(ctx, &out, copyCSV)
		require.NoError(t, err)
		assert.Equal(t, int64(3), n)
		records, err := csv.NewReader(bytes.NewReader(out.Bytes())).ReadAll()
		require.NoError(t, err)
		assert.Len(t, records, 4)

		fillTable(t, db, "vessel_copy_back", "LIKE vessel_copy")
		conn, err := pgx.Connect(ctx, fluentPostgresDSN())
		require.NoError(t, err)
		defer func() { _ = conn.Close(ctx) }()
		_, err = conn.PgConn().CopyFrom(ctx, &out, "COPY vessel_copy_back FROM STDIN WITH (FORMAT csv, HEADER true)")
		require.NoError(t, err)
		for _, query := range []string{
			"(TABLE vessel_copy EXCEPT ALL TABLE vessel_copy_back)",
			"(TABLE vessel_copy_back EXCEPT ALL TABLE vessel_copy)",
			"SELECT * FROM vessel_copy_back WHERE id = 2 AND note IS DISTINCT FROM ''",
			"SELECT * FROM vessel_copy_back WHERE id = 1 AND note IS NOT NULL",
		} {
			rows, err := db.Query(ctx, query)
			require.NoError(t, err)
			assert.Empty(t, rows, query)
		}
	})
}

// failingWriter takes `left` bytes, then fails every write.
type failingWriter struct {
	left  int
	short bool
	calls int
}

var errDiskFull = errors.New("disk full")

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.left >= len(p) {
		w.left -= len(p)
		return len(p), nil
	}
	w.calls++
	if w.short {
		return len(p) - 1, nil
	}
	return 0, errDiskFull
}

func TestCopyToFailingWriter(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		// About 1 GB: reading it to the end would take far longer than the limit below.
		const big = "COPY (SELECT repeat('x', 1000) FROM generate_series(1, 1000000)) TO STDOUT"
		const small = "COPY (SELECT 1) TO STDOUT"
		for name, sql := range map[string]string{"big": big, "small": small} {
			t.Run(name, func(t *testing.T) {
				tx := begin(t, db)
				_, err := tx.Exec(ctx, "INSERT INTO vessel_copy (id) VALUES (1)")
				require.NoError(t, err)
				w := &failingWriter{}
				start := time.Now()
				n, err := tx.CopyTo(ctx, w, sql)
				require.ErrorIs(t, err, errDiskFull)
				assert.NotErrorIs(t, err, dberror.ErrQueryTimeout, "the cancellation is vessel's own")
				assert.Zero(t, n)
				assert.Equal(t, 1, w.calls, "a writer that failed is not called again")
				assert.Less(t, time.Since(start), 2*time.Second)
				require.NoError(t, tx.Rollback(ctx))
				rows, err := db.Query(ctx, "SELECT id FROM vessel_copy")
				require.NoError(t, err)
				assert.Empty(t, rows)

				_, err = db.CopyTo(ctx, &failingWriter{}, sql)
				require.ErrorIs(t, err, errDiskFull)
			})
		}
		_, err := db.CopyTo(ctx, &failingWriter{short: true}, small)
		require.ErrorIs(t, err, io.ErrShortWrite)

		// The cancellation reaches no later statement: it was handled before CopyTo returned.
		for range 50 {
			tx := begin(t, db)
			_, err := tx.CopyTo(ctx, &failingWriter{}, small)
			require.ErrorIs(t, err, errDiskFull)
			require.NoError(t, tx.Rollback(ctx))
			_, err = db.Exec(ctx, "SELECT 1")
			require.NoError(t, err)
		}
	})
}

func TestCopyToErrors(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		ctx := context.Background()
		var out bytes.Buffer
		_, err := db.CopyTo(ctx, &out, "COPY (SELEC 1) TO STDOUT")
		require.ErrorIs(t, err, dberror.ErrSyntaxError)

		// After a server error the transaction is still there to roll back.
		tx := begin(t, db)
		_, err = tx.CopyTo(ctx, &out, "COPY (SELECT 1/0) TO STDOUT")
		require.ErrorContains(t, err, "division by zero")
		require.NoError(t, tx.Rollback(ctx))

		// A finished transaction's connection may be someone else's already.
		tx = begin(t, db)
		require.NoError(t, tx.Commit(ctx))
		out.Reset()
		_, err = tx.CopyTo(ctx, &out, "COPY (SELECT 1) TO STDOUT")
		require.ErrorIs(t, err, pgx.ErrTxClosed)
		assert.Zero(t, out.Len())

		ended, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, err = db.CopyTo(ended, io.Discard, "COPY (SELECT pg_sleep(5)) TO STDOUT")
		require.ErrorIs(t, err, context.DeadlineExceeded)

		// None of these kept a connection.
		assert.Eventually(t, func() bool { // pgx closes a broken one in the background
			stats, err := db.PoolStats()
			return err == nil && stats.InUse == 0
		}, 3*time.Second, 10*time.Millisecond)
		n, err := db.CopyTo(ctx, &out, "COPY (SELECT 1) TO STDOUT")
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
	})
}

// A panicking writer must not put a connection in the middle of a COPY back in the pool.
func TestCopyToPanickingWriter(t *testing.T) {
	onPostgres(t, func(t *testing.T, db v1.DB) {
		assert.Panics(t, func() {
			_, _ = db.CopyTo(context.Background(), panickingWriter{}, "COPY (SELECT 1) TO STDOUT")
		})
		for range 12 {
			_, err := db.Exec(context.Background(), "SELECT 1")
			require.NoError(t, err)
		}
	})
}

type panickingWriter struct{}

func (panickingWriter) Write([]byte) (int, error) { panic("writer") }

func fluentPostgresDSN() string {
	for _, db := range fluentMatrixDatabases() {
		if cfg, ok := db.cfg.(v1.PostgresConfig); ok {
			return cfg.DSN()
		}
	}
	panic("no PostgreSQL in the matrix")
}
