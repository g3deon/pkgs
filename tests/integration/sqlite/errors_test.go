//go:build integration

package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/sqlite"
	"go.g3deon.com/pkgs/fault"
)

func insertUser(db *database.DB, id, orgID int, email string) error {
	_, err := db.Exec(context.Background(), users.Insert(), qb.M{"id": id, "org_id": orgID, "email": email, "version": 1})
	return db.Wrap(err)
}

func TestNotFound_MissingRow(t *testing.T) {
	db := openSchema(t)

	var id, orgID, version int
	var email string
	err := db.QueryRow(context.Background(), users.Get(), qb.M{"id": 9}).Scan(&id, &orgID, &email, &version)

	if got := db.Wrap(err); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("Wrap(%v) = %v, want ErrNotFound", err, got)
	}
}

func TestUniqueViolation_Column_Key(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(db, 1, 1, "a@x.com"); err != nil {
		t.Fatal(err)
	}

	err := insertUser(db, 2, 1, "a@x.com")

	if !database.IsUniqueViolation(err, "users.email") {
		t.Errorf("IsUniqueViolation(%v, users.email) = false", err)
	}
	if database.IsUniqueViolation(err, "users.id") {
		t.Errorf("IsUniqueViolation(%v, users.id) = true", err)
	}
	if !fault.Is(err, fault.AlreadyExists) {
		t.Errorf("err = %v, want kind AlreadyExists", err)
	}
}

func TestUniqueViolation_PrimaryKey_Key(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(db, 1, 1, "a@x.com"); err != nil {
		t.Fatal(err)
	}

	err := insertUser(db, 1, 1, "b@x.com")

	if !database.IsUniqueViolation(err, "users.id") {
		t.Errorf("IsUniqueViolation(%v, users.id) = false", err)
	}
}

func TestUniqueViolation_CompositeIndex_KeyIsFirstColumn(t *testing.T) {
	db := openSchema(t)
	insert := func() error {
		_, err := db.Exec(context.Background(), members.Insert(), qb.M{"org_id": 1, "user_id": 2, "role": "admin"})
		return db.Wrap(err)
	}
	if err := insert(); err != nil {
		t.Fatal(err)
	}

	err := insert()

	if !database.IsUniqueViolation(err, "members.org_id") {
		t.Errorf("IsUniqueViolation(%v, members.org_id) = false", err)
	}
}

func TestUniqueViolation_PartialIndex_Classified(t *testing.T) {
	db := openSchema(t)
	insert := func(id int, usedAt any) error {
		_, err := db.Exec(context.Background(), tokens.Insert(), qb.M{"id": id, "user_id": 5, "used_at": usedAt})
		return db.Wrap(err)
	}
	if err := insert(1, nil); err != nil {
		t.Fatal(err)
	}

	err := insert(2, nil)

	if !database.IsUniqueViolation(err, "tokens.user_id") {
		t.Errorf("IsUniqueViolation(%v, tokens.user_id) = false", err)
	}
	// A used token is outside the partial index: the user may have many.
	if err := insert(3, "2026-11-29"); err != nil {
		t.Errorf("insert of a used token error = %v, want nil", err)
	}
}

func TestForeignKeyViolation_MissingParent(t *testing.T) {
	db := openSchema(t)

	err := insertUser(db, 1, 999, "a@x.com")

	if !fault.Is(err, database.ErrForeignKeyViolation) {
		t.Errorf("err = %v, want ErrForeignKeyViolation", err)
	}
	if !fault.Is(err, fault.FailedPrecondition) {
		t.Errorf("err = %v, want kind FailedPrecondition", err)
	}
}

func TestUpdateVersioned_Stale_Conflict(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(db, 1, 1, "a@x.com"); err != nil {
		t.Fatal(err)
	}
	update := qb.M{"id": 1, "org_id": 1, "email": "b@x.com", "version": 1}

	if err := db.UpdateVersioned(ctx, users.UpdateVersioned("version"), update); err != nil {
		t.Fatalf("first UpdateVersioned() error = %v, want nil", err)
	}
	err := db.UpdateVersioned(ctx, users.UpdateVersioned("version"), update)

	if !fault.Is(err, database.ErrConflict) {
		t.Errorf("second UpdateVersioned() error = %v, want ErrConflict", err)
	}
	var version int
	if err := db.QueryRow(ctx, qb.Raw("SELECT version FROM users WHERE id = 1"), nil).Scan(&version); err != nil || version != 2 {
		t.Errorf("version = %d, %v, want 2", version, err)
	}
}

func TestExpiredContext_Timeout(t *testing.T) {
	db := openSchema(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	_, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1})

	if got := db.Wrap(err); !fault.Is(got, database.ErrTimeout) {
		t.Errorf("Wrap(%v) = %v, want ErrTimeout", err, got)
	}
}

func TestTime_RoundTrip_Equal(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()
	want := time.Date(2026, 11, 29, 9, 5, 7, 123456000, time.FixedZone("x", -4*3600))

	if _, err := db.Exec(ctx, events.Insert(), qb.M{"id": 1, "at": want}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	var got time.Time
	if err := db.QueryRow(ctx, events.Get(), qb.M{"id": 1}).Scan(new(int), &got); err != nil {
		t.Fatalf("read: %v", err)
	}

	if !got.Equal(want) {
		t.Errorf("read back %v, want %v", got, want)
	}
}

// Another process holding the write lock, for longer than the busy timeout, is SQLITE_BUSY: the
// database is unavailable for now, not broken.
func TestBusy_WriteLockHeldElsewhere_Unavailable(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := sqlite.Open(ctx, sqlite.Config{Path: path}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { db.Close() })
	mustExec(t, db, "CREATE TABLE t (id INTEGER PRIMARY KEY)")
	// The engine's busy timeout is fixed at 5 seconds, too long for a test: shorten it on the one
	// connection the pool holds idle, which the insert below takes again.
	mustExec(t, db, "PRAGMA busy_timeout = 50")

	holder, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	conn, err := holder.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatalf("BEGIN IMMEDIATE: %v", err)
	}

	_, err = db.Exec(ctx, qb.Raw("INSERT INTO t (id) VALUES (1)"), nil)

	if got := db.Wrap(err); !fault.Is(got, database.ErrUnavailable) {
		t.Errorf("Wrap(%v) = %v, want ErrUnavailable", err, got)
	}
}
