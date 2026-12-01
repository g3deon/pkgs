package whatsapp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"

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
	// An unknown failure, the service unavailable, or the account in maintenance.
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
// error says whether the caller canceled or a deadline passed; wrote is whether the request was
// fully written, which decides whether Meta may have it.
//
// The *url.Error is never wrapped, as its text holds the endpoint and so the phone number ID: only
// the error inside it is.
func transportFault(ctx context.Context, err error, wrote bool) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	if wrote {
		// Meta may have the message: whatever stopped the wait, the outcome is unknown.
		if cerr := ctx.Err(); cerr != nil {
			err = cerr
		}
		return fault.Wrap(err, notify.ErrMaybeSent, "stage", "response")
	}
	if cerr := ctx.Err(); cerr != nil {
		return ended(cerr, "stage", "request")
	}
	if reason, ok := tlsReason(err); ok {
		return fault.Wrap(err, notify.ErrTLS, "stage", "request", "reason", reason)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		// A timer of the connection's own, not the context's.
		return fault.Wrap(err, notify.ErrTimeout, "stage", "request")
	}
	return fault.Wrap(err, notify.ErrUnavailable, "stage", "request")
}

// tlsReason says whether err is the TLS layer refusing the connection: the server's certificate
// ("certificate") or the handshake itself ("handshake"), which includes a server that does not speak
// TLS at all.
func tlsReason(err error) (string, bool) {
	var (
		verify  *tls.CertificateVerificationError
		unknown x509.UnknownAuthorityError
		invalid x509.CertificateInvalidError
		host    x509.HostnameError
		alert   tls.AlertError
		record  tls.RecordHeaderError
	)
	switch {
	case errors.As(err, &verify), errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &host):
		return "certificate", true
	case errors.As(err, &alert), errors.As(err, &record):
		return "handshake", true
	case strings.HasPrefix(err.Error(), "tls: "), strings.HasPrefix(err.Error(), "remote error: tls: "),
		// net/http's own text, for a plain HTTP server where https was configured: the TLS layer sent
		// a hello and got a clear answer.
		err.Error() == "http: server gave HTTP response to HTTPS client":
		return "handshake", true
	}
	return "", false
}
