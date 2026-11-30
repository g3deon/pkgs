//go:build integration

package turso_test

import (
	"context"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

var (
	memberships = qb.NewTable(&qb.TableMetadata{Name: "memberships", Columns: []string{"org_id", "user_id"}})
	handles     = qb.NewTable(&qb.TableMetadata{Name: "handles", Columns: []string{"id", "name"}, PrimaryKey: []string{"id"}})
	notes       = qb.NewTable(&qb.TableMetadata{Name: "notes", Columns: []string{"id", "n"}, PrimaryKey: []string{"id"}})
	invites     = qb.NewTable(&qb.TableMetadata{Name: "invites", Columns: []string{"id", "org_id"}, PrimaryKey: []string{"id"}})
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

// Turso names a composite key "members.(org_id, user_id)", where SQLite lists the columns.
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

func TestUniqueViolation_CompositePrimaryKey_KeyIsFirstColumn(t *testing.T) {
	db := openSchema(t)
	insert := func() error {
		_, err := db.Exec(context.Background(), memberships.Insert(), qb.M{"org_id": 1, "user_id": 2})
		return db.Wrap(err)
	}
	if err := insert(); err != nil {
		t.Fatal(err)
	}

	err := insert()

	if !database.IsUniqueViolation(err, "memberships.org_id") {
		t.Errorf("IsUniqueViolation(%v, memberships.org_id) = false", err)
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

// An index on an expression is reported by Turso as "handles.lower (name)": a violation, with no key
// that a caller could name.
func TestUniqueViolation_ExpressionIndex_NoKey(t *testing.T) {
	db := openSchema(t)
	insert := func(id int, name string) error {
		_, err := db.Exec(context.Background(), handles.Insert(), qb.M{"id": id, "name": name})
		return db.Wrap(err)
	}
	if err := insert(1, "Ana"); err != nil {
		t.Fatal(err)
	}

	err := insert(2, "ana")

	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Fatalf("err = %v, want ErrUniqueViolation", err)
	}
	for _, key := range []string{"handles.name", "handles.lower", "handles.lower (name)"} {
		if database.IsUniqueViolation(err, key) {
			t.Errorf("IsUniqueViolation(%v, %q) = true, want false", err, key)
		}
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

// A deferred key is checked at COMMIT, which leaves the driver's transaction open: the engine rolls it
// back and the commit's error still reaches the caller as a violation.
func TestForeignKeyViolation_Deferred_AtCommit(t *testing.T) {
	db := openSchema(t)

	err := db.InTx(context.Background(), func(ctx context.Context) error {
		_, err := db.Exec(ctx, invites.Insert(), qb.M{"id": 1, "org_id": 99})
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrForeignKeyViolation) {
		t.Errorf("InTx() error = %v, want ErrForeignKeyViolation", err)
	}
}

func TestOtherConstraints_Query(t *testing.T) {
	tests := []struct {
		name string
		stmt *qb.Statement
		args qb.M
	}{
		{"not null", users.Insert(), qb.M{"id": 1, "org_id": 1, "email": nil, "version": 1}},
		{"check", notes.Insert(), qb.M{"id": 1, "n": -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openSchema(t)
			mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")

			_, err := db.Exec(context.Background(), tt.stmt, tt.args)

			if got := db.Wrap(err); !fault.Is(got, database.ErrQuery) {
				t.Errorf("Wrap(%v) = %v, want ErrQuery", err, got)
			}
		})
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

func TestCanceledContext_Canceled(t *testing.T) {
	db := openSchema(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1})

	if got := db.Wrap(err); !fault.Is(got, database.ErrCanceled) {
		t.Errorf("Wrap(%v) = %v, want ErrCanceled", err, got)
	}
}

func TestTime_RoundTrip_Equal(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()
	want := time.Date(2026, 11, 30, 9, 5, 7, 123456000, time.FixedZone("x", -4*3600))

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

func TestAtomic_SecondWriteFails_FirstRolledBack(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	err := db.Atomic(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1}); err != nil {
			return db.Wrap(err)
		}
		_, err := db.Exec(ctx, users.Insert(), qb.M{"id": 1, "org_id": 999, "email": "a@x.com", "version": 1})
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrForeignKeyViolation) {
		t.Errorf("Atomic() error = %v, want ErrForeignKeyViolation", err)
	}
	var n int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM orgs WHERE id = 1"), nil).Scan(&n); err != nil || n != 0 {
		t.Errorf("orgs with id 1 = %d, %v, want 0 (rolled back)", n, err)
	}
}
