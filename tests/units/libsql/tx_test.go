package libsql_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// After a failed statement sqld may already have ended the transaction, and the rollback database
// then runs is answered "cannot rollback - no transaction is active". That is the outcome the rollback
// wanted, so it is no warning.
func TestInTx_ServerEndedTheTransaction_NoRollbackWarning(t *testing.T) {
	tests := []struct {
		name         string
		giveRollback string
		wantWarning  bool
	}{
		{"no transaction is active", "SQLite error: cannot rollback - no transaction is active", false},
		{"any other failure", "SQLite error: disk I/O error", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.answer(func(sql string) (reply, bool) {
				switch sql {
				case statement:
					return reply{err: "SQLite error: UNIQUE constraint failed: p.e"}, true
				case "ROLLBACK":
					return reply{err: tt.giveRollback}, true
				}
				return reply{}, false
			})
			logger, buf := jsonLogger()
			db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, logger)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			err = db.InTx(context.Background(), func(ctx context.Context) error {
				_, err := db.Exec(ctx, qb.Raw(statement), nil)
				return db.Wrap(err)
			})

			if !fault.Is(err, database.ErrUniqueViolation) {
				t.Errorf("InTx() error = %v, want ErrUniqueViolation", err)
			}
			warned := strings.Contains(buf.String(), "database.rollback.failed")
			if warned != tt.wantWarning {
				t.Errorf("rollback warning = %t, want %t; log %q", warned, tt.wantWarning, buf.String())
			}
			if strings.Contains(buf.String(), "leaky") || strings.Contains(buf.String(), "INSERT") {
				t.Errorf("the statement reached the log: %q", buf.String())
			}
		})
	}
}

func TestInTx_Commit_RunsBeginAndCommit(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before := len(f.statementsRun())

	err = db.InTx(context.Background(), func(ctx context.Context) error {
		_, err := db.Exec(ctx, qb.Raw("UPDATE t SET n = 1"), nil)
		return err
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	got := f.statementsRun()[before:]
	want := []string{"BEGIN", "UPDATE t SET n = 1", "COMMIT"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("statements = %q, want %q", got, want)
	}
}

// A commit that the server refuses must come back: it is the one place a swallowed error would lose data.
func TestInTx_CommitRefused_IsAnError(t *testing.T) {
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) {
		if sql == "COMMIT" {
			return reply{err: "SQLite error: cannot commit - no transaction is active"}, true
		}
		return reply{}, false
	})
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = db.InTx(context.Background(), func(context.Context) error { return nil })

	if !fault.Is(err, database.ErrQuery) {
		t.Errorf("InTx() error = %v, want ErrQuery", err)
	}
}

// The migration guard turns foreign keys off for the file, checks the references before the commit,
// and turns them back on.
func TestMigrate_Guard_Statements(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before := len(f.statementsRun())

	err = database.Migrate(context.Background(), db, migrations("0001_a.up.sql", "CREATE TABLE a (id INTEGER);"))
	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	got := f.statementsRun()[before:]
	var order []string
	for _, s := range got {
		switch {
		case strings.HasPrefix(s, "PRAGMA foreign_keys"), s == "PRAGMA foreign_key_check", s == "COMMIT", s == "BEGIN":
			order = append(order, s)
		}
	}
	want := "PRAGMA foreign_keys=OFF|BEGIN|PRAGMA foreign_key_check|COMMIT|PRAGMA foreign_keys=ON"
	if strings.Join(order, "|") != want {
		t.Errorf("guard order = %q, want %q (all: %q)", strings.Join(order, "|"), want, got)
	}
}

func TestMigrate_Guard_OrphanFails(t *testing.T) {
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) {
		if sql == "PRAGMA foreign_key_check" {
			// table, rowid, parent, fkid: one orphan.
			return reply{rows: [][]int64{{0, 7, 0, 0}}}, true
		}
		return reply{}, false
	})
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = database.Migrate(context.Background(), db, migrations("0001_a.up.sql", "CREATE TABLE a (id INTEGER);"))

	if !fault.Is(err, database.ErrMigrate) {
		t.Errorf("Migrate() error = %v, want ErrMigrate", err)
	}
}

// The commit of a transaction the server ended is the case the docs call ErrTimeout, whichever way the
// server says it: sqld's text, or the bare 400 and Cloud's text of a transaction left idle.
func TestInTx_ServerEndedTheTransaction_CommitIsTimeout(t *testing.T) {
	tests := []struct {
		name string
		give reply
	}{
		{"sqld, write lock held too long", reply{err: "Transaction timed out"}},
		{"sqld, stream idle", reply{status: 400}},
		{"Cloud, stream idle", reply{err: "SQLite error: interactive transaction was rolled back because the stream was idle for too long"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.answer(func(sql string) (reply, bool) { return tt.give, sql == "COMMIT" })
			db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			err = db.InTx(context.Background(), func(context.Context) error { return nil })

			if !fault.Is(err, database.ErrTimeout) {
				t.Errorf("InTx() error = %v, want ErrTimeout", err)
			}
		})
	}
}

// A transaction idle past the server's limit is gone when the statement fails: the caller gets
// ErrTimeout, which says to run the transaction again.
func TestInTx_StreamExpired_StatementIsTimeout(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = db.InTx(context.Background(), func(ctx context.Context) error {
		f.expireStreams()
		_, err := db.Exec(ctx, qb.Raw("UPDATE t SET n = 1"), nil)
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("InTx() error = %v, want ErrTimeout", err)
	}
}

// Turso Cloud closes a stream when a statement ends outside a transaction, and a migration holds one
// connection across the guard's statements, so what must survive on one stream has to travel in one
// request: foreign keys off (a setting of the stream) and the BEGIN that follows. Sent apart, the
// BEGIN would find a closed stream and the file would run with foreign keys on, where a rebuild of a
// referenced table cascades.
func TestMigrate_ServerClosesStreams_ForeignKeysOffAndBeginShareARequest(t *testing.T) {
	f := newFake(t)
	f.closesStreams()
	logger, buf := jsonLogger()
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	err = database.Migrate(context.Background(), db, migrations("0001_a.up.sql", "CREATE TABLE a (id INTEGER);"))

	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	together := false
	for _, request := range f.requestsRun() {
		for i, s := range request {
			if s == "PRAGMA foreign_keys=OFF" && i+1 < len(request) && request[i+1] == "BEGIN" {
				together = true
			}
		}
	}
	if !together {
		t.Errorf("PRAGMA foreign_keys=OFF and BEGIN were not in one request: %q", f.requestsRun())
	}
	// The pragma died with the stream the COMMIT closed: nothing is left to restore, so no warning.
	if strings.Contains(buf.String(), "restoreFailed") {
		t.Errorf("Migrate warned about restoring foreign keys: %q", buf.String())
	}
}

// A commit that the server does not answer ends with the caller's context, and the connection is not
// reused: it may hold a transaction the server has not ended.
func TestInTx_CommitUnanswered_ReturnsWhenTheContextEnds(t *testing.T) {
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) { return reply{hold: 10 * time.Second}, sql == "COMMIT" })
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()

	err = db.InTx(ctx, func(context.Context) error { return nil })

	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("InTx() took %v with its context over after 400ms", took)
	}
	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("InTx() error = %v, want ErrTimeout", err)
	}
}

// The rollback after a failed statement uses a context of its own (the caller's may be over), and it
// must end too: a server that never answers it cannot hold the caller.
func TestInTx_RollbackUnanswered_ReturnsWithinItsLimit(t *testing.T) {
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) { return reply{hold: 20 * time.Second}, sql == "ROLLBACK" })
	logger, buf := jsonLogger()
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now()

	err = db.InTx(context.Background(), func(context.Context) error { return errors.New("the caller's own failure") })

	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("InTx() took %v, the rollback has no limit", took)
	}
	if err == nil || err.Error() != "the caller's own failure" {
		t.Errorf("InTx() error = %v, want the callback's own", err)
	}
	if !strings.Contains(buf.String(), "database.rollback.failed") {
		t.Errorf("an unanswered rollback was not logged: %q", buf.String())
	}
}
