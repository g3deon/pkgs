package httpserver_test

import (
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

const (
	appOrigin  = "https://app.example"
	evilOrigin = "https://evil.example"
)

// serveOrigins is a server allowing the app and the local dev server, with a read, a write and a
// guarded route.
func serveOrigins(t *testing.T, origins []string) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	srv, buf := newServer(t, httpserver.Config{Origins: origins}, httpserver.WithAuthenticator(bearer(nil)))
	api := srv.Group("")
	api.Get("/orders/{id}", func(c *httpserver.Ctx) error { return c.JSON(200, c.Param("id")) })
	api.Post("/orders", func(*httpserver.Ctx) error { return nil })
	api.Put("/orders/{id}", func(*httpserver.Ctx) error { return nil })
	api.Patch("/orders/{id}", func(*httpserver.Ctx) error { return nil })
	api.Delete("/orders/{id}", func(*httpserver.Ctx) error { return nil })
	api.Get("/private", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") }, httpserver.Authenticated())
	return srv, buf
}

func appOrigins() []string { return []string{appOrigin, "http://localhost:5173"} }

func TestPreflight_Allowed(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	res := do(t, srv, "OPTIONS", "/orders", "",
		"Origin", appOrigin, "Access-Control-Request-Method", "POST")

	if res.Status != 204 || res.Body != "" {
		t.Fatalf("answer = %d %q, want 204 with no body", res.Status, res.Body)
	}
	want := map[string]string{
		"Access-Control-Allow-Origin":  appOrigin,
		"Access-Control-Allow-Methods": "GET, POST, PUT, PATCH, DELETE",
		"Access-Control-Allow-Headers": "Authorization, Content-Type",
		"Access-Control-Max-Age":       "600",
	}
	for name, value := range want {
		if got := res.Header.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	if !strings.Contains(res.Header.Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, want it to contain Origin", res.Header.Get("Vary"))
	}
	if got := res.Header.Values("Access-Control-Allow-Credentials"); len(got) != 0 {
		t.Errorf("Access-Control-Allow-Credentials = %v, want none: tokens travel in headers", got)
	}
}

func TestPreflight_Refused(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	res := do(t, srv, "OPTIONS", "/orders", "",
		"Origin", evilOrigin, "Access-Control-Request-Method", "POST")

	wantCode(t, res, 403, 90106)
	if got := res.Header.Values("Access-Control-Allow-Origin"); len(got) != 0 {
		t.Errorf("Access-Control-Allow-Origin = %v, want none", got)
	}
}

func TestPreflight_Refused_WhenNoOriginIsAllowed(t *testing.T) {
	srv, _ := serveOrigins(t, nil)

	res := do(t, srv, "OPTIONS", "/orders", "",
		"Origin", appOrigin, "Access-Control-Request-Method", "POST")

	wantCode(t, res, 403, 90106)
}

func TestOptions_NotAPreflight_NotFound(t *testing.T) {
	tests := []struct {
		name        string
		giveHeaders []string
	}{
		{"no origin", []string{"Access-Control-Request-Method", "POST"}},
		{"no requested method", []string{"Origin", appOrigin}},
		{"neither", nil},
	}
	srv, _ := serveOrigins(t, appOrigins())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, "OPTIONS", "/orders", "", tt.giveHeaders...)

			wantCode(t, res, 404, 90101)
		})
	}
}

func TestCORS_SimpleRequest(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	allowed := do(t, srv, "GET", "/orders/1", "", "Origin", appOrigin)
	refused := do(t, srv, "GET", "/orders/1", "", "Origin", evilOrigin)

	if allowed.Status != 200 {
		t.Fatalf("allowed origin: status = %d, want 200", allowed.Status)
	}
	if got := allowed.Header.Get("Access-Control-Allow-Origin"); got != appOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, appOrigin)
	}
	if got, want := allowed.Header.Get("Access-Control-Expose-Headers"), "X-Request-ID, Retry-After, Location"; got != want {
		t.Errorf("Access-Control-Expose-Headers = %q, want %q", got, want)
	}
	if !strings.Contains(allowed.Header.Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, want it to contain Origin", allowed.Header.Get("Vary"))
	}
	if got := allowed.Header.Values("Access-Control-Allow-Credentials"); len(got) != 0 {
		t.Errorf("Access-Control-Allow-Credentials = %v, want none", got)
	}
	// Reads are not refused, only not shared: the browser hides the answer.
	if refused.Status != 200 {
		t.Errorf("other origin: status = %d, want 200", refused.Status)
	}
	if got := refused.Header.Values("Access-Control-Allow-Origin"); len(got) != 0 {
		t.Errorf("other origin: Access-Control-Allow-Origin = %v, want none", got)
	}
}

func TestCORS_Headers_OnErrorAnswers(t *testing.T) {
	tests := []struct {
		name       string
		giveTarget string
		wantStatus int
	}{
		{"unmatched", "/nope", 404},
		{"unauthenticated", "/private", 401},
	}
	srv, _ := serveOrigins(t, appOrigins())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, "GET", tt.giveTarget, "", "Origin", appOrigin)

			if res.Status != tt.wantStatus {
				t.Fatalf("status = %d, want %d", res.Status, tt.wantStatus)
			}
			if got := res.Header.Get("Access-Control-Allow-Origin"); got != appOrigin {
				t.Errorf("Access-Control-Allow-Origin = %q, want %q: a browser could not read the error", got, appOrigin)
			}
		})
	}
}

func TestCORS_VaryOnEveryAnswer(t *testing.T) {
	tests := []struct {
		name        string
		giveHeaders []string
	}{
		{"allowed origin", []string{"Origin", appOrigin}},
		{"refused origin", []string{"Origin", evilOrigin}},
		{"no origin", nil},
	}
	srv, _ := serveOrigins(t, appOrigins())
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, "GET", "/orders/1", "", tt.giveHeaders...)

			if !slices.Contains(res.Header.Values("Vary"), "Origin") {
				t.Errorf("Vary = %v, want Origin among them", res.Header.Values("Vary"))
			}
		})
	}
}

func TestCORS_NoOriginsConfigured_NoVary(t *testing.T) {
	srv, _ := serveOrigins(t, nil)

	res := do(t, srv, "GET", "/orders/1", "", "Origin", appOrigin)

	if got := res.Header.Values("Vary"); len(got) != 0 {
		t.Errorf("Vary = %v, want none: nothing here depends on Origin", got)
	}
}

func TestCORS_Vary_KeptWhenAHandlerAddsItsOwn(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{Origins: appOrigins()})
	srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
		c.SetHeader("Vary", "Accept-Language")
		return c.JSON(200, "ok")
	})

	res := do(t, srv, "GET", "/x", "")

	if got := res.Header.Values("Vary"); !slices.Contains(got, "Origin") || !slices.Contains(got, "Accept-Language") {
		t.Errorf("Vary = %v, want both Origin and Accept-Language", got)
	}
}

func TestCORS_NoOrigin_NoHeaders(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	res := do(t, srv, "GET", "/orders/1", "")

	for name := range res.Header {
		if strings.HasPrefix(name, "Access-Control-") {
			t.Errorf("header %s on a request without Origin", name)
		}
	}
}

func TestCrossSite_Writes(t *testing.T) {
	tests := []struct {
		name        string
		giveMethod  string
		giveHeaders []string
		wantStatus  int
	}{
		{"no headers (CLI, curl)", "POST", nil, 204},
		{"same-origin", "POST", []string{"Sec-Fetch-Site", "same-origin"}, 204},
		{"none (typed address)", "POST", []string{"Sec-Fetch-Site", "none"}, 204},
		{"cross-site", "POST", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"same-site", "POST", []string{"Sec-Fetch-Site", "same-site"}, 403},
		{"other origin, no fetch metadata", "POST", []string{"Origin", evilOrigin, "Host", "api.example"}, 403},
		{"same origin, no fetch metadata", "POST", []string{"Origin", "https://api.example", "Host", "api.example"}, 204},
		{"origin null", "POST", []string{"Origin", "null", "Host", "api.example"}, 403},
		{"fetch metadata decides over origin", "POST", []string{"Sec-Fetch-Site", "cross-site", "Origin", "https://api.example", "Host", "api.example"}, 403},
		{"PUT", "PUT", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"PATCH", "PATCH", []string{"Sec-Fetch-Site", "cross-site"}, 403},
		{"DELETE", "DELETE", []string{"Sec-Fetch-Site", "cross-site"}, 403},
	}
	srv, _ := serveOrigins(t, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := "/orders"
			if tt.giveMethod != "POST" {
				target = "/orders/1"
			}

			res := do(t, srv, tt.giveMethod, target, "", tt.giveHeaders...)

			if res.Status != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q)", res.Status, tt.wantStatus, res.Body)
			}
			if tt.wantStatus == 403 {
				wantCode(t, res, 403, 90106)
			}
		})
	}
}

func TestCrossSite_Reads_NotRefused(t *testing.T) {
	srv, _ := serveOrigins(t, nil)

	res := do(t, srv, "GET", "/orders/1", "", "Sec-Fetch-Site", "cross-site", "Origin", evilOrigin)

	if res.Status != 200 {
		t.Errorf("status = %d, want 200: only writes are refused", res.Status)
	}
}

func TestCrossSite_AllowedOrigin_Writes(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	allowed := do(t, srv, "POST", "/orders", "", "Sec-Fetch-Site", "cross-site", "Origin", appOrigin)
	other := do(t, srv, "POST", "/orders", "", "Sec-Fetch-Site", "cross-site", "Origin", evilOrigin)
	noOrigin := do(t, srv, "POST", "/orders", "", "Sec-Fetch-Site", "cross-site")

	if allowed.Status != 204 {
		t.Errorf("allowed origin: status = %d, want 204", allowed.Status)
	}
	if got := allowed.Header.Get("Access-Control-Allow-Origin"); got != appOrigin {
		t.Errorf("allowed origin: Access-Control-Allow-Origin = %q, want %q", got, appOrigin)
	}
	wantCode(t, other, 403, 90106)
	wantCode(t, noOrigin, 403, 90106)
}

func TestCrossSite_LongOriginCut(t *testing.T) {
	srv, buf := serveOrigins(t, nil)
	origin := "https://" + strings.Repeat("a", 1000)

	res := do(t, srv, "POST", "/orders", "", "Sec-Fetch-Site", "cross-site", "Origin", origin)

	wantCode(t, res, 403, 90106)
	if strings.Contains(res.Body, "aaaa") {
		t.Errorf("the answer repeats the client's origin: %q", res.Body)
	}
	got, _ := group(t, oneLine(t, buf), "error")["origin"].(string)
	if len(got) != 256 {
		t.Errorf("error.origin has %d bytes, want 256", len(got))
	}
}
