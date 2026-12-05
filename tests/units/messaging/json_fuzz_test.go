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
// json v2 refuses and json v1 ignores), a type with its own UnmarshalJSON (the alias idiom), a struct
// with no exported field (json v2 refuses an object for it), currency.Amount and the names of its own
// members, tags with a dot, "~" and "/", and the interfaces and types json treats apart.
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
		Lines       []fzLine                        `json:"lines"`
		Arr         [2]*fzLeaf                      `json:"arr"`
		M           map[string]map[string][]*fzLeaf `json:"m"`
		Ptr         *fzLeaf                         `json:"ptr"`
		Self        *fzRoot                         `json:"self"`
		Kids        map[string]*fzRoot              `json:"kids"`
		Total       currency.Amount                 `json:"total"`
		Fee         *currency.Amount                `json:"fee"`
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
		Num         json.Number                     `json:"num"`
		When        time.Time                       `json:"when"`
		Str2        fmt.Stringer                    `json:"stringer"`
		NoTag       bool
		Skip        int `json:"-"`
		hidden      int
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
}

// FuzzJSONFieldPair decodes any body into the types above through JSON. It never panics, a body that
// decodes reaches the handler, and the "field" pair of a "Wrong type" is absent or a path of the type's
// own names: never a map key, a slice index or the payload's spelling. It also ends on a field that
// holds the first decode's Type (through pointers, slices, arrays and maps), or on a type that decodes
// itself, so a valid path that names another field fails too.
func FuzzJSONFieldPair(f *testing.F) {
	seeds := []struct {
		which uint8
		body  string
	}{
		// J-1: an Amount's inner member next to a root member of the same name, and the alias idiom.
		{0, `{"total":{"amountMinor":5,"currency":214}}`},
		{0, `{"total":"x"}`},
		{0, `{"fee":{"amountMinor":"5","currency":"DOP"}}`},
		{0, `{"id":"o1","lines":[{"id":"x"}]}`},
		{0, `{"lines":[5]}`},
		// J-2: a map key with a dot.
		{0, `{"m":{"x.ptr":{"k.n":[{"n":"s"}]}}}`},
		{0, `{"m":{"a/b~c":{"":[null,{"s":5}]}}}`},
		// JF-1: a second decode that stops on another member (case twins, a string option on any).
		{0, `{"tw":{"Name":1,"qty":"s"}}`},
		{4, `{"Name":1,"qty":"s"}`},
		{0, `{"sa":1,"qty":"s"}`},
		{0, `{"Bid":"x"}`},
		// JX-1: the same, deeper in the body, on a member whose path ends with the path of the fault.
		{0, `{"tw":{"Name":1},"Name":5}`},
		{0, `{"self":{"sl":[1]},"sl":"x"}`},
		{0, `{"self":{"op":{}},"op":5}`},
		{0, `{"kids":{"k":{"sl":[1]}},"sl":"x"}`},
		// Escapes, names with a dot, case, embedded structs, interfaces and json's own types.
		{0, `{"x~y/z":"s","a.b":"t"}`},
		{0, `{"QTY":"s"}`},
		{0, `{"bid":"x","pb":5}`},
		{0, `{"str":"abc"}`},
		{0, `{"num":{}}`},
		{0, `{"when":5}`},
		{0, `{"stringer":5}`},
		{0, `{"arr":[null,{"n":"s"}]}`},
		{0, `{"self":{"self":{"lines":[{},{"qty":"s"}]}}}`},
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
		i := strings.LastIndex(text, " field=")
		if i < 0 {
			return
		}
		fzCheckPath(t, target.typ, body, text[i+len(" field="):], typeErr, false)
	})
}

// fzCheckPath fails unless path is a path of t's own names that ends on a field holding the fault's
// Type and, when no type that decodes itself is on it, follows the first decode's own Field: each name
// is, ignoring case, one of that Field's members in order (the Field also holds indices and map keys,
// which the pair drops). That second check is what tells "self.sl" from "sl" in a type that refers to
// itself. cut says the path was cut short at its last byte, so its last name may be a prefix.
func fzCheckPath(t *testing.T, root reflect.Type, body, path string, typeErr *json.UnmarshalTypeError, cut bool) {
	t.Helper()
	if path == "" {
		t.Fatalf("body %q: an empty pair", body)
	}
	for seg := range strings.SplitSeq(path, ".") {
		if seg != "" && strings.Trim(seg, "0123456789") == "" {
			t.Fatalf("body %q: pair %q holds an index", body, path)
		}
	}
	ends := fzWalk(root, path, cut, false)
	if len(ends) == 0 {
		t.Fatalf("body %q: pair %q is not a path of %v's own names", body, path, root)
	}
	for _, end := range ends {
		// json v2's legacy error of a json.Number has no Field at all.
		noField := typeErr.Field == "" && typeErr.Type == reflect.TypeFor[json.Number]()
		if fzHolds(end.typ, typeErr.Type) && (end.viaMethod || noField || fzFollows(path, typeErr.Field, cut)) {
			return
		}
	}
	t.Fatalf("body %q: pair %q names another field than the fault's (Type %v, decoder's Field %q)", body, path, typeErr.Type, typeErr.Field)
}

// fzFollows reports whether every name of path is, ignoring case, a member of the decoder's Field, in
// order. The Field's members keep their JSON Pointer escapes on json v2.
func fzFollows(path, field string, cut bool) bool {
	members := strings.Split(field, ".")
	for i := range members {
		members[i] = strings.ReplaceAll(strings.ReplaceAll(members[i], "~1", "/"), "~0", "~")
	}
	names := strings.Split(path, ".")
	j := 0
	for k, name := range names {
		for j < len(members) && !strings.EqualFold(members[j], name) &&
			!(cut && k == len(names)-1 && len(members[j]) >= len(name) && strings.EqualFold(members[j][:len(name)], name)) {
			j++
		}
		if j == len(members) {
			return false
		}
		j++
	}
	return true
}

// fzAny marks the end of a walk that cannot be checked against the fault's type: inside a type that
// decodes itself, or at a name cut short.
var fzAny = reflect.TypeFor[struct{ fzAny bool }]()

// fzEnd is where a walk ends: the declared type of the last field, and whether a type that decodes
// itself was on the way (its own errors carry a Field relative to itself).
type fzEnd struct {
	typ       reflect.Type
	viaMethod bool
}

// fzWalk gives every field path can end on, walking t's own names: slices, arrays, maps and pointers
// add no name.
func fzWalk(t reflect.Type, path string, cut, viaMethod bool) []fzEnd {
	s := fzStrip(t)
	viaMethod = viaMethod || fzDecodesItself(s)
	if path == "" {
		return []fzEnd{{t, viaMethod}}
	}
	if s == reflect.TypeFor[currency.Amount]() {
		// json v1 prefixes Amount's own Field with its holder's path; json v2 stops at the holder.
		if !jsonV2 && (path == "amountMinor" || path == "currency") {
			return []fzEnd{{fzAny, true}}
		}
		return nil
	}
	if s.Kind() != reflect.Struct {
		return nil
	}
	var ends []fzEnd
	for _, f := range fzFields(s) {
		switch {
		case path == f.name:
			ends = append(ends, fzWalk(f.typ, "", cut, viaMethod)...)
		case strings.HasPrefix(path, f.name+"."):
			ends = append(ends, fzWalk(f.typ, path[len(f.name)+1:], cut, viaMethod)...)
		case cut && strings.HasPrefix(f.name, path):
			ends = append(ends, fzEnd{fzAny, viaMethod})
		}
	}
	return ends
}

type fzField struct {
	name string
	typ  reflect.Type
}

// fzFields lists the names a pair may use for t's fields: the json name of each exported field, the
// promoted fields of an embedded struct and, on json v1 only, the embedded struct's Go name in front of
// them ("FzBase.bid").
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
				if !jsonV2 {
					fields = append(fields, fzField{et.Name(), f.Type})
				}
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

// fzStrip takes away the pointers, slices, arrays and maps around a type.
func fzStrip(t reflect.Type) reflect.Type {
	for {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			t = t.Elem()
		default:
			return t
		}
	}
}

// fzHolds reports whether a field of type t can hold a value of type want: t itself, or what its
// pointers, slices, arrays and maps hold, or a type that decodes itself (its own error's Type is its
// own business).
func fzHolds(t, want reflect.Type) bool {
	if t == fzAny || want == nil {
		return true
	}
	for {
		if t == want || fzDecodesItself(t) {
			return true
		}
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			t = t.Elem()
		default:
			return false
		}
	}
}

func fzDecodesItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) || p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}
