package turso

import (
	"errors"
	"strings"

	tursogo "turso.tech/database/tursogo"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

type dialect struct{}

func (dialect) Name() string { return "turso" }

func (dialect) Placeholder(int) string { return "?" }

// Classify goes by the driver's sentinel first and only then by the message: the driver has no result
// codes, so its fixed text is the only thing that tells a unique violation from a foreign key one.
func (dialect) Classify(err error) (fault.Code, string) {
	switch {
	case errors.Is(err, tursogo.ErrTursoConstraint):
		message := err.Error()
		switch {
		case strings.Contains(message, uniquePrefix):
			return database.ErrUniqueViolation, uniqueKey(message)
		case strings.Contains(message, "FOREIGN KEY constraint failed"):
			return database.ErrForeignKeyViolation, ""
		}
	case errors.Is(err, tursogo.ErrTursoBusy):
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

const uniquePrefix = "UNIQUE constraint failed: "

// uniqueKey is the first "table.column" of "UNIQUE constraint failed: users.email", of Turso's composite
// form "members.(org_id, user_id)", or of a list "t.a, t.b". An index on an expression is reported as
// "handles.lower (name)": its column is no identifier, so no key then.
func uniqueKey(message string) string {
	_, key, ok := strings.Cut(message, uniquePrefix)
	if !ok {
		return ""
	}
	table, rest, ok := strings.Cut(key, ".")
	if !ok {
		return ""
	}
	var column string
	if inner, isList := strings.CutPrefix(rest, "("); isList {
		end := strings.IndexAny(inner, ",)")
		if end < 0 {
			return ""
		}
		column = inner[:end]
	} else {
		column, _, _ = strings.Cut(rest, ", ")
	}
	if !isIdentifier(table) || !isIdentifier(column) {
		return ""
	}
	return table + "." + column
}

// isIdentifier reports whether s is a plain SQL identifier, [A-Za-z_][A-Za-z0-9_]*.
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_', 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z':
		case i > 0 && '0' <= r && r <= '9':
		default:
			return false
		}
	}
	return true
}
