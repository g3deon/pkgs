package httpserver

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"github.com/gofiber/fiber/v3"
	fiberlog "github.com/gofiber/fiber/v3/log"
	"github.com/valyala/fasthttp"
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

	// chunked keeps a copy of the headers of each chunked request in flight, keyed by weak pointer
	// to the header fasthttp reads into: when such a body is over the limit fasthttp resets the
	// request before it reports it, and the copy is what is left of the method, target and origin.
	// It is deleted when its request ends (see forget), so it holds at most one copy for each request
	// in flight, and a request that never ended (the connection died mid-body) is swept when the
	// pointer's object is gone. live is its size; sweepAt is the size that triggers the sweep.
	chunked sync.Map
	live    atomic.Int64
	sweepAt atomic.Int64

	// mu guards ln and stopped, which a shutdown can reach before or while serve starts.
	mu      sync.Mutex
	ln      *tracking
	stopped bool
}

// The settings the benchmark's gates passed with.
const (
	// readHeaderTimeout is how long a request has to send its headers, as net/http's own
	// ReadHeaderTimeout was; fasthttp has no such setting, so it is its ReadTimeout (see newEngine).
	readHeaderTimeout = 5 * time.Second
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
		UnescapePath: false,
		// Clamped: Fiber reads the sum as an int and replaces one that is not positive with its own
		// 4 MiB, so a huge limit must not wrap around into that.
		BodyLimit: int(min(cfg.BodyLimit, int64(math.MaxInt-bodySlack))) + bodySlack,
		// fasthttp parses a multipart body before the handler runs, spilling large files to temporary
		// files, and then rebuilds Body() from the parsed form with the fields before the files: the
		// body Ctx.Body returns must be the bytes the client sent, in the order it sent them.
		DisablePreParseMultipartForm: true,
		ReadBufferSize:               maxHeaderBytes,
		// fasthttp reads the headers under its ReadTimeout and the body under the one HeaderReceived
		// answers with, so the headers get the short bound and the body the whole of Config.ReadTimeout.
		ReadTimeout:  min(readHeaderTimeout, cfg.ReadTimeout),
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
		ErrorHandler: e.refused,
	})
	// fasthttp's own messages quote the request it could not read; nothing it logs or answers may.
	e.app.Server().SecureErrorLogMessage = true
	// Fiber wraps this callback with its own when the server starts, and keeps ours.
	limited := limitedRoutes(routes)
	e.app.Server().HeaderReceived = func(h *fasthttp.RequestHeader) fasthttp.RequestConfig {
		if h.ContentLength() == -1 {
			e.keepChunked(h)
		}
		conf := fasthttp.RequestConfig{ReadTimeout: cfg.ReadTimeout}
		// A route that opted into a larger body gets a larger cap, for its own requests only: every
		// other request keeps the engine's cap, Config.BodyLimit and its margin.
		if limit := limited.limitOf(string(h.Method()), string(h.RequestURI())); limit > 0 {
			conf.MaxRequestBodySize = int(limit) + bodySlack
		}
		return conf
	}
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

// firstSweep is how many copies may be held before a sweep looks for dead ones.
const firstSweep = 1024

// keepChunked copies the headers of a chunked request, whose body fasthttp may reset them with.
func (e *engine) keepChunked(h *fasthttp.RequestHeader) {
	saved := &fasthttp.RequestHeader{}
	h.CopyTo(saved)
	if _, loaded := e.chunked.Swap(weak.Make(h), saved); !loaded && e.live.Add(1) > max(e.sweepAt.Load(), firstSweep) {
		e.sweep()
	}
}

// sweep drops the copies whose header is gone with its connection: a request that died mid-body has
// no end to delete them at.
func (e *engine) sweep() {
	e.chunked.Range(func(k, _ any) bool {
		if k.(weak.Pointer[fasthttp.RequestHeader]).Value() != nil {
			return true
		}
		if _, ok := e.chunked.LoadAndDelete(k); ok {
			e.live.Add(-1)
		}
		return true
	})
	e.sweepAt.Store(2 * e.live.Load())
}

// forget deletes the copy of a request that has ended, answered or not; most requests have none, and
// they do not pay for looking.
func (e *engine) forget(h *fasthttp.RequestHeader) {
	if e.live.Load() > 0 {
		e.take(h)
	}
}

func (e *engine) take(h *fasthttp.RequestHeader) *fasthttp.RequestHeader {
	saved, ok := e.chunked.LoadAndDelete(weak.Make(h))
	if !ok {
		return nil
	}
	e.live.Add(-1)
	return saved.(*fasthttp.RequestHeader)
}

// restored is the headers a chunked request had before fasthttp reset them, when it did, and nil
// otherwise. A request that is intact still has headers (a Host or a Content-Length at least), so an
// empty one is the proof that this is the reset one.
func (e *engine) restored(h *fasthttp.RequestHeader) *fasthttp.RequestHeader {
	if h.Len() != 0 {
		return nil
	}
	return e.take(h)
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
	defer e.forget(&c.RequestCtx().Request.Header)
	var fe *fiber.Error
	if !errors.As(err, &fe) {
		return e.plain(c, http.StatusInternalServerError)
	}
	switch fe.Code {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		// Fiber names the methods that would have served the path; the chain's 404 does not.
		c.RequestCtx().Response.Header.Del(fiber.HeaderAllow)
		e.run(&fiberExchange{c: c, e: e})
	case http.StatusRequestEntityTooLarge:
		e.run(&fiberExchange{c: c, e: e, tooLarge: true, saved: e.restored(&c.RequestCtx().Request.Header)})
	default:
		// Fiber's own text is fasthttp's error, which quotes the request line or header it could not
		// read: the status is kept, and the body is its standard text.
		return e.plain(c, fe.Code)
	}
	return nil
}

func (e *engine) plain(c fiber.Ctx, status int) error {
	c.Status(status)
	c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
	return c.SendString(http.StatusText(status))
}

// run is the chain for one request, and the only door to it: fasthttp does not recover a panic, so
// one that got out of the chain would end the program. The chain recovers a handler's panic into a
// 500; what reaches here is an abort (http.ErrAbortHandler, which has no answer) or a failure of the
// chain itself, and the connection is cut, which is what the client of either gets.
func (e *engine) run(x *fiberExchange) {
	defer e.forget(&x.c.RequestCtx().Request.Header)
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
	// saved is the request's headers as they were, when fasthttp reset them while refusing its body:
	// what the exchange reads is then read from it. nil otherwise.
	saved *fasthttp.RequestHeader
	// sent is set once the answer is written: a header set after it would change what the client
	// already has, in this engine's buffers.
	sent bool
	// exceeded is set by the body reader the moment the limit is crossed.
	exceeded bool
}

func (x *fiberExchange) method() string {
	if x.saved != nil {
		return string(x.saved.Method())
	}
	return strings.Clone(x.c.Method())
}

// path is read from the request target, as the client sent it: Fiber's own Path is already cleaned
// of "..", "." and "//", which is exactly what unclean has to see.
func (x *fiberExchange) path() string {
	target := x.c.OriginalURL()
	if x.saved != nil {
		target = string(x.saved.RequestURI())
	}
	if i := strings.IndexByte(target, '?'); i >= 0 {
		target = target[:i]
	}
	// An absolute-form target (a proxy's, "GET http://host/path") names the same path.
	if !strings.HasPrefix(target, "/") {
		if _, rest, ok := strings.Cut(target, "://"); ok {
			target = "/"
			if i := strings.IndexByte(rest, '/'); i >= 0 {
				target = rest[i:]
			}
		}
	}
	return strings.Clone(target)
}

func (x *fiberExchange) header(name string) string {
	if x.saved != nil {
		return string(x.saved.Peek(name))
	}
	return strings.Clone(x.c.Get(name))
}

func (x *fiberExchange) host() string {
	if x.saved != nil {
		return string(x.saved.Host())
	}
	return string(x.c.RequestCtx().Host())
}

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
	header := &x.c.RequestCtx().Request.Header
	if x.saved != nil {
		header = x.saved
	}
	lines := header.PeekAll(name)
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = string(line)
	}
	return out
}

func (x *fiberExchange) setHeader(name, value string) {
	if !x.sent {
		x.c.Set(name, value)
	}
}

func (x *fiberExchange) addHeader(name, value string) {
	if !x.sent {
		x.c.RequestCtx().Response.Header.Add(name, value)
	}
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

func (x *fiberExchange) sendStream(status int, r io.Reader, size int64) {
	x.sent = true
	x.c.Status(status)
	// SendStream only records the reader; fasthttp reads it, and closes it when it can, as it writes.
	_ = x.c.SendStream(r, int(size))
}

func (x *fiberExchange) send(status int, body []byte) {
	x.sent = true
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

// limitedSet is the routes that opted into a body limit of their own, for the header callback, which runs
// before any route is matched.
type limitedSet []*route

func limitedRoutes(routes []*route) limitedSet {
	var out limitedSet
	for _, rt := range routes {
		if rt.bodyLimit > 0 {
			out = append(out, rt)
		}
	}
	return out
}

// limitOf is the largest limit among the routes the request can be: 0 when it is none of them.
func (l limitedSet) limitOf(method, target string) int64 {
	var limit int64
	for _, rt := range l {
		if rt.method == method && matches(rt.segments, target) {
			limit = max(limit, rt.bodyLimit)
		}
	}
	return limit
}
