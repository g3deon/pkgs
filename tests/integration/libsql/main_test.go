//go:build integration

package libsql_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// Test codes are package variables: fault.Define panics on a repeated number, so defining one in a
// test body would break -count=2.
var errTest = fault.Define(30471, fault.Internal, "Test failure")

const envURL = "LIBSQL_TEST_URL"

// callTimeout bounds every call the harness makes, so a hung server fails a run instead of stalling it.
const callTimeout = 30 * time.Second

// tables is what the tests run on, in the shape the other engines' tests use.
const tables = `
CREATE TABLE orgs (id INTEGER PRIMARY KEY);
CREATE TABLE users (id INTEGER PRIMARY KEY, org_id INTEGER NOT NULL REFERENCES orgs (id), email TEXT NOT NULL UNIQUE, version INTEGER NOT NULL);
CREATE TABLE members (org_id INTEGER NOT NULL, user_id INTEGER NOT NULL, role TEXT NOT NULL);
CREATE UNIQUE INDEX members_org_id_key ON members (org_id, user_id);
CREATE TABLE handles (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE UNIQUE INDEX handles_lower_name ON handles (lower(name));
CREATE TABLE notes (id INTEGER PRIMARY KEY, n INTEGER NOT NULL CHECK (n > 0));
CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL);
`

var (
	orgs = qb.NewTable(&qb.TableMetadata{Name: "orgs", Columns: []string{"id"}, PrimaryKey: []string{"id"}})

	users = qb.NewTable(&qb.TableMetadata{
		Name:       "users",
		Columns:    []string{"id", "org_id", "email", "version"},
		PrimaryKey: []string{"id"},
	})

	members = qb.NewTable(&qb.TableMetadata{Name: "members", Columns: []string{"org_id", "user_id", "role"}})
	handles = qb.NewTable(&qb.TableMetadata{Name: "handles", Columns: []string{"id", "name"}, PrimaryKey: []string{"id"}})
	notes   = qb.NewTable(&qb.TableMetadata{Name: "notes", Columns: []string{"id", "n"}, PrimaryKey: []string{"id"}})
)

// serverURL is the sqld to test against, or skips the test when none is set (`just integration-libsql`
// starts one). The tests share one database, so none runs in parallel: each starts by emptying it.
func serverURL(t testing.TB) string {
	t.Helper()
	u := os.Getenv(envURL)
	if u == "" {
		t.Skip(envURL + " is not set: run `just integration-libsql`, or set it to the URL of an sqld")
	}
	return u
}

// openTemp opens the engine on an empty database, with a JSON logger on the returned buffer, and closes
// it when the test ends.
func openTemp(t *testing.T) (*database.DB, *bytes.Buffer) {
	t.Helper()
	url := serverURL(t)
	logs := &bytes.Buffer{}
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	db, err := libsql.Open(ctx, libsql.Config{URL: url}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	empty(t, db)
	logs.Reset()
	return db, logs
}

// openSchema is openTemp with the tables created.
func openSchema(t *testing.T) *database.DB {
	t.Helper()
	db, _ := openTemp(t)
	mustExec(t, db, tables)
	return db
}

// empty drops every table, view and trigger. A table another one references cannot go first, so the
// drops are repeated until one pass drops nothing.
func empty(t *testing.T, db *database.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	for {
		rows, err := db.Query(ctx, qb.Raw("SELECT type, name FROM sqlite_schema WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%'"), nil)
		if err != nil {
			t.Fatalf("listing the schema: %v", err)
		}
		var drops []string
		for rows.Next() {
			var kind, name string
			if err := rows.Scan(&kind, &name); err != nil {
				t.Fatalf("reading the schema: %v", err)
			}
			drops = append(drops, "DROP "+strings.ToUpper(kind)+` "`+name+`"`)
		}
		if err := rows.Close(); err != nil {
			t.Fatalf("reading the schema: %v", err)
		}
		if len(drops) == 0 {
			return
		}
		dropped := 0
		for _, drop := range drops {
			if _, err := db.Exec(ctx, qb.Raw(drop), nil); err == nil {
				dropped++
			}
		}
		if dropped == 0 {
			t.Fatalf("cannot empty the database, still: %v", drops)
		}
	}
}

// mustExec runs sql on db, for the test's own goroutine only (it may call t.Fatalf).
func mustExec(t *testing.T, db *database.DB, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := db.Exec(ctx, qb.Raw(sql), nil); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func count(t *testing.T, db *database.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(context.Background(), qb.Raw("SELECT count(*) FROM "+table), nil).Scan(&n); err != nil {
		t.Fatalf("counting %s: %v", table, err)
	}
	return n
}

func migration(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

// discard is a logger for tests that do not read the log.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// logLine is what a service's logger writes for an error.
func logLine(err error) string {
	var b bytes.Buffer
	slog.New(slog.NewJSONHandler(&b, nil)).Error("x", "error", err)
	return b.String()
}

// TestMain leaves the sqld empty before and after the run. Most tests empty it as they start, but the
// blind tests keep what they find (they snapshot the tables and drop only their own), so a database a
// previous run left behind (a schema_migrations with a version of another test) would fail them.
func TestMain(m *testing.M) {
	if os.Getenv(envURL) == "" {
		// Not a skip, as PostgreSQL's module: a silent skip would make a green run mean nothing.
		// `just integration` leaves this module out when the variable is unset.
		fmt.Fprintln(os.Stderr, envURL+" is not set: run just integration-libsql")
		os.Exit(1)
	}
	emptyServer()
	code := m.Run()
	emptyServer()
	os.Exit(code)
}

func emptyServer() {
	raw := os.Getenv(envURL)
	if raw == "" {
		return
	}
	// It drops every table, so it runs only on a server on this machine: a LIBSQL_TEST_URL pointed by
	// mistake at a real database must make the run fail, never empty that database.
	u, err := url.Parse(raw)
	if err != nil || !isLoopback(u.Hostname()) {
		fmt.Fprintf(os.Stderr, "%s must name a server on 127.0.0.1, ::1 or localhost; not emptying it\n", envURL)
		os.Exit(2)
	}
	db, err := sql.Open("libsql", raw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emptying the test server: %v\n", err)
		os.Exit(2)
	}
	defer db.Close()
	blindDropWhere(db, func(string) bool { return false })
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
