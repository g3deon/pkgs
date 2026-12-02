package whatsapp_test

import (
	"bytes"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/notify/whatsapp"
)

const (
	testToken         = "EAAG-s3cret-token"
	testPhoneNumberID = "104201234567890"

	// successBody is Meta's answer to an accepted template, with the contact echoing the phone
	// number as Meta does.
	successBody = `{"messaging_product":"whatsapp","contacts":[{"input":"+5215512345678","wa_id":"5215512345678"}],` +
		`"messages":[{"id":"wamid.HBgMNTIxNTUxMjM0NTY3OBUCABEYEjk=","message_status":"accepted"}]}`
	successID = "wamid.HBgMNTIxNTUxMjM0NTY3OBUCABEYEjk="
)

// graphRequest is what the fake saw of one request, copied before the handler runs so a handler that
// stalls or never reads still leaves it behind.
type graphRequest struct {
	Method string
	// RequestURI is the request line's target as the wire carried it: path and query, unparsed.
	RequestURI string
	Path       string
	Proto      string
	Header     http.Header
	Body       []byte
}

// fakeGraph is Meta's Graph API on a loopback TLS server. Task 7's failure tests extend it with
// handlers; the recording stays here.
type fakeGraph struct {
	// URL is the base URL for WithBaseURL.
	URL string
	// Pool trusts the server's certificate, for WithRootCAs.
	Pool *x509.CertPool

	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []graphRequest
	handler http.HandlerFunc
}

// newFakeGraph starts the server and closes it when the test ends. A nil handler answers every
// request with Meta's success body.
func newFakeGraph(t *testing.T, handler http.HandlerFunc) *fakeGraph {
	t.Helper()
	if handler == nil {
		handler = answer(http.StatusOK, successBody)
	}
	g := &fakeGraph{handler: handler}
	g.srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.reqs = append(g.reqs, graphRequest{
			Method: r.Method, RequestURI: r.RequestURI, Path: r.URL.Path, Proto: r.Proto,
			Header: r.Header.Clone(), Body: body,
		})
		handle := g.handler
		g.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		handle(w, r)
	}))
	// The transport abandons a connection it dialed when an idle one frees up first; the server
	// would log that handshake as an error on every concurrent test.
	g.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	// HTTP/2 is what the client negotiates with Meta (ForceAttemptHTTP2), so it is what is tested.
	g.srv.EnableHTTP2 = true
	g.srv.StartTLS()
	t.Cleanup(g.srv.Close)
	g.URL = g.srv.URL
	g.Pool = x509.NewCertPool()
	g.Pool.AddCert(g.srv.Certificate())
	return g
}

// answer is a handler that writes one status and one JSON body.
func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

// SetHandler replaces the handler, for one that needs a t.Cleanup registered after newFakeGraph:
// cleanups run last in, first out, so it is released before the server's Close waits for it.
func (g *fakeGraph) SetHandler(handler http.HandlerFunc) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.handler = handler
}

// Close stops the server now, as a Graph API that is down. The test's cleanup closes it again,
// which httptest allows.
func (g *fakeGraph) Close() { g.srv.Close() }

// Requests is a copy of what the server received, in order.
func (g *fakeGraph) Requests() []graphRequest {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]graphRequest(nil), g.reqs...)
}

// Count is how many requests the server received.
func (g *fakeGraph) Count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.reqs)
}

// Options point a sender at the fake and make it trust the fake's certificate.
func (g *fakeGraph) Options() []whatsapp.Option {
	return []whatsapp.Option{whatsapp.WithBaseURL(g.URL), whatsapp.WithRootCAs(g.Pool)}
}

// testConfig is a valid configuration with only the required settings.
func testConfig() whatsapp.Config {
	return whatsapp.Config{Token: testToken, PhoneNumberID: testPhoneNumberID}
}

// newSender builds a sender for cfg against the fake.
func newSender(t *testing.T, g *fakeGraph, cfg whatsapp.Config) *whatsapp.Sender {
	t.Helper()
	s, err := whatsapp.New(cfg, g.Options()...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}
