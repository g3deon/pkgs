package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/slogtest"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

// logJSON runs log against a logger built from cfg and decodes the one line it wrote.
func logJSON(t *testing.T, cfg logger.Config, log func(*slog.Logger)) map[string]any {
	t.Helper()
	l, buf := newLogger(t, cfg)

	log(l)

	if strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("output = %q, want exactly one line", buf.String())
	}
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("output %q is not JSON: %v", buf.String(), err)
	}
	return m
}

func TestJSON_Duration_String(t *testing.T) {
	m := logJSON(t, logger.Config{}, func(l *slog.Logger) {
		l.Info("x", "took", 16*time.Millisecond, slog.Group("g", slog.Duration("d", 1500*time.Microsecond)))
	})
	if m["took"] != "16ms" {
		t.Errorf("took = %v, want 16ms", m["took"])
	}
	g, _ := m["g"].(map[string]any)
	if g["d"] != "1.5ms" {
		t.Errorf("g.d = %v, want 1.5ms", g["d"])
	}

	m = logJSON(t, logger.Config{}, func(l *slog.Logger) {
		l.With("waited", 2*time.Second).Info("x")
	})
	if m["waited"] != "2s" {
		t.Errorf("waited = %v, want 2s", m["waited"])
	}
}

func TestJSON_TraceLevel_Named(t *testing.T) {
	ctx := context.Background()
	cfg := logger.Config{Level: "trace"}

	tests := []struct {
		name      string
		giveLog   func(*slog.Logger)
		wantLevel string
	}{
		{"trace", func(l *slog.Logger) { l.Log(ctx, logger.LevelTrace, "fx.provided") }, "TRACE"},
		{"trace under a group", func(l *slog.Logger) { l.WithGroup("G").Log(ctx, logger.LevelTrace, "x") }, "TRACE"},
		{"other levels keep slog's name", func(l *slog.Logger) { l.Log(ctx, slog.LevelDebug-2, "x") }, "DEBUG-2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := logJSON(t, cfg, tt.giveLog)

			if m["level"] != tt.wantLevel {
				t.Errorf("level = %v, want %s", m["level"], tt.wantLevel)
			}
		})
	}
}

func TestJSON_Fault_NestedObject(t *testing.T) {
	inner := fault.New(errOrderNotFound, "orderID", 42, "took", 3*time.Second)
	err := fault.Wrap(inner, errSave, "op", "OrderRepository.Save")

	m := logJSON(t, logger.Config{}, func(l *slog.Logger) {
		l.Error("orders.createOrder.saveFailed", "correlationID", "c-1", "error", err)
	})

	if m["correlationID"] != "c-1" {
		t.Errorf("correlationID = %v, want c-1", m["correlationID"])
	}
	e, ok := m["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %v, want an object", m["error"])
	}
	if e["code"] != float64(31001) || e["message"] != "Cannot save the order" || e["op"] != "OrderRepository.Save" {
		t.Errorf("error = %v, want code 31001, its message and op", e)
	}
	c, ok := e["cause"].(map[string]any)
	if !ok {
		t.Fatalf("error.cause = %v, want an object", e["cause"])
	}
	if c["code"] != float64(31002) || c["orderID"] != float64(42) || c["took"] != "3s" {
		t.Errorf("error.cause = %v, want code 31002, orderID 42 and took 3s", c)
	}
}

func TestJSON_PlainError_Text(t *testing.T) {
	m := logJSON(t, logger.Config{}, func(l *slog.Logger) {
		l.Error("x", "error", errors.New("disk full"))
	})

	if m["error"] != "disk full" {
		t.Errorf("error = %v, want disk full", m["error"])
	}
}

func TestJSON_Slogtest(t *testing.T) {
	var buf *bytes.Buffer
	newHandler := func(t *testing.T) slog.Handler {
		buf = &bytes.Buffer{}
		l, err := logger.New(buf, logger.Config{})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		return l.Handler()
	}
	result := func(t *testing.T) map[string]any {
		var m map[string]any
		if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
			t.Fatalf("output %q is not JSON: %v", buf.String(), err)
		}
		return m
	}

	slogtest.Run(t, newHandler, result)
}
