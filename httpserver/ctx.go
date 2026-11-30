package httpserver

import (
	"context"
	"io"
	"strings"
)

// exchange is one request and its response as the engine sees them. It is the only door to the
// engine: Ctx and the chain use this interface and never an engine's types, so replacing the engine
// means rewriting engine.go alone.
type exchange interface {
	method() string
	// path is the request path as the client sent it, still escaped.
	path() string
	header(name string) string
	// host is the request's Host: what the client addressed, for comparing with an Origin.
	host() string
	setHeader(name, value string)
	// addHeader keeps the values already set under name.
	addHeader(name, value string)
	query(name string) string
	// param is the percent-decoded value of a path parameter of the matched route.
	param(name string) string
	context() context.Context
	// body is the request body, which fails once more than limit bytes are read; bodyExceeded then
	// reports it. A flag, not the error's type: how an error is wrapped is the decoder's business.
	body(limit int64) io.Reader
	bodyExceeded() bool
	// match finds the route of the request, nil when none serves it, and makes its parameters readable.
	match() *route
	// send writes the status, the headers set so far and the body, once.
	send(status int, body []byte)
}

// Ctx is a handler's view of one request and its answer. It is valid only during the handler.
type Ctx struct {
	x     exchange
	id    string
	route *route
	// bodyLimit is Config.BodyLimit, after defaults: the most Decode reads.
	bodyLimit int64
	// status is 0 until an answer is written; a second answer is refused and an error returned after
	// one is only logged, so what the client received is what the log says.
	status int
	// principal is the Authenticator's answer for a matched route; nil when anonymous.
	principal Principal
	// failed is an answer that could not be encoded; finish answers it when the handler returns nil.
	failed error
}

// Context is canceled when the client goes away.
func (c *Ctx) Context() context.Context { return c.x.context() }

func (c *Ctx) Method() string { return c.x.method() }

// Param is the path segment of the matched route's {name}, percent-decoded; "" when the pattern has none.
func (c *Ctx) Param(name string) string { return c.x.param(name) }

// Query is the first value of the query parameter; "" when absent.
func (c *Ctx) Query(name string) string { return c.x.query(name) }

func (c *Ctx) Header(name string) string { return c.x.header(name) }

// SetHeader sets a response header; it has no effect once an answer is written. Vary is the one
// header it adds to instead of replacing, so a handler's own Vary does not drop the chain's.
func (c *Ctx) SetHeader(name, value string) {
	if strings.EqualFold(name, "Vary") {
		c.x.addHeader(name, value)
		return
	}
	c.x.setHeader(name, value)
}

// CorrelationID is the request's generated ID, also its X-Request-ID answer header and its log key.
func (c *Ctx) CorrelationID() string { return c.id }
