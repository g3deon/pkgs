package email_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

func TestConfig_Tags(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"Host":     `env:"SMTP_HOST" yaml:"host"`,
		"Port":     `env:"SMTP_PORT" yaml:"port" default:"587"`,
		"Security": `env:"SMTP_SECURITY" yaml:"security" default:"starttls" options:"starttls,tls,none"`,
		"Username": `env:"SMTP_USERNAME" yaml:"username"`,
		"Password": `env:"SMTP_PASSWORD" yaml:"password"`,
		"From":     `env:"SMTP_FROM" yaml:"from"`,
		"FromName": `env:"SMTP_FROM_NAME" yaml:"fromName"`,
		"HeloName": `env:"SMTP_HELO_NAME" yaml:"heloName" default:"localhost"`,
		"Timeout":  `env:"SMTP_TIMEOUT" yaml:"timeout" default:"30s"`,
	}
	typ := reflect.TypeFor[email.Config]()
	if typ.NumField() != len(tests) {
		t.Fatalf("Config has %d fields, want %d", typ.NumField(), len(tests))
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			field, ok := typ.FieldByName(name)
			if !ok {
				t.Fatalf("no field %s", name)
			}
			if got := string(field.Tag); got != want {
				t.Errorf("tag = %s, want %s", got, want)
			}
		})
	}
}

func TestNew_Defaults(t *testing.T) {
	t.Parallel()

	sender, err := email.New(email.Config{Host: "smtp.example.com", From: "a@example.com"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// The text is keyed fields, in the shape of the WhatsApp Sender's, with the credentials always
	// shown as [redacted] (set or not, so their presence is not leaked either).
	got := fmt.Sprint(sender)
	for _, want := range []string{
		"host: smtp.example.com", "port: 587", "security: starttls", "username: [redacted]", "password: [redacted]",
		"from: a@example.com", "heloName: localhost", "timeout: 30s",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Sprint(sender) = %q, missing %q", got, want)
		}
	}
	if got := fmt.Sprint(*sender); got != fmt.Sprint(sender) {
		t.Errorf("value prints %q, pointer prints %q", got, fmt.Sprint(sender))
	}
}

func TestNew_Refusals(t *testing.T) {
	t.Parallel()

	valid := email.Config{Host: "smtp.example.com", From: "a@example.com"}
	tests := []struct {
		name        string
		give        func(*email.Config)
		wantSetting string
		wantReason  string
		wantAbsent  string // a fragment of the bad value that must not reach the fault
	}{
		{"empty host", func(c *email.Config) { c.Host = "" }, "Host", "required", ""},
		{"host with a space", func(c *email.Config) { c.Host = "smtp leak.example.com" }, "Host", "invalid character", "smtp leak"},
		{"host with a slash", func(c *email.Config) { c.Host = "smtp.example.com/leak" }, "Host", "invalid character", "/leak"},
		{"host with a newline", func(c *email.Config) { c.Host = "smtp.example.com\nleak" }, "Host", "invalid character", "leak"},
		{"port below range", func(c *email.Config) { c.Port = -1 }, "Port", "out of range", ""},
		{"port above range", func(c *email.Config) { c.Port = 65536 }, "Port", "out of range", "65536"},
		{"unknown security", func(c *email.Config) { c.Security = "ssl" }, "Security", "unknown mode", "ssl"},
		{"none on a remote host", func(c *email.Config) { c.Security = "none" }, "Security", "needs TLS", ""},
		{"none with a username on loopback", func(c *email.Config) {
			c.Host, c.Security, c.Username, c.Password = "127.0.0.1", "none", leakUser, leakPass
		}, "Security", "auth needs TLS", leakUser},
		{"none with only a password on loopback", func(c *email.Config) {
			c.Host, c.Security, c.Password = "localhost", "none", leakPass
		}, "Security", "auth needs TLS", leakPass},
		{"username without password", func(c *email.Config) { c.Username = leakUser }, "Password", "required", leakUser},
		{"password without username", func(c *email.Config) { c.Password = leakPass }, "Username", "required", leakPass},
		{"from is not an address", func(c *email.Config) { c.From = "not-an-address" }, "From", "not an address", "not-an-address"},
		{"from with CRLF", func(c *email.Config) { c.From = "a@example.com\r\nBcc: x@y.com" }, "From", "not an address", "Bcc"},
		{"from is required", func(c *email.Config) { c.From = "" }, "From", "not an address", ""},
		{"from name with a newline", func(c *email.Config) { c.FromName = "Ana\nBcc: x@y.com" }, "FromName", "invalid name", "Bcc"},
		{"helo name with a space", func(c *email.Config) { c.HeloName = "bad name" }, "HeloName", "not a host name", "bad name"},
		{"negative timeout", func(c *email.Config) { c.Timeout = -time.Second }, "Timeout", "negative", "-1s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid
			tt.give(&cfg)
			sender, err := email.New(cfg)
			if sender != nil {
				t.Error("a refused setting still returned a sender")
			}
			if !fault.Is(err, notify.ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
			text := err.Error()
			if want := "setting=" + tt.wantSetting; !strings.Contains(text, want) {
				t.Errorf("err = %q, want %q", text, want)
			}
			if want := "reason=" + tt.wantReason; !strings.Contains(text, want) {
				t.Errorf("err = %q, want %q", text, want)
			}
			if tt.wantAbsent != "" && strings.Contains(text, tt.wantAbsent) {
				t.Errorf("err = %q holds the value %q", text, tt.wantAbsent)
			}
		})
	}
}

func TestNew_NoneOnLoopback(t *testing.T) {
	t.Parallel()

	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		t.Run(host, func(t *testing.T) {
			t.Parallel()
			_, err := email.New(email.Config{Host: host, Security: "none", From: "a@example.com"})
			if err != nil {
				t.Errorf("New: %v", err)
			}
		})
	}
}

func TestRedaction(t *testing.T) {
	t.Parallel()

	const secret = "s3cret-pw"
	cfg := email.Config{Host: "smtp.example.com", Username: leakUser, Password: secret, From: "a@example.com"}
	sender, err := email.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	holder := struct{ Cfg email.Config }{cfg}
	senderHolder := struct{ Sender *email.Sender }{sender}

	var jsonLine, textLine bytes.Buffer
	slog.New(slog.NewJSONHandler(&jsonLine, nil)).Info("settings", slog.Any("cfg", cfg), slog.Any("sender", sender))
	slog.New(slog.NewTextHandler(&textLine, nil)).Info("settings", slog.Any("cfg", cfg), slog.Any("sender", sender))

	outputs := map[string]string{"slog JSON": jsonLine.String(), "slog text": textLine.String()}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%q", "%d"} {
		outputs["Config "+verb] = fmt.Sprintf(verb, cfg)
		outputs["holder of Config "+verb] = fmt.Sprintf(verb, holder)
		outputs["*Config "+verb] = fmt.Sprintf(verb, &cfg)
		outputs["*Sender "+verb] = fmt.Sprintf(verb, sender)
		outputs["Sender "+verb] = fmt.Sprintf(verb, *sender)
		outputs["holder of *Sender "+verb] = fmt.Sprintf(verb, senderHolder)
	}
	for name, got := range outputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(got, secret) {
				t.Errorf("%q holds the password", got)
			}
			if strings.Contains(got, leakUser) {
				t.Errorf("%q holds the username", got)
			}
		})
	}
	for _, name := range []string{"Config %v", "Sender %v", "slog JSON"} {
		if !strings.Contains(outputs[name], "[redacted]") {
			t.Errorf("%s = %q, want the password shown as [redacted]", name, outputs[name])
		}
	}

	t.Run("Config shows an unset password as nothing", func(t *testing.T) {
		t.Parallel()
		bare := email.Config{Host: "smtp.example.com", From: "a@example.com"}
		var line bytes.Buffer
		slog.New(slog.NewJSONHandler(&line, nil)).Info("settings", slog.Any("cfg", bare))
		for name, got := range map[string]string{"Config": fmt.Sprintf("%+v", bare), "slog": line.String()} {
			if strings.Contains(got, "[redacted]") {
				t.Errorf("%s = %q shows a password that is not set", name, got)
			}
		}
	})

	t.Run("Sender prints the same text with credentials or without", func(t *testing.T) {
		t.Parallel()
		bare, err := email.New(email.Config{Host: "smtp.example.com", From: "a@example.com"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			if with, without := fmt.Sprintf(verb, sender), fmt.Sprintf(verb, bare); with != without {
				t.Errorf("%s: with credentials %q, without %q: a Sender must not tell whether they are set", verb, with, without)
			}
		}
	})
}

func TestRedaction_JSON(t *testing.T) {
	t.Parallel()

	const secret = "s3cret-pw"
	cfg := email.Config{Host: "smtp.example.com", Username: leakUser, Password: secret, From: "a@example.com", Timeout: time.Second}
	// An exported field of a struct that a program logs or marshals, as its whole configuration is.
	holder := struct{ Mail email.Config }{cfg}

	var line bytes.Buffer
	slog.New(slog.NewJSONHandler(&line, nil)).Info("settings", slog.Any("holder", holder))
	direct, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	nested, err := json.Marshal(holder)
	if err != nil {
		t.Fatalf("Marshal holder: %v", err)
	}
	pointer, err := json.Marshal(&cfg)
	if err != nil {
		t.Fatalf("Marshal pointer: %v", err)
	}

	for name, got := range map[string]string{
		"slog of a holder": line.String(), "Marshal of a Config": string(direct),
		"Marshal of a holder": string(nested), "Marshal of a *Config": string(pointer),
	} {
		if strings.Contains(got, secret) || strings.Contains(got, leakUser) {
			t.Errorf("%s = %s holds a credential", name, got)
		}
		if !strings.Contains(got, "[redacted]") {
			t.Errorf("%s = %s, want the credentials shown as [redacted]", name, got)
		}
		if !strings.Contains(got, "smtp.example.com") {
			t.Errorf("%s = %s lost the host", name, got)
		}
	}

	// An unset credential is not "[redacted]".
	bare, err := json.Marshal(email.Config{Host: "smtp.example.com", From: "a@example.com"})
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(bare), "[redacted]") {
		t.Errorf("Marshal = %s shows a credential that is not set", bare)
	}
}

// TestRedaction_Limits pins what the redaction of a Config does not cover, as doc.go says: fmt cannot
// call a method on an unexported field, and %p never reaches Format. A change that closes a gap has
// to change this test and the documentation together. A Sender has no such limits, see
// TestRedaction_SenderInAnyPosition.
func TestRedaction_Limits(t *testing.T) {
	t.Parallel()

	const secret = "s3cret-pw"
	cfg := email.Config{Host: "smtp.example.com", Username: leakUser, Password: secret, From: "a@example.com"}
	type hidden struct{ cfg email.Config }

	tests := []struct {
		name string
		got  string
	}{
		{"Config in an unexported field", fmt.Sprintf("%+v", hidden{cfg})},
		{"%p of a Config value", fmt.Sprintf("%p", cfg)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(tt.got, secret) {
				t.Errorf("%q no longer holds the password: update doc.go's list of what is covered, and this test", tt.got)
			}
		})
	}
}

// TestRedaction_SenderInAnyPosition pins that a Sender holds its credentials where fmt cannot print
// them, as the WhatsApp Sender holds its token: whatever verb prints it, and wherever it is held,
// including the positions where fmt never calls Format.
func TestRedaction_SenderInAnyPosition(t *testing.T) {
	t.Parallel()

	const secret = "s3cret-pw"
	sender, err := email.New(email.Config{Host: "smtp.example.com", Username: leakUser, Password: secret, From: "a@example.com"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	type hiddenValue struct{ sender email.Sender }
	type hiddenPointer struct{ sender *email.Sender }
	type exported struct{ Sender email.Sender }

	outputs := map[string]string{}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%q", "%d", "%p"} {
		outputs["*Sender "+verb] = fmt.Sprintf(verb, sender)
		outputs["Sender "+verb] = fmt.Sprintf(verb, *sender)
		outputs["Sender in an unexported field "+verb] = fmt.Sprintf(verb, hiddenValue{*sender})
		outputs["*Sender in an unexported field "+verb] = fmt.Sprintf(verb, hiddenPointer{sender})
		outputs["Sender in an exported field "+verb] = fmt.Sprintf(verb, exported{*sender})
	}
	for name, got := range outputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if strings.Contains(got, secret) {
				t.Errorf("%q holds the password", got)
			}
			if strings.Contains(got, leakUser) {
				t.Errorf("%q holds the username", got)
			}
		})
	}

	t.Run("an unexported Sender tells nothing of whether it has credentials", func(t *testing.T) {
		t.Parallel()
		bare, err := email.New(email.Config{Host: "smtp.example.com", From: "a@example.com"})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		// A func prints as its address, which differs between two values: only the shape is compared.
		address := regexp.MustCompile(`0x[0-9a-f]+`)
		for _, verb := range []string{"%v", "%+v", "%#v"} {
			with := address.ReplaceAllString(fmt.Sprintf(verb, hiddenValue{*sender}), "0x")
			without := address.ReplaceAllString(fmt.Sprintf(verb, hiddenValue{*bare}), "0x")
			if with != without {
				t.Errorf("%s: with credentials %q, without %q: a Sender must not tell whether they are set", verb, with, without)
			}
		}
	})
}
