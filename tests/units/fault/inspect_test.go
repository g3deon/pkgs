package fault_test

import (
	"errors"
	"fmt"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

func TestIs(t *testing.T) {
	tests := []struct {
		name     string
		giveErr  error
		giveCode fault.Code
		want     bool
	}{
		{"same code", fault.New(errOrderNotFound), errOrderNotFound, true},
		{"its kind", fault.New(errOrderNotFound), fault.NotFound, true},
		{"another code", fault.New(errOrderNotFound), errInvalidOrder, false},
		{"another kind", fault.New(errOrderNotFound), fault.InvalidArgument, false},
		{"inner fault in the chain", fault.Wrap(fault.New(errOrderNotFound), errPublish), errOrderNotFound, true},
		{"plain error", errors.New("plain"), fault.Internal, false},
		{"nil", nil, fault.Internal, false},
		{"zero code", fault.New(errOrderNotFound), fault.Code{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.Is(tt.giveErr, tt.giveCode); got != tt.want {
				t.Errorf("Is() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIs_InsideJoin_Matches(t *testing.T) {
	err := errors.Join(errors.New("a"), fault.New(errOrderNotFound))

	if !fault.Is(err, errOrderNotFound) {
		t.Errorf("Is(join, %v) = false, want true", errOrderNotFound)
	}
}

func TestCodeOf(t *testing.T) {
	tests := []struct {
		name    string
		giveErr error
		want    fault.Code
	}{
		{"outermost fault wins", fault.Wrap(fault.New(errOrderNotFound), errPublish), errPublish},
		{"fault under a plain wrap", fmt.Errorf("ctx: %w", fault.New(errOrderNotFound)), errOrderNotFound},
		{"plain error", errors.New("plain"), fault.Internal},
		{"nil", nil, fault.Code{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.CodeOf(tt.giveErr); got != tt.want {
				t.Errorf("CodeOf() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExpected(t *testing.T) {
	tests := []struct {
		name    string
		giveErr error
		want    bool
	}{
		{"caller's fault", fault.New(errOrderNotFound), true},
		{"system's fault", fault.New(errPublish), false},
		{"plain error", errors.New("x"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.Expected(tt.giveErr); got != tt.want {
				t.Errorf("Expected() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFieldsOf_WrappedFields_Found(t *testing.T) {
	err := fault.Wrap(fault.Fields{"items": "At least one item"}, errInvalidOrder)

	if got := fault.FieldsOf(err)["items"]; got != "At least one item" {
		t.Errorf("FieldsOf()[items] = %q, want %q", got, "At least one item")
	}
	if !fault.Is(err, errInvalidOrder) {
		t.Errorf("Is(err, %v) = false, want true", errInvalidOrder)
	}
}

func TestFieldsOf_UnderPlainWrap_Found(t *testing.T) {
	err := fmt.Errorf("x: %w", fault.Wrap(fault.Fields{"a": "b"}, errInvalidOrder))

	if got := fault.FieldsOf(err)["a"]; got != "b" {
		t.Errorf("FieldsOf()[a] = %q, want %q", got, "b")
	}
}

func TestFieldsOf_InsideJoin_Found(t *testing.T) {
	err := errors.Join(errors.New("a"), fault.Fields{"a": "b"})

	if got := fault.FieldsOf(err)["a"]; got != "b" {
		t.Errorf("FieldsOf()[a] = %q, want %q", got, "b")
	}
}

func TestFieldsOf_NoFields_Nil(t *testing.T) {
	if got := fault.FieldsOf(fault.New(errOrderNotFound)); got != nil {
		t.Errorf("FieldsOf(fault without fields) = %v, want nil", got)
	}
	if got := fault.FieldsOf(nil); got != nil {
		t.Errorf("FieldsOf(nil) = %v, want nil", got)
	}
}

func TestMetadataOf_OutermostOnly(t *testing.T) {
	inner := fault.New(errOrderNotFound, fault.Metadata{"a": "1"})
	outer := fault.Wrap(inner, errPublish)

	if got := fault.MetadataOf(outer); got != nil {
		t.Errorf("MetadataOf(outer) = %v, want nil: the outermost fault has none", got)
	}
	if got := fault.MetadataOf(inner)["a"]; got != "1" {
		t.Errorf("MetadataOf(inner)[a] = %q, want %q", got, "1")
	}
}

// A Fields is a map, so sharing it would let the caller change a fault after it is made, or a
// handler change what the next reader of the same fault sees.
func TestFields_MutatedByCaller_FaultUnchanged(t *testing.T) {
	f := fault.Fields{"a": "1"}
	err := fault.Wrap(f, errInvalidOrder)

	f["a"] = "2"
	if got := fault.FieldsOf(err)["a"]; got != "1" {
		t.Errorf("FieldsOf()[a] = %q after the caller changed its map, want %q", got, "1")
	}

	got := fault.FieldsOf(err)
	got["a"] = "3"
	if got := fault.FieldsOf(err)["a"]; got != "1" {
		t.Errorf("FieldsOf()[a] = %q after the reader changed its copy, want %q", got, "1")
	}
}
