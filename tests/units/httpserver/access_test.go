package httpserver_test

import (
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

// user is the project's principal: the type a handler takes back with an assertion.
type user struct {
	id    int64
	perms []string
}

func (u user) Can(permission string) bool { return slices.Contains(u.perms, permission) }

// bearer is the project's authenticator; calls, when given, counts its runs.
func bearer(calls *int) httpserver.Authenticator {
	return func(c *httpserver.Ctx) (httpserver.Principal, error) {
		if calls != nil {
			*calls++
		}
		switch c.Header("Authorization") {
		case "":
			return nil, nil
		case "Bearer good":
			return user{7, []string{"orders.read"}}, nil
		}
		return nil, fault.New(errDenied)
	}
}

// canCalls counts Can calls on a nil *lookedUp, which would be a nil dereference in a real project.
var canCalls int

// lookedUp is what a project's lookup returns: a pointer, nil for "no credential".
type lookedUp struct{ perms []string }

func (u *lookedUp) Can(permission string) bool {
	canCalls++
	return slices.Contains(u.perms, permission)
}

func lookup(token string) (*lookedUp, error) {
	if token == "" {
		return nil, nil
	}
	return &lookedUp{[]string{"orders.read"}}, nil
}

// typedNil is an Authenticator written as `return lookup(token)`: no credential becomes a non-nil
// Principal that holds a nil pointer.
func typedNil(c *httpserver.Ctx) (httpserver.Principal, error) {
	return lookup(c.Header("Authorization"))
}

func TestAuth_TypedNilPrincipal_IsAnonymous(t *testing.T) {
	tests := []struct {
		name  string
		guard httpserver.Middleware
	}{
		{"Authenticated", httpserver.Authenticated()},
		{"Require", httpserver.Require("orders.read")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			canCalls = 0
			srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(typedNil))
			srv.Group("", tt.guard).Post("/feedback", func(c *httpserver.Ctx) error { return nil })

			res := do(t, srv, "POST", "/feedback", "")

			wantCode(t, res, 401, 90104)
			if canCalls != 0 {
				t.Errorf("Can ran %d times on a nil pointer, want 0", canCalls)
			}
		})
	}
}

func TestAuth_TypedNilPrincipal_PrincipalIsNil(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(typedNil))
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error {
		return c.JSON(200, c.Principal() == nil)
	})

	res := do(t, srv, "GET", "/open", "")

	if res.Status != 200 || string(res.Env.Data) != "true" {
		t.Errorf("answer = %d %q, want 200 with data true: a typed nil is no principal", res.Status, res.Body)
	}
}

func TestAuth_TypedNilPrincipal_RealOneStays(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(typedNil))
	srv.Group("", httpserver.Require("orders.read")).Get("/orders", func(c *httpserver.Ctx) error {
		return c.JSON(200, "ok")
	})

	res := do(t, srv, "GET", "/orders", "", "Authorization", "Bearer x")

	if res.Status != 200 {
		t.Errorf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
}

func TestAuth_AnonymousPassesWithoutGuard(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(nil)))
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error {
		return c.JSON(200, c.Principal() == nil)
	})

	res := do(t, srv, "GET", "/open", "")

	if res.Status != 200 || string(res.Env.Data) != "true" {
		t.Errorf("answer = %d %q, want 200 with data true (anonymous)", res.Status, res.Body)
	}
}

func TestAuth_NoAuthenticator_EveryoneAnonymous(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error {
		return c.JSON(200, c.Principal() == nil)
	})

	res := do(t, srv, "GET", "/open", "", "Authorization", "Bearer good")

	if res.Status != 200 || string(res.Env.Data) != "true" {
		t.Errorf("answer = %d %q, want 200 with data true: no authenticator, no principal", res.Status, res.Body)
	}
}

func TestAuth_BadCredential(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(nil)))
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error { return c.JSON(200, "never") })

	res := do(t, srv, "GET", "/open", "", "Authorization", "Bearer bad")

	wantCode(t, res, 401, 30105)
}

func TestAuthenticated(t *testing.T) {
	tests := []struct {
		name       string
		giveAuth   string
		wantStatus int
		wantCode   int
	}{
		{"anonymous", "", 401, 90104},
		{"good credential", "Bearer good", 200, 0},
	}
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(nil)))
	srv.Group("", httpserver.Authenticated()).Get("/me", func(c *httpserver.Ctx) error {
		return c.JSON(200, c.Principal().(user).id)
	})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var headers []string
			if tt.giveAuth != "" {
				headers = []string{"Authorization", tt.giveAuth}
			}

			res := do(t, srv, "GET", "/me", "", headers...)

			if tt.wantCode != 0 {
				wantCode(t, res, tt.wantStatus, tt.wantCode)
				return
			}
			if res.Status != tt.wantStatus || string(res.Env.Data) != "7" {
				t.Errorf("answer = %d %q, want %d with the principal's id 7", res.Status, res.Body, tt.wantStatus)
			}
		})
	}
}

func TestRequire(t *testing.T) {
	tests := []struct {
		name           string
		givePermission string
		giveAuth       string
		wantStatus     int
		wantCode       int
	}{
		{"anonymous", "orders.read", "", 401, 90104},
		{"held", "orders.read", "Bearer good", 200, 0},
		{"anonymous, other permission", "orders.write", "", 401, 90104},
		{"not held", "orders.write", "Bearer good", 403, 90105},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, buf := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(nil)))
			srv.Group("").Get("/orders", func(c *httpserver.Ctx) error {
				return c.JSON(200, "ok")
			}, httpserver.Require(tt.givePermission))
			var headers []string
			if tt.giveAuth != "" {
				headers = []string{"Authorization", tt.giveAuth}
			}

			res := do(t, srv, "GET", "/orders", "", headers...)

			if tt.wantCode == 0 {
				if res.Status != tt.wantStatus {
					t.Errorf("status = %d, want %d (body %q)", res.Status, tt.wantStatus, res.Body)
				}
				return
			}
			wantCode(t, res, tt.wantStatus, tt.wantCode)
			if tt.wantCode == 90105 {
				e := group(t, oneLine(t, buf), "error")
				if e["permission"] != "orders.write" {
					t.Errorf("error.permission = %v, want orders.write", e["permission"])
				}
				if strings.Contains(res.Body, "orders.write") {
					t.Errorf("the answer names the permission: %q", res.Body)
				}
			}
		})
	}
}

func TestAuth_NotRunOnUnmatched(t *testing.T) {
	var calls int
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(&calls)))
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") })

	res := do(t, srv, "GET", "/nope", "", "Authorization", "Bearer good")

	wantCode(t, res, 404, 90101)
	if calls != 0 {
		t.Errorf("the authenticator ran %d times on an unmatched request, want 0", calls)
	}
}

func TestAuth_NotRunOnHealth(t *testing.T) {
	var calls int
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(&calls)))

	for _, path := range []string{"/health", "/ready"} {
		t.Run(path, func(t *testing.T) {
			res := do(t, srv, "GET", path, "", "Authorization", "Bearer bad")

			if res.Status != 200 {
				t.Errorf("GET %s = %d, want 200 (body %q)", path, res.Status, res.Body)
			}
			if calls != 0 {
				t.Errorf("the authenticator ran %d times, want 0", calls)
			}
		})
	}
}

func TestAuth_RunsBeforeRouteMiddleware(t *testing.T) {
	var calls int
	var seen bool
	srv, _ := newServer(t, httpserver.Config{}, httpserver.WithAuthenticator(bearer(&calls)))
	probe := func(next httpserver.Handler) httpserver.Handler {
		return func(c *httpserver.Ctx) error {
			seen = c.Principal() != nil
			return next(c)
		}
	}
	srv.Group("").Get("/open", func(c *httpserver.Ctx) error { return c.JSON(200, "ok") }, probe)

	do(t, srv, "GET", "/open", "", "Authorization", "Bearer good")

	if calls != 1 || !seen {
		t.Errorf("authenticator calls = %d, principal seen by the middleware = %v, want 1 and true", calls, seen)
	}
}
