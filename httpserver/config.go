package httpserver

import (
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// Config is the server's section of a program's configuration; config fills it. A zero field takes
// the default its tag names, so the zero Config is a working server.
type Config struct {
	Address string   `env:"HTTP_ADDRESS" yaml:"address" default:":8080"`
	Origins []string `env:"WEB_ORIGINS" yaml:"origins"`
	// Credentials lets a browser on a listed origin send and read cookies (fetch with credentials
	// "include"): every answer to a listed origin then carries Access-Control-Allow-Credentials. It
	// needs Origins, which are exact and never "*", the only form a browser accepts with credentials.
	Credentials bool `env:"HTTP_CORS_CREDENTIALS" yaml:"credentials"`
	// AllowHeaders are request headers, beyond Authorization and Content-Type, that a preflight
	// allows, such as the one a CSRF check reads.
	AllowHeaders    []string      `env:"HTTP_CORS_HEADERS" yaml:"allowHeaders"`
	TrustedProxies  []string      `env:"HTTP_TRUSTED_PROXIES" yaml:"trustedProxies"`
	BodyLimit       int64         `env:"HTTP_BODY_LIMIT" yaml:"bodyLimit" default:"1048576"`
	ReadTimeout     time.Duration `env:"HTTP_READ_TIMEOUT" yaml:"readTimeout" default:"15s"`
	WriteTimeout    time.Duration `env:"HTTP_WRITE_TIMEOUT" yaml:"writeTimeout" default:"30s"`
	IdleTimeout     time.Duration `env:"HTTP_IDLE_TIMEOUT" yaml:"idleTimeout" default:"60s"`
	ShutdownTimeout time.Duration `env:"HTTP_SHUTDOWN_TIMEOUT" yaml:"shutdownTimeout" default:"10s"`
	// DebugErrors adds the message to every error answer and, for an unexpected fault, its own code
	// and a debug text with the whole chain, which may hold a credential in a URL, a query, personal
	// data or a panic's stack, for anyone who reaches the server. For development only, and yaml only (dev.yml): it has no env tag, so when config fills it
	// no environment variable can turn it on by accident (autoenv.Load called directly would derive one).
	DebugErrors bool `yaml:"debugErrors"`
}

// withDefaults fills what is zero. It runs after validate, so a negative value is never mistaken for
// "unset".
func (c Config) withDefaults() Config {
	if c.Address == "" {
		c.Address = ":8080"
	}
	if c.BodyLimit == 0 {
		c.BodyLimit = 1 << 20
	}
	if c.ReadTimeout == 0 {
		c.ReadTimeout = 15 * time.Second
	}
	if c.WriteTimeout == 0 {
		c.WriteTimeout = 30 * time.Second
	}
	if c.IdleTimeout == 0 {
		c.IdleTimeout = 60 * time.Second
	}
	if c.ShutdownTimeout == 0 {
		c.ShutdownTimeout = 10 * time.Second
	}
	return c
}

// validate names the first bad setting by its yaml key and the reason, never its value: a setting
// may hold something that must not reach a log.
func (c Config) validate() error {
	for _, origin := range c.Origins {
		if reason := originReason(origin); reason != "" {
			return invalidSetting("origins", reason)
		}
	}
	if c.Credentials && len(c.Origins) == 0 {
		return invalidSetting("credentials", "needs origins")
	}
	for _, name := range c.AllowHeaders {
		if name == "*" {
			return invalidSetting("allowHeaders", "wildcard")
		}
		if !fieldName(name) {
			return invalidSetting("allowHeaders", "not a header name")
		}
	}
	for _, proxy := range c.TrustedProxies {
		if _, err := netip.ParsePrefix(proxy); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(proxy); err != nil {
			return invalidSetting("trustedProxies", "not an IP or CIDR prefix")
		}
	}
	negatives := []struct {
		setting string
		value   int64
	}{
		{"bodyLimit", c.BodyLimit},
		{"readTimeout", int64(c.ReadTimeout)},
		{"writeTimeout", int64(c.WriteTimeout)},
		{"idleTimeout", int64(c.IdleTimeout)},
		{"shutdownTimeout", int64(c.ShutdownTimeout)},
	}
	for _, n := range negatives {
		if n.value < 0 {
			return invalidSetting(n.setting, "negative")
		}
	}
	return nil
}

func invalidSetting(setting, reason string) error {
	return fault.New(ErrInvalidConfig, "setting", setting, "reason", reason)
}

// fieldName is RFC 9110's token: a name that cannot smuggle a comma, a space or a line break into
// the preflight's list.
func fieldName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", ch) >= 0:
		default:
			return false
		}
	}
	return true
}

// allowHeaders is the preflight's Access-Control-Allow-Headers: the built-ins, then extra in order,
// leaving out a name already there in any case, since a repeat means nothing to a browser.
func allowHeaders(extra []string) string {
	list := []string{"Authorization", "Content-Type"}
	for _, name := range extra {
		if !slices.ContainsFunc(list, func(have string) bool { return strings.EqualFold(have, name) }) {
			list = append(list, name)
		}
	}
	return strings.Join(list, ", ")
}

// originReason is "" for an origin that is exactly scheme://host[:port], in lowercase: the form a
// browser sends in its Origin header, so a later exact comparison can work.
func originReason(origin string) string {
	if strings.Contains(origin, "*") {
		return "wildcard"
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		origin != strings.ToLower(origin) || origin != u.Scheme+"://"+u.Host || !validPort(u) {
		return "not scheme://host[:port]"
	}
	// A browser leaves the scheme's default port out of the Origin it sends, so the exact comparison
	// would never match an origin written with it.
	if port := u.Port(); (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return "default port"
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return "http outside loopback"
	}
	return ""
}

// validPort accepts no port or one from 1 to 65535. url.Parse takes "host:" and "host:99999", and
// neither is something a browser sends, so an exact comparison would never match them.
func validPort(u *url.URL) bool {
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	rest := strings.TrimPrefix(u.Host, host)
	if rest == "" {
		return true
	}
	port, err := strconv.Atoi(strings.TrimPrefix(rest, ":"))
	return rest[0] == ':' && err == nil && port >= 1 && port <= 65535
}

// loopback lets development use http without a stage setting: production hosts are never these.
func loopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// proxyPrefixes is TrustedProxies as prefixes: a bare IP is a prefix of its whole length, and an
// IPv4-mapped one is written as IPv4, the form ClientIP compares. validate has accepted every entry.
func proxyPrefixes(list []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(list))
	for _, entry := range list {
		p, err := netip.ParsePrefix(entry)
		if err != nil {
			ip := netip.MustParseAddr(entry)
			p = netip.PrefixFrom(ip, ip.BitLen())
		}
		if a := p.Addr(); a.Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
		}
		out = append(out, p)
	}
	return out
}
