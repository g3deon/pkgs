package database_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

func TestWrap_Classifies(t *testing.T) {
	db, _, _ := newFakeDB(t)
	tests := []struct {
		name     string
		giveErr  error
		wantCode fault.Code
	}{
		{"no rows", sql.ErrNoRows, database.ErrNotFound},
		{"wrapped no rows", fmt.Errorf("x: %w", sql.ErrNoRows), database.ErrNotFound},
		{"deadline", context.DeadlineExceeded, database.ErrTimeout},
		{"canceled", context.Canceled, database.ErrCanceled},
		{"bad connection", driver.ErrBadConn, database.ErrUnavailable},
		{"connection done", sql.ErrConnDone, database.ErrUnavailable},
		{"unique", &engineError{kind: "unique", key: "users.email"}, database.ErrUniqueViolation},
		{"foreign key", &engineError{kind: "fk"}, database.ErrForeignKeyViolation},
		{"busy", &engineError{kind: "busy"}, database.ErrUnavailable},
		{"anything else", errors.New("near SELEC: syntax error"), database.ErrQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.CodeOf(db.Wrap(tt.giveErr, "op", "R.M")); got != tt.wantCode {
				t.Errorf("CodeOf(Wrap()) = %v, want %v", got, tt.wantCode)
			}
		})
	}
}

func TestWrap_Nil_Nil(t *testing.T) {
	db, _, _ := newFakeDB(t)

	if err := db.Wrap(nil, "op", "R.M"); err != nil {
		t.Errorf("Wrap(nil) = %v, want nil", err)
	}
}

func TestWrap_ExistingFault_KeepsCodeAddsPairs(t *testing.T) {
	db, _, _ := newFakeDB(t)

	w := db.Wrap(fault.New(errOrderNotFound), "op", "R.M")

	if got := fault.CodeOf(w); got != errOrderNotFound {
		t.Errorf("CodeOf(Wrap()) = %v, want %v", got, errOrderNotFound)
	}
	if !strings.Contains(w.Error(), "op=R.M") {
		t.Errorf("Wrap() = %q, want the op pair", w)
	}
}

func TestWrap_ExpectedCode_MessageHidesDriverText(t *testing.T) {
	db, _, _ := newFakeDB(t)

	w := db.Wrap(&engineError{kind: "unique", key: "users.email"})

	if got, want := fault.CodeOf(w).Message(), "Record already exists"; got != want {
		t.Errorf("Message() = %q, want %q", got, want)
	}
	if !strings.Contains(w.Error(), "UNIQUE constraint failed: users.email") {
		t.Errorf("Error() = %q, want the driver text as the cause", w)
	}
	if got := fault.MetadataOf(w); len(got) != 0 {
		t.Errorf("MetadataOf() = %v, want none: the driver text must not reach a client", got)
	}
}

func TestIsUniqueViolation(t *testing.T) {
	db, _, _ := newFakeDB(t)
	unique := &engineError{kind: "unique", key: "users.email"}
	tests := []struct {
		name    string
		giveErr error
		giveKey string
		want    bool
	}{
		{"wrapped, same key", db.Wrap(unique), "users.email", true},
		{"wrapped, another key", db.Wrap(unique), "users.handle", false},
		{"wrapped again by a caller", fmt.Errorf("repo: %w", db.Wrap(unique)), "users.email", true},
		{"wrapped again by Wrap", db.Wrap(db.Wrap(unique), "op", "R.M"), "users.email", true},
		{"another violation", db.Wrap(&engineError{kind: "fk"}), "", false},
		{"not wrapped", unique, "users.email", false},
		{"nil", nil, "users.email", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := database.IsUniqueViolation(tt.giveErr, tt.giveKey); got != tt.want {
				t.Errorf("IsUniqueViolation() = %t, want %t", got, tt.want)
			}
		})
	}
}
