package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

// Codes shared by the files of this package; module 310 belongs to these tests.
var (
	errSave          = fault.Define(31001, fault.Internal, "Cannot save the order")
	errOrderNotFound = fault.Define(31002, fault.NotFound, "Order not found")
)

func newLogger(t *testing.T, cfg logger.Config) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	l, err := logger.New(&buf, cfg)
	if err != nil {
		t.Fatalf("New(%+v) error = %v", cfg, err)
	}
	return l, &buf
}

func TestNew_ZeroConfig_InfoJSON(t *testing.T) {
	l, buf := newLogger(t, logger.Config{})

	l.Debug("x")
	if buf.Len() != 0 {
		t.Fatalf("Debug wrote %q, want nothing at the default level", buf.String())
	}

	l.Info("app.ready")
	out := buf.String()
	if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("output = %q, want exactly one line ending in a newline", out)
	}
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("output %q is not JSON: %v", out, err)
	}
	if m["msg"] != "app.ready" {
		t.Errorf("msg = %v, want app.ready", m["msg"])
	}
	if m["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", m["level"])
	}
}

func TestNew_Levels(t *testing.T) {
	tests := []struct {
		giveLevel  string
		wantLowest slog.Level
	}{
		{"trace", logger.LevelTrace},
		{"debug", slog.LevelDebug},
		{"info", slog.LevelInfo},
		{"warn", slog.LevelWarn},
		{"error", slog.LevelError},
		{"", slog.LevelInfo},
		{"DEBUG", slog.LevelDebug},
		{" warn ", slog.LevelWarn},
	}
	ctx := context.Background()
	for _, tt := range tests {
		t.Run(tt.giveLevel, func(t *testing.T) {
			l, _ := newLogger(t, logger.Config{Level: tt.giveLevel})

			if !l.Enabled(ctx, tt.wantLowest) {
				t.Errorf("Enabled(%v) = false, want true", tt.wantLowest)
			}
			if l.Enabled(ctx, tt.wantLowest-1) {
				t.Errorf("Enabled(%v) = true, want false", tt.wantLowest-1)
			}
		})
	}
}

func TestNew_UnknownLevel_Fault(t *testing.T) {
	var buf bytes.Buffer

	l, err := logger.New(&buf, logger.Config{Level: "verbose"})

	if l != nil {
		t.Errorf("logger = %v, want nil", l)
	}
	if !fault.Is(err, logger.ErrUnknownLevel) {
		t.Errorf("err = %v, want ErrUnknownLevel", err)
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("err = %v, want kind InvalidArgument", err)
	}
	if want := "90201 Unknown log level level=verbose"; err == nil || err.Error() != want {
		t.Errorf("Error() = %v, want %q", err, want)
	}
}

func TestNew_UnknownFormat_Fault(t *testing.T) {
	var buf bytes.Buffer

	l, err := logger.New(&buf, logger.Config{Format: "text"})

	if l != nil {
		t.Errorf("logger = %v, want nil", l)
	}
	if !fault.Is(err, logger.ErrUnknownFormat) {
		t.Errorf("err = %v, want ErrUnknownFormat", err)
	}
	if want := "90202 Unknown log format format=text"; err == nil || err.Error() != want {
		t.Errorf("Error() = %v, want %q", err, want)
	}
}

func TestNew_JSONFormat(t *testing.T) {
	tests := []struct {
		giveFormat string
	}{
		{""},
		{"json"},
		{"JSON"},
		{" json "},
	}
	for _, tt := range tests {
		t.Run(tt.giveFormat, func(t *testing.T) {
			l, buf := newLogger(t, logger.Config{Format: tt.giveFormat})

			l.Info("app.ready")

			if !strings.HasPrefix(buf.String(), "{") {
				t.Errorf("output = %q, want JSON", buf.String())
			}
		})
	}
}
