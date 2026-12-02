package email

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// The defaults of an empty field, which are also the default tags: config fills them from the tags,
// and New fills what a literal Config left at zero.
const (
	defaultPort     = 587
	defaultSecurity = securityStartTLS
	defaultHelo     = "localhost"
	defaultTimeout  = 30 * time.Second
)

// How the connection is secured.
const (
	securityStartTLS = "starttls" // plain connect, then STARTTLS, which is required
	securityTLS      = "tls"      // TLS from the first byte, port 465 by custom
	securityNone     = "none"     // no TLS: loopback with no credentials only
)

// redacted is what a secret prints as when it is set. An empty one prints as nothing, so a log line
// tells "not configured" from "hidden".
const redacted = "[redacted]"

// The reasons of ErrInvalidConfig: a closed set, documented in doc.go, so a value is never quoted to
// say what is wrong with it.
const (
	reasonRequired     = "required"
	reasonCharacter    = "invalid character"
	reasonOutOfRange   = "out of range"
	reasonUnknownMode  = "unknown mode"
	reasonNeedsTLS     = "needs TLS"
	reasonAuthNeedsTLS = "auth needs TLS"
	reasonNotAddress   = "not an address"
	reasonInvalidName  = "invalid name"
	reasonNotHostname  = "not a host name"
	reasonNegative     = "negative"
)

// What a host name may be (RFC 1035): 253 bytes in labels of 63.
const (
	maxHostnameLen      = 253
	maxHostnameLabelLen = 63
)

// Config is the email section of a program's configuration; config fills it. A zero Port, Security,
// HeloName or Timeout takes the default, whether it comes from a literal Config, the environment or
// the YAML file.
type Config struct {
	Host     string        `env:"SMTP_HOST" yaml:"host"`
	Port     int           `env:"SMTP_PORT" yaml:"port" default:"587"`
	Security string        `env:"SMTP_SECURITY" yaml:"security" default:"starttls" options:"starttls,tls,none"`
	Username string        `env:"SMTP_USERNAME" yaml:"username"`
	Password string        `env:"SMTP_PASSWORD" yaml:"password"` // secret: the environment, or sealed in the stage file
	From     string        `env:"SMTP_FROM" yaml:"from"`         // the default sender's address
	FromName string        `env:"SMTP_FROM_NAME" yaml:"fromName"`
	HeloName string        `env:"SMTP_HELO_NAME" yaml:"heloName" default:"localhost"`
	Timeout  time.Duration `env:"SMTP_TIMEOUT" yaml:"timeout" default:"30s"`
}

// withDefaults fills what a literal Config left at zero.
func (c Config) withDefaults() Config {
	if c.Port == 0 {
		c.Port = defaultPort
	}
	if c.Security == "" {
		c.Security = defaultSecurity
	}
	if c.HeloName == "" {
		c.HeloName = defaultHelo
	}
	if c.Timeout == 0 {
		c.Timeout = defaultTimeout
	}
	return c
}

// validate checks a Config after withDefaults and returns the first failure, in the design's order.
// It never puts a setting's value in the fault: a username and a password are secrets and a host is
// the program's own word, but one rule for all keeps a leak from being decided case by case.
func (c Config) validate() error {
	switch {
	case c.Host == "":
		return invalidSetting("Host", reasonRequired)
	case strings.ContainsFunc(c.Host, isHostBreaker):
		return invalidSetting("Host", reasonCharacter)
	case c.Port < 1 || c.Port > 65535:
		return invalidSetting("Port", reasonOutOfRange)
	case c.Security != securityStartTLS && c.Security != securityTLS && c.Security != securityNone:
		return invalidSetting("Security", reasonUnknownMode)
	}
	if c.Security == securityNone {
		if !isLoopback(c.Host) {
			return invalidSetting("Security", reasonNeedsTLS)
		}
		// The check comes before the pairing below: a username alone with none is refused here, for
		// its cleartext, and not for its missing password.
		if c.Username != "" || c.Password != "" {
			return invalidSetting("Security", reasonAuthNeedsTLS)
		}
	}
	switch {
	case c.Username != "" && c.Password == "":
		return invalidSetting("Password", reasonRequired)
	case c.Password != "" && c.Username == "":
		return invalidSetting("Username", reasonRequired)
	}
	if err := (notify.Address{Email: c.From}).Validate(); err != nil {
		return fault.Wrap(err, notify.ErrInvalidConfig, "setting", "From", "reason", reasonNotAddress)
	}
	if err := (notify.Address{Name: c.FromName, Email: c.From}).Validate(); err != nil {
		return fault.Wrap(err, notify.ErrInvalidConfig, "setting", "FromName", "reason", reasonInvalidName)
	}
	switch {
	case !isHostname(c.HeloName):
		return invalidSetting("HeloName", reasonNotHostname)
	case c.Timeout < 0:
		return invalidSetting("Timeout", reasonNegative)
	}
	return nil
}

func invalidSetting(setting, reason string) error {
	return fault.New(notify.ErrInvalidConfig, "setting", setting, "reason", reason)
}

// isHostBreaker is true for what would turn a host into something else once it is joined to a port
// or written to a command: a space, a slash or a control character.
func isHostBreaker(r rune) bool {
	return r == ' ' || r == '/' || r < 0x20 || (r >= 0x7f && r <= 0x9f)
}

// isLoopback is true for the hosts a connection may leave in clear because it never leaves the
// machine.
func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

// isHostname is true for LDH labels of 1 to 63 bytes joined by dots, each starting and ending with a
// letter or a digit: what EHLO takes.
func isHostname(s string) bool {
	if s == "" || len(s) > maxHostnameLen {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > maxHostnameLabelLen || !isAlnum(label[0]) || !isAlnum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !isAlnum(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// secret is what a credential prints as: nothing when it is not set, so "not configured" and "hidden"
// stay apart.
func secret(s string) string {
	if s == "" {
		return ""
	}
	return redacted
}

// Format prints the same text for every verb, so a Config shows no credential when it is printed
// directly or held in an exported field of a struct that is printed, with every verb but %p. The
// username goes too: with SES it is an access key id. It has a value receiver, so the value and the
// pointer are both covered.
//
// What it cannot cover: fmt never calls a method on an unexported field, so a Config held in one
// prints its fields as they are, and %p never reaches Format. A test pins both limits. A Sender has
// neither: it holds its credentials in a closure.
func (c Config) Format(f fmt.State, verb rune) {
	io.WriteString(f, "email.Config{Host: "+c.Host+
		", Port: "+strconv.Itoa(c.Port)+
		", Security: "+c.Security+
		", Username: "+secret(c.Username)+
		", Password: "+secret(c.Password)+
		", From: "+c.From+
		", FromName: "+c.FromName+
		", HeloName: "+c.HeloName+
		", Timeout: "+c.Timeout.String()+"}")
}

// LogValue covers slog's JSON handler, which would otherwise marshal the struct and its password.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("host", c.Host),
		slog.Int("port", c.Port),
		slog.String("security", c.Security),
		slog.String("username", secret(c.Username)),
		slog.String("password", secret(c.Password)),
		slog.String("from", c.From),
		slog.String("fromName", c.FromName),
		slog.String("heloName", c.HeloName),
		slog.Duration("timeout", c.Timeout),
	)
}

// MarshalJSON writes the same redacted view as LogValue, so a Config in an exported field of a struct
// that is marshaled (or that slog's JSON handler marshals) leaks nothing either. It has a value
// receiver: the value and the pointer are both covered. Loading is unaffected: config and autoenv
// read into a Config and never marshal it.
func (c Config) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Host     string        `json:"host"`
		Port     int           `json:"port"`
		Security string        `json:"security"`
		Username string        `json:"username"`
		Password string        `json:"password"`
		From     string        `json:"from"`
		FromName string        `json:"fromName"`
		HeloName string        `json:"heloName"`
		Timeout  time.Duration `json:"timeout"`
	}{c.Host, c.Port, c.Security, secret(c.Username), secret(c.Password), c.From, c.FromName, c.HeloName, c.Timeout})
}
