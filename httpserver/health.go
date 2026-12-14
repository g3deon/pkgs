package httpserver

import (
	"context"

	"go.g3deon.com/pkgs/fault"
)

type readyCheck struct {
	name  string
	check func(context.Context) error
}

// WithReadyCheck adds a check that GET /ready runs, in the order given, with the request's context.
func WithReadyCheck(name string, check func(context.Context) error) Option {
	return func(o *options) { o.ready = append(o.ready, readyCheck{name, check}) }
}

// mountHealth mounts /health and /ready through the same registration as a project's routes, so a
// project route on either path is a conflict like any other.
func (s *Server) mountHealth() {
	ok := func(c *Ctx) error { return c.JSON(200, map[string]string{"status": "ok"}) }
	ready := func(c *Ctx) error {
		for _, r := range s.opts.ready {
			// The first failure stops the rest: a later check may depend on the one that failed.
			if err := r.check(c.Context()); err != nil {
				return fault.Wrap(err, ErrNotReady, "check", r.name)
			}
		}
		return ok(c)
	}
	s.register("GET", "/health", ok, true, 0)
	s.register("GET", "/ready", ready, true, 0)
}
