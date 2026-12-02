package messaging

import (
	"errors"
	"log/slog"

	"go.g3deon.com/pkgs/fault"
)

// permanentError is the wrapper Permanent makes. Its text is the wrapped error's, so a log line reads
// the same with or without the mark.
type permanentError struct{ err error }

func (p permanentError) Error() string { return p.err.Error() }
func (p permanentError) Unwrap() error { return p.err }

// LogValue keeps a log line the same with or without the mark: a fault logs its code and pairs as
// fields, any other error as its text.
func (p permanentError) LogValue() slog.Value {
	if v, ok := p.err.(slog.LogValuer); ok {
		return v.LogValue()
	}
	return slog.StringValue(p.err.Error())
}

// Permanent marks err as one no retry can fix: the message goes straight to the dead-letter queue. It
// unwraps to err, so fault.Is, fault.CodeOf and errors.Is see through it; Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err: err}
}

// isPermanent reports whether a failure skips the retries: it was marked with Permanent anywhere in
// its chain, or its outermost fault is an InvalidArgument, the caller's mistake, which sending the
// same message again cannot change. Only the outermost fault counts, so a use case that wraps a
// validation error in a retryable code of its own has asked for a retry.
func isPermanent(err error) bool {
	var p permanentError
	return errors.As(err, &p) || fault.CodeOf(err).Kind() == fault.InvalidArgument
}
