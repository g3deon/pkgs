//go:build goexperiment.jsonv2 && go1.27

package httpserver

// This file is for a toolchain whose encoding/json is json v2: Go 1.27's default (the build tags
// goexperiment.jsonv2 and go1.27). It and decode_field_v1.go split on that behaviour, not on the name of
// the tag: when Go retires the experiment the tag goes away, and decode_field_v1.go would be built on
// json v2, putting its raw path (map keys, indices, the client's spelling) into a key of Fields.
// TestDecode_WrongTypeKeyIsBuiltFromTheType fails then, so that toolchain bump cannot go unnoticed; the
// tags must then be rewritten.

import (
	"encoding"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strings"
)

// maxFieldPath is the longest dotted path of a method's own error that is read: a path of struct
// fields is short, and a longer one is a payload built to make the matching slow.
const maxFieldPath = 1024

// maxDeref bounds the pointers followed from one type: a type such as `type P *P` never reaches a
// non-pointer, and is not a place any JSON decoder can reach either.
const maxDeref = 16

// typeFieldPath is the key of Fields for a type error: the path of the type's own names (the name in
// each json tag, or the Go name), from the body to the value, or "" when it cannot be built exactly: a
// missing key is safe (the caller names the whole body), a guessed one could be a wrong field or a map
// key of the client's.
//
// On json v2 the error encoding/json hands over has a Field that is the payload's own path: its
// spelling of each name, every slice index and every map key, joined by dots (so a key with a dot is
// ambiguous), and an error returned by a type's own UnmarshalJSON or UnmarshalText is passed on as it
// is, with a Field relative to that type. The payload's path is never the key. So the body is decoded
// again, only here on the failure path, with json v1's options but json v2's errors
// (ReportErrorsWithLegacySemantics(false)): that error is a *jsonv2.SemanticError whose JSONPointer is
// the payload's path as tokens, with no ambiguity, and whose Err is the method's own error. The tokens
// are walked over typ: an object member is matched to a struct field (exactly, else ignoring case, as
// encoding/json does) and replaced by the field's name, a slice index or a map key names no field and is
// dropped. If a method's *json.UnmarshalTypeError has a Field, it is appended only when it can be read
// over the type the pointer reached in exactly one way and the walk ends on the error's Type (a type
// that decodes through a shape of its own, such as currency.Amount, names no member the walk can check,
// so the key stops at the type's own field).
//
// The second decode is trusted only when it stopped on the fault the first one reported (sameFault):
// otherwise the key is left out.
func typeFieldPath(typ reflect.Type, raw []byte, typeErr *json.UnmarshalTypeError) string {
	if typ == nil {
		return ""
	}
	v := reflect.New(typ)
	err := jsonv2.Unmarshal(raw, v.Interface(), json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))
	se, ok := err.(*jsonv2.SemanticError)
	w := &walker{fieldsOf: map[reflect.Type][]jsonField{}}
	if !ok || !sameFault(w, typ, se, typeErr) {
		return ""
	}
	names, at, ok := w.tokens(typ, pointerTokens(string(se.JSONPointer)))
	if !ok {
		return ""
	}
	if inner, ok := errors.AsType[*json.UnmarshalTypeError](se.Err); ok && inner.Field != "" {
		if rest, ok := w.dotted(at, inner.Field, inner.Type); ok {
			names = append(names, rest...)
		}
	}
	return strings.Join(names, ".")
}

// sameFault reports whether the re-decode stopped on the fault the first decode reported. Without legacy
// semantics json v2 also stops on what json v1's options let pass (a member name that folds to two
// fields, a `string` option on a type that cannot take it), and a type's UnmarshalJSON may answer
// differently the second time, so the re-decode can stop earlier, on another member, and its path would
// name a wrong field, which the client can choose and which goes back to it.
//
// The Go type must be the fault's, and the path must be the fault's Field (the pointer with "/" turned
// into "."). A Field shorter than the path (a suffix of it, or none) is what a type's own method reports:
// its Field is relative to the method's type. It is accepted only when the part of the pointer in front
// of it ends on a type that decodes itself; anywhere else a shorter Field is another member that has the
// same type and a path that ends the same way (a deeper twin, the client's choice), and is refused.
func sameFault(w *walker, typ reflect.Type, se *jsonv2.SemanticError, typeErr *json.UnmarshalTypeError) bool {
	if inner, ok := errors.AsType[*json.UnmarshalTypeError](se.Err); ok {
		// json v1's options pass a method's error on as it is: it is typeErr itself.
		return inner.Field == typeErr.Field && inner.Type == typeErr.Type && inner.Value == typeErr.Value
	}
	if se.GoType != typeErr.Type {
		return false
	}
	pointer := string(se.JSONPointer)
	path := strings.ReplaceAll(strings.TrimPrefix(pointer, "/"), "/", ".")
	var prefix string // the pointer of the type that holds the Field
	switch {
	case path == typeErr.Field:
		return true
	case typeErr.Field == "" && se.GoType == numberType:
		return true // a json.Number reports no Field under legacy semantics
	case typeErr.Field == "":
		prefix = pointer
	case strings.HasSuffix(path, "."+typeErr.Field):
		// Turning "/" into "." keeps the length: the pointer is cut where the Field and its dot begin.
		prefix = pointer[:len(path)-len(typeErr.Field)]
	default:
		return false
	}
	_, end, ok := w.tokens(typ, pointerTokens(prefix))
	return ok && decodesItself(end)
}

var numberType = reflect.TypeFor[json.Number]()

// decodesItself reports whether t, or a pointer to it, has a method json calls to decode it.
func decodesItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		p.Implements(reflect.TypeFor[jsonv2.UnmarshalerFrom]()) ||
		p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}

// pointerTokens are the tokens of a JSON Pointer (RFC 6901), unescaped: "~1" is "/" and "~0" is "~".
func pointerTokens(pointer string) []string {
	if pointer == "" {
		return nil
	}
	tokens := strings.Split(pointer[1:], "/")
	for i, tok := range tokens {
		tokens[i] = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
	}
	return tokens
}

// walkState is a place in a walk: a type and an offset (into the tokens or the path).
type walkState struct {
	t   reflect.Type
	off int
}

// walker matches the payload's path against a type. fieldsOf caches jsonFields per type.
type walker struct {
	fieldsOf map[reflect.Type][]jsonField
}

func (w *walker) fields(t reflect.Type) []jsonField {
	if fs, ok := w.fieldsOf[t]; ok {
		return fs
	}
	fs := jsonFields(t, nil)
	w.fieldsOf[t] = fs
	return fs
}

// tokens matches the tokens to t and returns the names of the struct fields it crosses and the type it
// ends on (pointers followed). Every token has one meaning, so there is one answer, except that two
// fields can have the same name (an embedded one that another hides): both are tried, and dead keeps the
// places that matched nothing so that stays cheap.
func (w *walker) tokens(t reflect.Type, tokens []string) ([]string, reflect.Type, bool) {
	dead := map[walkState]struct{}{}
	var walk func(t reflect.Type, i int) ([]string, reflect.Type, bool)
	walk = func(t reflect.Type, i int) ([]string, reflect.Type, bool) {
		t = deref(t)
		if i == len(tokens) {
			return nil, t, true
		}
		state := walkState{t, i}
		if _, ok := dead[state]; ok {
			return nil, nil, false
		}
		switch t.Kind() {
		case reflect.Struct:
			for _, exact := range [...]bool{true, false} {
				for _, f := range w.fields(t) {
					if f.name != tokens[i] && (exact || !strings.EqualFold(f.name, tokens[i])) {
						continue
					}
					if names, end, ok := walk(f.typ, i+1); ok {
						return append([]string{f.name}, names...), end, true
					}
				}
			}
		case reflect.Slice, reflect.Array:
			if isIndex(tokens[i]) {
				if names, end, ok := walk(t.Elem(), i+1); ok {
					return names, end, true
				}
			}
		case reflect.Map:
			if names, end, ok := walk(t.Elem(), i+1); ok {
				return names, end, true
			}
		}
		dead[state] = struct{}{}
		return nil, nil, false
	}
	return walk(t, 0)
}

// isIndex reports whether a token is a slice index: digits and nothing else.
func isIndex(token string) bool {
	if token == "" {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < '0' || '9' < token[i] {
			return false
		}
	}
	return true
}

// deref follows pointers, at most maxDeref of them.
func deref(t reflect.Type) reflect.Type {
	for i := 0; i < maxDeref && t.Kind() == reflect.Pointer; i++ {
		t = t.Elem()
	}
	return t
}

// readings are the distinct name sequences a dotted path can be read as, at most two (two already say
// the path is ambiguous).
type readings [][]string

func (r *readings) add(names []string) {
	if len(*r) < 2 && !slices.ContainsFunc(*r, func(have []string) bool { return slices.Equal(have, names) }) {
		*r = append(*r, names)
	}
}

// dotted reads a dotted path over t, as a method's own error spells it (the payload's names, with a
// slice index or a map key between them, which may hold a dot and so ends anywhere): it gives the names
// of the struct fields crossed, and only when the path can be read in exactly one way (the same names
// every way it is split) and the reading ends on the type want. A path that reads two ways, or none, or
// ends elsewhere, is not guessed.
func (w *walker) dotted(t reflect.Type, path string, want reflect.Type) ([]string, bool) {
	if want == nil || len(path) > maxFieldPath {
		return nil, false
	}
	d := &dottedWalk{w: w, path: path, want: deref(want), memo: map[walkState]readings{}}
	got := d.walk(t, 0)
	if len(got) != 1 {
		return nil, false
	}
	return got[0], true
}

type dottedWalk struct {
	w    *walker
	path string
	want reflect.Type
	// memo holds the readings of every place already walked, failures too: a path of dots can be split in
	// a number of ways that grows with its length, over a type that refers to itself.
	memo map[walkState]readings
}

func (d *dottedWalk) walk(t reflect.Type, off int) readings {
	t = deref(t)
	if off >= len(d.path) {
		if t == d.want {
			return readings{nil}
		}
		return nil
	}
	state := walkState{t, off}
	if got, ok := d.memo[state]; ok {
		return got
	}
	var got readings
	rest := d.path[off:]
	switch t.Kind() {
	case reflect.Struct:
		for _, exact := range [...]bool{true, false} {
			for _, f := range d.w.fields(t) {
				name := pointerEscaper.Replace(f.name)
				for _, end := range segmentEnds(rest, false) {
					seg := rest[:end]
					if seg != name && (exact || !strings.EqualFold(seg, name)) {
						continue
					}
					for _, sub := range d.walk(f.typ, skipDot(off+end, len(d.path))) {
						got.add(append([]string{f.name}, sub...))
					}
				}
			}
			if len(got) > 0 {
				break
			}
		}
	case reflect.Slice, reflect.Array:
		n := 0
		for n < len(rest) && '0' <= rest[n] && rest[n] <= '9' {
			n++
		}
		if n > 0 && (n == len(rest) || rest[n] == '.') {
			for _, sub := range d.walk(t.Elem(), skipDot(off+n, len(d.path))) {
				got.add(sub)
			}
		}
	case reflect.Map:
		for _, end := range segmentEnds(rest, true) {
			for _, sub := range d.walk(t.Elem(), skipDot(off+end, len(d.path))) {
				got.add(sub)
			}
		}
	}
	d.memo[state] = got
	return got
}

// segmentEnds are the places a segment of rest can end: at a dot, or at the end of rest. A map key may
// be empty, so it may end at 0; a name cannot.
func segmentEnds(rest string, empty bool) []int {
	var ends []int
	for i := 0; i < len(rest); i++ {
		if rest[i] == '.' && (i > 0 || empty) {
			ends = append(ends, i)
		}
	}
	return append(ends, len(rest))
}

// skipDot is the offset after the dot at off, or off when there is none to skip (the end of the path).
func skipDot(off, end int) int {
	if off < end {
		return off + 1
	}
	return off
}

// pointerEscaper spells a name as a JSON Pointer token, as the dotted path of a method's error does.
var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

// jsonField is a struct field as encoding/json sees it: its name in the payload and its type.
type jsonField struct {
	name string
	typ  reflect.Type
}

// jsonFields lists the fields encoding/json reads into a struct: exported fields without `json:"-"`,
// named by their tag or their Go name, and the fields of an embedded struct without a tag name, which
// are promoted into the object (json v2 and json v1 spell those the same here: the promoted field's own
// name; see json_field_v1.go for what v1 reports). It does not apply Go's rule of which of two
// same-named fields wins: the walks try them all, and the name is the same. seen holds the embedded
// structs being listed, so a type that embeds a pointer to itself ends.
func jsonFields(t reflect.Type, seen []reflect.Type) []jsonField {
	var fields []jsonField
	seen = append(seen, t)
	for f := range t.Fields() {
		tag, hasTag := f.Tag.Lookup("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			if et := deref(f.Type); et.Kind() == reflect.Struct {
				if !slices.Contains(seen, et) {
					fields = append(fields, jsonFields(et, seen)...)
				}
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if !hasTag || name == "" {
			name = f.Name
		}
		fields = append(fields, jsonField{name: name, typ: f.Type})
	}
	return fields
}
