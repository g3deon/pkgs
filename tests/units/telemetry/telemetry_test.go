package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"go.g3deon.com/pkgs/fault"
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

// An off Telemetry has nothing to export, so a context that is already done is not a timeout.
func TestOff_DoneContext_ForceFlushReturnsNil(t *testing.T) {
	t.Parallel()
	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, discardLogger())
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := tel.ForceFlush(ctx); err != nil {
		t.Errorf("ForceFlush on a cancelled context returned %v, want nil", err)
	}
}

func TestOff_DoneContext_ShutdownReturnsNilAndLogsStopped(t *testing.T) {
	t.Parallel()
	logger, capture := newLogCapture()
	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, logger)
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := tel.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown on a cancelled context returned %v, want nil", err)
	}
	got := capture.records(t)
	if len(got) != 2 || got[1]["msg"] != "telemetry.stopped" || got[1]["level"] != "INFO" {
		t.Errorf("after Shutdown the records are %v, want telemetry.disabled then telemetry.stopped at INFO", got)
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

// newOn builds an on Telemetry for the collector at endpoint, sampling everything.
func newOn(t *testing.T, endpoint string, logger *slog.Logger) *telemetry.Telemetry {
	t.Helper()
	cfg := telemetry.Config{Enabled: true, Endpoint: endpoint, SampleRatio: 1}
	tel, err := telemetry.New(cfg, telemetry.Service{Name: "api", Version: "1.2.3", Environment: "test"}, logger)
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	return tel
}

// endSpan starts and ends one span named name on tel.
func endSpan(ctx context.Context, tel *telemetry.Telemetry, name string) trace.Span {
	_, span := tel.TracerProvider().Tracer("t").Start(ctx, name)
	span.End()
	return span
}

func TestNew_On_ExportsThreeSignals(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	tel := newOn(t, c.URL, discardLogger())

	_, span := telemetry.NewTracer(tel.TracerProvider(), "orders").Start(ctx, "orders.createOrder")
	span.End()
	counter, err := tel.MeterProvider().Meter("orders").Int64Counter("orders.created")
	if err != nil {
		t.Fatalf("Int64Counter returned %v", err)
	}
	counter.Add(ctx, 1)
	var record log.Record
	record.SetBody(attribute.StringValue("hello"))
	tel.LoggerProvider().Logger("orders").Emit(ctx, record)

	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v", err)
	}

	paths := c.paths()
	for _, want := range []string{"/v1/traces", "/v1/metrics", "/v1/logs"} {
		if !slices.Contains(paths, want) {
			t.Errorf("paths = %v, want %s among them", paths, want)
			continue
		}
		for key, want2 := range map[string]string{
			"service.name":                "api",
			"service.version":             "1.2.3",
			"deployment.environment.name": "test",
		} {
			if got := c.resourceAttr(want, key); got != want2 {
				t.Errorf("%s resource %s = %q, want %q", want, key, got, want2)
			}
		}
		if got := c.header(want, "Content-Encoding"); got != "gzip" {
			t.Errorf("%s Content-Encoding = %q, want gzip", want, got)
		}
	}
	if got := c.spanNames(); !slices.Equal(got, []string{"orders.createOrder"}) {
		t.Errorf("spanNames = %v, want [orders.createOrder]", got)
	}
	if got := c.metricNames(); !slices.Contains(got, "orders.created") {
		t.Errorf("metricNames = %v, want orders.created among them", got)
	}
	if got := c.logBodies(); !slices.Equal(got, []string{"hello"}) {
		t.Errorf("logBodies = %v, want [hello]", got)
	}
}

func TestNew_On_EndpointPathIsPrefix(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	tel := newOn(t, c.URL+"/otlp/", discardLogger())

	endSpan(ctx, tel, "a")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v", err)
	}
	if got := c.paths(); !slices.Contains(got, "/otlp/v1/traces") {
		t.Errorf("paths = %v, want /otlp/v1/traces among them", got)
	}
}

func TestNew_On_SendsHeaders(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	cfg := telemetry.Config{
		Enabled: true, Endpoint: c.URL, SampleRatio: 1, Headers: "Authorization=Basic%20abc, x-team = core",
	}
	tel, err := telemetry.New(cfg, telemetry.Service{Name: "api"}, discardLogger())
	if err != nil {
		t.Fatalf("New returned %v", err)
	}

	endSpan(ctx, tel, "a")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v", err)
	}
	if got := c.header("/v1/traces", "Authorization"); got != "Basic abc" {
		t.Errorf("Authorization = %q, want %q", got, "Basic abc")
	}
	if got := c.header("/v1/traces", "X-Team"); got != "core" {
		t.Errorf("X-Team = %q, want core", got)
	}
}

func TestNew_On_SampleRatioZero(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	cfg := telemetry.Config{Enabled: true, Endpoint: c.URL, SampleRatio: 0}
	tel, err := telemetry.New(cfg, telemetry.Service{Name: "api"}, discardLogger())
	if err != nil {
		t.Fatalf("New returned %v", err)
	}

	if span := endSpan(ctx, tel, "root"); span.SpanContext().IsSampled() {
		t.Error("a root span was sampled at ratio 0")
	}
	traceID, err := trace.TraceIDFromHex("01010101010101010101010101010101")
	if err != nil {
		t.Fatal(err)
	}
	spanID, err := trace.SpanIDFromHex("0202020202020202")
	if err != nil {
		t.Fatal(err)
	}
	parent := trace.ContextWithRemoteSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled, Remote: true,
	}))
	if span := endSpan(parent, tel, "child"); !span.SpanContext().IsSampled() {
		t.Error("a span under a sampled remote parent was not sampled")
	}

	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v", err)
	}
	if got := c.spanNames(); !slices.Equal(got, []string{"child"}) {
		t.Errorf("spanNames = %v, want [child]", got)
	}
}

func TestNew_On_OTELVariablesDoNotOverride(t *testing.T) {
	c := newCollector(t)
	ctx := testContext(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_off")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-from-env=1")
	t.Setenv("OTEL_SERVICE_NAME", "other")
	t.Setenv("OTEL_EXPORTER_OTLP_COMPRESSION", "none")
	t.Setenv("OTEL_SDK_DISABLED", "true")
	tel := newOn(t, c.URL, discardLogger())

	if span := endSpan(ctx, tel, "a"); !span.SpanContext().IsSampled() {
		t.Error("the span was not sampled: OTEL_TRACES_SAMPLER won over the Config")
	}
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v", err)
	}
	if got := c.spanNames(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("spanNames = %v, want [a]", got)
	}
	if got := c.resourceAttr("/v1/traces", "service.name"); got != "api" {
		t.Errorf("service.name = %q, want api", got)
	}
	if got := c.header("/v1/traces", "X-From-Env"); got != "" {
		t.Errorf("X-From-Env = %q, want none", got)
	}
	if got := c.header("/v1/traces", "Content-Encoding"); got != "gzip" {
		t.Errorf("Content-Encoding = %q, want gzip", got)
	}
}

func TestNew_On_NoIOAtNew(t *testing.T) {
	t.Parallel()
	endpoint := closedEndpoint(t)
	logger, capture := newLogCapture()

	newOn(t, endpoint, logger)

	got := capture.records(t)
	if len(got) != 1 || got[0]["msg"] != "telemetry.started" || got[0]["level"] != "INFO" {
		t.Fatalf("records = %v, want one telemetry.started at INFO", got)
	}
	if got[0]["endpoint"] != endpoint || got[0]["sampleRatio"] != float64(1) {
		t.Errorf("record = %v, want endpoint %s and sampleRatio 1", got[0], endpoint)
	}
}

func TestForceFlush_CollectorHangs_FlushTimeout(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	c.hang()
	tel := newOn(t, c.URL, discardLogger())
	endSpan(testContext(t), tel, "a")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := tel.ForceFlush(ctx)

	const want = "90702 Telemetry did not flush in time operation=flush"
	if !fault.Is(err, telemetry.ErrFlushTimeout) || err.Error() != want {
		t.Errorf("ForceFlush returned %v, want %q", err, want)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("ForceFlush took %s, want under 2s", took)
	}
}

func TestShutdown_CollectorHangs_FlushTimeout(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	c.hang()
	tel := newOn(t, c.URL, discardLogger())
	endSpan(testContext(t), tel, "a")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := tel.Shutdown(ctx)

	const want = "90702 Telemetry did not flush in time operation=shutdown"
	if !fault.Is(err, telemetry.ErrFlushTimeout) || err.Error() != want {
		t.Errorf("Shutdown returned %v, want %q", err, want)
	}
}

func TestShutdown_FlushesOnceAndStops(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	logger, capture := newLogCapture()
	tel := newOn(t, c.URL, logger)

	endSpan(ctx, tel, "a")
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown returned %v", err)
	}
	if got := c.spanNames(); !slices.Equal(got, []string{"a"}) {
		t.Fatalf("spanNames after Shutdown = %v, want [a]", got)
	}
	if err := tel.Shutdown(ctx); err != nil {
		t.Errorf("second Shutdown returned %v", err)
	}
	endSpan(ctx, tel, "late")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Errorf("ForceFlush after Shutdown returned %v", err)
	}
	if got := c.spanNames(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("spanNames = %v, want [a]: nothing is exported after Shutdown", got)
	}

	stopped := 0
	for _, record := range capture.records(t) {
		if record["msg"] == "telemetry.stopped" && record["level"] == "INFO" {
			stopped++
		}
	}
	if stopped != 1 {
		t.Errorf("telemetry.stopped logged %d times, want 1", stopped)
	}
}

func TestForceFlush_CallbackFails_Shutdown(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	ctx := testContext(t)
	logger, capture := newLogCapture()
	tel := newOn(t, c.URL, logger)
	_, err := tel.MeterProvider().Meter("m").Int64ObservableGauge("g",
		metric.WithInt64Callback(func(context.Context, metric.Int64Observer) error {
			return errors.New("callback failed")
		}))
	if err != nil {
		t.Fatalf("Int64ObservableGauge returned %v", err)
	}

	err = tel.ForceFlush(ctx)
	const wantFlush = "90703 Telemetry did not flush or stop cleanly operation=flush: callback failed"
	if !fault.Is(err, telemetry.ErrShutdown) || err.Error() != wantFlush {
		t.Errorf("ForceFlush returned %v, want %q", err, wantFlush)
	}
	err = tel.Shutdown(ctx)
	const wantShutdown = "90703 Telemetry did not flush or stop cleanly operation=shutdown: callback failed"
	if !fault.Is(err, telemetry.ErrShutdown) || err.Error() != wantShutdown {
		t.Errorf("Shutdown returned %v, want %q", err, wantShutdown)
	}
	for _, record := range capture.records(t) {
		if record["msg"] == "telemetry.stopped" {
			t.Errorf("telemetry.stopped was logged after a failed Shutdown")
		}
	}
}
