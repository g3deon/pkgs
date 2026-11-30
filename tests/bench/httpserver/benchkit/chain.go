// Package benchkit holds the server every httpserver engine candidate is asked to be, and the gates,
// findings and benchmarks that measure it. The shipped chain (request ID, security headers, log and
// answer, recovery, the envelope) is written once here against two small adaptors, Request and
// Response, so an engine's package only translates its own request and response types and registers
// Routes. Each candidate is its own test binary, so two engines never share a process.
package benchkit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BodyLimit is the largest request body the chain accepts.
const BodyLimit = 1 << 20

// Candidate is one engine as the benchmark sees it.
type Candidate struct {
	Name string
	New  func(log *slog.Logger) Server
}

// Server is what the gates and benchmarks need of an engine's server.
type Server interface {
	Listen(addr string) (net.Addr, error)
	// Shutdown stops accepting and waits for requests in flight until ctx ends; past it, it closes
	// every connection and returns an error.
	Shutdown(ctx context.Context) error
	Test(req *http.Request) (*http.Response, error)
}

// Request is what the chain and the handlers read from an engine's request.
type Request interface {
	Method() string
	// Path is the percent-decoded path exactly as the client sent it, before the engine cleans it.
	Path() string
	ReqHeader(name string) string
	// Param is the percent-decoded value of a route parameter.
	Param(name string) string
	Query(name string) string
	// Body is limited to BodyLimit bytes.
	Body() io.Reader
	Context() context.Context
}

// Response is what the chain writes to an engine's response.
type Response interface {
	SetHeader(name, value string)
	// Send writes the status, the headers set so far and the body, once, with its Content-Length.
	Send(status int, body []byte)
}

// Handler answers by calling c.JSON, or returns the error to be answered.
type Handler func(c *Ctx) error

// Route is one handler on one pattern (`GET /orders/{id}` is Method GET, Pattern /orders/{id}).
type Route struct {
	Method, Pattern string
	Handle          Handler
}

// Ctx is a handler's view of one request.
type Ctx struct {
	Request
	res    Response
	status int
}

// fault stands in for the package's faults: the envelope's numbers belong to benchkit, which
// imports no fault package.
type fault struct {
	code    int
	status  int
	message string
	level   slog.Level
}

func (f *fault) Error() string { return f.message }

var (
	// ErrRouteNotFound is answered for a path or method no route has.
	ErrRouteNotFound error = &fault{90101, http.StatusNotFound, "Route not found", slog.LevelWarn}
	// ErrInvalidBody is answered for a body that is too large, malformed or has unknown fields.
	ErrInvalidBody error = &fault{90102, http.StatusBadRequest, "The request body is invalid", slog.LevelWarn}

	errOrderNotFound error = &fault{10801, http.StatusNotFound, "Order not found", slog.LevelWarn}
	errInternal      error = &fault{12, http.StatusInternalServerError, "Internal server error", slog.LevelError}
)

type envelope struct {
	Data  any        `json:"data"`
	Error *errorBody `json:"error"`
}

type errorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type order struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Status   string `json:"status"`
	Total    int64  `json:"total"`
	Currency string `json:"currency"`
}

type line struct {
	SKU   string `json:"sku"`
	Label string `json:"label"`
	Qty   int    `json:"qty"`
	Price int64  `json:"price"`
}

type newOrder struct {
	Customer string `json:"customer"`
	Currency string `json:"currency"`
	Notes    string `json:"notes"`
	Lines    []line `json:"lines"`
}

type created struct {
	ID string `json:"id"`
	newOrder
}

// JSON writes the success envelope.
func (c *Ctx) JSON(status int, v any) error {
	body, err := json.Marshal(envelope{Data: v})
	if err != nil {
		return err
	}
	c.send(status, body)
	return nil
}

func (c *Ctx) send(status int, body []byte) {
	c.res.SetHeader("Content-Type", "application/json")
	c.res.Send(status, body)
	c.status = status
}

// Decode reads the body strictly: unknown fields and anything after the value are refused.
func (c *Ctx) Decode(v any) error {
	dec := json.NewDecoder(c.Body())
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return ErrInvalidBody
	}
	if _, err := dec.Token(); err != io.EOF {
		return ErrInvalidBody
	}
	return nil
}

// Probe state the gates read; a candidate's test binary runs one gate at a time, so a package-level
// value is enough and the Server interface stays as small as the plan names it.
var probe struct {
	mu   sync.Mutex
	kept [][3]string
	// slowEnded receives one value whenever /slow returns because its context ended.
	slowEnded chan struct{}
}

func init() { probe.slowEnded = make(chan struct{}, 64) }

func resetKept() {
	probe.mu.Lock()
	probe.kept = nil
	probe.mu.Unlock()
}

// Routes are the routes every candidate registers, parameter route first on purpose: an engine that
// needs literal-first registration sorts them itself.
func Routes() []Route {
	return []Route{
		{"GET", "/orders/{id}", func(c *Ctx) error {
			id := c.Param("id")
			if id == "0" {
				return errOrderNotFound
			}
			return c.JSON(http.StatusOK, order{ID: id, Customer: "Ada Lovelace", Status: "open", Total: 125000, Currency: "USD"})
		}},
		{"GET", "/orders/count", func(c *Ctx) error {
			return c.JSON(http.StatusOK, map[string]int{"count": 7})
		}},
		{"POST", "/orders", func(c *Ctx) error {
			var in newOrder
			if err := c.Decode(&in); err != nil {
				return err
			}
			return c.JSON(http.StatusCreated, created{ID: "1001", newOrder: in})
		}},
		{"GET", "/echo/{v}", func(c *Ctx) error {
			return c.JSON(http.StatusOK, c.Param("v"))
		}},
		{"GET", "/keep/{v}", func(c *Ctx) error {
			triple := [3]string{c.Param("v"), c.Query("q"), c.ReqHeader("X-K")}
			probe.mu.Lock()
			probe.kept = append(probe.kept, triple)
			probe.mu.Unlock()
			return c.JSON(http.StatusOK, "kept")
		}},
		{"GET", "/panic", func(c *Ctx) error {
			panic("boom")
		}},
		{"GET", "/slow", func(c *Ctx) error {
			ms := 5000
			if v, err := strconv.Atoi(c.Query("ms")); err == nil {
				ms = v
			}
			timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				return c.JSON(http.StatusOK, "done")
			case <-c.Context().Done():
				select {
				case probe.slowEnded <- struct{}{}:
				default:
				}
				return c.JSON(http.StatusOK, "canceled")
			}
		}},
	}
}

var securityHeaders = [...][2]string{
	{"Strict-Transport-Security", "max-age=63072000; includeSubDomains"},
	{"X-Content-Type-Options", "nosniff"},
	{"X-Frame-Options", "DENY"},
	{"Referrer-Policy", "no-referrer"},
	{"Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'"},
}

// Chain is the shipped chain, one per server.
type Chain struct {
	log *slog.Logger
}

func NewChain(log *slog.Logger) *Chain { return &Chain{log: log} }

// Serve answers one request: a request ID, the security headers, recovery, the route found by run,
// the envelope and one log line. run finds the route and calls its handler, returning the route's
// pattern; an engine that found no route returns ErrRouteNotFound.
func (ch *Chain) Serve(req Request, res Response, run func(c *Ctx) (route string, err error)) {
	start := time.Now()
	id := newID()
	res.SetHeader("X-Request-ID", id)
	for _, h := range securityHeaders {
		res.SetHeader(h[0], h[1])
	}
	c := &Ctx{Request: req, res: res}
	route, stack, err := ch.run(c, run)
	if err != nil {
		var f *fault
		if !errors.As(err, &f) {
			f = errInternal.(*fault)
		}
		if c.status == 0 {
			body, _ := json.Marshal(envelope{Error: &errorBody{Code: f.code, Message: f.message}})
			c.send(f.status, body)
		}
		attrs := []slog.Attr{
			slog.String("correlationID", id), slog.String("method", req.Method()), slog.String("route", route),
			slog.Int("status", c.status), slog.Duration("duration", time.Since(start)), slog.Any("error", err),
		}
		if stack != "" {
			attrs = append(attrs, slog.String("stack", stack))
		}
		ch.log.LogAttrs(req.Context(), f.level, "http.request.failed", attrs...)
		return
	}
	if c.status == 0 {
		c.res.Send(http.StatusNoContent, nil)
		c.status = http.StatusNoContent
	}
	ch.log.LogAttrs(req.Context(), slog.LevelInfo, "http.request.completed",
		slog.String("correlationID", id), slog.String("method", req.Method()), slog.String("route", route),
		slog.Int("status", c.status), slog.Duration("duration", time.Since(start)))
}

// run is where a panic becomes an error and an unclean path is refused before the engine can
// redirect or rewrite it.
func (ch *Chain) run(c *Ctx, run func(c *Ctx) (string, error)) (route, stack string, err error) {
	defer func() {
		if recover() != nil {
			err, stack = errInternal, string(debug.Stack())
		}
	}()
	if unclean(c.Path()) {
		return "", "", ErrRouteNotFound
	}
	route, err = run(c)
	return route, "", err
}

// unclean reports a path with an empty, `.` or `..` segment; ServeMux would redirect it and Fiber
// would normalize it, and neither answer is the envelope.
func unclean(path string) bool {
	if path == "/" {
		return false
	}
	if !strings.HasPrefix(path, "/") {
		return true
	}
	for seg := range strings.SplitSeq(path[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return true
		}
	}
	return false
}

func newID() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	var out [32]byte
	hex.Encode(out[:], raw[:])
	return string(out[:])
}
