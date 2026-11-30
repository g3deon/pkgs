package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log"
	lognoop "go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"go.g3deon.com/pkgs/fault"
)

// exportTimeout bounds one export request: a collector that never answers costs a batch, not the
// program.
const exportTimeout = 10 * time.Second

// provider is what the three SDK providers share and Telemetry drives.
type provider interface {
	ForceFlush(ctx context.Context) error
	Shutdown(ctx context.Context) error
}

// Telemetry holds the three providers of one program. It is safe for concurrent use.
type Telemetry struct {
	logger *slog.Logger
	tracer trace.TracerProvider
	meter  metric.MeterProvider
	logs   log.LoggerProvider

	// sdk is empty while telemetry is off: there is nothing to flush.
	sdk []provider

	stopping atomic.Bool
	stopOnce sync.Once
}

// New validates cfg and service and builds the providers: no-ops while cfg.Enabled is false. It does
// no I/O: the exporters dial on their first batch, so a collector that is down at start costs
// nothing here. A nil logger panics, as it is a program error found at start.
func New(cfg Config, service Service, logger *slog.Logger) (*Telemetry, error) {
	if logger == nil {
		panic("telemetry: New needs a logger")
	}
	if err := cfg.validate(service); err != nil {
		return nil, err
	}
	t := &Telemetry{
		logger: logger,
		tracer: tracenoop.NewTracerProvider(),
		meter:  metricnoop.NewMeterProvider(),
		logs:   lognoop.NewLoggerProvider(),
	}
	if !cfg.Enabled {
		logger.Debug("telemetry.disabled")
		return t, nil
	}
	if err := t.start(cfg, service); err != nil {
		return nil, err
	}
	logger.Info("telemetry.started", "endpoint", endpointOrDefault(cfg.Endpoint), "sampleRatio", cfg.SampleRatio)
	return t, nil
}

// start builds the exporters first, so a refusal leaves no goroutine behind, then the providers.
// Every setting the OpenTelemetry environment variables could change is passed explicitly, an empty
// header map included: the Config is the only source, so a machine's variables never redirect or
// reconfigure a program.
func (t *Telemetry) start(cfg Config, service Service) error {
	headers, err := parseHeaders(cfg.Headers)
	if err != nil {
		return err
	}
	traceInner, err := newTraceExporter(cfg.Endpoint, headers)
	if err != nil {
		return err
	}
	metricInner, err := newMetricExporter(cfg.Endpoint, headers)
	if err != nil {
		return err
	}
	logInner, err := newLogExporter(cfg.Endpoint, headers)
	if err != nil {
		return err
	}

	// Each exporter is wrapped so that a failed export is logged here once per outage and never
	// reaches OpenTelemetry's global error handler.
	res := newResource(service)
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(&traceExporter{SpanExporter: traceInner, log: t.logger}),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))),
	)
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(&metricExporter{Exporter: metricInner, log: t.logger})),
		sdkmetric.WithResource(res),
	)
	lp := sdklog.NewLoggerProvider(
		sdklog.WithProcessor(sdklog.NewBatchProcessor(&logExporter{Exporter: logInner, log: t.logger})),
		sdklog.WithResource(res),
	)
	t.tracer, t.meter, t.logs = tp, mp, lp
	t.sdk = []provider{tp, mp, lp}
	return nil
}

// newResource is schemaless so that it merges with the SDK's own detected resource without a schema
// URL conflict; the service attributes come last and win over OTEL_SERVICE_NAME.
func newResource(service Service) *resource.Resource {
	attrs := []attribute.KeyValue{attribute.String("service.name", service.Name)}
	if service.Version != "" {
		attrs = append(attrs, attribute.String("service.version", service.Version))
	}
	if service.Environment != "" {
		attrs = append(attrs, attribute.String("deployment.environment.name", service.Environment))
	}
	return resource.NewSchemaless(attrs...)
}

func newTraceExporter(endpoint string, headers map[string]string) (sdktrace.SpanExporter, error) {
	exporter, err := otlptracehttp.New(context.Background(),
		otlptracehttp.WithEndpointURL(signalURL(endpoint, "/v1/traces")),
		otlptracehttp.WithHeaders(headers),
		otlptracehttp.WithCompression(otlptracehttp.GzipCompression),
		otlptracehttp.WithTimeout(exportTimeout),
	)
	if err != nil {
		return nil, exporterRefused(err)
	}
	return exporter, nil
}

func newMetricExporter(endpoint string, headers map[string]string) (sdkmetric.Exporter, error) {
	exporter, err := otlpmetrichttp.New(context.Background(),
		otlpmetrichttp.WithEndpointURL(signalURL(endpoint, "/v1/metrics")),
		otlpmetrichttp.WithHeaders(headers),
		otlpmetrichttp.WithCompression(otlpmetrichttp.GzipCompression),
		otlpmetrichttp.WithTimeout(exportTimeout),
	)
	if err != nil {
		return nil, exporterRefused(err)
	}
	return exporter, nil
}

func newLogExporter(endpoint string, headers map[string]string) (sdklog.Exporter, error) {
	exporter, err := otlploghttp.New(context.Background(),
		otlploghttp.WithEndpointURL(signalURL(endpoint, "/v1/logs")),
		otlploghttp.WithHeaders(headers),
		otlploghttp.WithCompression(otlploghttp.GzipCompression),
		otlploghttp.WithTimeout(exportTimeout),
	)
	if err != nil {
		return nil, exporterRefused(err)
	}
	return exporter, nil
}

// exporterRefused is unreachable after validate, which already vetted the endpoint; it is a fault
// anyway so that nothing leaves New as a bare error. The cause is not kept: an exporter's text may
// repeat the endpoint.
func exporterRefused(error) error {
	return fault.New(ErrInvalidConfig, "setting", "Endpoint", "reason", "the exporter refused it")
}

func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tracer }

func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.meter }

func (t *Telemetry) LoggerProvider() log.LoggerProvider { return t.logs }

// ForceFlush exports what is pending, now. An off Telemetry has nothing to export and returns nil
// whatever the context, and so it does once Shutdown has started (the metric reader would answer
// that it is shut down).
func (t *Telemetry) ForceFlush(ctx context.Context) error {
	if t.stopping.Load() {
		return nil
	}
	return t.drive(ctx, "flush", provider.ForceFlush)
}

// Shutdown flushes and stops. Only the first call does it, and it logs telemetry.stopped when it
// returns nil; a later call returns nil without logging, so a failed first call is not retried.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	var err error
	t.stopOnce.Do(func() {
		t.stopping.Store(true)
		err = t.drive(ctx, "shutdown", provider.Shutdown)
		if err == nil {
			t.logger.Info("telemetry.stopped")
		}
	})
	return err
}

// drive runs step on the three providers in turn, all of them even after a failure, so that a
// failing metric callback does not keep the spans from leaving. A context that is done afterwards
// is a timeout whatever each provider said about it. Off there are no providers, so there is
// nothing to time out and a done context is not an error.
func (t *Telemetry) drive(ctx context.Context, operation string, step func(provider, context.Context) error) error {
	if len(t.sdk) == 0 {
		return nil
	}
	var errs []error
	for _, p := range t.sdk {
		if err := step(p, ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if ctx.Err() != nil {
		return fault.New(ErrFlushTimeout, "operation", operation)
	}
	if len(errs) > 0 {
		return fault.Wrap(errors.Join(errs...), ErrShutdown, "operation", operation)
	}
	return nil
}

// Propagator reads and writes W3C traceparent and tracestate. It carries no baggage: baggage takes
// whatever a caller puts in it to every service downstream, which is how personal data leaks into
// headers.
func Propagator() propagation.TextMapPropagator { return propagation.TraceContext{} }
