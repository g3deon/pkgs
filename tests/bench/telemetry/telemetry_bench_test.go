package telemetry_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/telemetry"
)

// These benchmarks measure the cost a program pays for the package's helpers on its hot paths, so a
// later change can be compared with them. The cases are "off" (Config.Enabled false, the default:
// OpenTelemetry's no-op providers), "sampledOut" (on, SampleRatio 0: the SDK decides not to keep
// the trace) and "sampledIn" (on, SampleRatio 1: spans are recorded and handed to the batch
// processor, which drops what its queue cannot hold, as it would under the same load in production,
// so the loop measures the caller's cost and not the export). An enabled Telemetry exports to an
// in-process server on the loopback interface that answers 200 to everything, so nothing leaves the
// machine.
const (
	traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	spanName    = "orders.createOrder"
)

// Module 398 belongs to the benchmarks.
var errBenchInternal = fault.Define(39801, fault.Internal, "Bench internal failure")

// Results go to package-level variables so the compiler cannot drop the calls.
var (
	sinkContext context.Context
	sinkSpan    telemetry.Span
	sinkError   error
)

// newCollector starts a server that stands in for an OTLP/HTTP collector and returns its URL.
func newCollector(b *testing.B) string {
	b.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	b.Cleanup(srv.Close)
	return srv.URL
}

// newTelemetry builds a Telemetry and registers its Shutdown, which runs before the collector's
// Close since cleanups run in reverse.
func newTelemetry(b *testing.B, cfg telemetry.Config) *telemetry.Telemetry {
	b.Helper()
	tel, err := telemetry.New(cfg, telemetry.Service{Name: "bench"}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tel.Shutdown(ctx); err != nil {
			b.Error(err)
		}
	})
	return tel
}

func off(b *testing.B) *telemetry.Telemetry {
	b.Helper()
	return newTelemetry(b, telemetry.Config{})
}

func sampledOut(b *testing.B) *telemetry.Telemetry {
	b.Helper()
	return newTelemetry(b, telemetry.Config{Enabled: true, Endpoint: newCollector(b), SampleRatio: 0})
}

func sampledIn(b *testing.B) *telemetry.Telemetry {
	b.Helper()
	return newTelemetry(b, telemetry.Config{Enabled: true, Endpoint: newCollector(b), SampleRatio: 1})
}

// benchSpan is the usual shape of an instrumented function: attributes at Start, one more after,
// then End.
func benchSpan(b *testing.B, tel *telemetry.Telemetry) {
	tracer := telemetry.NewTracer(tel.TracerProvider(), "orders")
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		spanCtx, span := tracer.Start(ctx, spanName, "orderID", 42, "tenant", "acme")
		span.Set("items", 3)
		span.End()
		sinkContext, sinkSpan = spanCtx, span
	}
}

func BenchmarkSpan_off(b *testing.B) { benchSpan(b, off(b)) }

func BenchmarkSpan_sampledOut(b *testing.B) { benchSpan(b, sampledOut(b)) }

func BenchmarkSpan_sampledIn(b *testing.B) { benchSpan(b, sampledIn(b)) }

// BenchmarkSpan_sampledInParallel shows what the batch processor's queue costs when every core
// starts spans.
func BenchmarkSpan_sampledInParallel(b *testing.B) {
	tracer := telemetry.NewTracer(sampledIn(b).TracerProvider(), "orders")
	ctx := context.Background()

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, span := tracer.Start(ctx, spanName, "orderID", 42, "tenant", "acme")
			span.Set("items", 3)
			span.End()
		}
	})
}

// BenchmarkSpanErr_sampledIn is a failing operation the system caused: Err records the error as an
// event and sets the status on a recorded span.
func BenchmarkSpanErr_sampledIn(b *testing.B) {
	tracer := telemetry.NewTracer(sampledIn(b).TracerProvider(), "orders")
	ctx := context.Background()
	err := fault.New(errBenchInternal, "orderID", 42)

	b.ReportAllocs()
	for b.Loop() {
		_, span := tracer.Start(ctx, spanName, "orderID", 42)
		sinkError = span.Err(err)
		span.End()
	}
}

func benchCounterAdd(b *testing.B, tel *telemetry.Telemetry) {
	counter, err := tel.MeterProvider().Meter("orders").Int64Counter("orders.created")
	if err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	attrs := metric.WithAttributes(attribute.String("status", "ok"))

	b.ReportAllocs()
	for b.Loop() {
		counter.Add(ctx, 1, attrs)
	}
}

func BenchmarkCounterAdd_off(b *testing.B) { benchCounterAdd(b, off(b)) }

// BenchmarkCounterAdd_on aggregates in memory: the periodic reader exports every minute, so no
// request is made while the benchmark runs.
func BenchmarkCounterAdd_on(b *testing.B) { benchCounterAdd(b, sampledIn(b)) }

func BenchmarkPropagator_extract(b *testing.B) {
	propagator := telemetry.Propagator()
	ctx := context.Background()
	carrier := propagation.MapCarrier{"traceparent": traceparent}

	b.ReportAllocs()
	for b.Loop() {
		sinkContext = propagator.Extract(ctx, carrier)
	}
}

func BenchmarkPropagator_inject(b *testing.B) {
	propagator := telemetry.Propagator()
	ctx := propagator.Extract(context.Background(), propagation.MapCarrier{"traceparent": traceparent})
	carrier := propagation.MapCarrier{}

	b.ReportAllocs()
	for b.Loop() {
		propagator.Inject(ctx, carrier)
	}
	if carrier.Get("traceparent") == "" {
		b.Fatal("Inject wrote no traceparent")
	}
}
