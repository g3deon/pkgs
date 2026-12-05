package libsql

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"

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
func (c *conn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	inner, err := c.inner.BeginTx(ctx, opts)
	if err != nil {
		return nil, sanitize(err)
	}
	return &tx{inner: inner}, nil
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
	fresh, err := c.from.dial(ctx)
	if err != nil {
		return err
	}
	_ = c.inner.Close()
	c.inner = fresh
	return c.ping(ctx)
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

type tx struct {
	inner driver.Tx
}

func (t *tx) Commit() error { return sanitize(t.inner.Commit()) }

// Rollback treats "no transaction is active" as done: the rollback exists to end the transaction, and
// the server had ended it. database.InTx would log a warning for each failed statement otherwise.
func (t *tx) Rollback() error {
	err := sanitize(t.inner.Rollback())
	if err != nil && strings.Contains(err.Error(), noTransaction) {
		return nil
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
