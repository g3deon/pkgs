//go:build integration

package libsql_test

import (
	"bytes"
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// These tests run on a real Turso Cloud database, the one the founder made for them: empty, synthetic
// data, destroyed afterwards. They skip without LIBSQL_CLOUD_TEST_URL and LIBSQL_CLOUD_TEST_TOKEN, and
// they touch only tables whose names start with pkgs_test_ (each test drops its own when it ends), so
// they never empty the database the way the sqld tests do. Neither value is ever written to a log, a
// failure message or a file.

func cloudTarget(t *testing.T) target {
	t.Helper()
	cfg, ok := cloudConfig()
	if !ok {
		t.Skip(envCloudURL + " and " + envCloudToken + " are not set")
	}
	return target{name: "cloud", cfg: cfg, cloud: true}
}

func TestCloud_Open_ForeignKeysAreOnWithoutTheEngineSettingThem(t *testing.T) {
	tg := cloudTarget(t)
	// Open refuses a server whose PRAGMA foreign_keys is not 1 and sets nothing itself, so a database
	// that opens is one that starts every connection with the setting on.
	db := openOn(t, tg)
	const connections = 4
	var read, finished sync.WaitGroup
	release := make(chan struct{})
	results := make(chan int, connections)
	for range connections {
		read.Add(1)
		finished.Add(1)
		go func() {
			defer finished.Done()
			// A transaction holds its connection, so these are different streams.
			err := db.InTx(context.Background(), func(ctx context.Context) error {
				var on int
				if err := db.QueryRow(ctx, qb.Raw("PRAGMA foreign_keys"), nil).Scan(&on); err != nil {
					return err
				}
				results <- on
				read.Done()
				<-release
				return nil
			})
			if err != nil {
				t.Errorf("InTx() error = %v", err)
				read.Done()
			}
		}()
	}
	read.Wait()
	close(release)
	finished.Wait()
	close(results)
	n := 0
	for on := range results {
		n++
		if on != 1 {
			t.Errorf("PRAGMA foreign_keys = %d on a Cloud stream, want 1", on)
		}
	}
	if n != connections {
		t.Errorf("read the setting on %d streams, want %d", n, connections)
	}
}

func TestCloud_Constraints_ClassifiedFromCloudsOwnWords(t *testing.T) {
	db := openOn(t, cloudTarget(t))
	ctx := context.Background()
	for _, name := range []string{"pkgs_test_child", "pkgs_test_parent"} {
		dropTable(t, db, name)
	}
	t.Cleanup(func() {
		dropTable(t, db, "pkgs_test_child")
		dropTable(t, db, "pkgs_test_parent")
	})
	for _, ddl := range []string{
		"CREATE TABLE pkgs_test_parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE pkgs_test_child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES pkgs_test_parent (id), email TEXT NOT NULL UNIQUE)",
		"INSERT INTO pkgs_test_parent (id) VALUES (1)",
		"INSERT INTO pkgs_test_child (id, parent_id, email) VALUES (1, 1, 'a@x.invalid')",
	} {
		if _, err := db.Exec(ctx, qb.Raw(ddl), nil); err != nil {
			t.Fatalf("exec %q: %v", ddl, err)
		}
	}

	_, dup := db.Exec(ctx, qb.Raw("INSERT INTO pkgs_test_child (id, parent_id, email) VALUES (2, 1, 'a@x.invalid')"), nil)
	_, orphan := db.Exec(ctx, qb.Raw("INSERT INTO pkgs_test_child (id, parent_id, email) VALUES (3, 99, 'b@x.invalid')"), nil)

	if got := db.Wrap(dup); !database.IsUniqueViolation(got, "pkgs_test_child.email") {
		t.Errorf("duplicate: Wrap(%v) = %v, want a unique violation on pkgs_test_child.email", dup, got)
	}
	if got := db.Wrap(orphan); !fault.Is(got, database.ErrForeignKeyViolation) {
		t.Errorf("orphan: Wrap(%v) = %v, want ErrForeignKeyViolation", orphan, got)
	}
	for _, err := range []error{dup, orphan} {
		if line := logLine(db.Wrap(err)); strings.Contains(line, "INSERT") || strings.Contains(line, "x.invalid") {
			t.Errorf("a log line holds the statement or a value: %q", line)
		}
	}
}

func TestCloud_InTx_CommitsRollsBackAndEndsQuietly(t *testing.T) {
	tg := cloudTarget(t)
	logs := &bytes.Buffer{}
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	db, err := libsql.Open(ctx, tg.cfg, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	dropTable(t, db, "pkgs_test_tx")
	t.Cleanup(func() { dropTable(t, db, "pkgs_test_tx") })
	if _, err := db.Exec(ctx, qb.Raw("CREATE TABLE pkgs_test_tx (id INTEGER PRIMARY KEY)"), nil); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	insert := func(ctx context.Context, id int) error {
		_, err := db.Exec(ctx, qb.Raw("INSERT INTO pkgs_test_tx (id) VALUES ("+strconv.Itoa(id)+")"), nil)
		return err
	}

	committed := db.InTx(ctx, func(ctx context.Context) error { return insert(ctx, 1) })
	// The second insert breaks the primary key: Cloud may end the transaction itself, and the rollback
	// that follows must not be logged as a failure.
	failed := db.InTx(ctx, func(ctx context.Context) error {
		if err := insert(ctx, 2); err != nil {
			return err
		}
		return insert(ctx, 1)
	})

	if committed != nil {
		t.Errorf("InTx(commit) error = %v", committed)
	}
	if failed == nil {
		t.Error("InTx(duplicate) error = nil, want the violation")
	}
	var n int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM pkgs_test_tx"), nil).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows after a commit and a rollback = %d, %v, want 1", n, err)
	}
	if strings.Contains(logs.String(), "rollback.failed") {
		t.Errorf("Cloud's rollback was logged as a failure: %s", logs.String())
	}
}

func TestCloud_WrongToken_ErrOpenAndNoSecretInTheError(t *testing.T) {
	tg := cloudTarget(t)
	cfg := tg.cfg
	cfg.AuthToken = "not-the-token"

	db, err := libsql.Open(t.Context(), cfg, slog.New(slog.DiscardHandler))

	if db != nil || !fault.Is(err, database.ErrOpen) {
		t.Fatalf("Open() = %v, %v, want ErrOpen and no database", db, err)
	}
	line := logLine(err)
	for _, secret := range []string{tg.cfg.AuthToken, tg.cfg.URL, cfg.AuthToken} {
		if strings.Contains(line, secret) {
			t.Errorf("the error's log line holds a secret")
		}
	}
}

// Cloud closes a stream when a statement ends outside a transaction, which the driver reports as a bad
// connection on the connection's next use; Ping must still answer, every time.
func TestCloud_Ping_AnswersEveryTime(t *testing.T) {
	db := openOn(t, cloudTarget(t))

	for i := range 4 {
		if err := db.Ping(context.Background()); err != nil {
			t.Fatalf("Ping() number %d error = %v", i+1, err)
		}
	}
}
