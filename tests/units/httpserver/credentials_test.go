package httpserver_test

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

const allowCredentials = "Access-Control-Allow-Credentials"

// serveCredentials is serveOrigins with the credentialed settings on.
func serveCredentials(t *testing.T, cfg httpserver.Config) *httpserver.Server {
	t.Helper()
	cfg.Origins = appOrigins()
	cfg.Credentials = true
	srv, _ := newServer(t, cfg, httpserver.WithAuthenticator(bearer(nil)))
	api := srv.Group("")
	api.Get("/orders/{id}", func(c *httpserver.Ctx) error { return c.JSON(200, c.Param("id")) })
	api.Post("/orders", func(*httpserver.Ctx) error { return nil })
	api.Get("/private", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") }, httpserver.Authenticated())
	return srv
}

func TestCredentials_AllowedOrigin_OnAnswers(t *testing.T) {
	tests := []struct {
		name       string
		giveTarget string
		wantStatus int
	}{
		{"matched", "/orders/1", 200},
		{"unmatched", "/nope", 404},
		{"unauthenticated", "/private", 401},
	}
	srv := serveCredentials(t, httpserver.Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, "GET", tt.giveTarget, "", "Origin", appOrigin)

			if res.Status != tt.wantStatus {
				t.Fatalf("status = %d, want %d", res.Status, tt.wantStatus)
			}
			if got := res.Header.Values(allowCredentials); len(got) != 1 || got[0] != "true" {
				t.Errorf("%s = %v, want [true]", allowCredentials, got)
			}
		})
	}
}

func TestCredentials_AllowedOrigin_OnPreflight(t *testing.T) {
	srv := serveCredentials(t, httpserver.Config{})

	res := do(t, srv, "OPTIONS", "/orders", "",
		"Origin", appOrigin, "Access-Control-Request-Method", "POST")

	if res.Status != 204 {
		t.Fatalf("status = %d, want 204", res.Status)
	}
	if got := res.Header.Values(allowCredentials); len(got) != 1 || got[0] != "true" {
		t.Errorf("%s = %v, want [true]", allowCredentials, got)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != appOrigin {
		t.Errorf("Access-Control-Allow-Origin = %q, want the origin itself, never *", got)
	}
}

func TestCredentials_OtherOrigin_NoHeader(t *testing.T) {
	srv := serveCredentials(t, httpserver.Config{})

	read := do(t, srv, "GET", "/orders/1", "", "Origin", evilOrigin)
	preflight := do(t, srv, "OPTIONS", "/orders", "",
		"Origin", evilOrigin, "Access-Control-Request-Method", "POST")

	if got := read.Header.Values(allowCredentials); len(got) != 0 {
		t.Errorf("read: %s = %v, want none", allowCredentials, got)
	}
	wantCode(t, preflight, 403, 90106)
	if got := preflight.Header.Values(allowCredentials); len(got) != 0 {
		t.Errorf("preflight: %s = %v, want none", allowCredentials, got)
	}
}

func TestCredentials_NoOrigin_NoHeader(t *testing.T) {
	srv := serveCredentials(t, httpserver.Config{})

	res := do(t, srv, "GET", "/orders/1", "")

	for name := range res.Header {
		if strings.HasPrefix(name, "Access-Control-") {
			t.Errorf("header %s on a request without Origin", name)
		}
	}
}

func TestCredentials_Off_NoHeader(t *testing.T) {
	srv, _ := serveOrigins(t, appOrigins())

	for _, res := range []result{
		do(t, srv, "GET", "/orders/1", "", "Origin", appOrigin),
		do(t, srv, "GET", "/nope", "", "Origin", appOrigin),
		do(t, srv, "OPTIONS", "/orders", "", "Origin", appOrigin, "Access-Control-Request-Method", "POST"),
	} {
		if got := res.Header.Values(allowCredentials); len(got) != 0 {
			t.Errorf("%s = %v, want none while Credentials is off", allowCredentials, got)
		}
	}
}

func TestAllowHeaders_InPreflight(t *testing.T) {
	tests := []struct {
		name     string
		give     []string
		wantList string
	}{
		{"none", nil, "Authorization, Content-Type"},
		{"one", []string{"X-CSRF-Token"}, "Authorization, Content-Type, X-CSRF-Token"},
		{"two, in order", []string{"X-CSRF-Token", "X-Trace"}, "Authorization, Content-Type, X-CSRF-Token, X-Trace"},
		{"built-ins repeated in any case are dropped", []string{"authorization", "X-CSRF-Token", "CONTENT-TYPE"}, "Authorization, Content-Type, X-CSRF-Token"},
		{"repeats are dropped", []string{"X-CSRF-Token", "x-csrf-token"}, "Authorization, Content-Type, X-CSRF-Token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newServer(t, httpserver.Config{Origins: appOrigins(), AllowHeaders: tt.give})

			res := do(t, srv, "OPTIONS", "/orders", "",
				"Origin", appOrigin, "Access-Control-Request-Method", "POST")

			if got := res.Header.Get("Access-Control-Allow-Headers"); got != tt.wantList {
				t.Errorf("Access-Control-Allow-Headers = %q, want %q", got, tt.wantList)
			}
		})
	}
}

func TestNew_InvalidCredentialsSettings(t *testing.T) {
	tests := []struct {
		name        string
		giveCfg     httpserver.Config
		wantSetting string
		wantReason  string
	}{
		{"credentials without origins", httpserver.Config{Credentials: true}, "credentials", "needs origins"},
		{"star", httpserver.Config{AllowHeaders: []string{"*"}}, "allowHeaders", "wildcard"},
		{"empty", httpserver.Config{AllowHeaders: []string{""}}, "allowHeaders", "not a header name"},
		{"space", httpserver.Config{AllowHeaders: []string{"X CSRF"}}, "allowHeaders", "not a header name"},
		{"comma", httpserver.Config{AllowHeaders: []string{"X-A, X-B"}}, "allowHeaders", "not a header name"},
		{"colon", httpserver.Config{AllowHeaders: []string{"X-A:"}}, "allowHeaders", "not a header name"},
		{"control", httpserver.Config{AllowHeaders: []string{"X-A\r\nSet-Cookie"}}, "allowHeaders", "not a header name"},
		{"non-ASCII", httpserver.Config{AllowHeaders: []string{"X-Ñ"}}, "allowHeaders", "not a header name"},
	}
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httpserver.New(tt.giveCfg, log)

			if !fault.Is(err, httpserver.ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
			want := "setting=" + tt.wantSetting + " reason=" + tt.wantReason
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want it to contain %q", err, want)
			}
		})
	}
}

func TestNew_ValidAllowHeaders(t *testing.T) {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		t.Fatal(err)
	}
	cfg := httpserver.Config{AllowHeaders: []string{"X-CSRF-Token", "X_Custom.1", "Idempotency-Key"}}

	if _, err := httpserver.New(cfg, log); err != nil {
		t.Fatalf("New: %v", err)
	}
}

// config and autoenv name variables by tag, so the tags are the contract of the environment.
func TestConfig_CORSTags(t *testing.T) {
	typ := reflect.TypeFor[httpserver.Config]()
	tests := []struct{ field, wantEnv, wantYAML string }{
		{"Credentials", "HTTP_CORS_CREDENTIALS", "credentials"},
		{"AllowHeaders", "HTTP_CORS_HEADERS", "allowHeaders"},
	}
	for _, tt := range tests {
		f, ok := typ.FieldByName(tt.field)
		if !ok {
			t.Fatalf("Config has no field %s", tt.field)
		}
		if got := f.Tag.Get("env"); got != tt.wantEnv {
			t.Errorf("%s env tag = %q, want %q", tt.field, got, tt.wantEnv)
		}
		if got := f.Tag.Get("yaml"); got != tt.wantYAML {
			t.Errorf("%s yaml tag = %q, want %q", tt.field, got, tt.wantYAML)
		}
	}
}
