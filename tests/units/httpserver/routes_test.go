package httpserver_test

import (
	"slices"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

func ok(c *httpserver.Ctx) error { return c.JSON(200, "ok") }

func TestRoutes_ParamAndPrecedence(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	r := srv.Group("")
	// The parameter route is registered first: precedence is by shape, not by order.
	r.Get("/orders/{id}", func(c *httpserver.Ctx) error { return c.JSON(200, c.Param("id")) })
	r.Get("/orders/count", func(c *httpserver.Ctx) error { return c.JSON(200, "count") })

	tests := []struct{ giveTarget, wantData string }{
		{"/orders/count", "count"},
		{"/orders/42", "42"},
		{"/orders/a%20b", "a b"},
	}
	for _, tt := range tests {
		t.Run(tt.giveTarget, func(t *testing.T) {
			res := do(t, srv, "GET", tt.giveTarget, "")

			if got := dataString(t, res); got != tt.wantData {
				t.Errorf("data = %q, want %q", got, tt.wantData)
			}
		})
	}
}

func TestRoutes_GroupPrefixAndRoot(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("/api/v1/orders").Post("/", func(c *httpserver.Ctx) error { return c.JSON(201, "made") })

	if res := do(t, srv, "POST", "/api/v1/orders", ""); res.Status != 201 {
		t.Errorf("POST /api/v1/orders: status = %d, want 201 (body %q)", res.Status, res.Body)
	}
	wantCode(t, do(t, srv, "POST", "/api/v1/orders/", ""), 404, 90101)
}

func TestRoutes_Root(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Get("/", ok)

	if res := do(t, srv, "GET", "/", ""); res.Status != 200 {
		t.Errorf("GET /: status = %d, want 200 (body %q)", res.Status, res.Body)
	}
	// Without {$} the mux would read "/" as every path.
	wantCode(t, do(t, srv, "GET", "/nope", ""), 404, 90101)
}

func TestRoutes_EncodedSlash_StaysOneSegment(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Get("/orders/{id}", func(c *httpserver.Ctx) error { return c.JSON(200, c.Param("id")) })

	res := do(t, srv, "GET", "/orders/a%2F..", "")

	if res.Status != 200 || dataString(t, res) != "a/.." {
		t.Errorf("answer = %d %q, want 200 with the decoded value a/.. and no redirect", res.Status, res.Body)
	}
}

func TestRoutes_Unmatched_404(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Get("/orders/{id}", ok)

	tests := []struct{ giveMethod, giveTarget string }{
		{"GET", "/nope"},
		{"DELETE", "/orders/1"},
		{"GET", "/orders//1"},
		{"GET", "/orders/../orders/1"},
		{"GET", "/orders/%2e%2e/orders/1"},
		{"GET", "/orders/%2E/1"},
		{"GET", "/orders/1/"},
	}
	for _, tt := range tests {
		t.Run(tt.giveMethod+" "+tt.giveTarget, func(t *testing.T) {
			res := do(t, srv, tt.giveMethod, tt.giveTarget, "")

			wantCode(t, res, 404, 90101)
			if res.Env.Error.Message != "Route not found" {
				t.Errorf("message = %q, want %q", res.Env.Error.Message, "Route not found")
			}
		})
	}

	// ServeMux would also serve HEAD from a GET route; here it is not a served method. A HEAD answer
	// has no body on the wire, so only the status is compared.
	if res := do(t, srv, "HEAD", "/orders/1", ""); res.Status != 404 {
		t.Errorf("HEAD /orders/1: status = %d, want 404", res.Status)
	}
}

// Fiber answers a method token it does not know (not one of its table of methods) with a plain-text
// 501 before any handler, the chain included. It is the engine's one answer that is neither an
// envelope nor logged, and what a method it does know (TRACE, CONNECT) gets is the envelope's 404.
func TestRoutes_UnknownMethodToken_AnsweredByTheEngine(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Get("/orders", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })

	res := do(t, srv, "FOO", "/orders", "")

	if res.Status != 501 || res.Env.Error != nil {
		t.Errorf("FOO: answer = %d %q, want the engine's plain 501", res.Status, res.Body)
	}
	if lines := buf.Lines(); len(lines) != 0 {
		t.Errorf("log = %v, want no line for a request the chain never saw", lines)
	}
	wantCode(t, do(t, srv, "TRACE", "/orders", ""), 404, 90101)
}

func TestRoutes_InvalidPattern_Panics(t *testing.T) {
	tests := []struct{ givePattern string }{
		{"orders"}, {"/orders/"}, {"/a//b"}, {"/a/{}"}, {"/a/{1x}"}, {"/a/*"}, {"/a/{id}x"},
		{"/a/.."}, {"/a/."}, {"/a/{id}/{id}"}, {""},
	}
	for _, tt := range tests {
		t.Run(tt.givePattern, func(t *testing.T) {
			srv, _ := newServer(t, httpserver.Config{})

			mustPanic(t, "Get("+tt.givePattern+")", func() { srv.Group("").Get(tt.givePattern, ok) })
		})
	}
}

func TestRoutes_InvalidGroupPrefix_Panics(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})

	mustPanic(t, `Group("/api/")`, func() { srv.Group("/api/") })
	mustPanic(t, `Group("api")`, func() { srv.Group("api") })
}

func TestRoutes_ParamRepeatedAcrossGroupAndRoute_Panics(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})

	mustPanic(t, "a repeated {id}", func() { srv.Group("/a/{id}").Get("/{id}", ok) })
}

func TestRoutes_Conflict_Panics(t *testing.T) {
	tests := []struct{ giveFirst, giveSecond string }{
		{"/a/{id}", "/a/{key}"},
		{"/a/{x}/b", "/a/b/{y}"},
		{"/a", "/a"},
		{"", "/health"}, // registered by New
		{"", "/ready"},
	}
	for _, tt := range tests {
		t.Run(tt.giveFirst+" "+tt.giveSecond, func(t *testing.T) {
			srv, _ := newServer(t, httpserver.Config{})
			r := srv.Group("")
			if tt.giveFirst != "" {
				r.Get(tt.giveFirst, ok)
			}

			mustPanic(t, "Get("+tt.giveSecond+")", func() { r.Get(tt.giveSecond, ok) })
		})
	}
}

func TestRoutes_SamePatternOtherMethod_NoPanic(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	r := srv.Group("")
	r.Get("/a/{id}", ok)

	r.Post("/a/{id}", ok)
}

func TestRoutes_AfterFirstTest_Panics(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	do(t, srv, "GET", "/health", "")

	mustPanic(t, "Get after Test", func() { srv.Group("").Get("/x", ok) })
}

func TestRoutes_List(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	r := srv.Group("")
	r.Post("/b", ok)
	r.Get("/a/{id}", ok)
	r.Get("/b", ok)

	got := srv.Routes()

	want := []httpserver.Route{
		{Method: "GET", Pattern: "/a/{id}"},
		{Method: "GET", Pattern: "/b"},
		{Method: "POST", Pattern: "/b"},
		{Method: "GET", Pattern: "/health"},
		{Method: "GET", Pattern: "/ready"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Routes() = %v, want %v", got, want)
	}
}

func TestMiddleware_Order(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	var order []string
	mark := func(name string) httpserver.Middleware {
		return func(next httpserver.Handler) httpserver.Handler {
			return func(c *httpserver.Ctx) error {
				order = append(order, name)
				return next(c)
			}
		}
	}
	outer := srv.Group("/g", mark("g"))
	inner := outer.Group("/n", mark("n"))
	inner.Get("/x", func(c *httpserver.Ctx) error {
		order = append(order, "handler")
		return c.JSON(200, "ok")
	}, mark("r"))

	do(t, srv, "GET", "/g/n/x", "")

	want := []string{"g", "n", "r", "handler"}
	if !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}
