package jcs_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
)

// Security review I-1: encoding/json matches a member name to a struct field without regard to case
// (Unicode simple folding), so {"AMOUNTMINOR":1} filled a field tagged "amountMinor" while a map target,
// or any reader that looks names up exactly, saw no such name. Decode now refuses a member whose name is
// not byte-equal to the JSON name of the field it would fill, so a document has one reading.

const (
	notExact     = "Name not exact"
	notDecodable = "Not decodable"
)

type payment struct {
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
}

type item struct {
	SKU string `json:"sku"`
	Qty int64  `json:"qty"`
}

// wantRefused checks ErrInvalidArgs, the fixed reason, and that the text quotes nothing of the document.
func wantRefused(t *testing.T, err error, reason, doc string) {
	t.Helper()
	if !fault.Is(err, jcs.ErrInvalidArgs) {
		t.Fatalf("Decode(%q) error = %v, want ErrInvalidArgs", doc, err)
	}
	if want := " reason=" + reason; !strings.HasSuffix(err.Error(), want) {
		t.Fatalf("Decode(%q) error = %q, want it to end with %q", doc, err, want)
	}
}

func TestDecodeNames_CaseVariantOfAFieldIsRefused(t *testing.T) {
	t.Parallel()
	doc := u(`{"AMOUNTMINOR":999999,"currency":"USD"}`)
	p := payment{AmountMinor: 7, Currency: "EUR"}
	wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &p), notExact, doc)
	if p != (payment{AmountMinor: 7, Currency: "EUR"}) {
		t.Errorf("target = %+v after a refusal, want it unchanged", p)
	}
}

func TestDecodeNames_ExactNamesAreAccepted(t *testing.T) {
	t.Parallel()
	var p payment
	if err := jcs.Decode([]byte(`{"amountMinor":1,"currency":"USD"}`), maxBytes, &p); err != nil {
		t.Fatalf("Decode error = %v", err)
	}
	if p != (payment{AmountMinor: 1, Currency: "USD"}) {
		t.Errorf("p = %+v", p)
	}
}

func TestDecodeNames_KelvinSignIsRefused(t *testing.T) {
	t.Parallel()
	// U+212A folds to k, so encoding/json filled the field tagged "kind" from this name.
	doc := u(`{"~u212Aind":"x"}`)
	var v struct {
		Kind string `json:"kind"`
	}
	wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &v), notExact, doc)
	if v.Kind != "" {
		t.Errorf("Kind = %q after a refusal", v.Kind)
	}
}

func TestDecodeNames_UntaggedFieldKeepsItsGoName(t *testing.T) {
	t.Parallel()
	var v struct{ Name string }
	if err := jcs.Decode([]byte(`{"Name":"a"}`), maxBytes, &v); err != nil || v.Name != "a" {
		t.Fatalf("Decode(Name) = %+v, %v, want accepted", v, err)
	}
	var w struct{ Name string }
	wantRefused(t, jcs.Decode([]byte(`{"name":"a"}`), maxBytes, &w), notExact, `{"name":"a"}`)
	var x struct {
		Name string `json:",omitempty"` // a tag without a name keeps the Go name
	}
	wantRefused(t, jcs.Decode([]byte(`{"NAME":"a"}`), maxBytes, &x), notExact, `{"NAME":"a"}`)
	if err := jcs.Decode([]byte(`{"Name":"a"}`), maxBytes, &x); err != nil {
		t.Errorf("Decode(Name) with an options-only tag error = %v", err)
	}
}

func TestDecodeNames_ADifferentTagNameReplacesTheGoName(t *testing.T) {
	t.Parallel()
	var v struct {
		Amount int64 `json:"amountMinor"`
	}
	wantRefused(t, jcs.Decode([]byte(`{"Amount":1}`), maxBytes, &v), notDecodable, `{"Amount":1}`)
	if err := jcs.Decode([]byte(`{"amountMinor":1}`), maxBytes, &v); err != nil || v.Amount != 1 {
		t.Errorf("Decode = %v, %+v", err, v)
	}
}

func TestDecodeNames_NestedValuesAreChecked(t *testing.T) {
	t.Parallel()
	type node struct {
		Val  int64 `json:"val"`
		Next *node `json:"next"`
	}
	cases := []struct {
		name   string
		doc    string
		target func() any
	}{
		{"struct field", `{"inner":{"SKU":"a"}}`, func() any {
			return &struct {
				Inner item `json:"inner"`
			}{}
		}},
		{"slice of structs", `{"items":[{"sku":"a"},{"sku":"b","QTY":2}]}`, func() any {
			return &struct {
				Items []item `json:"items"`
			}{}
		}},
		{"pointer to struct", `{"p":{"Sku":"a"}}`, func() any {
			return &struct {
				P *item `json:"p"`
			}{}
		}},
		{"map of structs", `{"m":{"any key":{"sku":"a","qTY":1}}}`, func() any {
			return &struct {
				M map[string]item `json:"m"`
			}{}
		}},
		{"top-level pointer to slice", `[{"SKU":"a"}]`, func() any {
			var s []item
			return &s
		}},
		{"top-level map", `{"k":{"SKU":"a"}}`, func() any {
			m := map[string]item{}
			return &m
		}},
		{"slice of slices of pointers", `{"x":[[{"sku":"a"}],[{"sku":"a","Qty":1}]]}`, func() any {
			return &struct {
				X [][]*item `json:"x"`
			}{}
		}},
		{"recursive type three deep", `{"val":1,"next":{"val":2,"next":{"VAL":3}}}`, func() any { return &node{} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			wantRefused(t, jcs.Decode([]byte(c.doc), maxBytes, c.target()), notExact, c.doc)
		})
	}
	// The exact spelling of each is accepted.
	var n node
	if err := jcs.Decode([]byte(`{"val":1,"next":{"val":2,"next":{"val":3}}}`), maxBytes, &n); err != nil || n.Next.Next.Val != 3 {
		t.Errorf("recursive exact = %v, %+v", err, n)
	}
	var m map[string]item
	if err := jcs.Decode([]byte(`{"AnyKey":{"sku":"a","qty":1}}`), maxBytes, &m); err != nil || m["AnyKey"].Qty != 1 {
		t.Errorf("map of structs exact = %v, %+v", err, m)
	}
}

type base struct {
	Amount int64 `json:"amount"`
}

// PBase is exported because encoding/json cannot set an embedded pointer to an unexported struct.
type PBase struct {
	Amount int64 `json:"amount"`
}

func TestDecodeNames_EmbeddedStructPromotesExactNames(t *testing.T) {
	t.Parallel()
	type outer struct {
		base
		Currency string `json:"currency"`
	}
	var o outer
	if err := jcs.Decode([]byte(`{"amount":5,"currency":"USD"}`), maxBytes, &o); err != nil || o.Amount != 5 {
		t.Fatalf("exact promoted name = %v, %+v", err, o)
	}
	wantRefused(t, jcs.Decode([]byte(`{"AMOUNT":5,"currency":"USD"}`), maxBytes, &outer{}), notExact, "AMOUNT")

	type ptrOuter struct {
		*PBase
	}
	var po ptrOuter
	if err := jcs.Decode([]byte(`{"amount":5}`), maxBytes, &po); err != nil || po.PBase == nil || po.Amount != 5 {
		t.Fatalf("pointer embed exact = %v, %+v", err, po)
	}
	wantRefused(t, jcs.Decode([]byte(`{"Amount":5}`), maxBytes, &ptrOuter{}), notExact, "Amount")

	// An embedded type that is exported is promoted the same way.
	type Public struct {
		Deep int64 `json:"deep"`
	}
	type deeper struct {
		Public
	}
	wantRefused(t, jcs.Decode([]byte(`{"DEEP":1}`), maxBytes, &deeper{}), notExact, "DEEP")
}

type domA struct {
	X int64
	Q int64 `json:"Q"`
}

type domB struct {
	X int64
	Q int64 // untagged: the name is Q
}

func TestDecodeNames_DominanceFollowsEncodingJSON(t *testing.T) {
	t.Parallel()
	// A shallower field wins over a promoted one of the same name.
	type shallow struct {
		base
		Amount int64 `json:"amount"`
	}
	var s shallow
	if err := jcs.Decode([]byte(`{"amount":3}`), maxBytes, &s); err != nil || s.Amount != 3 || s.base.Amount != 0 {
		t.Fatalf("shallower wins = %v, %+v", err, s)
	}
	wantRefused(t, jcs.Decode([]byte(`{"AMOUNT":3}`), maxBytes, &shallow{}), notExact, "AMOUNT")

	// Two embedded structs at one depth with the same name, neither tagged: the name is dropped, so it
	// fills nothing and is an unknown member (as with encoding/json).
	type ambiguous struct {
		domA
		domB
	}
	wantRefused(t, jcs.Decode([]byte(`{"x":1}`), maxBytes, &ambiguous{}), notDecodable, `{"x":1}`)
	wantRefused(t, jcs.Decode([]byte(`{"X":1}`), maxBytes, &ambiguous{}), notDecodable, `{"X":1}`)

	// At one depth a tagged field wins over an untagged one of the same name: Q.
	var a ambiguous
	if err := jcs.Decode([]byte(`{"Q":4}`), maxBytes, &a); err != nil || a.domA.Q != 4 || a.domB.Q != 0 {
		t.Fatalf("tagged wins = %v, %+v", err, a)
	}
	wantRefused(t, jcs.Decode([]byte(`{"q":4}`), maxBytes, &ambiguous{}), notExact, `{"q":4}`)
}

func TestDecodeNames_AMemberMatchingNoFieldStaysNotDecodable(t *testing.T) {
	t.Parallel()
	var p payment
	doc := `{"amountMinor":1,"secretField":2}`
	err := jcs.Decode([]byte(doc), maxBytes, &p)
	wantRefused(t, err, notDecodable, doc)
	if strings.Contains(err.Error(), "secretField") {
		t.Errorf("error = %q holds the member's name", err)
	}
	// A name with an underscore is not a fold of amountMinor.
	wantRefused(t, jcs.Decode([]byte(`{"amount_minor":1}`), maxBytes, &p), notDecodable, "amount_minor")
	// A struct with no fields keeps refusing a member, an unexported or "-" field is not a name.
	wantRefused(t, jcs.Decode([]byte(`{"a":1}`), maxBytes, &struct{}{}), notDecodable, `{"a":1}`)
	var hidden struct {
		secret string //nolint:unused // the name is what is tested
		Skip   string `json:"-"`
	}
	_ = hidden.secret
	for _, doc := range []string{`{"secret":"x"}`, `{"Secret":"x"}`, `{"Skip":"x"}`, `{"skip":"x"}`, `{"-":"x"}`} {
		wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &hidden), notDecodable, doc)
	}
	// An object holding an exact and a variant name is a variant anyway.
	wantRefused(t, jcs.Decode([]byte(`{"currency":"USD","AMOUNTMINOR":1}`), maxBytes, &p), notExact, "mixed")
}

func TestDecodeNames_MapTargetKeepsEveryKeyExactly(t *testing.T) {
	t.Parallel()
	var m map[string]any
	if err := jcs.Decode([]byte(`{"AMOUNTMINOR":1}`), maxBytes, &m); err != nil {
		t.Fatalf("Decode into a map error = %v", err)
	}
	if _, ok := m["AMOUNTMINOR"]; !ok || len(m) != 1 {
		t.Errorf("m = %v, want the key AMOUNTMINOR exactly", m)
	}
	var typed map[string]int64
	if err := jcs.Decode([]byte(`{"AMOUNTMINOR":1,"b":2}`), maxBytes, &typed); err != nil || typed["AMOUNTMINOR"] != 1 {
		t.Errorf("typed map = %v, %v", typed, err)
	}
	// An any field holds a map: the names inside are the document's own.
	var v struct {
		Any any `json:"any"`
	}
	if err := jcs.Decode([]byte(`{"any":{"AMOUNTMINOR":1}}`), maxBytes, &v); err != nil {
		t.Fatalf("any field error = %v", err)
	}
	if got, _ := v.Any.(map[string]any); got == nil || got["AMOUNTMINOR"] == nil {
		t.Errorf("Any = %#v", v.Any)
	}
	// The field name of the struct around the any is still checked.
	wantRefused(t, jcs.Decode([]byte(`{"ANY":{}}`), maxBytes, &v), notExact, "ANY")
}

// customDecoder reads its own value with its own method: its author's decoder, not looked into.
type customDecoder struct{ Raw string }

func (c *customDecoder) UnmarshalJSON(b []byte) error { c.Raw = string(b); return nil }

func TestDecodeNames_TypeWithItsOwnDecoderIsNotLookedInto(t *testing.T) {
	t.Parallel()
	var v struct {
		Own customDecoder `json:"own"`
	}
	if err := jcs.Decode([]byte(`{"own":{"ANYTHING":1}}`), maxBytes, &v); err != nil || v.Own.Raw != `{"ANYTHING":1}` {
		t.Fatalf("Decode = %v, %+v", err, v)
	}
	// The name of the field that holds it is still checked.
	wantRefused(t, jcs.Decode([]byte(`{"OWN":{}}`), maxBytes, &v), notExact, "OWN")
}

// R1 of the security review, end to end: the arguments pass ArgsHash, a passkey could sign them, and the
// executor's struct no longer reads a value that a map reader does not see.
func TestDecodeNames_R1ArgsThatHashAreRefusedByTheExecutorsDecoder(t *testing.T) {
	t.Parallel()
	args := []byte(`{"AMOUNTMINOR":999999,"currency":"USD"}`)
	if _, err := approvals.ArgsHash(args); err != nil {
		t.Fatalf("ArgsHash error = %v, want the arguments accepted (the hash covers the bytes as written)", err)
	}
	var generic map[string]any
	if err := jcs.Decode(args, 1<<10, &generic); err != nil {
		t.Fatalf("Decode into a map error = %v", err)
	}
	if _, seen := generic["amountMinor"]; seen {
		t.Error("a map reader sees amountMinor")
	}
	var p payment
	wantRefused(t, jcs.Decode(args, 1<<10, &p), notExact, string(args))
	if p != (payment{}) {
		t.Errorf("p = %+v after a refusal", p)
	}
}

func TestDecodeNames_ConcurrentUseOfOneTypeIsSafe(t *testing.T) {
	t.Parallel()
	type shared struct {
		P payment `json:"p"`
		I []item  `json:"i"`
	}
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doc, reason := `{"p":{"amountMinor":1},"i":[{"sku":"a"}]}`, ""
			if i%2 == 1 {
				doc, reason = `{"p":{"amountminor":1}}`, notExact
			}
			var s shared
			err := jcs.Decode([]byte(doc), maxBytes, &s)
			if reason == "" && err != nil {
				t.Errorf("Decode(%q) error = %v", doc, err)
			}
			if reason != "" && (err == nil || !strings.HasSuffix(err.Error(), " reason="+reason)) {
				t.Errorf("Decode(%q) error = %v, want %s", doc, err, reason)
			}
		}()
	}
	wg.Wait()
}

// FuzzDecodeExactNames: whenever Decode accepts a document into a fixed target, every member name in it
// is byte-equal to a name of the target's shape. The oracle is written by hand from the target, not
// from the decoder's own field sets.
type fuzzItem struct {
	SKU string `json:"sku"`
	Qty int64  `json:"qty"`
}

type fuzzTarget struct {
	AmountMinor int64               `json:"amountMinor"`
	Currency    string              `json:"currency"`
	Kind        string              `json:"kind"`
	Plain       string              // untagged: the name is Plain
	Items       []fuzzItem          `json:"items"`
	Ptr         *fuzzItem           `json:"ptr"`
	ByKey       map[string]fuzzItem `json:"byKey"`
	Any         any                 `json:"any"`
}

var (
	fuzzTopNames  = []string{"amountMinor", "currency", "kind", "Plain", "items", "ptr", "byKey", "any"}
	fuzzItemNames = []string{"sku", "qty"}
)

func exactIn(names []string, got string) bool {
	for _, n := range names {
		if n == got {
			return true
		}
	}
	return false
}

func itemNamesExact(t *testing.T, v jcs.Value, doc []byte) {
	t.Helper()
	if v.Kind() != jcs.KindObject {
		return
	}
	for _, m := range v.Members() {
		if !exactIn(fuzzItemNames, m.Name) {
			t.Fatalf("Decode accepted %q with the item member %q, which is not exactly one of %v", doc, m.Name, fuzzItemNames)
		}
	}
}

func FuzzDecodeExactNames(f *testing.F) {
	for _, s := range []string{
		`{"amountMinor":1,"currency":"USD","kind":"k","Plain":"p"}`,
		`{"AMOUNTMINOR":999999,"currency":"USD"}`,
		`{"~u212Aind":"x"}`,
		`{"plain":"x"}`,
		`{"items":[{"sku":"a","qty":1},{"SKU":"b"}]}`,
		`{"ptr":{"Qty":1}}`,
		`{"byKey":{"ANY":{"sku":"a"},"b":{"QTY":2}}}`,
		`{"any":{"AMOUNTMINOR":1,"x":[{"Y":2}]}}`,
		`{"ANY":{}}`,
		`{"items":[],"ptr":{},"byKey":{}}`,
		`{"amountMinor":1,"amountminor":2}`,
		`{"~u0061mountMinor":1}`,
	} {
		f.Add([]byte(u(s)))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		const limit = 1 << 14
		var got fuzzTarget
		if err := jcs.Decode(doc, limit, &got); err != nil {
			return
		}
		root, err := jcs.Parse(doc, limit)
		if err != nil {
			t.Fatalf("Decode accepted %q but Parse refused: %v", doc, err)
		}
		if root.Kind() != jcs.KindObject {
			t.Fatalf("Decode accepted %q into a struct, which is not an object", doc)
		}
		for _, m := range root.Members() {
			if !exactIn(fuzzTopNames, m.Name) {
				t.Fatalf("Decode accepted %q with the member %q, which is not exactly one of %v", doc, m.Name, fuzzTopNames)
			}
			switch m.Name {
			case "items":
				for _, it := range m.Value.Items() {
					itemNamesExact(t, it, doc)
				}
			case "ptr":
				itemNamesExact(t, m.Value, doc)
			case "byKey":
				for _, e := range m.Value.Members() {
					itemNamesExact(t, e.Value, doc)
				}
			}
		}
		// A reading that kept the target's values equal to a map reading's, name by name.
		var generic map[string]any
		if err := jcs.Decode(doc, limit, &generic); err != nil {
			t.Fatalf("Decode into a map refused %q, which the struct target took: %v", doc, err)
		}
		if _, ok := generic["amountMinor"]; !ok && got.AmountMinor != 0 {
			t.Fatalf("the struct read amountMinor=%d from %q, a map reader sees no such name", got.AmountMinor, doc)
		}
	})
}

// encoding/json's own field set is observable: Marshal writes exactly the names it would match when
// decoding. The name set Decode checks against must give every one of them back, whatever the embedding.
func TestDecodeNames_EveryNameEncodingJSONWritesIsAccepted(t *testing.T) {
	t.Parallel()
	type outer struct {
		base
		Currency string `json:"currency"`
		Plain    string
		Tagged   string `json:"Tag Name!,omitempty"`
		Badly    string `json:"in\"valid"` // an invalid tag name: encoding/json uses Badly
	}
	type shallow struct {
		base
		Amount int64 `json:"amount"`
	}
	type ambiguous struct {
		domA
		domB
	}
	for _, target := range []any{&payment{}, &outer{}, &shallow{}, &ambiguous{}} {
		written, err := json.Marshal(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := jcs.Decode(written, maxBytes, target); err != nil {
			t.Errorf("Decode(%s) into %T error = %v, want the names encoding/json writes accepted", written, target, err)
		}
	}
}
