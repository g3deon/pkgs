package jcs_test

import (
	"errors"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Security review I-1, round 3. json v2 (Go 1.27's encoding/json in v1 mode) drops an UNEXPORTED embedded
// struct that carries a tag name when its type has any marshal or unmarshal method (or IsZero with
// "omitzero"), where v1 keeps it as a field of that name; an unexported embedded pointer to a struct
// cannot be allocated by encoding/json at all (v1 and v2 panic in reflect when the member is read, or
// refuse). Decode refuses, at the type level (ErrInvalidCall, argument=v), an unexported embedded field
// with a tag name ("Unexported embed tag") and an unexported embedded pointer to a struct ("Unexported
// embed pointer"), whatever the document says, and turns a panic raised while decoding into
// ErrInvalidCall "Decoder panic". The types are declared here: reflect.StructOf cannot build an unexported
// embedded field or a method. These tests are run on Go 1.27 with and without GOEXPERIMENT=nojsonv2 (Go
// 1.26 is assumed to read as nojsonv2 does).

const (
	unexportedEmbedTag     = "Unexported embed tag"
	unexportedEmbedPointer = "Unexported embed pointer"
	decoderPanic           = "Decoder panic"
)

// Other is what the member "in" would fill if the embedded field were dropped: an exported field named In.
type Other struct{ X int64 }

type (
	// Each of these has a method json v2 reads as "has marshalers", on the type or promoted into it.
	ueMarshalJSON struct{ X int64 }
	ueMarshalPtr  struct{ X int64 }
	ueMarshalText struct{ X int64 }
	ueZero        struct{ X int64 }
	ueBase        struct{ X int64 }
	uePromoted    struct{ ueBase }
	uePlain       struct{ X int64 }
	uePtr         struct{ X int64 }
	ueString      string
	ueNonStruct   string
	ueNonStructP  int64
	ueMap         map[string]any
)

func (ueMarshalJSON) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }
func (*ueMarshalPtr) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }
func (ueMarshalText) MarshalText() ([]byte, error) { return []byte(`x`), nil }
func (ueZero) IsZero() bool                        { return false }
func (ueBase) MarshalJSON() ([]byte, error)        { return []byte(`{}`), nil }
func (ueString) MarshalText() ([]byte, error)      { return []byte(`x`), nil }

type (
	// A pointer to itself, embedded: the walk must terminate and refuse, and the decoder never reaches it.
	ueSelf       struct{ *ueSelf }
	ueSelfTagged struct {
		*ueSelfTagged `json:"s"`
		Y             int64 `json:"y"`
	}
	ueSelfBare struct {
		*ueSelfBare
		Y int64 `json:"y"`
	}
)

func TestDecodeEmbeds_UnexportedEmbedWithATagNameIsRefused(t *testing.T) {
	t.Parallel()
	const doc = `{"in":{"X":7}}`
	cases := []struct {
		name   string
		target any
	}{
		{"marshal method, In struct", &struct {
			ueMarshalJSON `json:"in"`
			In            Other
		}{}},
		{"marshal method, In any", &struct {
			ueMarshalJSON `json:"in"`
			In            any
		}{}},
		{"marshal method alone", &struct {
			ueMarshalJSON `json:"in"`
		}{}},
		{"marshal text, IN map", &struct {
			ueMarshalText `json:"in"`
			IN            map[string]int64
		}{}},
		{"IsZero and omitzero", &struct {
			ueZero `json:"in,omitzero"`
			In     Other
		}{}},
		{"pointer receiver method", &struct {
			ueMarshalPtr `json:"in"`
			In           Other
		}{}},
		{"method promoted into the unexported type", &struct {
			uePromoted `json:"in"`
			In         Other
		}{}},
		{"no method at all", &struct {
			uePlain `json:"in"`
			In      Other
		}{}},
		{"the tag has options as well", &struct {
			uePlain `json:"in,omitempty"`
			In      Other
		}{}},
		{"the tag name is not the Go name", &struct {
			uePlain `json:"other"`
		}{}},
		{"the tag name is a dash", &struct {
			uePlain `json:"-,"`
		}{}},
		{"an unexported string", &struct {
			ueString `json:"in"`
			In       string
		}{}},
		{"an unexported map", &struct {
			ueMap `json:"in"`
		}{}},
		{"an unexported pointer to a struct", &struct {
			*uePtr `json:"in"`
		}{}},
		{"an unexported pointer to a struct with a method", &struct {
			*ueMarshalJSON `json:"in"`
			In             Other
		}{}},
		{"a pointer to itself", &ueSelfTagged{}},
		{"inside a slice", &[]struct {
			uePlain `json:"in"`
		}{}},
		{"inside a map", &map[string]struct {
			uePlain `json:"in"`
		}{}},
		{"inside a pointer field", &struct {
			P *struct {
				uePlain `json:"in"`
			} `json:"p"`
		}{}},
		{"inside an embedded exported struct", &struct {
			Wrapper
		}{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, doc, c.target, unexportedEmbedTag)
			// The target is the caller's bug, whatever the document says.
			wantTypeRefused(t, `{}`, c.target, unexportedEmbedTag)
		})
	}
}

// Wrapper is exported, so it is promoted into the outer struct and its unexported embed is reached.
type Wrapper struct {
	uePlain `json:"in"`
}

func TestDecodeEmbeds_UnexportedEmbeddedPointerToAStructIsRefused(t *testing.T) {
	t.Parallel()
	// With no tag the pointer cannot be allocated by encoding/json (reflect cannot set an unexported
	// field): a promoted member panics or is refused, depending on the toolchain.
	cases := []struct {
		name   string
		doc    string
		target any
	}{
		{"plain", `{"X":7}`, &struct {
			*uePtr
		}{}},
		{"with a marshal method", `{"X":7}`, &struct {
			*ueMarshalJSON
		}{}},
		{"with other fields", `{"X":7,"Y":1}`, &struct {
			*uePtr
			Y int64
		}{}},
		{"options only", `{"X":7}`, &struct {
			*uePtr `json:",omitempty"`
		}{}},
		{"a pointer to itself", `{"y":1}`, &ueSelfBare{}},
		{"the same, no field named", `{}`, &ueSelf{}},
		{"inside a slice", `[]`, &[]struct{ *uePtr }{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, c.doc, c.target, unexportedEmbedPointer)
		})
	}
}

func TestDecodeEmbeds_UnexportedEmbedsEncodingJSONReadsTheSameWayAreAccepted(t *testing.T) {
	t.Parallel()
	// Untagged, a value embed promotes its exported fields on both readings.
	var a struct {
		uePlain
		Y int64 `json:"y"`
	}
	if err := jcs.Decode([]byte(`{"X":7,"y":1}`), maxBytes, &a); err != nil || a.X != 7 || a.Y != 1 {
		t.Fatalf("untagged value embed: %v, %+v", err, a)
	}
	// Options without a name are no name.
	var b struct {
		uePlain `json:",omitempty"`
	}
	if err := jcs.Decode([]byte(`{"X":7}`), maxBytes, &b); err != nil || b.X != 7 {
		t.Fatalf("options only: %v, %+v", err, b)
	}
	// "-" ignores the field, pointer or not: both readings leave it out.
	var c struct {
		*uePtr `json:"-"`
		Y      int64 `json:"y"`
	}
	if err := jcs.Decode([]byte(`{"y":1}`), maxBytes, &c); err != nil || c.Y != 1 || c.uePtr != nil {
		t.Fatalf("pointer tagged -: %v, %+v", err, c)
	}
	wantRefused(t, jcs.Decode([]byte(`{"X":1}`), maxBytes, &c), notDecodable, `{"X":1}`)
	var d struct {
		uePlain `json:"-"`
		Y       int64 `json:"y"`
	}
	if err := jcs.Decode([]byte(`{"y":1}`), maxBytes, &d); err != nil || d.Y != 1 {
		t.Fatalf("value tagged -: %v, %+v", err, d)
	}
	// An exported embedded struct with a tag name is a field of that name, and an exported embedded
	// pointer is allocated.
	var e struct {
		Wrapped `json:"w"`
	}
	if err := jcs.Decode([]byte(`{"w":{"X":7}}`), maxBytes, &e); err != nil || e.X != 7 {
		t.Fatalf("exported tagged embed: %v, %+v", err, e)
	}
	var f struct {
		*Wrapped
	}
	if err := jcs.Decode([]byte(`{"X":7}`), maxBytes, &f); err != nil || f.Wrapped == nil || f.X != 7 {
		t.Fatalf("exported embedded pointer: %v, %+v", err, f)
	}
}

// Wrapped is exported and has a marshal method: as an embedded field with a tag it is a field.
type Wrapped struct{ X int64 }

func (Wrapped) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

// panicDecoder panics from the decoder encoding/json calls: nothing recovers it in encoding/json.
type panicDecoder struct{}

func (*panicDecoder) UnmarshalJSON([]byte) error { panic("secret panic text") }

type panicText struct{}

func (*panicText) UnmarshalText([]byte) error { panic("secret panic text") }

func TestDecodeEmbeds_APanicWhileDecodingIsACallBug(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		doc    string
		target any
	}{
		{"UnmarshalJSON", `{"p":{}}`, &struct {
			P panicDecoder `json:"p"`
		}{}},
		{"UnmarshalText", `{"p":"x"}`, &struct {
			P panicText `json:"p"`
		}{}},
		{"the target itself", `{}`, &panicDecoder{}},
		{"inside a slice", `[1]`, &[]panicDecoder{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := decodeNoPanic(t, []byte(c.doc), c.target)
			wantTargetFault(t, err, decoderPanic)
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error = %q, want one that does not quote the panic", err)
			}
		})
	}
	// The target is not written when the decoder panics.
	var v struct {
		N int64
		P panicDecoder
	}
	v.N = 5
	if err := decodeNoPanic(t, []byte(`{"N":1,"P":{}}`), &v); err == nil || v.N != 5 {
		t.Errorf("error = %v, N = %d, want a refusal that leaves N at 5", err, v.N)
	}
}

// decodeNoPanic is Decode, with a panic that escapes it reported as a failure of the test, not a crash.
func decodeNoPanic(t *testing.T, doc []byte, v any) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("Decode panicked: %v", r)
			err = errors.New("panic")
		}
	}()
	return jcs.Decode(doc, maxBytes, v)
}

// Mutation checks: each test below fails if the check it names is weakened.

// Embedded is exported: a tag on it is read like a tag on any other field.
type Embedded struct{ X int64 }

// ExtraMap is an exported named map: with ",embed" json v2 makes it a catch-all that DisallowUnknownFields
// does not stop.
type ExtraMap map[string]any

func TestDecodeEmbeds_TagsOnEmbeddedFieldsAreChecked(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		reason string
		target any
	}{
		{"exported embedded struct, invalid tag name", tagName, &struct {
			Embedded `json:"in\"valid"`
		}{}},
		{"exported embedded struct, invalid name with a symbol", tagName, &struct {
			Embedded `json:"x€"`
		}{}},
		{"exported embedded struct, a bad option", tagOption, &struct {
			Embedded `json:",inline"`
		}{}},
		{"exported embedded named map, embed", tagOption, &struct {
			ExtraMap `json:",embed"`
			A        int64 `json:"a"`
		}{}},
		{"exported embedded named map, named embed", tagOption, &struct {
			ExtraMap `json:"extra,embed"`
		}{}},
		{"unexported embedded struct, embed", tagOption, &struct {
			uePlain `json:",embed"`
		}{}},
		{"unexported embedded struct, unknown option", tagOption, &struct {
			uePlain `json:",bogus"`
		}{}},
		{"unexported embedded named map, embed", tagOption, &struct {
			ueMap `json:",embed"`
			A     int64 `json:"a"`
		}{}},
		{"unexported embedded struct, string", "String option target", &struct {
			uePlain `json:",string"`
		}{}},
		{"exported embedded struct, string", "String option target", &struct {
			Embedded `json:",string"`
		}{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, `{"a":1}`, c.target, c.reason)
		})
	}
}

// streamString has Go 1.27's streaming method on a type that is not a struct.
type (
	streamString    string
	streamStringPtr string
	streamInt       int64
	streamSlice     []int64
)

func (streamString) UnmarshalJSONFrom(any) error     { return nil }
func (*streamStringPtr) UnmarshalJSONFrom(any) error { return nil }
func (*streamInt) UnmarshalJSONFrom(any) error       { return nil }
func (streamSlice) UnmarshalJSONFrom(any) error      { return nil }

func TestDecodeEmbeds_StreamingDecoderOnATypeThatIsNotAStructIsRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		doc    string
		target any
	}{
		{"string, value receiver, field", `{"c":"x"}`, &struct {
			C streamString `json:"c"`
		}{}},
		{"string, pointer receiver, field", `{"c":"x"}`, &struct {
			C streamStringPtr `json:"c"`
		}{}},
		{"string, value receiver, the target", `"x"`, new(streamString)},
		{"string, pointer receiver, the target", `"x"`, new(streamStringPtr)},
		{"int, pointer receiver, field", `{"c":1}`, &struct {
			C streamInt `json:"c"`
		}{}},
		{"slice, value receiver, field", `{"c":[1]}`, &struct {
			C streamSlice `json:"c"`
		}{}},
		{"string, in a slice", `["x"]`, &[]streamStringPtr{}},
		{"string, behind a pointer", `{"c":"x"}`, &struct {
			C *streamString `json:"c"`
		}{}},
		{"string, in a map", `{"a":"x"}`, &map[string]streamString{}},
		{"string, embedded", `{"c":1}`, &struct {
			streamString
			C int64 `json:"c"`
		}{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, c.doc, c.target, streamingDecoder)
		})
	}
}

func TestDecodeEmbeds_ArrayFieldTaggedDashIsNotLookedInto(t *testing.T) {
	t.Parallel()
	// encoding/json never fills a field tagged "-", so an array there is no hazard.
	var v struct {
		Skip [4]byte `json:"-"`
		Hash [2]byte `json:"-"`
		N    int64   `json:"n"`
		priv [3]byte
	}
	_ = v.priv
	if err := jcs.Decode([]byte(`{"n":3}`), maxBytes, &v); err != nil || v.N != 3 {
		t.Fatalf("Decode = %v, %+v", err, v)
	}
	// The member is not a name: it is unknown.
	wantRefused(t, jcs.Decode([]byte(`{"Skip":"AAAA"}`), maxBytes, &v), notDecodable, "Skip")
	// An array that is read is still refused.
	var w struct {
		Skip [4]byte `json:"-"`
		Read [4]byte `json:"read"`
	}
	wantTypeRefused(t, `{}`, &w, "Array target")
}

func TestDecodeEmbeds_UnexportedEmbeddedNonStructIsNoName(t *testing.T) {
	t.Parallel()
	// encoding/json leaves an unexported embedded field that is not a struct out of the field set, so no
	// member is named after it: even its exact name is unknown, and a case variant is unknown, not a
	// variant of something.
	var v struct {
		ueNonStruct
		X int64
	}
	for _, doc := range []string{`{"ueNonStruct":"a"}`, `{"UeNonStruct":"a"}`, `{"UENONSTRUCT":"a"}`} {
		wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &v), notDecodable, doc)
	}
	var w struct {
		*ueNonStructP
		X int64
	}
	for _, doc := range []string{`{"ueNonStructP":1}`, `{"UeNonStructP":1}`} {
		wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &w), notDecodable, doc)
	}
	var m struct {
		ueMap
		X int64
	}
	wantRefused(t, jcs.Decode([]byte(`{"UEMAP":{}}`), maxBytes, &m), notDecodable, "UEMAP")
	if err := jcs.Decode([]byte(`{"X":1}`), maxBytes, &v); err != nil || v.X != 1 {
		t.Fatalf("Decode(X) = %v, %+v", err, v)
	}
}
