package nethttp_test

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"go.g3deon.com/pkgs/tests/bench/httpserver/benchkit"
)

var candidate = benchkit.Candidate{Name: "nethttp", New: newServer}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkEngine(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }

// exchange is one request on both sides of the chain's adaptors. It is also the ResponseWriter
// ServeMux is handed, so the route's handler can find it again.
type exchange struct {
	w     http.ResponseWriter
	r     *http.Request
	ctx   *benchkit.Ctx
	route string
	err   error
}

func (x *exchange) Method() string               { return x.r.Method }
func (x *exchange) Path() string                 { return x.r.URL.Path }
func (x *exchange) ReqHeader(name string) string { return x.r.Header.Get(name) }
func (x *exchange) Param(name string) string     { return x.r.PathValue(name) }
func (x *exchange) Query(name string) string     { return x.r.URL.Query().Get(name) }
func (x *exchange) Body() io.Reader              { return http.MaxBytesReader(x.w, x.r.Body, benchkit.BodyLimit) }
func (x *exchange) Context() context.Context     { return x.r.Context() }
func (x *exchange) SetHeader(name, value string) { x.w.Header().Set(name, value) }
func (x *exchange) Header() http.Header          { return x.w.Header() }
func (x *exchange) Write(b []byte) (int, error)  { return x.w.Write(b) }
func (x *exchange) WriteHeader(status int)       { x.w.WriteHeader(status) }
func (x *exchange) Send(status int, body []byte) {
	x.w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	x.w.WriteHeader(status)
	_, _ = x.w.Write(body)
}

// routeHandler is what the mux holds; the chain calls it through ServeMux so path values are set.
type routeHandler struct {
	pattern string
	handle  benchkit.Handler
}

func (h routeHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	x := w.(*exchange)
	x.route = h.pattern
	x.err = h.handle(x.ctx)
}

type server struct {
	srv  *http.Server
	root http.Handler
}

func newServer(logger *slog.Logger) benchkit.Server {
	chain := benchkit.NewChain(logger)
	mux := http.NewServeMux()
	for _, rt := range benchkit.Routes() {
		mux.Handle(rt.Method+" "+rt.Pattern, routeHandler{rt.Pattern, rt.Handle})
	}
	// Unmatched and wrong-method requests are found with Handler before the mux can answer them
	// itself with its plain-text 404 or 405.
	run := func(c *benchkit.Ctx) (string, error) {
		x := c.Request.(*exchange)
		if _, pattern := mux.Handler(x.r); pattern == "" {
			return "", benchkit.ErrRouteNotFound
		}
		x.ctx = c
		mux.ServeHTTP(x, x.r)
		return x.route, x.err
	}
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x := &exchange{w: w, r: r}
		chain.Serve(x, x, run)
	})
	return &server{
		root: root,
		srv: &http.Server{
			Handler:           root,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
			ErrorLog:          log.New(io.Discard, "", 0),
		},
	}
}

func (s *server) Listen(addr string) (net.Addr, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	go func() { _ = s.srv.Serve(ln) }()
	return ln.Addr(), nil
}

func (s *server) Shutdown(ctx context.Context) error {
	err := s.srv.Shutdown(ctx)
	if err != nil {
		_ = s.srv.Close()
	}
	return err
}

func (s *server) Test(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	s.root.ServeHTTP(rec, req)
	return rec.Result(), nil
}
