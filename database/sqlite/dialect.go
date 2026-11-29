package sqlite

import (
	"errors"
	"strings"

	"github.com/mattn/go-sqlite3"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

type dialect struct{}

func (dialect) Name() string { return "sqlite" }

func (dialect) Placeholder(int) string { return "?" }

// Classify goes by the driver's result codes, never by the message alone: the message is read only for
// the key of a unique violation, which no code carries.
func (dialect) Classify(err error) (fault.Code, string) {
	var e sqlite3.Error
	if !errors.As(err, &e) {
		return fault.Code{}, ""
	}
	switch e.ExtendedCode {
	case sqlite3.ErrConstraintUnique, sqlite3.ErrConstraintPrimaryKey:
		return database.ErrUniqueViolation, uniqueKey(e.Error())
	case sqlite3.ErrConstraintForeignKey:
		return database.ErrForeignKeyViolation, ""
	}
	// Any BUSY or LOCKED, whatever its extended code (SQLITE_BUSY_SNAPSHOT, SQLITE_LOCKED_SHAREDCACHE...):
	// the primary code says the database is held by someone else for now.
	switch e.Code {
	case sqlite3.ErrBusy, sqlite3.ErrLocked:
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

const uniquePrefix = "UNIQUE constraint failed: "

// uniqueKey is the first "table.column" of "UNIQUE constraint failed: members.org_id, members.user_id".
// An index on an expression is reported by its name, with no column: no key then.
func uniqueKey(message string) string {
	_, columns, ok := strings.Cut(message, uniquePrefix)
	if !ok {
		return ""
	}
	first, _, _ := strings.Cut(columns, ", ")
	if !strings.Contains(first, ".") {
		return ""
	}
	return first
}
