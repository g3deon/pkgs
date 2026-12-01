//go:build integration

package sqlite_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/sqlite"
	"go.g3deon.com/pkgs/fault"
)

type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func blindLogger(w *blindLogs) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// blindOpen opens a fresh database file in its own directory and closes it with the test.
func blindOpen(t *testing.T) (*database.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blind.db")
	db := blindOpenPath(t, path)
	return db, path
}

func blindOpenPath(t *testing.T, path string) *database.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: path}, blindLogger(&blindLogs{}))
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func blindExec(t *testing.T, db *database.DB, sqlText string, args qb.M) {
	t.Helper()
	if _, err := db.Exec(context.Background(), qb.Raw(sqlText), args); err != nil {
		t.Fatalf("Exec(%q): %v", sqlText, db.Wrap(err))
	}
}

func blindCount(t *testing.T, db *database.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), qb.Raw("SELECT count(*) FROM "+table), nil).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, db.Wrap(err))
	}
	return n
}

func blindFS(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, body := range files {
		fsys[name] = &fstest.MapFile{Data: []byte(body)}
	}
	return fsys
}

func TestBlindSQLiteOpen(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name     string
		givePath string
		wantErr  bool
	}{
		{"new file is created", filepath.Join(dir, "new.db"), false},
		{"missing directory", filepath.Join(dir, "missing", "app.db"), true},
		{"path is a directory", dir, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sqlite.Open(context.Background(), sqlite.Config{Path: tt.givePath}, blindLogger(&blindLogs{}))
			if tt.wantErr {
				// A startup failure must say which file, or an operator cannot tell a wrong
				// DATABASE_PATH from a broken disk.
				if !fault.Is(err, database.ErrOpen) {
					t.Fatalf("err = %v, want ErrOpen", err)
				}
				if !strings.Contains(err.Error(), tt.givePath) {
					t.Errorf("err %q does not name the path %q", err, tt.givePath)
				}
				if db != nil {
					t.Error("Open returned a DB with its error")
				}
				// The directory must not have been created behind the caller's back.
				if _, statErr := os.Stat(filepath.Dir(tt.givePath)); tt.name == "missing directory" && statErr == nil {
					t.Error("Open created the missing directory")
				}
				return
			}
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if err := db.Ping(context.Background()); err != nil {
				t.Fatalf("Ping: %v", err)
			}
			if _, err := os.Stat(tt.givePath); err != nil {
				t.Errorf("the file was not created: %v", err)
			}
			if err := db.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if err := db.Ping(context.Background()); err == nil {
				t.Error("Ping after Close succeeded")
			}
		})
	}
}

func TestBlindSQLitePragmasOnEveryConnection(t *testing.T) {
	db, _ := blindOpen(t)
	tests := []struct {
		name    string
		giveSQL string
		want    string
	}{
		{"WAL", "PRAGMA journal_mode", "wal"},
		{"foreign keys", "PRAGMA foreign_keys", "1"},
		{"busy timeout", "PRAGMA busy_timeout", "5000"},
		{"synchronous NORMAL", "PRAGMA synchronous", "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Hold several result sets open at once so each comes from a different pooled
			// connection: a setting applied to the first connection only is the classic bug.
			const conns = 4
			var open []interface {
				Next() bool
				Scan(...any) error
				Close() error
			}
			for i := 0; i < conns; i++ {
				rows, err := db.Query(context.Background(), qb.Raw(tt.giveSQL), nil)
				if err != nil {
					t.Fatalf("Query: %v", err)
				}
				open = append(open, rows)
			}
			for i, rows := range open {
				var got string
				if !rows.Next() {
					t.Fatalf("connection %d: no row", i)
				}
				if err := rows.Scan(&got); err != nil {
					t.Fatalf("Scan: %v", err)
				}
				if strings.ToLower(got) != tt.want {
					t.Errorf("connection %d: %s = %q, want %q", i, tt.giveSQL, got, tt.want)
				}
				rows.Close()
			}
		})
	}
}

func TestBlindSQLiteFaultMapping(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE blind_users (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE, org TEXT, nick TEXT)`, nil)
	blindExec(t, db, `CREATE UNIQUE INDEX blind_users_org_nick ON blind_users (org, nick)`, nil)
	blindExec(t, db, `CREATE TABLE blind_orders (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES blind_users (id))`, nil)
	blindExec(t, db, `INSERT INTO blind_users (id, email, org, nick) VALUES (1, 'a@x.io', 'g3', 'ann')`, nil)
	blindExec(t, db, `INSERT INTO blind_orders (id, user_id) VALUES (1, 1)`, nil)

	run := func(sqlText string) error {
		_, err := db.Exec(ctx, qb.Raw(sqlText), nil)
		return db.Wrap(err, "op", "BlindRepo.Save")
	}
	tests := []struct {
		name     string
		give     func() error
		wantCode fault.Code
		wantKey  string // checked with IsUniqueViolation when set
	}{
		{"unique column", func() error {
			return run(`INSERT INTO blind_users (id, email) VALUES (2, 'a@x.io')`)
		}, database.ErrUniqueViolation, "blind_users.email"},
		{"unique index on two columns names its first", func() error {
			return run(`INSERT INTO blind_users (id, email, org, nick) VALUES (3, 'b@x.io', 'g3', 'ann')`)
		}, database.ErrUniqueViolation, "blind_users.org"},
		{"primary key", func() error {
			return run(`INSERT INTO blind_users (id, email) VALUES (1, 'c@x.io')`)
		}, database.ErrUniqueViolation, ""},
		{"missing parent", func() error {
			return run(`INSERT INTO blind_orders (id, user_id) VALUES (2, 99)`)
		}, database.ErrForeignKeyViolation, ""},
		{"parent still referenced", func() error {
			return run(`DELETE FROM blind_users WHERE id = 1`)
		}, database.ErrForeignKeyViolation, ""},
		{"no row", func() error {
			var id int
			err := db.QueryRow(ctx, qb.Raw(`SELECT id FROM blind_users WHERE id = :id`), qb.M{"id": 42}).Scan(&id)
			return db.Wrap(err, "op", "BlindRepo.Find")
		}, database.ErrNotFound, ""},
		{"syntax error", func() error { return run(`SELEKT 1`) }, database.ErrQuery, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.give()
			// The edge maps these codes to statuses: a unique violation reported as Internal is a
			// 500 for a user who only typed an email already taken.
			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Fatalf("code = %v, want %v (err %v)", got, tt.wantCode, err)
			}
			if tt.wantKey != "" && !database.IsUniqueViolation(err, tt.wantKey) {
				t.Errorf("IsUniqueViolation(err, %q) = false; err %v", tt.wantKey, err)
			}
			// No code's message names the schema; the client sees only the message.
			if strings.Contains(fault.CodeOf(err).Message(), "blind_") {
				t.Errorf("message %q names the schema", fault.CodeOf(err).Message())
			}
		})
	}
	// The violations must not have left anything behind.
	if n := blindCount(t, db, "blind_users"); n != 1 {
		t.Errorf("blind_users has %d rows, want 1", n)
	}
}

func TestBlindSQLiteTableStatements(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	// Keyword names: only quoting makes them work.
	blindExec(t, db, `CREATE TABLE "order" ("id" INTEGER NOT NULL, "group" INTEGER NOT NULL, "select" TEXT NOT NULL, "version" INTEGER NOT NULL, PRIMARY KEY ("id", "group"))`, nil)
	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "order",
		Columns:    []string{"id", "group", "select", "version"},
		PrimaryKey: []string{"id", "group"},
		Indexes:    []qb.Index{{Name: "select", Columns: []string{"select"}}},
	})

	for _, row := range []qb.M{
		{"id": 1, "group": 1, "select": "open", "version": 1},
		{"id": 2, "group": 1, "select": "open", "version": 1},
		{"id": 2, "group": 2, "select": "open", "version": 1},
		{"id": 3, "group": 1, "select": "paid", "version": 1},
	} {
		if _, err := db.Exec(ctx, orders.Insert(), row); err != nil {
			t.Fatalf("Insert %v: %v", row, db.Wrap(err))
		}
	}

	var id, group, version int
	var status string
	err := db.QueryRow(ctx, orders.Get(), qb.M{"id": 2, "group": 2}).Scan(&id, &group, &status, &version)
	// Get returns every column in the declared order, the order a repository scans them.
	if err != nil || id != 2 || group != 2 || status != "open" || version != 1 {
		t.Fatalf("Get = (%d, %d, %q, %d, %v), want (2, 2, open, 1)", id, group, status, version, err)
	}

	rows, err := db.Query(ctx, orders.SelectByIndexAll("select"), qb.M{"select": "open"})
	if err != nil {
		t.Fatalf("SelectByIndexAll: %v", err)
	}
	var got []string
	for rows.Next() {
		if err := rows.Scan(&id, &group, &status, &version); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d/%d", id, group))
	}
	rows.Close()
	// Newest first: every key column descending.
	if want := "[2/2 2/1 1/1]"; fmt.Sprint(got) != want {
		t.Errorf("SelectByIndexAll order = %v, want %s", got, want)
	}

	// The parameters bind from the column names alone; the version is the one read.
	update := orders.UpdateVersioned("version")
	if err := db.UpdateVersioned(ctx, update, qb.M{"id": 2, "group": 2, "select": "paid", "version": 1}); err != nil {
		t.Fatalf("UpdateVersioned: %v", err)
	}
	_ = db.QueryRow(ctx, orders.Get(), qb.M{"id": 2, "group": 2}).Scan(&id, &group, &status, &version)
	if status != "paid" || version != 2 {
		t.Errorf("after update: status %q version %d, want paid 2", status, version)
	}
	// The same stale version again is a lost update and must be refused.
	err = db.UpdateVersioned(ctx, update, qb.M{"id": 2, "group": 2, "select": "void", "version": 1})
	if !fault.Is(err, database.ErrConflict) {
		t.Errorf("stale update err = %v, want ErrConflict", err)
	}
	// Only the row named by the whole key changes.
	_ = db.QueryRow(ctx, orders.Get(), qb.M{"id": 2, "group": 1}).Scan(&id, &group, &status, &version)
	if status != "open" || version != 1 {
		t.Errorf("a neighbour row changed: %q %d", status, version)
	}

	if _, err := db.Exec(ctx, orders.Delete(), qb.M{"id": 2, "group": 2}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	err = db.UpdateVersioned(ctx, update, qb.M{"id": 2, "group": 2, "select": "paid", "version": 2})
	if !fault.Is(err, database.ErrConflict) {
		t.Errorf("update of a deleted row err = %v, want ErrConflict", err)
	}
	if n := blindCount(t, db, `"order"`); n != 3 {
		t.Errorf("%d rows left, want 3", n)
	}

	// A table whose only non-key column is the version: the SET clause has nothing but it.
	blindExec(t, db, `CREATE TABLE blind_marks (id INTEGER PRIMARY KEY, version INTEGER NOT NULL)`, nil)
	marks := qb.NewTable(&qb.TableMetadata{Name: "blind_marks", Columns: []string{"id", "version"}, PrimaryKey: []string{"id"}})
	if _, err := db.Exec(ctx, marks.Insert(), qb.M{"id": 1, "version": 1}); err != nil {
		t.Fatalf("Insert: %v", db.Wrap(err))
	}
	if err := db.UpdateVersioned(ctx, marks.UpdateVersioned("version"), qb.M{"id": 1, "version": 1}); err != nil {
		t.Errorf("UpdateVersioned with no other column: %v", db.Wrap(err))
	}
	// A one-column table still inserts and reads.
	blindExec(t, db, `CREATE TABLE blind_tags (name TEXT PRIMARY KEY)`, nil)
	tags := qb.NewTable(&qb.TableMetadata{Name: "blind_tags", Columns: []string{"name"}, PrimaryKey: []string{"name"}})
	if _, err := db.Exec(ctx, tags.Insert(), qb.M{"name": "go"}); err != nil {
		t.Fatalf("Insert one column: %v", db.Wrap(err))
	}
	var name string
	if err := db.QueryRow(ctx, tags.Get(), qb.M{"name": "go"}).Scan(&name); err != nil || name != "go" {
		t.Errorf("Get one column = %q, %v", name, err)
	}
}

func TestBlindSQLiteTransactions(t *testing.T) {
	ctx := context.Background()
	domainErr := errors.New("blind: domain refused")
	insert := qb.Raw(`INSERT INTO blind_items (name) VALUES (:name)`)

	tests := []struct {
		name      string
		give      func(db *database.DB) error
		wantErr   error
		wantPanic bool
		wantNames string
	}{
		{"commit", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				_, err := db.Exec(ctx, insert, qb.M{"name": "a"})
				return err
			})
		}, nil, false, "[a]"},
		{"error rolls back", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, insert, qb.M{"name": "a"}); err != nil {
					return err
				}
				return domainErr
			})
		}, domainErr, false, "[]"},
		{"panic rolls back", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, insert, qb.M{"name": "a"}); err != nil {
					return err
				}
				panic("blind")
			})
		}, nil, true, "[]"},
		{"inner error swallowed commits with the rest on SQLite", func(db *database.DB) error {
			return db.Atomic(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, insert, qb.M{"name": "outer"}); err != nil {
					return err
				}
				_ = db.InTx(ctx, func(ctx context.Context) error {
					if _, err := db.Exec(ctx, insert, qb.M{"name": "inner"}); err != nil {
						return err
					}
					return domainErr
				})
				return nil
			})
		}, nil, false, "[inner outer]"},
		{"inner commit is undone by the outer rollback", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				if err := db.InTx(ctx, func(ctx context.Context) error {
					_, err := db.Exec(ctx, insert, qb.M{"name": "inner"})
					return err
				}); err != nil {
					return err
				}
				return domainErr
			})
		}, domainErr, false, "[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _ := blindOpen(t)
			blindExec(t, db, `CREATE TABLE blind_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`, nil)
			var err error
			recovered := func() (r any) {
				defer func() { r = recover() }()
				err = tt.give(db)
				return nil
			}()
			if (recovered != nil) != tt.wantPanic {
				t.Fatalf("recovered %v, want panic %v", recovered, tt.wantPanic)
			}
			if err != tt.wantErr {
				t.Errorf("err = %v, want %v unchanged", err, tt.wantErr)
			}
			// What was committed is what a later request reads; a rollback that leaves a row or a
			// commit that loses one corrupts data silently.
			rows, qerr := db.Query(ctx, qb.Raw(`SELECT name FROM blind_items ORDER BY name`), nil)
			if qerr != nil {
				t.Fatal(qerr)
			}
			var names []string
			for rows.Next() {
				var n string
				_ = rows.Scan(&n)
				names = append(names, n)
			}
			rows.Close()
			if got := fmt.Sprint(names); got != tt.wantNames && !(tt.wantNames == "[]" && names == nil) {
				t.Errorf("rows = %v, want %s", names, tt.wantNames)
			}
		})
	}

	t.Run("another context does not see the uncommitted row", func(t *testing.T) {
		db, _ := blindOpen(t)
		blindExec(t, db, `CREATE TABLE blind_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`, nil)
		err := db.InTx(ctx, func(txCtx context.Context) error {
			if _, err := db.Exec(txCtx, insert, qb.M{"name": "a"}); err != nil {
				return err
			}
			var inside, outside int
			if err := db.QueryRow(txCtx, qb.Raw(`SELECT count(*) FROM blind_items`), nil).Scan(&inside); err != nil {
				return err
			}
			if err := db.QueryRow(ctx, qb.Raw(`SELECT count(*) FROM blind_items`), nil).Scan(&outside); err != nil {
				return err
			}
			if inside != 1 || outside != 0 {
				t.Errorf("inside the transaction %d rows, outside %d; want 1 and 0", inside, outside)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if n := blindCount(t, db, "blind_items"); n != 1 {
			t.Errorf("after commit %d rows, want 1", n)
		}
	})
}

func TestBlindSQLiteConcurrentReadThenWrite(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE blind_counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`, nil)
	blindExec(t, db, `INSERT INTO blind_counter (id, n) VALUES (1, 0)`, nil)
	read := qb.Raw(`SELECT n FROM blind_counter WHERE id = 1`)
	write := qb.Raw(`UPDATE blind_counter SET n = :n WHERE id = 1`)

	const workers, rounds = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				// Read then write in one transaction: with a deferred BEGIN two of these fail with
				// "database is locked" or lose an increment; the write lock taken at BEGIN serializes them.
				err := db.InTx(ctx, func(ctx context.Context) error {
					var n int
					if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil {
						return err
					}
					_, err := db.Exec(ctx, write, qb.M{"n": n + 1})
					return err
				})
				if err != nil {
					errs <- db.Wrap(err)
				}
				// Plain reads alongside, from the pool.
				var n int
				if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil {
					errs <- db.Wrap(err)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent transaction failed: %v", err)
	}
	var n int
	_ = db.QueryRow(ctx, read, nil).Scan(&n)
	if n != workers*rounds {
		t.Errorf("counter = %d, want %d: increments were lost", n, workers*rounds)
	}
}

func TestBlindSQLiteContextEnded(t *testing.T) {
	db, _ := blindOpen(t)
	blindExec(t, db, `CREATE TABLE blind_items (id INTEGER PRIMARY KEY)`, nil)
	// A query long enough that only an interrupt ends it quickly.
	slow := qb.Raw(`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM c WHERE x < 300000000) SELECT count(*) FROM c`)

	tests := []struct {
		name     string
		giveCtx  func() (context.Context, context.CancelFunc)
		giveStmt *qb.Statement
		wantCode fault.Code
	}{
		{"canceled before the call", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, qb.Raw(`SELECT count(*) FROM blind_items`), database.ErrCanceled},
		{"deadline during a long query", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 100*time.Millisecond)
		}, slow, database.ErrTimeout},
		{"canceled during a long query", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(100*time.Millisecond, cancel)
			return ctx, cancel
		}, slow, database.ErrCanceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.giveCtx()
			defer cancel()
			start := time.Now()
			var n int
			err := db.Wrap(db.QueryRow(ctx, tt.giveStmt, nil).Scan(&n), "op", "BlindRepo.Count")
			// A request whose client left must stop holding a connection, and report why: a
			// timeout counted as an internal query failure pages the wrong person.
			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Errorf("code = %v, want %v (err %v)", got, tt.wantCode, err)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("the query ran %v after its context ended", elapsed)
			}
		})
	}
	// The pool is still usable after interrupted queries.
	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

func TestBlindSQLiteTimes(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE blind_events (id INTEGER PRIMARY KEY, at TIMESTAMP NOT NULL)`, nil)
	tests := []struct {
		name string
		give time.Time
	}{
		{"UTC with nanoseconds", time.Date(2026, 11, 30, 13, 4, 5, 123456789, time.UTC)},
		{"UTC whole second", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"another zone", time.Date(2026, 6, 1, 8, 30, 0, 500000000, time.FixedZone("blind", -5*3600))},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := db.Exec(ctx, qb.Raw(`INSERT INTO blind_events (id, at) VALUES (:id, :at)`), qb.M{"id": i, "at": tt.give}); err != nil {
				t.Fatal(db.Wrap(err))
			}
			var got time.Time
			if err := db.QueryRow(ctx, qb.Raw(`SELECT at FROM blind_events WHERE id = :id`), qb.M{"id": i}).Scan(&got); err != nil {
				t.Fatal(db.Wrap(err))
			}
			// "a time.Time written to one is scanned back equal to it".
			if !got.Equal(tt.give) {
				t.Errorf("scanned %v, want Equal to %v", got, tt.give)
			}
		})
	}
}

func TestBlindSQLiteMigrateHistory(t *testing.T) {
	ctx := context.Background()
	db, _ := blindOpen(t)
	files := map[string]string{
		"0001_create_items.up.sql": `CREATE TABLE blind_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		"0003_seed.up.sql":         `INSERT INTO blind_items (name) VALUES ('seed')`,
		"README.md":                "ignored",
	}
	before := time.Now().Add(-time.Minute)
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Running it again applies nothing: a deploy re-running the command must not seed twice.
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := blindCount(t, db, "blind_items"); n != 1 {
		t.Fatalf("blind_items has %d rows after two runs, want 1", n)
	}
	status, err := database.MigrationStatus(ctx, db, blindFS(files))
	if err != nil {
		t.Fatalf("MigrationStatus: %v", err)
	}
	if len(status) != 2 {
		t.Fatalf("status = %+v, want two files", status)
	}
	for _, m := range status {
		if !m.Applied || m.AppliedAt.Before(before) || m.AppliedAt.After(time.Now().Add(time.Minute)) {
			t.Errorf("status %+v, want applied just now", m)
		}
	}

	tests := []struct {
		name     string
		give     map[string]string
		wantCode fault.Code
	}{
		{"applied file changed", map[string]string{
			"0001_create_items.up.sql": `CREATE TABLE blind_items (id INTEGER PRIMARY KEY, name TEXT)`,
			"0003_seed.up.sql":         files["0003_seed.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
		}, database.ErrMigrationChanged},
		{"applied file removed", map[string]string{
			"0003_seed.up.sql": files["0003_seed.up.sql"],
			"0004_more.up.sql": `INSERT INTO blind_items (name) VALUES ('more')`,
		}, database.ErrMigrationChanged},
		{"pending file older than the newest applied", map[string]string{
			"0002_late.up.sql":         `INSERT INTO blind_items (name) VALUES ('late')`,
			"0001_create_items.up.sql": files["0001_create_items.up.sql"],
			"0003_seed.up.sql":         files["0003_seed.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
		}, database.ErrMigrationFiles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := database.Migrate(ctx, db, blindFS(tt.give))
			if !fault.Is(err, tt.wantCode) {
				t.Errorf("Migrate err = %v, want %v", err, tt.wantCode)
			}
			if _, err := database.MigrationStatus(ctx, db, blindFS(tt.give)); !fault.Is(err, tt.wantCode) {
				t.Errorf("MigrationStatus err = %v, want %v", err, tt.wantCode)
			}
			// Nothing runs: the valid pending 0004 must not have been applied either.
			if n := blindCount(t, db, "blind_items"); n != 1 {
				t.Errorf("blind_items has %d rows, want 1: a file ran from an invalid set", n)
			}
		})
	}

	t.Run("a failing file is rolled back and the ones before it stay", func(t *testing.T) {
		failing := map[string]string{
			"0001_create_items.up.sql": files["0001_create_items.up.sql"],
			"0003_seed.up.sql":         files["0003_seed.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
			"0005_broken.up.sql":       "CREATE TABLE blind_partial (x INTEGER);\nINSERT INTO blind_missing VALUES (1);",
			"0006_after.up.sql":        `INSERT INTO blind_items (name) VALUES ('after')`,
		}
		err := database.Migrate(ctx, db, blindFS(failing))
		if !fault.Is(err, database.ErrMigrate) {
			t.Fatalf("err = %v, want ErrMigrate", err)
		}
		if n := blindCount(t, db, "blind_items"); n != 2 {
			t.Errorf("blind_items has %d rows, want 2 (0004 applied, 0006 not run)", n)
		}
		var tables int
		_ = db.QueryRow(ctx, qb.Raw(`SELECT count(*) FROM sqlite_master WHERE name = 'blind_partial'`), nil).Scan(&tables)
		if tables != 0 {
			t.Error("the failing file's first statement was not rolled back")
		}
		status, err := database.MigrationStatus(ctx, db, blindFS(failing))
		if err != nil {
			t.Fatalf("MigrationStatus: %v", err)
		}
		var applied []bool
		for _, m := range status {
			applied = append(applied, m.Applied)
		}
		if fmt.Sprint(applied) != "[true true true false false]" {
			t.Errorf("applied = %v, want [true true true false false]", applied)
		}
		// The failed file was not recorded, so fixing it is not a change to an applied file.
		failing["0005_broken.up.sql"] = `CREATE TABLE blind_partial (x INTEGER)`
		if err := database.Migrate(ctx, db, blindFS(failing)); err != nil {
			t.Fatalf("Migrate after the fix: %v", err)
		}
		if n := blindCount(t, db, "blind_items"); n != 3 {
			t.Errorf("blind_items has %d rows, want 3", n)
		}
	})
}

func TestBlindSQLiteMigrateRebuildsReferencedTable(t *testing.T) {
	ctx := context.Background()
	db, _ := blindOpen(t)
	files := map[string]string{
		"0001_create.up.sql": `CREATE TABLE blind_parents (id INTEGER PRIMARY KEY, name TEXT);
CREATE TABLE blind_children (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES blind_parents (id) ON DELETE CASCADE);
CREATE TABLE blind_pets (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES blind_parents (id) ON DELETE SET NULL);`,
	}
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	blindExec(t, db, `INSERT INTO blind_parents (id, name) VALUES (1, 'a'), (2, NULL)`, nil)
	blindExec(t, db, `INSERT INTO blind_children (id, parent_id) VALUES (1, 1), (2, 2)`, nil)
	blindExec(t, db, `INSERT INTO blind_pets (id, parent_id) VALUES (1, 1)`, nil)

	// The rebuild SQLite's docs prescribe: with foreign keys on, the DROP would cascade and delete
	// the children, and null the pets.
	files["0002_rebuild.up.sql"] = `CREATE TABLE blind_parents_new (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '');
INSERT INTO blind_parents_new (id, name) SELECT id, coalesce(name, '') FROM blind_parents;
DROP TABLE blind_parents;
ALTER TABLE blind_parents_new RENAME TO blind_parents;`
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if n := blindCount(t, db, "blind_children"); n != 2 {
		t.Errorf("children = %d after the rebuild, want 2: the drop cascaded", n)
	}
	var petParent *int64
	_ = db.QueryRow(ctx, qb.Raw(`SELECT parent_id FROM blind_pets WHERE id = 1`), nil).Scan(&petParent)
	if petParent == nil || *petParent != 1 {
		t.Errorf("pet's parent = %v after the rebuild, want 1: the drop set it null", petParent)
	}

	// A file that leaves a dangling reference is refused before its commit.
	files["0003_dangling.up.sql"] = `DELETE FROM blind_parents WHERE id = 2`
	err := database.Migrate(ctx, db, blindFS(files))
	if !fault.Is(err, database.ErrMigrate) {
		t.Errorf("dangling reference err = %v, want ErrMigrate", err)
	}
	if n := blindCount(t, db, "blind_parents"); n != 2 {
		t.Errorf("parents = %d, want 2: the refused file was committed", n)
	}

	// Foreign keys are back on for every connection the pool hands out afterwards.
	for i := 0; i < 4; i++ {
		_, err := db.Exec(ctx, qb.Raw(`INSERT INTO blind_children (id, parent_id) VALUES (:id, 99)`), qb.M{"id": 100 + i})
		if !fault.Is(db.Wrap(err), database.ErrForeignKeyViolation) {
			t.Fatalf("insert with a missing parent after Migrate: err %v, want ErrForeignKeyViolation", err)
		}
	}
}

func TestBlindSQLiteTwoMigratorsAtOnce(t *testing.T) {
	ctx := context.Background()
	for round := 0; round < 5; round++ {
		path := filepath.Join(t.TempDir(), "blind.db")
		dbs := []*database.DB{blindOpenPath(t, path), blindOpenPath(t, path)}
		files := blindFS(map[string]string{
			"0001_create.up.sql": `CREATE TABLE IF NOT EXISTS blind_items (id INTEGER PRIMARY KEY, name TEXT)`,
			"0002_seed.up.sql":   `INSERT INTO blind_items (name) VALUES ('seed')`,
			"0003_more.up.sql":   `INSERT INTO blind_items (name) VALUES ('more')`,
		})
		var wg sync.WaitGroup
		errs := make([]error, len(dbs))
		for i, db := range dbs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = database.Migrate(ctx, db, files)
			}()
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil && !fault.Is(err, database.ErrMigrate) {
				t.Errorf("round %d migrator %d: err = %v, want nil or ErrMigrate", round, i, err)
			}
		}
		// Whoever won, each file ran once, and a later run finishes what a loser left.
		if err := database.Migrate(ctx, dbs[0], files); err != nil {
			t.Fatalf("round %d: Migrate after the race: %v", round, err)
		}
		if n := blindCount(t, dbs[0], "blind_items"); n != 2 {
			t.Errorf("round %d: %d rows, want 2: a file was applied twice", round, n)
		}
	}
}
