package httpserver_test

// Blind tests: written from httpserver's public header (go doc), docs/ERRORS.md and
// docs/CONVENTIONS.md only, without reading the implementation. Each test checks a promise
// of the header; a failure is either a bug or a header that says something it should not.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

// Module 399 belongs to these tests: fault.Define panics on a number defined twice in a process.
var (
	blindNotFound       = fault.Define(39901, fault.NotFound, "Blind thing not found")
	blindInvalid        = fault.Define(39902, fault.InvalidArgument, "Blind invalid thing")
	blindExists         = fault.Define(39903, fault.AlreadyExists, "Blind thing exists")
	blindAborted        = fault.Define(39904, fault.Aborted, "Blind thing changed")
	blindUnauth         = fault.Define(39905, fault.Unauthenticated, "Blind bad credential")
	blindDenied         = fault.Define(39906, fault.PermissionDenied, "Blind denied")
	blindPrecondition   = fault.Define(39907, fault.FailedPrecondition, "Blind precondition")
	blindExhausted      = fault.Define(39908, fault.ResourceExhausted, "Blind exhausted")
	blindCanceled       = fault.Define(39909, fault.Canceled, "Blind canceled")
	blindDeadline       = fault.Define(39910, fault.DeadlineExceeded, "Blindinternaldeadline")
	blindUnavailable    = fault.Define(39911, fault.Unavailable, "Blindinternalunavailable")
	blindUnimplemented  = fault.Define(39912, fault.Unimplemented, "Blindinternalunimplemented")
	blindInternal       = fault.Define(39913, fault.Internal, "Blindinternalmessage")
	blindInvalidSku     = fault.Define(39914, fault.InvalidArgument, "Blind invalid SKU")
	blindInvalidColor   = fault.Define(39915, fault.InvalidArgument, "Blind invalid color")
	blindHost           = "api.example"
	blindListedOrigin   = "https://app.example"
	blindUnlistedOrigin = "https://evil.example"
)

// blindSecret is text that stands for anything from the inside (a cause, a pair, a panic,
// a body value): it must never appear in what a client receives.
const blindSecret = "blindsecret7f3a"

// blindLogBuf is a goroutine-safe writer for the logger: the request's log line is written
// after the answer, possibly while the test reads the buffer.
type blindLogBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *blindLogBuf) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *blindLogBuf) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func (w *blindLogBuf) lines() []string {
	var out []string
	sc := bufio.NewScanner(strings.NewReader(w.String()))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		if strings.TrimSpace(sc.Text()) != "" {
			out = append(out, sc.Text())
		}
	}
	return out
}

func blindLogger(t *testing.T, w io.Writer) *slog.Logger {
	t.Helper()
	log, err := logger.New(w, logger.Config{})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	return log
}

func blindServer(t *testing.T, cfg httpserver.Config, opts ...httpserver.Option) *httpserver.Server {
	t.Helper()
	srv, err := httpserver.New(cfg, blindLogger(t, io.Discard), opts...)
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	return srv
}

// blindReq builds a request for blindHost; a non-empty body is sent as application/json
// unless the headers say otherwise. headers are name, value pairs.
func blindReq(method, path, body string, headers ...string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://"+blindHost+path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return req
}

func blindSend(t *testing.T, srv *httpserver.Server, req *http.Request) (*http.Response, []byte) {
	t.Helper()
	resp, err := srv.Test(req)
	if err != nil {
		t.Fatalf("Test(%s %s): %v", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp, body
}

// blindEnvelope decodes an answer as the envelope and fails when it is not one.
func blindEnvelope(t *testing.T, body []byte) map[string]json.RawMessage {
	t.Helper()
	var env map[string]json.RawMessage
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("answer is not a JSON envelope: %v; body %q", err, body)
	}
	if _, ok := env["data"]; !ok {
		t.Errorf("envelope has no \"data\" key: %s", body)
	}
	if _, ok := env["error"]; !ok {
		t.Errorf("envelope has no \"error\" key: %s", body)
	}
	return env
}

// blindErrCode is the envelope's error code; it fails when the answer carries no error.
func blindErrCode(t *testing.T, body []byte) int {
	t.Helper()
	env := blindEnvelope(t, body)
	var e map[string]any
	if err := json.Unmarshal(env["error"], &e); err != nil || e == nil {
		t.Fatalf("answer carries no error object: %s", body)
	}
	if string(env["data"]) != "null" {
		t.Errorf("an error answer's data = %s, want null", env["data"])
	}
	switch v := e["code"].(type) {
	case float64:
		return int(v)
	case string:
		n, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("error code %q is not a number", v)
		}
		return n
	default:
		t.Fatalf("error code missing or of type %T: %s", e["code"], body)
	}
	return 0
}

func blindNoLeak(t *testing.T, body []byte, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && bytes.Contains(body, []byte(s)) {
			t.Errorf("answer leaks %q: %s", s, body)
		}
	}
}

// blindStackMarks are what a Go stack trace or panic text looks like in a body.
var blindStackMarks = []string{"goroutine ", ".go:", "runtime/", "panic(", "90108"}

type blindAddress struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

type blindOrder struct {
	Name string        `json:"name"`
	Age  int           `json:"age"`
	Bill blindAddress  `json:"bill"`
	Ship *blindAddress `json:"ship"`
}

// TestBlindStatusByKind checks that a handler's error is answered with the status its
// kind picks and the code the header promises: the fault's own number when expected, the
// kind's number otherwise, and that nothing from the inside (causes, pairs, an internal
// code's number or message) reaches the client.
func TestBlindStatusByKind(t *testing.T) {
	tests := []struct {
		name       string
		giveErr    error
		wantStatus int
		wantCode   int
		wantHidden []string
	}{
		{"not found", fault.New(blindNotFound, "pair", blindSecret), 404, 39901, nil},
		{"invalid argument", fault.New(blindInvalid, "pair", blindSecret), 400, 39902, nil},
		{"already exists", fault.New(blindExists, "pair", blindSecret), 409, 39903, nil},
		{"aborted", fault.New(blindAborted, "pair", blindSecret), 409, 39904, nil},
		{"unauthenticated", fault.New(blindUnauth, "pair", blindSecret), 401, 39905, nil},
		{"permission denied", fault.New(blindDenied, "pair", blindSecret), 403, 39906, nil},
		{"failed precondition", fault.New(blindPrecondition, "pair", blindSecret), 422, 39907, nil},
		{"resource exhausted", fault.New(blindExhausted, "pair", blindSecret), 429, 39908, nil},
		// Canceled is an expected kind (8): a fault the handler returns is answered with its own
		// code, as the design's wire table says. "Nothing written" is only for a context the
		// engine cut, which the chain answers itself (design, "The handler's time").
		{"canceled", fault.New(blindCanceled, "pair", blindSecret), 499, 39909, nil},
		{"deadline exceeded", fault.New(blindDeadline, "pair", blindSecret), 504, 9, []string{"39910", "Blindinternaldeadline"}},
		{"unavailable", fault.New(blindUnavailable, "pair", blindSecret), 503, 10, []string{"39911", "Blindinternalunavailable"}},
		{"unimplemented", fault.New(blindUnimplemented, "pair", blindSecret), 501, 11, []string{"39912", "Blindinternalunimplemented"}},
		{"internal", fault.New(blindInternal, "pair", blindSecret), 500, 12, []string{"39913", "Blindinternalmessage"}},
		{"a kind itself", fault.New(fault.NotFound), 404, 1, nil},
		{"the internal kind itself", fault.New(fault.Internal, "pair", blindSecret), 500, 12, nil},
		{"plain error", errors.New("db said " + blindSecret), 500, 12, nil},
		{"expected fault under fmt wrapping", fmt.Errorf("lookup: %w", fault.New(blindNotFound)), 404, 39901, nil},
		{"expected fault wrapping an inside cause", fault.Wrap(errors.New("cause "+blindSecret), blindNotFound), 404, 39901, nil},
		{"internal fault wrapping an expected one", fault.Wrap(fault.New(blindNotFound), blindInternal), 500, 12, []string{"39901", "39913"}},
		{"ErrNotReady reaches as its kind", fault.New(httpserver.ErrNotReady, "check", blindSecret), 503, 10, []string{"90107"}},
		{"ErrPanic reaches as its kind", fault.New(httpserver.ErrPanic, "panic", blindSecret), 500, 12, []string{"90108"}},
		{"ErrEncoding reaches as its kind", fault.Wrap(errors.New(blindSecret), httpserver.ErrEncoding), 500, 12, []string{"90109"}},
		{"ErrAlreadyAnswered reaches as its kind", fault.New(httpserver.ErrAlreadyAnswered), 500, 12, []string{"90113"}},
		{"ErrRouteNotFound reaches as it is", fault.New(httpserver.ErrRouteNotFound), 404, 90101, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error { return tt.giveErr })
			resp, body := blindSend(t, srv, blindReq("GET", "/x", ""))
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d; body %s", resp.StatusCode, tt.wantStatus, body)
			}
			if got := blindErrCode(t, body); got != tt.wantCode {
				t.Errorf("code = %d, want %d", got, tt.wantCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			blindNoLeak(t, body, append([]string{blindSecret}, tt.wantHidden...)...)
		})
	}
}

// TestBlindErrorFieldsAndMetadata checks what of a fault the client may read: an expected
// fault's Fields (found anywhere in its chain) and Metadata; never an internal fault's
// Fields, and never context pairs, which are for the logs.
func TestBlindErrorFieldsAndMetadata(t *testing.T) {
	tests := []struct {
		name     string
		giveErr  error
		wantIn   []string
		wantOut  []string
		wantCode int
	}{
		{
			name:     "expected fault sends its fields",
			giveErr:  fault.Wrap(fault.Fields{"quantity": "Must be positive"}, blindInvalid),
			wantIn:   []string{"quantity", "Must be positive"},
			wantCode: 39902,
		},
		{
			name:     "fields deep in the chain of an expected fault are sent",
			giveErr:  fault.Wrap(fmt.Errorf("validate: %w", fault.Fields{"quantity": "Must be positive"}), blindInvalid),
			wantIn:   []string{"quantity", "Must be positive"},
			wantCode: 39902,
		},
		{
			name:     "expected fault sends its metadata",
			giveErr:  fault.New(blindExhausted, fault.Metadata{"retryAfter": "31"}, "pair", blindSecret),
			wantIn:   []string{"retryAfter", "31"},
			wantOut:  []string{blindSecret},
			wantCode: 39908,
		},
		{
			name:     "internal fault sends no fields",
			giveErr:  fault.Wrap(fault.Fields{"dbcolumn" + blindSecret: "Broken " + blindSecret}, blindInternal),
			wantOut:  []string{blindSecret},
			wantCode: 12,
		},
		{
			name:     "expected fault's pairs stay in the logs",
			giveErr:  fault.New(blindDenied, "userEmail", blindSecret+"@example.com"),
			wantOut:  []string{blindSecret},
			wantCode: 39906,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error { return tt.giveErr })
			_, body := blindSend(t, srv, blindReq("GET", "/x", ""))
			if got := blindErrCode(t, body); got != tt.wantCode {
				t.Errorf("code = %d, want %d", got, tt.wantCode)
			}
			for _, s := range tt.wantIn {
				if !bytes.Contains(body, []byte(s)) {
					t.Errorf("answer lacks %q: %s", s, body)
				}
			}
			blindNoLeak(t, body, tt.wantOut...)
		})
	}
}

// TestBlindPanicsAreHidden checks that a panic anywhere in the chain becomes a plain 500
// with the Internal kind's code: never the panic's text, a stack, 90108, or the code of a
// fault that was panicked with.
func TestBlindPanicsAreHidden(t *testing.T) {
	tests := []struct {
		name      string
		giveWhere string
		give      any
	}{
		{"string in handler", "handler", "boom " + blindSecret},
		{"error in handler", "handler", errors.New("boom " + blindSecret)},
		{"expected fault in handler", "handler", fault.New(blindNotFound, "pair", blindSecret)},
		{"nil in handler", "handler", nil},
		{"runtime error in handler", "handler", "index"},
		{"in group middleware", "middleware", "mw " + blindSecret},
		{"in the authenticator", "authenticator", "auth " + blindSecret},
		{"in a ready check", "ready", "check " + blindSecret},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doPanic := func() {
				if tt.give == "index" {
					var s []int
					_ = s[len(blindSecret)]
				}
				panic(tt.give)
			}
			var opts []httpserver.Option
			if tt.giveWhere == "authenticator" {
				opts = append(opts, httpserver.WithAuthenticator(func(c *httpserver.Ctx) (httpserver.Principal, error) {
					doPanic()
					return nil, nil
				}))
			}
			if tt.giveWhere == "ready" {
				opts = append(opts, httpserver.WithReadyCheck("db", func(context.Context) error {
					doPanic()
					return nil
				}))
			}
			srv := blindServer(t, httpserver.Config{}, opts...)
			var mw []httpserver.Middleware
			if tt.giveWhere == "middleware" {
				mw = append(mw, func(next httpserver.Handler) httpserver.Handler {
					return func(c *httpserver.Ctx) error {
						doPanic()
						return next(c)
					}
				})
			}
			srv.Group("", mw...).Get("/x", func(c *httpserver.Ctx) error {
				if tt.giveWhere == "handler" {
					doPanic()
				}
				return c.JSON(200, "ok")
			})
			path := "/x"
			if tt.giveWhere == "ready" {
				path = "/ready"
			}
			resp, body := blindSend(t, srv, blindReq("GET", path, ""))
			if resp.StatusCode != 500 {
				t.Errorf("status = %d, want 500", resp.StatusCode)
			}
			if got := blindErrCode(t, body); got != 12 {
				t.Errorf("code = %d, want 12", got)
			}
			if resp.Header.Get("X-Request-ID") == "" {
				t.Error("a panic's answer has no X-Request-ID")
			}
			blindNoLeak(t, body, append([]string{blindSecret, "39901"}, blindStackMarks...)...)
		})
	}

	// A handler that panics with http.ErrAbortHandler cuts the connection: Test reports it.
	t.Run("abort handler is a Test error", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{})
		srv.Group("").Get("/x", func(c *httpserver.Ctx) error { panic(http.ErrAbortHandler) })
		resp, err := srv.Test(blindReq("GET", "/x", ""))
		if err == nil {
			resp.Body.Close()
			t.Errorf("Test = status %d and no error, want an error for a cut connection", resp.StatusCode)
		}
	})
}

// TestBlindJSONStatusRules checks that c.JSON accepts only a 2xx other than 204, and that
// any other status (a handler trying to pick a failure's status) is a 500, never the status
// it asked for.
func TestBlindJSONStatusRules(t *testing.T) {
	tests := []struct {
		name       string
		giveStatus int
		wantStatus int
	}{
		{"200", 200, 200},
		{"201", 201, 201},
		{"202", 202, 202},
		{"204 is a bug", 204, 500},
		{"301 is a bug", 301, 500},
		{"400 is a bug", 400, 500},
		{"404 is a bug", 404, 500},
		{"500 is a bug", 500, 500},
		{"0 is a bug", 0, 500},
		{"199 is a bug", 199, 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
				return c.JSON(tt.giveStatus, map[string]string{"k": "v"})
			})
			resp, body := blindSend(t, srv, blindReq("GET", "/x", ""))
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d; body %s", resp.StatusCode, tt.wantStatus, body)
			}
			if tt.wantStatus == 500 {
				if got := blindErrCode(t, body); got != 12 {
					t.Errorf("code = %d, want 12", got)
				}
				blindNoLeak(t, body, blindStackMarks...)
				return
			}
			env := blindEnvelope(t, body)
			if string(env["error"]) != "null" {
				t.Errorf("error = %s, want null", env["error"])
			}
		})
	}
}

// TestBlindUnencodableData checks that data c.JSON cannot encode is a 500 with the Internal
// kind's code in one clean envelope: never a half-written value, never encoding/json's text.
func TestBlindUnencodableData(t *testing.T) {
	tests := []struct {
		name string
		give any
	}{
		{"channel", make(chan int)},
		{"function", func() {}},
		{"infinity", math.Inf(1)},
		{"NaN in a map", map[string]float64{"x": math.NaN()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error { return c.JSON(200, tt.give) })
			resp, body := blindSend(t, srv, blindReq("GET", "/x", ""))
			if resp.StatusCode != 500 {
				t.Errorf("status = %d, want 500", resp.StatusCode)
			}
			// blindErrCode fails if the body is a half-written value followed by an error.
			if got := blindErrCode(t, body); got != 12 {
				t.Errorf("code = %d, want 12 (90109 reaches clients as its kind)", got)
			}
			blindNoLeak(t, body, "90109", "json:")
		})
	}
}

// TestBlindEnvelopeShape checks the success envelope: data and an explicit null error for
// c.JSON, and for c.Page a slice that is never null plus meta.nextPageToken.
func TestBlindEnvelopeShape(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	r := srv.Group("")
	r.Get("/json", func(c *httpserver.Ctx) error { return c.JSON(200, map[string]int{"n": 1}) })
	r.Get("/page/nil", func(c *httpserver.Ctx) error {
		var items []string
		return c.Page(items, "")
	})
	r.Get("/page/next", func(c *httpserver.Ctx) error { return c.Page([]int{1, 2}, "tok-2") })
	r.Get("/page/notslice", func(c *httpserver.Ctx) error { return c.Page(map[string]int{"a": 1}, "") })

	t.Run("json", func(t *testing.T) {
		resp, body := blindSend(t, srv, blindReq("GET", "/json", ""))
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("Content-Type = %q", ct)
		}
		env := blindEnvelope(t, body)
		if string(env["error"]) != "null" {
			t.Errorf("error = %s, want null", env["error"])
		}
		if _, ok := env["meta"]; ok {
			t.Errorf("a JSON answer has meta, which only a page adds: %s", body)
		}
		var data map[string]int
		if err := json.Unmarshal(env["data"], &data); err != nil || data["n"] != 1 {
			t.Errorf("data = %s, want {\"n\":1}", env["data"])
		}
	})
	t.Run("nil page is an empty array", func(t *testing.T) {
		resp, body := blindSend(t, srv, blindReq("GET", "/page/nil", ""))
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		env := blindEnvelope(t, body)
		if string(env["data"]) != "[]" {
			t.Errorf("data = %s, want []", env["data"])
		}
		var meta map[string]any
		if err := json.Unmarshal(env["meta"], &meta); err != nil || meta == nil {
			t.Fatalf("a page has no meta object: %s", body)
		}
		if tok, ok := meta["nextPageToken"].(string); ok && tok != "" {
			t.Errorf("last page's nextPageToken = %q, want empty", tok)
		}
	})
	t.Run("next page token", func(t *testing.T) {
		_, body := blindSend(t, srv, blindReq("GET", "/page/next", ""))
		env := blindEnvelope(t, body)
		if string(env["data"]) != "[1,2]" {
			t.Errorf("data = %s, want [1,2]", env["data"])
		}
		var meta map[string]any
		_ = json.Unmarshal(env["meta"], &meta)
		if meta["nextPageToken"] != "tok-2" {
			t.Errorf("meta = %s, want nextPageToken tok-2", env["meta"])
		}
		if string(env["error"]) != "null" {
			t.Errorf("error = %s, want null", env["error"])
		}
	})
	t.Run("page of a non-slice is a 500", func(t *testing.T) {
		resp, body := blindSend(t, srv, blindReq("GET", "/page/notslice", ""))
		if resp.StatusCode != 500 {
			t.Errorf("status = %d, want 500", resp.StatusCode)
		}
		if got := blindErrCode(t, body); got != 12 {
			t.Errorf("code = %d, want 12", got)
		}
	})
}

// TestBlindSecondAnswer checks that a second answer to one request is refused with
// ErrAlreadyAnswered and never mixed into what the client gets, and that SetHeader after
// the answer changes nothing.
func TestBlindSecondAnswer(t *testing.T) {
	tests := []struct {
		name       string
		giveSecond func(c *httpserver.Ctx) error
	}{
		{"json twice", func(c *httpserver.Ctx) error { return c.JSON(200, "second"+blindSecret) }},
		{"page after json", func(c *httpserver.Ctx) error { return c.Page([]string{"second" + blindSecret}, "") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			var secondErr error
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
				if err := c.JSON(200, "first"); err != nil {
					return err
				}
				secondErr = tt.giveSecond(c)
				return secondErr
			})
			_, body := blindSend(t, srv, blindReq("GET", "/x", ""))
			if !fault.Is(secondErr, httpserver.ErrAlreadyAnswered) {
				t.Errorf("second answer's error = %v, want ErrAlreadyAnswered", secondErr)
			}
			env := blindEnvelope(t, body)
			blindNoLeak(t, body, blindSecret, "90113")
			if string(env["error"]) != "null" {
				if got := blindErrCode(t, body); got != 12 {
					t.Errorf("code = %d, want 12", got)
				}
			}
		})
	}

	t.Run("SetHeader before and after the answer", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{})
		srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
			c.SetHeader("X-Blind-Early", "1")
			err := c.JSON(200, "ok")
			c.SetHeader("X-Blind-Late", "1")
			return err
		})
		resp, _ := blindSend(t, srv, blindReq("GET", "/x", ""))
		if resp.Header.Get("X-Blind-Early") != "1" {
			t.Error("a header set before the answer is missing")
		}
		if resp.Header.Get("X-Blind-Late") != "" {
			t.Error("a header set after the answer reached the client")
		}
	})
}

// TestBlindRoutingMisses checks that unknown routes, wrong methods and unclean paths are
// answered with the 90101 envelope: never 405, never a redirect.
func TestBlindRoutingMisses(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	r := srv.Group("/api")
	r.Get("/x", func(c *httpserver.Ctx) error { return c.JSON(200, "x") })
	r.Get("/a/x", func(c *httpserver.Ctx) error { return c.JSON(200, "ax") })

	tests := []struct {
		name         string
		giveMethod   string
		givePath     string
		wantNotFound bool // a 404 is promised; otherwise only "no redirect"
	}{
		{"unknown path", "GET", "/api/nope", true},
		{"unknown path with markup", "GET", "/api/<script>" + blindSecret, true},
		{"root", "GET", "/", true},
		{"wrong method POST", "POST", "/api/x", true},
		{"wrong method PUT", "PUT", "/api/x", true},
		{"wrong method DELETE", "DELETE", "/api/x", true},
		{"wrong method PATCH", "PATCH", "/api/x", true},
		{"POST to /ready", "POST", "/ready", true},
		{"double slash", "GET", "/api//x", true},
		{"dot segment", "GET", "/api/./x", true},
		{"dot-dot segment", "GET", "/api/a/../x", true},
		{"trailing slash", "GET", "/api/x/", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := blindSend(t, srv, blindReq(tt.giveMethod, tt.givePath, ""))
			if resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.Header.Get("Location") != "" {
				t.Fatalf("status = %d, Location %q: a redirect", resp.StatusCode, resp.Header.Get("Location"))
			}
			if resp.StatusCode == 405 || resp.Header.Get("Allow") != "" {
				t.Errorf("status = %d, Allow %q: never 405", resp.StatusCode, resp.Header.Get("Allow"))
			}
			if !tt.wantNotFound {
				return
			}
			if resp.StatusCode != 404 {
				t.Errorf("status = %d, want 404", resp.StatusCode)
			}
			if got := blindErrCode(t, body); got != 90101 {
				t.Errorf("code = %d, want 90101", got)
			}
			// method and path are context pairs for the log, not text for the client.
			blindNoLeak(t, body, "<script>", blindSecret)
		})
	}
}

// TestBlindEngineRefusals checks the requests the engine refuses before the chain: they are
// plain text, never quote the request, and are not logged. A header just under 64 KiB must
// still reach the handler.
func TestBlindEngineRefusals(t *testing.T) {
	logs := &blindLogBuf{}
	srv, err := httpserver.New(httpserver.Config{}, blindLogger(t, logs))
	if err != nil {
		t.Fatal(err)
	}
	srv.Group("").Get("/x", func(c *httpserver.Ctx) error { return c.JSON(200, len(c.Header("X-Big"))) })

	t.Run("unknown method is 501 plain text", func(t *testing.T) {
		before := len(logs.lines())
		resp, body := blindSend(t, srv, blindReq("BREW", "/x"+blindSecret, ""))
		if resp.StatusCode != 501 {
			t.Errorf("status = %d, want 501", resp.StatusCode)
		}
		blindNoLeak(t, body, "BREW", blindSecret)
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
			t.Errorf("an engine refusal is an envelope: %s", body)
		}
		time.Sleep(100 * time.Millisecond)
		if after := len(logs.lines()); after != before {
			t.Errorf("an engine refusal was logged: %d new lines", after-before)
		}
	})
	t.Run("header under 64 KiB is served", func(t *testing.T) {
		big := strings.Repeat("a", 60*1024)
		resp, body := blindSend(t, srv, blindReq("GET", "/x", "", "X-Big", big))
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d, want 200 for headers under 64 KiB", resp.StatusCode)
		}
		env := blindEnvelope(t, body)
		if string(env["data"]) != strconv.Itoa(len(big)) {
			t.Errorf("handler saw a header of %s bytes, want %d", env["data"], len(big))
		}
	})
	t.Run("header over 64 KiB is refused without quoting it", func(t *testing.T) {
		big := blindSecret + strings.Repeat("b", 70*1024)
		resp, err := srv.Test(blindReq("GET", "/x", "", "X-Big", big))
		if err != nil {
			return // the in-memory transport may report it as an error; it was refused either way
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 431 {
			t.Errorf("status = %d, want 431", resp.StatusCode)
		}
		blindNoLeak(t, body, blindSecret)
	})
}

// TestBlindDecodeRefusals checks every kind of malformed body: each is ErrInvalidBody with
// exactly one entry in Fields, answered 400 with 90102, and no value of the body reaches the
// client or the log.
func TestBlindDecodeRefusals(t *testing.T) {
	s := blindSecret
	tests := []struct {
		name            string
		giveContentType string // "-" sends none
		giveBody        string
	}{
		{"text/plain", "text/plain", `{"name":"` + s + `"}`},
		{"no content type", "-", `{"name":"` + s + `"}`},
		{"form", "application/x-www-form-urlencoded", `name=` + s},
		{"json lookalike", "application/jsonx", `{"name":"` + s + `"}`},
		{"problem json", "application/problem+json", `{"name":"` + s + `"}`},
		{"empty body", "application/json", ``},
		{"whitespace body", "application/json", "  \n\t "},
		{"null", "application/json", `null`},
		{"null with spaces", "application/json", " null \n"},
		{"truncated", "application/json", `{"name":"` + s},
		{"truncated object", "application/json", `{"name":"` + s + `",`},
		{"bad syntax", "application/json", `{"name": ` + s + `}`},
		{"single quotes", "application/json", `{'name':'` + s + `'}`},
		{"unknown field", "application/json", `{"zzz":"` + s + `"}`},
		{"unknown nested field", "application/json", `{"bill":{"zzz":"` + s + `"}}`},
		{"second value", "application/json", `{"name":"a"}{"name":"` + s + `"}`},
		{"trailing garbage", "application/json", `{"name":"a"} ` + s},
		{"wrong type", "application/json", `{"age":"` + s + `"}`},
		{"array instead of object", "application/json", `["` + s + `"]`},
		{"number overflow", "application/json", `{"age":999999999999999999999999}`},
		{"string instead of object", "application/json", `"` + s + `"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &blindLogBuf{}
			srv, err := httpserver.New(httpserver.Config{}, blindLogger(t, logs))
			if err != nil {
				t.Fatal(err)
			}
			var got error
			ran := false
			srv.Group("").Post("/orders", func(c *httpserver.Ctx) error {
				ran = true
				var in blindOrder
				got = c.Decode(&in)
				if got != nil {
					return got
				}
				return c.JSON(200, in)
			})
			req := blindReq("POST", "/orders", "")
			req.Body = io.NopCloser(strings.NewReader(tt.giveBody))
			req.ContentLength = int64(len(tt.giveBody))
			if tt.giveContentType != "-" {
				req.Header.Set("Content-Type", tt.giveContentType)
			}
			resp, body := blindSend(t, srv, req)
			if !ran {
				t.Fatal("handler did not run")
			}
			if !fault.Is(got, httpserver.ErrInvalidBody) {
				t.Errorf("Decode error = %v, want ErrInvalidBody", got)
			} else if n := len(fault.FieldsOf(got)); n != 1 {
				t.Errorf("Decode error has %d Fields entries, want 1: %v", n, fault.FieldsOf(got))
			}
			if resp.StatusCode != 400 {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
			if code := blindErrCode(t, body); code != 90102 {
				t.Errorf("code = %d, want 90102", code)
			}
			blindNoLeak(t, body, s)
			if got != nil && strings.Contains(got.Error(), s) {
				t.Errorf("Decode error's text holds a body value: %v", got)
			}
			time.Sleep(20 * time.Millisecond) // the log line is written after the answer
			if strings.Contains(logs.String(), s) {
				t.Errorf("the log holds a body value: %s", logs.String())
			}
		})
	}
}

// TestBlindDecodeAccepts checks the bodies Decode must take: media type parameters (even
// malformed ones), repeated keys (the last wins), names that differ only in case, and
// whitespace after the value.
func TestBlindDecodeAccepts(t *testing.T) {
	tests := []struct {
		name            string
		giveContentType string
		giveBody        string
		wantName        string
	}{
		{"charset parameter", "application/json; charset=utf-8", `{"name":"a"}`, "a"},
		{"malformed parameter", "application/json; charset", `{"name":"a"}`, "a"},
		{"garbage parameters", "application/json;;=;x", `{"name":"a"}`, "a"},
		{"repeated key keeps the last", "application/json", `{"name":"first","name":"last"}`, "last"},
		{"name in another case", "application/json", `{"NAME":"upper"}`, "upper"},
		{"trailing whitespace", "application/json", "{\"name\":\"a\"}\n\t \r\n", "a"},
		{"nested value struct", "application/json", `{"name":"n","bill":{"city":"c"}}`, "n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Post("/orders", func(c *httpserver.Ctx) error {
				var in blindOrder
				if err := c.Decode(&in); err != nil {
					return err
				}
				return c.JSON(200, in.Name)
			})
			req := blindReq("POST", "/orders", tt.giveBody, "Content-Type", tt.giveContentType)
			resp, body := blindSend(t, srv, req)
			if resp.StatusCode != 200 {
				t.Fatalf("status = %d, want 200; body %s", resp.StatusCode, body)
			}
			env := blindEnvelope(t, body)
			if string(env["data"]) != strconv.Quote(tt.wantName) {
				t.Errorf("decoded name = %s, want %q", env["data"], tt.wantName)
			}
		})
	}
}

// TestBlindBodyLimit checks Config.BodyLimit: a body of exactly the limit is read, one byte
// more is a 400 with 90102 and maxBytes (never 413), chunked or not, and a body far past the
// limit plus 256 KiB is refused by the engine, which Test reports as an error.
func TestBlindBodyLimit(t *testing.T) {
	const limit = 1024
	newSrv := func(t *testing.T) *httpserver.Server {
		srv := blindServer(t, httpserver.Config{BodyLimit: limit})
		srv.Group("").Post("/orders", func(c *httpserver.Ctx) error {
			var in blindOrder
			if err := c.Decode(&in); err != nil {
				return err
			}
			return c.JSON(200, len(in.Name))
		})
		return srv
	}
	bodyOf := func(n int) string {
		head, tail := `{"name":"`, `"}`
		return head + strings.Repeat("x", n-len(head)-len(tail)) + tail
	}

	t.Run("exactly the limit", func(t *testing.T) {
		resp, body := blindSend(t, newSrv(t), blindReq("POST", "/orders", bodyOf(limit)))
		if resp.StatusCode != 200 {
			t.Errorf("status = %d, want 200 for a body of exactly BodyLimit; %s", resp.StatusCode, body)
		}
	})
	t.Run("one byte over", func(t *testing.T) {
		resp, body := blindSend(t, newSrv(t), blindReq("POST", "/orders", bodyOf(limit+1)))
		if resp.StatusCode != 400 {
			t.Errorf("status = %d, want 400", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 90102 {
			t.Errorf("code = %d, want 90102", code)
		}
		if !bytes.Contains(body, []byte("maxBytes")) || !bytes.Contains(body, []byte(strconv.Itoa(limit))) {
			t.Errorf("answer lacks metadata maxBytes=%d: %s", limit, body)
		}
	})
	t.Run("chunked over the limit", func(t *testing.T) {
		req := blindReq("POST", "/orders", "")
		req.Body = io.NopCloser(strings.NewReader(bodyOf(4 * limit)))
		req.ContentLength = -1
		req.TransferEncoding = []string{"chunked"}
		req.Header.Set("Content-Type", "application/json")
		resp, body := blindSend(t, newSrv(t), req)
		if resp.StatusCode != 400 {
			t.Errorf("status = %d, want 400", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 90102 {
			t.Errorf("code = %d, want 90102", code)
		}
	})
	t.Run("inside the engine margin is answered", func(t *testing.T) {
		resp, body := blindSend(t, newSrv(t), blindReq("POST", "/orders", bodyOf(limit+100*1024)))
		if resp.StatusCode != 400 {
			t.Errorf("status = %d, want 400", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 90102 {
			t.Errorf("code = %d, want 90102", code)
		}
	})
	// The engine's refusal comes before routing: a huge body sent to a missing path is that
	// refusal (a Test error), never a 404 envelope.
	t.Run("past the engine margin to a missing path", func(t *testing.T) {
		resp, err := newSrv(t).Test(blindReq("POST", "/nope", bodyOf(limit+256*1024+64*1024)))
		if err == nil {
			resp.Body.Close()
			t.Errorf("Test = status %d and no error, want the engine's refusal before routing", resp.StatusCode)
		}
	})
	t.Run("past the engine margin is a Test error", func(t *testing.T) {
		resp, err := newSrv(t).Test(blindReq("POST", "/orders", bodyOf(limit+256*1024+64*1024)))
		if err == nil {
			resp.Body.Close()
			t.Errorf("Test = status %d and no error, want an error for a body past BodyLimit + 256 KiB", resp.StatusCode)
		}
	})
}

type blindSku string

func (s *blindSku) UnmarshalJSON(b []byte) error {
	if string(b) != `"ok"` {
		return fault.New(blindInvalidSku)
	}
	*s = "ok"
	return nil
}

type blindColor string

func (c *blindColor) UnmarshalText(b []byte) error {
	if string(b) != "red" {
		return fault.New(blindInvalidColor)
	}
	*c = "red"
	return nil
}

type blindItem struct {
	Sku   blindSku   `json:"sku"`
	Color blindColor `json:"color"`
}

// TestBlindDecodeDomainFault checks that a fault a field's own UnmarshalJSON or
// UnmarshalText returns is passed on as it is, so a domain type's validation reaches the
// client with its own code instead of a generic 90102.
func TestBlindDecodeDomainFault(t *testing.T) {
	tests := []struct {
		name     string
		giveBody string
		wantCode fault.Code
	}{
		{"UnmarshalJSON", `{"sku":"nope"}`, blindInvalidSku},
		{"UnmarshalText", `{"sku":"ok","color":"blue"}`, blindInvalidColor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			var got error
			srv.Group("").Post("/items", func(c *httpserver.Ctx) error {
				var in blindItem
				got = c.Decode(&in)
				if got != nil {
					return got
				}
				return c.JSON(200, in)
			})
			resp, body := blindSend(t, srv, blindReq("POST", "/items", tt.giveBody))
			if fault.CodeOf(got) != tt.wantCode {
				t.Errorf("Decode error's code = %v, want %v (passed on as it is)", fault.CodeOf(got), tt.wantCode)
			}
			if resp.StatusCode != 400 {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
			if code := blindErrCode(t, body); code != tt.wantCode.Number() {
				t.Errorf("code = %d, want %d", code, tt.wantCode.Number())
			}
		})
	}
}

// TestBlindRequestAccessors checks Param (percent-decoded), Query (first value), QueryInt
// (default, integers, and ErrInvalidParameter with "Not an integer"), Method and Header.
func TestBlindRequestAccessors(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	r := srv.Group("/api")
	r.Get("/items/{id}/parts/{part}", func(c *httpserver.Ctx) error {
		return c.JSON(200, map[string]string{
			"id": c.Param("id"), "part": c.Param("part"), "none": c.Param("none"),
			"q": c.Query("q"), "absent": c.Query("absent"),
			"method": c.Method(), "header": c.Header("x-blind-header"),
		})
	})
	var intErr error
	r.Get("/n", func(c *httpserver.Ctx) error {
		n, err := c.QueryInt("n", 7)
		intErr = err
		if err != nil {
			return err
		}
		return c.JSON(200, n)
	})

	t.Run("params, query, method, header", func(t *testing.T) {
		req := blindReq("GET", "/api/items/a%20b/parts/x%3Fy?q=1&q=2", "", "X-Blind-Header", "hv")
		resp, body := blindSend(t, srv, req)
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d; %s", resp.StatusCode, body)
		}
		var got map[string]string
		if err := json.Unmarshal(blindEnvelope(t, body)["data"], &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"id": "a b", "part": "x?y", "none": "", "q": "1", "absent": "",
			"method": "GET", "header": "hv",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("accessors = %v, want %v", got, want)
		}
	})

	tests := []struct {
		name       string
		giveQuery  string
		wantStatus int
		wantN      int
	}{
		{"absent", "", 200, 7},
		{"empty", "?n=", 200, 7},
		{"positive", "?n=12", 200, 12},
		{"negative", "?n=-3", 200, -3},
		{"zero", "?n=0", 200, 0},
		{"first of two", "?n=5&n=9", 200, 5},
		{"letters", "?n=abc", 400, 0},
		{"decimal", "?n=1.5", 400, 0},
		{"trailing letters", "?n=12abc", 400, 0},
		{"overflow", "?n=99999999999999999999999", 400, 0},
	}
	for _, tt := range tests {
		t.Run("QueryInt "+tt.name, func(t *testing.T) {
			intErr = nil
			resp, body := blindSend(t, srv, blindReq("GET", "/api/n"+tt.giveQuery, ""))
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d; %s", resp.StatusCode, tt.wantStatus, body)
			}
			if tt.wantStatus == 200 {
				if string(blindEnvelope(t, body)["data"]) != strconv.Itoa(tt.wantN) {
					t.Errorf("n = %s, want %d", blindEnvelope(t, body)["data"], tt.wantN)
				}
				return
			}
			if code := blindErrCode(t, body); code != 90103 {
				t.Errorf("code = %d, want 90103", code)
			}
			if !fault.Is(intErr, httpserver.ErrInvalidParameter) {
				t.Errorf("QueryInt error = %v, want ErrInvalidParameter", intErr)
			}
			if f := fault.FieldsOf(intErr); f["n"] != "Not an integer" {
				t.Errorf("QueryInt Fields = %v, want n: Not an integer", f)
			}
		})
	}
}

// TestBlindUpdateMask checks that UpdateMask zeroes every field the mask does not name,
// keeps a nil pointer nil while covering a path under it, and refuses a bad mask with
// fieldmask's client-visible 91601.
func TestBlindUpdateMask(t *testing.T) {
	full := `{"name":"n","age":5,"bill":{"city":"c","zip":"z"},"ship":{"city":"sc","zip":"sz"}}`
	tests := []struct {
		name       string
		giveMask   string
		giveBody   string
		wantStatus int
		want       blindOrder
		wantCovers bool // Covers("ship.city")
	}{
		{"one top field", "name", full, 200, blindOrder{Name: "n"}, false},
		{"two top fields", "name,age", full, 200, blindOrder{Name: "n", Age: 5}, false},
		{"nested value field", "bill.city", full, 200, blindOrder{Bill: blindAddress{City: "c"}}, false},
		{"whole value struct", "bill", full, 200, blindOrder{Bill: blindAddress{City: "c", Zip: "z"}}, false},
		{"nested pointer field", "ship.city", full, 200, blindOrder{Ship: &blindAddress{City: "sc"}}, true},
		{"path under an absent pointer", "name,ship.city", `{"name":"n","age":5}`, 200, blindOrder{Name: "n"}, true},
		{"unknown path", "nope", full, 400, blindOrder{}, false},
		{"unknown nested path", "bill.nope", full, 400, blindOrder{}, false},
		{"malformed path", "bill..city", full, 400, blindOrder{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{})
			srv.Group("").Patch("/orders/{id}", func(c *httpserver.Ctx) error {
				var in blindOrder
				if err := c.Decode(&in); err != nil {
					return err
				}
				m, err := c.UpdateMask(&in)
				if err != nil {
					return err
				}
				return c.JSON(200, map[string]any{"order": in, "covers": m.Covers("ship.city")})
			})
			resp, body := blindSend(t, srv, blindReq("PATCH", "/orders/1?updateMask="+tt.giveMask, tt.giveBody))
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d; %s", resp.StatusCode, tt.wantStatus, body)
			}
			if tt.wantStatus != 200 {
				if code := blindErrCode(t, body); code != 91601 {
					t.Errorf("code = %d, want 91601", code)
				}
				return
			}
			var got struct {
				Order  blindOrder `json:"order"`
				Covers bool       `json:"covers"`
			}
			if err := json.Unmarshal(blindEnvelope(t, body)["data"], &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Order, tt.want) {
				t.Errorf("masked = %+v (ship %+v), want %+v (ship %+v)", got.Order, got.Order.Ship, tt.want, tt.want.Ship)
			}
			if got.Covers != tt.wantCovers {
				t.Errorf("Covers(ship.city) = %v, want %v", got.Covers, tt.wantCovers)
			}
		})
	}
}

// blindUser is a principal whose Can reads through its pointer, as a real user type does:
// calling it on a typed nil panics, so a guard that does is caught.
type blindUser struct {
	name  string
	perms map[string]bool
}

func (u *blindUser) Can(p string) bool { return u.perms[p] }

// blindPermSet is a principal that is a map: a nil one must count as no principal.
type blindPermSet map[string]bool

func (s blindPermSet) Can(p string) bool { return s[p] }

// blindAuthenticator reads X-Blind-User, so each test picks its caller with one header.
func blindAuthenticator(calls *int, mu *sync.Mutex) httpserver.Authenticator {
	return func(c *httpserver.Ctx) (httpserver.Principal, error) {
		if mu != nil {
			mu.Lock()
			*calls++
			mu.Unlock()
		}
		switch v := c.Header("X-Blind-User"); {
		case v == "":
			return nil, nil
		case v == "typednil":
			var u *blindUser
			return u, nil
		case v == "nilmap":
			var s blindPermSet
			return s, nil
		case v == "bad":
			return nil, fault.New(blindUnauth, "token", blindSecret)
		case v == "plainerr":
			return nil, errors.New("token store " + blindSecret)
		default:
			return &blindUser{name: v, perms: map[string]bool{"orders.read": true}}, nil
		}
	}
}

// TestBlindGuards checks Authenticated and Require for every kind of caller: anonymous,
// granted, not granted, a typed nil (which must count as anonymous, not crash), and a bad
// credential (the project's own Unauthenticated fault, on any matched route).
func TestBlindGuards(t *testing.T) {
	srv := blindServer(t, httpserver.Config{}, httpserver.WithAuthenticator(blindAuthenticator(nil, nil)))
	r := srv.Group("")
	who := func(c *httpserver.Ctx) error {
		p := c.Principal()
		if p == nil {
			return c.JSON(200, "anonymous")
		}
		u, ok := p.(*blindUser)
		if !ok {
			return c.JSON(200, fmt.Sprintf("other %T", p))
		}
		return c.JSON(200, u.name)
	}
	r.Get("/open", who)
	r.Get("/auth", who, httpserver.Authenticated())
	r.Get("/read", who, httpserver.Require("orders.read"))
	r.Get("/delete", who, httpserver.Require("orders.delete"))

	tests := []struct {
		giveUser   string
		givePath   string
		wantStatus int
		wantCode   int
		wantData   string
	}{
		{"", "/open", 200, 0, "anonymous"},
		{"", "/auth", 401, 90104, ""},
		{"", "/read", 401, 90104, ""},
		{"", "/delete", 401, 90104, ""},
		{"ana", "/open", 200, 0, "ana"},
		{"ana", "/auth", 200, 0, "ana"},
		{"ana", "/read", 200, 0, "ana"},
		{"ana", "/delete", 403, 90105, ""},
		{"typednil", "/open", 200, 0, "anonymous"},
		{"typednil", "/auth", 401, 90104, ""},
		{"typednil", "/read", 401, 90104, ""},
		{"nilmap", "/open", 200, 0, "anonymous"},
		{"nilmap", "/auth", 401, 90104, ""},
		{"nilmap", "/delete", 401, 90104, ""},
		{"bad", "/open", 401, 39905, ""},
		{"bad", "/auth", 401, 39905, ""},
		{"plainerr", "/open", 500, 12, ""},
	}
	for _, tt := range tests {
		t.Run(tt.giveUser+tt.givePath, func(t *testing.T) {
			resp, body := blindSend(t, srv, blindReq("GET", tt.givePath, "", "X-Blind-User", tt.giveUser))
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d; %s", resp.StatusCode, tt.wantStatus, body)
			}
			blindNoLeak(t, body, blindSecret)
			if tt.wantCode != 0 {
				if code := blindErrCode(t, body); code != tt.wantCode {
					t.Errorf("code = %d, want %d", code, tt.wantCode)
				}
				return
			}
			if got := string(blindEnvelope(t, body)["data"]); got != strconv.Quote(tt.wantData) {
				t.Errorf("principal = %s, want %q", got, tt.wantData)
			}
		})
	}
}

// TestBlindAuthenticatorScope checks that the Authenticator runs only for matched project
// routes (not for a miss, nor for /ready), and before the groups' middleware.
func TestBlindAuthenticatorScope(t *testing.T) {
	var calls int
	var mu sync.Mutex
	srv := blindServer(t, httpserver.Config{}, httpserver.WithAuthenticator(blindAuthenticator(&calls, &mu)))
	var seenInMiddleware httpserver.Principal
	mw := func(next httpserver.Handler) httpserver.Handler {
		return func(c *httpserver.Ctx) error {
			seenInMiddleware = c.Principal()
			return next(c)
		}
	}
	srv.Group("/api", mw).Get("/x", func(c *httpserver.Ctx) error { return c.JSON(200, "x") })

	count := func() int { mu.Lock(); defer mu.Unlock(); return calls }

	t.Run("not run for an unmatched route", func(t *testing.T) {
		before := count()
		resp, body := blindSend(t, srv, blindReq("GET", "/api/nope", "", "X-Blind-User", "bad"))
		if resp.StatusCode != 404 {
			t.Errorf("status = %d, want 404 (a bad credential on a miss is still a miss)", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 90101 {
			t.Errorf("code = %d, want 90101", code)
		}
		if count() != before {
			t.Error("the Authenticator ran for an unmatched route")
		}
	})
	t.Run("not run for /ready", func(t *testing.T) {
		before := count()
		resp, _ := blindSend(t, srv, blindReq("GET", "/ready", "", "X-Blind-User", "bad"))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			t.Errorf("status = %d, want 2xx", resp.StatusCode)
		}
		if count() != before {
			t.Error("the Authenticator ran for /ready")
		}
	})
	t.Run("runs before group middleware", func(t *testing.T) {
		seenInMiddleware = nil
		resp, _ := blindSend(t, srv, blindReq("GET", "/api/x", "", "X-Blind-User", "ana"))
		if resp.StatusCode != 200 {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if u, ok := seenInMiddleware.(*blindUser); !ok || u.name != "ana" {
			t.Errorf("middleware saw principal %v, want ana", seenInMiddleware)
		}
	})
}

// TestBlindMiddlewareOrder checks that the first middleware given runs outermost: outer
// group, inner group, route, handler; and that an error from a middleware stops the chain
// and is answered by its fault.
func TestBlindMiddlewareOrder(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	var order []string
	mark := func(name string) httpserver.Middleware {
		return func(next httpserver.Handler) httpserver.Handler {
			return func(c *httpserver.Ctx) error {
				order = append(order, name+">")
				err := next(c)
				order = append(order, "<"+name)
				return err
			}
		}
	}
	deny := func(next httpserver.Handler) httpserver.Handler {
		return func(c *httpserver.Ctx) error { return fault.New(blindDenied) }
	}
	handlerRan := false
	h := func(c *httpserver.Ctx) error {
		handlerRan = true
		order = append(order, "h")
		return c.JSON(200, "ok")
	}
	inner := srv.Group("/api", mark("A"), mark("B")).Group("/v1", mark("C"))
	inner.Get("/x", h, mark("D"), mark("E"))
	inner.Get("/denied", h, deny)

	_, _ = blindSend(t, srv, blindReq("GET", "/api/v1/x", ""))
	want := []string{"A>", "B>", "C>", "D>", "E>", "h", "<E", "<D", "<C", "<B", "<A"}
	if !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}

	handlerRan = false
	resp, body := blindSend(t, srv, blindReq("GET", "/api/v1/denied", ""))
	if handlerRan {
		t.Error("the handler ran after its middleware refused the request")
	}
	if resp.StatusCode != 403 {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
	if code := blindErrCode(t, body); code != 39906 {
		t.Errorf("code = %d, want 39906", code)
	}
}

// TestBlindCrossOriginWrites checks the refusal of a cross-site write: by Sec-Fetch-Site, or
// without it by Origin against Host; listed origins and same-origin writes pass; reads are
// never refused; and the refusal comes before routing and before the handler.
func TestBlindCrossOriginWrites(t *testing.T) {
	tests := []struct {
		name        string
		giveMethod  string
		givePath    string
		giveHeaders []string
		wantRefuse  bool
	}{
		{"cross-site POST", "POST", "/api/x", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, true},
		{"cross-site PUT", "PUT", "/api/x", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, true},
		{"cross-site PATCH", "PATCH", "/api/x", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, true},
		{"cross-site DELETE", "DELETE", "/api/x", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, true},
		{"unlisted Origin without Sec-Fetch-Site", "POST", "/api/x", []string{"Origin", blindUnlistedOrigin}, true},
		{"null Origin", "POST", "/api/x", []string{"Origin", "null", "Sec-Fetch-Site", "cross-site"}, true},
		{"listed origin as a prefix", "POST", "/api/x", []string{"Origin", blindListedOrigin + ".evil.example"}, true},
		{"listed origin on another scheme", "POST", "/api/x", []string{"Origin", "http://app.example"}, true},
		{"cross-site write to a missing route", "POST", "/api/nope", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, true},
		{"listed origin", "POST", "/api/x", []string{"Origin", blindListedOrigin, "Sec-Fetch-Site", "cross-site"}, false},
		{"listed origin without Sec-Fetch-Site", "POST", "/api/x", []string{"Origin", blindListedOrigin}, false},
		{"same origin by Host", "POST", "/api/x", []string{"Origin", "http://" + blindHost}, false},
		{"same-origin fetch", "POST", "/api/x", []string{"Origin", "http://" + blindHost, "Sec-Fetch-Site", "same-origin"}, false},
		{"no browser headers", "POST", "/api/x", nil, false},
		{"cross-site read", "GET", "/api/x", []string{"Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := blindServer(t, httpserver.Config{Origins: []string{blindListedOrigin}})
			ran := false
			h := func(c *httpserver.Ctx) error { ran = true; return c.JSON(200, "ok") }
			r := srv.Group("/api")
			for _, m := range []func(string, httpserver.Handler, ...httpserver.Middleware){r.Get, r.Post, r.Put, r.Patch, r.Delete} {
				m("/x", h)
			}
			resp, body := blindSend(t, srv, blindReq(tt.giveMethod, tt.givePath, "", tt.giveHeaders...))
			if !tt.wantRefuse {
				if resp.StatusCode != 200 || !ran {
					t.Errorf("status = %d, handler ran %v; want 200 and the handler run; %s", resp.StatusCode, ran, body)
				}
				return
			}
			if ran {
				t.Error("the handler ran for a refused cross-site write")
			}
			if resp.StatusCode != 403 {
				t.Errorf("status = %d, want 403", resp.StatusCode)
			}
			if code := blindErrCode(t, body); code != 90106 {
				t.Errorf("code = %d, want 90106", code)
			}
			if acao := resp.Header.Get("Access-Control-Allow-Origin"); acao != "" {
				t.Errorf("a refused write allows origin %q", acao)
			}
		})
	}
}

// TestBlindCORSHeaders checks CORS for reads and preflights: a listed origin is allowed by
// its exact value (never "*"), an unlisted one is not allowed at all, and a handler's own
// Vary is added to the chain's instead of replacing it.
func TestBlindCORSHeaders(t *testing.T) {
	srv := blindServer(t, httpserver.Config{Origins: []string{blindListedOrigin}})
	r := srv.Group("/api")
	r.Get("/plain", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })
	r.Get("/vary", func(c *httpserver.Ctx) error {
		c.SetHeader("Vary", "X-Blind-Vary")
		return c.JSON(200, "ok")
	})
	r.Post("/plain", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })

	t.Run("listed origin read", func(t *testing.T) {
		resp, _ := blindSend(t, srv, blindReq("GET", "/api/plain", "", "Origin", blindListedOrigin, "Sec-Fetch-Site", "cross-site"))
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != blindListedOrigin {
			t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, blindListedOrigin)
		}
	})
	t.Run("unlisted origin read", func(t *testing.T) {
		resp, _ := blindSend(t, srv, blindReq("GET", "/api/plain", "", "Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site"))
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin = %q for an unlisted origin", got)
		}
		if got := resp.Header.Get("Access-Control-Allow-Credentials"); got != "" {
			t.Errorf("Access-Control-Allow-Credentials = %q for an unlisted origin", got)
		}
	})
	t.Run("listed origin preflight", func(t *testing.T) {
		resp, _ := blindSend(t, srv, blindReq("OPTIONS", "/api/plain", "",
			"Origin", blindListedOrigin, "Access-Control-Request-Method", "POST", "Sec-Fetch-Site", "cross-site"))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			t.Errorf("preflight status = %d, want 2xx", resp.StatusCode)
		}
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != blindListedOrigin {
			t.Errorf("preflight Access-Control-Allow-Origin = %q, want %q", got, blindListedOrigin)
		}
	})
	t.Run("unlisted origin preflight", func(t *testing.T) {
		resp, _ := blindSend(t, srv, blindReq("OPTIONS", "/api/plain", "",
			"Origin", blindUnlistedOrigin, "Access-Control-Request-Method", "POST", "Sec-Fetch-Site", "cross-site"))
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("preflight Access-Control-Allow-Origin = %q for an unlisted origin", got)
		}
	})
	t.Run("handler Vary is added to the chain's", func(t *testing.T) {
		tokens := func(resp *http.Response) map[string]bool {
			set := map[string]bool{}
			for _, line := range resp.Header.Values("Vary") {
				for _, tok := range strings.Split(line, ",") {
					if tok = strings.ToLower(strings.TrimSpace(tok)); tok != "" {
						set[tok] = true
					}
				}
			}
			return set
		}
		plain, _ := blindSend(t, srv, blindReq("GET", "/api/plain", "", "Origin", blindListedOrigin))
		vary, _ := blindSend(t, srv, blindReq("GET", "/api/vary", "", "Origin", blindListedOrigin))
		want := tokens(plain)
		if len(want) == 0 {
			t.Fatal("a CORS answer has no Vary of the chain's own, so nothing here can be dropped")
		}
		got := tokens(vary)
		want["x-blind-vary"] = true
		for tok := range want {
			if !got[tok] {
				t.Errorf("Vary lacks %q: got %v, want at least %v", tok, blindKeys(got), blindKeys(want))
			}
		}
	})
}

// blindKeys lists a set for a failure message.
func blindKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// blindEdgeCase is one path through the chain that must carry the security headers and a
// request ID like any other answer.
type blindEdgeCase struct {
	name    string
	giveReq func() *http.Request
}

// blindEdge is a server with one route for each way a request can end, and the requests
// that reach each ending.
func blindEdge(t *testing.T) (*httpserver.Server, []blindEdgeCase) {
	t.Helper()
	srv := blindServer(t, httpserver.Config{Origins: []string{blindListedOrigin}, BodyLimit: 64},
		httpserver.WithAuthenticator(blindAuthenticator(nil, nil)),
		httpserver.WithReadyCheck("db", func(context.Context) error { return errors.New("down") }))
	r := srv.Group("/api")
	r.Get("/ok", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })
	r.Get("/expected", func(c *httpserver.Ctx) error { return fault.New(blindNotFound) })
	r.Get("/internal", func(c *httpserver.Ctx) error { return errors.New("x") })
	r.Get("/panic", func(c *httpserver.Ctx) error { panic("x") })
	r.Get("/badstatus", func(c *httpserver.Ctx) error { return c.JSON(418, "x") })
	r.Get("/guarded", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") }, httpserver.Authenticated())
	r.Post("/decode", func(c *httpserver.Ctx) error {
		var in blindOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})
	cases := []blindEdgeCase{
		{"ok", func() *http.Request { return blindReq("GET", "/api/ok", "") }},
		{"expected fault", func() *http.Request { return blindReq("GET", "/api/expected", "") }},
		{"internal error", func() *http.Request { return blindReq("GET", "/api/internal", "") }},
		{"panic", func() *http.Request { return blindReq("GET", "/api/panic", "") }},
		{"bad status panic", func() *http.Request { return blindReq("GET", "/api/badstatus", "") }},
		{"unauthenticated", func() *http.Request { return blindReq("GET", "/api/guarded", "") }},
		{"bad credential", func() *http.Request { return blindReq("GET", "/api/ok", "", "X-Blind-User", "bad") }},
		{"route not found", func() *http.Request { return blindReq("GET", "/api/nope", "") }},
		{"wrong method", func() *http.Request { return blindReq("DELETE", "/api/ok", "") }},
		{"bad json", func() *http.Request { return blindReq("POST", "/api/decode", `{"name":`) }},
		{"body over limit", func() *http.Request {
			return blindReq("POST", "/api/decode", `{"name":"`+strings.Repeat("x", 200)+`"}`)
		}},
		{"cross-site write", func() *http.Request {
			return blindReq("POST", "/api/decode", `{}`, "Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site")
		}},
		{"preflight", func() *http.Request {
			return blindReq("OPTIONS", "/api/decode", "", "Origin", blindListedOrigin, "Access-Control-Request-Method", "POST")
		}},
		{"not ready", func() *http.Request { return blindReq("GET", "/ready", "") }},
	}
	return srv, cases
}

// blindSecurityHeaders are the response headers a server sets for safety; which of them
// this one sets is its own choice, so the test takes them from a 200 answer and demands
// the same on every other ending.
var blindSecurityHeaders = []string{
	"X-Content-Type-Options", "X-Frame-Options", "Content-Security-Policy", "Referrer-Policy",
	"Strict-Transport-Security", "Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy",
	"Cross-Origin-Embedder-Policy", "Permissions-Policy", "X-Permitted-Cross-Domain-Policies",
}

// TestBlindSecurityHeadersOnEveryAnswer checks that the security headers of a 200 answer
// are on every other answer the chain gives, errors, panics, refusals and misses included.
func TestBlindSecurityHeadersOnEveryAnswer(t *testing.T) {
	srv, cases := blindEdge(t)
	base, _ := blindSend(t, srv, cases[0].giveReq())
	want := map[string]string{}
	for _, h := range blindSecurityHeaders {
		if v := base.Header.Get(h); v != "" {
			want[h] = v
		}
	}
	if len(want) == 0 {
		t.Fatalf("a 200 answer carries none of %v", blindSecurityHeaders)
	}
	for _, tt := range cases[1:] {
		t.Run(tt.name, func(t *testing.T) {
			resp, _ := blindSend(t, srv, tt.giveReq())
			for h, v := range want {
				if got := resp.Header.Get(h); got != v {
					t.Errorf("status %d: %s = %q, want %q", resp.StatusCode, h, got, v)
				}
			}
		})
	}
}

// TestBlindRequestIDs checks the generated request ID: on every answer, unique, equal to
// Ctx.CorrelationID, and never the one a client sends (a client must not pick log keys).
func TestBlindRequestIDs(t *testing.T) {
	srv, cases := blindEdge(t)
	srv.Group("/id").Get("/x", func(c *httpserver.Ctx) error { return c.JSON(200, c.CorrelationID()) })

	ids := map[string]string{}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.giveReq()
			req.Header.Set("X-Request-ID", "client-chosen-id")
			resp, _ := blindSend(t, srv, req)
			id := resp.Header.Get("X-Request-ID")
			if id == "" {
				t.Fatalf("status %d: no X-Request-ID", resp.StatusCode)
			}
			if id == "client-chosen-id" {
				t.Error("the client's X-Request-ID was echoed instead of a generated one")
			}
			if prev, dup := ids[id]; dup {
				t.Errorf("request ID %q repeats (also %s)", id, prev)
			}
			ids[id] = tt.name
		})
	}
	t.Run("equals CorrelationID", func(t *testing.T) {
		for i := 0; i < 20; i++ {
			resp, body := blindSend(t, srv, blindReq("GET", "/id/x", ""))
			id := resp.Header.Get("X-Request-ID")
			if got := string(blindEnvelope(t, body)["data"]); got != strconv.Quote(id) {
				t.Fatalf("CorrelationID = %s, X-Request-ID = %q", got, id)
			}
			if _, dup := ids[id]; dup {
				t.Fatalf("request ID %q repeats", id)
			}
			ids[id] = "id"
		}
	})
}

// TestBlindReadiness checks GET /ready: every check runs in the order given with a live
// request context, a failing check is a 503 with the Unavailable kind's code and nothing of
// the check's error, and a server with no checks is ready.
func TestBlindReadiness(t *testing.T) {
	t.Run("no checks", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{})
		resp, body := blindSend(t, srv, blindReq("GET", "/ready", ""))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			t.Errorf("status = %d, want 2xx", resp.StatusCode)
		}
		if env := blindEnvelope(t, body); string(env["error"]) != "null" {
			t.Errorf("error = %s, want null", env["error"])
		}
	})
	t.Run("checks run in order", func(t *testing.T) {
		var order []string
		var ctxOK bool
		check := func(name string) func(context.Context) error {
			return func(ctx context.Context) error {
				order = append(order, name)
				if ctx == nil || ctx.Err() != nil {
					return nil
				}
				if _, ok := ctx.Deadline(); ok {
					ctxOK = true
				}
				return nil
			}
		}
		srv := blindServer(t, httpserver.Config{},
			httpserver.WithReadyCheck("c1", check("c1")),
			httpserver.WithReadyCheck("c2", check("c2")),
			httpserver.WithReadyCheck("c3", check("c3")))
		for i := 0; i < 2; i++ {
			order = nil
			resp, _ := blindSend(t, srv, blindReq("GET", "/ready", ""))
			if resp.StatusCode < 200 || resp.StatusCode > 299 {
				t.Errorf("status = %d, want 2xx", resp.StatusCode)
			}
			if !reflect.DeepEqual(order, []string{"c1", "c2", "c3"}) {
				t.Errorf("checks ran %v, want [c1 c2 c3] on each request", order)
			}
		}
		if !ctxOK {
			t.Error("a check did not get the request's context (live, with the handler's deadline)")
		}
	})
	t.Run("a failing check", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{},
			httpserver.WithReadyCheck("first", func(context.Context) error { return nil }),
			httpserver.WithReadyCheck("blindchk"+blindSecret, func(context.Context) error {
				return errors.New("dial tcp 10.0.0.5:5432: " + blindSecret)
			}))
		resp, body := blindSend(t, srv, blindReq("GET", "/ready", ""))
		if resp.StatusCode != 503 {
			t.Errorf("status = %d, want 503", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 10 {
			t.Errorf("code = %d, want 10 (90107 reaches clients as its kind)", code)
		}
		blindNoLeak(t, body, blindSecret, "10.0.0.5", "90107")
	})
	t.Run("a check returning an expected fault is still not ready", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{},
			httpserver.WithReadyCheck("x", func(context.Context) error { return fault.New(blindNotFound) }))
		resp, body := blindSend(t, srv, blindReq("GET", "/ready", ""))
		if resp.StatusCode != 503 {
			t.Errorf("status = %d, want 503", resp.StatusCode)
		}
		if code := blindErrCode(t, body); code != 10 {
			t.Errorf("code = %d, want 10", code)
		}
	})
}

// TestBlindHandlerDeadline checks Ctx.Context: it ends on its own a little before
// WriteTimeout, and a handler that has answered nothing by then is a 504 whatever it
// returns, unless it returns an expected fault of its own.
func TestBlindHandlerDeadline(t *testing.T) {
	const writeTimeout = time.Second
	tests := []struct {
		name         string
		giveAnswered bool
		giveErr      func(ctx context.Context) error
		wantStatus   int
		wantCode     int
	}{
		{"returns ctx.Err", false, func(ctx context.Context) error { return ctx.Err() }, 504, 9},
		{"returns a wrapped ctx.Err", false, func(ctx context.Context) error { return fmt.Errorf("query: %w", ctx.Err()) }, 504, 9},
		{"returns nil", false, func(context.Context) error { return nil }, 504, 9},
		{"returns an internal error", false, func(context.Context) error { return errors.New(blindSecret) }, 504, 9},
		{"returns an expected fault", false, func(context.Context) error { return fault.New(blindNotFound) }, 404, 39901},
		{"answered before the deadline", true, func(context.Context) error { return nil }, 200, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := blindServer(t, httpserver.Config{WriteTimeout: writeTimeout})
			var hasDeadline, earlyEnough bool
			srv.Group("").Get("/slow", func(c *httpserver.Ctx) error {
				ctx := c.Context()
				start := time.Now()
				var deadline time.Time
				deadline, hasDeadline = ctx.Deadline()
				earlyEnough = deadline.Before(start.Add(writeTimeout))
				if tt.giveAnswered {
					if err := c.JSON(200, "early"); err != nil {
						return err
					}
				}
				select {
				case <-ctx.Done():
				case <-time.After(3 * writeTimeout):
				}
				return tt.giveErr(ctx)
			})
			resp, body := blindSend(t, srv, blindReq("GET", "/slow", ""))
			if !hasDeadline {
				t.Error("Ctx.Context has no deadline")
			} else if !earlyEnough {
				t.Errorf("Ctx.Context's deadline is not before WriteTimeout %v", writeTimeout)
			}
			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d; %s", resp.StatusCode, tt.wantStatus, body)
			}
			if tt.wantCode != 0 {
				if code := blindErrCode(t, body); code != tt.wantCode {
					t.Errorf("code = %d, want %d", code, tt.wantCode)
				}
			}
			blindNoLeak(t, body, blindSecret)
		})
	}
}

// TestBlindRequestContextNotSeen checks that req's own context does not reach the handler
// through Test: a cancelled test request must not cancel the handler's work.
func TestBlindRequestContextNotSeen(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
		if err := c.Context().Err(); err != nil {
			return err
		}
		return c.JSON(200, "alive")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := blindReq("GET", "/x", "").WithContext(ctx)
	resp, body := blindSend(t, srv, req)
	if resp.StatusCode != 200 {
		t.Errorf("status = %d, want 200: the handler saw req's cancelled context; %s", resp.StatusCode, body)
	}
}

// TestBlindOneLogLinePerRequest checks the request log: exactly one line per request,
// whatever happened, keyed by correlationID equal to X-Request-ID; and that neither the
// client's IP nor a body value is ever logged.
func TestBlindOneLogLinePerRequest(t *testing.T) {
	logs := &blindLogBuf{}
	srv, err := httpserver.New(httpserver.Config{TrustedProxies: []string{"192.0.2.1"}}, blindLogger(t, logs))
	if err != nil {
		t.Fatal(err)
	}
	r := srv.Group("")
	r.Get("/ok", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })
	r.Get("/fail", func(c *httpserver.Ctx) error { return fault.New(blindInternal) })
	r.Get("/panic", func(c *httpserver.Ctx) error { panic("p") })
	r.Get("/cancel", func(c *httpserver.Ctx) error { return fault.New(blindCanceled) })
	r.Post("/decode", func(c *httpserver.Ctx) error {
		var in blindOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})
	const ip = "198.51.100.77"
	tests := []struct {
		name    string
		giveReq *http.Request
	}{
		{"ok", blindReq("GET", "/ok", "", "X-Forwarded-For", ip)},
		{"internal", blindReq("GET", "/fail", "", "X-Forwarded-For", ip)},
		{"panic", blindReq("GET", "/panic", "", "X-Forwarded-For", ip)},
		{"miss", blindReq("GET", "/nope", "", "X-Forwarded-For", ip)},
		{"canceled", blindReq("GET", "/cancel", "", "X-Forwarded-For", ip)},
		{"decode refusal", blindReq("POST", "/decode", `{"age":"`+blindSecret+`"}`, "X-Forwarded-For", ip)},
		{"cross-site", blindReq("POST", "/decode", `{}`, "Origin", blindUnlistedOrigin, "Sec-Fetch-Site", "cross-site")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.giveReq.RemoteAddr = ip + ":5555"
			resp, _ := blindSend(t, srv, tt.giveReq)
			id := resp.Header.Get("X-Request-ID")
			if id == "" {
				t.Fatal("no X-Request-ID")
			}
			var matching []string
			deadline := time.Now().Add(2 * time.Second)
			for {
				matching = matching[:0]
				for _, l := range logs.lines() {
					if strings.Contains(l, id) {
						matching = append(matching, l)
					}
				}
				if len(matching) > 0 || time.Now().After(deadline) {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond) // a second line, if any, would follow soon
			matching = matching[:0]
			for _, l := range logs.lines() {
				if strings.Contains(l, id) {
					matching = append(matching, l)
				}
			}
			if len(matching) != 1 {
				t.Fatalf("%d log lines for the request, want 1: %v", len(matching), matching)
			}
			var line map[string]any
			if err := json.Unmarshal([]byte(matching[0]), &line); err != nil {
				t.Fatalf("log line is not JSON: %v", err)
			}
			if line["correlationID"] != id {
				t.Errorf("log correlationID = %v, want %q", line["correlationID"], id)
			}
		})
	}
	all := logs.String()
	if strings.Contains(all, ip) {
		t.Errorf("the log holds the client's IP %s", ip)
	}
	if strings.Contains(all, blindSecret) {
		t.Error("the log holds a body value")
	}
}

// TestBlindClientIPIgnoresForgedHeaders checks that X-Forwarded-For is never believed from
// a peer that is not a trusted proxy: with none configured, a forged header is not the IP.
func TestBlindClientIPIgnoresForgedHeaders(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	srv.Group("").Get("/ip", func(c *httpserver.Ctx) error { return c.JSON(200, c.ClientIP()) })
	tests := []struct {
		name    string
		giveXFF string
	}{
		{"one address", "203.0.113.9"},
		{"a list", "203.0.113.9, 198.51.100.1"},
		{"ip and port", "203.0.113.9:443"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := blindReq("GET", "/ip", "", "X-Forwarded-For", tt.giveXFF, "X-Real-IP", "203.0.113.10")
			_, body := blindSend(t, srv, req)
			got := string(blindEnvelope(t, body)["data"])
			if strings.Contains(got, "203.0.113.") || strings.Contains(got, "198.51.100.") {
				t.Errorf("ClientIP = %s with no trusted proxy and X-Forwarded-For %q", got, tt.giveXFF)
			}
		})
	}
}

// TestBlindConfigAndLifecycle checks New and the parts of the lifecycle that bind nothing:
// the zero Config works, a nil logger panics, nonsense settings are ErrInvalidConfig, and
// Shutdown and Addr before Start are harmless.
func TestBlindConfigAndLifecycle(t *testing.T) {
	t.Run("zero config serves", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{})
		srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
			var in blindOrder
			if err := c.Decode(&in); err != nil {
				return err
			}
			return c.JSON(201, in.Name)
		})
		// The default BodyLimit is 1 MiB: half of that must be read.
		body := `{"name":"` + strings.Repeat("x", 512*1024) + `"}`
		resp, b := blindSend(t, srv, blindReq("POST", "/x", body))
		if resp.StatusCode != 201 {
			t.Errorf("status = %d, want 201; %.200s", resp.StatusCode, b)
		}
	})
	t.Run("nil logger panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("New with a nil logger did not panic")
			}
		}()
		_, _ = httpserver.New(httpserver.Config{}, nil)
	})
	tests := []struct {
		name string
		give httpserver.Config
	}{
		{"negative body limit", httpserver.Config{BodyLimit: -1}},
		{"negative read timeout", httpserver.Config{ReadTimeout: -time.Second}},
		{"negative write timeout", httpserver.Config{WriteTimeout: -time.Second}},
		{"negative idle timeout", httpserver.Config{IdleTimeout: -time.Second}},
		{"negative shutdown timeout", httpserver.Config{ShutdownTimeout: -time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httpserver.New(tt.give, blindLogger(t, io.Discard))
			if !fault.Is(err, httpserver.ErrInvalidConfig) {
				t.Errorf("New = %v, want ErrInvalidConfig", err)
			}
		})
	}
	t.Run("before Start", func(t *testing.T) {
		srv := blindServer(t, httpserver.Config{})
		if srv.Addr() != nil {
			t.Errorf("Addr = %v before Start, want nil", srv.Addr())
		}
		if err := srv.Shutdown(context.Background()); err != nil {
			t.Errorf("Shutdown before Start = %v, want nil", err)
		}
	})
}

// TestBlindRoutesListing checks Server.Routes: every mounted route with its full pattern,
// sorted by pattern then method.
func TestBlindRoutesListing(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	h := func(c *httpserver.Ctx) error { return c.JSON(200, "ok") }
	r := srv.Group("/api")
	r.Post("/b", h)
	r.Get("/items/{id}", h)
	r.Delete("/a", h)
	r.Get("/a", h)
	r.Group("/v2").Put("/a", h)
	var got []httpserver.Route
	for _, rt := range srv.Routes() {
		if strings.HasPrefix(rt.Pattern, "/api") {
			got = append(got, rt)
		}
	}
	want := []httpserver.Route{
		{Method: "DELETE", Pattern: "/api/a"},
		{Method: "GET", Pattern: "/api/a"},
		{Method: "POST", Pattern: "/api/b"},
		{Method: "GET", Pattern: "/api/items/{id}"},
		{Method: "PUT", Pattern: "/api/v2/a"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Routes = %v, want %v", got, want)
	}
}

// TestBlindConcurrentRequests sends many requests at once under -race: each answer must be
// its own request's (path parameter, query, principal, request ID), never another's.
func TestBlindConcurrentRequests(t *testing.T) {
	srv := blindServer(t, httpserver.Config{}, httpserver.WithAuthenticator(blindAuthenticator(nil, nil)))
	srv.Group("/api", httpserver.Authenticated()).Post("/echo/{id}", func(c *httpserver.Ctx) error {
		var in blindOrder
		if err := c.Decode(&in); err != nil {
			return err
		}
		u := c.Principal().(*blindUser)
		return c.JSON(200, map[string]string{
			"id": c.Param("id"), "q": c.Query("q"), "user": u.name, "name": in.Name, "cid": c.CorrelationID(),
		})
	})
	const n = 64
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[string]bool{}
	errs := make(chan string, 2*n) // a request can report twice; a full buffer would hang
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := strconv.Itoa(i)
			req := blindReq("POST", "/api/echo/id"+s+"?q=q"+s, `{"name":"name`+s+`"}`, "X-Blind-User", "user"+s)
			resp, err := srv.Test(req)
			if err != nil {
				errs <- fmt.Sprintf("request %d: %v", i, err)
				return
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			var env struct {
				Data map[string]string `json:"data"`
			}
			if resp.StatusCode != 200 || json.Unmarshal(body, &env) != nil {
				errs <- fmt.Sprintf("request %d: status %d body %s", i, resp.StatusCode, body)
				return
			}
			want := map[string]string{"id": "id" + s, "q": "q" + s, "user": "user" + s, "name": "name" + s,
				"cid": resp.Header.Get("X-Request-ID")}
			if !reflect.DeepEqual(env.Data, want) {
				errs <- fmt.Sprintf("request %d got another's answer: %v, want %v", i, env.Data, want)
			}
			mu.Lock()
			if ids[want["cid"]] {
				errs <- fmt.Sprintf("request %d: request ID %q repeats", i, want["cid"])
			}
			ids[want["cid"]] = true
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
