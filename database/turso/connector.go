package turso

import (
	"context"
	"database/sql/driver"
	"fmt"
	"strings"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// connector wraps the driver's so that every connection the pool opens is set up the way the database
// package expects, which the driver's defaults are not: foreign keys are off on a new connection, and
// synchronous is FULL.
type connector struct {
	inner driver.Connector
}

// Connect recovers the driver's panic: its library loader panics inside a sync.Once when it cannot
// write the library to disk, and every later call dereferences nil. Neither may reach the program, and
// database/sql's background opener would not survive it.
func (c connector) Connect(ctx context.Context) (conn driver.Conn, err error) {
	defer func() {
		if r := recover(); r != nil {
			conn, err = nil, fault.New(database.ErrOpen, "panic", fmt.Sprint(r))
		}
	}()
	inner, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	// Asserted once here, so no call has to check.
	cn, ok := inner.(driverConn)
	if !ok {
		_ = inner.Close()
		return nil, fault.New(database.ErrOpen, "driver", fmt.Sprintf("%T lacks the context interfaces", inner))
	}
	for _, setting := range []string{"PRAGMA foreign_keys=ON", "PRAGMA synchronous=NORMAL"} {
		if _, err := cn.ExecContext(ctx, setting, nil); err != nil {
			_ = inner.Close()
			return nil, err
		}
	}
	return &poolConn{driverConn: cn}, nil
}

func (c connector) Driver() driver.Driver { return c.inner.Driver() }

// driverConn is what the driver's connection must offer for the wrapper to forward to it.
type driverConn interface {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
	driver.ConnPrepareContext
}

// poolConn is the driver's connection with the parts the driver gets wrong replaced: statements are
// forwarded as they are (promoted from the embedded connection), transactions and the ping are not.
type poolConn struct {
	driverConn
	// broken is set when a ROLLBACK failed: the connection may still be inside a transaction, and the
	// pool must throw it away instead of handing it on. database/sql holds the connection's lock when it
	// calls the methods below, as it does around Commit and Rollback.
	broken bool
}

var (
	_ driver.ConnBeginTx     = (*poolConn)(nil)
	_ driver.Pinger          = (*poolConn)(nil)
	_ driver.SessionResetter = (*poolConn)(nil)
	_ driver.Validator       = (*poolConn)(nil)
)

// ResetSession and IsValid exist together for one reason: database/sql discards a transaction's
// connection when the transaction's context ends, unless the driver offers both. A timeout inside a
// transaction would then close the pool's only connection, and Turso's lock on the file with it. Nothing
// is left to reset: the transaction is rolled back before the connection returns to the pool.
func (c *poolConn) ResetSession(context.Context) error {
	if c.broken {
		return driver.ErrBadConn
	}
	return nil
}

func (c *poolConn) IsValid() bool { return !c.broken }

func (c *poolConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// BeginTx takes the write lock at once, as BEGIN IMMEDIATE does on SQLite: a transaction that reads and
// then writes would otherwise fail with "database snapshot is stale" when another committed in
// between, and the busy timeout would not help. opts are ignored: database never passes any.
func (c *poolConn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE", nil); err != nil {
		// The driver checks the context again after the statement ran, so an error can come back with
		// the transaction begun and the write lock held; database/sql would return the connection to the
		// pool like that. Rolling back outside ctx, which has ended, fails when no transaction began,
		// and that is ignored. The connection is not marked broken for a busy or canceled BEGIN, only
		// when the ROLLBACK of a begun transaction fails, as tx.Rollback does.
		_, rerr := c.ExecContext(context.Background(), "ROLLBACK", nil)
		if rerr != nil && !strings.Contains(rerr.Error(), "no transaction is active") {
			c.broken = true
		}
		return nil, err
	}
	return &tx{conn: c}, nil
}

// Ping closes its rows, which the driver's own Ping does not: it drops them, and each probe would leak
// an unfinalized statement.
func (c *poolConn) Ping(ctx context.Context) error {
	rows, err := c.QueryContext(ctx, "SELECT 1", nil)
	if err != nil {
		return err
	}
	return rows.Close()
}

type tx struct {
	conn *poolConn
}

// Commit rolls back when COMMIT fails: the driver leaves the transaction open on the connection (a
// deferred foreign key fails here), and the pool would hand the connection to the next caller inside
// it. The commit's error is the one returned. driver.Tx gives no context.
func (t *tx) Commit() error {
	_, err := t.conn.ExecContext(context.Background(), "COMMIT", nil)
	if err != nil {
		// The rollback's own error is dropped for the commit's, but not forgotten: the connection is
		// marked so the pool discards it.
		_ = t.Rollback()
	}
	return err
}

// Rollback marks the connection broken when ROLLBACK fails: it may still be inside the transaction.
func (t *tx) Rollback() error {
	_, err := t.conn.ExecContext(context.Background(), "ROLLBACK", nil)
	if err != nil {
		t.conn.broken = true
	}
	return err
}
