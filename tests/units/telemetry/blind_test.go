package telemetry_test

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	logglobal "go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

// Blind tests: written from the package's public documentation only. No test
// contacts a network beyond a local httptest collector.

var (
	blindErrNotFound = fault.Define(39901, fault.NotFound, "Blind thing not found")
	blindErrInvalid  = fault.Define(39902, fault.InvalidArgument, "Blind argument invalid")
	blindErrInternal = fault.Define(39903, fault.Internal, "Blind internal failure")
	blindErrDeadline = fault.Define(39904, fault.DeadlineExceeded, "Blind deadline")
	blindErrCanceled = fault.Define(39905, fault.Canceled, "Blind canceled")
)

// blindLogs captures slog records; the mutex keeps it safe under -race.
type blindLogs struct {
	mu      sync.Mutex
	records []string // message followed by every attribute as key=value
	msgs    []string
}

type blindHandler struct {
	store *blindLogs
	attrs []slog.Attr
}

func (h blindHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h blindHandler) Handle(_ context.Context, r slog.Record) error {
	var b strings.Builder
	b.WriteString(r.Message)
	for _, a := range h.attrs {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
	}
	r.Attrs(func(a slog.Attr) bool {
		fmt.Fprintf(&b, " %s=%v", a.Key, a.Value)
		return true
	})
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	h.store.records = append(h.store.records, b.String())
	h.store.msgs = append(h.store.msgs, r.Message)
	return nil
}

func (h blindHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return blindHandler{store: h.store, attrs: append(append([]slog.Attr{}, h.attrs...), as...)}
}

func (h blindHandler) WithGroup(string) slog.Handler { return h }

func (l *blindLogs) count(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, m := range l.msgs {
		if m == msg {
			n++
		}
	}
	return n
}

func (l *blindLogs) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.records, "\n")
}

func blindLogger() (*slog.Logger, *blindLogs) {
	store := &blindLogs{}
	return slog.New(blindHandler{store: store}), store
}

// blindCollector is a fake OTLP/HTTP collector that answers with a status the
// test can change and records what it received.
type blindCollector struct {
	srv      *httptest.Server
	status   atomic.Int32
	requests atomic.Int32
	mu       sync.Mutex
	paths    []string
	headers  []http.Header
	spans    []string
	traces   []*coltracepb.ExportTraceServiceRequest
}

func blindNewCollector(t *testing.T) *blindCollector {
	t.Helper()
	c := &blindCollector{}
	c.status.Store(http.StatusOK)
	c.srv = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *blindCollector) serve(w http.ResponseWriter, r *http.Request) {
	c.requests.Add(1)
	var body io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(r.Body)
		if err == nil {
			body = zr
		}
	}
	raw, _ := io.ReadAll(body)
	status := int(c.status.Load())
	c.mu.Lock()
	c.paths = append(c.paths, r.URL.Path)
	c.headers = append(c.headers, r.Header.Clone())
	// Only an accepted batch counts as received.
	if status == http.StatusOK && strings.HasSuffix(r.URL.Path, "/v1/traces") {
		var req coltracepb.ExportTraceServiceRequest
		if proto.Unmarshal(raw, &req) == nil {
			c.traces = append(c.traces, &req)
			for _, rs := range req.GetResourceSpans() {
				for _, ss := range rs.GetScopeSpans() {
					for _, s := range ss.GetSpans() {
						c.spans = append(c.spans, s.GetName())
					}
				}
			}
		}
	}
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(status)
}

func (c *blindCollector) pathCount(suffix string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, p := range c.paths {
		if strings.HasSuffix(p, suffix) {
			n++
		}
	}
	return n
}

func (c *blindCollector) spanNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.spans...)
}

func blindNew(t *testing.T, cfg telemetry.Config, svc telemetry.Service, logger *slog.Logger) *telemetry.Telemetry {
	t.Helper()
	tel, err := telemetry.New(cfg, svc, logger)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})
	return tel
}

// blindEmit sends one span, one metric point and one log record through tel.
func blindEmit(t *testing.T, tel *telemetry.Telemetry, spanName string) {
	t.Helper()
	ctx := context.Background()
	_, span := telemetry.NewTracer(tel.TracerProvider(), "blind").Start(ctx, spanName)
	span.End()
	counter, err := tel.MeterProvider().Meter("blind").Int64Counter("blind.count")
	if err != nil {
		// t.Error, not t.Fatal: blindEmit also runs on other goroutines.
		t.Error(err)
		return
	}
	counter.Add(ctx, 1)
	var rec otellog.Record
	rec.SetBody(attribute.StringValue("blind record"))
	rec.SetSeverity(otellog.SeverityInfo)
	tel.LoggerProvider().Logger("blind").Emit(ctx, rec)
}

func blindFlush(t *testing.T, tel *telemetry.Telemetry) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return tel.ForceFlush(ctx)
}

func blindRecorderProvider(sampler sdktrace.Sampler) (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	rec := tracetest.NewSpanRecorder()
	opts := []sdktrace.TracerProviderOption{sdktrace.WithSpanProcessor(rec)}
	if sampler != nil {
		opts = append(opts, sdktrace.WithSampler(sampler))
	}
	return sdktrace.NewTracerProvider(opts...), rec
}

// "New validates cfg and service" and "The settings are validated even when off".
// The setting is named, but "None of these holds a setting's value ...: a header
// or the user info of an endpoint must never reach a log line."
func TestBlindNewValidates(t *testing.T) {
	const secret = "s3cr3t-pass"
	ok := telemetry.Service{Name: "api"}
	tests := []struct {
		name        string
		giveCfg     telemetry.Config
		giveSvc     telemetry.Service
		wantSetting string
	}{
		{name: "empty service name", giveCfg: telemetry.Config{}, giveSvc: telemetry.Service{}, wantSetting: "Service.Name"},
		{name: "empty service name when on", giveCfg: telemetry.Config{Enabled: true, Endpoint: "http://127.0.0.1:1", SampleRatio: 1}, giveSvc: telemetry.Service{Version: "1"}, wantSetting: "Service.Name"},
		{name: "ratio below zero", giveCfg: telemetry.Config{SampleRatio: -0.01}, giveSvc: ok, wantSetting: "SampleRatio"},
		{name: "ratio above one", giveCfg: telemetry.Config{SampleRatio: 1.01}, giveSvc: ok, wantSetting: "SampleRatio"},
		{name: "ratio NaN", giveCfg: telemetry.Config{SampleRatio: math.NaN()}, giveSvc: ok, wantSetting: "SampleRatio"},
		{name: "ratio infinite", giveCfg: telemetry.Config{SampleRatio: math.Inf(1)}, giveSvc: ok, wantSetting: "SampleRatio"},
		{name: "ratio NaN when on", giveCfg: telemetry.Config{Enabled: true, Endpoint: "http://127.0.0.1:1", SampleRatio: math.NaN()}, giveSvc: ok, wantSetting: "SampleRatio"},
		{name: "endpoint not a URL, with user info", giveCfg: telemetry.Config{Endpoint: "ht tp://user:" + secret + "@ho st:4318"}, giveSvc: ok, wantSetting: "Endpoint"},
		{name: "endpoint with no scheme or host, with user info", giveCfg: telemetry.Config{Endpoint: "::user:" + secret}, giveSvc: ok, wantSetting: "Endpoint"},
		{name: "header without a value separator", giveCfg: telemetry.Config{Headers: "authorization " + secret}, giveSvc: ok, wantSetting: "Headers"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tel, err := telemetry.New(tt.giveCfg, tt.giveSvc, slog.New(slog.DiscardHandler))
			if tel != nil {
				t.Cleanup(func() { _ = tel.Shutdown(context.Background()) })
			}
			if fault.CodeOf(err) != telemetry.ErrInvalidConfig {
				t.Fatalf("New = %v, want 90701", err)
			}
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
			}
			if !strings.Contains(err.Error(), "setting="+tt.wantSetting) {
				t.Fatalf("error %q does not name setting=%s", err, tt.wantSetting)
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(fmt.Sprintf("%+v", err), secret) {
				t.Fatalf("error holds a secret: %v", err)
			}
		})
	}

	valid := []telemetry.Config{
		{},
		{SampleRatio: 0},
		{SampleRatio: 1},
		{SampleRatio: 0.5},
		{Endpoint: "http://localhost:4318"},
		{Headers: "authorization=Bearer x"},
	}
	for i, cfg := range valid {
		t.Run(fmt.Sprintf("valid %d", i), func(t *testing.T) {
			blindNew(t, cfg, telemetry.Service{Name: "api"}, slog.New(slog.DiscardHandler))
		})
	}
}

// "A nil logger panics, as it is a program error found at start."
func TestBlindNilLoggerPanics(t *testing.T) {
	for _, cfg := range []telemetry.Config{{}, {Enabled: true, Endpoint: "http://127.0.0.1:1", SampleRatio: 1}} {
		t.Run(fmt.Sprint(cfg.Enabled), func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("New with a nil logger did not panic")
				}
			}()
			tel, _ := telemetry.New(cfg, telemetry.Service{Name: "api"}, nil)
			if tel != nil {
				_ = tel.Shutdown(context.Background())
			}
		})
	}
}

// "It is off by default: with Config.Enabled false, the providers are
// OpenTelemetry's no-ops". An off Telemetry must never reach the endpoint it was
// given, and its ForceFlush "returns nil whatever the context".
func TestBlindOffIsSilent(t *testing.T) {
	col := blindNewCollector(t)
	logger, _ := blindLogger()
	tel := blindNew(t, telemetry.Config{Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)

	_, span := tel.TracerProvider().Tracer("x").Start(context.Background(), "op")
	if span.IsRecording() || span.SpanContext().IsValid() {
		t.Fatal("an off TracerProvider made a real span")
	}
	span.End()
	blindEmit(t, tel, "off-span")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tel.ForceFlush(canceled); err != nil {
		t.Fatalf("ForceFlush(canceled) on an off Telemetry = %v, want nil", err)
	}
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush = %v", err)
	}
	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}
	if n := col.requests.Load(); n != 0 {
		t.Fatalf("an off Telemetry sent %d requests", n)
	}
}

// "It does no I/O: the exporters dial on their first batch". A collector that is
// down at start must cost nothing in New.
func TestBlindNewDoesNoIO(t *testing.T) {
	col := blindNewCollector(t)
	logger, _ := blindLogger()
	tel := blindNew(t, telemetry.Config{Enabled: true, Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	_ = tel.TracerProvider()
	_ = tel.MeterProvider()
	_ = tel.LoggerProvider()
	if n := col.requests.Load(); n != 0 {
		t.Fatalf("New sent %d requests", n)
	}

	// Down at start: New still succeeds at once.
	start := time.Now()
	down := blindNew(t, telemetry.Config{Enabled: true, Endpoint: "http://127.0.0.1:1", SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("New took %v with the collector down", d)
	}
	_ = down
}

// When on, the three signals reach the collector over OTLP/HTTP with the
// configured headers, and every span names the service on its resource.
func TestBlindEnabledExportsAllSignals(t *testing.T) {
	col := blindNewCollector(t)
	logger, _ := blindLogger()
	tel := blindNew(t,
		telemetry.Config{Enabled: true, Endpoint: col.srv.URL, Headers: "x-blind-token=abc123", SampleRatio: 1},
		telemetry.Service{Name: "api", Version: "1.2.3", Environment: "test"},
		logger)
	blindEmit(t, tel, "exported-span")
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	for _, sig := range []string{"/v1/traces", "/v1/metrics", "/v1/logs"} {
		if col.pathCount(sig) == 0 {
			t.Errorf("nothing reached %s", sig)
		}
	}

	col.mu.Lock()
	defer col.mu.Unlock()
	for i, h := range col.headers {
		if h.Get("x-blind-token") != "abc123" {
			t.Errorf("request %d to %s lacks the configured header", i, col.paths[i])
		}
	}
	found := false
	for _, req := range col.traces {
		for _, rs := range req.GetResourceSpans() {
			attrs := map[string]string{}
			for _, kv := range rs.GetResource().GetAttributes() {
				attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
			}
			for _, ss := range rs.GetScopeSpans() {
				for _, s := range ss.GetSpans() {
					if s.GetName() != "exported-span" {
						continue
					}
					found = true
					want := map[string]string{"service.name": "api", "service.version": "1.2.3", "deployment.environment.name": "test"}
					for k, v := range want {
						if attrs[k] != v {
							t.Errorf("resource %s = %q, want %q", k, attrs[k], v)
						}
					}
				}
			}
		}
	}
	if !found {
		t.Fatalf("the span did not reach the collector; got %q", col.spans)
	}
}

// "the endpoint, headers, compression, sampler and service name come only from
// Config and Service", and OTEL_RESOURCE_ATTRIBUTES "adds attributes and never
// replaces the service's own".
func TestBlindEnvironmentCannotOverride(t *testing.T) {
	col := blindNewCollector(t)
	other := blindNewCollector(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", other.srv.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", other.srv.URL+"/v1/traces")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-env-header=from-env")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_off")
	t.Setenv("OTEL_SERVICE_NAME", "evil")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.name=evil2,blind.team=core")

	logger, _ := blindLogger()
	tel := blindNew(t, telemetry.Config{Enabled: true, Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	blindEmit(t, tel, "env-span")
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	if n := other.requests.Load(); n != 0 {
		t.Fatalf("%d requests went to the OTEL_EXPORTER_OTLP_ENDPOINT collector", n)
	}
	names := col.spanNames()
	if len(names) == 0 {
		t.Fatal("no span reached the configured collector (OTEL_TRACES_SAMPLER overrode SampleRatio?)")
	}

	col.mu.Lock()
	defer col.mu.Unlock()
	for _, h := range col.headers {
		if h.Get("x-env-header") != "" {
			t.Fatal("OTEL_EXPORTER_OTLP_HEADERS reached the collector")
		}
	}
	for _, req := range col.traces {
		for _, rs := range req.GetResourceSpans() {
			attrs := map[string]string{}
			for _, kv := range rs.GetResource().GetAttributes() {
				attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
			}
			if attrs["service.name"] != "api" {
				t.Errorf("service.name = %q, want api", attrs["service.name"])
			}
			if attrs["blind.team"] != "core" {
				t.Errorf("OTEL_RESOURCE_ATTRIBUTES did not add blind.team: %v", attrs)
			}
		}
	}
}

// "a literal Config with SampleRatio 0 keeps no new trace once it is on".
func TestBlindSampleRatioZeroKeepsNothing(t *testing.T) {
	col := blindNewCollector(t)
	logger, _ := blindLogger()
	tel := blindNew(t, telemetry.Config{Enabled: true, Endpoint: col.srv.URL}, telemetry.Service{Name: "api"}, logger)
	_, span := tel.TracerProvider().Tracer("x").Start(context.Background(), "unsampled")
	if span.SpanContext().IsSampled() {
		t.Fatal("a span was sampled with SampleRatio 0")
	}
	span.End()
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	for _, n := range col.spanNames() {
		if n == "unsampled" {
			t.Fatal("a span was exported with SampleRatio 0")
		}
	}
}

// "a failed export is logged once per signal when an outage starts
// (telemetry.export.failed) and once when it ends (telemetry.export.recovered),
// and its batch is lost." No log line may hold the headers.
func TestBlindExportOutageLogging(t *testing.T) {
	const token = "Bearer-blind-topsecret"
	col := blindNewCollector(t)
	col.status.Store(http.StatusBadRequest)
	logger, logs := blindLogger()
	tel := blindNew(t,
		telemetry.Config{Enabled: true, Endpoint: col.srv.URL, Headers: "authorization=" + token, SampleRatio: 1},
		telemetry.Service{Name: "api"}, logger)

	var flushErrs []error
	start := time.Now()
	blindEmit(t, tel, "lost-1")
	flushErrs = append(flushErrs, blindFlush(t, tel))
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("a failing collector blocked ForceFlush for %v", d)
	}
	if n := logs.count("telemetry.export.failed"); n != 3 {
		t.Fatalf("after the outage started: %d telemetry.export.failed, want 3 (one per signal)\n%s", n, logs.all())
	}

	blindEmit(t, tel, "lost-2")
	flushErrs = append(flushErrs, blindFlush(t, tel))
	if n := logs.count("telemetry.export.failed"); n != 3 {
		t.Fatalf("during the outage: %d telemetry.export.failed, want still 3\n%s", n, logs.all())
	}
	if n := logs.count("telemetry.export.recovered"); n != 0 {
		t.Fatalf("recovered logged during the outage: %d", n)
	}

	col.status.Store(http.StatusOK)
	blindEmit(t, tel, "kept-3")
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush after recovery: %v", err)
	}
	if n := logs.count("telemetry.export.recovered"); n != 3 {
		t.Fatalf("after recovery: %d telemetry.export.recovered, want 3\n%s", n, logs.all())
	}

	blindEmit(t, tel, "kept-4")
	_ = blindFlush(t, tel)
	if n := logs.count("telemetry.export.recovered"); n != 3 {
		t.Fatalf("after a second healthy round: %d recovered, want still 3", n)
	}
	if n := logs.count("telemetry.export.failed"); n != 3 {
		t.Fatalf("after a second healthy round: %d failed, want still 3", n)
	}

	got := map[string]bool{}
	for _, n := range col.spanNames() {
		got[n] = true
	}
	if !got["kept-3"] || !got["kept-4"] {
		t.Fatalf("healthy spans missing: %v", got)
	}
	if got["lost-1"] || got["lost-2"] {
		// A failed batch reappearing means it was buffered and resent.
		t.Fatalf("failed batches were resent after recovery: %v", got)
	}
	if strings.Contains(logs.all(), token) {
		t.Fatalf("a log line holds the header value:\n%s", logs.all())
	}
	for _, err := range flushErrs {
		if err != nil && (strings.Contains(err.Error(), token) || strings.Contains(fmt.Sprintf("%+v", err), token)) {
			t.Fatalf("a ForceFlush error holds the header value: %v", err)
		}
	}
}

// "a header or the user info of an endpoint must never reach a log line": an
// endpoint with user info, against a refusing and a hung collector, must not
// show its password in New's error, in ForceFlush's or Shutdown's, or in a log.
func TestBlindEndpointUserInfoNeverLeaks(t *testing.T) {
	const password = "pw-endpoint-secret"
	tests := []struct {
		name     string
		giveHung bool
	}{
		{name: "refusing collector"},
		{name: "hung collector", giveHung: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.giveHung {
					select {
					case <-release:
					case <-r.Context().Done():
					}
					return
				}
				w.WriteHeader(http.StatusBadRequest)
			}))
			t.Cleanup(srv.Close)
			t.Cleanup(func() { close(release) })

			endpoint := strings.Replace(srv.URL, "http://", "http://blinduser:"+password+"@", 1)
			logger, logs := blindLogger()
			var errs []error
			tel, err := telemetry.New(telemetry.Config{Enabled: true, Endpoint: endpoint, Headers: "authorization=" + password, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
			errs = append(errs, err)
			if err == nil {
				blindEmit(t, tel, "userinfo")
				ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
				errs = append(errs, tel.ForceFlush(ctx))
				cancel()
				blindEmit(t, tel, "userinfo-2")
				ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
				errs = append(errs, tel.Shutdown(ctx))
				cancel()
			}
			for _, e := range errs {
				if e != nil && (strings.Contains(e.Error(), password) || strings.Contains(fmt.Sprintf("%+v", e), password)) {
					t.Fatalf("an error holds the endpoint's password: %v", e)
				}
			}
			if strings.Contains(logs.all(), password) {
				t.Fatalf("a log line holds the endpoint's password:\n%s", logs.all())
			}
		})
	}
}

// "ForceFlush and Shutdown wait at most for their context." A hung collector
// must not hold a program's shutdown past its own timeout.
func TestBlindFlushAndShutdownBoundedByContext(t *testing.T) {
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	logger, logs := blindLogger()
	tel, err := telemetry.New(telemetry.Config{Enabled: true, Endpoint: srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	if err != nil {
		t.Fatal(err)
	}
	blindEmit(t, tel, "hung")

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	start := time.Now()
	err = tel.ForceFlush(ctx)
	cancel()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("ForceFlush took %v past a 200ms context", d)
	}
	if !fault.Is(err, telemetry.ErrFlushTimeout) {
		t.Fatalf("ForceFlush = %v, want 90702", err)
	}
	if fault.CodeOf(err).Kind() != fault.DeadlineExceeded {
		t.Fatalf("kind = %v, want DeadlineExceeded", fault.CodeOf(err).Kind())
	}

	blindEmit(t, tel, "hung-2")
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	start = time.Now()
	err = tel.Shutdown(ctx)
	cancel()
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("Shutdown took %v past a 200ms context", d)
	}
	if err == nil {
		t.Fatal("Shutdown against a hung collector returned nil")
	}
	if !fault.Is(err, telemetry.ErrFlushTimeout) && !fault.Is(err, telemetry.ErrShutdown) {
		t.Fatalf("Shutdown = %v, want a telemetry fault", err)
	}
	if n := logs.count("telemetry.stopped"); n != 0 {
		t.Fatalf("telemetry.stopped logged although Shutdown failed")
	}

	// "a later call returns nil without logging, so a failed first call is not
	// retried", and ForceFlush returns nil "once Shutdown has started".
	if err := tel.Shutdown(context.Background()); err != nil {
		t.Fatalf("second Shutdown = %v, want nil", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tel.ForceFlush(canceled); err != nil {
		t.Fatalf("ForceFlush after Shutdown = %v, want nil", err)
	}
	if n := logs.count("telemetry.stopped"); n != 0 {
		t.Fatalf("a later Shutdown logged telemetry.stopped")
	}
}

// "Only the first call does it, and it logs telemetry.stopped when it returns
// nil; a later call returns nil without logging". Telemetry "is safe for
// concurrent use", so racing calls must agree on one first call.
func TestBlindShutdownOnce(t *testing.T) {
	col := blindNewCollector(t)
	logger, logs := blindLogger()
	tel, err := telemetry.New(telemetry.Config{Enabled: true, Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	if err != nil {
		t.Fatal(err)
	}
	blindEmit(t, tel, "final-batch")

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			errs[i] = tel.Shutdown(ctx)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("Shutdown %d = %v", i, err)
		}
	}
	if n := logs.count("telemetry.stopped"); n != 1 {
		t.Fatalf("telemetry.stopped logged %d times, want 1", n)
	}
	// "the final batches need the time to leave": Shutdown flushes.
	found := false
	for _, n := range col.spanNames() {
		found = found || n == "final-batch"
	}
	if !found {
		t.Fatal("Shutdown did not flush the pending span")
	}
	if err := tel.ForceFlush(context.Background()); err != nil {
		t.Fatalf("ForceFlush after Shutdown = %v, want nil", err)
	}
}

// "Only a failure the system caused fails the span: one the caller caused (not
// found, invalid argument) is left unset ... Err does not end the span", and Err
// returns err unchanged.
func TestBlindSpanErr(t *testing.T) {
	plain := errors.New("plain failure")
	tests := []struct {
		name       string
		giveErr    error
		wantStatus codes.Code
	}{
		{name: "nil", giveErr: nil, wantStatus: codes.Unset},
		{name: "not found", giveErr: fault.New(blindErrNotFound), wantStatus: codes.Unset},
		{name: "invalid argument", giveErr: fault.New(blindErrInvalid), wantStatus: codes.Unset},
		{name: "canceled", giveErr: fault.New(blindErrCanceled), wantStatus: codes.Unset},
		{name: "wrapped not found", giveErr: fmt.Errorf("ctx: %w", fault.New(blindErrNotFound)), wantStatus: codes.Unset},
		{name: "internal", giveErr: fault.New(blindErrInternal), wantStatus: codes.Error},
		{name: "deadline", giveErr: fault.New(blindErrDeadline), wantStatus: codes.Error},
		{name: "plain error is the system's", giveErr: plain, wantStatus: codes.Error},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tp, rec := blindRecorderProvider(nil)
			tracer := telemetry.NewTracer(tp, "orders")
			_, span := tracer.Start(context.Background(), "op")
			got := span.Err(tt.giveErr)
			if got != tt.giveErr {
				t.Fatalf("Err returned %v, want the same error %v", got, tt.giveErr)
			}
			if len(rec.Ended()) != 0 {
				t.Fatal("Err ended the span")
			}
			span.End()
			ended := rec.Ended()
			if len(ended) != 1 {
				t.Fatalf("%d spans ended, want 1", len(ended))
			}
			if s := ended[0].Status().Code; s != tt.wantStatus {
				t.Fatalf("status = %v, want %v", s, tt.wantStatus)
			}
		})
	}
}

// Start: "an internal span named name, a child of the span in ctx ... args
// become attributes at start, read as log/slog reads them, so a sampler sees
// them." Set adds attributes later.
func TestBlindTracerStart(t *testing.T) {
	sampler := &blindSampler{}
	tp, rec := blindRecorderProvider(sampler)
	tracer := telemetry.NewTracer(tp, "orders")

	ctx, parent := tracer.Start(context.Background(), "parent")
	cctx, child := tracer.Start(ctx, "orders.createOrder",
		"orderID", 42, slog.String("tenant", "t1"), "ok", true, "ratio", 0.5)
	child.Set("late", "yes", slog.Int("count", 3))
	if trace.SpanFromContext(cctx).SpanContext().SpanID() == trace.SpanFromContext(ctx).SpanContext().SpanID() {
		t.Fatal("the returned context does not carry the child span")
	}
	child.End()
	parent.End()

	seen := sampler.attrsOf("orders.createOrder")
	for k, v := range map[string]string{"orderID": "42", "tenant": "t1", "ok": "true", "ratio": "0.5"} {
		if seen[k] != v {
			t.Errorf("sampler saw %s = %q, want %q (all %v)", k, seen[k], v, seen)
		}
	}

	var c, p sdktrace.ReadOnlySpan
	for _, s := range rec.Ended() {
		switch s.Name() {
		case "orders.createOrder":
			c = s
		case "parent":
			p = s
		}
	}
	if c == nil || p == nil {
		t.Fatalf("spans missing: %v", rec.Ended())
	}
	if c.Parent().SpanID() != p.SpanContext().SpanID() || c.SpanContext().TraceID() != p.SpanContext().TraceID() {
		t.Fatal("the child is not a child of the span in ctx")
	}
	if c.SpanKind() != trace.SpanKindInternal {
		t.Fatalf("kind = %v, want internal", c.SpanKind())
	}
	if c.InstrumentationScope().Name != "orders" {
		t.Fatalf("scope = %q, want orders", c.InstrumentationScope().Name)
	}
	attrs := map[string]string{}
	for _, kv := range c.Attributes() {
		attrs[string(kv.Key)] = kv.Value.Emit()
	}
	for k, v := range map[string]string{"orderID": "42", "tenant": "t1", "ok": "true", "late": "yes", "count": "3"} {
		if attrs[k] != v {
			t.Errorf("span attribute %s = %q, want %q (all %v)", k, attrs[k], v, attrs)
		}
	}
}

type blindSampler struct {
	mu    sync.Mutex
	attrs map[string]map[string]string
}

func (s *blindSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attrs == nil {
		s.attrs = map[string]map[string]string{}
	}
	m := map[string]string{}
	for _, kv := range p.Attributes {
		m[string(kv.Key)] = kv.Value.Emit()
	}
	s.attrs[p.Name] = m
	return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: trace.SpanContextFromContext(p.ParentContext).TraceState()}
}

func (s *blindSampler) Description() string { return "blind" }

func (s *blindSampler) attrsOf(name string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attrs[name]
}

// "The zero Tracer, and one built on a nil provider, starts no-op spans" and
// "The zero Span is a no-op": a test passes nil and nothing panics.
func TestBlindNoOpTracersAndSpans(t *testing.T) {
	boom := errors.New("boom")
	tracers := map[string]telemetry.Tracer{
		"zero":         {},
		"nil provider": telemetry.NewTracer(nil, "orders"),
	}
	for name, tr := range tracers {
		t.Run(name, func(t *testing.T) {
			ctx, span := tr.Start(context.Background(), "op", "k", "v")
			if ctx == nil {
				t.Fatal("Start returned a nil context")
			}
			if trace.SpanFromContext(ctx).IsRecording() {
				t.Fatal("a no-op tracer made a recording span")
			}
			span.Set("a", 1)
			if span.Err(boom) != boom {
				t.Fatal("Err did not return the error unchanged")
			}
			span.End()
		})
	}
	t.Run("zero span", func(t *testing.T) {
		var s telemetry.Span
		s.Set("a", 1, "odd")
		if s.Err(boom) != boom || s.Err(nil) != nil {
			t.Fatal("zero Span Err did not return its argument")
		}
		s.End()
		s.End()
	})
	t.Run("odd args do not panic", func(t *testing.T) {
		tp, _ := blindRecorderProvider(nil)
		_, s := telemetry.NewTracer(tp, "x").Start(context.Background(), "op", "dangling")
		s.Set("also-dangling")
		s.End()
	})
}

// "Propagator reads and writes W3C traceparent and tracestate. It carries no
// baggage".
func TestBlindPropagator(t *testing.T) {
	prop := telemetry.Propagator()
	fields := strings.Join(prop.Fields(), ",")
	if !strings.Contains(fields, "traceparent") || !strings.Contains(fields, "tracestate") {
		t.Fatalf("Fields() = %q, want traceparent and tracestate", fields)
	}
	if strings.Contains(fields, "baggage") {
		t.Fatalf("Fields() = %q carries baggage", fields)
	}

	tp, _ := blindRecorderProvider(nil)
	ctx, span := tp.Tracer("x").Start(context.Background(), "op")
	defer span.End()
	ts, err := trace.ParseTraceState("vendor=value")
	if err != nil {
		t.Fatal(err)
	}
	ctx = trace.ContextWithSpanContext(ctx, span.SpanContext().WithTraceState(ts))
	member, err := baggage.NewMember("user.email", "someone@example.com")
	if err != nil {
		t.Fatal(err)
	}
	bag, err := baggage.New(member)
	if err != nil {
		t.Fatal(err)
	}
	ctx = baggage.ContextWithBaggage(ctx, bag)

	carrier := propagation.MapCarrier{}
	prop.Inject(ctx, carrier)
	if carrier.Get("traceparent") == "" {
		t.Fatalf("no traceparent written: %v", carrier)
	}
	if carrier.Get("tracestate") != "vendor=value" {
		t.Fatalf("tracestate = %q", carrier.Get("tracestate"))
	}
	if carrier.Get("baggage") != "" {
		t.Fatalf("baggage was written: %q", carrier.Get("baggage"))
	}

	in := propagation.MapCarrier{
		"traceparent": carrier.Get("traceparent"),
		"tracestate":  "vendor=value",
		"baggage":     "user.email=someone%40example.com",
	}
	out := prop.Extract(context.Background(), in)
	sc := trace.SpanContextFromContext(out)
	if sc.TraceID() != span.SpanContext().TraceID() || sc.SpanID() != span.SpanContext().SpanID() || !sc.IsRemote() {
		t.Fatalf("extracted %v, want the injected span", sc)
	}
	if sc.TraceState().Get("vendor") != "value" {
		t.Fatal("tracestate not extracted")
	}
	if baggage.FromContext(out).Len() != 0 {
		t.Fatal("baggage was extracted")
	}
}

// "No OpenTelemetry global is ever set or read": building and using a
// Telemetry, on or off, leaves every global as it was.
func TestBlindNoGlobals(t *testing.T) {
	tpBefore := otel.GetTracerProvider()
	mpBefore := otel.GetMeterProvider()
	propBefore := otel.GetTextMapPropagator()
	lpBefore := logglobal.GetLoggerProvider()

	col := blindNewCollector(t)
	logger, _ := blindLogger()
	for _, on := range []bool{false, true} {
		tel := blindNew(t, telemetry.Config{Enabled: on, Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
		blindEmit(t, tel, "globals")
		_ = blindFlush(t, tel)
		_ = telemetry.Propagator()
	}

	if otel.GetTracerProvider() != tpBefore {
		t.Error("the global TracerProvider changed")
	}
	if otel.GetMeterProvider() != mpBefore {
		t.Error("the global MeterProvider changed")
	}
	if otel.GetTextMapPropagator() != propBefore {
		t.Error("the global TextMapPropagator changed")
	}
	if logglobal.GetLoggerProvider() != lpBefore {
		t.Error("the global LoggerProvider changed")
	}
}

// "Telemetry holds the three providers of one program. It is safe for concurrent
// use." Emitting, flushing and finally shutting down from many goroutines must not
// race.
func TestBlindConcurrentUse(t *testing.T) {
	col := blindNewCollector(t)
	logger, _ := blindLogger()
	tel := blindNew(t, telemetry.Config{Enabled: true, Endpoint: col.srv.URL, SampleRatio: 1}, telemetry.Service{Name: "api"}, logger)
	tracer := telemetry.NewTracer(tel.TracerProvider(), "conc")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				ctx, span := tracer.Start(context.Background(), "conc", "i", i, "j", j)
				span.Set("k", attribute.IntValue(j).AsInt64())
				_, child := tracer.Start(ctx, "child")
				child.End()
				_ = span.Err(fault.New(blindErrInternal))
				span.End()
				blindEmit(t, tel, "conc-emit")
				if j%5 == 0 {
					_ = blindFlush(t, tel)
				}
			}
		}()
	}
	wg.Wait()
	if err := blindFlush(t, tel); err != nil {
		t.Fatalf("ForceFlush: %v", err)
	}
	if len(col.spanNames()) == 0 {
		t.Fatal("no span reached the collector")
	}
}
