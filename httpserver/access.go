package httpserver

import (
	"reflect"

	"go.g3deon.com/pkgs/fault"
)

// Principal is the caller as the project defines it: services put a user ID and permissions behind
// it, Atta a named token. A handler takes it back with a type assertion.
type Principal interface{ Can(permission string) bool }

// Authenticator reads the credential from c and says who is calling. No credential is nil, nil
// (anonymous); a bad one is the project's own Unauthenticated fault, answered like any error.
type Authenticator func(c *Ctx) (Principal, error)

// WithAuthenticator sets how callers are identified. Without it every caller is anonymous. A nil
// Principal, or an interface holding a nil pointer, map, slice, function or channel (what `return
// lookup(token)` gives when lookup returns a nil *User), counts as no principal: Principal() is nil.
func WithAuthenticator(a Authenticator) Option {
	return func(o *options) { o.auth = a }
}

// Principal is the caller; nil when anonymous.
func (c *Ctx) Principal() Principal { return c.principal }

// Authenticated refuses an anonymous caller.
func Authenticated() Middleware {
	return func(next Handler) Handler {
		return func(c *Ctx) error {
			if c.principal == nil {
				return fault.New(ErrUnauthenticated)
			}
			return next(c)
		}
	}
}

// Require refuses an anonymous caller, and one the permission is not granted to.
func Require(permission string) Middleware {
	return func(next Handler) Handler {
		return func(c *Ctx) error {
			if c.principal == nil {
				return fault.New(ErrUnauthenticated)
			}
			if !c.principal.Can(permission) {
				return fault.New(ErrPermissionDenied, "permission", permission)
			}
			return next(c)
		}
	}
}

// authenticate runs on a matched project route only: a 404 has no caller to know, and /health and
// /ready must answer to a probe that carries no credential.
func (s *Server) authenticate(c *Ctx) error {
	if s.opts.auth == nil || c.route.builtin {
		return nil
	}
	p, err := s.opts.auth(c)
	if err != nil {
		return err
	}
	if !isNil(p) {
		c.principal = p
	}
	return nil
}

// isNil is true for a nil interface and for one holding a nil of a kind that can be nil: calling a
// method on it would find no caller there, so the guards must not take it for one.
func isNil(p Principal) bool {
	if p == nil {
		return true
	}
	switch v := reflect.ValueOf(p); v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}
