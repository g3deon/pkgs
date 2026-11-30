package telemetry_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"reflect"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// valuer resolves to a string, as a type that hides its fields from a log line does.
type valuer struct{}

func (valuer) LogValue() slog.Value { return slog.StringValue("resolved") }

func TestStart_ArgsToAttributes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveArgs []any
		want     []attribute.KeyValue
	}{
		{"string", []any{"s", "x"}, []attribute.KeyValue{attribute.String("s", "x")}},
		{"int", []any{"i", -3}, []attribute.KeyValue{attribute.Int64("i", -3)}},
		{"uint64 that fits", []any{"u", uint64(7)}, []attribute.KeyValue{attribute.Int64("u", 7)}},
		{
			"uint64 that overflows int64",
			[]any{"big", uint64(math.MaxUint64)},
			[]attribute.KeyValue{attribute.String("big", "18446744073709551615")},
		},
		{"float", []any{"f", 1.5}, []attribute.KeyValue{attribute.Float64("f", 1.5)}},
		{"bool", []any{"b", true}, []attribute.KeyValue{attribute.Bool("b", true)}},
		{"duration as text", []any{"d", 16 * time.Millisecond}, []attribute.KeyValue{attribute.String("d", "16ms")}},
		{
			"time as RFC 3339 with nanoseconds",
			[]any{"t", time.Date(2026, 11, 30, 9, 5, 7, 12, time.UTC)},
			[]attribute.KeyValue{attribute.String("t", "2026-11-30T09:05:07.000000012Z")},
		},
		{"error as its text", []any{"e", errors.New("boom")}, []attribute.KeyValue{attribute.String("e", "boom")}},
		{
			"string slice",
			[]any{"ss", []string{"a", "b"}},
			[]attribute.KeyValue{attribute.StringSlice("ss", []string{"a", "b"})},
		},
		{"slog attr", []any{slog.Int("n", 1)}, []attribute.KeyValue{attribute.Int64("n", 1)}},
		{
			"group flattened to dotted keys",
			[]any{slog.Group("order", "id", 7, "total", 1.5)},
			[]attribute.KeyValue{attribute.Int64("order.id", 7), attribute.Float64("order.total", 1.5)},
		},
		{"log valuer resolved", []any{"v", valuer{}}, []attribute.KeyValue{attribute.String("v", "resolved")}},
		{"anything else by Sprint", []any{"x", struct{ A int }{1}}, []attribute.KeyValue{attribute.String("x", "{1}")}},
		{"value without a key", []any{42}, []attribute.KeyValue{attribute.Int64("!BADKEY", 42)}},
		{"key without a value", []any{"lonely"}, []attribute.KeyValue{attribute.String("!BADKEY", "lonely")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tracer, rec := newRecordedTracer("orders")

			_, span := tracer.Start(context.Background(), "a", tt.giveArgs...)
			span.End()

			if got := onlyEnded(t, rec).Attributes(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Attributes = %v, want %v", got, tt.want)
			}
		})
	}
}
