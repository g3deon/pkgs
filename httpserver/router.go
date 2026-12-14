package httpserver

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Handler answers one request: it writes with c.JSON or c.Page, or returns the error to be answered.
type Handler func(c *Ctx) error

// Middleware wraps a handler; the one given first runs outermost.
type Middleware func(next Handler) Handler

// Route is one mounted method and pattern, as Server.Routes lists them.
type Route struct{ Method, Pattern string }

// Router mounts routes under a prefix with the middleware of its groups.
type Router struct {
	s      *Server
	prefix string
	mws    []Middleware
	// limit is the body limit of the routes mounted here, 0 for Config.BodyLimit.
	limit int64
}

// Group returns a router under prefix (one of the pattern rules, or "") whose routes run mw first.
// A bad prefix panics: registration is program start, where a mistake must stop the program.
func (r *Router) Group(prefix string, mw ...Middleware) *Router {
	if prefix != "" {
		if _, reason := parsePattern(prefix); reason != "" {
			panic(fmt.Sprintf("httpserver: invalid group prefix %q: %s", prefix, reason))
		}
	}
	return &Router{s: r.s, prefix: join(r.prefix, prefix), mws: slices.Concat(r.mws, mw), limit: r.limit}
}

// BodyLimit returns a router whose routes, and those of the groups made from it, accept a request body
// of up to limit bytes instead of Config.BodyLimit: the opt-in of a route that takes an upload. The
// body is held in memory up to the limit, so keep it as small as the route needs. It applies to the
// routes mounted afterwards, to Decode as well as Body, and a body over it is answered 413 (see Status
// and ErrBodyTooLarge). A limit under 1 panics, as a bad pattern does.
func (r *Router) BodyLimit(limit int64) *Router {
	if limit < 1 || limit > maxRouteLimit {
		panic(fmt.Sprintf("httpserver: invalid body limit %d: must be from 1 to %d", limit, int64(maxRouteLimit)))
	}
	return &Router{s: r.s, prefix: r.prefix, mws: r.mws, limit: limit}
}

func (r *Router) Get(pattern string, h Handler, mw ...Middleware)  { r.handle("GET", pattern, h, mw) }
func (r *Router) Post(pattern string, h Handler, mw ...Middleware) { r.handle("POST", pattern, h, mw) }
func (r *Router) Put(pattern string, h Handler, mw ...Middleware)  { r.handle("PUT", pattern, h, mw) }
func (r *Router) Patch(pattern string, h Handler, mw ...Middleware) {
	r.handle("PATCH", pattern, h, mw)
}
func (r *Router) Delete(pattern string, h Handler, mw ...Middleware) {
	r.handle("DELETE", pattern, h, mw)
}

func (r *Router) handle(method, pattern string, h Handler, mw []Middleware) {
	if _, reason := parsePattern(pattern); reason != "" {
		panic(fmt.Sprintf("httpserver: invalid pattern %q: %s", pattern, reason))
	}
	r.s.register(method, join(r.prefix, pattern), wrap(h, slices.Concat(r.mws, mw)), false, r.limit)
}

// wrap puts the first middleware outermost.
func wrap(h Handler, mws []Middleware) Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// join is the full pattern of pattern under prefix; the route "/" of a group is the prefix itself.
func join(prefix, pattern string) string {
	switch {
	case prefix == "" || prefix == "/":
		return pattern
	case pattern == "/":
		return prefix
	}
	return prefix + pattern
}

// route is one mounted pattern. builtin marks /health and /ready, which log at debug and skip the
// authenticator.
type route struct {
	method, pattern string
	segments        []segment
	handler         Handler
	builtin         bool
	// bodyLimit is the route's own body limit; 0 is Config.BodyLimit.
	bodyLimit int64
}

type segment struct {
	text  string
	param bool
}

// parsePattern reports why a pattern is not one of the design's: "/" or "/"-separated segments, each
// a literal or a {name} parameter; no trailing "/", no empty, "." or ".." segment, no wildcard.
func parsePattern(pattern string) (segments []segment, reason string) {
	if pattern == "/" {
		return nil, ""
	}
	if !strings.HasPrefix(pattern, "/") {
		return nil, "must start with /"
	}
	names := map[string]bool{}
	for text := range strings.SplitSeq(pattern[1:], "/") {
		switch {
		case text == "":
			return nil, "empty segment"
		case text == "." || text == "..":
			return nil, "dot segment"
		case text[0] == '{':
			name := strings.TrimSuffix(text[1:], "}")
			if !strings.HasSuffix(text, "}") || !validName(name) {
				return nil, "bad parameter"
			}
			if names[name] {
				return nil, "repeated parameter"
			}
			names[name] = true
			segments = append(segments, segment{text: name, param: true})
		case !validLiteral(text):
			return nil, "bad literal"
		default:
			segments = append(segments, segment{text: text})
		}
	}
	return segments, ""
}

// validName is a letter then letters or digits: what OpenAPI and ServeMux both accept.
func validName(name string) bool {
	if name == "" || !isLetter(name[0]) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isLetter(name[i]) && !isDigit(name[i]) {
			return false
		}
	}
	return true
}

func validLiteral(text string) bool {
	for i := 0; i < len(text); i++ {
		c := text[i]
		if !isLetter(c) && !isDigit(c) && !strings.ContainsRune("._~-", rune(c)) {
			return false
		}
	}
	return true
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }

// conflicts is the rule of Go's ServeMux for patterns of one method: they conflict when one path can
// match both and neither matches a strict subset of the other's paths. Of two that overlap, one is
// more specific when it has the literal at every position where they differ.
func conflicts(a, b []segment) bool {
	if len(a) != len(b) {
		return false
	}
	aMoreSpecific, bMoreSpecific := false, false
	for i := range a {
		switch {
		case a[i].param && b[i].param:
		case a[i].param:
			bMoreSpecific = true
		case b[i].param:
			aMoreSpecific = true
		case a[i].text != b[i].text:
			return false
		}
	}
	return aMoreSpecific == bMoreSpecific
}

// unclean reports a request path (as the client sent it, still escaped) with an empty, "." or ".."
// segment, escaped or not. ServeMux would redirect such a path and any other engine might clean it;
// neither answer is the envelope, so the chain refuses it first.
func unclean(path string) bool {
	if path == "/" {
		return false
	}
	if !strings.HasPrefix(path, "/") {
		return true
	}
	for text := range strings.SplitSeq(path[1:], "/") {
		decoded, err := url.PathUnescape(text)
		if err != nil || decoded == "" || decoded == "." || decoded == ".." {
			return true
		}
	}
	return false
}
