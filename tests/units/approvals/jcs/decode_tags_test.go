package jcs_test

import (
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Security review I-1, round 2. On Go 1.27 encoding/json runs on json v2 in v1 mode: it ignores a
// struct-tag error, parses tag names by v2's rules and honours v2's options (",embed"), so a struct that
// Go 1.26 reads one way is read another way there. Decode computes the field set the v1 way, so it
// refuses, at the type level (ErrInvalidCall, argument=v), every tag the two readings could part over:
// a name that is not a valid v1 tag name ("Tag name"), an option other than omitempty and omitzero
// ("Tag option"; "string" keeps "String option target"), and a type with a UnmarshalJSONFrom method
// ("Streaming decoder"). Round 3 found that these refusals alone did not make the field sets coincide for
// every accepted type (see decode_embeds_test.go); what the tests assert is what is written here, no more.
// These tests pass on Go 1.27 with and without GOEXPERIMENT=nojsonv2.

const (
	tagName          = "Tag name"
	tagOption        = "Tag option"
	streamingDecoder = "Streaming decoder"
)

// wantTypeRefused checks that Decode refuses the target type before it reads the document: ErrInvalidCall
// with argument=v and the reason, whatever the document says, and leaves the target untouched.
func wantTypeRefused(t *testing.T, doc string, v any, reason string) {
	t.Helper()
	wantTargetFault(t, decodeNoPanic(t, []byte(u(doc)), v), reason)
}

func TestDecodeTags_InvalidTagNameIsRefusedAtTheTypeLevel(t *testing.T) {
	t.Parallel()
	// encoding/json v1 ignores an invalid tag name and uses the Go name (Badly); v2 reads the name up to
	// the first quote or comma ("in"), so the first field was filled from "Badly" on one toolchain and
	// "Other" ("badly" folded) on the other.
	var bad struct {
		Badly string `json:"in\"valid"`
		Other string `json:"badly"`
	}
	wantTypeRefused(t, `{"Badly":"x"}`, &bad, tagName)
	// Any document does: the target is the caller's bug, not the document's.
	wantTypeRefused(t, `{}`, &bad, tagName)
	wantTypeRefused(t, `[1]`, &bad, tagName)
}

func TestDecodeTags_NamesV1RejectsAndV2ReadsAreRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		doc    string
		target any
	}{
		{"currency symbol", `{"A":5}`, &struct {
			A int64 `json:"x€"`
			X int64 `json:"a"`
		}{}},
		{"combining mark", `{"A":5}`, &struct {
			A int64 `json:"é"`
			E int64 `json:"a"`
		}{}},
		{"tab", `{"A":5}`, &struct {
			A int64 `json:"x\ty"`
			X int64 `json:"a"`
		}{}},
		{"single quote", `{"A":5}`, &struct {
			A int64 `json:"'x'"`
		}{}},
		{"backslash", `{"A":5}`, &struct {
			A int64 `json:"a\\b"`
		}{}},
		{"comma-less quote", `{"A":5}`, &struct {
			A int64 `json:"a\"b,omitempty"`
		}{}},
		{"backtick", `{"A":5}`, &struct {
			A int64 "json:\"a`b\""
		}{}},
		{"embedded struct with an invalid name", `{"E":{}}`, &struct {
			E struct{} `json:"in\"valid"`
		}{}},
		{"inside a slice", `{"s":[]}`, &struct {
			S []struct {
				A int64 `json:"x€"`
			} `json:"s"`
		}{}},
		{"inside a map", `{"m":{}}`, &struct {
			M map[string]struct {
				A int64 `json:"x€"`
			} `json:"m"`
		}{}},
		{"inside a pointer", `{"p":null}`, &struct {
			P *struct {
				A int64 `json:"x€"`
			} `json:"p"`
		}{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, c.doc, c.target, tagName)
		})
	}
}

type promotedTag struct {
	Inner int64 `json:"x€"`
}

func TestDecodeTags_InvalidNameInAnEmbeddedTypeIsRefused(t *testing.T) {
	t.Parallel()
	type outer struct {
		promotedTag
		Y int64 `json:"y"`
	}
	wantTypeRefused(t, `{"Inner":1}`, &outer{}, tagName)
}

func TestDecodeTags_ValidNamesAreAccepted(t *testing.T) {
	t.Parallel()
	// The v1 rule: letters, digits and "!#$%&()*+-./:;<=>?@[]^_{|}~ ". "-" as a name is written "-,".
	var v struct {
		A int64 `json:"Tag Name!"`
		B int64 `json:"a.b:c;d"`
		C int64 `json:"é1"`
		D int64 `json:"-,"`
		E int64 `json:"-"`
		F int64 `json:"f,"` // a trailing comma is no option
		G int64 `json:",omitempty"`
		H int64 `json:"h,omitempty,omitzero"`
	}
	doc := `{"Tag Name!":1,"a.b:c;d":2,"é1":3,"-":4,"f":6,"G":7,"h":8}`
	if err := jcs.Decode([]byte(doc), maxBytes, &v); err != nil {
		t.Fatalf("Decode error = %v", err)
	}
	if v.A != 1 || v.B != 2 || v.C != 3 || v.D != 4 || v.E != 0 || v.F != 6 || v.G != 7 || v.H != 8 {
		t.Errorf("v = %+v", v)
	}
	// "-" with no comma ignores the field: it is an unknown member.
	wantRefused(t, jcs.Decode([]byte(`{"E":1}`), maxBytes, &v), notDecodable, "E")
}

func TestDecodeTags_OptionsOmitemptyAndOmitzeroAreAccepted(t *testing.T) {
	t.Parallel()
	var v struct {
		A int64  `json:"a,omitempty"`
		B int64  `json:"b,omitzero"`
		C string `json:"c,omitempty,omitzero"`
		D string `json:",omitzero"`
		E string `json:"e,omitzero,omitempty"`
	}
	doc := `{"a":1,"b":2,"c":"x","D":"y","e":"z"}`
	if err := jcs.Decode([]byte(doc), maxBytes, &v); err != nil {
		t.Fatalf("Decode error = %v", err)
	}
	if v.A != 1 || v.B != 2 || v.C != "x" || v.D != "y" || v.E != "z" {
		t.Errorf("v = %+v", v)
	}
}

func TestDecodeTags_OtherOptionsAreRefused(t *testing.T) {
	t.Parallel()
	cases := []struct {
		tag    string
		target any
	}{
		{"embed", &struct {
			A int64 `json:"a,embed"`
		}{}},
		{"embed with no name", &struct {
			A struct{ X int64 } `json:",embed"`
		}{}},
		{"inline", &struct {
			A int64 `json:"a,inline"`
		}{}},
		{"unknown", &struct {
			A int64 `json:"a,unknown"`
		}{}},
		{"case:ignore", &struct {
			A int64 `json:"a,case:ignore"`
		}{}},
		{"case:strict", &struct {
			A int64 `json:"a,case:strict"`
		}{}},
		{"format:x", &struct {
			A int64 `json:"a,format:x"`
		}{}},
		{"after a good one", &struct {
			A int64 `json:"a,omitempty,embed"`
		}{}},
		{"empty option", &struct {
			A int64 `json:"a,,omitempty"`
		}{}},
		{"mixed case", &struct {
			A int64 `json:"a,omitEmpty"`
		}{}},
		{"omit_zero", &struct {
			A int64 `json:"a,omit_zero"`
		}{}},
		{"a quoted option", &struct {
			A int64 `json:"a,'omitempty'"`
		}{}},
	}
	for _, c := range cases {
		t.Run(c.tag, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, `{"a":1}`, c.target, tagOption)
		})
	}
}

func TestDecodeTags_StringOptionKeepsItsOwnReason(t *testing.T) {
	t.Parallel()
	var v struct {
		A int64 `json:"a,string"`
	}
	wantTypeRefused(t, `{"a":"1"}`, &v, "String option target")
	var w struct {
		A int64 `json:"a,omitempty,string"`
	}
	wantTypeRefused(t, `{"a":"1"}`, &w, "String option target")
}

func TestDecodeTags_EmbedOptionIsRefused(t *testing.T) {
	t.Parallel()
	// v2 reads ",embed" as the struct's fields promoted: {"Inner":5} (v1: the field Inner, filled with
	// 5 if it were a number) went into Inner.X on Go 1.27.
	var v struct {
		Inner struct {
			X int64 `json:"inner"`
		} `json:",embed"`
	}
	wantTypeRefused(t, `{"Inner":5}`, &v, tagOption)
	// On a map it makes a catch-all that bypassed DisallowUnknownFields.
	var m struct {
		A     int64          `json:"a"`
		Extra map[string]any `json:",embed"`
	}
	wantTypeRefused(t, `{"a":1,"anything":2}`, &m, tagOption)
	var named struct {
		A     int64          `json:"a"`
		Extra map[string]any `json:"extra,embed"`
	}
	wantTypeRefused(t, `{"a":1,"anything":2}`, &named, tagOption)
}

// fromDec has Go 1.27's streaming method. Go 1.26 never calls it and decodes the type as a plain struct;
// Go 1.27 calls it, whatever the document says, so the two toolchains read one document two ways.
type fromDec struct{ V int64 }

func (*fromDec) UnmarshalJSONFrom(any) error { return nil }

type fromDecValue struct{ V int64 }

// fromKey is a string type with the method, used as a map key.
type fromKey string

func (fromKey) UnmarshalJSONFrom(any) error { return nil }

func (fromDecValue) UnmarshalJSONFrom(any) error { return nil }

func TestDecodeTags_StreamingDecoderIsRefusedEverywhere(t *testing.T) {
	t.Parallel()
	type embedded struct {
		fromDec
		AmountMinor int64 `json:"amountMinor"`
	}
	type embeddedPtr struct {
		*fromDec
		AmountMinor int64 `json:"amountMinor"`
	}
	type embeddedValue struct {
		fromDecValue
		AmountMinor int64 `json:"amountMinor"`
	}
	cases := []struct {
		name   string
		doc    string
		target any
	}{
		{"embedded", `{"amountMinor":5}`, &embedded{}},
		{"embedded pointer", `{"amountMinor":5}`, &embeddedPtr{}},
		{"embedded value receiver", `{"amountMinor":5}`, &embeddedValue{}},
		{"plain field", `{"d":{}}`, &struct {
			D fromDec `json:"d"`
		}{}},
		{"plain field, value receiver", `{"d":{}}`, &struct {
			D fromDecValue `json:"d"`
		}{}},
		{"pointer field", `{"d":{}}`, &struct {
			D *fromDec `json:"d"`
		}{}},
		{"slice", `[]`, &[]fromDec{}},
		{"map value", `{}`, &map[string]fromDec{}},
		{"map key", `{}`, &map[fromKey]string{}},
		{"the target itself", `{}`, &fromDec{}},
		{"the target itself, value receiver", `{}`, &fromDecValue{}},
		{"a field the document does not name", `{}`, &struct {
			A int64      `json:"a"`
			D *[]fromDec `json:"d"`
		}{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantTypeRefused(t, c.doc, c.target, streamingDecoder)
		})
	}
}

// sharedC is reached through holderA and holderB: the same type under two embedded types at one level.
type sharedC struct {
	X int64
}

type holderA struct{ sharedC }

type holderB struct{ sharedC }

type itemT struct {
	Sku string `json:"sku"`
}

type otherT struct {
	Other string `json:"other"`
}

// At one depth a tagged field beats an untagged one of the same name. Which TYPE is walked for a member
// follows the winner: a case variant inside the winner's type is refused, and the loser's type does not
// matter. Both orders of embedding, so a decoder that takes the first one it finds is caught either way.
type (
	tagFirstA struct {
		F itemT `json:"F"` // tagged: wins
	}
	tagFirstB struct {
		F otherT // untagged: loses
	}
	tagFirst struct {
		tagFirstA
		tagFirstB
	}
	tagLastA struct {
		F otherT // untagged: loses
	}
	tagLastB struct {
		F itemT `json:"F"` // tagged: wins
	}
	tagLast struct {
		tagLastA
		tagLastB
	}
)

func TestDecodeTags_DominanceDecidesWhichTypeIsWalked(t *testing.T) {
	t.Parallel()
	// The winner's own names are accepted, and fill the winner.
	var first tagFirst
	if err := jcs.Decode([]byte(`{"F":{"sku":"a"}}`), maxBytes, &first); err != nil || first.tagFirstA.F.Sku != "a" {
		t.Fatalf("tagged first: %v, %+v", err, first)
	}
	var last tagLast
	if err := jcs.Decode([]byte(`{"F":{"sku":"a"}}`), maxBytes, &last); err != nil || last.tagLastB.F.Sku != "a" {
		t.Fatalf("tagged last: %v, %+v", err, last)
	}
	// A case variant inside the winner's type is refused as not exact (the loser has no "sku" at all).
	wantRefused(t, jcs.Decode([]byte(`{"F":{"SKU":"a"}}`), maxBytes, &tagFirst{}), notExact, "SKU first")
	wantRefused(t, jcs.Decode([]byte(`{"F":{"SKU":"a"}}`), maxBytes, &tagLast{}), notExact, "SKU last")
	// A name only the loser's type has is not the winner's: unknown, as encoding/json says.
	wantRefused(t, jcs.Decode([]byte(`{"F":{"other":"a"}}`), maxBytes, &tagFirst{}), notDecodable, "other first")
	wantRefused(t, jcs.Decode([]byte(`{"F":{"other":"a"}}`), maxBytes, &tagLast{}), notDecodable, "other last")
	// The member's own name is folded against the winner too.
	wantRefused(t, jcs.Decode([]byte(`{"f":{"sku":"a"}}`), maxBytes, &tagFirst{}), notExact, "f")
}

func TestDecodeTags_TheSameTypeEmbeddedTwiceAtOneLevelIsAmbiguous(t *testing.T) {
	t.Parallel()
	// holderA and holderB both embed sharedC: its X is reached twice at one level, so the name X is
	// dropped (encoding/json), and the field tagged "x" is the only one a member can fill.
	type twice struct {
		holderA
		holderB
		Y int64 `json:"x"`
	}
	wantRefused(t, jcs.Decode([]byte(`{"X":1}`), maxBytes, &twice{}), notExact, `{"X":1}`)
	var v twice
	if err := jcs.Decode([]byte(`{"x":1}`), maxBytes, &v); err != nil || v.Y != 1 || v.holderA.X != 0 || v.holderB.X != 0 {
		t.Fatalf("x: %v, %+v", err, v)
	}
	// Without the tagged field the name matches nothing at all.
	type bare struct {
		holderA
		holderB
	}
	wantRefused(t, jcs.Decode([]byte(`{"X":1}`), maxBytes, &bare{}), notDecodable, `{"X":1}`)
	// Reached once, it is a plain promoted name.
	type once struct {
		holderA
	}
	var o once
	if err := jcs.Decode([]byte(`{"X":1}`), maxBytes, &o); err != nil || o.X != 1 {
		t.Fatalf("once: %v, %+v", err, o)
	}
}

// R is exported: encoding/json cannot allocate an embedded pointer to an unexported struct type.
type R struct {
	*R
	X int64 `json:"x"`
}

func TestDecodeTags_RecursiveEmbeddedPointerTerminates(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	var exact error
	var variant error
	var got R
	go func() {
		defer close(done)
		exact = jcs.Decode([]byte(`{"x":1}`), maxBytes, &got)
		variant = jcs.Decode([]byte(`{"X":1}`), maxBytes, &R{})
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Decode into a type that embeds a pointer to itself did not return")
	}
	if exact != nil || got.X != 1 {
		t.Fatalf("exact = %v, %+v", exact, got)
	}
	wantRefused(t, variant, notExact, `{"X":1}`)
}

func TestDecodeTags_ReasonsDoNotQuoteTheTag(t *testing.T) {
	t.Parallel()
	var v struct {
		A int64 `json:"secret-name€"`
	}
	err := jcs.Decode([]byte(`{}`), maxBytes, &v)
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v, want one that does not quote the tag", err)
	}
}

func TestDecodeTags_NamesAreComparedAfterUnescaping(t *testing.T) {
	t.Parallel()
	// The name of the member is the decoded name: \u0061 is "a", so this is amountMinor, exactly.
	var p payment
	if err := jcs.Decode([]byte(u(`{"~u0061mountMinor":1,"currency":"USD"}`)), maxBytes, &p); err != nil || p.AmountMinor != 1 {
		t.Fatalf("Decode = %v, %+v", err, p)
	}
	// And a variant spelled with an escape is still a variant.
	doc := u(`{"~u0041mountMinor":1}`)
	wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &payment{}), notExact, doc)
}
