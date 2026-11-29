package database_test

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// Test codes are package variables: fault.Define panics on a repeated number, so defining one in a
// test body would break go test -count=2.
var errOrderNotFound = fault.Define(30401, fault.NotFound, "Order not found")

// engineError stands for what an engine's driver returns.
type engineError struct {
	kind string // "unique", "fk" or "busy"
	key  string
}

func (e *engineError) Error() string {
	if e.kind == "unique" {
		return "UNIQUE constraint failed: " + e.key
	}
	return "engine error: " + e.kind
}

type fakeDialect struct{}

func (fakeDialect) Name() string { return "fake" }

func (fakeDialect) Placeholder(n int) string { return fmt.Sprintf("$%d", n) }

func (fakeDialect) Classify(err error) (fault.Code, string) {
	var ee *engineError
	if !errors.As(err, &ee) {
		return fault.Code{}, ""
	}
	switch ee.kind {
	case "unique":
		return database.ErrUniqueViolation, ee.key
	case "fk":
		return database.ErrForeignKeyViolation, ""
	case "busy":
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

// fakeState is what every connection of one fake database shares: the script the tests set before
// they act, and the log of what the database was asked to do.
type fakeState struct {
	mu  sync.Mutex
	log []string

	execErr      error
	execErrFor   string // when set, execErr applies only to statements containing it
	rowsAffected int64
	columns      []string
	rows         [][]driver.Value
	beginErr     error
	commitErr    error
	rollbackErr  error
}

func (s *fakeState) record(format string, args ...any) {
	s.log = append(s.log, fmt.Sprintf(format, args...))
}

// logged is a copy of the log, safe to read while database/sql's goroutines may still write to it.
func (s *fakeState) logged() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.log...)
}

type fakeDriver struct{}

func (fakeDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use the connector") }

// fakeConnector is opened with sql.OpenDB, so no driver is registered globally.
type fakeConnector struct{ state *fakeState }

func (c *fakeConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeConn{state: c.state}, nil
}

func (c *fakeConnector) Driver() driver.Driver { return fakeDriver{} }

// failingConnector cannot reach the database.
type failingConnector struct{ err error }

func (c failingConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.err }

func (c failingConnector) Driver() driver.Driver { return fakeDriver{} }

type fakeConn struct {
	state *fakeState
	inTx  bool
}

func (c *fakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fake: statements run through ExecerContext and QueryerContext")
}

func (c *fakeConn) Close() error { return nil }

func (c *fakeConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *fakeConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	if c.state.beginErr != nil {
		return nil, c.state.beginErr
	}
	c.state.record("begin")
	c.inTx = true
	return &fakeTx{conn: c}, nil
}

func (c *fakeConn) prefix() string {
	if c.inTx {
		return "tx "
	}
	return ""
}

func values(args []driver.NamedValue) []driver.Value {
	out := make([]driver.Value, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

func (c *fakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.record("%sexec %s %v", c.prefix(), query, values(args))
	if c.state.execErr != nil && strings.Contains(query, c.state.execErrFor) {
		return nil, c.state.execErr
	}
	return fakeResult{rowsAffected: c.state.rowsAffected}, nil
}

func (c *fakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.record("%squery %s %v", c.prefix(), query, values(args))
	return &fakeRows{columns: c.state.columns, rows: append([][]driver.Value(nil), c.state.rows...)}, nil
}

type fakeTx struct{ conn *fakeConn }

func (t *fakeTx) Commit() error {
	t.conn.state.mu.Lock()
	defer t.conn.state.mu.Unlock()
	t.conn.state.record("commit")
	t.conn.inTx = false
	return t.conn.state.commitErr
}

func (t *fakeTx) Rollback() error {
	t.conn.state.mu.Lock()
	defer t.conn.state.mu.Unlock()
	t.conn.state.record("rollback")
	t.conn.inTx = false
	return t.conn.state.rollbackErr
}

type fakeResult struct{ rowsAffected int64 }

func (fakeResult) LastInsertId() (int64, error) { return 0, errors.New("fake: no insert ids") }

func (r fakeResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

type fakeRows struct {
	columns []string
	rows    [][]driver.Value
}

func (r *fakeRows) Columns() []string { return r.columns }

func (r *fakeRows) Close() error { return nil }

func (r *fakeRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

// newDB is a DB over any connector, logging to the returned buffer as JSON.
func newDB(t *testing.T, connector driver.Connector, dialect database.Dialect) (*database.DB, *bytes.Buffer) {
	t.Helper()
	buf := &bytes.Buffer{}
	logger := slog.New(slog.NewJSONHandler(buf, nil))
	db := database.New(sql.OpenDB(connector), dialect, logger)
	t.Cleanup(func() { _ = db.Close() })
	return db, buf
}

func newFakeDB(t *testing.T) (*database.DB, *fakeState, *bytes.Buffer) {
	t.Helper()
	state := &fakeState{rowsAffected: 1}
	db, buf := newDB(t, &fakeConnector{state: state}, fakeDialect{})
	return db, state, buf
}
