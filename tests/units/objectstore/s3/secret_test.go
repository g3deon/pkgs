package s3_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

const secretMark = "hunter2-SECRETMARK"

// holder is an enclosing struct, as a program's settings are: the Config sits in an exported field.
type holder struct {
	Name    string
	Storage s3.Config
}

// hidden keeps the Config in unexported fields, as a service struct does (type server struct{ cfg
// Config }). fmt and slog's text handler cannot call a method on such a field, so they print what is
// inside it, field by field: the Secret must hold nothing printable.
type hidden struct {
	name    string
	storage s3.Config
}

type hiddenPointer struct {
	name    string
	storage *s3.Config
}

func TestSecret_NeverPrints(t *testing.T) {
	t.Parallel()
	secret := s3.NewSecret(secretMark)
	cfg := s3.Config{Bucket: "uploads", AccessKeyID: "AKIA-ID", SecretAccessKey: secret}
	outer := holder{Name: "api", Storage: cfg}
	inner := hidden{name: "api", storage: cfg}
	innerPointer := hiddenPointer{name: "api", storage: &cfg}

	subjects := []struct {
		name string
		give any
		// unexported: the Secret sits behind an unexported field, where no method is called, so the
		// output holds no secret but need not say [REDACTED].
		unexported bool
	}{
		{"secret", secret, false},
		{"secret pointer", &secret, false},
		{"config", cfg, false},
		{"config pointer", &cfg, false},
		{"enclosing struct", outer, false},
		{"enclosing struct pointer", &outer, false},
		{"unexported config field", inner, true},
		{"unexported config field pointer", &inner, true},
		{"unexported config pointer field", innerPointer, true},
		{"unexported config pointer field pointer", &innerPointer, true},
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%10s", "%-30v"}

	for _, tt := range subjects {
		for _, verb := range verbs {
			t.Run(tt.name+"/"+verb, func(t *testing.T) {
				t.Parallel()
				assertHidden(t, tt.unexported, fmt.Sprintf(verb, tt.give))
			})
		}
		t.Run(tt.name+"/Sprint", func(t *testing.T) {
			t.Parallel()
			assertHidden(t, tt.unexported, fmt.Sprint(tt.give))
		})
		t.Run(tt.name+"/json", func(t *testing.T) {
			t.Parallel()
			text, err := json.Marshal(tt.give)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			assertHidden(t, tt.unexported, string(text))
		})
		t.Run(tt.name+"/slog JSON", func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Info("settings", "value", tt.give)
			assertHidden(t, tt.unexported, buf.String())
		})
		t.Run(tt.name+"/slog text", func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			slog.New(slog.NewTextHandler(&buf, nil)).Info("settings", "value", tt.give)
			assertHidden(t, tt.unexported, buf.String())
		})
	}
}

func TestSecret_Methods(t *testing.T) {
	t.Parallel()
	secret := s3.NewSecret(secretMark)

	if got := secret.String(); got != "[REDACTED]" {
		t.Errorf("String() = %q, want [REDACTED]", got)
	}
	text, err := secret.MarshalText()
	if err != nil || string(text) != "[REDACTED]" {
		t.Errorf("MarshalText() = %q, %v, want [REDACTED]", text, err)
	}
	if got := secret.LogValue().String(); got != "[REDACTED]" {
		t.Errorf("LogValue() = %q, want [REDACTED]", got)
	}
	if got := secret.Reveal(); got != secretMark {
		t.Errorf("Reveal() = %q, want the plaintext kept for the driver", got)
	}
	var zero s3.Secret
	if got := zero.Reveal(); got != "" {
		t.Errorf("Reveal() of the zero Secret = %q, want empty", got)
	}
}

func TestSecret_UnmarshalText(t *testing.T) {
	t.Parallel()
	var secret s3.Secret
	if err := secret.UnmarshalText([]byte(secretMark)); err != nil {
		t.Fatalf("UnmarshalText() error = %v", err)
	}
	if got := secret.Reveal(); got != secretMark {
		t.Errorf("Reveal() = %q, want %q", got, secretMark)
	}
	assertHidden(t, false, fmt.Sprintf("%+v", secret))

	// A copy is the same secret: Config travels by value.
	copied := secret
	if got := copied.Reveal(); got != secretMark {
		t.Errorf("Reveal() of a copy = %q, want %q", got, secretMark)
	}
}

// A sealed text that reaches a Secret from anywhere but config (here encoding/json) is a 914 fault
// like every other bad setting, with the pairs of the validation table, and never carries the text.
func TestSecret_UnmarshalText_SealedTextIsInvalidConfig(t *testing.T) {
	t.Parallel()
	var cfg s3.Config
	err := json.Unmarshal([]byte(`{"Bucket":"uploads","SecretAccessKey":"enc:v1:`+secretMark+`"}`), &cfg)

	if !fault.Is(err, objectstore.ErrInvalidConfig) {
		t.Fatalf("json.Unmarshal() error = %v, want ErrInvalidConfig", err)
	}
	want := fault.New(objectstore.ErrInvalidConfig, "setting", "SecretAccessKey", "reason", "Sealed text").Error()
	if got := err.Error(); got != want {
		t.Errorf("error = %q, want %q (exactly the pairs setting and reason)", got, want)
	}
	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Error("load failed", "err", err)
	for _, shown := range []string{err.Error(), fmt.Sprintf("%+v", err), logs.String()} {
		if strings.Contains(shown, secretMark) || strings.Contains(shown, "enc:") {
			t.Errorf("%q shows the sealed text", shown)
		}
	}
	if got := cfg.SecretAccessKey.Reveal(); got != "" {
		t.Errorf("Reveal() after a refusal = %q, want empty", got)
	}
}

func assertRedacted(t *testing.T, got string) {
	t.Helper()
	if strings.Contains(got, secretMark) {
		t.Errorf("output %q holds the secret", got)
	}
	if !strings.Contains(got, "[REDACTED]") {
		t.Errorf("output %q does not hold [REDACTED]", got)
	}
}

// assertHidden is assertRedacted where a method could be called, and only the absence of the secret
// where the Secret sits behind an unexported field.
func assertHidden(t *testing.T, unexported bool, got string) {
	t.Helper()
	if unexported {
		if strings.Contains(got, secretMark) {
			t.Errorf("output %q holds the secret", got)
		}
		return
	}
	assertRedacted(t, got)
}
