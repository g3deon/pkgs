package libsql_test

import (
	"context"
	"strings"
	"testing"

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
