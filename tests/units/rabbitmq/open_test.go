package rabbitmq_test

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// secret is the password every URL below carries: it must never reach an error or a log.
const secret = "s3cr3t"

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// logLine is what a service's logger writes for an error.
func logLine(err error) string {
	var b bytes.Buffer
	slog.New(slog.NewJSONHandler(&b, nil)).Error("x", "error", err)
	return b.String()
}

func TestConfig_Tags(t *testing.T) {
	typ := reflect.TypeFor[rabbitmq.Config]()

	url, _ := typ.FieldByName("URL")
	if got := url.Tag.Get("env"); got != "RABBITMQ_URL" {
		t.Errorf("URL env tag = %q, want RABBITMQ_URL", got)
	}
	if got := url.Tag.Get("required"); got != "true" {
		t.Errorf("URL required tag = %q, want true", got)
	}
	if _, ok := url.Tag.Lookup("yaml"); ok {
		t.Error("URL has a yaml tag: a secret is environment only")
	}

	exchange, _ := typ.FieldByName("Exchange")
	for key, want := range map[string]string{"env": "RABBITMQ_EXCHANGE", "yaml": "exchange", "default": "events"} {
		if got := exchange.Tag.Get(key); got != want {
			t.Errorf("Exchange %s tag = %q, want %q", key, got, want)
		}
	}

	embedded, ok := typ.FieldByName("Config")
	if !ok {
		t.Fatal("no embedded Config field")
	}
	if !embedded.Anonymous || embedded.Type != reflect.TypeFor[messaging.Config]() {
		t.Errorf("Config field = %v (anonymous %v), want the embedded messaging.Config", embedded.Type, embedded.Anonymous)
	}
	if embedded.Tag != "" {
		t.Errorf("embedded Config tag = %q, want none", embedded.Tag)
	}
}

func TestOpen_InvalidSettings(t *testing.T) {
	tests := []struct {
		name        string
		give        rabbitmq.Config
		wantSetting string
	}{
		{name: "empty URL", give: rabbitmq.Config{}, wantSetting: "URL"},
		{name: "http scheme", give: rabbitmq.Config{URL: "http://u:" + secret + "@h/"}, wantSetting: "URL"},
		{name: "unparsable URL", give: rabbitmq.Config{URL: "amqp://u:" + secret + "@[::1"}, wantSetting: "URL"},
		{name: "reserved exchange", give: rabbitmq.Config{URL: "amqp://u:" + secret + "@h/", Exchange: "amq.topic"}, wantSetting: "Exchange"},
		{name: "wildcard exchange", give: rabbitmq.Config{URL: "amqp://u:" + secret + "@h/", Exchange: "a*b"}, wantSetting: "Exchange"},
		{name: "long exchange", give: rabbitmq.Config{URL: "amqp://u:" + secret + "@h/", Exchange: strings.Repeat("a", 201)}, wantSetting: "Exchange"},
		{
			name:        "negative concurrency",
			give:        rabbitmq.Config{URL: "amqp://u:" + secret + "@h/", Config: messaging.Config{Concurrency: -1}},
			wantSetting: "Concurrency",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			b, err := rabbitmq.Open(t.Context(), tt.give, slog.New(slog.NewTextHandler(&logs, nil)))
			if err == nil {
				b.Close(t.Context())
				t.Fatal("Open() = nil error, want ErrInvalidConfig")
			}
			if !fault.Is(err, messaging.ErrInvalidConfig) {
				t.Fatalf("Open() error = %v, want ErrInvalidConfig", err)
			}
			if want := "setting=" + tt.wantSetting; !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want the pair %s", err, want)
			}
			for what, text := range map[string]string{"error": err.Error(), "log line": logLine(err), "logs": logs.String()} {
				if strings.Contains(text, secret) {
					t.Errorf("the %s holds the password: %q", what, text)
				}
			}
		})
	}
}

func TestOpen_ClosedPort_NoPassword(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var logs bytes.Buffer
	b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: "amqp://u:" + secret + "@127.0.0.1:1/"}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err == nil {
		b.Close(ctx)
		t.Fatal("Open() = nil error on a closed port")
	}
	if !fault.Is(err, messaging.ErrUnavailable) {
		t.Fatalf("Open() error = %v, want ErrUnavailable", err)
	}
	if want := "host=127.0.0.1:1"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %s", err, want)
	}
	for what, text := range map[string]string{"error": err.Error(), "log line": logLine(err), "logs": logs.String()} {
		if strings.Contains(text, secret) {
			t.Errorf("the %s holds the password: %q", what, text)
		}
	}
}

func TestOpen_EndedContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: "amqp://u:" + secret + "@127.0.0.1:1/"}, discard())
	if err == nil {
		b.Close(t.Context())
		t.Fatal("Open() = nil error with a canceled context")
	}
	if !fault.Is(err, messaging.ErrCanceled) {
		t.Errorf("Open() error = %v, want ErrCanceled", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error holds the password: %q", err)
	}
}

func TestOpen_NilLogger(t *testing.T) {
	defer func() {
		const want = "rabbitmq: Open needs a *slog.Logger"
		if got := recover(); got != want {
			t.Errorf("panic = %v, want %q", got, want)
		}
	}()
	rabbitmq.Open(t.Context(), rabbitmq.Config{URL: "amqp://h/"}, nil)
	t.Error("Open did not panic on a nil logger")
}

func TestConfig_LoadsFlat(t *testing.T) {
	var cfg rabbitmq.Config
	err := autoenv.Load(&cfg,
		autoenv.WithEnvironment(map[string]string{"RABBITMQ_URL": "amqp://h/", "MESSAGING_CONCURRENCY": "3"}),
		autoenv.WithDocument(map[string]any{"exchange": "ev", "retryDelays": []any{"1s", "2s"}, "handlerTimeout": "5s"}, "yaml"),
		autoenv.WithStrictDocument(),
	)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.URL != "amqp://h/" {
		t.Errorf("URL = %q, want the variable's", cfg.URL)
	}
	if cfg.Exchange != "ev" {
		t.Errorf("Exchange = %q, want ev", cfg.Exchange)
	}
	if cfg.Concurrency != 3 {
		t.Errorf("Concurrency = %d, want 3", cfg.Concurrency)
	}
	if cfg.HandlerTimeout != 5*time.Second {
		t.Errorf("HandlerTimeout = %v, want 5s", cfg.HandlerTimeout)
	}
	if want := []time.Duration{time.Second, 2 * time.Second}; !slices.Equal(cfg.RetryDelays, want) {
		t.Errorf("RetryDelays = %v, want %v", cfg.RetryDelays, want)
	}
}
