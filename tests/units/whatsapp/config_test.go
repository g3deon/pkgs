package whatsapp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/whatsapp"
)

func TestConfig_Tags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                           string
		wantEnv, wantYAML, wantDefault string
	}{
		{"Token", "WHATSAPP_TOKEN", "token", ""},
		{"PhoneNumberID", "WHATSAPP_PHONE_NUMBER_ID", "phoneNumberID", ""},
		{"APIVersion", "WHATSAPP_API_VERSION", "apiVersion", "v27.0"},
		{"Timeout", "WHATSAPP_TIMEOUT", "timeout", "15s"},
	}
	typ := reflect.TypeFor[whatsapp.Config]()
	if typ.NumField() != len(tests) {
		t.Fatalf("Config has %d fields, the design has %d", typ.NumField(), len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, ok := typ.FieldByName(tt.name)
			if !ok {
				t.Fatalf("no field %s", tt.name)
			}
			if got := f.Tag.Get("env"); got != tt.wantEnv {
				t.Errorf("env = %q, want %q", got, tt.wantEnv)
			}
			if got := f.Tag.Get("yaml"); got != tt.wantYAML {
				t.Errorf("yaml = %q, want %q", got, tt.wantYAML)
			}
			if got := f.Tag.Get("default"); got != tt.wantDefault {
				t.Errorf("default = %q, want %q", got, tt.wantDefault)
			}
			if got := f.Tag.Get("options"); got != "" {
				t.Errorf("options = %q, want none", got)
			}
		})
	}
}

func TestNew_Defaults(t *testing.T) {
	t.Parallel()

	g := newFakeGraph(t, nil)
	s := newSender(t, g, testConfig())

	if _, err := s.SendTemplate(context.Background(), validTemplate()); err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	reqs := g.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake saw %d requests, want 1", len(reqs))
	}
	if want := "/v27.0/" + testPhoneNumberID + "/messages"; reqs[0].Path != want {
		t.Errorf("path = %q, want %q", reqs[0].Path, want)
	}

	// The exact text is the builder's, asserted here: the endpoint's parts and the timeout.
	got := fmt.Sprint(s)
	for _, want := range []string{g.URL, "v27.0", testPhoneNumberID, "15s"} {
		if !strings.Contains(got, want) {
			t.Errorf("fmt.Sprint(sender) = %q, want it to hold %q", got, want)
		}
	}
}

func TestNew_Overrides(t *testing.T) {
	t.Parallel()

	g := newFakeGraph(t, nil)
	cfg := testConfig()
	cfg.APIVersion = "v25.0"
	cfg.Timeout = 3 * time.Second
	s := newSender(t, g, cfg)

	if _, err := s.SendTemplate(context.Background(), validTemplate()); err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	if want := "/v25.0/" + testPhoneNumberID + "/messages"; g.Requests()[0].Path != want {
		t.Errorf("path = %q, want %q", g.Requests()[0].Path, want)
	}
	if got := fmt.Sprint(s); !strings.Contains(got, "3s") || !strings.Contains(got, "v25.0") {
		t.Errorf("fmt.Sprint(sender) = %q, want the overrides", got)
	}
}

func TestNew_Refusals(t *testing.T) {
	t.Parallel()

	with := func(mutate func(*whatsapp.Config)) whatsapp.Config {
		cfg := testConfig()
		mutate(&cfg)
		return cfg
	}
	tests := []struct {
		name        string
		giveConfig  whatsapp.Config
		giveOptions []whatsapp.Option
		wantSetting string
		wantReason  string
		giveValue   string // the refused value, which the error must never show
	}{
		{"empty token", with(func(c *whatsapp.Config) { c.Token = "" }), nil, "Token", "required", ""},
		{"token with a newline", with(func(c *whatsapp.Config) { c.Token = "EAAG\nX-Evil: 1" }), nil, "Token", "not visible ASCII", "X-Evil"},
		{"token with a space", with(func(c *whatsapp.Config) { c.Token = "EAAG tok" }), nil, "Token", "not visible ASCII", "EAAG"},
		{"token with a non-ASCII letter", with(func(c *whatsapp.Config) { c.Token = "EAAGñ" }), nil, "Token", "not visible ASCII", "EAAG"},
		{"empty phone number ID", with(func(c *whatsapp.Config) { c.PhoneNumberID = "" }), nil, "PhoneNumberID", "required", ""},
		{"phone number ID with a letter", with(func(c *whatsapp.Config) { c.PhoneNumberID = "12a" }), nil, "PhoneNumberID", "not 1 to 32 digits", "12a"},
		{"phone number ID as a path", with(func(c *whatsapp.Config) { c.PhoneNumberID = "../x" }), nil, "PhoneNumberID", "not 1 to 32 digits", "../x"},
		{"phone number ID of 33 digits", with(func(c *whatsapp.Config) { c.PhoneNumberID = strings.Repeat("7", 33) }), nil, "PhoneNumberID", "not 1 to 32 digits", "7777"},
		{"version without v", with(func(c *whatsapp.Config) { c.APIVersion = "27.0" }), nil, "APIVersion", "not a version", "27.0"},
		{"version without minor", with(func(c *whatsapp.Config) { c.APIVersion = "v27" }), nil, "APIVersion", "not a version", "v27"},
		{"version as a path", with(func(c *whatsapp.Config) { c.APIVersion = "v27.0/../" }), nil, "APIVersion", "not a version", "v27.0/"},
		{"negative timeout", with(func(c *whatsapp.Config) { c.Timeout = -time.Second }), nil, "Timeout", "negative", ""},
		{"base URL ftp", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("ftp://x")}, "BaseURL", "scheme must be https", "ftp"},
		{"base URL http off loopback", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("http://example.com")}, "BaseURL", "needs https", "example.com"},
		{"base URL host that starts like loopback", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("http://127.0.0.1.example.com")}, "BaseURL", "needs https", "example.com"},
		{"base URL localhost as a subdomain prefix", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("http://localhost.example.com")}, "BaseURL", "needs https", "example.com"},
		{"base URL with user info", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("https://u:p@x")}, "BaseURL", "credentials", "u:p"},
		{"base URL with a query", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("https://x?q=1")}, "BaseURL", "query or fragment", "q=1"},
		{"base URL with a fragment", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("https://x#zz9")}, "BaseURL", "query or fragment", "zz9"},
		{"base URL without a host", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("https://")}, "BaseURL", "no host", ""},
		{"base URL that is not a URL", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("not a url")}, "BaseURL", "scheme must be https", "not a url"},
		{"base URL with a control character", testConfig(), []whatsapp.Option{whatsapp.WithBaseURL("https://x\n.example.com")}, "BaseURL", "not a URL", "example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, err := whatsapp.New(tt.giveConfig, tt.giveOptions...)
			if err == nil {
				t.Fatalf("New succeeded with %v", s)
			}
			if !fault.Is(err, notify.ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
			if want := "setting=" + tt.wantSetting + " reason=" + tt.wantReason; !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want it to hold %q", err, want)
			}
			if tt.giveValue != "" && strings.Contains(err.Error(), tt.giveValue) {
				t.Errorf("err = %q holds the value %q", err, tt.giveValue)
			}
			if tt.giveConfig.Token != "" && strings.Contains(err.Error(), tt.giveConfig.Token) {
				t.Errorf("err = %q holds the token", err)
			}
		})
	}
}

func TestNew_HTTPLoopbackAccepted(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, giveBaseURL string }{
		{"IPv4", "http://127.0.0.1:8080"},
		{"localhost", "http://localhost"},
		{"IPv6", "http://[::1]:8080"},
		{"https off loopback", "https://graph.example.com/proxy/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := whatsapp.New(testConfig(), whatsapp.WithBaseURL(tt.giveBaseURL)); err != nil {
				t.Errorf("New(%s) = %v, want it accepted", tt.giveBaseURL, err)
			}
		})
	}
}

func TestRedaction(t *testing.T) {
	t.Parallel()

	const token = "s3cret-token"
	cfg := whatsapp.Config{Token: token, PhoneNumberID: testPhoneNumberID}
	g := newFakeGraph(t, nil)
	sender := newSender(t, g, cfg)

	values := map[string]any{
		"Config":                  cfg,
		"&Config":                 &cfg,
		"exported Config field":   struct{ Cfg whatsapp.Config }{cfg},
		"*Sender":                 sender,
		"Sender":                  *sender,
		"unexported Sender":       struct{ s whatsapp.Sender }{*sender},
		"unexported *Sender":      struct{ s *whatsapp.Sender }{sender},
		"Sender in a slice":       []whatsapp.Sender{*sender},
		"Config in a map's value": map[string]whatsapp.Config{"cfg": cfg},
	}
	for name, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
			t.Run(name+" "+verb, func(t *testing.T) {
				t.Parallel()
				if got := fmt.Sprintf(verb, v); strings.Contains(got, token) {
					t.Errorf("%s of %s holds the token: %s", verb, name, got)
				}
			})
		}
	}

	t.Run("redacted marker", func(t *testing.T) {
		t.Parallel()
		if got := fmt.Sprint(cfg); !strings.Contains(got, "[redacted]") {
			t.Errorf("fmt.Sprint(cfg) = %q, want the token shown as [redacted]", got)
		}
		if got := fmt.Sprint(sender); !strings.Contains(got, "[redacted]") {
			t.Errorf("fmt.Sprint(sender) = %q, want the token shown as [redacted]", got)
		}
		if got := fmt.Sprint(whatsapp.Config{PhoneNumberID: "1"}); strings.Contains(got, "[redacted]") {
			t.Errorf("an empty token printed as [redacted]: %s", got)
		}
	})

	t.Run("slog", func(t *testing.T) {
		t.Parallel()
		for name, newHandler := range map[string]func(*bytes.Buffer) slog.Handler{
			"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
			"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		} {
			var buf bytes.Buffer
			slog.New(newHandler(&buf)).Info("x", slog.Any("cfg", cfg), slog.Any("sender", sender))
			if strings.Contains(buf.String(), token) {
				t.Errorf("%s line holds the token: %s", name, buf.String())
			}
		}
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", slog.Any("cfg", cfg))
		if !strings.Contains(buf.String(), `"token":"[redacted]"`) || !strings.Contains(buf.String(), testPhoneNumberID) {
			t.Errorf("json line = %s, want the token redacted and the rest shown", buf.String())
		}
	})
}

// TestRedaction_JSON covers a configuration struct that a program logs through slog's JSON handler
// or marshals itself: Config is an exported field there, so its MarshalJSON is what runs.
func TestRedaction_JSON(t *testing.T) {
	t.Parallel()

	const token = "s3cret-token"
	type appConfig struct {
		WhatsApp whatsapp.Config `json:"whatsapp"`
		Name     string          `json:"name"`
	}
	cfg := whatsapp.Config{Token: token, PhoneNumberID: testPhoneNumberID, APIVersion: "v27.0", Timeout: 15 * time.Second}
	app := appConfig{WhatsApp: cfg, Name: "atta"}

	t.Run("json.Marshal", func(t *testing.T) {
		t.Parallel()
		for name, v := range map[string]any{"Config": cfg, "&Config": &cfg, "nested": app, "&nested": &app, "slice": []whatsapp.Config{cfg}} {
			got, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("%s: Marshal: %v", name, err)
			}
			if strings.Contains(string(got), token) {
				t.Errorf("%s: JSON holds the token: %s", name, got)
			}
		}
		got, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var view map[string]any
		if err := json.Unmarshal(got, &view); err != nil {
			t.Fatalf("not JSON: %v: %s", err, got)
		}
		if view["token"] != "[redacted]" || view["phoneNumberID"] != testPhoneNumberID || view["apiVersion"] != "v27.0" {
			t.Errorf("JSON = %s, want the token redacted and the rest shown", got)
		}
	})

	t.Run("an unset token is not marked", func(t *testing.T) {
		t.Parallel()
		got, err := json.Marshal(whatsapp.Config{PhoneNumberID: "1"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got), "redacted") {
			t.Errorf("an empty token printed as redacted: %s", got)
		}
	})

	t.Run("slog JSON handler", func(t *testing.T) {
		t.Parallel()
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", slog.Any("app", app), slog.Any("app ptr", &app))
		if strings.Contains(buf.String(), token) {
			t.Errorf("line holds the token: %s", buf.String())
		}
		if !strings.Contains(buf.String(), "[redacted]") {
			t.Errorf("line = %s, want the token shown as [redacted]", buf.String())
		}
	})
}

// TestRedaction_Limits pins what doc.go says Config cannot cover: fmt hands a value to Format for
// every verb except %p, and never to a field it cannot reach, so those two cases print the token.
// If one stops printing it, the documented limit is out of date and doc.go should shrink.
func TestRedaction_Limits(t *testing.T) {
	t.Parallel()

	const token = "s3cret-token"
	cfg := whatsapp.Config{Token: token, PhoneNumberID: testPhoneNumberID}

	t.Run("%p of a Config value", func(t *testing.T) {
		t.Parallel()
		if got := fmt.Sprintf("%p", cfg); !strings.Contains(got, token) {
			t.Errorf("%%p printed %q: fmt now redacts it, so doc.go's limit is out of date", got)
		}
	})
	t.Run("a Config in an unexported field", func(t *testing.T) {
		t.Parallel()
		if got := fmt.Sprintf("%v", struct{ cfg whatsapp.Config }{cfg}); !strings.Contains(got, token) {
			t.Errorf("%%v printed %q: fmt now redacts it, so doc.go's limit is out of date", got)
		}
	})
}
