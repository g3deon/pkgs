package whatsapp

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

const (
	// maxResponse bounds what is read of Meta's answer: a reply is a few hundred bytes, so a larger
	// one is a fault in the service or the path to it, not something to hold in memory.
	maxResponse = 64 << 10

	maxReceiptID = 256
)

// Option changes how New builds a Sender. The options are test seams, never settings: nothing
// config fills can weaken TLS or point the token elsewhere.
type Option func(*options)

type options struct {
	baseURL string
	rootCAs *x509.CertPool
}

// WithBaseURL replaces https://graph.facebook.com, for tests. http:// is accepted only for a
// loopback host.
func WithBaseURL(url string) Option { return func(o *options) { o.baseURL = url } }

// WithRootCAs trusts pool instead of the system's roots, as httptest.NewTLSServer's certificate
// needs. There is no way to skip verification.
func WithRootCAs(pool *x509.CertPool) Option { return func(o *options) { o.rootCAs = pool } }

// Sender sends WhatsApp templates through Meta's Cloud API. It is safe for concurrent use.
type Sender struct {
	client   *http.Client
	endpoint string
	timeout  time.Duration

	// The parts of the endpoint, kept for Format.
	baseURL, version, phoneNumberID string

	// authorize sets the Authorization header. The token lives in a closure, not a string field,
	// because fmt walks an unexported field it cannot call Format on and would print the string:
	// a func prints as an address.
	authorize func(http.Header)
}

// A Sender is the port notify declares for WhatsApp templates.
var _ notify.TemplateSender = (*Sender)(nil)

// New fills the defaults (APIVersion v27.0, Timeout 15s), validates the settings and builds the
// client. It makes no request.
func New(cfg Config, opts ...Option) (*Sender, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	s, err := resolve(cfg, o)
	if err != nil {
		return nil, err
	}
	bearer := "Bearer " + s.token
	return &Sender{
		client:        newClient(o.rootCAs, s.timeout),
		endpoint:      s.baseURL + "/" + s.apiVersion + "/" + s.phoneNumberID + "/messages",
		timeout:       s.timeout,
		baseURL:       s.baseURL,
		version:       s.apiVersion,
		phoneNumberID: s.phoneNumberID,
		authorize:     func(h http.Header) { h.Set("Authorization", bearer) },
	}, nil
}

// newClient is net/http's default client with four differences: TLS 1.2 or later with the given
// roots, no redirects (a redirect would carry the token to whatever host Location names, so the 3xx
// comes back as the answer), the answer's headers capped at maxResponse as its body is (net/http's
// default is 1 MiB), and the dial and the handshake bounded by timeout, Config.Timeout.
//
// The bounds are there because net/http runs the dial and the handshake on a context cut loose from
// the request: when the send's context ends, a stalled handshake would go on, holding a goroutine
// and a socket. The send's own context starts first, so it still ends first and the result is
// ErrTimeout, not a transport error.
func newClient(roots *x509.CertPool, timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                  http.ProxyFromEnvironment,
			DialContext:            (&net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:    timeout,
			MaxResponseHeaderBytes: maxResponse,
			ForceAttemptHTTP2:      true,
			MaxIdleConns:           100,
			IdleConnTimeout:        90 * time.Second,
			ExpectContinueTimeout:  time.Second,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Format prints the endpoint's parts and the timeout, with the token as [redacted], for every verb.
// It has a value receiver so the value and the pointer are both covered.
func (s Sender) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "whatsapp.Sender{baseURL: %s, version: %s, phoneNumberID: %s, timeout: %s, token: [redacted]}",
		s.baseURL, s.version, s.phoneNumberID, s.timeout)
}

// SendTemplate sends one template message. A nil error means Meta accepted it, not that the person
// has it: delivery arrives by webhook, which is outside this package.
func (s *Sender) SendTemplate(ctx context.Context, msg notify.Template) (notify.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return notify.Receipt{}, ended(err)
	}
	if err := msg.Validate(); err != nil {
		return notify.Receipt{}, err
	}
	body, err := encode(msg)
	if err != nil {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "stage", "request", "reason", "encode")
	}

	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	// sent is true once the request's headers are written: from then on Meta may have the message.
	// It is the headers and not the whole request because under HTTP/2 RoundTrip can return when the
	// context ends while the writer goroutine still delivers the last DATA frame, so a failure with no
	// answer cannot prove the body stayed behind.
	var sent atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteHeaders: func() { sent.Store(true) },
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		// Unreachable: New checked the URL. Not wrapped, as net/http's error quotes it.
		return notify.Receipt{}, invalidSetting("BaseURL", "not a URL")
	}
	req.Header.Set("Content-Type", "application/json")
	s.authorize(req.Header)

	resp, err := s.client.Do(req)
	if err != nil {
		return notify.Receipt{}, transportFault(ctx, err, sent.Load())
	}
	defer resp.Body.Close()
	return s.answer(ctx, resp)
}

// answer turns Meta's response into a receipt or a fault. It carries `status` and no `stage`, but
// for a success whose body never arrives, which is the outcome-unknown case again.
func (s *Sender) answer(ctx context.Context, resp *http.Response) (notify.Receipt, error) {
	status := resp.StatusCode
	if status >= 300 && status < 400 {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "redirect")
	}
	if status < 200 || status >= 600 {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "unexpected status")
	}

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	tooLarge := len(data) > maxResponse
	if status >= 300 {
		// The status is known, so a body that is unreadable or over the bound only costs the code in
		// it: the status decides, whatever the body says.
		if readErr != nil || tooLarge {
			data = nil
		}
		return notify.Receipt{}, answerFault(status, data)
	}

	switch {
	case readErr != nil:
		// Meta accepted the message and the answer broke off: the ID is lost, the message is not.
		return notify.Receipt{}, maybeSent(ctx, readErr)
	case tooLarge:
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "response too large")
	}
	return parseReceipt(data, status)
}

// parseReceipt reads messages[0].id and nothing else: contacts echoes the phone number, which is
// never kept. The decoder's error is not wrapped, as it can quote the input.
func parseReceipt(data []byte, status int) (notify.Receipt, error) {
	var answer struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "not JSON")
	}
	if len(answer.Messages) == 0 || answer.Messages[0].ID == "" {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "no message ID")
	}
	id := answer.Messages[0].ID
	if len(id) > maxReceiptID || !isVisibleASCII(id) {
		return notify.Receipt{}, fault.New(notify.ErrProtocol, "status", status, "reason", "bad message ID")
	}
	return notify.Receipt{ID: id}, nil
}

// ended is the fault of a context that is over: ErrTimeout when a deadline passed, ErrCanceled
// otherwise, wrapping the context's error. Before anything started there is no stage to give.
func ended(err error, args ...any) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fault.Wrap(err, notify.ErrTimeout, args...)
	}
	return fault.Wrap(err, notify.ErrCanceled, args...)
}
