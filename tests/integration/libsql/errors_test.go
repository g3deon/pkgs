//go:build integration

package libsql_test

import (
	"context"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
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
	// The driver's text carries the statement: neither the error nor its log line may.
	if line := logLine(err); strings.Contains(line, "INSERT") || strings.Contains(line, "a@x.com") {
		t.Errorf("the log line holds the statement or a value: %q", line)
	}
}

func TestUniqueViolation_PrimaryKey_Key(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")

	_, err := db.Exec(context.Background(), orgs.Insert(), qb.M{"id": 1})

	if got := db.Wrap(err); !database.IsUniqueViolation(got, "orgs.id") {
		t.Errorf("IsUniqueViolation(%v, orgs.id) = false", got)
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
	if database.IsUniqueViolation(err, "members.user_id") {
		t.Errorf("IsUniqueViolation(%v, members.user_id) = true", err)
	}
}

func TestUniqueViolation_ExpressionIndex_NoKey(t *testing.T) {
	db := openSchema(t)
	insert := func(id int, name string) error {
		_, err := db.Exec(context.Background(), handles.Insert(), qb.M{"id": id, "name": name})
		return db.Wrap(err)
	}
	if err := insert(1, "Ana"); err != nil {
		t.Fatal(err)
	}

	err := insert(2, "ANA")

	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Fatalf("err = %v, want ErrUniqueViolation", err)
	}
	if database.IsUniqueViolation(err, "handles.name") {
		t.Errorf("IsUniqueViolation(%v, handles.name) = true, want no key for an expression", err)
	}
}

func TestForeignKeyViolation_Insert_Child(t *testing.T) {
	db := openSchema(t)

	err := insertUser(db, 1, 99, "a@x.com")

	if !fault.Is(err, database.ErrForeignKeyViolation) {
		t.Errorf("err = %v, want ErrForeignKeyViolation", err)
	}
	if !fault.Is(err, fault.FailedPrecondition) {
		t.Errorf("err = %v, want kind FailedPrecondition", err)
	}
}

func TestForeignKeyViolation_DeleteReferencedParent(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO orgs (id) VALUES (1)")
	if err := insertUser(db, 1, 1, "a@x.com"); err != nil {
		t.Fatal(err)
	}

	_, err := db.Exec(context.Background(), qb.Raw("DELETE FROM orgs WHERE id = 1"), nil)

	if got := db.Wrap(err); !fault.Is(got, database.ErrForeignKeyViolation) {
		t.Errorf("Wrap(%v) = %v, want ErrForeignKeyViolation", err, got)
	}
}

// SQLite's engine maps neither NOT NULL nor CHECK, so a repository sees ErrQuery on both and here too.
func TestConstraints_NotNullAndCheck_AreQueryErrors(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	_, notNull := db.Exec(ctx, qb.Raw("INSERT INTO handles (id) VALUES (1)"), nil)
	_, check := db.Exec(ctx, notes.Insert(), qb.M{"id": 1, "n": 0})

	for name, err := range map[string]error{"NOT NULL": notNull, "CHECK": check} {
		if got := db.Wrap(err); !fault.Is(got, database.ErrQuery) {
			t.Errorf("Wrap(%s violation %v) = %v, want ErrQuery", name, err, got)
		}
	}
}
