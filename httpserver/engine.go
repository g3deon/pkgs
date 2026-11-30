package httpserver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"
	fiberlog "github.com/gofiber/fiber/v3/log"
)

// engine is Fiber v3 on fasthttp. It is the only file that names Fiber or fasthttp; the engine was
// chosen by tests/bench/httpserver, and every other file reaches it through the exchange interface.
type engine struct {
	app   *fiber.App
	chain func(exchange)

	// base is the context of every request: a client leaving cannot cancel it (fasthttp does not
	// tell a handler), so it ends only when a shutdown has to cut the connections.
	base context.Context
	// cut ends base.
	cut context.CancelFunc

	// mu guards ln and stopped, which a shutdown can reach before or while serve starts.
	mu      sync.Mutex
	ln      *tracking
	stopped bool
}

// The settings the benchmark's gates passed with.
const (
	// maxHeaderBytes is more than any client of this edge sends, where fasthttp's default is 4 KiB
	// and net/http's 1 MiB for each connection an attacker opens. fasthttp bounds it with its read
	// buffer, so it is also the most it holds for one connection.
	maxHeaderBytes = 64 << 10
	// bodySlack is how far past BodyLimit fasthttp reads before it refuses a request and closes the
	// connection with the rest unread: a reset that can discard the answer. The exact limit is
	// enforced where the body is read, so a body inside the slack is answered with the envelope; one
	// past it is refused by fasthttp (see oversized) and its answer may be lost on the wire.
	bodySlack = 256 << 10
)

// quietFiber makes Fiber's own package logger print nothing: its sites that remain reachable (an
// error handler that failed, a shutdown hook) are about clients or about Fiber, not about this
// program, and the request's log line is the only record. fasthttp's logger is already silent.
var quietFiber sync.Once

// newEngine registers every route on Fiber, most specific first because Fiber matches in registration
// order, and hands each request to serve, matched or not: the engine never answers on its own, except
// for what fasthttp refuses before any handler (see the error handler).
func newEngine(routes []*route, serve func(exchange), cfg Config) *engine {
	quietFiber.Do(func() { fiberlog.SetOutput(io.Discard) })
	base, cut := context.WithCancel(context.Background())
	e := &engine{chain: serve, base: base, cut: cut}
	e.app = fiber.New(fiber.Config{
		StrictRouting:           true,
		CaseSensitive:           true,
		DisableHeadAutoRegister: true,
		// Immutable stays off: Fiber's strings point into a buffer it reuses for the next request, and
		// the exchange copies each one it hands out, where Immutable would copy all of them.
		// The path is decoded by the exchange, parameter by parameter: with this on, an encoded slash
		// would split a segment before routing.
		UnescapePath:   false,
		BodyLimit:      int(cfg.BodyLimit) + bodySlack,
		ReadBufferSize: maxHeaderBytes,
		ReadTimeout:    cfg.ReadTimeout,
		WriteTimeout:   cfg.WriteTimeout,
		IdleTimeout:    cfg.IdleTimeout,
		ErrorHandler:   e.refused,
	})
	ordered := slices.Clone(routes)
	slices.SortStableFunc(ordered, func(a, b *route) int {
		return paramCount(a.pattern) - paramCount(b.pattern)
	})
	for _, rt := range ordered {
		e.app.Add([]string{rt.method}, fiberPath(rt.pattern), func(c fiber.Ctx) error {
			e.run(&fiberExchange{c: c, e: e, rt: rt})
			return nil
		})
	}
	return e
}

func paramCount(pattern string) int { return strings.Count(pattern, "{") }

// fiberPath writes a pattern's {name} segments as :name.
func fiberPath(pattern string) string {
	segments := strings.Split(pattern, "/")
	for i, s := range segments {
		if strings.HasPrefix(s, "{") {
			segments[i] = ":" + strings.Trim(s, "{}")
		}
	}
	return strings.Join(segments, "/")
}

// refused is what Fiber and fasthttp call when they refuse a request before a route runs. No route
// and a wrong method go through the chain like any request (it answers both with 90101); a body past
// the limit goes through it too, marked, so the answer is the one Decode gives. The rest (a request
// line or header that cannot be read, headers past 64 KiB, a read that timed out, a method Fiber does
// not know) keep Fiber's plain-text answer: they are not requests, so they have no log line.
func (e *engine) refused(c fiber.Ctx, err error) error {
	var fe *fiber.Error
	if !errors.As(err, &fe) {
		return c.SendStatus(http.StatusInternalServerError)
	}
	switch fe.Code {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		// Fiber names the methods that would have served the path; the chain's 404 does not.
		c.RequestCtx().Response.Header.Del(fiber.HeaderAllow)
		e.run(&fiberExchange{c: c, e: e})
	case http.StatusRequestEntityTooLarge:
		e.run(&fiberExchange{c: c, e: e, tooLarge: true})
	default:
		return fiber.DefaultErrorHandler(c, fe)
	}
	return nil
}

// run is the chain for one request, and the only door to it: fasthttp does not recover a panic, so
// one that got out of the chain would end the program. The chain recovers a handler's panic into a
// 500; what reaches here is an abort (http.ErrAbortHandler, which has no answer) or a failure of the
// chain itself, and the connection is cut, which is what the client of either gets.
func (e *engine) run(x *fiberExchange) {
	defer func() {
		if recover() != nil {
			_ = x.c.RequestCtx().Conn().Close()
		}
	}()
	e.chain(x)
}

// serve answers on ln until it is shut down (nil) or fails.
func (e *engine) serve(ln net.Listener) error {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	e.ln = &tracking{Listener: ln, conns: map[net.Conn]struct{}{}}
	tracked := e.ln
	e.mu.Unlock()
	err := e.app.Listener(tracked, fiber.ListenConfig{DisableStartupMessage: true})
	e.mu.Lock()
	defer e.mu.Unlock()
	// Closing the listener is how a shutdown stops serving, and what Serve reports then is not a failure.
	if e.stopped {
		return nil
	}
	return err
}

// shutdown stops accepting and waits for the requests in flight until ctx ends; then it cuts every
// connection and the handlers' contexts, and returns ctx's error, because fasthttp's shutdown only
// stops waiting.
func (e *engine) shutdown(ctx context.Context) error {
	e.mu.Lock()
	e.stopped = true
	tracked := e.ln
	e.mu.Unlock()
	err := e.app.ShutdownWithContext(ctx)
	// fasthttp closes the listener it knows; one that serve had not yet handed it (a shutdown right
	// after Start) is closed here, which also ends its Accept loop. The second close's error is moot.
	if tracked != nil {
		_ = tracked.Close()
	}
	// Neither is a failure of the stop: a second Shutdown finds the listener already closed, and one
	// before serving began finds nothing running.
	if errors.Is(err, fiber.ErrNotRunning) || errors.Is(err, net.ErrClosed) {
		err = nil
	}
	if err != nil {
		if tracked != nil {
			tracked.closeAll()
		}
		e.cut()
	}
	return err
}

// test runs the request through the whole chain over an in-memory connection, with no timeout. The
// request's own context is not seen by the handler: the connection is Fiber's, not the request's.
func (e *engine) test(req *http.Request) (*http.Response, error) {
	return e.app.Test(req, fiber.TestConfig{Timeout: 0})
}

// isAbort is net/http's deliberate, quiet abort of a response, which a handler can still ask for: the
// chain logs it and passes it on, and run cuts the connection.
func isAbort(v any) bool { return v == http.ErrAbortHandler }

// fiberExchange is one request on Fiber. Every string it hands out is a copy: Fiber's point into
// buffers it reuses once the handler returns, and a string that reaches a log line or a fault's
// pairs can outlive it.
type fiberExchange struct {
	c fiber.Ctx
	e *engine
	// rt is the route Fiber matched; nil when it matched none.
	rt *route
	// tooLarge is set when fasthttp refused the request for the size of its body.
	tooLarge bool
	// exceeded is set by the body reader the moment the limit is crossed.
	exceeded bool
}

func (x *fiberExchange) method() string { return strings.Clone(x.c.Method()) }

// path is read from the request target, as the client sent it: Fiber's own Path is already cleaned
// of "..", "." and "//", which is exactly what unclean has to see.
func (x *fiberExchange) path() string {
	target := x.c.OriginalURL()
	if i := strings.IndexByte(target, '?'); i >= 0 {
		target = target[:i]
	}
	return strings.Clone(target)
}

func (x *fiberExchange) header(name string) string { return strings.Clone(x.c.Get(name)) }
func (x *fiberExchange) host() string              { return string(x.c.RequestCtx().Host()) }

// peer is the connection's address, not Fiber's IP(), which can be rewritten by a proxy header. The
// in-memory connection of Test reports 0.0.0.0:0, which no real peer has: it is no address at all.
func (x *fiberExchange) peer() string {
	addr, ok := x.c.RequestCtx().RemoteAddr().(*net.TCPAddr)
	if !ok || addr == nil || addr.IP == nil || addr.IP.IsUnspecified() {
		return ""
	}
	return addr.String()
}

func (x *fiberExchange) headerValues(name string) []string {
	lines := x.c.RequestCtx().Request.Header.PeekAll(name)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = string(line)
	}
	return out
}

func (x *fiberExchange) setHeader(name, value string) { x.c.Set(name, value) }
func (x *fiberExchange) addHeader(name, value string) {
	x.c.RequestCtx().Response.Header.Add(name, value)
}
func (x *fiberExchange) query(name string) string { return strings.Clone(x.c.Query(name)) }

// param decodes here: Fiber keeps the escapes of a parameter unless UnescapePath is on.
func (x *fiberExchange) param(name string) string {
	v, err := url.PathUnescape(x.c.Params(name))
	if err != nil {
		return ""
	}
	return strings.Clone(v)
}

func (x *fiberExchange) context() context.Context { return x.e.base }

// body is what fasthttp already read, raw: Fiber's Body() would inflate a Content-Encoding the
// client chose, and a few bytes can inflate to more than the limit.
func (x *fiberExchange) body(limit int64) io.Reader {
	return &limitedBody{b: x.c.RequestCtx().Request.Body(), left: limit, x: x}
}

func (x *fiberExchange) bodyExceeded() bool { return x.exceeded }
func (x *fiberExchange) oversized() bool    { return x.tooLarge }

func (x *fiberExchange) send(status int, body []byte) {
	x.c.Status(status)
	// A client that has left cannot be told; the request's log line still says what was answered.
	_ = x.c.Send(body)
}

// match is the route Fiber already matched. The chain asks only for a path that is clean and a
// method it serves, so a route Fiber found for any other request is never used.
func (x *fiberExchange) match() *route { return x.rt }

// errBodyTooLarge is what the body reader returns past the limit; the decoder reports the size from
// the flag, so it never leaves the package.
var errBodyTooLarge = errors.New("httpserver: body over the limit")

// limitedBody reads a body held in memory up to limit bytes, and fails on the next read when more
// remain, as http.MaxBytesReader does: the decoder can tell a body of exactly the limit from one
// that is longer.
type limitedBody struct {
	b    []byte
	left int64
	x    *fiberExchange
}

func (l *limitedBody) Read(p []byte) (int, error) {
	if len(l.b) == 0 {
		return 0, io.EOF
	}
	if l.left == 0 {
		l.x.exceeded = true
		return 0, errBodyTooLarge
	}
	n := copy(p, l.b[:min(int64(len(l.b)), l.left)])
	l.b = l.b[n:]
	l.left -= int64(n)
	return n, nil
}

// tracking remembers the connections it accepted so they can be closed past a shutdown deadline.
type tracking struct {
	net.Listener
	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func (l *tracking) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tc := &trackedConn{Conn: c, l: l}
	l.conns[tc] = struct{}{}
	return tc, nil
}

func (l *tracking) closeAll() {
	l.mu.Lock()
	conns := make([]net.Conn, 0, len(l.conns))
	for c := range l.conns {
		conns = append(conns, c)
	}
	l.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

type trackedConn struct {
	net.Conn
	l *tracking
}

func (c *trackedConn) Close() error {
	c.l.mu.Lock()
	delete(c.l.conns, c)
	c.l.mu.Unlock()
	return c.Conn.Close()
}
