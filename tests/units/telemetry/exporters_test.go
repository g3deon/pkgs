package telemetry_test

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"

	"go.g3deon.com/pkgs/telemetry"
)

// withSignal keeps the records named msg that carry signal: a failing collector also fails the
// metrics a flush posts, so a test counts one signal at a time.
func withSignal(records []map[string]any, msg, signal string) []map[string]any {
	var out []map[string]any
	for _, record := range records {
		if record["msg"] == msg && record["signal"] == signal {
			out = append(out, record)
		}
	}
	return out
}

// newOnLogged is newOn with its Shutdown registered, so no exporter outlives the test.
func newOnLogged(t *testing.T, endpoint string, headers string, logger *slog.Logger) *telemetry.Telemetry {
	t.Helper()
	cfg := telemetry.Config{Enabled: true, Endpoint: endpoint, Headers: headers, SampleRatio: 1}
	tel, err := telemetry.New(cfg, telemetry.Service{Name: "api"}, logger)
	if err != nil {
		t.Fatalf("New returned %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})
	return tel
}

func TestExport_Failing_LogsOncePerOutage(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	logger, capture := newLogCapture()
	ctx := testContext(t)
	tel := newOnLogged(t, c.URL, "", logger)

	c.setStatus(500)
	for range 2 {
		endSpan(ctx, tel, "orders.createOrder")
		if err := tel.ForceFlush(ctx); err != nil {
			t.Fatalf("ForceFlush against a failing collector returned %v, want nil", err)
		}
	}

	failed := withSignal(capture.records(t), "telemetry.export.failed", "traces")
	if len(failed) != 1 {
		t.Fatalf("telemetry.export.failed for traces logged %d times, want 1: %v", len(failed), failed)
	}
	if got := failed[0]["level"]; got != "WARN" {
		t.Errorf("failed level = %v, want WARN", got)
	}
	if got, _ := failed[0]["error"].(string); !strings.Contains(got, "500") {
		t.Errorf("failed error = %q, want the status 500 in it", got)
	}

	c.setStatus(200)
	endSpan(ctx, tel, "orders.createOrder")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush after the recovery returned %v, want nil", err)
	}
	recovered := withSignal(capture.records(t), "telemetry.export.recovered", "traces")
	if len(recovered) != 1 {
		t.Fatalf("telemetry.export.recovered for traces logged %d times, want 1: %v", len(recovered), recovered)
	}
	if got := recovered[0]["level"]; got != "INFO" {
		t.Errorf("recovered level = %v, want INFO", got)
	}
	if got := recovered[0]["failures"]; got != float64(2) {
		t.Errorf("recovered failures = %v, want 2", got)
	}

	endSpan(ctx, tel, "orders.createOrder")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v, want nil", err)
	}
	var all []map[string]any
	for _, record := range capture.records(t) {
		if record["signal"] == "traces" {
			all = append(all, record)
		}
	}
	if len(all) != 2 {
		t.Errorf("records for traces = %v, want only the one failed and the one recovered", all)
	}
}

func TestExport_Failing_PerSignal(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveSignal string
		produce    func(context.Context, *telemetry.Telemetry) error
	}{
		{
			name:       "traces",
			giveSignal: "traces",
			produce: func(ctx context.Context, tel *telemetry.Telemetry) error {
				endSpan(ctx, tel, "orders.createOrder")
				return nil
			},
		},
		{
			name:       "metrics",
			giveSignal: "metrics",
			produce: func(ctx context.Context, tel *telemetry.Telemetry) error {
				counter, err := tel.MeterProvider().Meter("orders").Int64Counter("orders.created")
				if err != nil {
					return err
				}
				counter.Add(ctx, 1)
				return nil
			},
		},
		{
			name:       "logs",
			giveSignal: "logs",
			produce: func(ctx context.Context, tel *telemetry.Telemetry) error {
				var record otellog.Record
				record.SetBody(attribute.StringValue("hello"))
				tel.LoggerProvider().Logger("orders").Emit(ctx, record)
				return nil
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newCollector(t)
			c.setStatus(500)
			logger, capture := newLogCapture()
			ctx := testContext(t)
			tel := newOnLogged(t, c.URL, "", logger)

			if err := tt.produce(ctx, tel); err != nil {
				t.Fatalf("producing the signal returned %v", err)
			}
			if err := tel.ForceFlush(ctx); err != nil {
				t.Fatalf("ForceFlush returned %v, want nil", err)
			}

			got := withSignal(capture.records(t), "telemetry.export.failed", tt.giveSignal)
			if len(got) != 1 {
				t.Errorf("telemetry.export.failed for %s logged %d times, want 1: %v", tt.giveSignal, len(got), got)
			}
		})
	}
}

func TestExport_CollectorDown_NeverBlocks(t *testing.T) {
	t.Parallel()
	logger, capture := newLogCapture()
	tel := newOnLogged(t, closedEndpoint(t), "", logger)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	endSpan(ctx, tel, "orders.createOrder")
	start := time.Now()
	err := tel.ForceFlush(ctx)
	elapsed := time.Since(start)

	if err != nil {
		t.Errorf("ForceFlush with the collector down returned %v, want nil", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("ForceFlush took %v, want under 2s", elapsed)
	}
	got := withSignal(capture.records(t), "telemetry.export.failed", "traces")
	if len(got) != 1 {
		t.Errorf("telemetry.export.failed for traces logged %d times, want 1: %v", len(got), got)
	}
}

func TestExport_Failing_HeadersNeverLogged(t *testing.T) {
	t.Parallel()
	c := newCollector(t)
	c.setStatus(500)
	logger, capture := newLogCapture()
	ctx := testContext(t)
	tel := newOnLogged(t, c.URL, "Authorization=Bearer%20s3cr3t", logger)

	endSpan(ctx, tel, "orders.createOrder")
	if err := tel.ForceFlush(ctx); err != nil {
		t.Fatalf("ForceFlush returned %v, want nil", err)
	}

	if len(withSignal(capture.records(t), "telemetry.export.failed", "traces")) == 0 {
		t.Fatal("no telemetry.export.failed was logged, so the test checks nothing")
	}
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if strings.Contains(capture.buf.String(), "s3cr3t") {
		t.Errorf("the log holds the header's value: %s", capture.buf.String())
	}
}

// The collector's answer is not ours to log: a gateway that refuses a request may reflect the
// Authorization header into its body, and the exporters put that body in their error text.
func TestExport_Failing_ResponseBodyNeverLogged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveStatus  int
		wantInError string
	}{
		{"bad request", 400, "400"},
		{"unauthorized", 401, "401"},
		{"forbidden", 403, "403"},
		{"server error", 500, "500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newCollector(t)
			c.setStatus(tt.giveStatus)
			c.echoAuthorization()
			logger, capture := newLogCapture()
			ctx := testContext(t)
			tel := newOnLogged(t, c.URL, "Authorization=Bearer%20s3cr3t", logger)
			counter, err := tel.MeterProvider().Meter("orders").Int64Counter("orders.created")
			if err != nil {
				t.Fatalf("Int64Counter returned %v", err)
			}

			endSpan(ctx, tel, "orders.createOrder")
			counter.Add(ctx, 1)
			if err := tel.ForceFlush(ctx); err != nil {
				t.Fatalf("ForceFlush returned %v, want nil", err)
			}

			for _, signal := range []string{"traces", "metrics"} {
				failed := withSignal(capture.records(t), "telemetry.export.failed", signal)
				if len(failed) != 1 {
					t.Fatalf("telemetry.export.failed for %s logged %d times, want 1", signal, len(failed))
				}
				text, _ := failed[0]["error"].(string)
				if !strings.Contains(text, tt.wantInError) {
					t.Errorf("%s error = %q, want the status %s kept in it", signal, text, tt.wantInError)
				}
				if !strings.Contains(text, c.URL) {
					t.Errorf("%s error = %q, want the URL kept in it", signal, text)
				}
			}
			capture.mu.Lock()
			defer capture.mu.Unlock()
			if strings.Contains(capture.buf.String(), "s3cr3t") || strings.Contains(capture.buf.String(), "rejected") {
				t.Errorf("the log holds text of the collector's answer: %s", capture.buf.String())
			}
		})
	}
}

// The OTLP/HTTP exporters retry 429, 502, 503 and 504, and word those errors differently
// ("retry-able request failure: body: ..."), so the body is cut there too. The retry loop outlives
// the flush, so the flush gets a short context and the test asserts it ends, not that it succeeds.
func TestExport_FailingRetryable_ResponseBodyNeverLogged(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveStatus int
	}{
		{"too many requests", 429},
		{"bad gateway", 502},
		{"service unavailable", 503},
		{"gateway timeout", 504},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := newCollector(t)
			c.setStatus(tt.giveStatus)
			c.echoAuthorization()
			logger, capture := newLogCapture()
			tel := newOnLogged(t, c.URL, "Authorization=Bearer%20s3cr3t", logger)
			counter, err := tel.MeterProvider().Meter("orders").Int64Counter("orders.created")
			if err != nil {
				t.Fatalf("Int64Counter returned %v", err)
			}
			ctx := testContext(t)
			flushCtx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()

			endSpan(ctx, tel, "orders.createOrder")
			counter.Add(ctx, 1)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = tel.ForceFlush(flushCtx)
			}()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("ForceFlush did not end 2s after its context's deadline")
			}

			// The flush's one deadline is shared by the signals and an export that ends with it may be
			// logged just after the flush returns, so the test waits for one failure to be logged: that
			// is enough for it to check something.
			deadline := time.Now().Add(3 * time.Second)
			for len(withSignal(capture.records(t), "telemetry.export.failed", "traces"))+
				len(withSignal(capture.records(t), "telemetry.export.failed", "metrics")) == 0 {
				if time.Now().After(deadline) {
					t.Fatal("no telemetry.export.failed was logged, so the test checks nothing")
				}
				time.Sleep(10 * time.Millisecond)
			}
			capture.mu.Lock()
			defer capture.mu.Unlock()
			if strings.Contains(capture.buf.String(), "s3cr3t") || strings.Contains(capture.buf.String(), "rejected") {
				t.Errorf("the log holds text of the collector's answer: %s", capture.buf.String())
			}
		})
	}
}

// Not parallel: it swaps the process's OpenTelemetry error handler, which is the one global state
// the test must watch.
//
// The SDK reaches that handler only from its background paths (the batch processor's drain on
// shutdown, its timer, the periodic reader's ticker); ForceFlush hands the export error back to its
// caller instead. So the test ends a span and shuts down without a flush: the drain on shutdown is
// the export that would call the handler were the exporter not wrapped.
func TestExport_Failing_GlobalHandlerSilent(t *testing.T) {
	previous := otel.GetErrorHandler()
	var calls atomic.Int32
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { calls.Add(1) }))
	t.Cleanup(func() { otel.SetErrorHandler(previous) })

	c := newCollector(t)
	c.setStatus(500)
	ctx := testContext(t)
	logger, capture := newLogCapture()
	tel := newOnLogged(t, c.URL, "", logger)

	endSpan(ctx, tel, "orders.createOrder")
	if err := tel.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown returned %v, want nil", err)
	}

	// Without this the test could pass because nothing was exported at all.
	if len(withSignal(capture.records(t), "telemetry.export.failed", "traces")) == 0 {
		t.Fatal("the shutdown drain did not export the span, so the test checks nothing")
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("the global error handler was called %d times, want 0", got)
	}
}
