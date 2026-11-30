//go:build integration

package postgres_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// Test codes are package variables: fault.Define panics on a repeated number, so defining one in a
// test body would break -count=2.
var errTest = fault.Define(30461, fault.Internal, "Test failure")

// callTimeout bounds every call the harness makes, so a hung server fails a run instead of stalling it.
const callTimeout = 30 * time.Second

var (
	// baseURL is a superuser URL: the tests create schemas and roles.
	baseURL string
	// admin is the connection the harness creates and drops schemas and roles with.
	admin *database.DB
	// exampleURL is the schema the example runs in; TestMain creates and drops it.
	exampleURL string

	schemaCount atomic.Int64
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

// run is TestMain's body, so the deferred cleanup happens before os.Exit.
func run(m *testing.M) int {
	baseURL = os.Getenv("POSTGRES_TEST_URL")
	if baseURL == "" {
		// Not a skip: a silent skip would make a green run mean nothing.
		fmt.Fprintln(os.Stderr, "POSTGRES_TEST_URL is not set: run `just integration-postgres`, or set it to a PostgreSQL superuser URL")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()

	var err error
	admin, err = postgres.Open(ctx, postgres.Config{URL: baseURL, Pool: 4}, discard())
	if err != nil {
		fmt.Fprintf(os.Stderr, "open the admin connection: %v\n", err)
		return 1
	}
	defer admin.Close()

	example := fmt.Sprintf("pkgs_example_%d", os.Getpid())
	if _, err := admin.Exec(ctx, qb.Raw("CREATE SCHEMA "+example), nil); err != nil {
		fmt.Fprintf(os.Stderr, "create the example schema: %v\n", err)
		return 1
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		if _, err := admin.Exec(ctx, qb.Raw("DROP SCHEMA "+example+" CASCADE"), nil); err != nil {
			fmt.Fprintf(os.Stderr, "drop the example schema: %v\n", err)
		}
	}()
	exampleURL = urlFor(example, nil)

	return m.Run()
}

// tables is what the tests run on, in the shape the SQLite tests use, with PostgreSQL's types. events
// declares TIMESTAMPTZ, which keeps the zone's instant (see the package doc).
const tables = `
CREATE TABLE orgs (id BIGINT PRIMARY KEY, name TEXT);
CREATE TABLE users (id BIGINT PRIMARY KEY, org_id BIGINT NOT NULL REFERENCES orgs (id), email TEXT NOT NULL UNIQUE, version BIGINT NOT NULL);
CREATE TABLE members (org_id BIGINT NOT NULL, user_id BIGINT NOT NULL, role TEXT NOT NULL);
CREATE UNIQUE INDEX members_org_id_key ON members (org_id, user_id);
CREATE TABLE tokens (id BIGINT PRIMARY KEY, user_id BIGINT NOT NULL, used_at TEXT);
CREATE UNIQUE INDEX tokens_user_id_key ON tokens (user_id) WHERE used_at IS NULL;
CREATE TABLE profiles (id BIGINT PRIMARY KEY, email TEXT NOT NULL);
CREATE UNIQUE INDEX profiles_email_key ON profiles (lower(email));
CREATE TABLE events (id BIGINT PRIMARY KEY, at TIMESTAMPTZ NOT NULL);
CREATE TABLE counter (id BIGINT PRIMARY KEY, n BIGINT NOT NULL);
`

// A statement refuses a missing argument, so an insert passes every column of its table (nil for NULL).
var (
	orgs = qb.NewTable(&qb.TableMetadata{Name: "orgs", Columns: []string{"id", "name"}, PrimaryKey: []string{"id"}})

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

	profiles = qb.NewTable(&qb.TableMetadata{Name: "profiles", Columns: []string{"id", "email"}, PrimaryKey: []string{"id"}})

	events = qb.NewTable(&qb.TableMetadata{Name: "events", Columns: []string{"id", "at"}, PrimaryKey: []string{"id"}})

	counter = qb.NewTable(&qb.TableMetadata{Name: "counter", Columns: []string{"id", "n"}, PrimaryKey: []string{"id"}})
)

// urlFor is baseURL with search_path set to schema, then edit (nil allowed) applied to change the user
// or the host. The query is merged: baseURL already carries sslmode.
func urlFor(schema string, edit func(u *url.URL)) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		panic(fmt.Sprintf("POSTGRES_TEST_URL is not a URL: %v", err))
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	if edit != nil {
		edit(u)
	}
	return u.String()
}

// newSchema creates a schema no other test uses and drops it when the test ends. Its cleanup uses a
// fresh context: t.Context() is already canceled when cleanups run.
func newSchema(t *testing.T) string {
	t.Helper()
	schema := fmt.Sprintf("pkgs_t_%d_%d", os.Getpid(), schemaCount.Add(1))
	mustExec(t, admin, "CREATE SCHEMA "+schema)
	t.Cleanup(func() { cleanupExec(t, "DROP SCHEMA "+schema+" CASCADE") })
	return schema
}

// cleanupExec runs sql on admin from a cleanup, which reports a failure without ending the cleanups
// after it.
func cleanupExec(t *testing.T, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := admin.Exec(ctx, qb.Raw(sql), nil); err != nil {
		t.Errorf("cleanup %q: %v", sql, err)
	}
}

// openTemp opens a database whose search_path is a schema of its own, with a JSON logger on the
// returned buffer, and closes it when the test ends.
func openTemp(t *testing.T, pool int) (db *database.DB, logs *bytes.Buffer, schema string) {
	t.Helper()
	schema = newSchema(t)
	logs = &bytes.Buffer{}
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	db, err := postgres.Open(ctx, postgres.Config{URL: urlFor(schema, nil), Pool: pool}, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return db, logs, schema
}

// openURL opens the database url names and closes it when the test ends.
func openURL(t *testing.T, url string, pool int) *database.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	db, err := postgres.Open(ctx, postgres.Config{URL: url, Pool: pool}, discard())
	if err != nil {
		t.Fatalf("Open(%q) error = %v", url, err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return db
}

// openSchema is openTemp with the tables created, and the schema's name.
func openSchema(t *testing.T) (*database.DB, string) {
	t.Helper()
	db, _, schema := openTemp(t, 10)
	mustExec(t, db, tables)
	return db, schema
}

// mustExec runs sql on db, for the test's own goroutine only (it may call t.Fatalf), cleanups included.
func mustExec(t *testing.T, db *database.DB, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := db.Exec(ctx, qb.Raw(sql), nil); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

// discard is a logger for tests that do not read the log.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// logLine is what a service's logger writes for an error.
func logLine(err error) string {
	var b bytes.Buffer
	slog.New(slog.NewJSONHandler(&b, nil)).Error("x", "error", err)
	return b.String()
}
