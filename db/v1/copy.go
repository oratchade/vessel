package v1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"

	"tounilab.com/vessel/db/v1/dberror"
	"tounilab.com/vessel/internal/pkg/otel"
	"tounilab.com/vessel/internal/pkg/sqldialect"
)

// CopyTo implements DB and Tx.
func (pg *Postgres) CopyTo(ctx context.Context, w io.Writer, sql string) (int64, error) {
	start := time.Now()
	c, span := otel.UseTracer(ctx, "postgres.CopyTo",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			semconv.DBSystemNamePostgreSQL,
			semconv.DBOperationName("copy"),
		))
	defer span.End()
	rows, err := pg.copyTo(c, w, sql)
	if err == nil {
		err = c.Err()
	}
	if err != nil {
		err = fmt.Errorf("postgres.CopyTo: %w", err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		pg.safeLogger.Error(err)
		return 0, err
	}
	span.SetStatus(codes.Ok, "copy completed")
	pg.safeLogger.QuerySuccess(c, "postgres", "copy", "", time.Since(start), int(rows))
	return rows, nil
}

func (pg *Postgres) copyTo(ctx context.Context, w io.Writer, sql string) (int64, error) {
	var conn *pgconn.PgConn
	switch querier := pg.querier.(type) {
	case *pgxpool.Pool:
		borrowed, err := querier.Acquire(ctx)
		if err != nil {
			return 0, fmt.Errorf("failed to acquire a connection: %w", pg.errorMapper.MapError(err))
		}
		defer borrowed.Release()
		conn = borrowed.Conn().PgConn()
	case pgx.Tx:
		// Conn still answers once the transaction has ended, with a connection that
		// may be another caller's by then; a statement does not.
		if _, err := querier.Exec(ctx, ""); err != nil {
			return 0, fmt.Errorf("failed to use the transaction: %w", pg.errorMapper.MapError(err))
		}
		conn = querier.Conn().PgConn()
	default:
		return 0, fmt.Errorf("unexpected querier type %T", pg.querier)
	}

	// A cancel packet can be accepted without stopping the COPY. Bound the
	// remaining reads as well as the packet exchange, starting at the first error.
	copyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var timer *time.Timer
	out := &copyWriter{ctx: ctx, w: w, stop: func() error {
		timer = time.AfterFunc(copyStopTimeout, cancel)
		return conn.CancelRequest(copyCtx)
	}}
	tag, err := conn.CopyTo(copyCtx, out, sql)
	if timer != nil {
		timer.Stop()
	}
	if out.panicValue != nil {
		panic(out.panicValue)
	}
	if out.err != nil {
		return 0, fmt.Errorf("failed to write the output: %w", out.err)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to execute query: %w", pg.errorMapper.MapError(err))
	}
	return tag.RowsAffected(), nil
}

const (
	copyStopTimeout = 5 * time.Second
	// What a stopped copy may still send: more than the buffers between the server and
	// here hold.
	copyStopBytes = 64 << 20
)

// copyWriter keeps the connection usable when w fails. pgx closes it on a write
// error, and a transaction could then not roll back. So the first error is kept, the
// server told to stop, and the little it still sends dropped. The request is sent from
// Write, while the COPY runs, so it cannot reach a later statement. When it cannot be
// sent, or changes nothing (a load balancer may give it to another server), pgx closes
// the connection rather than read the whole result.
type copyWriter struct {
	ctx        context.Context
	w          io.Writer
	stop       func() error
	err        error
	dropped    int
	panicValue any
}

func (c *copyWriter) Write(p []byte) (int, error) {
	if c.err != nil {
		c.dropped += len(p)
		if c.dropped > copyStopBytes {
			return 0, errors.New("the server did not stop the copy")
		}
		return len(p), nil
	}
	// pgx may have buffered the entire result before cancellation.
	if c.ctx != nil && c.ctx.Err() != nil {
		return len(p), nil
	}
	n, err := c.write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	if err == nil {
		return n, nil
	}
	c.err = err
	if err := c.stop(); err != nil {
		return n, fmt.Errorf("stop the copy: %w", err)
	}
	return len(p), nil
}

// Let pgx finish the COPY protocol before propagating a panic to the caller.
func (c *copyWriter) write(p []byte) (n int, err error) {
	defer func() {
		if value := recover(); value != nil {
			c.panicValue = value
			err = errors.New("COPY writer panicked")
		}
	}()
	n, err = c.w.Write(p)
	if err != nil {
		return n, fmt.Errorf("write COPY data: %w", err)
	}
	return n, nil
}

func rejectUnsupportedCopy(driver string, dialect sqldialect.CapabilityProvider) error {
	if dialect.Capabilities().CopyTo {
		return nil
	}
	return fmt.Errorf("%s.CopyTo: COPY is PostgreSQL's: %w", driver, dberror.ErrUnsupported)
}

// CopyTo implements DB and Tx. MySQL has no such statement: INTO OUTFILE writes on
// the server.
func (m *MySQL) CopyTo(context.Context, io.Writer, string) (int64, error) {
	return 0, rejectUnsupportedCopy("mysql", sqldialect.MySQLDialect{})
}

// CopyTo implements DB and Tx. SQLite has no such statement.
func (m *SQLITE) CopyTo(context.Context, io.Writer, string) (int64, error) {
	return 0, rejectUnsupportedCopy("sqlite", sqldialect.SQLiteDialect{})
}

// CopyTo implements DB and Tx. MSSQL has no such statement: bcp is a separate tool.
func (m *MSSQL) CopyTo(context.Context, io.Writer, string) (int64, error) {
	return 0, rejectUnsupportedCopy("mssql", sqldialect.MSSQLDialect{})
}
