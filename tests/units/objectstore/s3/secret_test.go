package s3_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/objectstore/s3"
)

const secretMark = "hunter2-SECRETMARK"

// holder is an enclosing struct, as a program's settings are: the Config sits in an exported field.
type holder struct {
	Name    string
	Storage s3.Config
}

func TestSecret_NeverPrints(t *testing.T) {
	t.Parallel()
	secret := s3.Secret(secretMark)
	cfg := s3.Config{Bucket: "uploads", AccessKeyID: "AKIA-ID", SecretAccessKey: secret}
	outer := holder{Name: "api", Storage: cfg}

	subjects := []struct {
		name string
		give any
	}{
		{"secret", secret},
		{"secret pointer", &secret},
		{"config", cfg},
		{"config pointer", &cfg},
		{"enclosing struct", outer},
		{"enclosing struct pointer", &outer},
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%10s", "%-30v"}

	for _, tt := range subjects {
		for _, verb := range verbs {
			t.Run(tt.name+"/"+verb, func(t *testing.T) {
				t.Parallel()
				assertRedacted(t, fmt.Sprintf(verb, tt.give))
			})
		}
		t.Run(tt.name+"/Sprint", func(t *testing.T) {
			t.Parallel()
			assertRedacted(t, fmt.Sprint(tt.give))
		})
		t.Run(tt.name+"/json", func(t *testing.T) {
			t.Parallel()
			text, err := json.Marshal(tt.give)
			if err != nil {
				t.Fatalf("json.Marshal() error = %v", err)
			}
			assertRedacted(t, string(text))
		})
		t.Run(tt.name+"/slog JSON", func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Info("settings", "value", tt.give)
			assertRedacted(t, buf.String())
		})
		t.Run(tt.name+"/slog text", func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			slog.New(slog.NewTextHandler(&buf, nil)).Info("settings", "value", tt.give)
			assertRedacted(t, buf.String())
		})
	}
}

func TestSecret_Methods(t *testing.T) {
	t.Parallel()
	secret := s3.Secret(secretMark)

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
	if got := string(secret); got != secretMark {
		t.Errorf("string(secret) = %q, want the plaintext kept for the driver", got)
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
