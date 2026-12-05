//go:build integration

package libsql_test

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const (
	envIdle        = "LIBSQL_TEST_IDLE"
	envCloudURL    = "LIBSQL_CLOUD_TEST_URL"
	envCloudToken  = "LIBSQL_CLOUD_TEST_TOKEN"
	idleTable      = "pkgs_test_idle"
	idleTableSetup = "CREATE TABLE " + idleTable + " (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)"
)

// target is one server the slow tests run against: the sqld of LIBSQL_TEST_URL and, when its two
// variables are set, a Turso Cloud database. Cloud's address and token never appear in a test name,
// a log line or a failure message.
type target struct {
	name  string
	cfg   libsql.Config
	cloud bool
}

// cloudConfig is the Cloud database the founder made for these tests (empty, synthetic data, destroyed
// afterwards), or ok=false when its variables are not set. The URL may be written libsql://, as Turso
// prints it; the engine takes https.
func cloudConfig() (cfg libsql.Config, ok bool) {
	raw, token := os.Getenv(envCloudURL), os.Getenv(envCloudToken)
	if raw == "" || token == "" {
		return libsql.Config{}, false
	}
	if rest, found := strings.CutPrefix(raw, "libsql://"); found {
		raw = "https://" + rest
	}
	return libsql.Config{URL: raw, AuthToken: token}, true
}

func targets(t *testing.T) []target {
	t.Helper()
	var list []target
	if u := os.Getenv(envURL); u != "" {
		list = append(list, target{name: "sqld", cfg: libsql.Config{URL: u}})
	}
	if cfg, ok := cloudConfig(); ok {
		list = append(list, target{name: "cloud", cfg: cfg, cloud: true})
	}
	if len(list) == 0 {
		t.Skip(envURL + " and " + envCloudURL + " are not set")
	}
	return list
}

// openOn opens the engine on a target and closes it when the test ends. It does not empty the
// database: Cloud's is shared with nothing, but the tests there touch only tables of their own.
func openOn(t *testing.T, tg target) *database.DB {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	db, err := libsql.Open(ctx, tg.cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open(%s) error = %v", tg.name, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// dropTable removes a test table; it runs from t.Cleanup, so a failed run leaves nothing on Cloud.
func dropTable(t *testing.T, db *database.DB, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := db.Exec(ctx, qb.Raw("DROP TABLE IF EXISTS "+name), nil); err != nil {
		t.Errorf("dropping %s: %v", name, err)
	}
}

// A pooled connection that sits idle outlives its stream on the server: sqld forgets a stream after 10
// seconds without a request (libsql-server's hrana/http/stream.rs, EXPIRATION), Cloud after a time of its
// own. database/sql then hands the same connection to the next caller, and that call must work, not fail
// with "the request failed". The test is slow, so it runs only when LIBSQL_TEST_IDLE is set to how long
// to wait ("70s"), against sqld and, with its variables, against Cloud.
func TestIdleConnection_UsedAgainAfterTheServerForgotItsStream(t *testing.T) {
	raw := os.Getenv(envIdle)
	if raw == "" {
		t.Skip(envIdle + " is not set: set it to a duration longer than the server's stream expiry, e.g. 70s")
	}
	idle, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("%s = %q: %v", envIdle, raw, err)
	}
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			t.Parallel()
			db := openOn(t, tg)
			ctx := context.Background()
			dropTable(t, db, idleTable)
			if _, err := db.Exec(ctx, qb.Raw(idleTableSetup), nil); err != nil {
				t.Fatalf("creating the table: %v", err)
			}
			t.Cleanup(func() { dropTable(t, db, idleTable) })
			if _, err := db.Exec(ctx, qb.Raw("INSERT INTO "+idleTable+" (id, n) VALUES (1, 1)"), nil); err != nil {
				t.Fatalf("first insert: %v", err)
			}

			time.Sleep(idle)

			// Each of these takes the one pooled connection, so each is the "used again" call. A
			// statement outside a transaction is retried by nobody: the first one must pass.
			if err := db.Ping(ctx); err != nil {
				t.Errorf("Ping() after %s idle: %v", idle, err)
			}
			var n int
			if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM "+idleTable), nil).Scan(&n); err != nil || n != 1 {
				t.Errorf("read after %s idle = %d, %v, want 1", idle, n, err)
			}
			if _, err := db.Exec(ctx, qb.Raw("INSERT INTO "+idleTable+" (id, n) VALUES (2, 2)"), nil); err != nil {
				t.Errorf("write after %s idle: %v", idle, err)
			}
			time.Sleep(idle)
			err := db.InTx(ctx, func(ctx context.Context) error {
				_, err := db.Exec(ctx, qb.Raw("INSERT INTO "+idleTable+" (id, n) VALUES (3, 3)"), nil)
				return err
			})
			if err != nil {
				t.Errorf("transaction after %s idle: %v", idle, err)
			}
		})
	}
}

// A transaction left idle past the server's expiry (about 10 seconds) is rolled back by it: the next
// statement fails with what the server says (sqld: a 400 with no body; Cloud: its own message, then a
// stream that is gone), and the caller must get ErrTimeout, the code that says to run it again.
func TestInTx_IdleBetweenStatements_ErrTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 12 seconds by design")
	}
	for _, tg := range targets(t) {
		t.Run(tg.name, func(t *testing.T) {
			t.Parallel()
			db := openOn(t, tg)
			ctx := context.Background()
			dropTable(t, db, idleTable)
			if _, err := db.Exec(ctx, qb.Raw(idleTableSetup), nil); err != nil {
				t.Fatalf("creating the table: %v", err)
			}
			t.Cleanup(func() { dropTable(t, db, idleTable) })

			err := db.InTx(ctx, func(ctx context.Context) error {
				if _, err := db.Exec(ctx, qb.Raw("INSERT INTO "+idleTable+" (id, n) VALUES (1, 1)"), nil); err != nil {
					return db.Wrap(err)
				}
				time.Sleep(12 * time.Second)
				_, err := db.Exec(ctx, qb.Raw("INSERT INTO "+idleTable+" (id, n) VALUES (2, 2)"), nil)
				return db.Wrap(err)
			})

			if !fault.Is(err, database.ErrTimeout) {
				t.Errorf("statement after 12 s idle in a transaction: error = %v, want ErrTimeout", err)
			}
			var n int
			if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM "+idleTable), nil).Scan(&n); err != nil || n != 0 {
				t.Errorf("rows after the ended transaction = %d, %v, want 0", n, err)
			}
		})
	}
}
