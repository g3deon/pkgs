package httpserver

import (
	"errors"
	"io"
	"math"
	"strconv"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// maxRouteLimit keeps a route's limit, with the engine's margin, inside an int.
const maxRouteLimit = math.MaxInt32 - bodySlack

// Body is the request's raw body, read up to the route's body limit (Router.BodyLimit, else
// Config.BodyLimit). It is the way to take what Decode does not read: a multipart form or any other media
// type. Past the limit a Read fails with ErrBodyTooLarge, marked 413 (see Status), and BodyExceeded says
// so. The body is already in memory when the handler runs, so reading it streams nothing from the network.
// The media type is Header("Content-Type"), whose parameters (a multipart boundary) are the handler's to
// parse.
func (c *Ctx) Body() io.Reader {
	return &bodyReader{r: c.x.body(c.bodyLimit), c: c}
}

// BodyExceeded reports whether a read of the body crossed the limit.
func (c *Ctx) BodyExceeded() bool { return c.x.bodyExceeded() }

type bodyReader struct {
	r io.Reader
	c *Ctx
}

func (b *bodyReader) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && b.c.x.bodyExceeded() {
		return n, bodyTooLarge(b.c.bodyLimit)
	}
	return n, err
}

// bodyTooLarge is the answer for a body over its route's own limit: 413, with the limit as metadata.
func bodyTooLarge(limit int64) error {
	return Status(fault.New(ErrBodyTooLarge, fault.Metadata{"maxBytes": strconv.FormatInt(limit, 10)}), 413)
}

// limitedRoute is the route of the request that has a body limit of its own, nil when there is none.
func (s *Server) limitedRoute(method, path string) *route {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rt := range s.routes {
		if rt.bodyLimit > 0 && rt.method == method && matches(rt.segments, path) {
			return rt
		}
	}
	return nil
}

// matches reports whether path, as a client sent it, is the pattern's.
func matches(segments []segment, path string) bool {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != len(segments) {
		return false
	}
	for i, seg := range segments {
		if parts[i] == "" || (!seg.param && parts[i] != seg.text) {
			return false
		}
	}
	return true
}
