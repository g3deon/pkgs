package httpserver_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

func TestNew_ZeroConfig_Works(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})

	res := do(t, srv, "GET", "/health", "")

	if res.Status != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
}

func TestNew_NilLogger_Panics(t *testing.T) {
	mustPanic(t, "New(Config{}, nil)", func() { _, _ = httpserver.New(httpserver.Config{}, nil) })
}

func TestNew_InvalidConfig(t *testing.T) {
	tests := []struct {
		name        string
		giveCfg     httpserver.Config
		wantSetting string
		wantReason  string
	}{
		{"wildcard", httpserver.Config{Origins: []string{"*"}}, "origins", "wildcard"},
		{"http outside loopback", httpserver.Config{Origins: []string{"http://app.example"}}, "origins", "http outside loopback"},
		{"with a path", httpserver.Config{Origins: []string{"https://app.example/path"}}, "origins", "not scheme://host[:port]"},
		{"wildcard in a host", httpserver.Config{Origins: []string{"https://*.example.com"}}, "origins", "wildcard"},
		{"empty port", httpserver.Config{Origins: []string{"https://app.example:"}}, "origins", "not scheme://host[:port]"},
		{"port too large", httpserver.Config{Origins: []string{"https://app.example:99999"}}, "origins", "not scheme://host[:port]"},
		{"port zero", httpserver.Config{Origins: []string{"https://app.example:0"}}, "origins", "not scheme://host[:port]"},
		{"https default port", httpserver.Config{Origins: []string{"https://app.example:443"}}, "origins", "default port"},
		{"http default port", httpserver.Config{Origins: []string{"http://localhost:80"}}, "origins", "default port"},
		{"uppercase host", httpserver.Config{Origins: []string{"https://App.example"}}, "origins", "not scheme://host[:port]"},
		{"without a scheme", httpserver.Config{Origins: []string{"app.example"}}, "origins", "not scheme://host[:port]"},
		{"trusted proxy not an IP", httpserver.Config{TrustedProxies: []string{"10.0.0"}}, "trustedProxies", "not an IP or CIDR prefix"},
		{"negative body limit", httpserver.Config{BodyLimit: -1}, "bodyLimit", "negative"},
		{"negative shutdown timeout", httpserver.Config{ShutdownTimeout: -time.Second}, "shutdownTimeout", "negative"},
	}
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := httpserver.New(tt.giveCfg, log)

			if !fault.Is(err, httpserver.ErrInvalidConfig) {
				t.Fatalf("err = %v, want ErrInvalidConfig", err)
			}
			want := "setting=" + tt.wantSetting + " reason=" + tt.wantReason
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want it to contain %q", err, want)
			}
			// The bad value may be a secret in another setting: it is never in the error.
			for _, bad := range append(tt.giveCfg.Origins, tt.giveCfg.TrustedProxies...) {
				if strings.Contains(err.Error(), bad) {
					t.Errorf("err = %q contains the bad value %q", err, bad)
				}
			}
		})
	}
}

func TestNew_ValidOrigins(t *testing.T) {
	cfg := httpserver.Config{Origins: []string{
		"http://localhost:5173", "http://127.0.0.1:3000", "http://[::1]:8080", "https://app.example",
	}}
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := httpserver.New(cfg, log); err != nil {
		t.Errorf("New = %v, want nil", err)
	}
}
