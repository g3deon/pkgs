package libsql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// connector wraps the driver's so that nothing it says reaches database/sql unfiltered (see
// sanitize), and for the two things the driver gets wrong: its ping is one database/sql never calls,
// and a rollback the server no longer needs is reported as a failure.
type connector struct {
	inner driver.Connector
}

// driverConn is what the driver's connection must offer for the wrapper to forward to it.
type driverConn interface {
	driver.Conn
	driver.ExecerContext
	driver.QueryerContext
	driver.ConnPrepareContext
	driver.ConnBeginTx
	driver.SessionResetter
}

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	cn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	return &conn{inner: cn, from: c}, nil
}

// dial opens the driver's connection.
func (c connector) dial(ctx context.Context) (driverConn, error) {
	inner, err := c.inner.Connect(ctx)
	if err != nil {
		return nil, sanitize(err)
	}
	// Asserted once here, so no call has to check. The driver is pinned, so this fails only on a bump
	// that changed its connection.
	cn, ok := inner.(driverConn)
	if !ok {
		_ = inner.Close()
		return nil, fault.New(database.ErrOpen, "driver", fmt.Sprintf("%T lacks the context interfaces", inner))
	}
	return cn, nil
}

func (c connector) Driver() driver.Driver { return c.inner.Driver() }

// conn is the driver's connection with its errors made safe.
type conn struct {
	inner driverConn
	from  connector // dials the replacement when Ping finds inner closed
	// foreignKeysOffAtBegin makes the next BeginTx send "PRAGMA foreign_keys=OFF" and BEGIN as one
	// request. Set by the migration guard, consumed by BeginTx. database/sql serializes the use of a
	// connection, so it needs no lock.
	foreignKeysOffAtBegin bool
}

var (
	_ driver.Pinger          = (*conn)(nil)
	_ driver.ExecerContext   = (*conn)(nil)
	_ driver.QueryerContext  = (*conn)(nil)
	_ driver.SessionResetter = (*conn)(nil)
)

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.PrepareContext(context.Background(), query)
}

func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	inner, err := c.inner.PrepareContext(ctx, query)
	if err != nil {
		return nil, sanitize(err)
	}
	s, ok := inner.(innerStmt)
	if !ok {
		_ = inner.Close()
		return nil, &remoteError{text: "libsql: the driver's statement lacks the context interfaces"}
	}
	return &stmt{inner: s}, nil
}

func (c *conn) Close() error { return sanitize(c.inner.Close()) }

func (c *conn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

// BeginTx sends a plain BEGIN, as the driver does: the write lock is taken at the first write, and a
// transaction that read before another committed fails at its write with "database is locked", which the
// dialect classifies and the caller may retry. The engine retries nothing.
//
// The transaction it returns ends through the connection with the context given here (see tx), not
// through the driver's own Commit and Rollback, which use a context that never ends.
//
// After the migration guard asked for it, the BEGIN travels with PRAGMA foreign_keys=OFF in one
// request. SQLite ignores that pragma inside a transaction, so it must come first, and a server that
// closes the stream when a statement ends outside a transaction (Turso Cloud) would lose the setting,
// and the stream with it, if the two were sent apart.
//
// A connection whose stream the server closed (Cloud closes it after every statement outside a
// transaction) is replaced once, as database/sql would for db.BeginTx but does not for the sql.Conn a
// migration holds. A BEGIN has run nothing yet, so the second try repeats nothing.
func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	foreignKeysOff := c.foreignKeysOffAtBegin
	c.foreignKeysOffAtBegin = false
	t, err := c.beginTx(ctx, opts, foreignKeysOff)
	if !errors.Is(err, driver.ErrBadConn) {
		return t, err
	}
	if err := c.replace(ctx); err != nil {
		return nil, err
	}
	return c.beginTx(ctx, opts, foreignKeysOff)
}

func (c *conn) beginTx(ctx context.Context, opts driver.TxOptions, foreignKeysOff bool) (driver.Tx, error) {
	if foreignKeysOff {
		// The driver's own BeginTx refuses these; the combined request would not.
		if opts.ReadOnly || opts.Isolation != driver.IsolationLevel(sql.LevelDefault) {
			return nil, &remoteError{text: "libsql: read-only and isolation levels are not supported"}
		}
		if _, err := c.inner.ExecContext(ctx, "PRAGMA foreign_keys=OFF; BEGIN", nil); err != nil {
			return nil, sanitize(err)
		}
		return &tx{conn: c, ctx: ctx}, nil
	}
	if _, err := c.inner.BeginTx(ctx, opts); err != nil {
		return nil, sanitize(err)
	}
	return &tx{conn: c, ctx: ctx}, nil
}

func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	res, err := c.inner.ExecContext(ctx, query, args)
	if err != nil {
		return nil, sanitize(err)
	}
	return res, nil
}

func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	r, err := c.inner.QueryContext(ctx, query, args)
	if err != nil {
		return nil, sanitize(err)
	}
	return wrapRows(r), nil
}

// Ping asks the server. The driver's own methods are Ping() and PingContext(), and database/sql looks
// for Ping(ctx) only, so without this a readiness probe would answer without a request and stay green
// with the database down.
//
// A connection whose stream the server closed answers driver.ErrBadConn, as Turso Cloud's do after every
// statement outside a transaction (sqld's keep theirs). database/sql retries that for a statement, on
// another connection, but not for Ping: the error would reach the caller with the database up. So Ping
// replaces the connection once, which is what the retry would have done; a second ErrBadConn is a real
// failure and is returned. Ping never runs inside a transaction, so nothing is lost with the old stream.
func (c *conn) Ping(ctx context.Context) error {
	err := c.ping(ctx)
	if !errors.Is(err, driver.ErrBadConn) {
		return err
	}
	if err := c.replace(ctx); err != nil {
		return err
	}
	return c.ping(ctx)
}

// replace dials a new driver connection in place of the one whose stream is gone.
func (c *conn) replace(ctx context.Context) error {
	fresh, err := c.from.dial(ctx)
	if err != nil {
		return err
	}
	_ = c.inner.Close()
	c.inner = fresh
	return nil
}

func (c *conn) ping(ctx context.Context) error {
	r, err := c.QueryContext(ctx, "SELECT 1", nil)
	if err != nil {
		return err
	}
	return r.Close()
}

func (c *conn) ResetSession(ctx context.Context) error {
	return sanitize(c.inner.ResetSession(ctx))
}

// noTransaction is the server's answer to a ROLLBACK when it has already ended the transaction, as it
// may after a failed statement.
const noTransaction = "cannot rollback - no transaction is active"

// rollbackTimeout bounds a rollback, which runs on a context the caller's end cannot reach: the
// caller's context is often what ended, and the server still has to be told.
const rollbackTimeout = 5 * time.Second

// tx is a transaction on the connection that began it. The driver's own Commit and Rollback run on
// context.Background() and would wait as long as the server does, so both go through the connection
// with a context that ends.
type tx struct {
	conn *conn
	ctx  context.Context // the one BeginTx got
}

// Commit ends with the context of BeginTx. When that ends mid-request nobody knows whether the server
// committed: the connection is discarded (driver.ErrBadConn along with the context's error, so the
// caller still reads Timeout or Canceled), because the server may keep the transaction open.
func (t *tx) Commit() error {
	_, err := t.conn.inner.ExecContext(t.ctx, "COMMIT", nil)
	return discardIfOver(sanitize(err))
}

// Rollback treats "no transaction is active" as done: the rollback exists to end the transaction, and
// the server had ended it. database.InTx would log a warning for each failed statement otherwise. It
// runs without the caller's cancellation (a canceled caller still has a transaction to end) but within
// rollbackTimeout.
func (t *tx) Rollback() error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.ctx), rollbackTimeout)
	defer cancel()
	_, err := t.conn.inner.ExecContext(ctx, "ROLLBACK", nil)
	err = discardIfOver(sanitize(err))
	if err != nil && strings.Contains(err.Error(), noTransaction) {
		return nil
	}
	return err
}

// discardIfOver marks the connection unusable when a context ended the request: the answer, and with
// it the state of the transaction, is unknown.
func discardIfOver(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: %w", err, driver.ErrBadConn)
	}
	return err
}

// innerStmt is what the driver's statement must offer.
type innerStmt interface {
	driver.Stmt
	driver.StmtExecContext
	driver.StmtQueryContext
}

type stmt struct {
	inner innerStmt
}

func (s *stmt) Close() error  { return sanitize(s.inner.Close()) }
func (s *stmt) NumInput() int { return s.inner.NumInput() }

func (s *stmt) Exec(args []driver.Value) (driver.Result, error) {
	res, err := s.inner.Exec(args) //nolint:staticcheck // the legacy method every driver.Stmt must have
	return res, sanitize(err)
}

func (s *stmt) Query(args []driver.Value) (driver.Rows, error) {
	r, err := s.inner.Query(args) //nolint:staticcheck // as Exec
	if err != nil {
		return nil, sanitize(err)
	}
	return wrapRows(r), nil
}

func (s *stmt) ExecContext(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	res, err := s.inner.ExecContext(ctx, args)
	return res, sanitize(err)
}

func (s *stmt) QueryContext(ctx context.Context, args []driver.NamedValue) (driver.Rows, error) {
	r, err := s.inner.QueryContext(ctx, args)
	if err != nil {
		return nil, sanitize(err)
	}
	return wrapRows(r), nil
}

// rows is the driver's rows with its errors made safe. Only moving to the next result set can fail
// with a server message in this driver, but every call is covered.
type rows struct {
	inner driver.Rows
	sets  driver.RowsNextResultSet // nil when the driver's rows have one result set only
}

func wrapRows(inner driver.Rows) driver.Rows {
	sets, _ := inner.(driver.RowsNextResultSet)
	return &rows{inner: inner, sets: sets}
}

func (r *rows) Columns() []string { return r.inner.Columns() }

func (r *rows) Close() error { return sanitize(r.inner.Close()) }

func (r *rows) Next(dest []driver.Value) error {
	err := r.inner.Next(dest)
	if err == io.EOF {
		return err
	}
	return sanitize(err)
}

func (r *rows) HasNextResultSet() bool { return r.sets != nil && r.sets.HasNextResultSet() }

func (r *rows) NextResultSet() error {
	if r.sets == nil {
		return io.EOF
	}
	err := r.sets.NextResultSet()
	if err == io.EOF {
		return err
	}
	return sanitize(err)
}
