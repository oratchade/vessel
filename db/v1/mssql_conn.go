package v1

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	mssql "github.com/denisenkom/go-mssqldb"
)

// openMSSQL is sql.Open with connections the pool drops when a transaction did
// not end cleanly.
func openMSSQL(dsn string) (*sql.DB, error) {
	connector, err := mssql.NewConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("mssql: %w", err)
	}
	return sql.OpenDB(mssqlConnector{connector}), nil
}

type mssqlConnector struct{ *mssql.Connector }

func (c mssqlConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // database/sql compares it with driver.ErrBadConn
	}
	full, ok := conn.(*mssql.Conn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("mssql: unexpected connection type %T", conn)
	}
	return &mssqlConn{Conn: full}, nil
}

// mssqlConn keeps a connection whose transaction may still be open out of the
// pool. The driver commits and rolls back with the context the transaction
// began with. When that has ended, the driver gives up on the answer, and the
// connection went back to the pool with the transaction open and its locks
// held, until something used that connection again. An invalid connection is
// closed instead, and the server then rolls back.
type mssqlConn struct {
	*mssql.Conn

	unfinished bool
}

func (c *mssqlConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.BeginTx(ctx, opts)
	if err != nil {
		c.unfinished = ctx.Err() != nil // it may have begun all the same
		return nil, err                 //nolint:wrapcheck // database/sql compares it with driver.ErrBadConn
	}
	return mssqlTx{Tx: tx, conn: c}, nil
}

func (c *mssqlConn) IsValid() bool { return !c.unfinished && c.Conn.IsValid() }

type mssqlTx struct {
	driver.Tx

	conn *mssqlConn
}

func (t mssqlTx) Commit() error { return t.end(t.Tx.Commit()) }

func (t mssqlTx) Rollback() error { return t.end(t.Tx.Rollback()) }

func (t mssqlTx) end(err error) error {
	if err != nil {
		t.conn.unfinished = true
	}
	return err
}
