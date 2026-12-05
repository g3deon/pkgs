package currency_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// wantTypeErrorField is the Field Amount's type error has when the Amount is the member "outer" of a
// body: what UnmarshalJSON returns (member, relative to the Amount, "" for a value that is not an
// object), with the outer path in front when the decoder adds it (see outerDecoderPrefixes).
func wantTypeErrorField(outer, member string) string {
	switch {
	case !outerDecoderPrefixes:
		return member
	case member == "":
		return outer
	}
	return outer + "." + member
}

// probeOuter is a type whose UnmarshalJSON returns a type error with the Field "inner", as Amount's does.
type probeOuter struct {
	Member probeInner `json:"outer"`
}

type probeInner struct{}

func (*probeInner) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[string](), Field: "inner"}
}

// The constant outerDecoderPrefixes is what the toolchain in use does, so the expectations of Amount's
// tests are the right ones for it, and a toolchain that changes it fails here and not in Amount's.
func TestOuterDecoderPrefixesAsTheBuildSettingSays(t *testing.T) {
	t.Parallel()
	var got probeOuter
	err := json.Unmarshal([]byte(`{"outer":"x"}`), &got)
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		t.Fatalf("Unmarshal error = %v, want a *json.UnmarshalTypeError", err)
	}
	if typeErr.Type == nil {
		t.Fatalf("Type = nil, want the type the probe's method names: Error() would panic on it (%+v)", typeErr)
	}
	if text := typeErr.Error(); text == "" {
		t.Error("Error() = \"\", want a text")
	}
	if want := wantTypeErrorField("outer", "inner"); typeErr.Field != want {
		t.Errorf("Field = %q, want %q (outerDecoderPrefixes = %v)", typeErr.Field, want, outerDecoderPrefixes)
	}
}
