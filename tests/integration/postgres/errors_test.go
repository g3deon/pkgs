//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// syncTimeout bounds every wait on another goroutine, well above the slowest step a test waits for
// (the server's one-second deadlock check).
const syncTimeout = 15 * time.Second

func insertUser(t *testing.T, db *database.DB, id, orgID int, email string) error {
	t.Helper()
	_, err := db.Exec(t.Context(), users.Insert(), qb.M{"id": id, "org_id": orgID, "email": email, "version": 1})
	return db.Wrap(err)
}

// newRole creates a role that can log in with password, and drops it (and what it was granted) when
// the test ends. Cleanups run last to first, so a database opened as the role after this call is
// closed before the role goes.
func newRole(t *testing.T, name, password string) {
	t.Helper()
	mustExec(t, admin, "CREATE ROLE "+name+" LOGIN PASSWORD '"+password+"'")
	t.Cleanup(func() {
		cleanupExec(t, "DROP OWNED BY "+name)
		cleanupExec(t, "DROP ROLE "+name)
	})
}

func asRole(role, password string) func(u *url.URL) {
	return func(u *url.URL) { u.User = url.UserPassword(role, password) }
}

// await waits for signal. It ends the test when ctx ends or the goroutine under test ends first, with
// its error: a failing goroutine must not leave the test waiting for a signal that will not come.
func await(ctx context.Context, t *testing.T, signal <-chan struct{}, ended <-chan error) {
	t.Helper()
	select {
	case <-signal:
	case err := <-ended:
		t.Fatalf("the goroutine ended before it signalled: %v", err)
	case <-ctx.Done():
		t.Fatalf("no signal: %v", ctx.Err())
	}
}

// result is the error of the goroutine a test started, or ends the test when ctx does first.
func result(ctx context.Context, t *testing.T, ended <-chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
		t.Fatalf("the goroutine did not end: %v", ctx.Err())
		return nil
	}
}

func TestNotFound_MissingRow(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)

	var id, orgID, version int
	var email string
	err := db.QueryRow(t.Context(), users.Get(), qb.M{"id": 9}).Scan(&id, &orgID, &email, &version)

	if got := db.Wrap(err); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("Wrap(%v) = %v, want ErrNotFound", err, got)
	}
}

func TestUniqueViolation_Keys(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveSeed   string
		giveInsert string
		wantKey    string
	}{
		{
			name:       "column",
			giveSeed:   "INSERT INTO users VALUES (1, 1, 'a@x.com', 1)",
			giveInsert: "INSERT INTO users VALUES (2, 1, 'a@x.com', 1)",
			wantKey:    "users.email",
		},
		{
			name:       "primary key",
			giveSeed:   "INSERT INTO users VALUES (1, 1, 'a@x.com', 1)",
			giveInsert: "INSERT INTO users VALUES (1, 1, 'b@x.com', 1)",
			wantKey:    "users.id",
		},
		{
			name:       "composite, first column",
			giveSeed:   "INSERT INTO members VALUES (1, 2, 'r')",
			giveInsert: "INSERT INTO members VALUES (1, 2, 'r')",
			wantKey:    "members.org_id",
		},
		{
			name:       "partial index",
			giveSeed:   "INSERT INTO tokens VALUES (1, 5, NULL)",
			giveInsert: "INSERT INTO tokens VALUES (2, 5, NULL)",
			wantKey:    "tokens.user_id",
		},
		{
			name:       "expression, by name",
			giveSeed:   "INSERT INTO profiles VALUES (1, 'A@x.com')",
			giveInsert: "INSERT INTO profiles VALUES (2, 'a@x.com')",
			wantKey:    "profiles.email",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, _ := openSchema(t)
			mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
			mustExec(t, db, tt.giveSeed)

			_, err := db.Exec(t.Context(), qb.Raw(tt.giveInsert), nil)
			err = db.Wrap(err)

			if !fault.Is(err, fault.AlreadyExists) {
				t.Errorf("err = %v, want kind AlreadyExists", err)
			}
			if !database.IsUniqueViolation(err, tt.wantKey) {
				t.Errorf("IsUniqueViolation(%v, %q) = false", err, tt.wantKey)
			}
			if database.IsUniqueViolation(err, "orgs.id") {
				t.Errorf("IsUniqueViolation(%v, orgs.id) = true", err)
			}
		})
	}
}

func TestUniqueViolation_PartialIndex_RowOutsideInserts(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO tokens VALUES (1, 5, NULL)")

	_, err := db.Exec(t.Context(), qb.Raw("INSERT INTO tokens VALUES (3, 5, 'used')"), nil)

	if err != nil {
		t.Errorf("insert of a row outside the partial index = %v, want nil", err)
	}
}

func TestUniqueViolation_RoleWithoutSelect_KeyFromIndexName(t *testing.T) {
	t.Parallel()
	db, schema := openSchema(t)
	role := schema + "_w"
	newRole(t, role, "w")
	mustExec(t, db, "GRANT USAGE ON SCHEMA "+schema+" TO "+role)
	mustExec(t, db, "GRANT INSERT ON "+schema+".users TO "+role)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	mustExec(t, db, "INSERT INTO users VALUES (1, 1, 'a@x.com', 1)")
	roleDB := openURL(t, urlFor(schema, asRole(role, "w")), 2)
	tests := []struct {
		name      string
		giveID    int
		giveEmail string
		wantKey   string
	}{
		{name: "duplicate email, key from the index name", giveID: 2, giveEmail: "a@x.com", wantKey: "users.email"},
		// users_pkey follows no <table>_<column>_key name, and the server gives no Detail to this role.
		{name: "duplicate id, no key", giveID: 1, giveEmail: "b@x.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := insertUser(t, roleDB, tt.giveID, 1, tt.giveEmail)

			if !fault.Is(err, database.ErrUniqueViolation) {
				t.Fatalf("insert error = %v, want ErrUniqueViolation", err)
			}
			if tt.wantKey != "" && !database.IsUniqueViolation(err, tt.wantKey) {
				t.Errorf("IsUniqueViolation(%v, %q) = false", err, tt.wantKey)
			}
			if tt.wantKey == "" && database.IsUniqueViolation(err, "users.id") {
				t.Errorf("IsUniqueViolation(%v, users.id) = true", err)
			}
		})
	}
}

func TestUniqueViolation_RowValueNeverInErrorOrLog(t *testing.T) {
	t.Parallel()
	const secret = "leak-7f3a@example.com"
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(t, db, 1, 1, secret); err != nil {
		t.Fatal(err)
	}

	err := insertUser(t, db, 2, 1, secret)

	// Without this the absence checks below would pass on any error at all.
	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Fatalf("insert error = %v, want ErrUniqueViolation", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error %q contains the row's value", err)
	}
	if line := logLine(err); strings.Contains(line, secret) {
		t.Errorf("log line %q contains the row's value", line)
	}
}

func TestForeignKeyViolation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveSeeds []string
		giveSQL   string
	}{
		{
			name:      "missing parent",
			giveSeeds: []string{"INSERT INTO orgs (id) VALUES (1)"},
			giveSQL:   "INSERT INTO users VALUES (1, 9, 'a@x.com', 1)",
		},
		{
			name: "parent still referenced",
			giveSeeds: []string{
				"INSERT INTO orgs (id) VALUES (1)",
				"INSERT INTO users VALUES (1, 1, 'a@x.com', 1)",
			},
			giveSQL: "DELETE FROM orgs WHERE id = 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, _ := openSchema(t)
			for _, seed := range tt.giveSeeds {
				mustExec(t, db, seed)
			}

			_, err := db.Exec(t.Context(), qb.Raw(tt.giveSQL), nil)
			err = db.Wrap(err)

			if !fault.Is(err, database.ErrForeignKeyViolation) {
				t.Errorf("err = %v, want ErrForeignKeyViolation", err)
			}
			if !fault.Is(err, fault.FailedPrecondition) {
				t.Errorf("err = %v, want kind FailedPrecondition", err)
			}
		})
	}
}

func TestUpdateVersioned_Stale_Conflict(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(t, db, 1, 1, "a@x.com"); err != nil {
		t.Fatal(err)
	}
	args := qb.M{"id": 1, "org_id": 1, "email": "b@x.com", "version": 1}

	first := db.Wrap(db.UpdateVersioned(t.Context(), users.UpdateVersioned("version"), args))
	second := db.Wrap(db.UpdateVersioned(t.Context(), users.UpdateVersioned("version"), args))

	if first != nil {
		t.Errorf("UpdateVersioned at the version read = %v, want nil", first)
	}
	if !fault.Is(second, database.ErrConflict) {
		t.Errorf("UpdateVersioned at a stale version = %v, want ErrConflict", second)
	}
}

func TestSerializationFailure_Conflict(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO counter VALUES (1, 0)")
	ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
	defer cancel()
	read := make(chan struct{})
	proceed := make(chan struct{})
	ended := make(chan error, 1)
	update := qb.Raw("UPDATE counter SET n = n + 1 WHERE id = 1")
	go func() {
		ended <- db.InTx(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, qb.Raw("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ"), nil); err != nil {
				return db.Wrap(err)
			}
			var n int
			if err := db.QueryRow(ctx, qb.Raw("SELECT n FROM counter WHERE id = 1"), nil).Scan(&n); err != nil {
				return db.Wrap(err)
			}
			close(read)
			select {
			case <-proceed:
			case <-ctx.Done():
				return ctx.Err()
			}
			_, err := db.Exec(ctx, update, nil)
			return db.Wrap(err)
		})
	}()
	await(ctx, t, read, ended)
	// Outside any transaction: it commits a change to the row the transaction has already read.
	if _, err := db.Exec(ctx, update, nil); err != nil {
		t.Fatalf("update outside the transaction: %v", err)
	}
	close(proceed)

	err := result(ctx, t, ended)

	if !fault.Is(err, database.ErrConflict) {
		t.Errorf("InTx() error = %v, want ErrConflict", err)
	}
	if !fault.Is(err, fault.Aborted) {
		t.Errorf("InTx() error = %v, want kind Aborted", err)
	}
}

func TestDeadlock_Conflict(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO counter VALUES (1, 0)")
	mustExec(t, db, "INSERT INTO counter VALUES (2, 0)")
	ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
	defer cancel()
	// lockCrossing updates the row first, tells the other goroutine, and updates second once the other
	// has done the same: each then waits for the lock the other holds. InTx returns fn's error
	// unchanged, so fn wraps the engine's error itself.
	bump := qb.Raw("UPDATE counter SET n = n + 1 WHERE id = :id")
	lockCrossing := func(first, second int, mine, theirs chan struct{}) error {
		return db.InTx(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, bump, qb.M{"id": first}); err != nil {
				return db.Wrap(err)
			}
			close(mine)
			select {
			case <-theirs:
			case <-ctx.Done():
				return ctx.Err()
			}
			_, err := db.Exec(ctx, bump, qb.M{"id": second})
			return db.Wrap(err)
		})
	}
	a, b := make(chan struct{}), make(chan struct{})
	endedA, endedB := make(chan error, 1), make(chan error, 1)
	go func() { endedA <- lockCrossing(1, 2, a, b) }()
	go func() { endedB <- lockCrossing(2, 1, b, a) }()

	errA, errB := result(ctx, t, endedA), result(ctx, t, endedB)

	failed := errA
	if errA == nil {
		failed = errB
	}
	if (errA == nil) == (errB == nil) {
		t.Fatalf("InTx() errors = %v and %v, want exactly one to fail", errA, errB)
	}
	if !fault.Is(failed, database.ErrConflict) {
		t.Errorf("the failed InTx() error = %v, want ErrConflict", failed)
	}
}

func TestLockNotAvailable_Unavailable(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO counter VALUES (1, 0)")
	ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
	defer cancel()
	locked := make(chan struct{})
	release := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- db.InTx(ctx, func(ctx context.Context) error {
			var n int
			if err := db.QueryRow(ctx, qb.Raw("SELECT n FROM counter WHERE id = 1 FOR UPDATE"), nil).Scan(&n); err != nil {
				return db.Wrap(err)
			}
			close(locked)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	await(ctx, t, locked, ended)

	_, err := db.Exec(ctx, qb.Raw("SELECT n FROM counter WHERE id = 1 FOR UPDATE NOWAIT"), nil)
	err = db.Wrap(err)

	if !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("NOWAIT on a locked row = %v, want ErrUnavailable", err)
	}
	close(release)
	if err := result(ctx, t, ended); err != nil {
		t.Errorf("the transaction holding the lock: InTx() error = %v", err)
	}
}

func TestStatementTimeout_Timeout(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)

	err := db.InTx(t.Context(), func(ctx context.Context) error {
		if _, err := db.Exec(ctx, qb.Raw("SET LOCAL statement_timeout = 50"), nil); err != nil {
			return db.Wrap(err)
		}
		_, err := db.Exec(ctx, qb.Raw("SELECT pg_sleep(1)"), nil)
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("InTx() error = %v, want ErrTimeout", err)
	}
}

func TestContextEnds_MidStatement(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveCtx  func(parent context.Context) (context.Context, context.CancelFunc)
		wantCode fault.Code
	}{
		{
			name: "deadline",
			giveCtx: func(parent context.Context) (context.Context, context.CancelFunc) {
				return context.WithTimeout(parent, 100*time.Millisecond)
			},
			wantCode: database.ErrTimeout,
		},
		{
			name: "cancel",
			giveCtx: func(parent context.Context) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(parent)
				time.AfterFunc(100*time.Millisecond, cancel)
				return ctx, cancel
			},
			wantCode: database.ErrCanceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, _, _ := openTemp(t, 10)
			ctx, cancel := tt.giveCtx(t.Context())
			defer cancel()

			_, err := db.Exec(ctx, qb.Raw("SELECT pg_sleep(2)"), nil)
			err = db.Wrap(err)

			if !fault.Is(err, tt.wantCode) {
				t.Errorf("Exec() error = %v, want %v", err, tt.wantCode)
			}
			if err := db.Ping(t.Context()); err != nil {
				t.Errorf("Ping() after the context ended = %v, want nil", err)
			}
		})
	}
}

func TestTerminatedBackend_Unavailable_ThenRecovers(t *testing.T) {
	t.Parallel()
	// One connection, held by the transaction, so database/sql cannot swap the dead one for a new one.
	db, _, _ := openTemp(t, 1)
	var got error

	_ = db.InTx(t.Context(), func(ctx context.Context) error {
		var pid int
		if err := db.QueryRow(ctx, qb.Raw("SELECT pg_backend_pid()"), nil).Scan(&pid); err != nil {
			return db.Wrap(err)
		}
		// The 5000 makes the call wait until the backend is gone.
		if _, err := admin.Exec(ctx, qb.Raw("SELECT pg_terminate_backend(:pid, 5000)"), qb.M{"pid": pid}); err != nil {
			return admin.Wrap(err)
		}
		_, err := db.Exec(ctx, qb.Raw("SELECT 1"), nil)
		got = db.Wrap(err)
		// The commit of a transaction whose connection died fails too; that is not under test, and what
		// InTx returns here is not an error a repository swallowed.
		return nil
	})

	if !fault.Is(got, database.ErrUnavailable) {
		t.Errorf("a call on the terminated connection = %v, want ErrUnavailable", got)
	}
	if _, err := db.Exec(t.Context(), qb.Raw("SELECT 1"), nil); err != nil {
		t.Errorf("a call after the pool dropped the connection = %v, want nil", err)
	}
}

func TestConnectionDropped_MidStatement_Unavailable(t *testing.T) {
	t.Parallel()
	p := newProxy(t, hostPort(t))
	db := openURL(t, urlFor(newSchema(t), func(u *url.URL) { u.Host = p.Addr() }), 1)
	ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
	defer cancel()
	ended := make(chan error, 1)
	go func() {
		_, err := db.Exec(ctx, qb.Raw("SELECT pg_sleep(2)"), nil)
		ended <- err
	}()
	// The statement is on the server by now; a longer sleep inside it keeps it there while the proxy cuts.
	time.Sleep(200 * time.Millisecond)
	p.DropAll()

	err := db.Wrap(result(ctx, t, ended))

	if !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("Exec() on a dropped connection = %v, want ErrUnavailable", err)
	}
	if _, err := db.Exec(ctx, qb.Raw("SELECT 1"), nil); err != nil {
		t.Errorf("Exec() after the drop = %v, want nil (a new connection)", err)
	}
}

func TestServerUnreachable_Unavailable(t *testing.T) {
	t.Parallel()
	p := newProxy(t, hostPort(t))
	db := openURL(t, urlFor(newSchema(t), func(u *url.URL) { u.Host = p.Addr() }), 1)
	p.Close()
	p.DropAll()

	// The first call may meet the dead connection; the second has to dial, and fail.
	for i := range 2 {
		_, err := db.Exec(t.Context(), qb.Raw("SELECT 1"), nil)
		if err = db.Wrap(err); !fault.Is(err, database.ErrUnavailable) {
			t.Errorf("call %d with the server unreachable = %v, want ErrUnavailable", i+1, err)
		}
	}
}

func TestLoginRefusedAfterOpen_Unavailable(t *testing.T) {
	t.Parallel()
	schema := newSchema(t)
	role := schema + "_f"
	newRole(t, role, "f")
	db := openURL(t, urlFor(schema, asRole(role, "f")), 1)
	var pid int
	if err := db.QueryRow(t.Context(), qb.Raw("SELECT pg_backend_pid()"), nil).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	mustExec(t, admin, "ALTER ROLE "+role+" NOLOGIN")
	if _, err := admin.Exec(t.Context(), qb.Raw("SELECT pg_terminate_backend(:pid, 5000)"), qb.M{"pid": pid}); err != nil {
		t.Fatal(err)
	}

	// A refused login is a connect error wrapping SQLSTATE 28000, which must not be read as a query
	// error. The first call meets the dead connection and the later ones dial.
	var err error
	for i := range 3 {
		_, err = db.Exec(t.Context(), qb.Raw("SELECT 1"), nil)
		if err = db.Wrap(err); !fault.Is(err, database.ErrUnavailable) {
			t.Fatalf("call %d with the login refused = %v, want ErrUnavailable", i+1, err)
		}
	}
	if !strings.Contains(err.Error(), "SQLSTATE 28000") {
		t.Errorf("the last error = %q, want the server's SQLSTATE 28000", err)
	}
}

func TestTime_TimestamptzRoundTrip_Equal(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	t0 := time.Date(2026, 11, 30, 10, 20, 30, 123456000, time.FixedZone("UTC-5", -5*3600))
	if _, err := db.Exec(t.Context(), events.Insert(), qb.M{"id": 1, "at": t0}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	var got time.Time
	err := db.QueryRow(t.Context(), qb.Raw("SELECT at FROM events WHERE id = 1"), nil).Scan(&got)

	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if !got.Equal(t0) {
		t.Errorf("at = %v, want %v", got, t0)
	}
}

// hostPort is the server's "host:port" in baseURL.
func hostPort(t *testing.T) string {
	t.Helper()
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}
