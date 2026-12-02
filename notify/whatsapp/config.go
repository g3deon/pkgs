package whatsapp

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

const (
	defaultBaseURL    = "https://graph.facebook.com"
	defaultAPIVersion = "v27.0"
	defaultTimeout    = 15 * time.Second

	maxPhoneNumberIDDigits = 32
)

// Config is the WhatsApp section of a program's configuration; config fills it. The default tags are
// config's: New applies the same defaults to a literal Config, so a program that builds one in code
// gets them too.
type Config struct {
	Token         string        `env:"WHATSAPP_TOKEN" yaml:"token"` // secret: the environment, or sealed in the stage file
	PhoneNumberID string        `env:"WHATSAPP_PHONE_NUMBER_ID" yaml:"phoneNumberID"`
	APIVersion    string        `env:"WHATSAPP_API_VERSION" yaml:"apiVersion" default:"v27.0"`
	Timeout       time.Duration `env:"WHATSAPP_TIMEOUT" yaml:"timeout" default:"15s"`
}

// Format prints the same text for every verb it is called for, with the token as [redacted] when
// it is set, so a program that prints its whole configuration never shows it. It has a value
// receiver so the value and the pointer are both covered, and a Config held in an exported field
// too. fmt never calls it for %p of a Config value, nor for a Config in an unexported field, which
// print the token; keep a Config out of both.
func (c Config) Format(f fmt.State, _ rune) {
	io.WriteString(f, fmt.Sprintf("whatsapp.Config{Token: %s, PhoneNumberID: %s, APIVersion: %s, Timeout: %s}",
		redacted(c.Token), c.PhoneNumberID, c.APIVersion, c.Timeout))
}

// LogValue covers slog's handlers, which would otherwise marshal the struct and its token.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("token", redacted(c.Token)),
		slog.String("phoneNumberID", c.PhoneNumberID),
		slog.String("apiVersion", c.APIVersion),
		slog.Duration("timeout", c.Timeout),
	)
}

// MarshalJSON writes the view LogValue gives, so a configuration struct that is marshaled or logged
// through slog's JSON handler never shows the token. The keys are the yaml tags'.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Token         string        `json:"token"`
		PhoneNumberID string        `json:"phoneNumberID"`
		APIVersion    string        `json:"apiVersion"`
		Timeout       time.Duration `json:"timeout"`
	}{redacted(c.Token), c.PhoneNumberID, c.APIVersion, c.Timeout})
}

// redacted is the text that stands for a secret: nothing when there is none, so an unset token
// does not look like a set one.
func redacted(secret string) string {
	if secret == "" {
		return ""
	}
	return "[redacted]"
}

// settings is the Config after defaults and the base URL, both validated.
type settings struct {
	token         string
	phoneNumberID string
	apiVersion    string
	timeout       time.Duration
	baseURL       string // without a trailing slash
}

// resolve fills the defaults and validates, returning the first failure. A failure names the
// setting and a word of why, never the value, which may be the token.
func resolve(cfg Config, o options) (settings, error) {
	s := settings{
		token:         cfg.Token,
		phoneNumberID: cfg.PhoneNumberID,
		apiVersion:    cfg.APIVersion,
		timeout:       cfg.Timeout,
		baseURL:       o.baseURL,
	}
	if s.apiVersion == "" {
		s.apiVersion = defaultAPIVersion
	}
	if s.timeout == 0 {
		s.timeout = defaultTimeout
	}
	if s.baseURL == "" {
		s.baseURL = defaultBaseURL
	}

	switch {
	case s.token == "":
		return settings{}, invalidSetting("Token", "required")
	case !isVisibleASCII(s.token):
		// It goes into a header: a space, a control character or a byte outside ASCII would split or
		// corrupt it.
		return settings{}, invalidSetting("Token", "not visible ASCII")
	case s.phoneNumberID == "":
		return settings{}, invalidSetting("PhoneNumberID", "required")
	case !isDigits(s.phoneNumberID, maxPhoneNumberIDDigits):
		// It goes into a path: only digits cannot climb out of it.
		return settings{}, invalidSetting("PhoneNumberID", "not 1 to 32 digits")
	case !isVersion(s.apiVersion):
		return settings{}, invalidSetting("APIVersion", "not a version")
	case s.timeout < 0:
		return settings{}, invalidSetting("Timeout", "negative")
	}
	base, err := checkBaseURL(s.baseURL)
	if err != nil {
		return settings{}, err
	}
	s.baseURL = base
	return s, nil
}

func invalidSetting(setting, reason string) error {
	return fault.New(notify.ErrInvalidConfig, "setting", setting, "reason", reason)
}

// checkBaseURL accepts an absolute https URL with no user info, query or fragment, and http only for
// a loopback host, where the token never leaves the machine. It returns the URL without a trailing
// slash, which the endpoint appends to.
func checkBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", invalidSetting("BaseURL", "not a URL")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", invalidSetting("BaseURL", "scheme must be https")
	case u.Hostname() == "":
		return "", invalidSetting("BaseURL", "no host")
	case u.User != nil:
		return "", invalidSetting("BaseURL", "credentials")
	case u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(raw, "?#"):
		return "", invalidSetting("BaseURL", "query or fragment")
	case u.Scheme == "http" && !isLoopback(u.Hostname()):
		return "", invalidSetting("BaseURL", "needs https")
	}
	// Rebuilt from the parsed URL, which has no query or fragment here, so every slash at the end of
	// the path goes and the endpoint never gets an empty segment.
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	return u.String(), nil
}

// isLoopback is true for the hosts a token may cross in clear because it never leaves the machine.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func isVisibleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// isDigits is true for 1 to limit ASCII digits.
func isDigits(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// isVersion matches ^v[0-9]{1,3}\.[0-9]{1,2}$, the form of Graph API versions ("v27.0"), by hand.
func isVersion(s string) bool {
	rest, ok := strings.CutPrefix(s, "v")
	if !ok {
		return false
	}
	major, minor, ok := strings.Cut(rest, ".")
	return ok && isDigits(major, 3) && isDigits(minor, 2)
}
