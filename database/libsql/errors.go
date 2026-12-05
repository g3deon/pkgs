package libsql

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net"
	"regexp"
	"strings"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// remoteError is what an error of the driver becomes at the connector's edge. The driver's own text
// is not fit for a log: it carries the statement (the WebSocket form is "unable to execute <sql>: ...",
// a parse error quotes the SQL), the URL of a failed request, and a proxy's whole page. So nothing of it
// is kept but the SQLite message the server reported, which is the engine's own words ("UNIQUE
// constraint failed: users.email") and never a row's value, or a fixed text.
type remoteError struct {
	text string
	// code is set for what the server's answer says by itself, with no SQLite message: that the database
	// cannot be reached or does not accept this program now (not a mistake of the statement), or that
	// the server ended the transaction. The zero Code leaves it to the dialect to read the text.
	code fault.Code
}

func (e *remoteError) Error() string { return e.text }

// idleRolledBack is Turso Cloud's own account of a transaction it ended because no request came for
// about 10 seconds (observed 2026-12-04, not from the SQLite message set).
const idleRolledBack = "interactive transaction was rolled back because the stream was idle for too long"

// sqliteMarker precedes the server's message in every form the driver gives it. The last one counts: the
// statement's text comes before the message, never after.
const sqliteMarker = "SQLite error: "

// httpStatus is how the driver words an answer that is not 200: "error code 503: <body>".
var httpStatus = regexp.MustCompile(`^error code (\d{3}): `)

// sanitize returns what the connector may hand to database/sql in place of err. The context's errors
// and driver.ErrBadConn come back as themselves, because database/sql and database.Wrap read them.
func sanitize(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, driver.ErrBadConn):
		return driver.ErrBadConn
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return &remoteError{text: "libsql: the server cannot be reached", code: database.ErrUnavailable}
	}
	// An answer that did not arrive whole (the body ends early) or is not the server's (a proxy's page, a
	// captive portal, on a 200): the database could not be reached, and the statement is not at fault.
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntax) || errors.As(err, &shape) {
		return &remoteError{text: "libsql: the server's answer is not whole", code: database.ErrUnavailable}
	}
	// The innermost error is the server's own message; the layers around it are the driver's wording and
	// hold the statement.
	root := err
	for next := errors.Unwrap(root); next != nil; next = errors.Unwrap(root) {
		root = next
	}
	message := root.Error()
	// Cloud ends a transaction left idle by saying so in SQLite's voice, and answers the next statement
	// with a stream that is gone. Neither is a mistake of the statement: the transaction is over.
	if strings.Contains(message, idleRolledBack) {
		return &remoteError{text: sqliteMarker + idleRolledBack, code: database.ErrTimeout}
	}
	if strings.Contains(message, "stream not found") {
		return &remoteError{text: "libsql: the transaction expired on the server", code: database.ErrTimeout}
	}
	if i := strings.LastIndex(message, sqliteMarker); i >= 0 {
		return &remoteError{text: strings.TrimSpace(message[i:])}
	}
	if m := httpStatus.FindStringSubmatch(message); m != nil {
		// sqld forgets a stream idle for 10 seconds and answers the next request on it with a 400 that has no
		// body; every other 400 it sends says what is wrong with the request.
		if m[1] == "400" && strings.TrimSpace(message[len(m[0]):]) == "" {
			return &remoteError{text: "libsql: the transaction expired on the server", code: database.ErrTimeout}
		}
		return &remoteError{text: "libsql: the server answered HTTP " + m[1], code: statusCode(m[1])}
	}
	// sqld ends a transaction that stays open longer than its limit (5 seconds in the pinned version, and
	// it says so with this text alone) and rolls it back; Turso Cloud limits transactions too.
	if strings.HasPrefix(message, "Transaction timed out") {
		return &remoteError{text: "libsql: the transaction timed out on the server", code: database.ErrTimeout}
	}
	// The parser's message quotes the statement after a backtick: its position is kept, its text is not.
	if i := strings.Index(message, "SQL string could not be parsed"); i >= 0 {
		text, _, _ := strings.Cut(message[i:], "`")
		return &remoteError{text: strings.TrimSpace(text)}
	}
	return &remoteError{text: "libsql: the request failed"}
}

// statusCode is ErrUnavailable for an HTTP status that means the server cannot serve this program now: a
// refused or expired token (the program's configuration, as PostgreSQL's refused login), a rate limit, or
// any server failure; the zero Code for the rest.
func statusCode(status string) fault.Code {
	switch status {
	case "401", "403", "429":
		return database.ErrUnavailable
	}
	if strings.HasPrefix(status, "5") {
		return database.ErrUnavailable
	}
	return fault.Code{}
}
