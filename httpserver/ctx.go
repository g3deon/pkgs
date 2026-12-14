package httpserver

import (
	"context"
	"io"
	"net/netip"
	"slices"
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
	// peer is the connection's remote address, "ip:port"; "" for a request that has no connection.
	peer() string
	// headerValues is every line of a header, in order: header gives only the first.
	headerValues(name string) []string
	setHeader(name, value string)
	// addHeader keeps the values already set under name.
	addHeader(name, value string)
	query(name string) string
	// param is the percent-decoded value of a path parameter of the matched route.
	param(name string) string
	context() context.Context
	// sendStream writes the status, the headers set so far and a body read from r, with a length of size
	// (chunked when negative), once, after the handler returns.
	sendStream(status int, r io.Reader, size int64)
	// body is the request body, which fails once more than limit bytes are read; bodyExceeded then
	// reports it. A flag, not the error's type: how an error is wrapped is the decoder's business.
	body(limit int64) io.Reader
	bodyExceeded() bool
	// oversized reports a request the engine refused for the size of its body before any handler
	// could read it: the chain answers it as Decode answers a body over the limit.
	oversized() bool
	// match finds the route of the request, nil when none serves it, and makes its parameters readable.
	match() *route
	// send writes the status, the headers set so far and the body, once.
	send(status int, body []byte)
}

// Ctx is a handler's view of one request and its answer. It is valid only during the handler.
type Ctx struct {
	x exchange
	// ctx is the request's context with the handler's deadline (see Server.serve).
	ctx   context.Context
	id    string
	route *route
	// bodyLimit is Config.BodyLimit, after defaults, or the matched route's own: the most Decode and Body read.
	bodyLimit int64
	// debugErrors is Config.DebugErrors: answerError adds the message and the debug text.
	debugErrors bool
	// trusted is Config.TrustedProxies, parsed once.
	trusted []netip.Prefix
	// status is 0 until an answer is written; a second answer is refused and an error returned after
	// one is only logged, so what the client received is what the log says.
	status int
	// principal is the Authenticator's answer for a matched route; nil when anonymous.
	principal Principal
	// failed is an answer that could not be encoded; finish answers it when the handler returns nil.
	failed error
}

// Context ends a little before Config.WriteTimeout, on its own: a handler that has not answered by
// then has run out of its time, and is answered with a 504 when it returns. It also ends when a shutdown past its
// deadline cuts the connections. It does not end when the client leaves: the engine does not tell a
// handler, so a handler that waits on something slow keeps running until its deadline.
func (c *Ctx) Context() context.Context { return c.ctx }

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

// ClientIP is the peer's IP; when the peer is a trusted proxy, the address it says the request came
// from: walking X-Forwarded-For (every line, in order) from the right, the first entry that is not a
// trusted proxy too, as an IP or as ip:port (a client can forge what is on the left, never what a
// proxy of ours appended). When every entry is trusted it is the leftmost. An entry that cannot be
// read, reached before any untrusted one, gives the peer; one to the left of the answer is never
// looked at, so a client's junk cannot hide an address. "" for a request with no connection. It is
// personal data: nothing in this package logs it.
func (c *Ctx) ClientIP() string {
	peer, ok := peerIP(c.x.peer())
	if !ok {
		return ""
	}
	if !c.isTrusted(peer) {
		return peer.String()
	}
	var entries []string
	for _, line := range c.x.headerValues("X-Forwarded-For") {
		entries = slices.AppendSeq(entries, strings.SplitSeq(line, ","))
	}
	var leftmost netip.Addr
	for i := len(entries) - 1; i >= 0; i-- {
		ip, ok := peerIP(strings.TrimSpace(entries[i]))
		if !ok {
			return peer.String()
		}
		if !c.isTrusted(ip) {
			return ip.String()
		}
		leftmost = ip
	}
	if leftmost.IsValid() {
		return leftmost.String()
	}
	return peer.String()
}

func (c *Ctx) isTrusted(ip netip.Addr) bool {
	for _, p := range c.trusted {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func peerIP(remote string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return canonical(ap.Addr()), true
	}
	ip, err := netip.ParseAddr(remote)
	return canonical(ip), err == nil
}

// canonical is the form Prefix.Contains compares: IPv4-mapped IPv6 reads as IPv4, and a zone, which
// no prefix has, is dropped.
func canonical(ip netip.Addr) netip.Addr { return ip.Unmap().WithZone("") }
