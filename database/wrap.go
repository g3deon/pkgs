package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"

	"go.g3deon.com/pkgs/fault"
)

// Wrap turns an error from this package or from the engine into a fault, nil into nil. args are
// fault pairs: "op" and the IDs the repository knows.
//
// The code is the first that fits: the one err already holds (so a domain fault or ErrConflict keeps
// its code and gains the pairs); ErrNotFound for sql.ErrNoRows; ErrTimeout and ErrCanceled for the
// context's errors; ErrUnavailable for a lost connection; what the engine's dialect makes of it;
// ErrQuery for anything else. The driver's text stays as the cause, for the log: no code's message
// says anything about the schema, and the edge never sends a cause.
func (db *DB) Wrap(err error, args ...any) error {
	if err == nil {
		return nil
	}
	if code := fault.CodeOf(err); fault.Is(err, code) {
		return fault.Wrap(err, code, args...)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fault.Wrap(err, ErrNotFound, args...)
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, ErrTimeout, args...)
	case errors.Is(err, context.Canceled):
		return fault.Wrap(err, ErrCanceled, args...)
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, sql.ErrConnDone):
		return fault.Wrap(err, ErrUnavailable, args...)
	}
	code, key := db.dialect.Classify(err)
	switch {
	case code == (fault.Code{}):
		return fault.Wrap(err, ErrQuery, args...)
	case key != "":
		err = &keyedError{cause: err, key: key}
	}
	return fault.Wrap(err, code, args...)
}

// keyedError remembers the key an engine said was violated. The key rides here and not in the fault's
// pairs or metadata because pairs cannot be read back and metadata reaches the client.
type keyedError struct {
	cause error
	key   string
}

func (e *keyedError) Error() string { return e.cause.Error() }

func (e *keyedError) Unwrap() error { return e.cause }

// IsUniqueViolation reports whether err came from [DB.Wrap] as ErrUniqueViolation and the violated
// key is key: "table.column", and for a unique index on several columns its first column.
func IsUniqueViolation(err error, key string) bool {
	if !fault.Is(err, ErrUniqueViolation) {
		return false
	}
	var k *keyedError
	return errors.As(err, &k) && k.key == key
}
