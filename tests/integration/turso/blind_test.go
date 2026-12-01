//go:build integration

package turso_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/turso"
	"go.g3deon.com/pkgs/fault"
)

const blindChildEnv = "BLIND_TURSO_CHILD_PATH"

type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func blindLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(&blindLogs{}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func blindOpen(t *testing.T) (*database.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blind.db")
	db, err := turso.Open(context.Background(), turso.Config{Path: path}, blindLogger())
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, path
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

func TestBlindTursoOpen(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name     string
		givePath string
		wantErr  bool
	}{
		{"new file is created", filepath.Join(dir, "new.db"), false},
		{"missing directory", filepath.Join(dir, "missing", "app.db"), true},
		{"path with a query", filepath.Join(dir, "app.db") + "?mode=memory", true},
		{"path with a bare question mark", filepath.Join(dir, "what?.db"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := turso.Open(context.Background(), turso.Config{Path: tt.givePath}, blindLogger())
			if tt.wantErr {
				// A '?' read as driver options would silently open another file (or memory):
				// data written there is lost at restart.
				if !fault.Is(err, database.ErrOpen) {
					if db != nil {
						_ = db.Close()
					}
					t.Fatalf("err = %v, want ErrOpen", err)
				}
				if !strings.Contains(err.Error(), tt.givePath) {
					t.Errorf("err %q does not name the path %q", err, tt.givePath)
				}
				if db != nil {
					t.Error("Open returned a DB with its error")
				}
				if strings.Contains(tt.givePath, "?") {
					if _, statErr := os.Stat(filepath.Join(dir, "app.db")); statErr == nil {
						t.Error("Open created the file before the '?' in its path")
					}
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
		})
	}
}

// TestBlindTursoChild is the second process of TestBlindTursoOneProcessPerFile; run on its own it
// does nothing.
func TestBlindTursoChild(t *testing.T) {
	path := os.Getenv(blindChildEnv)
	if path == "" {
		return
	}
	db, err := turso.Open(context.Background(), turso.Config{Path: path}, blindLogger())
	switch {
	case err == nil:
		_ = db.Close()
		fmt.Println("BLIND_RESULT=opened")
	case fault.Is(err, database.ErrOpen):
		fmt.Println("BLIND_RESULT=erropen")
	default:
		fmt.Printf("BLIND_RESULT=other %v\n", err)
	}
}

func TestBlindTursoOneProcessPerFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blind.db")
	child := func() string {
		cmd := exec.Command(os.Args[0], "-test.run=^TestBlindTursoChild$", "-test.count=1")
		cmd.Env = append(os.Environ(), blindChildEnv+"="+path)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("child: %v\n%s", err, out)
		}
		for _, line := range strings.Split(string(out), "\n") {
			if r, ok := strings.CutPrefix(line, "BLIND_RESULT="); ok {
				return r
			}
		}
		t.Fatalf("child gave no result:\n%s", out)
		return ""
	}

	db, err := turso.Open(context.Background(), turso.Config{Path: path}, blindLogger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	blindExec(t, db, `CREATE TABLE blind_items (id INTEGER PRIMARY KEY)`, nil)
	// Two processes writing one file through this driver can corrupt it; the second must be refused.
	if got := child(); got != "erropen" {
		t.Errorf("a second process opening a held file: %s, want ErrOpen", got)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close releases the file: a migration command run after the service stopped must open it.
	if got := child(); got != "opened" {
		t.Errorf("a second process after Close: %s, want opened", got)
	}
}

func TestBlindTursoPragmasOnEveryConnection(t *testing.T) {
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
			// Several result sets open at once come from different pooled connections: a setting
			// applied to the first connection only is the classic bug.
			type blindRows interface {
				Next() bool
				Scan(...any) error
				Close() error
			}
			var open []blindRows
			for i := 0; i < 4; i++ {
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

func TestBlindTursoFaultMapping(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE blind_users (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE)`, nil)
	blindExec(t, db, `CREATE TABLE blind_orders (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES blind_users (id))`, nil)
	blindExec(t, db, `INSERT INTO blind_users (id, email) VALUES (1, 'a@x.io')`, nil)
	blindExec(t, db, `INSERT INTO blind_orders (id, user_id) VALUES (1, 1)`, nil)

	run := func(sqlText string) error {
		_, err := db.Exec(ctx, qb.Raw(sqlText), nil)
		return db.Wrap(err, "op", "BlindRepo.Save")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	tests := []struct {
		name     string
		give     func() error
		wantCode fault.Code
		wantKey  string
	}{
		{"unique column", func() error {
			return run(`INSERT INTO blind_users (id, email) VALUES (2, 'a@x.io')`)
		}, database.ErrUniqueViolation, "blind_users.email"},
		{"missing parent", func() error {
			return run(`INSERT INTO blind_orders (id, user_id) VALUES (2, 99)`)
		}, database.ErrForeignKeyViolation, ""},
		{"no row", func() error {
			var id int
			err := db.QueryRow(ctx, qb.Raw(`SELECT id FROM blind_users WHERE id = :id`), qb.M{"id": 42}).Scan(&id)
			return db.Wrap(err, "op", "BlindRepo.Find")
		}, database.ErrNotFound, ""},
		{"canceled context", func() error {
			_, err := db.Exec(canceled, qb.Raw(`INSERT INTO blind_users (id, email) VALUES (3, 'c@x.io')`), nil)
			return db.Wrap(err)
		}, database.ErrCanceled, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.give()
			// The edge maps these codes to statuses; a wrong code turns a user's mistake into a 500.
			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Fatalf("code = %v, want %v (err %v)", got, tt.wantCode, err)
			}
			if tt.wantKey != "" && !database.IsUniqueViolation(err, tt.wantKey) {
				t.Errorf("IsUniqueViolation(err, %q) = false; err %v", tt.wantKey, err)
			}
		})
	}
	if n := blindCount(t, db, "blind_users"); n != 1 {
		t.Errorf("blind_users has %d rows, want 1", n)
	}
}

func TestBlindTursoTransactions(t *testing.T) {
	ctx := context.Background()
	domainErr := errors.New("blind: domain refused")
	insert := qb.Raw(`INSERT INTO blind_items (name) VALUES (:name)`)

	tests := []struct {
		name      string
		give      func(db *database.DB) error
		wantErr   error
		wantPanic bool
		wantCount int
	}{
		{"commit", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				_, err := db.Exec(ctx, insert, qb.M{"name": "a"})
				return err
			})
		}, nil, false, 1},
		{"error rolls back", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, insert, qb.M{"name": "a"}); err != nil {
					return err
				}
				return domainErr
			})
		}, domainErr, false, 0},
		{"panic rolls back", func(db *database.DB) error {
			return db.InTx(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, insert, qb.M{"name": "a"}); err != nil {
					return err
				}
				panic("blind")
			})
		}, nil, true, 0},
		{"inner commit is undone by the outer rollback", func(db *database.DB) error {
			return db.Atomic(ctx, func(ctx context.Context) error {
				if err := db.InTx(ctx, func(ctx context.Context) error {
					_, err := db.Exec(ctx, insert, qb.M{"name": "inner"})
					return err
				}); err != nil {
					return err
				}
				return domainErr
			})
		}, domainErr, false, 0},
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
			// What was committed is what the next request reads.
			if n := blindCount(t, db, "blind_items"); n != tt.wantCount {
				t.Errorf("%d rows, want %d", n, tt.wantCount)
			}
			// The pool works after a rollback or a panic: no connection was left mid-transaction.
			if err := db.InTx(ctx, func(ctx context.Context) error {
				_, err := db.Exec(ctx, insert, qb.M{"name": "next"})
				return err
			}); err != nil {
				t.Errorf("a transaction after: %v", db.Wrap(err))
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
			t.Fatal(db.Wrap(err))
		}
		if n := blindCount(t, db, "blind_items"); n != 1 {
			t.Errorf("after commit %d rows, want 1", n)
		}
	})
}

func TestBlindTursoConcurrentReadThenWrite(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE blind_counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`, nil)
	blindExec(t, db, `INSERT INTO blind_counter (id, n) VALUES (1, 0)`, nil)
	read := qb.Raw(`SELECT n FROM blind_counter WHERE id = 1`)
	write := qb.Raw(`UPDATE blind_counter SET n = :n WHERE id = 1`)

	const workers, rounds = 6, 15
	var wg sync.WaitGroup
	errs := make(chan error, workers*rounds*2)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				// Read then write: without the write lock at BEGIN these fail with "database
				// snapshot is stale" or lose increments.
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

func TestBlindTursoTablesAndTimes(t *testing.T) {
	db, _ := blindOpen(t)
	ctx := context.Background()
	blindExec(t, db, `CREATE TABLE "order" ("id" INTEGER NOT NULL, "group" INTEGER NOT NULL, "at" TIMESTAMP NOT NULL, "version" INTEGER NOT NULL, PRIMARY KEY ("id", "group"))`, nil)
	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "order",
		Columns:    []string{"id", "group", "at", "version"},
		PrimaryKey: []string{"id", "group"},
		Indexes:    []qb.Index{{Name: "version", Columns: []string{"version"}}},
	})
	at := time.Date(2026, 11, 30, 13, 4, 5, 123456789, time.UTC)
	for _, row := range []qb.M{
		{"id": 1, "group": 1, "at": at, "version": 1},
		{"id": 2, "group": 1, "at": at, "version": 1},
		{"id": 2, "group": 2, "at": at, "version": 1},
	} {
		if _, err := db.Exec(ctx, orders.Insert(), row); err != nil {
			t.Fatalf("Insert: %v", db.Wrap(err))
		}
	}
	var id, group, version int
	var gotAt time.Time
	if err := db.QueryRow(ctx, orders.Get(), qb.M{"id": 2, "group": 1}).Scan(&id, &group, &gotAt, &version); err != nil {
		t.Fatalf("Get: %v", db.Wrap(err))
	}
	// A UTC time in a TIMESTAMP column must come back as the same instant.
	if !gotAt.Equal(at) {
		t.Errorf("time = %v, want %v", gotAt, at)
	}
	rows, err := db.Query(ctx, orders.SelectByIndexAll("version"), qb.M{"version": 1})
	if err != nil {
		t.Fatal(db.Wrap(err))
	}
	var order []string
	for rows.Next() {
		_ = rows.Scan(&id, &group, &gotAt, &version)
		order = append(order, fmt.Sprintf("%d/%d", id, group))
	}
	rows.Close()
	if fmt.Sprint(order) != "[2/2 2/1 1/1]" {
		t.Errorf("SelectByIndexAll order = %v, want newest first [2/2 2/1 1/1]", order)
	}
	update := orders.UpdateVersioned("version")
	if err := db.UpdateVersioned(ctx, update, qb.M{"id": 1, "group": 1, "at": at, "version": 1}); err != nil {
		t.Fatalf("UpdateVersioned: %v", db.Wrap(err))
	}
	// A lost update must be refused, not silently applied.
	if err := db.UpdateVersioned(ctx, update, qb.M{"id": 1, "group": 1, "at": at, "version": 1}); !fault.Is(err, database.ErrConflict) {
		t.Errorf("stale update err = %v, want ErrConflict", err)
	}
}

func TestBlindTursoMigrateHistory(t *testing.T) {
	ctx := context.Background()
	db, _ := blindOpen(t)
	files := map[string]string{
		"0001_create_items.up.sql": `CREATE TABLE blind_items (id INTEGER PRIMARY KEY, name TEXT NOT NULL)`,
		"0003_seed.up.sql":         `INSERT INTO blind_items (name) VALUES ('seed')`,
	}
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	// Idempotent: a deploy re-running the command must not seed twice.
	if err := database.Migrate(ctx, db, blindFS(files)); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if n := blindCount(t, db, "blind_items"); n != 1 {
		t.Fatalf("blind_items has %d rows after two runs, want 1", n)
	}
	status, err := database.MigrationStatus(ctx, db, blindFS(files))
	if err != nil || len(status) != 2 || !status[0].Applied || !status[1].Applied || status[1].AppliedAt.IsZero() {
		t.Fatalf("MigrationStatus = %+v, %v; want both applied", status, err)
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
			"0001_create_items.up.sql": files["0001_create_items.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
		}, database.ErrMigrationChanged},
		{"pending file older than the newest applied", map[string]string{
			"0001_create_items.up.sql": files["0001_create_items.up.sql"],
			"0002_late.up.sql":         `INSERT INTO blind_items (name) VALUES ('late')`,
			"0003_seed.up.sql":         files["0003_seed.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
		}, database.ErrMigrationFiles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := database.Migrate(ctx, db, blindFS(tt.give)); !fault.Is(err, tt.wantCode) {
				t.Errorf("Migrate err = %v, want %v", err, tt.wantCode)
			}
			// Nothing runs from a set that fails the checks.
			if n := blindCount(t, db, "blind_items"); n != 1 {
				t.Errorf("blind_items has %d rows, want 1", n)
			}
		})
	}

	t.Run("a failing file stops the run and is not recorded", func(t *testing.T) {
		failing := map[string]string{
			"0001_create_items.up.sql": files["0001_create_items.up.sql"],
			"0003_seed.up.sql":         files["0003_seed.up.sql"],
			"0004_more.up.sql":         `INSERT INTO blind_items (name) VALUES ('more')`,
			"0005_broken.up.sql":       `INSERT INTO blind_missing VALUES (1)`,
			"0006_after.up.sql":        `INSERT INTO blind_items (name) VALUES ('after')`,
		}
		if err := database.Migrate(ctx, db, blindFS(failing)); !fault.Is(err, database.ErrMigrate) {
			t.Fatalf("err = %v, want ErrMigrate", err)
		}
		if n := blindCount(t, db, "blind_items"); n != 2 {
			t.Errorf("blind_items has %d rows, want 2 (0004 applied, 0006 not run)", n)
		}
		failing["0005_broken.up.sql"] = `CREATE TABLE blind_fixed (x INTEGER)`
		if err := database.Migrate(ctx, db, blindFS(failing)); err != nil {
			t.Fatalf("Migrate after the fix: %v", err)
		}
		if n := blindCount(t, db, "blind_items"); n != 3 {
			t.Errorf("blind_items has %d rows, want 3", n)
		}
	})
}
