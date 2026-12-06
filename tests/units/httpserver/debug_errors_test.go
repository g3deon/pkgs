package httpserver_test

import (
	"errors"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

// serveDebug is serve with the one setting these tests turn.
func serveDebug(t *testing.T, debug bool, h httpserver.Handler) *httpserver.Server {
	t.Helper()
	srv, _ := newServer(t, httpserver.Config{DebugErrors: debug})
	srv.Group("").Get("/x", h)
	return srv
}

// wantBody compares the whole answer: the exact bytes are the contract, key order included.
func wantBody(t *testing.T, res result, wantStatus int, want string) {
	t.Helper()
	if res.Status != wantStatus || res.Body != want {
		t.Errorf("answer = %d %q, want %d %q", res.Status, res.Body, wantStatus, want)
	}
}

// wantNoText fails when the error body names message or debug at all, whatever their value.
func wantNoText(t *testing.T, res result) {
	t.Helper()
	for _, key := range []string{`"message"`, `"debug"`} {
		if strings.Contains(res.Body, key) {
			t.Errorf("body %q has the key %s with DebugErrors off", res.Body, key)
		}
	}
}

func TestDebugErrors_Off_Expected(t *testing.T) {
	srv := serveDebug(t, false, func(c *httpserver.Ctx) error { return fault.New(errOrderNotFound) })

	res := do(t, srv, "GET", "/x", "")

	wantBody(t, res, 404, `{"data":null,"error":{"code":30101}}`)
}

func TestDebugErrors_Off_Fields(t *testing.T) {
	srv := serveDebug(t, false, func(c *httpserver.Ctx) error {
		return fault.Wrap(fault.Fields{"items": "At least one item"}, errInvalidOrder)
	})

	res := do(t, srv, "GET", "/x", "")

	wantBody(t, res, 400, `{"data":null,"error":{"code":30104,"fields":{"items":"At least one item"}}}`)
}

func TestDebugErrors_Off_Unexpected(t *testing.T) {
	tests := []struct {
		name       string
		giveErr    error
		wantStatus int
		want       string
	}{
		{"wrapped cause", fault.Wrap(errors.New("dial refused"), errUpstream), 503, `{"data":null,"error":{"code":10}}`},
		{"plain error", errors.New("pq: secret"), 500, `{"data":null,"error":{"code":12}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serveDebug(t, false, func(c *httpserver.Ctx) error { return tt.giveErr })

			res := do(t, srv, "GET", "/x", "")

			wantBody(t, res, tt.wantStatus, tt.want)
		})
	}
}

// The answers the server makes before or instead of a handler take the same path, so none of them
// may bring a message or a debug text along: a panic's text and stack are the worst of them.
func TestDebugErrors_Off_Server(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{Origins: []string{"https://app.example"}}, httpserver.WithAuthenticator(bearer(nil)))
	srv.Group("").Get("/boom", func(c *httpserver.Ctx) error { panic("secret panic") })
	srv.Group("", httpserver.Authenticated()).Get("/private", ok)
	srv.Group("").Post("/write", ok)

	tests := []struct {
		name         string
		method, path string
		headers      []string
		wantStatus   int
		wantNumber   int
	}{
		{"route not found", "GET", "/nope", nil, 404, 90101},
		{"panic", "GET", "/boom", nil, 500, 12},
		{"cross origin", "POST", "/write", []string{"Origin", "https://evil.example"}, 403, 90106},
		{"unauthenticated", "GET", "/private", nil, 401, 90104},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, tt.method, tt.path, "", tt.headers...)

			wantCode(t, res, tt.wantStatus, tt.wantNumber)
			wantNoText(t, res)
			if strings.Contains(res.Body, "secret panic") || strings.Contains(res.Body, "goroutine") {
				t.Errorf("body %q leaks the panic", res.Body)
			}
		})
	}
	// The exact bodies of the two the plan names.
	wantBody(t, do(t, srv, "GET", "/nope", ""), 404, `{"data":null,"error":{"code":90101}}`)
	wantBody(t, do(t, srv, "GET", "/boom", ""), 500, `{"data":null,"error":{"code":12}}`)
}

func TestDebugErrors_On_Expected(t *testing.T) {
	srv := serveDebug(t, true, func(c *httpserver.Ctx) error { return fault.New(errOrderNotFound) })

	res := do(t, srv, "GET", "/x", "")

	wantBody(t, res, 404, `{"data":null,"error":{"code":30101,"message":"Order not found"}}`)
}

func TestDebugErrors_On_Unexpected(t *testing.T) {
	t.Run("wrapped cause", func(t *testing.T) {
		srv := serveDebug(t, true, func(c *httpserver.Ctx) error {
			return fault.Wrap(errors.New("dial refused"), errUpstream)
		})

		res := do(t, srv, "GET", "/x", "")

		wantBody(t, res, 503, `{"data":null,"error":{"code":30102,"message":"Upstream down","debug":"30102 Upstream down: dial refused"}}`)
	})
	t.Run("plain error", func(t *testing.T) {
		srv := serveDebug(t, true, func(c *httpserver.Ctx) error { return errors.New("pq: secret") })

		res := do(t, srv, "GET", "/x", "")

		wantBody(t, res, 500, `{"data":null,"error":{"code":12,"message":"Internal server error","debug":"pq: secret"}}`)
	})
}

// The outermost fault decides code, message and status; debug is the whole chain.
func TestDebugErrors_On_WrappedExpected(t *testing.T) {
	err := fault.Wrap(fault.New(errOrderNotFound), errUpstream)
	srv := serveDebug(t, true, func(c *httpserver.Ctx) error { return err })

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 503 || res.Env.Error == nil {
		t.Fatalf("answer = %d %q, want 503 with an error", res.Status, res.Body)
	}
	got := res.Env.Error
	if got.Code != 30102 || got.Message != "Upstream down" {
		t.Errorf("code, message = %d, %q, want 30102, %q (the outermost fault's)", got.Code, got.Message, "Upstream down")
	}
	if got.Debug != err.Error() {
		t.Errorf("debug = %q, want the whole chain %q", got.Debug, err.Error())
	}
	if !strings.Contains(got.Debug, "Order not found") {
		t.Errorf("debug = %q, want the inner fault in it", got.Debug)
	}
}

// Retry-After and metadata do not depend on the setting.
func TestDebugErrors_Metadata(t *testing.T) {
	for _, debug := range []bool{false, true} {
		name := "off"
		if debug {
			name = "on"
		}
		t.Run(name, func(t *testing.T) {
			srv := serveDebug(t, debug, func(c *httpserver.Ctx) error {
				return fault.New(errTooMany, fault.Metadata{"retryAfter": "30"})
			})

			res := do(t, srv, "GET", "/x", "")

			wantCode(t, res, 429, 30103)
			if got := res.Header.Get("Retry-After"); got != "30" {
				t.Errorf("Retry-After = %q, want 30", got)
			}
			if got := res.Env.Error.Metadata["retryAfter"]; got != "30" {
				t.Errorf("metadata.retryAfter = %q, want 30 (body %q)", got, res.Body)
			}
		})
	}
}

// A route that is not found is the server's own answer, and with the setting on it carries the text
// the handler-less path used to send always.
func TestDebugErrors_On_RouteNotFound(t *testing.T) {
	srv := serveDebug(t, true, ok)

	res := do(t, srv, "GET", "/nope", "")

	wantBody(t, res, 404, `{"data":null,"error":{"code":90101,"message":"Route not found"}}`)
}

// A server that answers with debug text says so once, at New, so a setting turned on by accident
// (a copied file, a derived variable) shows in the first lines of the log.
func TestDebugErrors_WarnsAtNew(t *testing.T) {
	for _, on := range []bool{false, true} {
		_, logs := newServer(t, httpserver.Config{DebugErrors: on})
		var warned bool
		for _, line := range logs.Lines() {
			if line["msg"] == "http.server.debug_errors" {
				warned = line["level"] == "WARN"
			}
		}
		if warned != on {
			t.Errorf("DebugErrors %v: warned = %v, want %v", on, warned, on)
		}
	}
}
