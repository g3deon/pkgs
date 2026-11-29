package fault_test

import (
	"errors"
	"log/slog"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// Codes shared by this file and inspect_test.go; module 300 belongs to these tests.
var (
	errOrderNotFound = fault.Define(30001, fault.NotFound, "Order not found")
	errInvalidOrder  = fault.Define(30002, fault.InvalidArgument, "The order is invalid")
	errPublish       = fault.Define(30003, fault.Internal, "Cannot publish an order event")
)

func TestNew_Error_NumberMessageAndPairs(t *testing.T) {
	err := fault.New(errOrderNotFound, "orderID", 42)

	want := "30001 Order not found orderID=42"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestWrap_Error_EndsWithCause(t *testing.T) {
	cause := errors.New("dial tcp: refused")
	err := fault.Wrap(cause, errPublish, "op", "BrokerPublisher.Publish")

	want := "30003 Cannot publish an order event op=BrokerPublisher.Publish: dial tcp: refused"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got := errors.Unwrap(err); got != cause {
		t.Errorf("Unwrap() = %v, want the plain error %v", got, cause)
	}
}

func TestWrap_Nil_ReturnsNil(t *testing.T) {
	if err := fault.Wrap(nil, errPublish, "op", "x"); err != nil {
		t.Errorf("Wrap(nil) = %v, want nil", err)
	}
}

func TestNew_BadPairs_KeptUnderBadKey(t *testing.T) {
	tests := []struct {
		name     string
		giveArgs []any
		want     string
	}{
		{"key without value", []any{"orderID"}, "30001 Order not found !BADKEY=orderID"},
		{"keys that are not strings", []any{7, "x"}, "30001 Order not found !BADKEY=7 !BADKEY=x"},
		{"good pair then lone key", []any{"a", 1, "b"}, "30001 Order not found a=1 !BADKEY=b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.New(errOrderNotFound, tt.giveArgs...).Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNew_ZeroCode_TakenAsInternal(t *testing.T) {
	if got := fault.CodeOf(fault.New(fault.Code{})); got != fault.Internal {
		t.Errorf("CodeOf(New(zero)) = %v, want %v", got, fault.Internal)
	}
	if got := fault.CodeOf(fault.Wrap(errors.New("x"), fault.Code{})); got != fault.Internal {
		t.Errorf("CodeOf(Wrap(x, zero)) = %v, want %v", got, fault.Internal)
	}
}

func TestNew_Metadata_NotAPairAndNotInText(t *testing.T) {
	err := fault.New(errOrderNotFound, "orderID", 1, fault.Metadata{"retryAfter": "30"})

	want := "30001 Order not found orderID=1"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got := fault.MetadataOf(err)["retryAfter"]; got != "30" {
		t.Errorf("MetadataOf()[retryAfter] = %q, want %q", got, "30")
	}
}

func TestNew_MetadataAfterLoneKey_StillMetadata(t *testing.T) {
	err := fault.New(errOrderNotFound, "orderID", fault.Metadata{"a": "1"})

	want := "30001 Order not found !BADKEY=orderID"
	if got := err.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got := fault.MetadataOf(err)["a"]; got != "1" {
		t.Errorf("MetadataOf()[a] = %q, want %q", got, "1")
	}
}

func TestNew_SeveralMetadata_MergedLaterWins(t *testing.T) {
	err := fault.New(errOrderNotFound, fault.Metadata{"a": "1", "b": "1"}, fault.Metadata{"b": "2"})

	got := fault.MetadataOf(err)
	if len(got) != 2 || got["a"] != "1" || got["b"] != "2" {
		t.Errorf("MetadataOf() = %v, want map[a:1 b:2]", got)
	}
}

func TestMetadata_MutatedByCaller_FaultUnchanged(t *testing.T) {
	m := fault.Metadata{"a": "1"}
	err := fault.New(errOrderNotFound, m)

	m["a"] = "2"
	if got := fault.MetadataOf(err)["a"]; got != "1" {
		t.Errorf("after the caller changed its map, MetadataOf()[a] = %q, want %q", got, "1")
	}

	got := fault.MetadataOf(err)
	got["a"] = "3"
	if again := fault.MetadataOf(err)["a"]; again != "1" {
		t.Errorf("after the reader changed its copy, MetadataOf()[a] = %q, want %q", again, "1")
	}
}

func TestFields_Error_SortedPairs(t *testing.T) {
	f := fault.Fields{"name": "Required", "items": "At least one item"}

	want := "items: At least one item; name: Required"
	if got := f.Error(); got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestWrap_EmptyFields_ReturnsNil(t *testing.T) {
	tests := []struct {
		name    string
		giveErr error
	}{
		{"empty map", fault.Fields{}},
		{"nil map in an error interface", fault.Fields(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := fault.Wrap(tt.giveErr, errInvalidOrder); err != nil {
				t.Errorf("Wrap(%s) = %v, want nil", tt.name, err)
			}
		})
	}
}

func TestNew_ReservedKeys_KeptUnderBangKey(t *testing.T) {
	tests := []struct {
		name     string
		giveArgs []any
		want     string
	}{
		{"code", []any{"code", "ABC123"}, "30001 Order not found !code=ABC123"},
		{"message", []any{"message", "hi"}, "30001 Order not found !message=hi"},
		{"metadata", []any{"metadata", "m"}, "30001 Order not found !metadata=m"},
		{"cause", []any{"cause", "c"}, "30001 Order not found !cause=c"},
		{"an Attr with a reserved key", []any{slog.String("code", "X")}, "30001 Order not found !code=X"},
		{"a key that only contains one", []any{"codes", 1}, "30001 Order not found codes=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.New(errOrderNotFound, tt.giveArgs...).Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNew_SlogAttr_UnpackedAsPair(t *testing.T) {
	tests := []struct {
		name     string
		giveArgs []any
		want     string
	}{
		{"int", []any{slog.Int("orderID", 42)}, "30001 Order not found orderID=42"},
		{"string", []any{slog.String("op", "Save")}, "30001 Order not found op=Save"},
		{"mixed with pairs", []any{"a", 1, slog.Int("b", 2), "c", 3}, "30001 Order not found a=1 b=2 c=3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.New(errOrderNotFound, tt.giveArgs...).Error(); got != tt.want {
				t.Errorf("Error() = %q, want %q", got, tt.want)
			}
		})
	}
}
