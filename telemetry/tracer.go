package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"

	"go.g3deon.com/pkgs/fault"
)

// noopTracer serves the zero Tracer and one built on a nil provider.
var noopTracer = tracenoop.NewTracerProvider().Tracer("")

// Tracer starts spans in one instrumentation scope ("orders", "database"). The zero Tracer, and one
// built on a nil provider, starts no-op spans, so a test that does not look at spans passes nil.
type Tracer struct {
	tracer trace.Tracer
}

// NewTracer returns the Tracer of provider for scope; a nil provider gives a no-op Tracer.
func NewTracer(provider trace.TracerProvider, scope string) Tracer {
	if provider == nil {
		return Tracer{}
	}
	return Tracer{tracer: provider.Tracer(scope)}
}

// Start begins an internal span named name, a child of the span in ctx, and returns a context that
// carries it. args become attributes at start, read as log/slog reads them, so a sampler sees them.
func (t Tracer) Start(ctx context.Context, name string, args ...any) (context.Context, Span) {
	tracer := t.tracer
	if tracer == nil {
		tracer = noopTracer
	}
	ctx, span := tracer.Start(ctx, name, trace.WithAttributes(attributes(args)...))
	return ctx, Span{span: span}
}

// Span is one operation. The zero Span is a no-op.
type Span struct {
	span trace.Span
}

// Set adds attributes known only after Start.
func (s Span) Set(args ...any) {
	if s.span == nil {
		return
	}
	s.span.SetAttributes(attributes(args)...)
}

// Err records err on the span and returns it unchanged, so a function ends with `return span.Err(err)`.
// Only a failure the system caused fails the span: one the caller caused (not found, invalid
// argument) is left unset, so an error rate counts the system's failures alone. Err does not end the
// span.
func (s Span) Err(err error) error {
	if err == nil || s.span == nil {
		return err
	}
	code := fault.CodeOf(err)
	s.span.SetAttributes(
		attribute.Int("fault.code", code.Number()),
		attribute.Int("fault.kind", code.Kind().Number()),
	)
	if !code.Expected() {
		s.span.RecordError(err)
		s.span.SetStatus(codes.Error, code.Message())
	}
	return err
}

// End ends the span.
func (s Span) End() {
	if s.span == nil {
		return
	}
	s.span.End()
}
