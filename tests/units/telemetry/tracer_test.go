package telemetry_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/telemetry"
)

// Defined once in package vars: fault.Define panics on a repeated number, and -count=2 runs a test
// body twice in one process.
var (
	errOrderNotFound = fault.Define(30701, fault.NotFound, "Order not found")
	errPaymentsDown  = fault.Define(30702, fault.Unavailable, "Payments are down")
)

// newRecordedTracer is the one way a test reads spans: a real SDK provider that keeps every span it
// ends.
func newRecordedTracer(scope string) (telemetry.Tracer, *tracetest.SpanRecorder) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	return telemetry.NewTracer(tp, scope), rec
}

func onlyEnded(t *testing.T, rec *tracetest.SpanRecorder) sdktrace.ReadOnlySpan {
	t.Helper()
	ended := rec.Ended()
	if len(ended) != 1 {
		t.Fatalf("ended spans = %d, want 1", len(ended))
	}
	return ended[0]
}

func TestTracer_Start_NameScopeAndAttributes(t *testing.T) {
	t.Parallel()
	tracer, rec := newRecordedTracer("orders")

	_, span := tracer.Start(context.Background(), "orders.createOrder", "orderID", 42, "paid", true)
	span.End()

	got := onlyEnded(t, rec)
	if got.Name() != "orders.createOrder" {
		t.Errorf("Name = %q, want orders.createOrder", got.Name())
	}
	if got.SpanKind() != trace.SpanKindInternal {
		t.Errorf("SpanKind = %v, want internal", got.SpanKind())
	}
	if got.InstrumentationScope().Name != "orders" {
		t.Errorf("scope = %q, want orders", got.InstrumentationScope().Name)
	}
	want := []attribute.KeyValue{attribute.Int64("orderID", 42), attribute.Bool("paid", true)}
	if !reflect.DeepEqual(got.Attributes(), want) {
		t.Errorf("Attributes = %v, want %v", got.Attributes(), want)
	}
}

func TestTracer_Start_ChildOfSpanInContext(t *testing.T) {
	t.Parallel()
	tracer, rec := newRecordedTracer("orders")

	ctx1, parent := tracer.Start(context.Background(), "a")
	_, child := tracer.Start(ctx1, "b")
	child.End()
	parent.End()

	ended := rec.Ended()
	if len(ended) != 2 {
		t.Fatalf("ended spans = %d, want 2", len(ended))
	}
	gotChild, gotParent := ended[0], ended[1]
	if gotChild.Name() != "b" || gotParent.Name() != "a" {
		t.Fatalf("ended order = %q, %q, want b, a", gotChild.Name(), gotParent.Name())
	}
	if gotChild.Parent().SpanID() != gotParent.SpanContext().SpanID() {
		t.Errorf("child's parent = %v, want %v", gotChild.Parent().SpanID(), gotParent.SpanContext().SpanID())
	}
}

func TestSpan_Set_AddsAttributes(t *testing.T) {
	t.Parallel()
	tracer, rec := newRecordedTracer("orders")

	_, span := tracer.Start(context.Background(), "a")
	span.Set("orderID", 7)
	span.End()

	want := []attribute.KeyValue{attribute.Int64("orderID", 7)}
	if got := onlyEnded(t, rec).Attributes(); !reflect.DeepEqual(got, want) {
		t.Errorf("Attributes = %v, want %v", got, want)
	}
}

func TestSpan_Err(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		giveErr         error
		wantCode        int64
		wantKind        int64
		wantStatus      codes.Code
		wantDescription string
		wantEvents      int
	}{
		{
			name:       "expected fault leaves the span unset",
			giveErr:    fault.New(errOrderNotFound, "orderID", 7),
			wantCode:   30701,
			wantKind:   1,
			wantStatus: codes.Unset,
		},
		{
			name:            "unexpected fault fails the span",
			giveErr:         fault.New(errPaymentsDown),
			wantCode:        30702,
			wantKind:        10,
			wantStatus:      codes.Error,
			wantDescription: "Payments are down",
			wantEvents:      1,
		},
		{
			name:            "plain error is internal",
			giveErr:         errors.New("boom"),
			wantCode:        12,
			wantKind:        12,
			wantStatus:      codes.Error,
			wantDescription: "Internal server error",
			wantEvents:      1,
		},
		{
			name:            "outermost fault decides",
			giveErr:         fault.Wrap(fault.New(errOrderNotFound), errPaymentsDown),
			wantCode:        30702,
			wantKind:        10,
			wantStatus:      codes.Error,
			wantDescription: "Payments are down",
			wantEvents:      1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tracer, rec := newRecordedTracer("orders")

			_, span := tracer.Start(context.Background(), "a")
			gotErr := span.Err(tt.giveErr)
			span.End()

			if gotErr != tt.giveErr {
				t.Errorf("Err returned %v, want the same error %v", gotErr, tt.giveErr)
			}
			got := onlyEnded(t, rec)
			want := []attribute.KeyValue{
				attribute.Int64("fault.code", tt.wantCode),
				attribute.Int64("fault.kind", tt.wantKind),
			}
			if !reflect.DeepEqual(got.Attributes(), want) {
				t.Errorf("Attributes = %v, want %v", got.Attributes(), want)
			}
			if got.Status().Code != tt.wantStatus {
				t.Errorf("Status.Code = %v, want %v", got.Status().Code, tt.wantStatus)
			}
			if got.Status().Description != tt.wantDescription {
				t.Errorf("Status.Description = %q, want %q", got.Status().Description, tt.wantDescription)
			}
			if len(got.Events()) != tt.wantEvents {
				t.Fatalf("Events = %d, want %d", len(got.Events()), tt.wantEvents)
			}
			if tt.wantEvents == 1 && got.Events()[0].Name != "exception" {
				t.Errorf("Events[0].Name = %q, want exception", got.Events()[0].Name)
			}
		})
	}
}

func TestSpan_Err_Nil(t *testing.T) {
	t.Parallel()
	tracer, rec := newRecordedTracer("orders")

	_, span := tracer.Start(context.Background(), "a")
	if err := span.Err(nil); err != nil {
		t.Errorf("Err(nil) = %v, want nil", err)
	}
	span.End()

	got := onlyEnded(t, rec)
	if len(got.Attributes()) != 0 {
		t.Errorf("Attributes = %v, want none", got.Attributes())
	}
	if got.Status().Code != codes.Unset {
		t.Errorf("Status.Code = %v, want unset", got.Status().Code)
	}
	if len(got.Events()) != 0 {
		t.Errorf("Events = %d, want none", len(got.Events()))
	}
}

func TestSpan_Err_DoesNotEnd(t *testing.T) {
	t.Parallel()
	tracer, rec := newRecordedTracer("orders")

	_, span := tracer.Start(context.Background(), "a")
	span.Err(errors.New("x"))
	if n := len(rec.Ended()); n != 0 {
		t.Fatalf("ended spans after Err = %d, want 0", n)
	}
	span.End()
	if n := len(rec.Ended()); n != 1 {
		t.Errorf("ended spans after End = %d, want 1", n)
	}
}

func TestTracer_ZeroAndNil_NoOp(t *testing.T) {
	t.Parallel()
	var zero telemetry.Tracer
	tests := []struct {
		name   string
		tracer telemetry.Tracer
	}{
		{"zero tracer", zero},
		{"nil provider", telemetry.NewTracer(nil, "x")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, span := tt.tracer.Start(context.Background(), "a", "k", 1)
			if ctx == nil {
				t.Fatal("Start returned a nil context")
			}
			span.Set("a", 1)
			giveErr := errors.New("boom")
			if got := span.Err(giveErr); got != giveErr {
				t.Errorf("Err = %v, want %v", got, giveErr)
			}
			span.End()
		})
	}

	t.Run("zero span", func(t *testing.T) {
		t.Parallel()
		var s telemetry.Span
		s.Set("a", 1)
		s.End()
		if err := s.Err(nil); err != nil {
			t.Errorf("Err(nil) = %v, want nil", err)
		}
		giveErr := errors.New("boom")
		if got := s.Err(giveErr); got != giveErr {
			t.Errorf("Err = %v, want %v", got, giveErr)
		}
	})
}
