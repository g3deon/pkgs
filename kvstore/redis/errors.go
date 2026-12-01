package redis

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"

	"github.com/valkey-io/valkey-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

// replyCodes are the error codes a server's reply may start with, the only words the driver ever
// puts in a fault's reply pair; the value says whether the code means the server cannot serve now or
// will not let this client in, which a program should treat like a lost connection (ErrUnavailable).
// Every other code is ErrCommand. The list is closed on purpose: after the code a reply is free text
// that may repeat the command's arguments, a key with them, and the client strips the code ERR itself,
// so the first word of such a reply is text, not a code. A reply that does not start with one of these
// is reported as ERR.
var replyCodes = map[string]bool{
	// A command that is wrong, refused or not allowed.
	"ERR": false, "WRONGTYPE": false, "NOPERM": false, "NOSCRIPT": false, "EXECABORT": false,
	"BUSYKEY": false, "MISCONF": false, "NOREPLICAS": false, "NOTBUSY": false, "UNBLOCKED": false,
	"UNKILLABLE": false, "NOGROUP": false, "BUSYGROUP": false, "NOPROTO": false, "CROSSSLOT": false,
	"MOVED": false, "ASK": false,
	// A server that cannot serve now, or does not let this client in.
	"OOM": true, "LOADING": true, "BUSY": true, "MASTERDOWN": true, "READONLY": true, "TRYAGAIN": true,
	"CLUSTERDOWN": true, "NOAUTH": true, "WRONGPASS": true,
}

// classify turns what the client returned into a fault of module 910, trying the design's rules in
// order. extra pairs (the host, at Open) follow op. None of the faults holds a key, a value or the
// URL: a server's error text is reduced to a code from replyCodes and never kept as a cause, because
// some errors repeat the command's arguments, and a key with them.
func classify(ctx context.Context, op string, closed bool, err error, extra ...any) error {
	pairs := append([]any{"op", op}, extra...)

	if cerr := ctx.Err(); cerr != nil {
		return ctxFault(cerr, op)
	}
	// The client turns its connection deadline into context.DeadlineExceeded itself, which can
	// arrive an instant before the context's own timer has fired: the call still ran out of time.
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return ctxFault(err, op)
	}
	if closed {
		return fault.New(kvstore.ErrClosed, pairs...)
	}
	if verr, ok := valkey.IsValkeyErr(err); ok {
		return classifyReply(op, verr.Error(), pairs)
	}
	if isNetwork(err) {
		// A network error's text names the address and never the password.
		return fault.Wrap(err, kvstore.ErrUnavailable, pairs...)
	}
	// Neither a deadline nor a network error (those are above), only a reply the client could not
	// parse: its text is the client's, and is not known to be free of arguments.
	return fault.New(kvstore.ErrUnavailable, pairs...)
}

func classifyReply(op, msg string, pairs []any) error {
	if op == "increment" {
		switch {
		case strings.Contains(msg, "value is not an integer"):
			return fault.New(kvstore.ErrNotCounter, "op", op, "reason", "Not an integer")
		case strings.Contains(msg, "would overflow"):
			return fault.New(kvstore.ErrNotCounter, "op", op, "reason", "Overflow")
		}
	}
	// The client has stripped "ERR " from msg, so a first word that is not a known code is the start
	// of an ERR reply's text.
	reply, _, _ := strings.Cut(msg, " ")
	unavailable, known := replyCodes[reply]
	if !known {
		reply = "ERR"
	}
	pairs = append(pairs, "reply", reply)
	if unavailable {
		return fault.New(kvstore.ErrUnavailable, pairs...)
	}
	return fault.New(kvstore.ErrCommand, pairs...)
}

// ctxFault is the fault for a context that has ended, wrapping the context's error.
func ctxFault(err error, op string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fault.Wrap(err, kvstore.ErrTimeout, "op", op)
	}
	return fault.Wrap(err, kvstore.ErrCanceled, "op", op)
}

func isNetwork(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		// The client's own text for a connection that is closing or that it could not make; it is
		// constant.
		errors.Is(err, valkey.ErrClosing)
}
