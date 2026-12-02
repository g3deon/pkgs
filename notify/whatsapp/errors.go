package whatsapp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

const maxFbtraceID = 64

// metaCodes maps the error.code values of Meta's Cloud API error page to a fault. Meta says to
// handle an error by its code, not by the HTTP status, so a known code decides before the status
// does. Codes 200 to 299 (the permission range) are in unauthorized below.
var metaCodes = map[int]fault.Code{
	// The token is invalid or expired, or a permission is missing.
	0: notify.ErrUnauthorized, 190: notify.ErrUnauthorized,
	3: notify.ErrUnauthorized, 10: notify.ErrUnauthorized, 131005: notify.ErrUnauthorized,
	// App, account, throughput, spam-rate or per-recipient limits.
	4: notify.ErrRateLimited, 80007: notify.ErrRateLimited, 130429: notify.ErrRateLimited,
	131048: notify.ErrRateLimited, 131056: notify.ErrRateLimited,
	// Downtime or overload, an unknown failure to retry, a service or the server temporarily
	// unavailable, or the account in maintenance: Meta's page calls each of them temporary.
	2: notify.ErrUnavailable, 133004: notify.ErrUnavailable,
	131000: notify.ErrUnavailable, 131016: notify.ErrUnavailable, 131057: notify.ErrUnavailable,
	// The recipient is the sender, or cannot receive the message.
	131021: notify.ErrRecipientRefused, 131026: notify.ErrRecipientRefused,
}

// metaBody is the only part of Meta's error body that is read. message and error_data.details are
// never decoded: they can quote the phone number, the token or a parameter.
type metaBody struct {
	Error struct {
		Code      *int   `json:"code"`
		FbtraceID string `json:"fbtrace_id"`
	} `json:"error"`
}

// answerFault is the fault of an answer that was not a success: Meta's code when the body has a
// usable one, the HTTP status otherwise. body is nil when it could not be read or was over the
// bound, and a body that does not parse is the same as no body. The pairs are only numbers and an
// ID that passed fbtraceSafe.
func answerFault(status int, body []byte) error {
	var parsed metaBody
	if json.Unmarshal(body, &parsed) != nil {
		parsed = metaBody{} // a half-decoded body is not trusted
	}
	args := []any{"status", status}
	code := statusFault(status)
	if c := parsed.Error.Code; c != nil {
		args = append(args, "metaCode", *c)
		code = codeFault(*c)
	}
	if fbtraceSafe(parsed.Error.FbtraceID) {
		args = append(args, "fbtraceID", parsed.Error.FbtraceID)
	}
	return fault.New(code, args...)
}

// codeFault is the table's fault for a Meta code, ErrRejected for any other: parameters, template,
// account or policy.
func codeFault(code int) fault.Code {
	if c, ok := metaCodes[code]; ok {
		return c
	}
	if code >= 200 && code <= 299 {
		return notify.ErrUnauthorized
	}
	return notify.ErrRejected
}

// statusFault is the fault of an HTTP status when the body names no code.
func statusFault(status int) fault.Code {
	switch {
	case status == 401 || status == 403:
		return notify.ErrUnauthorized
	case status == 429:
		return notify.ErrRateLimited
	case status >= 500:
		return notify.ErrUnavailable
	default:
		return notify.ErrRejected
	}
}

// fbtraceSafe is true for 1 to 64 bytes of [A-Za-z0-9_-]: an ID Meta's support can use, and that
// cannot carry text from anywhere else into a log line.
func fbtraceSafe(id string) bool {
	if id == "" || len(id) > maxFbtraceID {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// transportFault is the fault of a request that got no answer. ctx is the send's own context, whose
// error says whether the caller canceled or a deadline passed; sent is whether the request's headers
// were written, which decides whether Meta may have it.
//
// Nothing of net/http's error is kept but what knownCause lets through: its text can quote the
// endpoint (and so the phone number ID) or bytes the server wrote, such as a malformed status line
// or an HTTP/2 GOAWAY's debug data. The *url.Error is never wrapped, as its text holds the endpoint.
func transportFault(ctx context.Context, err error, sent bool) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	if sent {
		// Meta may have the message: whatever stopped the wait, the outcome is unknown.
		return maybeSent(ctx, err)
	}
	if cerr := ctxEnd(ctx); cerr != nil {
		return ended(cerr, "stage", "request")
	}
	if reason, cause, ok := tlsReason(err); ok {
		// cause is never a certificate error: tlsReason maps those to a closed reason and keeps none.
		return wrapOrNew(cause, notify.ErrTLS, "stage", "request", "reason", reason)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		// A timer of the connection's own (the dial's or the handshake's), not the context's.
		return wrapOrNew(knownCause(err), notify.ErrTimeout, "stage", "request")
	}
	return wrapOrNew(knownCause(err), notify.ErrUnavailable, "stage", "request", "reason", "connection failed")
}

// ctxEnd is ctx.Err(), or DeadlineExceeded when the deadline has passed but the context's own timer
// has not run yet. The transport's timers (Config.Timeout, started after the context's) can report
// first, and a timeout the caller asked for must not become a transport error for that.
func ctxEnd(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok && !time.Now().Before(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

// maybeSent is ErrMaybeSent at stage response. It wraps the context's error when the context ended
// (the usual reason the wait stopped), else the connection's error when knownCause lets it through,
// else nothing and the reason "connection broken".
func maybeSent(ctx context.Context, err error) error {
	cause := ctxEnd(ctx)
	if cause == nil {
		cause = knownCause(err)
	}
	if cause == nil {
		return fault.New(notify.ErrMaybeSent, "stage", "response", "reason", "connection broken")
	}
	return fault.Wrap(cause, notify.ErrMaybeSent, "stage", "response")
}

// wrapOrNew is fault.Wrap, except that no cause makes a fault with no cause (Wrap of nil is nil).
func wrapOrNew(cause error, code fault.Code, args ...any) error {
	if cause == nil {
		return fault.New(code, args...)
	}
	return fault.Wrap(cause, code, args...)
}

// knownCause is the part of err that is safe to keep, or nil. It is a closed list, because
// net/http's errors quote what the server sent: the context's errors, a failed dial (its text is
// the local address and the system's reason), an alert the server sent, a record header error, a
// system error number and the end of a stream. Each is returned itself, never the error around it.
// A certificate error is never on the list, nor an error around one: see certificateReason.
func knownCause(err error) error {
	var (
		op    *net.OpError
		errno syscall.Errno
	)
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case isCertificate(err):
		// Checked before the *net.OpError below: it may hold a certificate error, and its text would
		// carry the certificate's names.
		return nil
	case errors.As(err, &op) && (op.Op == "dial" || op.Op == remoteError):
		return op
	case recordCause(err) != nil:
		return recordCause(err)
	case errors.As(err, &errno):
		return errno
	case errors.Is(err, io.ErrUnexpectedEOF):
		return io.ErrUnexpectedEOF
	case errors.Is(err, io.EOF):
		return io.EOF
	}
	return nil
}

// remoteError is the Op of the *net.OpError crypto/tls returns for an alert the server sent.
const remoteError = "remote error"

// Reasons of ErrTLS for a certificate the server presented that was refused. They are closed
// words because x509's errors quote the certificate's own text (its DNS names, its authority's
// name), which whoever presents the certificate chooses, newlines included.
const (
	reasonNameMismatch     = "certificate name mismatch"
	reasonUnknownAuthority = "unknown authority"
	reasonInvalid          = "certificate invalid"
)

// reasonHandshakeFailed is the reason of a handshake that failed for any other cause: the same word
// as the email driver's, so one failure has one word in both.
const reasonHandshakeFailed = "handshake failed"

// certificateReason is the closed reason for err when it is, or holds, an error about the server's
// certificate: an x509 error, a *tls.CertificateVerificationError, alone or inside a *url.Error or
// *net.OpError. The error itself is never kept, only the reason.
func certificateReason(err error) (reason string, ok bool) {
	var (
		verify     *tls.CertificateVerificationError
		unknown    x509.UnknownAuthorityError
		host       x509.HostnameError
		invalid    x509.CertificateInvalidError
		constraint x509.ConstraintViolationError
		insecure   x509.InsecureAlgorithmError
		critical   x509.UnhandledCriticalExtension
		roots      x509.SystemRootsError
	)
	switch {
	case errors.As(err, &host):
		return reasonNameMismatch, true
	case errors.As(err, &unknown):
		return reasonUnknownAuthority, true
	case errors.As(err, &invalid), errors.As(err, &constraint), errors.As(err, &insecure),
		errors.As(err, &critical), errors.As(err, &roots), errors.As(err, &verify):
		return reasonInvalid, true
	case strings.Contains(err.Error(), "x509: "):
		// An x509 error of a type this list does not know (or one made from text): its text may hold
		// the certificate's, so it is not kept either.
		return reasonInvalid, true
	}
	return "", false
}

// isCertificate is whether err is, or holds, an error about the server's certificate.
func isCertificate(err error) bool {
	_, ok := certificateReason(err)
	return ok
}

// recordCause is the *tls.RecordHeaderError in err, which says the server did not speak TLS, or nil.
func recordCause(err error) error {
	var record tls.RecordHeaderError
	if errors.As(err, &record) {
		return record
	}
	return nil
}

// tlsReason says whether err is the TLS layer refusing the connection: the server's certificate (a
// closed reason, see certificateReason) or the handshake itself ("handshake failed"), which includes a
// server that does not speak TLS at all, and the error to keep, if any. A certificate's error is
// never the one to keep.
func tlsReason(err error) (reason string, cause error, ok bool) {
	if reason, ok := certificateReason(err); ok {
		return reason, nil, true
	}
	if c := recordCause(err); c != nil {
		return reasonHandshakeFailed, c, true
	}
	var op *net.OpError
	switch {
	case errors.As(err, &op) && op.Op == remoteError:
		// An alert from the server, as for a version or a cipher it does not accept.
		return reasonHandshakeFailed, op, true
	case errors.Is(err, http.ErrSchemeMismatch):
		// A plain HTTP server where https was configured: the TLS layer sent a hello and got a clear
		// answer.
		return reasonHandshakeFailed, http.ErrSchemeMismatch, true
	case strings.HasPrefix(err.Error(), "tls: "):
		// Last resort: crypto/tls has handshake errors that are plain text ("tls: server selected
		// unsupported protocol version"). Nothing is kept, as the text is not under this package's
		// control.
		return reasonHandshakeFailed, nil, true
	}
	return "", nil, false
}
