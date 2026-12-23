package v1

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
)

var errNoLockKey = errors.New("a named lock needs a key")

// lockID gives any key the form MySQL and MSSQL keep whole: they limit names to
// 64 and 255 characters, and MySQL ignores their case.
func lockID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// queryLock runs a query for one number, `granted`.
func queryLock(ctx context.Context, tx Tx, query string) (int64, error) {
	rows, err := tx.Query(ctx, query)
	if err != nil {
		return 0, fmt.Errorf("named lock: %w", err)
	}
	if len(rows) != 1 || rows[0]["granted"] == nil {
		return 0, fmt.Errorf("named lock: the database could not take the lock")
	}
	return cvToInt64(rows[0]["granted"])
}

// LockNamed implements Tx.
func (pg *Postgres) LockNamed(ctx context.Context, key string) error {
	if key == "" {
		return errNoLockKey
	}
	if _, err := pg.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key); err != nil {
		return fmt.Errorf("named lock: %w", err)
	}
	return nil
}

// TryLockNamed implements Tx.
func (pg *Postgres) TryLockNamed(ctx context.Context, key string) (bool, error) {
	if key == "" {
		return false, errNoLockKey
	}
	rows, err := pg.Query(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1, 0)) AS granted", key)
	if err != nil {
		return false, fmt.Errorf("named lock: %w", err)
	}
	return len(rows) == 1 && rows[0]["granted"] == true, nil
}

// LockNamed implements Tx.
func (m *MSSQL) LockNamed(ctx context.Context, key string) error {
	granted, err := m.appLock(ctx, key, "-1")
	if err == nil && !granted {
		return fmt.Errorf("named lock: the database gave up waiting")
	}
	return err
}

// TryLockNamed implements Tx.
func (m *MSSQL) TryLockNamed(ctx context.Context, key string) (bool, error) {
	return m.appLock(ctx, key, "0")
}

// appLock reports a timeout as false. sp_getapplock returns it, and every other
// failure, as a negative number and not as an error.
func (m *MSSQL) appLock(ctx context.Context, key, timeout string) (bool, error) {
	if key == "" {
		return false, errNoLockKey
	}
	result, err := queryLock(ctx, m, "DECLARE @granted int; "+
		"EXEC @granted = sp_getapplock @Resource = '"+lockID(key)+"', @LockMode = 'Exclusive', "+
		"@LockOwner = 'Transaction', @LockTimeout = "+timeout+"; SELECT @granted AS granted;")
	switch {
	case err != nil:
		return false, err
	case result == -1:
		return false, nil
	case result < 0:
		return false, fmt.Errorf("named lock: sp_getapplock returned %d", result)
	default:
		return true, nil
	}
}

// LockNamed implements Tx. It does nothing; see the interface.
func (m *SQLITE) LockNamed(_ context.Context, key string) error {
	if key == "" {
		return errNoLockKey
	}
	return nil
}

// TryLockNamed implements Tx. It does nothing; see the interface.
func (m *SQLITE) TryLockNamed(ctx context.Context, key string) (bool, error) {
	err := m.LockNamed(ctx, key)
	return err == nil, err
}

// MySQL's named locks belong to the connection and outlive the transaction, so
// vessel gives them back itself. See lockingConn for when it cannot.
const (
	mysqlTakeLock     = "SELECT GET_LOCK("
	mysqlReleaseLocks = "DO RELEASE_ALL_LOCKS()"
)

// LockNamed implements Tx.
func (m *MySQL) LockNamed(ctx context.Context, key string) error {
	granted, err := m.getLock(ctx, key, "-1")
	if err == nil && !granted {
		return fmt.Errorf("named lock: the database gave up waiting")
	}
	return err
}

// TryLockNamed implements Tx.
func (m *MySQL) TryLockNamed(ctx context.Context, key string) (bool, error) {
	return m.getLock(ctx, key, "0")
}

// getLock adds the database's name, because MySQL shares lock names between
// all databases of a server.
func (m *MySQL) getLock(ctx context.Context, key, timeout string) (bool, error) {
	if key == "" {
		return false, errNoLockKey
	}
	select {
	case m.lockGate <- struct{}{}:
		defer func() { <-m.lockGate }()
	case <-ctx.Done():
		return false, fmt.Errorf("named lock: %w", ctx.Err())
	}
	m.namedLock = true
	granted, err := queryLock(ctx, m,
		mysqlTakeLock+"SHA2(CONCAT_WS(' ', '"+lockID(key)+"', DATABASE()), 256), "+timeout+") AS granted")
	return granted == 1, err
}

// endLocked runs statement, COMMIT or ROLLBACK, and only then releases the
// named locks, while the transaction still has its connection. It does nothing
// without such a lock.
func (m *MySQL) endLocked(ctx context.Context, tx *sql.Tx, statement string) error {
	if !m.namedLock {
		return nil
	}
	ctx = context.WithoutCancel(ctx) // as Commit and Rollback, which ignore it
	if _, err := tx.ExecContext(ctx, statement); err != nil {
		return fmt.Errorf("%s: %w", statement, err)
	}
	// On an error the pool closes the connection, which releases them too.
	_, _ = tx.ExecContext(ctx, mysqlReleaseLocks)
	return nil
}

// openMySQL is sql.Open with connections that know when they hold a named lock.
func openMySQL(dsn string) (*sql.DB, error) {
	connector, err := mysql.MySQLDriver{}.OpenConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql: %w", err)
	}
	return sql.OpenDB(lockingConnector{connector}), nil
}

type lockingConnector struct{ driver.Connector }

func (c lockingConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // database/sql compares it with driver.ErrBadConn
	}
	full, ok := conn.(mysqlConn)
	if !ok {
		_ = conn.Close()
		return nil, fmt.Errorf("mysql: unexpected connection type %T", conn)
	}
	return &lockingConn{mysqlConn: full}, nil
}

// mysqlConn is every interface of the driver's connection that database/sql
// looks for.
type mysqlConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.ExecerContext
	driver.QueryerContext
	driver.NamedValueChecker
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

// lockingConn keeps a connection that still holds a named lock out of the pool.
// When a transaction's context ends, database/sql rolls back and pools the
// connection without telling anyone: the lock would stay with it, for nobody.
// An invalid connection is closed instead, and MySQL then releases the lock.
type lockingConn struct {
	mysqlConn

	locked bool
}

func (c *lockingConn) QueryContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Rows, error) {
	if strings.HasPrefix(query, mysqlTakeLock) {
		c.locked = true
	}
	return c.mysqlConn.QueryContext(ctx, query, args) //nolint:wrapcheck // a pass-through
}

func (c *lockingConn) ExecContext(
	ctx context.Context, query string, args []driver.NamedValue,
) (driver.Result, error) {
	result, err := c.mysqlConn.ExecContext(ctx, query, args)
	if err == nil && query == mysqlReleaseLocks {
		c.locked = false
	}
	return result, err //nolint:wrapcheck // a pass-through
}

func (c *lockingConn) IsValid() bool { return !c.locked && c.mysqlConn.IsValid() }
