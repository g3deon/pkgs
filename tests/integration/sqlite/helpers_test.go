//go:build integration

package sqlite_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/sqlite"
	"go.g3deon.com/pkgs/fault"
)

// Test codes are package variables: fault.Define panics on a repeated number, so defining one in a
// test body would break -count=2.
var errTest = fault.Define(30451, fault.Internal, "Test failure")

// schema is what the error tests run on; events declares its time column TIMESTAMP because the
// driver only scans a time.Time back from a column declared so.
const schema = `
CREATE TABLE orgs (id INTEGER PRIMARY KEY);
CREATE TABLE users (id INTEGER PRIMARY KEY, org_id INTEGER NOT NULL REFERENCES orgs (id), email TEXT NOT NULL UNIQUE, version INTEGER NOT NULL);
CREATE TABLE members (org_id INTEGER NOT NULL, user_id INTEGER NOT NULL, role TEXT NOT NULL);
CREATE UNIQUE INDEX members_org_id_key ON members (org_id, user_id);
CREATE TABLE tokens (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, used_at TEXT);
CREATE UNIQUE INDEX tokens_user_id_key ON tokens (user_id) WHERE used_at IS NULL;
CREATE TABLE events (id INTEGER PRIMARY KEY, at TIMESTAMP NOT NULL);
`

var (
	orgs = qb.NewTable(&qb.TableMetadata{Name: "orgs", Columns: []string{"id"}, PrimaryKey: []string{"id"}})

	users = qb.NewTable(&qb.TableMetadata{
		Name:       "users",
		Columns:    []string{"id", "org_id", "email", "version"},
		PrimaryKey: []string{"id"},
	})

	members = qb.NewTable(&qb.TableMetadata{Name: "members", Columns: []string{"org_id", "user_id", "role"}})

	tokens = qb.NewTable(&qb.TableMetadata{
		Name:       "tokens",
		Columns:    []string{"id", "user_id", "used_at"},
		PrimaryKey: []string{"id"},
	})

	events = qb.NewTable(&qb.TableMetadata{Name: "events", Columns: []string{"id", "at"}, PrimaryKey: []string{"id"}})
)

// openTemp opens a fresh database file, with a JSON logger on the returned buffer, and closes it when
// the test ends.
func openTemp(t *testing.T) (*database.DB, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: filepath.Join(t.TempDir(), "test.db")}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return db, &logs
}

// discard is a logger for tests that do not read the log.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// openSchema is openTemp with the error tests' schema created.
func openSchema(t *testing.T) *database.DB {
	t.Helper()
	db, _ := openTemp(t)
	for _, stmt := range splitStatements(schema) {
		mustExec(t, db, stmt)
	}
	return db
}

func mustExec(t *testing.T, db *database.DB, sql string) {
	t.Helper()
	if _, err := db.Exec(context.Background(), qb.Raw(sql), nil); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// splitStatements cuts schema at its semicolons: the schema has none inside a statement.
func splitStatements(script string) []string {
	var out []string
	for _, s := range bytes.Split([]byte(script), []byte(";")) {
		if s = bytes.TrimSpace(s); len(s) > 0 {
			out = append(out, string(s))
		}
	}
	return out
}
