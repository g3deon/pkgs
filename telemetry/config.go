package telemetry

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// defaultEndpoint is what an empty Endpoint means: a collector on the same host, which is also why
// it needs no token.
const defaultEndpoint = "http://localhost:4318"

// Config is the telemetry section of a program's configuration; config fills it. The zero Config is
// valid and off; the default tags are config's, so a literal Config with SampleRatio 0 keeps no new
// trace once it is on.
type Config struct {
	Enabled     bool    `env:"OTEL_ENABLED" yaml:"enabled" default:"false"`
	Endpoint    string  `env:"OTEL_EXPORTER_OTLP_ENDPOINT" yaml:"endpoint" default:"http://localhost:4318"`
	Headers     string  `env:"OTEL_EXPORTER_OTLP_HEADERS"` // secret: env only
	SampleRatio float64 `env:"OTEL_TRACES_SAMPLE_RATIO" yaml:"sampleRatio" default:"1"`
}

// Service names the program on everything it sends (the OpenTelemetry resource).
type Service struct {
	Name        string // service.name, required: "api"
	Version     string // service.version, optional: the build's version
	Environment string // deployment.environment.name, optional: the stage (APP_ENV)
}

// validate runs whether telemetry is on or off, so a typo fails in development before a stage turns
// it on. It returns the first failure and never puts a setting's value in it.
func (c Config) validate(s Service) error {
	endpoint := endpointOrDefault(c.Endpoint)
	u, err := url.Parse(endpoint)
	switch {
	case err != nil:
		return invalidSetting("Endpoint", "not a URL")
	case u.Scheme != "http" && u.Scheme != "https":
		return invalidSetting("Endpoint", "scheme must be http or https")
	case u.Hostname() == "":
		return invalidSetting("Endpoint", "no host")
	case u.User != nil:
		return invalidSetting("Endpoint", "credentials belong in headers")
	case strings.ContainsAny(endpoint, "?#"):
		return invalidSetting("Endpoint", "query or fragment")
	}
	if _, err := parseHeaders(c.Headers); err != nil {
		return err
	}
	if c.Headers != "" && u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return invalidSetting("Endpoint", "headers need https")
	}
	// Negated, so that NaN, which every comparison is false for, is refused too.
	if !(c.SampleRatio >= 0 && c.SampleRatio <= 1) {
		return invalidSetting("SampleRatio", "must be from 0 to 1")
	}
	if s.Name == "" {
		return invalidSetting("Service.Name", "required")
	}
	return nil
}

func endpointOrDefault(endpoint string) string {
	if endpoint == "" {
		return defaultEndpoint
	}
	return endpoint
}

// signalURL is where one signal goes: the endpoint is a base, so a collector behind a path prefix
// ("https://host/otlp/") gets "/otlp/v1/traces".
func signalURL(endpoint, path string) string {
	return strings.TrimSuffix(endpointOrDefault(endpoint), "/") + path
}

func invalidSetting(setting, reason string) error {
	return fault.New(ErrInvalidConfig, "setting", setting, "reason", reason)
}

// isLoopback is true for the hosts a token may cross in clear because it never leaves the machine.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

// isHeaderName is true for an RFC 9110 token. A key that is not one (the "Authorization: Basic x"
// colon form read as a key, say) would pass New and then fail every export with the entry's text in
// the net/http error, a secret in a log line.
func isHeaderName(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// isHeaderValue is true for a value net/http sends: no control character but the tab.
func isHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if c := value[i]; (c < ' ' && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// parseHeaders reads OpenTelemetry's header format: key=value pairs separated by commas, spaces
// around each trimmed, values percent-decoded. Empty text is no headers; in any other text an empty
// entry is refused, and so is a key that is not a header name or a value net/http would refuse. A
// failure names the entry's position, never its text, which may be a secret.
func parseHeaders(text string) (map[string]string, error) {
	headers := map[string]string{}
	if text == "" {
		return headers, nil
	}
	for i, entry := range strings.Split(text, ",") {
		key, value, found := strings.Cut(entry, "=")
		key = strings.TrimSpace(key)
		decoded, err := url.PathUnescape(strings.TrimSpace(value))
		if !found || !isHeaderName(key) || err != nil || !isHeaderValue(decoded) {
			return nil, invalidSetting("Headers", "entry "+strconv.Itoa(i+1)+" is not key=value")
		}
		headers[key] = decoded
	}
	return headers, nil
}
