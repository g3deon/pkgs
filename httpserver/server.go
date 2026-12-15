package httpserver

import (
	"cmp"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"sync"
)

// Server is the HTTP edge: routes, the chain and a listener.
type Server struct {
	cfg  Config
	log  *slog.Logger
	opts options
	// origins is Config.Origins as a set, built once.
	origins map[string]struct{}
	// preflightHeaders is Access-Control-Allow-Headers, built once.
	preflightHeaders string
	// trusted is Config.TrustedProxies, parsed once.
	trusted []netip.Prefix

	// mu guards routes and frozen; once builds the engine from them at the first request.
	mu     sync.Mutex
	routes []*route
	frozen bool
	once   sync.Once
	eng    *engine

	life lifecycle
}

// Option configures a Server.
type Option func(*options)

type options struct {
	ready []readyCheck
	auth  Authenticator
}

// New validates cfg and returns a server with nothing bound. A nil logger panics: it is a program
// error, found at start.
func New(cfg Config, logger *slog.Logger, opts ...Option) (*Server, error) {
	if logger == nil {
		panic("httpserver: New needs a logger")
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg.withDefaults(), log: logger, origins: originSet(cfg.Origins), preflightHeaders: allowHeaders(cfg.AllowHeaders), trusted: proxyPrefixes(cfg.TrustedProxies)}
	for _, opt := range opts {
		opt(&s.opts)
	}
	s.mountHealth()
	if s.cfg.DebugErrors {
		// Once, at the start of the log: a setting turned on by a copied file or a derived variable
		// must be seen before the first answer sends a cause to whoever asks.
		s.log.Warn("http.server.debug_errors", "reason", "error answers carry messages and causes; development only")
	}
	return s, nil
}

// Group returns a router under prefix; see Router.Group.
func (s *Server) Group(prefix string, mw ...Middleware) *Router {
	return (&Router{s: s}).Group(prefix, mw...)
}

// register adds a route, panicking on a conflict (see conflicts) or after the routes were frozen.
func (s *Server) register(method, pattern string, h Handler, builtin bool, limit int64) {
	// The router validated each part; the whole can still repeat a parameter across prefix and pattern.
	segments, reason := parsePattern(pattern)
	if reason != "" {
		panic(fmt.Sprintf("httpserver: invalid pattern %q: %s", pattern, reason))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		panic(fmt.Sprintf("httpserver: route %s %q registered after the server started", method, pattern))
	}
	for _, rt := range s.routes {
		if rt.method == method && conflicts(rt.segments, segments) {
			panic(fmt.Sprintf("httpserver: route %s %q conflicts with %s %q", method, pattern, rt.method, rt.pattern))
		}
	}
	s.routes = append(s.routes, &route{method: method, pattern: pattern, segments: segments, handler: h, builtin: builtin, bodyLimit: limit})
}

// Routes lists every mounted route, sorted by pattern then method.
func (s *Server) Routes() []Route {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Route, len(s.routes))
	for i, rt := range s.routes {
		out[i] = Route{Method: rt.method, Pattern: rt.pattern}
	}
	slices.SortFunc(out, func(a, b Route) int {
		return cmp.Or(cmp.Compare(a.Pattern, b.Pattern), cmp.Compare(a.Method, b.Method))
	})
	return out
}

// engine hands the routes to the engine the first time it is needed and freezes them: a route added
// later would be one the engine never knew.
func (s *Server) engine() *engine {
	s.once.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.frozen = true
		s.eng = newEngine(s.routes, s.serve, s.cfg)
	})
	return s.eng
}

// Test sends req through the whole chain in memory: no listener and no socket deadline (the handler's
// context still ends before Config.WriteTimeout). net/http's types are here because a test speaks HTTP
// and they belong to no engine. What happens on a connection has no answer here, and Test reports it
// as an error: a handler that panics with http.ErrAbortHandler (the connection is cut), and a body
// past Config.BodyLimit plus 256 KiB, which the engine refuses before the chain (over the wire that
// is the 400 of Decode). req's own context is not seen by the handler.
func (s *Server) Test(req *http.Request) (*http.Response, error) {
	return s.engine().test(req)
}
