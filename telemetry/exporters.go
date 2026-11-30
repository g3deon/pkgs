package telemetry

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// exportState counts one signal's consecutive failed exports, so an outage is logged when it starts
// and when it ends, not once per batch.
type exportState struct {
	mu       sync.Mutex
	failures int
}

// record logs the first failure of an outage and the first success after it. The lock is released
// before logging: a handler is not ours to hold a lock across.
func (s *exportState) record(ctx context.Context, log *slog.Logger, signal string, err error) {
	s.mu.Lock()
	var failed bool
	var recovered int
	if err != nil {
		s.failures++
		failed = s.failures == 1
	} else {
		recovered = s.failures
		s.failures = 0
	}
	s.mu.Unlock()

	switch {
	case failed:
		log.WarnContext(ctx, "telemetry.export.failed", "signal", signal, "error", withoutResponseBody(err))
	case recovered > 0:
		log.InfoContext(ctx, "telemetry.export.recovered", "signal", signal, "failures", recovered)
	}
}

// withoutResponseBody is the exporter's error text up to the collector's answer. The OTLP/HTTP
// exporters append the response body, as "401 Unauthorized (body: ...)" or, for the statuses they
// retry (429, 502, 503, 504), as "retry-able request failure: body: ...", and a gateway that refuses
// a request may reflect the Authorization header into it, so no part of that text reaches a log
// line. Masking only the configured value would not do: a server may echo part of it. The body is
// the last part of the text in both forms; the operation, the URL and the status stay. The cut is at
// the earliest marker, because a body (a proxy forwarding its upstream's answer) may hold either one.
func withoutResponseBody(err error) string {
	text := err.Error()
	cut := -1
	for _, marker := range []string{" (body:", "body: "} {
		if i := strings.Index(text, marker); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut < 0 {
		return text
	}
	return strings.TrimRight(text[:cut], " ") + " (response body omitted)"
}

// The wrappers report a failed export as done: the SDK would hand it to OpenTelemetry's global error
// handler, which prints to stderr, and the failure is already logged here.

type traceExporter struct {
	sdktrace.SpanExporter
	log   *slog.Logger
	state exportState
}

func (e *traceExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.state.record(ctx, e.log, "traces", e.SpanExporter.ExportSpans(ctx, spans))
	return nil
}

type metricExporter struct {
	sdkmetric.Exporter
	log   *slog.Logger
	state exportState
}

func (e *metricExporter) Export(ctx context.Context, rm *metricdata.ResourceMetrics) error {
	e.state.record(ctx, e.log, "metrics", e.Exporter.Export(ctx, rm))
	return nil
}

type logExporter struct {
	sdklog.Exporter
	log   *slog.Logger
	state exportState
}

func (e *logExporter) Export(ctx context.Context, records []sdklog.Record) error {
	e.state.record(ctx, e.log, "logs", e.Exporter.Export(ctx, records))
	return nil
}
