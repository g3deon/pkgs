package httpserver

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"time"
)

// engine is the standard library's net/http. It is the only file that names http.Server,
// http.ResponseWriter, *http.Request, http.ServeMux and http.Handler; the engine was chosen by
// tests/bench/httpserver, and every other file reaches it through the exchange interface.
type engine struct {
	root http.Handler
	srv  *http.Server
}

// The settings the benchmark's gates passed with. A slow header is never a request a program wants to
// wait for, whatever its read timeout for a body; and 64 KiB of headers is more than any client of
// this edge sends, where net/http's default is 1 MiB for each connection an attacker opens.
const (
	readHeaderTimeout = 5 * time.Second
	maxHeaderBytes    = 64 << 10
)

// newEngine mounts every route on a ServeMux, whose precedence by specificity is the design's rule,
// and hands each request, matched or not, to serve: the engine never answers on its own.
func newEngine(routes []*route, serve func(exchange), cfg Config) *engine {
	mux := http.NewServeMux()
	for _, rt := range routes {
		mux.Handle(rt.method+" "+muxPattern(rt.pattern), found{rt})
	}
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serve(&netExchange{w: w, r: r, mux: mux})
	})
	return &engine{root: root, srv: &http.Server{
		Handler: root,
		// net/http gives the headers ReadHeaderTimeout alone when it is set, and ReadTimeout only from
		// the end of them, so a ReadTimeout below it would not bound a trickle of headers.
		ReadHeaderTimeout: min(readHeaderTimeout, cfg.ReadTimeout),
		MaxHeaderBytes:    maxHeaderBytes,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		// net/http's own lines (a bad request line, a TLS probe) are about clients, not about this
		// program; the request log line is the only record, and a client must not write to the log.
		ErrorLog: log.New(io.Discard, "", 0),
	}}
}

// serve answers on ln until it is shut down (nil) or fails.
func (e *engine) serve(ln net.Listener) error {
	if err := e.srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// shutdown stops accepting and waits for the requests in flight until ctx ends; then it cuts every
// connection and returns ctx's error, because Shutdown alone would leave them running.
func (e *engine) shutdown(ctx context.Context) error {
	err := e.srv.Shutdown(ctx)
	if err != nil {
		_ = e.srv.Close()
	}
	return err
}

// test runs the handler on a recorder: the whole chain, with no listener and no timeout.
func (e *engine) test(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	e.root.ServeHTTP(rec, req)
	return rec.Result(), nil
}

// isAbort is net/http's deliberate, quiet abort of a response; the server recovers it silently.
func isAbort(v any) bool { return v == http.ErrAbortHandler }

// muxPattern: ServeMux reads "/" as "every path", so the root route needs {$} to match only itself.
func muxPattern(pattern string) string {
	if pattern == "/" {
		return "/{$}"
	}
	return pattern
}

// found is what the mux holds for a route: serving it only records which route matched, so the
// chain, not the mux, runs the handler.
type found struct{ rt *route }

func (f found) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.(*netExchange).route = f.rt
}

// netExchange is one request on net/http. It is also the ResponseWriter the mux is handed, so
// found can reach it.
type netExchange struct {
	w     http.ResponseWriter
	r     *http.Request
	mux   *http.ServeMux
	route *route
	// exceeded is set by the body reader the moment the limit is crossed.
	exceeded bool
}

func (x *netExchange) method() string            { return x.r.Method }
func (x *netExchange) path() string              { return x.r.URL.EscapedPath() }
func (x *netExchange) header(name string) string { return x.r.Header.Get(name) }
func (x *netExchange) host() string              { return x.r.Host }
func (x *netExchange) peer() string              { return x.r.RemoteAddr }
func (x *netExchange) headerValues(name string) []string {
	return x.r.Header.Values(name)
}
func (x *netExchange) setHeader(name, value string) { x.w.Header().Set(name, value) }
func (x *netExchange) addHeader(name, value string) { x.w.Header().Add(name, value) }
func (x *netExchange) query(name string) string     { return x.r.URL.Query().Get(name) }
func (x *netExchange) param(name string) string     { return x.r.PathValue(name) }
func (x *netExchange) context() context.Context     { return x.r.Context() }

// body is bounded by the standard library's reader, which also tells the server to close the
// connection after the answer, so what the client still sends is not read. A server's request always
// has a body; one built with http.NewRequest and no reader has none, and reading it would panic.
func (x *netExchange) body(limit int64) io.Reader {
	b := x.r.Body
	if b == nil {
		b = http.NoBody
	}
	return &limitedBody{r: http.MaxBytesReader(x.w, b, limit), x: x}
}

func (x *netExchange) bodyExceeded() bool { return x.exceeded }

// limitedBody records the limit being crossed from the error Read itself returns, before any
// decoder can wrap or replace it.
type limitedBody struct {
	r io.Reader
	x *netExchange
}

func (l *limitedBody) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		l.x.exceeded = true
	}
	return n, err
}

func (x *netExchange) send(status int, body []byte) {
	x.w.WriteHeader(status)
	// A client that has left cannot be told; the request's log line still says what was answered.
	_, _ = x.w.Write(body)
}

// match asks the mux first with Handler, which reports an empty pattern for no route or a wrong
// method, so the mux's own plain-text 404 and 405 are never sent. Only then does it serve, which is
// what sets the path values.
func (x *netExchange) match() *route {
	if _, pattern := x.mux.Handler(x.r); pattern == "" {
		return nil
	}
	x.mux.ServeHTTP(x, x.r)
	return x.route
}

// ResponseWriter, for the mux alone: found writes nothing.
func (x *netExchange) Header() http.Header         { return x.w.Header() }
func (x *netExchange) Write(b []byte) (int, error) { return x.w.Write(b) }
func (x *netExchange) WriteHeader(status int)      { x.w.WriteHeader(status) }
