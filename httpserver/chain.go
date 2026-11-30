package httpserver

import (
	"crypto/rand"
	"encoding/hex"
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

// serve is the fixed chain for every request, matched or not: request ID, security headers, then
// the part that can fail (recovery, origins, routing) inside the log-and-answer step, which therefore
// sees every error and every panic.
func (s *Server) serve(x exchange) {
	start := time.Now()
	c := &Ctx{x: x, id: newID(), bodyLimit: s.cfg.BodyLimit, trusted: s.trusted}
	// Always generated: a client's own X-Request-ID would let it write into every log line.
	x.setHeader("X-Request-ID", c.id)
	for _, h := range securityHeaders {
		x.setHeader(h[0], h[1])
	}
	s.finish(c, s.guarded(c), start)
}

// guarded is recovery around origins and routing: a panic is an error like any other, with its stack for the log.
// The engine's own abort is not a failure: it is passed on, so the engine can cut the connection.
func (s *Server) guarded(c *Ctx) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if isAbort(v) {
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
// served, never reaches the engine's router, which would redirect or answer on its own.
func (s *Server) dispatch(c *Ctx) error {
	method, path := c.x.method(), c.x.path()
	var rt *route
	if servedMethod(method) && !unclean(path) {
		rt = c.x.match()
	}
	if rt == nil {
		return fault.New(ErrRouteNotFound, "method", cut(method, maxMethodBytes), "path", cut(path, maxPathBytes))
	}
	c.route = rt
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
