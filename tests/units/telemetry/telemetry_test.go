package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"

	"go.g3deon.com/pkgs/telemetry"
)

// logCapture is the one way a test reads what telemetry logged: a JSON handler at debug into a
// buffer a goroutine of the package under test may write to.
type logCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *logCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func newLogCapture() (*slog.Logger, *logCapture) {
	c := &logCapture{}
	return slog.New(slog.NewJSONHandler(c, &slog.HandlerOptions{Level: slog.LevelDebug})), c
}

// records decodes every line logged so far.
func (c *logCapture) records(t *testing.T) []map[string]any {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(c.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		out = append(out, record)
	}
	return out
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestNew_Off_NoOpsAndNoRequests(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(srv.Close)
	ctx := testContext(t)

	tel, err := telemetry.New(telemetry.Config{Endpoint: srv.URL}, telemetry.Service{Name: "api"}, discardLogger())
	if err != nil {
		t.Fatalf("New returned %v", err)
	}

	_, span := tel.TracerProvider().Tracer("t").Start(ctx, "x")
	if span.SpanContext().IsValid() {
		t.Error("an off tracer started a valid span")
	}
	span.End()

	counter, err := tel.MeterProvider().Meter("m").Int64Counter("c")
	if err != nil {
		t.Fatalf("Int64Counter returned %v", err)
	}
	counter.Add(ctx, 1)

	tel.LoggerProvider().Logger("l").Emit(ctx, log.Record{})

	if err := tel.ForceFlush(ctx); err != nil {
		t.Errorf("ForceFlush returned %v", err)
	}
	for i := range 2 {
		if err := tel.Shutdown(ctx); err != nil {
			t.Errorf("Shutdown call %d returned %v", i+1, err)
		}
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("the endpoint saw %d requests, want 0", got)
	}
}

func TestNew_Off_KeepsRemoteParent(t *testing.T) {
	t.Parallel()
	traceID, err := trace.TraceIDFromHex("01010101010101010101010101010101")
	if err != nil {
		t.Fatal(err)
	}
	spanID, err := trace.SpanIDFromHex("0202020202020202")
	if err != nil {
		t.Fatal(err)
	}
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled, Remote: true,
	})
	ctx := trace.ContextWithRemoteSpanContext(testContext(t), parent)

	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, discardLogger())
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	_, span := tel.TracerProvider().Tracer("t").Start(ctx, "x")
	defer span.End()

	if got := span.SpanContext().TraceID(); got != parent.TraceID() {
		t.Errorf("span trace ID = %s, want the remote parent's %s", got, parent.TraceID())
	}
}

func TestNew_Off_LogsDisabled(t *testing.T) {
	t.Parallel()
	logger, capture := newLogCapture()
	ctx := testContext(t)

	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, logger)
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	got := capture.records(t)
	if len(got) != 1 || got[0]["msg"] != "telemetry.disabled" || got[0]["level"] != "DEBUG" {
		t.Fatalf("after New the records are %v, want one telemetry.disabled at DEBUG", got)
	}

	for i := range 2 {
		if err := tel.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown call %d returned %v", i+1, err)
		}
	}
	got = capture.records(t)
	if len(got) != 2 || got[1]["msg"] != "telemetry.stopped" || got[1]["level"] != "INFO" {
		t.Errorf("after two Shutdown calls the records are %v, want a telemetry.stopped at INFO and nothing more", got)
	}
}

func TestNew_NilLogger_Panics(t *testing.T) {
	t.Parallel()
	const want = "telemetry: New needs a logger"
	defer func() {
		if got := recover(); got != want {
			t.Errorf("recover() = %v, want %q", got, want)
		}
	}()
	_, _ = telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, nil)
}

func TestPropagator_TraceContextOnly(t *testing.T) {
	t.Parallel()
	got := telemetry.Propagator().Fields()
	slices.Sort(got)
	if want := []string{"traceparent", "tracestate"}; !slices.Equal(got, want) {
		t.Errorf("Propagator().Fields() = %v, want %v", got, want)
	}
}
