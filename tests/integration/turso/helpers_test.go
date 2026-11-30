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
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/turso"
	"go.g3deon.com/pkgs/fault"
)

// Test codes are package variables: fault.Define panics on a repeated number, so defining one in a
// test body would break -count=2.
var errTest = fault.Define(30461, fault.Internal, "Test failure")

// schema is what the error tests run on; events declares its time column TIMESTAMP, as the engine's
// documentation asks of a time column.
const schema = `
CREATE TABLE orgs (id INTEGER PRIMARY KEY);
CREATE TABLE users (id INTEGER PRIMARY KEY, org_id INTEGER NOT NULL REFERENCES orgs (id), email TEXT NOT NULL UNIQUE, version INTEGER NOT NULL);
CREATE TABLE members (org_id INTEGER NOT NULL, user_id INTEGER NOT NULL, role TEXT NOT NULL);
CREATE UNIQUE INDEX members_org_id_key ON members (org_id, user_id);
CREATE TABLE tokens (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, used_at TEXT);
CREATE UNIQUE INDEX tokens_user_id_key ON tokens (user_id) WHERE used_at IS NULL;
CREATE TABLE events (id INTEGER PRIMARY KEY, at TIMESTAMP NOT NULL);
CREATE TABLE memberships (org_id INTEGER NOT NULL, user_id INTEGER NOT NULL, PRIMARY KEY (org_id, user_id));
CREATE TABLE handles (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE UNIQUE INDEX handles_lower_name ON handles (lower(name));
CREATE TABLE notes (id INTEGER PRIMARY KEY, n INTEGER NOT NULL CHECK (n > 0));
CREATE TABLE invites (id INTEGER PRIMARY KEY, org_id INTEGER REFERENCES orgs (id) DEFERRABLE INITIALLY DEFERRED);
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

// Roles a child process of this test binary can run. The library behind the driver loads once per
// process and a file is locked per process, so two behaviors can only be tested from another process.
const (
	roleEnv = "TURSO_TEST_ROLE"
	pathEnv = "TURSO_TEST_PATH"

	roleOpenHeld      = "open-held"
	roleOpenNoLibrary = "open-no-library"
)

func TestMain(m *testing.M) {
	if role := os.Getenv(roleEnv); role != "" {
		os.Exit(runRole(role, os.Getenv(pathEnv)))
	}
	os.Exit(m.Run())
}

// runRole returns the child's exit code: 0 is the behavior under test, anything else is not.
func runRole(role, path string) (code int) {
	ctx := context.Background()
	switch role {
	case roleOpenHeld:
		db, err := turso.Open(ctx, turso.Config{Path: path}, discard())
		switch {
		case err == nil:
			_ = db.Close()
			return 1
		case fault.Is(err, database.ErrOpen):
			return 0
		default:
			fmt.Fprintf(os.Stderr, "Open() error = %v, want ErrOpen\n", err)
			return 3
		}
	case roleOpenNoLibrary:
		// The loader panics the first time and dereferences nil the second: both must be errors.
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "Open() panicked: %v\n", r)
				code = 2
			}
		}()
		for attempt := 1; attempt <= 2; attempt++ {
			db, err := turso.Open(ctx, turso.Config{Path: path}, discard())
			if err == nil {
				_ = db.Close()
			}
			if !fault.Is(err, database.ErrOpen) {
				fmt.Fprintf(os.Stderr, "Open() attempt %d: error = %v, want ErrOpen\n", attempt, err)
				return 1
			}
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "unknown role %q\n", role)
	return 1
}

// runChild runs this test binary as a child process in role, with env added to its environment, and
// returns its exit code and output.
func runChild(t *testing.T, role, path string, env ...string) (exitCode int, output string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), append([]string{roleEnv + "=" + role, pathEnv + "=" + path}, env...)...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, string(out)
	case errors.As(err, &exit):
		return exit.ExitCode(), string(out)
	default:
		t.Fatalf("running the child: %v", err)
		return 0, ""
	}
}

// openTemp opens a fresh database file, with a JSON logger on the returned buffer, and closes it when
// the test ends.
func openTemp(t *testing.T) (*database.DB, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	db, err := turso.Open(context.Background(), turso.Config{Path: filepath.Join(t.TempDir(), "test.db")}, logger)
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
