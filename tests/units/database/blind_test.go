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
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// A domain fault of the test's own module (399): Wrap must keep the code a fault already holds.
var blindErrDomain = fault.Define(39901, fault.NotFound, "Blind order not found")

// Engine errors the fake dialect knows, as a real engine's dialect knows its driver's errors.
var (
	blindErrUnique  = errors.New("blind engine: unique constraint failed on users.email")
	blindErrForeign = errors.New("blind engine: foreign key constraint failed")
)

// ---------------------------------------------------------------------------------------------
// A fake engine behind database/sql: it records every statement with the connection that ran it
// and whether a transaction was open on it, so the tests see what reached the driver.

type blindEvent struct {
	Kind string // exec, query, begin, commit, rollback, close
	Conn int
	SQL  string
	Args []any
	InTx bool
}

type blindServer struct {
	mu        sync.Mutex
	events    []blindEvent
	conns     int
	inTx      map[int]bool
	affected  int64
	execErr   map[string]error // a statement containing the key fails with the error
	beginErr  error
	commitErr error
}

func blindNewServer() *blindServer {
	return &blindServer{inTx: map[int]bool{}, affected: 1, execErr: map[string]error{}}
}

func (s *blindServer) record(e blindEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e.InTx = s.inTx[e.Conn]
	s.events = append(s.events, e)
}

func (s *blindServer) Events() []blindEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]blindEvent(nil), s.events...)
}

// find returns the index of the first event of kind whose SQL contains text, or -1.
func (s *blindServer) find(events []blindEvent, kind, text string) int {
	for i, e := range events {
		if e.Kind == kind && strings.Contains(e.SQL, text) {
			return i
		}
	}
	return -1
}

func (s *blindServer) count(kind string) int {
	n := 0
	for _, e := range s.Events() {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

type blindConnector struct{ s *blindServer }

func (c blindConnector) Connect(context.Context) (driver.Conn, error) {
	c.s.mu.Lock()
	c.s.conns++
	id := c.s.conns
	c.s.mu.Unlock()
	return &blindConn{s: c.s, id: id}, nil
}

func (c blindConnector) Driver() driver.Driver { return blindDriver{c.s} }

type blindDriver struct{ s *blindServer }

func (d blindDriver) Open(string) (driver.Conn, error) {
	return blindConnector(d).Connect(context.Background())
}

type blindConn struct {
	s  *blindServer
	id int
}

func (c *blindConn) Prepare(query string) (driver.Stmt, error) {
	return &blindStmt{c: c, query: query}, nil
}

func (c *blindConn) Close() error {
	c.s.record(blindEvent{Kind: "close", Conn: c.id})
	return nil
}

func (c *blindConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}

func (c *blindConn) BeginTx(ctx context.Context, _ driver.TxOptions) (driver.Tx, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.s.mu.Lock()
	err := c.s.beginErr
	c.s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	c.s.record(blindEvent{Kind: "begin", Conn: c.id})
	c.s.mu.Lock()
	c.s.inTx[c.id] = true
	c.s.mu.Unlock()
	return &blindTx{c: c}, nil
}

func (c *blindConn) Ping(ctx context.Context) error { return ctx.Err() }

func (c *blindConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func blindArgs(args []driver.NamedValue) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = a.Value
	}
	return out
}

func (c *blindConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.s.record(blindEvent{Kind: "exec", Conn: c.id, SQL: query, Args: blindArgs(args)})
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for text, err := range c.s.execErr {
		if strings.Contains(query, text) {
			return nil, err
		}
	}
	return driver.RowsAffected(c.s.affected), nil
}

func (c *blindConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.s.record(blindEvent{Kind: "query", Conn: c.id, SQL: query, Args: blindArgs(args)})
	return &blindRows{}, nil
}

type blindStmt struct {
	c     *blindConn
	query string
}

func (s *blindStmt) Close() error  { return nil }
func (s *blindStmt) NumInput() int { return -1 }

func (s *blindStmt) Exec(args []driver.Value) (driver.Result, error) {
	return s.c.ExecContext(context.Background(), s.query, blindNamed(args))
}

func (s *blindStmt) Query(args []driver.Value) (driver.Rows, error) {
	return s.c.QueryContext(context.Background(), s.query, blindNamed(args))
}

func blindNamed(args []driver.Value) []driver.NamedValue {
	out := make([]driver.NamedValue, len(args))
	for i, v := range args {
		out[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	return out
}

type blindTx struct{ c *blindConn }

func (t *blindTx) end(kind string) {
	t.c.s.record(blindEvent{Kind: kind, Conn: t.c.id})
	t.c.s.mu.Lock()
	t.c.s.inTx[t.c.id] = false
	t.c.s.mu.Unlock()
}

func (t *blindTx) Commit() error {
	t.end("commit")
	t.c.s.mu.Lock()
	defer t.c.s.mu.Unlock()
	return t.c.s.commitErr
}

func (t *blindTx) Rollback() error {
	t.end("rollback")
	return nil
}

// blindRows is the empty answer to every query: the fake keeps no tables.
type blindRows struct{}

func (r *blindRows) Columns() []string              { return []string{"x"} }
func (r *blindRows) Close() error                   { return nil }
func (r *blindRows) Next(dest []driver.Value) error { return io.EOF }

// ---------------------------------------------------------------------------------------------
// A fake dialect: "$n" placeholders, so a test sees that DB renders with the dialect, and the two
// engine errors above classified with their key.

type blindDialect struct{}

func (blindDialect) Name() string             { return "blind" }
func (blindDialect) Placeholder(n int) string { return fmt.Sprintf("$%d", n) }

func (blindDialect) Classify(err error) (fault.Code, string) {
	switch {
	case errors.Is(err, blindErrUnique):
		return database.ErrUniqueViolation, "users.email"
	case errors.Is(err, blindErrForeign):
		return database.ErrForeignKeyViolation, "orders.user_id"
	}
	return fault.Code{}, ""
}

// blindGuardDialect also implements database.MigrationGuard, marking each call on the connection
// or transaction it was given so the test sees where and when it ran.
type blindGuardDialect struct {
	blindDialect
	checkErr error
	afterErr error
	mu       sync.Mutex
}

func (g *blindGuardDialect) BeforeMigration(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "GUARD BEFORE")
	return err
}

func (g *blindGuardDialect) CheckMigration(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "GUARD CHECK"); err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.checkErr
}

func (g *blindGuardDialect) AfterMigration(ctx context.Context, conn *sql.Conn) error {
	if _, err := conn.ExecContext(ctx, "GUARD AFTER"); err != nil {
		return err
	}
	return g.afterErr
}

// blindLogs collects every record a DB logs, for the tests that look for a warning.
type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *blindLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func blindOpen(t *testing.T, dialect database.Dialect) (*database.DB, *blindServer, *blindLogs) {
	t.Helper()
	s := blindNewServer()
	logs := &blindLogs{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db := database.New(sql.OpenDB(blindConnector{s}), dialect, logger)
	t.Cleanup(func() { _ = db.Close() })
	return db, s, logs
}

func blindPanics(fn func()) (recovered any) {
	defer func() { recovered = recover() }()
	fn()
	return nil
}

// ---------------------------------------------------------------------------------------------
// database.New

func TestBlindNewPanicsOnNilArgument(t *testing.T) {
	sqlDB := sql.OpenDB(blindConnector{blindNewServer()})
	defer sqlDB.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	tests := []struct {
		name string
		give func()
	}{
		{"nil sql.DB", func() { database.New(nil, blindDialect{}, logger) }},
		{"nil dialect", func() { database.New(sqlDB, nil, logger) }},
		{"nil logger", func() { database.New(sqlDB, blindDialect{}, nil) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A DB missing one of them would fail later, on a request, far from the wiring bug.
			if blindPanics(tt.give) == nil {
				t.Fatal("New did not panic")
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// Binding named arguments and rendering with the dialect

func TestBlindExecBindsNamedArgumentsWithDialectPlaceholders(t *testing.T) {
	tests := []struct {
		name     string
		giveSQL  string
		giveArgs qb.M
		wantSQL  string
		wantArgs []any
	}{
		{
			name:     "repeated name is bound at every placeholder",
			giveSQL:  "UPDATE t SET a = :a WHERE id = :id AND b = :a",
			giveArgs: qb.M{"a": int64(1), "id": int64(2)},
			wantSQL:  "UPDATE t SET a = $1 WHERE id = $2 AND b = $3",
			wantArgs: []any{int64(1), int64(2), int64(1)},
		},
		{
			name:     "literals and casts are not parameters",
			giveSQL:  "SELECT ':no', 'it''s :no', :yes::text, '10:30'",
			giveArgs: qb.M{"yes": "v"},
			wantSQL:  "SELECT ':no', 'it''s :no', $1::text, '10:30'",
			wantArgs: []any{"v"},
		},
		{
			name:     "no parameters and nil args",
			giveSQL:  "DELETE FROM t",
			giveArgs: nil,
			wantSQL:  "DELETE FROM t",
			wantArgs: []any{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, s, _ := blindOpen(t, blindDialect{})
			if _, err := db.Exec(context.Background(), qb.Raw(tt.giveSQL), tt.giveArgs); err != nil {
				t.Fatalf("Exec: %v", err)
			}
			events := s.Events()
			i := s.find(events, "exec", "")
			if i < 0 {
				t.Fatal("nothing reached the engine")
			}
			// The engine must receive the dialect's markers and the values in placeholder order, or
			// a repeated or reordered name binds the wrong value silently.
			if events[i].SQL != tt.wantSQL {
				t.Errorf("SQL = %q, want %q", events[i].SQL, tt.wantSQL)
			}
			if fmt.Sprint(events[i].Args) != fmt.Sprint(tt.wantArgs) || len(events[i].Args) != len(tt.wantArgs) {
				t.Errorf("args = %v, want %v", events[i].Args, tt.wantArgs)
			}
		})
	}
}

func TestBlindMissingArgumentRunsNothing(t *testing.T) {
	stmt := qb.Raw("SELECT * FROM t WHERE a = :a AND b = :b")
	tests := []struct {
		name     string
		giveArgs qb.M
		giveRun  func(db *database.DB, args qb.M) error
	}{
		{"Exec", qb.M{"a": 1}, func(db *database.DB, args qb.M) error {
			_, err := db.Exec(context.Background(), stmt, args)
			return err
		}},
		{"Exec with nil args", nil, func(db *database.DB, args qb.M) error {
			_, err := db.Exec(context.Background(), stmt, args)
			return err
		}},
		{"Query", qb.M{"b": 1}, func(db *database.DB, args qb.M) error {
			rows, err := db.Query(context.Background(), stmt, args)
			if rows != nil {
				rows.Close()
			}
			return err
		}},
		{"QueryRow reports it at Scan", qb.M{"a": 1}, func(db *database.DB, args qb.M) error {
			var x int
			return db.QueryRow(context.Background(), stmt, args).Scan(&x)
		}},
		{"UpdateVersioned", qb.M{"a": 1}, func(db *database.DB, args qb.M) error {
			return db.UpdateVersioned(context.Background(), stmt, args)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, s, _ := blindOpen(t, blindDialect{})
			err := tt.giveRun(db, tt.giveArgs)
			// A missing name is a programming error: it must never reach the engine as NULL.
			if !fault.Is(err, database.ErrQuery) {
				t.Errorf("err = %v, want ErrQuery", err)
			}
			if n := s.count("exec") + s.count("query"); n != 0 {
				t.Errorf("%d statements reached the engine, want none", n)
			}
		})
	}
}

func TestBlindEngineErrorsComeBackAsTheyCame(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	s.execErr["FAILME"] = blindErrUnique

	// Wrap is the one place that classifies; an Exec that already turned it into a fault would
	// make a repository's Wrap lose the dialect's key or double-wrap.
	_, err := db.Exec(context.Background(), qb.Raw("INSERT INTO FAILME VALUES (:a)"), qb.M{"a": 1})
	if !errors.Is(err, blindErrUnique) {
		t.Fatalf("err = %v, want the engine's error", err)
	}
	if fault.Is(err, fault.AlreadyExists) || fault.Is(err, fault.Internal) {
		t.Errorf("Exec returned a fault %v, want the engine's error as it came", err)
	}

	// Scan's sql.ErrNoRows comes as it came, and Wrap makes it ErrNotFound.
	var x int
	err = db.QueryRow(context.Background(), qb.Raw("SELECT x FROM t WHERE id = :id"), qb.M{"id": 1}).Scan(&x)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Scan err = %v, want sql.ErrNoRows", err)
	}
	if got := db.Wrap(err, "op", "Repo.Find"); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("Wrap(Scan err) = %v, want ErrNotFound", got)
	}
}

// ---------------------------------------------------------------------------------------------
// Wrap

func TestBlindWrapClassifiesErrors(t *testing.T) {
	db, _, _ := blindOpen(t, blindDialect{})
	domain := fault.New(blindErrDomain, "orderID", 7)
	domainOverNoRows := fault.Wrap(sql.ErrNoRows, blindErrDomain)
	conflict := fault.New(database.ErrConflict)
	plain := errors.New("blind engine: syntax error near SELECT")

	tests := []struct {
		name     string
		giveErr  error
		wantCode fault.Code
	}{
		{"domain fault keeps its code", domain, blindErrDomain},
		{"domain fault over ErrNoRows keeps its code", domainOverNoRows, blindErrDomain},
		{"ErrConflict keeps its code", conflict, database.ErrConflict},
		{"no rows", sql.ErrNoRows, database.ErrNotFound},
		{"no rows wrapped by fmt", fmt.Errorf("scan: %w", sql.ErrNoRows), database.ErrNotFound},
		{"canceled", context.Canceled, database.ErrCanceled},
		{"deadline", context.DeadlineExceeded, database.ErrTimeout},
		{"deadline wrapped by fmt", fmt.Errorf("read: %w", context.DeadlineExceeded), database.ErrTimeout},
		{"context error before the dialect's", errors.Join(context.DeadlineExceeded, blindErrUnique), database.ErrTimeout},
		{"lost connection", driver.ErrBadConn, database.ErrUnavailable},
		{"dialect: unique", blindErrUnique, database.ErrUniqueViolation},
		{"dialect: foreign key", fmt.Errorf("exec: %w", blindErrForeign), database.ErrForeignKeyViolation},
		{"anything else", plain, database.ErrQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := db.Wrap(tt.giveErr, "op", "BlindRepo.Find", "orderID", 7)
			if c := fault.CodeOf(got); c != tt.wantCode {
				t.Errorf("code = %v, want %v (err %v)", c, tt.wantCode, got)
			}
			// The cause stays for the log: losing it leaves an operator with only "query failed".
			if !errors.Is(got, tt.giveErr) {
				t.Errorf("Wrap lost the cause %v: %v", tt.giveErr, got)
			}
			// The repository's pairs are what the log line is searched by.
			if !strings.Contains(got.Error(), "op=BlindRepo.Find") {
				t.Errorf("Wrap dropped the op pair: %q", got.Error())
			}
		})
	}

	if got := db.Wrap(nil, "op", "BlindRepo.Find"); got != nil {
		t.Errorf("Wrap(nil) = %v, want nil", got)
	}
	// The code's message is what reaches a client: it must say nothing about the schema.
	if got := db.Wrap(blindErrUnique); strings.Contains(fault.CodeOf(got).Message(), "users") {
		t.Errorf("code message %q carries the driver's text", fault.CodeOf(got).Message())
	}
}

func TestBlindIsUniqueViolation(t *testing.T) {
	db, _, _ := blindOpen(t, blindDialect{})
	tests := []struct {
		name    string
		giveErr error
		giveKey string
		want    bool
	}{
		{"wrapped unique violation on its key", db.Wrap(blindErrUnique, "op", "x"), "users.email", true},
		{"wrapped unique violation on another key", db.Wrap(blindErrUnique, "op", "x"), "users.name", false},
		{"key's column alone", db.Wrap(blindErrUnique, "op", "x"), "email", false},
		{"foreign key violation", db.Wrap(blindErrForeign, "op", "x"), "orders.user_id", false},
		{"unwrapped engine error", blindErrUnique, "users.email", false},
		{"nil", nil, "users.email", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A repository turns this into its own "email taken" fault; a wrong answer either hides
			// the duplicate or blames the wrong field.
			if got := database.IsUniqueViolation(tt.giveErr, tt.giveKey); got != tt.want {
				t.Errorf("IsUniqueViolation = %v, want %v", got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// UpdateVersioned

func TestBlindUpdateVersioned(t *testing.T) {
	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "blind_orders",
		Columns:    []string{"id", "status", "version"},
		PrimaryKey: []string{"id"},
	})
	stmt := orders.UpdateVersioned("version")
	args := qb.M{"id": int64(1), "status": "paid", "version": int64(3)}

	tests := []struct {
		name         string
		giveAffected int64
		wantConflict bool
	}{
		{"one row changed", 1, false},
		{"no row changed: stale or deleted", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, s, _ := blindOpen(t, blindDialect{})
			s.affected = tt.giveAffected
			err := db.UpdateVersioned(context.Background(), stmt, args)
			// A lost update that reports success overwrites someone else's change.
			if tt.wantConflict && !fault.Is(err, database.ErrConflict) {
				t.Errorf("err = %v, want ErrConflict", err)
			}
			if !tt.wantConflict && err != nil {
				t.Errorf("err = %v, want nil", err)
			}
			if s.count("exec") != 1 {
				t.Errorf("%d statements run, want 1", s.count("exec"))
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// Transactions

func TestBlindInTxCommitsAndRollsBack(t *testing.T) {
	stmt := qb.Raw("INSERT INTO t VALUES (:a)")
	fnErr := fault.New(blindErrDomain, "orderID", 1)

	tests := []struct {
		name         string
		giveFnErr    error
		wantCommit   int
		wantRollback int
	}{
		{"nil commits", nil, 1, 0},
		{"error rolls back", fnErr, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, s, _ := blindOpen(t, blindDialect{})
			err := db.InTx(context.Background(), func(ctx context.Context) error {
				if _, err := db.Exec(ctx, stmt, qb.M{"a": 1}); err != nil {
					return err
				}
				return tt.giveFnErr
			})
			// fn's error comes back unchanged so a domain fault reaches the edge as itself.
			if err != tt.giveFnErr {
				t.Errorf("InTx err = %v, want fn's error unchanged %v", err, tt.giveFnErr)
			}
			if got := s.count("commit"); got != tt.wantCommit {
				t.Errorf("commits = %d, want %d", got, tt.wantCommit)
			}
			if got := s.count("rollback"); got != tt.wantRollback {
				t.Errorf("rollbacks = %d, want %d", got, tt.wantRollback)
			}
			events := s.Events()
			if i := s.find(events, "exec", "INSERT INTO t"); i < 0 || !events[i].InTx {
				t.Error("the statement run with fn's context was not in the transaction")
			}
		})
	}
}

func TestBlindInTxPanicRollsBackAndGoesOn(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	type blindPanicValue struct{ n int }
	want := blindPanicValue{n: 42}

	got := blindPanics(func() {
		_ = db.InTx(context.Background(), func(ctx context.Context) error {
			if _, err := db.Exec(ctx, qb.Raw("INSERT INTO t VALUES (1)"), nil); err != nil {
				return err
			}
			panic(want)
		})
	})
	// The panic must go on with its own value, or a recover above (the edge's) logs the wrong cause.
	if got != want {
		t.Fatalf("recovered %v, want %v", got, want)
	}
	if s.count("rollback") != 1 || s.count("commit") != 0 {
		t.Errorf("rollbacks = %d, commits = %d, want 1 and 0", s.count("rollback"), s.count("commit"))
	}
	// A connection left inside a transaction would poison the next request that gets it.
	if _, err := db.Exec(context.Background(), qb.Raw("SELECT 1"), nil); err != nil {
		t.Fatalf("Exec after the panic: %v", err)
	}
	events := s.Events()
	if i := s.find(events, "exec", "SELECT 1"); events[i].InTx {
		t.Error("a statement after the panic ran inside the abandoned transaction")
	}
}

func TestBlindInTxContextScopesTheTransaction(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	innerErr := errors.New("blind: inner failed")

	err := db.Atomic(context.Background(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, qb.Raw("INSERT OUTER"), nil); err != nil {
			return err
		}
		// Another context does not join: it must run outside the transaction.
		if _, err := db.Exec(context.Background(), qb.Raw("INSERT ELSEWHERE"), nil); err != nil {
			return err
		}
		got := db.InTx(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, qb.Raw("INSERT INNER"), nil); err != nil {
				return err
			}
			return innerErr
		})
		if got != innerErr {
			t.Errorf("inner InTx err = %v, want fn's error unchanged", got)
		}
		// The outer fn swallows the inner error: the outer transaction carries on and commits.
		_, err := db.Exec(ctx, qb.Raw("INSERT AFTER"), nil)
		return err
	})
	if err != nil {
		t.Fatalf("Atomic: %v", err)
	}

	events := s.Events()
	outer := events[s.find(events, "exec", "INSERT OUTER")]
	for _, text := range []string{"INSERT INNER", "INSERT AFTER"} {
		e := events[s.find(events, "exec", text)]
		// A nested InTx that began its own transaction would commit separately and break atomicity.
		if e.Conn != outer.Conn || !e.InTx {
			t.Errorf("%s ran on conn %d (in tx %v), want the outer transaction's conn %d", text, e.Conn, e.InTx, outer.Conn)
		}
	}
	if e := events[s.find(events, "exec", "INSERT ELSEWHERE")]; e.InTx || e.Conn == outer.Conn {
		t.Errorf("a statement with another context joined the transaction (conn %d, in tx %v)", e.Conn, e.InTx)
	}
	if s.count("begin") != 1 || s.count("commit") != 1 || s.count("rollback") != 0 {
		t.Errorf("begins/commits/rollbacks = %d/%d/%d, want 1/1/0", s.count("begin"), s.count("commit"), s.count("rollback"))
	}
	// The commit must come after every statement of the transaction.
	if c := s.find(events, "commit", ""); c < s.find(events, "exec", "INSERT AFTER") {
		t.Error("committed before the last statement of the transaction")
	}
}

func TestBlindInTxFailuresAreWrapped(t *testing.T) {
	engineErr := errors.New("blind engine: cannot begin or commit")

	tests := []struct {
		name          string
		giveSetup     func(s *blindServer)
		giveFn        func(ctx context.Context, cancel context.CancelFunc) error
		giveCtx       func() (context.Context, context.CancelFunc)
		wantCode      fault.Code // zero: any fault of module 904
		wantFnCall    bool
		wantFnIgnored bool // the deadline may end before the begin, so whether fn ran is not the point
		wantNoCommit  bool // the transaction must not reach the engine's commit
		giveRepeat    int  // a race between the context and the commit shows only over many runs
	}{
		{
			name:      "begin fails",
			giveSetup: func(s *blindServer) { s.beginErr = engineErr },
			giveFn:    func(context.Context, context.CancelFunc) error { return nil },
			giveCtx:   func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
		},
		{
			name:       "commit fails",
			giveSetup:  func(s *blindServer) { s.commitErr = engineErr },
			giveFn:     func(context.Context, context.CancelFunc) error { return nil },
			giveCtx:    func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			wantFnCall: true,
		},
		{
			name:      "context canceled before the commit",
			giveSetup: func(*blindServer) {},
			giveFn: func(_ context.Context, cancel context.CancelFunc) error {
				cancel()
				return nil
			},
			giveCtx:      func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			wantCode:     database.ErrCanceled,
			wantFnCall:   true,
			wantNoCommit: true,
			giveRepeat:   100,
		},
		{
			name:      "deadline passed before the commit",
			giveSetup: func(*blindServer) {},
			giveFn: func(ctx context.Context, _ context.CancelFunc) error {
				<-ctx.Done()
				return nil
			},
			giveCtx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 5*time.Millisecond)
			},
			wantCode:      database.ErrTimeout,
			wantFnIgnored: true,
			wantNoCommit:  true,
			giveRepeat:    300,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for run := 0; run < max(tt.giveRepeat, 1); run++ {
				blindInTxFailureRun(t, tt.giveSetup, tt.giveCtx, tt.giveFn, tt.wantCode, tt.wantFnCall, tt.wantFnIgnored, tt.wantNoCommit, run)
			}
		})
	}
}

// blindInTxFailureRun is one run of a TestBlindInTxFailuresAreWrapped case on a fresh DB.
func blindInTxFailureRun(t *testing.T, setup func(*blindServer), newCtx func() (context.Context, context.CancelFunc),
	fn func(context.Context, context.CancelFunc) error, wantCode fault.Code, wantFnCall, wantFnIgnored, wantNoCommit bool, run int) {
	t.Helper()
	db, s, _ := blindOpen(t, blindDialect{})
	setup(s)
	ctx, cancel := newCtx()
	defer cancel()
	called := false
	err := db.InTx(ctx, func(ctx context.Context) error {
		called = true
		return fn(ctx, cancel)
	})
	// A use case calling Atomic has no Wrap: a raw driver error here reaches the edge as a
	// plain error with no code.
	if got := fault.CodeOf(err).Number() / 100; err == nil || got != 904 {
		var kinds []string
		for _, e := range s.Events() {
			kinds = append(kinds, e.Kind)
		}
		t.Fatalf("run %d: err = %v (code %v), want a fault of module 904; the engine saw %v", run, err, fault.CodeOf(err), kinds)
	}
	if wantCode != (fault.Code{}) && fault.CodeOf(err) != wantCode {
		t.Fatalf("run %d: code = %v, want %v", run, fault.CodeOf(err), wantCode)
	}
	// With a deadline of milliseconds, a stalled process can find it ended before the begin: InTx
	// then refuses to start and never calls fn, which is as correct as calling it. Only the
	// commit rule below is what the case checks.
	if !wantFnIgnored && called != wantFnCall {
		t.Fatalf("run %d: fn called = %v, want %v", run, called, wantFnCall)
	}
	// Reporting a timeout for work that was committed anyway makes the caller retry it: twice the order.
	if wantNoCommit && s.count("commit") != 0 {
		t.Fatalf("run %d: InTx reported %v but the engine committed", run, err)
	}
}

func TestBlindDBConcurrentUse(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	stmt := qb.Raw("INSERT INTO t VALUES (:a, :b)")
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				// Shared statements and one DB across goroutines: a data race here is a race in
				// every server handler.
				if _, err := db.Exec(context.Background(), stmt, qb.M{"a": g, "b": i}); err != nil {
					errs <- err
					return
				}
				if i%5 == 0 {
					err := db.InTx(context.Background(), func(ctx context.Context) error {
						_, err := db.Exec(ctx, stmt, qb.M{"a": g, "b": -i})
						return err
					})
					if err != nil {
						errs <- err
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := s.count("exec"); got != 16*25+16*5 {
		t.Errorf("exec count = %d, want %d", got, 16*25+16*5)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Migrations, on the fake: what reaches the engine. History (applied files, checksums, idempotence)
// needs a real engine and is tested in tests/integration/sqlite.

func blindMigrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestBlindMigrateRunsFilesInOrderEachInItsTransaction(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	fsys := blindMigrations(map[string]string{
		"0010_third.up.sql":  "CREATE TABLE blind_third (x INTEGER)",
		"0001_first.up.sql":  "CREATE TABLE blind_first (x INTEGER)",
		"0002_second.up.sql": "CREATE TABLE blind_second (x INTEGER)",
		"README.md":          "not a migration",
		"notes.txt":          "not a migration",
	})

	status, err := database.MigrationStatus(context.Background(), db, fsys)
	if err != nil {
		t.Fatalf("MigrationStatus: %v", err)
	}
	wantVersions := []int{1, 2, 10}
	wantNames := []string{"0001_first.up.sql", "0002_second.up.sql", "0010_third.up.sql"}
	if len(status) != len(wantVersions) {
		t.Fatalf("status lists %d files, want %d (non-.sql files ignored): %+v", len(status), len(wantVersions), status)
	}
	for i, m := range status {
		if m.Version != wantVersions[i] || m.Name != wantNames[i] || m.Applied || !m.AppliedAt.IsZero() {
			t.Errorf("status[%d] = %+v, want version %d name %q pending", i, m, wantVersions[i], wantNames[i])
		}
	}

	if err := database.Migrate(context.Background(), db, fsys); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	events := s.Events()
	prev := -1
	for _, table := range []string{"blind_first", "blind_second", "blind_third"} {
		i := s.find(events, "exec", "CREATE TABLE "+table)
		if i < 0 {
			t.Fatalf("%s was not run", table)
		}
		// Out of order, a file runs against a schema it was not written for.
		if i < prev {
			t.Errorf("%s ran before an older file", table)
		}
		if !events[i].InTx {
			t.Errorf("%s ran outside a transaction", table)
		}
		// Each file in its own transaction: a commit on the file's connection must separate it
		// from the next file, or one failure would roll back files already reported applied.
		commit := -1
		for j := i + 1; j < len(events); j++ {
			if events[j].Kind == "commit" && events[j].Conn == events[i].Conn {
				commit = j
				break
			}
		}
		if commit < 0 {
			t.Fatalf("%s was never committed", table)
		}
		prev = commit
	}
}

func TestBlindMigrateRefusesInvalidFileSets(t *testing.T) {
	valid := "0001_create_orders.up.sql"
	tests := []struct {
		name      string
		giveName  string
		wantFault bool // false: refused, but the header names no fault for it
	}{
		{"upper-case extension is a typo", "0002_add_index.UP.SQL", true},
		{"mixed-case extension is a typo", "0002_add_index.Up.sql", true},
		{"version with fewer than four digits", "2_add_index.up.sql", true},
		{"no underscore after the version", "0002add_index.up.sql", true},
		{".sql without .up", "0002_add_index.sql", true},
		{"a down file", "0002_add_index.down.sql", true},
		{"two files with one version", "0001_other.up.sql", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, s, _ := blindOpen(t, blindDialect{})
			fsys := blindMigrations(map[string]string{
				valid:       "CREATE TABLE blind_valid (x INTEGER)",
				tt.giveName: "CREATE TABLE blind_invalid (x INTEGER)",
			})
			for _, call := range []string{"Migrate", "MigrationStatus"} {
				var err error
				if call == "Migrate" {
					err = database.Migrate(context.Background(), db, fsys)
				} else {
					_, err = database.MigrationStatus(context.Background(), db, fsys)
				}
				if err == nil {
					t.Errorf("%s accepted %q", call, tt.giveName)
				}
				if tt.wantFault && !fault.Is(err, database.ErrMigrationFiles) {
					t.Errorf("%s err = %v, want ErrMigrationFiles", call, err)
				}
			}
			// Nothing runs unless every file is valid: a half-applied set is worse than none.
			events := s.Events()
			for _, table := range []string{"blind_valid", "blind_invalid"} {
				if s.find(events, "exec", table) >= 0 {
					t.Errorf("%s ran although the set is invalid", table)
				}
			}
		})
	}
}

func TestBlindMigrateRefusedInsideTransaction(t *testing.T) {
	db, s, _ := blindOpen(t, blindDialect{})
	fsys := blindMigrations(map[string]string{"0001_first.up.sql": "CREATE TABLE blind_first (x INTEGER)"})

	err := db.InTx(context.Background(), func(ctx context.Context) error {
		// Migrating inside a request's transaction would commit schema changes with its rows.
		if err := database.Migrate(ctx, db, fsys); !fault.Is(err, database.ErrMigrate) ||
			!strings.Contains(err.Error(), "inside a transaction") {
			t.Errorf("Migrate in a transaction: err = %v, want ErrMigrate with reason \"inside a transaction\"", err)
		}
		if _, err := database.MigrationStatus(ctx, db, fsys); !fault.Is(err, database.ErrMigrate) ||
			!strings.Contains(err.Error(), "inside a transaction") {
			t.Errorf("MigrationStatus in a transaction: err = %v, want ErrMigrate with reason \"inside a transaction\"", err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if s.find(s.Events(), "exec", "blind_first") >= 0 {
		t.Error("the file ran although Migrate was refused")
	}
}

func TestBlindMigrationGuard(t *testing.T) {
	files := map[string]string{
		"0001_first.up.sql":  "CREATE TABLE blind_first (x INTEGER)",
		"0002_second.up.sql": "CREATE TABLE blind_second (x INTEGER)",
		"0003_third.up.sql":  "CREATE TABLE blind_third (x INTEGER)",
	}
	checkErr := errors.New("blind: dangling reference")

	tests := []struct {
		name         string
		giveSetup    func(g *blindGuardDialect, s *blindServer)
		wantErr      bool
		wantApplied  []string // committed
		wantRollback string   // the file rolled back, if any
		wantNotRun   []string
	}{
		{
			name:        "every file between Before and After",
			giveSetup:   func(*blindGuardDialect, *blindServer) {},
			wantApplied: []string{"blind_first", "blind_second", "blind_third"},
		},
		{
			name: "a failed check rolls the file back and stops",
			giveSetup: func(g *blindGuardDialect, _ *blindServer) {
				g.checkErr = checkErr
			},
			wantErr:      true,
			wantRollback: "blind_first",
			wantNotRun:   []string{"blind_second", "blind_third"},
		},
		{
			name: "a failed file rolls back and stops",
			giveSetup: func(_ *blindGuardDialect, s *blindServer) {
				s.execErr["blind_second"] = errors.New("blind engine: syntax error")
			},
			wantErr:      true,
			wantApplied:  []string{"blind_first"},
			wantRollback: "blind_second",
			wantNotRun:   []string{"blind_third"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &blindGuardDialect{}
			db, s, _ := blindOpen(t, g)
			tt.giveSetup(g, s)
			err := database.Migrate(context.Background(), db, blindMigrations(files))
			if tt.wantErr && !fault.Is(err, database.ErrMigrate) {
				t.Errorf("err = %v, want ErrMigrate", err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("Migrate: %v", err)
			}

			events := s.Events()
			check := func(table string, wantCommit bool) {
				t.Helper()
				i := s.find(events, "exec", "CREATE TABLE "+table)
				if i < 0 {
					t.Fatalf("%s was not run", table)
				}
				conn := events[i].Conn
				// Before runs on the file's connection, outside its transaction, before it begins:
				// foreign keys cannot be switched off inside a transaction.
				before, begin := -1, -1
				for j := i - 1; j >= 0; j-- {
					e := events[j]
					if e.Conn != conn {
						continue
					}
					if begin < 0 && e.Kind == "begin" {
						begin = j
					}
					if e.Kind == "exec" && e.SQL == "GUARD BEFORE" {
						before = j
						break
					}
				}
				if before < 0 || begin < 0 || before > begin || events[before].InTx {
					t.Errorf("%s: BeforeMigration did not run on its connection before the transaction (before %d, begin %d)", table, before, begin)
				}
				// Check runs in the transaction, after the file, before it ends; After runs on the same
				// connection once the transaction ended, whatever happened.
				checkAt, end, after := -1, -1, -1
				for j := i + 1; j < len(events); j++ {
					e := events[j]
					if e.Conn != conn {
						continue
					}
					switch {
					case checkAt < 0 && end < 0 && e.Kind == "exec" && e.SQL == "GUARD CHECK":
						checkAt = j
					case end < 0 && (e.Kind == "commit" || e.Kind == "rollback"):
						end = j
					case end >= 0 && after < 0 && e.Kind == "exec" && e.SQL == "GUARD AFTER":
						after = j
					}
				}
				if end < 0 {
					t.Fatalf("%s: the transaction never ended", table)
				}
				if gotCommit := events[end].Kind == "commit"; gotCommit != wantCommit {
					t.Errorf("%s: transaction ended with %s, want commit=%v", table, events[end].Kind, wantCommit)
				}
				if wantCommit && (checkAt < 0 || !events[checkAt].InTx) {
					t.Errorf("%s: CheckMigration did not run in the transaction before the commit", table)
				}
				if after < 0 || events[after].InTx {
					t.Errorf("%s: AfterMigration did not run on its connection after the transaction", table)
				}
			}
			for _, table := range tt.wantApplied {
				check(table, true)
			}
			if tt.wantRollback != "" {
				check(tt.wantRollback, false)
			}
			for _, table := range tt.wantNotRun {
				if s.find(events, "exec", table) >= 0 {
					t.Errorf("%s ran after an earlier file failed", table)
				}
			}
		})
	}
}

func TestBlindMigrationGuardAfterFailureDiscardsConnection(t *testing.T) {
	g := &blindGuardDialect{afterErr: errors.New("blind: cannot switch foreign keys back on")}
	db, s, logs := blindOpen(t, g)
	_ = database.Migrate(context.Background(), db, blindMigrations(map[string]string{
		"0001_first.up.sql": "CREATE TABLE blind_first (x INTEGER)",
	}))

	events := s.Events()
	i := s.find(events, "exec", "CREATE TABLE blind_first")
	if i < 0 {
		t.Fatal("the file was not run")
	}
	conn := events[i].Conn
	closed := false
	for _, e := range events[i:] {
		if e.Kind == "close" && e.Conn == conn {
			closed = true
		}
	}
	// A connection left with foreign keys off, back in the pool, would let a request write
	// dangling rows.
	if !closed {
		t.Error("the connection whose AfterMigration failed was not discarded")
	}
	if !strings.Contains(logs.String(), `"level":"WARN"`) {
		t.Errorf("no warning logged; logs: %s", logs.String())
	}
}

// ---------------------------------------------------------------------------------------------
// qb

func TestBlindRaw(t *testing.T) {
	dollar := func(n int) string { return fmt.Sprintf("$%d", n) }
	question := func(int) string { return "?" }

	tests := []struct {
		name         string
		giveSQL      string
		wantDollar   string
		wantQuestion string
		wantNames    []string
	}{
		{
			name:         "repeated names in order",
			giveSQL:      "SELECT * FROM t WHERE a = :a OR b = :b_2 OR c = :a",
			wantDollar:   "SELECT * FROM t WHERE a = $1 OR b = $2 OR c = $3",
			wantQuestion: "SELECT * FROM t WHERE a = ? OR b = ? OR c = ?",
			wantNames:    []string{"a", "b_2", "a"},
		},
		{
			name:         "literal with a doubled quote keeps its colons",
			giveSQL:      "SELECT 'it''s :x at 10:30' || :y",
			wantDollar:   "SELECT 'it''s :x at 10:30' || $1",
			wantQuestion: "SELECT 'it''s :x at 10:30' || ?",
			wantNames:    []string{"y"},
		},
		{
			name:         "cast after a parameter and on a column",
			giveSQL:      "SELECT x::text FROM t WHERE id = :id::bigint",
			wantDollar:   "SELECT x::text FROM t WHERE id = $1::bigint",
			wantQuestion: "SELECT x::text FROM t WHERE id = ?::bigint",
			wantNames:    []string{"id"},
		},
		{
			name:         "a name starts with a letter or an underscore",
			giveSQL:      "SELECT :_a, :9",
			wantDollar:   "SELECT $1, :9",
			wantQuestion: "SELECT ?, :9",
			wantNames:    []string{"_a"},
		},
		{
			name:         "no parameters",
			giveSQL:      "SELECT 1",
			wantDollar:   "SELECT 1",
			wantQuestion: "SELECT 1",
			wantNames:    nil,
		},
		{
			name:         "ten or more parameters",
			giveSQL:      "VALUES (:a,:b,:c,:d,:e,:f,:g,:h,:i,:j,:k)",
			wantDollar:   "VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)",
			wantQuestion: "VALUES (?,?,?,?,?,?,?,?,?,?,?)",
			wantNames:    []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := qb.Raw(tt.giveSQL)
			// The text between placeholders must pass through untouched: a rewritten literal changes data.
			if got := s.SQL(dollar); got != tt.wantDollar {
				t.Errorf("SQL($n) = %q, want %q", got, tt.wantDollar)
			}
			if got := s.SQL(question); got != tt.wantQuestion {
				t.Errorf("SQL(?) = %q, want %q", got, tt.wantQuestion)
			}
			if fmt.Sprint(s.Names()) != fmt.Sprint(tt.wantNames) || len(s.Names()) != len(tt.wantNames) {
				t.Errorf("Names = %q, want %q", s.Names(), tt.wantNames)
			}
		})
	}

	for _, give := range []string{"", "SELECT 'abc", "SELECT 'it''s"} {
		// An unterminated literal would swallow the rest of the statement's parameters silently.
		if blindPanics(func() { qb.Raw(give) }) == nil {
			t.Errorf("Raw(%q) did not panic", give)
		}
	}
}

func TestBlindNewTableRejectsInvalidMetadata(t *testing.T) {
	cols := []string{"id", "user_id", "status"}
	tests := []struct {
		name string
		give qb.TableMetadata
	}{
		{"empty name", qb.TableMetadata{Name: "", Columns: cols}},
		{"no columns", qb.TableMetadata{Name: "blind_t"}},
		{"repeated column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", "status", "id"}}},
		{"key column not a column", qb.TableMetadata{Name: "blind_t", Columns: cols, PrimaryKey: []string{"nope"}}},
		{"key column repeated", qb.TableMetadata{Name: "blind_t", Columns: cols, PrimaryKey: []string{"id", "id"}}},
		{"index column not a column", qb.TableMetadata{Name: "blind_t", Columns: cols, Indexes: []qb.Index{{Name: "x", Columns: []string{"nope"}}}}},
		{"index column repeated", qb.TableMetadata{Name: "blind_t", Columns: cols, Indexes: []qb.Index{{Name: "user_id", Columns: []string{"user_id", "user_id"}}}}},
		{"index without a name", qb.TableMetadata{Name: "blind_t", Columns: cols, Indexes: []qb.Index{{Columns: []string{"user_id"}}}}},
		{"index without columns", qb.TableMetadata{Name: "blind_t", Columns: cols, Indexes: []qb.Index{{Name: "user_id"}}}},
		{"repeated index name", qb.TableMetadata{Name: "blind_t", Columns: cols, Indexes: []qb.Index{
			{Name: "user_id", Columns: []string{"user_id"}}, {Name: "user_id", Columns: []string{"status"}},
		}}},
		{"upper-case table", qb.TableMetadata{Name: "Blind_t", Columns: cols}},
		{"table starting with a digit", qb.TableMetadata{Name: "1blind", Columns: cols}},
		{"quote in a table name", qb.TableMetadata{Name: `blind_t"; DROP TABLE users; --`, Columns: cols}},
		{"quote in a column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", `x" FROM users --`}}},
		{"space in a column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", "user id"}}},
		{"dot in a column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", "users.email"}}},
		{"hyphen in a column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", "user-id"}}},
		{"empty column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", ""}}},
		{"non-ASCII column", qb.TableMetadata{Name: "blind_t", Columns: []string{"id", "año"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			md := tt.give
			got := blindPanics(func() { qb.NewTable(&md) })
			// A name that escapes its quotes is SQL injection written into a package variable.
			if got == nil {
				t.Fatal("NewTable did not panic")
			}
			// Naming it quoted (%q) names it too.
			msg := fmt.Sprint(got)
			if md.Name != "" && !strings.Contains(msg, md.Name) && !strings.Contains(msg, fmt.Sprintf("%q", md.Name)) {
				t.Errorf("panic %q does not name the table %q", fmt.Sprint(got), md.Name)
			}
		})
	}
}

// blindInOrder reports whether every part appears in s, each after the previous one.
func blindInOrder(s string, parts ...string) bool {
	at := 0
	for _, p := range parts {
		i := strings.Index(s[at:], p)
		if i < 0 {
			return false
		}
		at += i + len(p)
	}
	return true
}

func blindDollar(n int) string { return fmt.Sprintf("$%d", n) }

// blindPlaceholders reports whether s holds exactly $1..$n.
func blindPlaceholders(s string, n int) bool {
	for i := 1; i <= n; i++ {
		if !strings.Contains(s, fmt.Sprintf("$%d", i)) {
			return false
		}
	}
	return !strings.Contains(s, fmt.Sprintf("$%d", n+1))
}

func TestBlindTableStatements(t *testing.T) {
	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "orders",
		Columns:    []string{"id", "user_id", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "user_id", Columns: []string{"user_id"}}},
	})
	lines := qb.NewTable(&qb.TableMetadata{
		Name:       "order_lines",
		Columns:    []string{"order_id", "line", "sku", "qty", "rev"},
		PrimaryKey: []string{"order_id", "line"},
		Indexes:    []qb.Index{{Name: "sku", Columns: []string{"sku", "qty"}}},
	})
	// A table named by a keyword is still a valid identifier: quoting is what makes it work.
	keyword := qb.NewTable(&qb.TableMetadata{
		Name:       "select",
		Columns:    []string{"from", "where", "group"},
		PrimaryKey: []string{"from"},
	})

	tests := []struct {
		name      string
		give      *qb.Statement
		wantNames []string
		wantOrder []string // quoted identifiers, in the order they must first appear
	}{
		{"Insert", orders.Insert(), []string{"id", "user_id", "status", "version"},
			[]string{`"orders"`, `"id"`, `"user_id"`, `"status"`, `"version"`}},
		{"Get", orders.Get(), []string{"id"},
			[]string{`"id"`, `"user_id"`, `"status"`, `"version"`}},
		{"Delete", orders.Delete(), []string{"id"}, []string{`"orders"`, `"id"`}},
		{"SelectByIndexAll", orders.SelectByIndexAll("user_id"), []string{"user_id"},
			[]string{`"id"`, `"user_id"`, `"status"`, `"version"`}},
		{"UpdateVersioned", orders.UpdateVersioned("version"), []string{"user_id", "status", "id", "version"},
			[]string{`"orders"`}},
		{"composite Insert", lines.Insert(), []string{"order_id", "line", "sku", "qty", "rev"},
			[]string{`"order_lines"`, `"order_id"`, `"line"`, `"sku"`, `"qty"`, `"rev"`}},
		{"composite Get", lines.Get(), []string{"order_id", "line"},
			[]string{`"order_id"`, `"line"`, `"sku"`, `"qty"`, `"rev"`}},
		{"composite Delete", lines.Delete(), []string{"order_id", "line"}, []string{`"order_lines"`}},
		{"composite SelectByIndexAll", lines.SelectByIndexAll("sku"), []string{"sku", "qty"},
			[]string{`"order_id"`, `"line"`, `"sku"`, `"qty"`, `"rev"`}},
		{"composite UpdateVersioned", lines.UpdateVersioned("rev"), []string{"sku", "qty", "order_id", "line", "rev"},
			[]string{`"order_lines"`}},
		{"keyword Insert", keyword.Insert(), []string{"from", "where", "group"},
			[]string{`"select"`, `"from"`, `"where"`, `"group"`}},
		{"keyword Get", keyword.Get(), []string{"from"}, []string{`"from"`, `"where"`, `"group"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Names are the order values are bound in; a wrong order writes one column's value
			// into another.
			if fmt.Sprint(tt.give.Names()) != fmt.Sprint(tt.wantNames) || len(tt.give.Names()) != len(tt.wantNames) {
				t.Errorf("Names = %q, want %q", tt.give.Names(), tt.wantNames)
			}
			sqlText := tt.give.SQL(blindDollar)
			if !blindPlaceholders(sqlText, len(tt.wantNames)) {
				t.Errorf("SQL %q does not hold exactly $1..$%d", sqlText, len(tt.wantNames))
			}
			if !blindInOrder(sqlText, tt.wantOrder...) {
				t.Errorf("SQL %q does not hold %v in that order", sqlText, tt.wantOrder)
			}
			if strings.Contains(sqlText, ":") {
				t.Errorf("SQL %q still holds a named parameter", sqlText)
			}
		})
	}

	// Newest first is every key column descending: one DESC per key column.
	if got := strings.Count(strings.ToUpper(lines.SelectByIndexAll("sku").SQL(blindDollar)), "DESC"); got != 2 {
		t.Errorf("composite SelectByIndexAll has %d DESC, want 2", got)
	}
	// The version column is raised in SQL, never set from a parameter: it appears twice, set and checked.
	upd := orders.UpdateVersioned("version").SQL(blindDollar)
	if strings.Count(upd, `"version"`) < 3 {
		t.Errorf("UpdateVersioned %q does not set the version from itself and check it", upd)
	}
}

func TestBlindTableBuildersPanic(t *testing.T) {
	noKey := qb.NewTable(&qb.TableMetadata{
		Name:    "blind_log",
		Columns: []string{"at", "line", "version"},
		Indexes: []qb.Index{{Name: "at", Columns: []string{"at"}}},
	})
	keyed := qb.NewTable(&qb.TableMetadata{
		Name:       "blind_keyed",
		Columns:    []string{"id", "name", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "name", Columns: []string{"name"}}},
	})
	tests := []struct {
		name string
		give func()
	}{
		{"Get without a key", func() { noKey.Get() }},
		{"Delete without a key", func() { noKey.Delete() }},
		{"SelectByIndexAll without a key", func() { noKey.SelectByIndexAll("at") }},
		{"UpdateVersioned without a key", func() { noKey.UpdateVersioned("version") }},
		{"SelectByIndexAll unknown index", func() { keyed.SelectByIndexAll("nope") }},
		{"SelectByIndexAll by a column that is not an index", func() { keyed.SelectByIndexAll("version") }},
		{"UpdateVersioned version not a column", func() { keyed.UpdateVersioned("rev") }},
		{"UpdateVersioned version in the key", func() { keyed.UpdateVersioned("id") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Statements are built at start: a builder that returns a broken statement instead of
			// panicking fails later, on a request.
			if blindPanics(tt.give) == nil {
				t.Fatal("did not panic")
			}
		})
	}
	// A table without a key still inserts.
	if got := noKey.Insert().Names(); fmt.Sprint(got) != "[at line version]" {
		t.Errorf("Insert names = %q", got)
	}
}

func TestBlindNewTableKeepsACopy(t *testing.T) {
	md := &qb.TableMetadata{
		Name:       "blind_copy",
		Columns:    []string{"id", "name", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "name", Columns: []string{"name"}}},
	}
	table := qb.NewTable(md)
	insertBefore := table.Insert().SQL(blindDollar)
	byNameBefore := table.SelectByIndexAll("name").SQL(blindDollar)

	// A caller reusing its metadata slice must not change a table already built.
	md.Name = "changed"
	md.Columns[1] = "changed"
	md.PrimaryKey[0] = "version"
	md.Indexes[0].Columns[0] = "id"
	md.Indexes[0].Name = "other"

	if got := table.Insert().SQL(blindDollar); got != insertBefore {
		t.Errorf("Insert changed with the metadata: %q, was %q", got, insertBefore)
	}
	if got := table.SelectByIndexAll("name").SQL(blindDollar); got != byNameBefore {
		t.Errorf("SelectByIndexAll changed with the metadata: %q, was %q", got, byNameBefore)
	}
	if got := table.Get().Names(); fmt.Sprint(got) != "[id]" {
		t.Errorf("Get names = %q, want [id]", got)
	}
}

func TestBlindStatementSharedAcrossGoroutines(t *testing.T) {
	stmt := qb.Raw("SELECT * FROM t WHERE a = :a AND b = :b")
	want := stmt.SQL(blindDollar)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				// Statements are package variables: rendering must not write to the statement.
				var got string
				if g%2 == 0 {
					got = stmt.SQL(blindDollar)
				} else {
					got = stmt.SQL(func(int) string { return "?" })
				}
				if g%2 == 0 && got != want {
					t.Errorf("SQL = %q, want %q", got, want)
					return
				}
				_ = stmt.Names()
			}
		}(g)
	}
	wg.Wait()
}
