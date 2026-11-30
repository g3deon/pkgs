package telemetry_test

import (
	"bytes"
	"log/slog"
	"math"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/telemetry"
)

const invalidPrefix = "90701 Invalid telemetry setting "

func TestNew_InvalidConfig(t *testing.T) {
	t.Parallel()
	api := telemetry.Service{Name: "api"}
	tests := []struct {
		name        string
		giveConfig  telemetry.Config
		giveService telemetry.Service
		wantText    string
	}{
		{"endpoint without scheme", telemetry.Config{Endpoint: "localhost:4318"}, api,
			invalidPrefix + "setting=Endpoint reason=scheme must be http or https"},
		{"endpoint with another scheme", telemetry.Config{Endpoint: "ftp://otel.example.com"}, api,
			invalidPrefix + "setting=Endpoint reason=scheme must be http or https"},
		{"endpoint not a URL", telemetry.Config{Endpoint: "::bad"}, api,
			invalidPrefix + "setting=Endpoint reason=not a URL"},
		{"endpoint without host", telemetry.Config{Endpoint: "http://"}, api,
			invalidPrefix + "setting=Endpoint reason=no host"},
		{"endpoint with credentials", telemetry.Config{Endpoint: "https://u:pw@otel.example.com"}, api,
			invalidPrefix + "setting=Endpoint reason=credentials belong in headers"},
		{"endpoint with query", telemetry.Config{Endpoint: "https://otel.example.com?x=1"}, api,
			invalidPrefix + "setting=Endpoint reason=query or fragment"},
		{"endpoint with fragment", telemetry.Config{Endpoint: "https://otel.example.com#f"}, api,
			invalidPrefix + "setting=Endpoint reason=query or fragment"},
		{"headers to a remote http endpoint",
			telemetry.Config{Endpoint: "http://otel.example.com:4318", Headers: "a=b"}, api,
			invalidPrefix + "setting=Endpoint reason=headers need https"},
		{"header without equals", telemetry.Config{Headers: "a=b,c"}, api,
			invalidPrefix + "setting=Headers reason=entry 2 is not key=value"},
		{"header without key", telemetry.Config{Headers: "=v"}, api,
			invalidPrefix + "setting=Headers reason=entry 1 is not key=value"},
		{"header with a bad escape", telemetry.Config{Headers: "k=%zz"}, api,
			invalidPrefix + "setting=Headers reason=entry 1 is not key=value"},
		{"header in the colon form", telemetry.Config{Headers: "Authorization: Basic abc="}, api,
			invalidPrefix + "setting=Headers reason=entry 1 is not key=value"},
		{"header value with a line break", telemetry.Config{Headers: "k=a%0D%0Ab"}, api,
			invalidPrefix + "setting=Headers reason=entry 1 is not key=value"},
		{"header value with a NUL", telemetry.Config{Headers: "a=b,k=%00"}, api,
			invalidPrefix + "setting=Headers reason=entry 2 is not key=value"},
		{"header key with a space inside", telemetry.Config{Headers: "x team=core"}, api,
			invalidPrefix + "setting=Headers reason=entry 1 is not key=value"},
		{"negative ratio", telemetry.Config{SampleRatio: -0.1}, api,
			invalidPrefix + "setting=SampleRatio reason=must be from 0 to 1"},
		{"ratio above one", telemetry.Config{SampleRatio: 1.5}, api,
			invalidPrefix + "setting=SampleRatio reason=must be from 0 to 1"},
		{"ratio NaN", telemetry.Config{SampleRatio: math.NaN()}, api,
			invalidPrefix + "setting=SampleRatio reason=must be from 0 to 1"},
		{"no service name", telemetry.Config{}, telemetry.Service{},
			invalidPrefix + "setting=Service.Name reason=required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := telemetry.New(tt.giveConfig, tt.giveService, discardLogger())
			if err == nil {
				t.Fatal("New returned no error")
			}
			if !fault.Is(err, telemetry.ErrInvalidConfig) {
				t.Errorf("fault.Is(err, ErrInvalidConfig) = false for %v", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("err.Error() = %q, want %q", err.Error(), tt.wantText)
			}
			if got != nil {
				t.Errorf("New returned a *Telemetry with an error")
			}
		})
	}
}

func TestNew_InvalidConfig_NeverEchoesValue(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t"
	tests := []struct {
		name       string
		giveConfig telemetry.Config
	}{
		{"malformed headers", telemetry.Config{Headers: "Authorization=Bearer%20s3cr3t,broken"}},
		{"headers in the colon form", telemetry.Config{Headers: "Authorization: Basic czNjcjN0"}},
		{"header value with a line break", telemetry.Config{Headers: "k=s3cr3t%0D%0Ab"}},
		{"endpoint credentials", telemetry.Config{Endpoint: "https://user:s3cr3t@otel.example.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := telemetry.New(tt.giveConfig, telemetry.Service{Name: "api"}, discardLogger())
			if err == nil {
				t.Fatal("New returned no error")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("err.Error() = %q holds the secret", err.Error())
			}
			var line bytes.Buffer
			slog.New(slog.NewJSONHandler(&line, nil)).Error("failed", slog.Any("error", err))
			if strings.Contains(line.String(), secret) {
				t.Errorf("log line %s holds the secret", line.String())
			}
		})
	}
}

func TestNew_ValidConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveConfig telemetry.Config
	}{
		{"zero Config", telemetry.Config{}},
		{"endpoint with a path prefix", telemetry.Config{Endpoint: "https://otlp.example.com/otlp/"}},
		{"empty headers", telemetry.Config{Headers: ""}},
		{"header value with a tab inside", telemetry.Config{Headers: "k=a%09b"}},
		{"headers trimmed and decoded", telemetry.Config{Headers: "Authorization=Basic%20abc, x-team = core"}},
		{"ratio zero", telemetry.Config{SampleRatio: 0}},
		{"ratio one", telemetry.Config{SampleRatio: 1}},
		{"headers to localhost", telemetry.Config{Endpoint: "http://localhost:4318", Headers: "a=b"}},
		{"headers to 127.0.0.1", telemetry.Config{Endpoint: "http://127.0.0.1:4318", Headers: "a=b"}},
		{"headers to ::1", telemetry.Config{Endpoint: "http://[::1]:4318", Headers: "a=b"}},
		{"headers to a remote https endpoint", telemetry.Config{Endpoint: "https://otel.example.com", Headers: "a=b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := telemetry.New(tt.giveConfig, telemetry.Service{Name: "api"}, discardLogger())
			if err != nil {
				t.Fatalf("New returned %v", err)
			}
			if got == nil {
				t.Error("New returned a nil *Telemetry")
			}
		})
	}
}
