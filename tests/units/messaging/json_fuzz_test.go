package messaging_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// The types FuzzJSONFieldPair decodes into: maps, slices, arrays, pointers, a type that refers to
// itself, embedded structs, names that differ only in case, `string` options (one on a slice, which
// json v2 refuses and json v1 ignores), a struct with no exported field (json v2 refuses an object for
// it), a time.Time, tags with a dot, "~" and "/", and the interfaces json treats apart. fzSelfRoot holds
// the types that decode themselves (the alias idiom, currency.Amount, json.Number); on json v2 nothing
// of it has a pair either.
type (
	FzBase struct {
		BID int `json:"bid"`
	}
	FzPtrBase struct {
		PB string `json:"pb"`
	}
	fzLeaf struct {
		N int    `json:"n"`
		S string `json:"s"`
	}
	// fzLine decodes itself through an alias with defaults, so its own errors carry its own Field.
	fzLine struct {
		ID  int `json:"id"`
		Qty int `json:"qty"`
	}
	// fzTwins has two names that differ only in case.
	fzTwins struct {
		A   int    `json:"name"`
		B   string `json:"NAME"`
		Qty int    `json:"qty"`
	}
	// fzOpaque has no exported field and no json tag.
	fzOpaque struct{ v int }
	fzRoot   struct {
		FzBase
		*FzPtrBase
		ID          string                          `json:"id"`
		Qty         int                             `json:"qty"`
		Arr         [2]*fzLeaf                      `json:"arr"`
		M           map[string]map[string][]*fzLeaf `json:"m"`
		Ptr         *fzLeaf                         `json:"ptr"`
		Self        *fzRoot                         `json:"self"`
		Kids        map[string]*fzRoot              `json:"kids"`
		Currency    string                          `json:"currency"`
		AmountMinor int64                           `json:"amountMinor"`
		Tw          fzTwins                         `json:"tw"`
		Name        fzTwins                         `json:"name"`
		Str         int                             `json:"str,string"`
		SA          any                             `json:"sa,string"`
		SL          []int                           `json:"sl,string"`
		Op          fzOpaque                        `json:"op"`
		Dot         int                             `json:"a.b"`
		Esc         int                             `json:"x~y/z"`
		Any         any                             `json:"any"`
		When        time.Time                       `json:"when"`
		Whens       []*time.Time                    `json:"whens"`
		Str2        fmt.Stringer                    `json:"stringer"`
		NoTag       bool
		Skip        int `json:"-"`
		hidden      int
	}
	// fzSelfRoot holds types that decode themselves, with the members a root of the same names has.
	fzSelfRoot struct {
		Lines       []fzLine         `json:"lines"`
		Total       currency.Amount  `json:"total"`
		Fee         *currency.Amount `json:"fee"`
		Num         json.Number      `json:"num"`
		Currency    string           `json:"currency"`
		AmountMinor int64            `json:"amountMinor"`
		ID          int              `json:"id"`
		Qty         int              `json:"qty"`
	}
)

func (l *fzLine) UnmarshalJSON(b []byte) error {
	type alias fzLine
	a := alias{Qty: 1}
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = fzLine(a)
	return nil
}

// fzTarget is one root type: its handler and json.Unmarshal into it, which is the first decode JSON
// does.
type fzTarget struct {
	refuse func(string) error
	decode func([]byte) error
}

func fzTargetOf[T any]() fzTarget {
	return fzTarget{
		refuse: refuse[T],
		decode: func(b []byte) error {
			var v T
			return json.Unmarshal(b, &v)
		},
	}
}

var fzTargets = []fzTarget{
	fzTargetOf[fzRoot](),
	fzTargetOf[[]fzRoot](),
	fzTargetOf[map[string]fzRoot](),
	fzTargetOf[*fzRoot](),
	fzTargetOf[fzTwins](),
	fzTargetOf[fzSelfRoot](),
	fzTargetOf[jzMapInt](),
	fzTargetOf[jzQuoted](),
	fzTargetOf[jzDupEmbedded](),
	fzTargetOf[jzDotTag](),
	fzTargetOf[jzDotTagMap](),
	fzTargetOf[jzNilEmb](),
}

// FuzzJSONFieldPair decodes any body into the types above through JSON. It never panics, a body that
// decodes reaches the handler, and the "field" pair of a "Wrong type" is as ruled: on json v1 it is the
// decoder's own Field, and on json v2 it is absent, whatever the type and the body (lead engineer,
// 2026-12-05). The oracle compares the whole string, computed here and not by the package.
func FuzzJSONFieldPair(f *testing.F) {
	seeds := []struct {
		which uint8
		body  string
	}{
		// J-1: an Amount's inner member next to a root member of the same name, and the alias idiom.
		{5, `{"total":{"amountMinor":5,"currency":214}}`},
		{5, `{"total":"x"}`},
		{5, `{"fee":{"amountMinor":"5","currency":"DOP"}}`},
		{5, `{"id":"o1","lines":[{"id":"x"}]}`},
		{5, `{"lines":[5]}`},
		{5, `{"num":{}}`},
		{5, `{"qty":"s"}`},
		// J-2: a map key with a dot.
		{0, `{"m":{"x.ptr":{"k.n":[{"n":"s"}]}}}`},
		{0, `{"m":{"a/b~c":{"":[null,{"s":5}]}}}`},
		// JF-1: names that fold to two fields, a string option on any.
		{0, `{"tw":{"Name":1,"qty":"s"}}`},
		{4, `{"Name":1,"qty":"s"}`},
		{0, `{"sa":1,"qty":"s"}`},
		{0, `{"Bid":"x"}`},
		// JX-1: the same, deeper in the body, on a member whose path ends with the path of the fault.
		{0, `{"tw":{"Name":1},"Name":5}`},
		{0, `{"self":{"sl":[1]},"sl":"x"}`},
		{0, `{"self":{"op":{}},"op":5}`},
		{0, `{"kids":{"k":{"sl":[1]}},"sl":"x"}`},
		// JY-1: a dot in a map key makes two pointers one Field (a wrong field on the old walker).
		{0, `{"kids":{"x.self":{"sl":[1]},"x":{"self":{"sl":"s"}}}}`},
		{0, `{"kids":{"x.self":{"op":{}},"x":{"self":{"op":5}}}}`},
		{0, `{"kids":{"x.self":{"tw":{"Name":1}},"x":{"self":{"tw":5}}}}`},
		{0, `{"m":{"a.b":{"c.d":[{"n":"s"}]}}}`},
		{0, `{"kids":{"a.self.kids.b":{"qty":"s"}}}`},
		// Escapes, names with a dot, case, embedded structs, interfaces and json's own types.
		{0, `{"kids":{"":0}}`},
		{0, `{"x~y/z":"s","a.b":"t"}`},
		{0, `{"QTY":"s"}`},
		{0, `{"bid":"x","pb":5}`},
		{0, `{"str":"abc"}`},
		{0, `{"when":5}`},
		{0, `{"whens":[null,{}]}`},
		{0, `{"stringer":5}`},
		{0, `{"arr":[null,{"n":"s"}]}`},
		{0, `{"self":{"self":{"qty":"s"}}}`},
		{1, `[{"qty":1},{"qty":"s"}]`},
		{2, `{"k.1":{"ptr":{"n":true}}}`},
		{3, `{"Ptr":{"S":5}}`},
		{0, `5`},
		{0, `{"qty":`},
		// JZ-1 to JZ-5: the bodies of the exact-rule check; json v2 names no field for any of them.
		{6, `{"m":{"x.a":1}}`},
		{7, `{"Q":"s"}`},
		{8, `{"V":"s"}`},
		{9, `{"a":{"b":"s"}}`},
		{10, `{"a.b":"s"}`},
		{11, `{"e":1}`},
	}
	for _, s := range seeds {
		f.Add(s.which, s.body)
	}
	f.Fuzz(func(t *testing.T, which uint8, body string) {
		target := fzTargets[int(which)%len(fzTargets)]
		first := target.decode([]byte(body))
		err := target.refuse(body)
		if first == nil {
			if err != nil {
				t.Fatalf("body %q decodes, but JSON refused it: %v", body, err)
			}
			return
		}
		if !fault.Is(err, messaging.ErrDecode) {
			t.Fatalf("body %q: error = %v, want ErrDecode", body, err)
		}
		text := err.Error()
		var typeErr *json.UnmarshalTypeError
		if !errors.As(first, &typeErr) {
			if !strings.Contains(text, " reason=Malformed JSON") || strings.Contains(text, " field=") {
				t.Fatalf("body %q: error = %q, want Malformed JSON with no field", body, text)
			}
			return
		}
		if !strings.Contains(text, " reason=Wrong type") {
			t.Fatalf("body %q: error = %q, want Wrong type", body, text)
		}
		got := ""
		if i := strings.LastIndex(text, " field="); i >= 0 {
			got = text[i+len(" field="):]
		}
		if want := fzExpectedPair(typeErr); got != want {
			t.Fatalf("body %q: pair = %q, want %q (decoder's Field %q, Type %v)", body, got, want, typeErr.Field, typeErr.Type)
		}
		for seg := range strings.SplitSeq(got, ".") {
			if seg != "" && strings.Trim(seg, "0123456789") == "" {
				t.Fatalf("body %q: pair %q holds an index", body, got)
			}
		}
	})
}

// fzExpectedPair is the pair the package must give for a type error of the first decode, computed here and
// never by the package. json v1: the decoder's own Field. json v2: none, whatever the type and the body:
// the Field of json v2's error is not a reliable path, so no field is named (lead engineer, 2026-12-05).
func fzExpectedPair(typeErr *json.UnmarshalTypeError) string {
	if jsonV2 {
		return ""
	}
	return typeErr.Field
}
