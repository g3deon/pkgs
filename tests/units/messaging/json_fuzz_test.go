package messaging_test

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
// the types that decode themselves (the alias idiom, currency.Amount, json.Number): on json v2 nothing
// of it has a pair.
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
	typ    reflect.Type
	refuse func(string) error
	decode func([]byte) error
}

func fzTargetOf[T any]() fzTarget {
	return fzTarget{
		typ:    reflect.TypeFor[T](),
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
}

// FuzzJSONFieldPair decodes any body into the types above through JSON. It never panics, a body that
// decodes reaches the handler, and the "field" pair of a "Wrong type" is exact (see fzExpectedPair): the
// pair of json v1 is the decoder's own Field, and the pair of json v2 is the one reading of the decoder's
// Field over the type's names, and is absent when a type that decodes itself is reachable from T, when
// the Field is longer than 1024 bytes or when it reads two ways. A pair that is a subsequence of that
// path, or a prefix of it, fails: the oracle compares the whole string, computed here and not by the
// package.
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
		// JY-1: a dot in a map key makes two pointers one Field: two readings, no pair.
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
		if want := fzExpectedPair(target.typ, typeErr); got != want {
			t.Fatalf("body %q: pair = %q, want %q (decoder's Field %q, Type %v)", body, got, want, typeErr.Field, typeErr.Type)
		}
		for seg := range strings.SplitSeq(got, ".") {
			if seg != "" && strings.Trim(seg, "0123456789") == "" {
				t.Fatalf("body %q: pair %q holds an index", body, got)
			}
		}
	})
}

// fzExpectedPair is the pair the package must give for a type error of the first decode, computed here
// from the type and the decoder's own error, never from the package. json v1: the decoder's own Field.
// json v2: the names of the one reading of the Field that ends on the error's Type, or "" when a type
// that decodes itself is reachable, the Field is over 1024 bytes, or it has no reading or more than one.
func fzExpectedPair(root reflect.Type, typeErr *json.UnmarshalTypeError) string {
	if !jsonV2 {
		return typeErr.Field
	}
	if fzReaches(root, map[reflect.Type]bool{}) || len(typeErr.Field) > 1024 || typeErr.Field == "" {
		return ""
	}
	var readings []string
	fzRead(root, strings.Split(typeErr.Field, "."), typeErr.Type, nil, &readings)
	if len(readings) != 1 {
		return ""
	}
	return readings[0]
}

var fzTimeType = reflect.TypeFor[time.Time]()

// fzReaches reports whether a type that decodes itself is reachable from t (time.Time is not one: json
// v2 decodes it with its own code).
func fzReaches(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] || t == fzTimeType {
		return false
	}
	seen[t] = true
	if t.Kind() != reflect.Interface {
		p := reflect.PointerTo(t)
		if p.Implements(reflect.TypeFor[json.Unmarshaler]()) || p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
			return true
		}
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return fzReaches(t.Elem(), seen)
	case reflect.Map:
		return fzReaches(t.Key(), seen) || fzReaches(t.Elem(), seen)
	case reflect.Struct:
		for _, f := range fzFields(t) {
			if fzReaches(f.typ, seen) {
				return true
			}
		}
	}
	return false
}

// fzRead collects, in readings, the names (joined by dots) of every way the tokens of a dotted Field can
// be read over t and end on want: a struct field takes one or more tokens (its name may hold dots; the
// name is matched as JSON Pointer spells it, exactly, else ignoring case), a slice or array takes one
// token of digits, and a map key takes one or more tokens. Distinct readings only.
func fzRead(t reflect.Type, tokens []string, want reflect.Type, names []string, readings *[]string) {
	t = fzDeref(t)
	if len(tokens) == 0 {
		if t == fzDeref(want) {
			joined := strings.Join(names, ".")
			for _, r := range *readings {
				if r == joined {
					return
				}
			}
			*readings = append(*readings, joined)
		}
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		for _, exact := range []bool{true, false} {
			found := false
			for _, f := range fzFields(t) {
				spelled := strings.NewReplacer("~", "~0", "/", "~1").Replace(f.name)
				for n := 1; n <= len(tokens); n++ {
					seg := strings.Join(tokens[:n], ".")
					if seg == spelled || (!exact && strings.EqualFold(seg, spelled)) {
						found = true
						fzRead(f.typ, tokens[n:], want, append(append([]string(nil), names...), f.name), readings)
					}
				}
			}
			if found {
				break
			}
		}
	case reflect.Slice, reflect.Array:
		if tok := tokens[0]; tok != "" && strings.Trim(tok, "0123456789") == "" {
			fzRead(t.Elem(), tokens[1:], want, names, readings)
		}
	case reflect.Map:
		for n := 1; n <= len(tokens); n++ {
			fzRead(t.Elem(), tokens[n:], want, names, readings)
		}
	}
}

type fzField struct {
	name string
	typ  reflect.Type
}

// fzFields lists the names a pair may use for t's fields: the json name of each exported field, the
// promoted fields of an embedded struct.
func fzFields(t reflect.Type) []fzField {
	var fields []fzField
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			if et := fzDeref(f.Type); et.Kind() == reflect.Struct {
				fields = append(fields, fzFields(et)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		fields = append(fields, fzField{name, f.Type})
	}
	return fields
}

func fzDeref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}
