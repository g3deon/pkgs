package httpserver

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

var securityHeaders = [...][2]string{
	{"Strict-Transport-Security", "max-age=63072000; includeSubDomains"},
	{"X-Content-Type-Options", "nosniff"},
	{"X-Frame-Options", "DENY"},
	{"Referrer-Policy", "no-referrer"},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'"},
}

// Bounds on client-chosen text that reaches a log line or a fault's pairs.
const (
	maxPathBytes   = 256
	maxMethodBytes = 32
)

// handlerBudget is how long a handler has: Config.WriteTimeout less a margin, so that a handler is
// told it has run out of time and a slow dependency is not waited for past what a client would. The
// engine arms its write deadline only when the handler returns, so an answer that is late is still
// written.
func (s *Server) handlerBudget() time.Duration {
	wt := s.cfg.WriteTimeout
	return wt - min(time.Second, wt/10)
}

// serve is the fixed chain for every request, matched or not: request ID, security headers, then
// the part that can fail (recovery, origins, routing) inside the log-and-answer step, which therefore
// sees every error and every panic.
func (s *Server) serve(x exchange) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(x.context(), s.handlerBudget())
	defer cancel()
	c := &Ctx{x: x, ctx: ctx, id: newID(), bodyLimit: s.cfg.BodyLimit, debugErrors: s.cfg.DebugErrors, trusted: s.trusted}
	// Always generated: a client's own X-Request-ID would let it write into every log line.
	x.setHeader("X-Request-ID", c.id)
	for _, h := range securityHeaders {
		x.setHeader(h[0], h[1])
	}
	s.finish(c, s.guarded(c), start)
}

// guarded is recovery around origins and routing: a panic is an error like any other, with its stack for the log.
// An abort (http.ErrAbortHandler, which a handler can still ask for) is not a failure: it is logged
// as aborted and passed on, so the engine can cut the connection without an answer.
func (s *Server) guarded(c *Ctx) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if isAbort(v) {
				// The one trace of a request that has no answer and no log line of its own.
				s.log.LogAttrs(c.x.context(), slog.LevelWarn, "http.request.aborted", slog.String("correlationID", c.id))
				panic(v)
			}
			err = fault.New(ErrPanic, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
		}
	}()
	// The origins step is before routing: a preflight names a path the client may not be able to
	// call yet, and every answer to an allowed origin, a 404 included, must be readable by it.
	var handled bool
	if handled, err = s.checkOrigin(c); handled || err != nil {
		return err
	}
	return s.dispatch(c)
}

// dispatch finds the route and runs its handler. A path that is not clean, or a method that is not
// served, never reaches the engine's router, which would redirect or answer on its own. A request the
// engine refused for the size of its body has no route: it is answered as Decode answers one over the
// limit, after the origins step and with no authentication.
func (s *Server) dispatch(c *Ctx) error {
	method, path := c.x.method(), c.x.path()
	if c.x.oversized() {
		// The route is not known to the engine here, but its own limit is: a route that opted in answers 413.
		if rt := s.limitedRoute(method, path); rt != nil {
			return bodyTooLarge(rt.bodyLimit)
		}
		return c.tooLarge()
	}
	var rt *route
	if servedMethod(method) && !unclean(path) {
		rt = c.x.match()
	}
	if rt == nil {
		return fault.New(ErrRouteNotFound, "method", cut(method, maxMethodBytes), "path", cut(path, maxPathBytes))
	}
	c.route = rt
	if rt.bodyLimit > 0 {
		c.bodyLimit = rt.bodyLimit
	}
	if err := s.authenticate(c); err != nil {
		return err
	}
	return rt.handler(c)
}

// servedMethod: five methods only. There is no HEAD, and no 405: a status comes only from a kind.
func servedMethod(method string) bool {
	switch method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// finish answers what the handler did not, and writes the request's one log line.
func (s *Server) finish(c *Ctx, err error, start time.Time) {
	level, msg := slog.LevelInfo, "http.request.completed"
	pattern := ""
	if c.route != nil {
		pattern = c.route.pattern
		if c.route.builtin {
			level = slog.LevelDebug
		}
	}
	if err == nil && c.failed != nil {
		err = c.failed
	}
	err = c.endedBy(err)
	if err == nil && c.status == 0 {
		c.write(http.StatusNoContent, nil)
	}
	if err != nil {
		answerError(c, err)
		msg = "http.request.failed"
		level = slog.LevelError
		if fault.Expected(err) {
			level = slog.LevelWarn
		}
	}
	attrs := []slog.Attr{
		slog.String("correlationID", c.id),
		slog.String("method", cut(c.x.method(), maxMethodBytes)),
		slog.String("route", pattern),
		slog.Int("status", c.status),
		slog.Duration("duration", time.Since(start)),
	}
	if err != nil {
		attrs = append(attrs, slog.Any("error", err))
	}
	s.log.LogAttrs(c.x.context(), level, msg, attrs...)
}

// endedBy turns what a handler that ran out of time, or whose client left, did not answer into the
// truth: the deadline is DeadlineExceeded (504, an error of ours) and a context cancelled by anything
// else is Canceled (499, logged and not written, since nobody is there). The engine cancels it only
// when a shutdown cuts the connections; a client leaving does not reach the handler. What the handler
// returned is kept as the cause, unless it is an expected fault of its own, which is an answer that stands.
func (c *Ctx) endedBy(err error) error {
	cause := c.ctx.Err()
	if c.status != 0 || cause == nil {
		return err
	}
	if err != nil && fault.Expected(err) && !errors.Is(err, cause) {
		return err
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		return fault.Wrap(cmp.Or(err, errors.New("handler context ended")), fault.DeadlineExceeded)
	}
	c.status = clientClosedRequest
	return fault.Wrap(cmp.Or(err, errors.New("client left")), fault.Canceled)
}

func newID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:]) // crypto/rand.Read does not fail: it stops the program instead
	return hex.EncodeToString(raw[:])
}

// cut keeps at most n bytes of s without splitting a UTF-8 character, so what a client chose cannot
// grow a log line or make it invalid.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
