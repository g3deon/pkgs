package httpserver_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

// Defined once per package, as fault.Define requires, so the tests survive -count=2.
var (
	errOrderNotFound = fault.Define(30101, fault.NotFound, "Order not found")
	errUpstream      = fault.Define(30102, fault.Unavailable, "Upstream down")
	errTooMany       = fault.Define(30103, fault.ResourceExhausted, "Too many requests")
	errInvalidOrder  = fault.Define(30104, fault.InvalidArgument, "The order is invalid")
	errDenied        = fault.Define(30105, fault.Unauthenticated, "Bad token")
)

// syncBuffer is the logger's writer: requests log from their own goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// Lines decodes every JSON line written so far.
func (s *syncBuffer) Lines() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var lines []map[string]any
	for raw := range strings.SplitSeq(s.b.String(), "\n") {
		if raw == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			panic("log line is not JSON: " + raw)
		}
		lines = append(lines, m)
	}
	return lines
}

// newServer builds a server whose JSON log, at debug, lands in the returned buffer.
func newServer(t *testing.T, cfg httpserver.Config, opts ...httpserver.Option) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	buf := &syncBuffer{}
	log, err := logger.New(buf, logger.Config{Level: "debug"})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	srv, err := httpserver.New(cfg, log, opts...)
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	return srv, buf
}

type apiError struct {
	Code     int
	Message  string
	Fields   map[string]string
	Metadata map[string]string
	Debug    string
}

type envelope struct {
	Data, Meta json.RawMessage
	Error      *apiError
}

type result struct {
	Status int
	Header http.Header
	Body   string
	Env    envelope
}

// do sends one request in memory. headers are name, value pairs; a "Host" pair sets req.Host, since
// Go ignores a Host header field. A body that is not an envelope leaves Env empty and Body to read.
func do(t *testing.T, srv *httpserver.Server, method, target, body string, headers ...string) result {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		if strings.EqualFold(headers[i], "Host") {
			req.Host = headers[i+1]
			continue
		}
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := srv.Test(req)
	if err != nil {
		t.Fatalf("srv.Test(%s %s): %v", method, target, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	out := result{Status: res.StatusCode, Header: res.Header, Body: string(raw)}
	_ = json.Unmarshal(raw, &out.Env)
	return out
}

// dataString is the envelope's data when it is a JSON string.
func dataString(t *testing.T, res result) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(res.Env.Data, &s); err != nil {
		t.Fatalf("data %q is not a string (status %d, body %q)", res.Env.Data, res.Status, res.Body)
	}
	return s
}

// wantCode fails unless the answer is an error envelope with that status and number.
func wantCode(t *testing.T, res result, wantStatus, wantNumber int) {
	t.Helper()
	if res.Status != wantStatus {
		t.Fatalf("status = %d, want %d (body %q)", res.Status, wantStatus, res.Body)
	}
	if res.Env.Error == nil || res.Env.Error.Code != wantNumber {
		t.Fatalf("error = %+v, want code %d (body %q)", res.Env.Error, wantNumber, res.Body)
	}
}

// oneLine returns the only log line written, failing when there are none or several.
func oneLine(t *testing.T, buf *syncBuffer) map[string]any {
	t.Helper()
	lines := buf.Lines()
	if len(lines) != 1 {
		t.Fatalf("log has %d lines, want 1: %v", len(lines), lines)
	}
	return lines[0]
}

// group reads a nested object of a log line, such as "error".
func group(t *testing.T, line map[string]any, key string) map[string]any {
	t.Helper()
	g, ok := line[key].(map[string]any)
	if !ok {
		t.Fatalf("line[%q] = %v, want an object (line %v)", key, line[key], line)
	}
	return g
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s did not panic", name)
		}
	}()
	f()
}
