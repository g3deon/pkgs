package fiber_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	fiberlib "github.com/gofiber/fiber/v3"
	"go.g3deon.com/pkgs/tests/bench/httpserver/benchkit"
)

var candidate = benchkit.Candidate{Name: "fiber", New: newServer}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkEngine(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }

// stringsMode is how strings read from a request stay valid after the handler returns:
// "immutable" is Fiber's Config.Immutable, "copy" copies in the adaptor with Immutable off, and
// "raw" does neither (Fiber's zero-copy default, which the strings_stable gate must reject).
// BENCH_FIBER_STRINGS picks one so the three can be measured; the default is the shipped one.
var stringsMode = func() string {
	if m := os.Getenv("BENCH_FIBER_STRINGS"); m != "" {
		return m
	}
	return "immutable"
}()

// exchange is one request on both sides of the chain's adaptors.
type exchange struct{ c fiberlib.Ctx }

func (x *exchange) Method() string { return x.c.Method() }

// Path reads the target as sent: Fiber's own Path is already normalized.
func (x *exchange) Path() string {
	target := x.c.OriginalURL()
	if i := strings.IndexByte(target, '?'); i >= 0 {
		target = target[:i]
	}
	path, err := url.PathUnescape(target)
	if err != nil {
		return ""
	}
	return path
}

func (x *exchange) ReqHeader(name string) string { return x.own(x.c.Get(name)) }
func (x *exchange) Query(name string) string     { return x.own(x.c.Query(name)) }

// Param decodes here: Fiber keeps escapes in a parameter unless UnescapePath is on, and that
// setting would also let an encoded slash split a segment before routing.
func (x *exchange) Param(name string) string {
	v, err := url.PathUnescape(x.c.Params(name))
	if err != nil {
		return ""
	}
	return x.own(v)
}

// Body enforces the exact limit: the server's own ceiling is higher (see newServer).
func (x *exchange) Body() io.Reader {
	b := x.c.Body()
	if len(b) > benchkit.BodyLimit {
		return errReader{}
	}
	return bytes.NewReader(b)
}
func (x *exchange) Context() context.Context { return x.c.Context() }
func (x *exchange) SetHeader(name, v string) { x.c.Set(name, v) }
func (x *exchange) Send(status int, b []byte) {
	x.c.Status(status)
	_ = x.c.Send(b)
}

func (x *exchange) own(s string) string {
	if stringsMode == "copy" {
		return strings.Clone(s)
	}
	return s
}

// fiberPath turns {name} segments into :name.
func fiberPath(pattern string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		if strings.HasPrefix(s, "{") {
			segs[i] = ":" + strings.Trim(s, "{}")
		}
	}
	return strings.Join(segs, "/")
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errTooLarge }

var errTooLarge = errors.New("body over the limit")

// bodySlack is how far past the limit fasthttp reads before it refuses a request and closes the
// connection with the rest unread, a reset that can discard the answer. net/http drains the same
// 256 KiB of an unread body before it closes, so both engines tolerate the same overshoot and the
// chain, not the engine, refuses a body past the exact limit.
const bodySlack = 256 << 10

type server struct {
	app      *fiberlib.App
	listener *tracking
}

func newServer(logger *slog.Logger) benchkit.Server {
	chain := benchkit.NewChain(logger)
	app := fiberlib.New(fiberlib.Config{
		StrictRouting:           true,
		CaseSensitive:           true,
		DisableHeadAutoRegister: true,
		Immutable:               stringsMode == "immutable",
		BodyLimit:               benchkit.BodyLimit + bodySlack,
		ReadTimeout:             15 * time.Second,
		WriteTimeout:            30 * time.Second,
		IdleTimeout:             60 * time.Second,
		// What the router and the server refuse before any route runs (no route, wrong method, a
		// body over the limit) arrives here and goes through the same chain.
		ErrorHandler: func(c fiberlib.Ctx, err error) error {
			answer := err
			var fe *fiberlib.Error
			if errors.As(err, &fe) {
				switch fe.Code {
				case http.StatusNotFound, http.StatusMethodNotAllowed:
					answer = benchkit.ErrRouteNotFound
				case http.StatusRequestEntityTooLarge:
					answer = benchkit.ErrInvalidBody
				}
			}
			x := &exchange{c}
			chain.Serve(x, x, func(*benchkit.Ctx) (string, error) { return "", answer })
			return nil
		},
	})
	// Most specific first: Fiber matches in registration order.
	routes := benchkit.Routes()
	slices.SortStableFunc(routes, func(a, b benchkit.Route) int {
		return strings.Count(a.Pattern, "{") - strings.Count(b.Pattern, "{")
	})
	for _, rt := range routes {
		run := func(c *benchkit.Ctx) (string, error) { return rt.Pattern, rt.Handle(c) }
		app.Add([]string{rt.Method}, fiberPath(rt.Pattern), func(c fiberlib.Ctx) error {
			x := &exchange{c}
			chain.Serve(x, x, run)
			return nil
		})
	}
	return &server{app: app}
}

func (s *server) Listen(addr string) (net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s.listener = &tracking{Listener: ln, conns: map[net.Conn]struct{}{}}
	go func() {
		_ = s.app.Listener(s.listener, fiberlib.ListenConfig{DisableStartupMessage: true})
	}()
	return ln.Addr(), nil
}

// Shutdown closes every connection past the deadline, as the package must: fasthttp only stops
// waiting.
func (s *server) Shutdown(ctx context.Context) error {
	err := s.app.ShutdownWithContext(ctx)
	if err != nil {
		s.listener.closeAll()
	}
	return err
}

func (s *server) Test(req *http.Request) (*http.Response, error) {
	return s.app.Test(req, fiberlib.TestConfig{Timeout: 0})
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
