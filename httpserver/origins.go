package httpserver

import (
	"net/url"

	"go.g3deon.com/pkgs/fault"
)

// maxOriginBytes bounds the client-chosen Origin that reaches a fault's pairs.
const maxOriginBytes = 256

// originSet is the exact set of Config.Origins, which New already checked to be what a browser sends.
func originSet(list []string) map[string]struct{} {
	set := make(map[string]struct{}, len(list))
	for _, origin := range list {
		set[origin] = struct{}{}
	}
	return set
}

// checkOrigin is the chain's origins step, before routing. It marks the answer for an allowed
// origin, whatever the answer turns out to be, answers a preflight itself (handled is then true) and
// refuses a cross-site write.
func (s *Server) checkOrigin(c *Ctx) (handled bool, err error) {
	origin := c.x.header("Origin")
	_, allowed := s.origins[origin]
	if len(s.origins) > 0 {
		// On every answer, with or without an Origin: a cache that stored one without
		// Access-Control-Allow-Origin must not hand it to an allowed origin.
		c.x.addHeader("Vary", "Origin")
	}
	if allowed {
		c.x.setHeader("Access-Control-Allow-Origin", origin)
		c.x.setHeader("Access-Control-Expose-Headers", "X-Request-ID, Retry-After, Location")
		if s.cfg.Credentials {
			c.x.setHeader("Access-Control-Allow-Credentials", "true")
		}
	}
	if c.x.method() == "OPTIONS" && origin != "" && c.x.header("Access-Control-Request-Method") != "" {
		if !allowed {
			return false, crossOrigin(origin)
		}
		c.x.setHeader("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
		c.x.setHeader("Access-Control-Allow-Headers", s.preflightHeaders)
		c.x.setHeader("Access-Control-Max-Age", "600")
		c.write(204, nil)
		return true, nil
	}
	if writes(c.x.method()) && !allowed && crossSite(c, origin) {
		return false, crossOrigin(origin)
	}
	return false, nil
}

func crossOrigin(origin string) error {
	return fault.New(ErrCrossOrigin, "origin", cut(origin, maxOriginBytes))
}

func writes(method string) bool {
	switch method {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

// crossSite is the rule of Go's http.CrossOriginProtection, written here because the engine is not
// net/http: fetch metadata decides when the browser sent it, and otherwise the Origin's host must
// be the Host. A request with neither header (a CLI, another service) is not a browser's.
func crossSite(c *Ctx, origin string) bool {
	if site := c.x.header("Sec-Fetch-Site"); site != "" {
		return site != "same-origin" && site != "none"
	}
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err != nil || u.Host != c.x.host()
}
