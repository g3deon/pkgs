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
	"slices"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// The reasons of ErrTLS and ErrProtocol that errors.go gives, with those of sender.go and auth.go;
// doc.go lists them all. The three certificate reasons are closed words: a certificate's own text
// never reaches a fault.
const (
	reasonSTARTTLSRefused  = "STARTTLS refused"
	reasonHandshakeFailed  = "handshake failed"
	reasonCertName         = "certificate name mismatch"
	reasonUnknownAuthority = "unknown authority"
	reasonCertInvalid      = "certificate invalid"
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
//   - What is left is told by type, never by text: a certificate error is a closed reason and no
//     cause (it quotes the names inside the certificate, which the server chose), then the other TLS
//     errors, whose text is fixed, then the network. A TLS error is a failed handshake only while
//     the handshake is under way: after it completed, a server that writes plain text where a record
//     is due (a record-header error) or sends an alert is the connection failing at that stage, so
//     it is unavailable, wrapping the error.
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
	if errors.Is(err, errReplyTooLong) {
		// The server went on past what any reply needs. After the final dot that is no answer, so the
		// outcome stays unknown.
		if p.stage == stageDataEnd {
			return fault.New(notify.ErrMaybeSent, "stage", p.stage)
		}
		return fault.New(notify.ErrProtocol, "stage", p.stage, "reason", reasonReplyTooLong)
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
	case certificateReason(err) != "":
		return fault.New(notify.ErrTLS, "stage", p.stage, "reason", certificateReason(err))
	case p.handshake && isTLSError(err):
		return fault.Wrap(err, notify.ErrTLS, "stage", p.stage, "reason", reasonHandshakeFailed)
	case errors.As(err, &protocol):
		return fault.New(notify.ErrProtocol, "stage", p.stage, "reason", reasonUnparsableReply)
	case p.stage == stageDial:
		return withCause(connectionCause(err), notify.ErrUnavailable, "stage", p.stage)
	case p.handshake:
		// A server's alert (a version or a cipher it will not speak) arrives as a network error, and
		// many other handshake errors are plain values with no type to tell them by. During the
		// handshake, with the reply, the context and the TLS types ruled out, what is left is the
		// handshake: a failed handshake is ErrTLS, which a caller does not retry. The network error
		// is the only cause kept. A hang-up before the handshake began, or after it completed, is
		// the server being unavailable, like any other.
		return withCause(connectionCause(err), notify.ErrTLS, "stage", p.stage, "reason", reasonHandshakeFailed)
	case isConnectionError(err) || isTLSError(err):
		// A TLS error here comes after the handshake (while it is under way it was told apart above):
		// the connection failed at this stage, as a hang-up does. Its text is fixed, so it is kept.
		return fault.Wrap(err, notify.ErrUnavailable, "stage", p.stage)
	}
	// What is left has no type to tell it by (crypto/tls returns a few plain errors after the
	// handshake). Errors are told apart by type, never by text, so it is named for what it is.
	return fault.New(notify.ErrProtocol, "stage", p.stage, "reason", reasonUnexpectedFailed)
}

// replyFault maps a server's reply to a fault by its code and the stage it came at.
func replyFault(p progress, r *textproto.Error) error {
	head := []any{"stage", p.stage}
	tail := []any{"status", r.Code}
	if enhanced := enhancedOf(r.Msg); enhanced != "" {
		tail = append(tail, "enhanced", enhanced)
	}
	args := slices.Concat(head, tail)

	switch {
	case r.Code == 454 && p.stage == stageStartTLS:
		return fault.New(notify.ErrTLS, append(args, "reason", reasonSTARTTLSRefused)...)
	case r.Code >= 400 && r.Code < 500:
		return fault.New(notify.ErrUnavailable, args...)
	case r.Code == 530 || r.Code == 534 || r.Code == 535 || r.Code == 538:
		// The credentials' codes win at any stage: a relay that wants AUTH says 530 at MAIL or RCPT.
		return fault.New(notify.ErrUnauthorized, args...)
	case r.Code >= 500 && r.Code < 600 && p.stage == stageRcpt:
		// Only a refused recipient says which one it was.
		return fault.New(notify.ErrRecipientRefused, slices.Concat(head, []any{"index", p.index}, tail)...)
	case r.Code >= 500 && r.Code < 600:
		return fault.New(notify.ErrRejected, args...)
	case p.stage == stageDataEnd:
		// A code that fits nowhere (a 2xx other than 250, a 3xx) answers the final dot: the server
		// said something, but not whether it took the message.
		return fault.New(notify.ErrMaybeSent, args...)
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
// configured host and port, a hang-up and the TLS errors of fixed text) and nil otherwise: any other
// error could quote the server.
func connectionCause(err error) error {
	if certificateReason(err) == "" && (isConnectionError(err) || isTLSError(err)) {
		return err
	}
	return nil
}

// certificateReason is the closed reason for an error about the server's certificate, and "" for any
// other. x509's errors quote the certificate's names (any text, line ends included), and a server
// that fails verification chose that text, so these errors are never wrapped.
func certificateReason(err error) string {
	var (
		host     x509.HostnameError
		unknown  x509.UnknownAuthorityError
		verify   *tls.CertificateVerificationError
		invalid  x509.CertificateInvalidError
		insecure x509.InsecureAlgorithmError
		roots    x509.SystemRootsError
	)
	switch {
	case errors.As(err, &host):
		return reasonCertName
	case errors.As(err, &unknown):
		return reasonUnknownAuthority
	case errors.As(err, &verify) || errors.As(err, &invalid) || errors.As(err, &insecure) || errors.As(err, &roots):
		return reasonCertInvalid
	}
	return ""
}

// isTLSError is true for the errors of crypto/tls that have a fixed text: a server's alert, a reply
// that is not TLS, a rejected ECH. A certificate error is told apart by certificateReason first.
func isTLSError(err error) bool {
	var (
		alert  tls.AlertError
		header tls.RecordHeaderError
		ech    *tls.ECHRejectionError
	)
	return errors.As(err, &alert) || errors.As(err, &header) || errors.As(err, &ech)
}
