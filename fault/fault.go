package fault

import (
	"fmt"
	"log/slog"
	"maps"
	"strings"
)

// badKey is the key log/slog gives to an argument that does not fit a key-value pair.
const badKey = "!BADKEY"

// reserved are the keys of a fault's own log group; a pair with one of them is kept under a "!"
// prefix, so the fault's number is never overwritten and the pair is not lost.
var reserved = map[string]bool{"code": true, "message": true, "metadata": true, "cause": true}

type pair struct {
	key   string
	value any
}

// faultError is the error New and Wrap return. It is never changed after it is made, so any
// goroutine may read it.
type faultError struct {
	code     Code
	pairs    []pair
	metadata Metadata
	cause    error
}

// New makes a fault with the code and the context in args, as key-value pairs like log/slog takes
// them. A Metadata among args is the fault's public metadata, not a pair.
func New(code Code, args ...any) error {
	return newFault(nil, code, args)
}

// Wrap makes a fault with the code that has err as its cause; Wrap(nil, ...) is nil, so it can wrap
// the result of a call without a check, and so is Wrap of a Fields with no entries. args are the same as New's.
func Wrap(err error, code Code, args ...any) error {
	if err == nil {
		return nil
	}
	if f, ok := err.(Fields); ok {
		if len(f) == 0 {
			// Validation collects into a Fields and wraps it without checking: nothing collected is no
			// failure, and a nil map inside an error interface would not be == nil.
			return nil
		}
		// A Fields is a map: keeping the caller's would let them change the fault afterwards.
		err = maps.Clone(f)
	}
	return newFault(err, code, args)
}

func newFault(cause error, code Code, args []any) *faultError {
	if code == (Code{}) {
		// A bug that builds a fault from a zero code must not make one without a kind.
		code = Internal
	}
	pairs, metadata := parseArgs(args)
	return &faultError{code: code, pairs: pairs, metadata: metadata, cause: cause}
}

// parseArgs reads args as log/slog does: a slog.Attr is a pair of its own, a string takes the next
// argument as its value, and an argument that is neither, or a string left without a value, is kept
// under !BADKEY. A key that is one of the fault's own log keys gets a "!" prefix. Metadata
// is taken out first, wherever it is, and merged into a new map so the caller's stays theirs.
func parseArgs(args []any) ([]pair, Metadata) {
	var pairs []pair
	var metadata Metadata
	rest := make([]any, 0, len(args))
	for _, arg := range args {
		if m, ok := arg.(Metadata); ok {
			if metadata == nil && len(m) > 0 {
				metadata = make(Metadata, len(m))
			}
			maps.Copy(metadata, m)
			continue
		}
		rest = append(rest, arg)
	}

	add := func(key string, value any) {
		if reserved[key] {
			key = "!" + key
		}
		pairs = append(pairs, pair{key, value})
	}

	for len(rest) > 0 {
		if attr, ok := rest[0].(slog.Attr); ok {
			add(attr.Key, attr.Value.Resolve().Any())
			rest = rest[1:]
			continue
		}
		key, ok := rest[0].(string)
		switch {
		case !ok:
			pairs = append(pairs, pair{badKey, rest[0]})
			rest = rest[1:]
		case len(rest) == 1:
			pairs = append(pairs, pair{badKey, key})
			rest = rest[1:]
		default:
			add(key, rest[1])
			rest = rest[2:]
		}
	}
	return pairs, metadata
}

// Error is "<number> <message>", then " <key>=<value>" per pair, then ": <cause>" when there is one.
// Metadata is left out: it is for the client, not for the text a developer reads.
func (e *faultError) Error() string {
	var b strings.Builder
	b.WriteString(e.code.String())
	for _, p := range e.pairs {
		fmt.Fprintf(&b, " %s=%v", p.key, p.value)
	}
	if e.cause != nil {
		b.WriteString(": ")
		b.WriteString(e.cause.Error())
	}
	return b.String()
}

func (e *faultError) Unwrap() error { return e.cause }
