package email

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/textproto"
	"regexp"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// The reasons of ErrTLS and ErrProtocol that errors.go gives, with the two of sender.go and the one
// of auth.go; doc.go lists them all.
const (
	reasonSTARTTLSRefused  = "STARTTLS refused"
	reasonHandshakeFailed  = "handshake failed"
	reasonUnparsableReply  = "unparsable reply"
	reasonUnexpectedCode   = "unexpected reply code"
	reasonUnexpectedFailed = "unexpected failure"
)

// enhancedPattern is the RFC 3463 status code a reply's text may start with.
var enhancedPattern = regexp.MustCompile(`^[245]\.[0-9]{1,3}\.[0-9]{1,3}$`)

// fail turns a failure at a stage into a fault. What a fault holds is decided here, once:
//
//   - A reply (a *textproto.Error) is a number: its code, its enhanced code and the stage. Its text
//     quotes addresses and usernames, so it is never wrapped.
//   - Otherwise the context decides: a deadline or a cancellation wins over the I/O error the
//     AfterFunc caused. A reply comes first because it is a real answer: net/smtp's own QUIT after a
//     refused AUTH, for one, could otherwise turn a 535 into a timeout.
//   - After the final dot there is no definite outcome without a reply, so any failure is ErrMaybeSent.
//   - What is left is told by type, never by text: TLS and certificate errors, then the network.
func fail(ctx context.Context, p progress, err error) error {
	// A fault the driver built itself (AUTH over cleartext, an AUTH challenge it cannot answer)
	// comes back through net/smtp as it was made and says more than the stage does.
	if fault.Is(err, notify.ErrTLS) || fault.Is(err, notify.ErrProtocol) {
		return err
	}
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return replyFault(p, reply)
	}

	cause := ctx.Err()
	if deadline, ok := ctx.Deadline(); cause == nil && ok && !time.Now().Before(deadline) && isTimeout(err) {
		// The connection's deadline is the context's, and it can fire a moment before the context's
		// own timer flips: the same deadline, seen from the connection. A timeout before the
		// deadline is the operating system's, and no deadline.
		cause = context.DeadlineExceeded
	}
	if p.stage == stageDataEnd {
		// The raw context error and not contextFault's: a nested ErrTimeout would make
		// fault.Is(err, ErrTimeout) true for an outcome that is not known.
		if cause == nil {
			cause = connectionCause(err)
		}
		return withCause(cause, notify.ErrMaybeSent, "stage", p.stage)
	}
	if cause != nil {
		return contextFault(cause, p.stage)
	}

	var protocol textproto.ProtocolError
	switch {
	case isTLSError(err):
		return fault.Wrap(err, notify.ErrTLS, "stage", p.stage, "reason", reasonHandshakeFailed)
	case errors.As(err, &protocol):
		return fault.New(notify.ErrProtocol, "stage", p.stage, "reason", reasonUnparsableReply)
	case p.stage == stageDial:
		return withCause(connectionCause(err), notify.ErrUnavailable, "stage", p.stage)
	case p.stage == stageStartTLS:
		// A server's alert (a version or a cipher it will not speak) arrives as a network error, and
		// many other handshake errors are plain values with no type to tell them by. At this stage,
		// with the reply, the context and the TLS types ruled out, what is left is the handshake: a
		// failed handshake is ErrTLS, which a caller does not retry. The network error is the only
		// cause kept.
		return withCause(connectionCause(err), notify.ErrTLS, "stage", p.stage, "reason", reasonHandshakeFailed)
	case isConnectionError(err):
		return fault.Wrap(err, notify.ErrUnavailable, "stage", p.stage)
	}
	return fault.New(notify.ErrProtocol, "stage", p.stage, "reason", reasonUnexpectedFailed)
}

// replyFault maps a server's reply to a fault by its code and the stage it came at.
func replyFault(p progress, r *textproto.Error) error {
	args := []any{"stage", p.stage}
	rcptRefused := p.stage == stageRcpt && r.Code >= 500 && r.Code < 600
	if rcptRefused {
		args = append(args, "index", p.index)
	}
	args = append(args, "status", r.Code)
	if enhanced := enhancedOf(r.Msg); enhanced != "" {
		args = append(args, "enhanced", enhanced)
	}

	switch {
	case r.Code == 454 && p.stage == stageStartTLS:
		return fault.New(notify.ErrTLS, append(args, "reason", reasonSTARTTLSRefused)...)
	case r.Code >= 400 && r.Code < 500:
		return fault.New(notify.ErrUnavailable, args...)
	case r.Code == 530 || r.Code == 534 || r.Code == 535 || r.Code == 538:
		// The credentials' codes win at any stage: a relay that wants AUTH says 530 at MAIL or RCPT.
		return fault.New(notify.ErrUnauthorized, args...)
	case rcptRefused:
		return fault.New(notify.ErrRecipientRefused, args...)
	case r.Code >= 500 && r.Code < 600:
		return fault.New(notify.ErrRejected, args...)
	}
	// A code the protocol has no use for here (a 2xx or 3xx where another was expected).
	return fault.New(notify.ErrProtocol, append(args, "reason", reasonUnexpectedCode)...)
}

// enhancedOf is the RFC 3463 code at the start of a reply's text, or "" when it does not start with one.
func enhancedOf(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	first, _, _ = strings.Cut(first, "\n")
	if enhancedPattern.MatchString(first) {
		return first
	}
	return ""
}

// withCause is Wrap that also works without a cause: fault.Wrap(nil, ...) is nil.
func withCause(cause error, code fault.Code, args ...any) error {
	if cause == nil {
		return fault.New(code, args...)
	}
	return fault.Wrap(cause, code, args...)
}

// contextFault is the fault of a context that has ended: the cancellation, or the deadline.
func contextFault(err error, stage string) error {
	code := notify.ErrCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		code = notify.ErrTimeout
	}
	if stage == "" {
		return fault.Wrap(err, code)
	}
	return fault.Wrap(err, code, "stage", stage)
}

// isTimeout is true for an I/O deadline, which is what a stalled server meets.
func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// isConnectionError is true for a failure of the connection itself: the network's errors and a
// server that hung up.
func isConnectionError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// connectionCause is err when it is safe to wrap (the network's errors, which name only the
// configured host and port, and a hang-up) and nil otherwise: any other error could quote the server.
func connectionCause(err error) error {
	if isConnectionError(err) || isTLSError(err) {
		return err
	}
	return nil
}

// isTLSError is true for the errors of crypto/tls and crypto/x509, by type.
func isTLSError(err error) bool {
	var (
		verify   *tls.CertificateVerificationError
		alert    tls.AlertError
		header   tls.RecordHeaderError
		ech      *tls.ECHRejectionError
		unknown  x509.UnknownAuthorityError
		host     x509.HostnameError
		invalid  x509.CertificateInvalidError
		insecure x509.InsecureAlgorithmError
		roots    x509.SystemRootsError
	)
	return errors.As(err, &verify) || errors.As(err, &alert) || errors.As(err, &header) ||
		errors.As(err, &ech) || errors.As(err, &unknown) || errors.As(err, &host) ||
		errors.As(err, &invalid) || errors.As(err, &insecure) || errors.As(err, &roots)
}
