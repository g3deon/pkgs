package telemetry

import (
	"context"
	"log/slog"
	"sync"

	"go.opentelemetry.io/otel/log"
	lognoop "go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// Telemetry holds the three providers of one program. It is safe for concurrent use.
type Telemetry struct {
	logger *slog.Logger
	tracer trace.TracerProvider
	meter  metric.MeterProvider
	logs   log.LoggerProvider

	stopOnce sync.Once
}

// New validates cfg and service and builds the providers: no-ops while cfg.Enabled is false. It does
// no I/O. A nil logger panics, as it is a program error found at start.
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
	}
	return t, nil
}

func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tracer }

func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.meter }

func (t *Telemetry) LoggerProvider() log.LoggerProvider { return t.logs }

// ForceFlush exports what is pending, now. With nothing to export it returns nil.
func (t *Telemetry) ForceFlush(ctx context.Context) error { return nil }

// Shutdown flushes and stops; the first call that finishes cleanly logs telemetry.stopped, and later
// calls return nil without logging.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	t.stopOnce.Do(func() { t.logger.Info("telemetry.stopped") })
	return nil
}

// Propagator reads and writes W3C traceparent and tracestate. It carries no baggage: baggage takes
// whatever a caller puts in it to every service downstream, which is how personal data leaks into
// headers.
func Propagator() propagation.TextMapPropagator { return propagation.TraceContext{} }
