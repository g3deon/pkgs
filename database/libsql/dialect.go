package libsql

import (
	"errors"
	"strings"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

type dialect struct{}

func (dialect) Name() string { return "libsql" }

func (dialect) Placeholder(int) string { return "?" }

// Classify goes by the server's fixed phrases: the driver gives no result code, only the text SQLite
// wrote after "SQLite error: ". What SQLite's engine does not map (NOT NULL, CHECK, a trigger's RAISE)
// is not mapped here either, so a repository sees the same codes on every SQLite-family engine.
func (dialect) Classify(err error) (fault.Code, string) {
	var re *remoteError
	if !errors.As(err, &re) {
		// What the driver said bare (a program with its own *sql.DB of the driver, wrapping its errors):
		// read it as the connector would have, so both give one code.
		re, _ = sanitize(err).(*remoteError)
	}
	if re != nil && re.code != (fault.Code{}) {
		return re.code, ""
	}
	message := err.Error()
	if re != nil {
		message = re.text
	}
	// Whatever precedes the marker is the driver's wording (and, in the WebSocket form, the statement).
	i := strings.LastIndex(message, sqliteMarker)
	if i < 0 {
		return fault.Code{}, ""
	}
	phrase := strings.TrimSpace(message[i+len(sqliteMarker):])
	switch {
	case strings.HasPrefix(phrase, uniquePrefix):
		return database.ErrUniqueViolation, uniqueKey(phrase)
	case strings.HasPrefix(phrase, "FOREIGN KEY constraint failed"):
		return database.ErrForeignKeyViolation, ""
	// SQLITE_BUSY and SQLITE_LOCKED: the database is held by someone else for now, as the SQLite engine reads them.
	case strings.HasPrefix(phrase, "database is locked"),
		strings.HasPrefix(phrase, "database is busy"),
		strings.HasPrefix(phrase, "database table is locked"):
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

const uniquePrefix = "UNIQUE constraint failed: "

// uniqueKey is the first "table.column" of "UNIQUE constraint failed: members.org_id, members.user_id".
// An index on an expression is reported by its name, with no column: no key then.
func uniqueKey(phrase string) string {
	columns, _ := strings.CutPrefix(phrase, uniquePrefix)
	first, _, _ := strings.Cut(columns, ", ")
	if !strings.Contains(first, ".") {
		return ""
	}
	return first
}
