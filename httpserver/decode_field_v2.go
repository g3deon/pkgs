//go:build goexperiment.jsonv2 && go1.27

package httpserver

// This file is for a toolchain whose encoding/json is json v2: Go 1.27's default (the build tags
// goexperiment.jsonv2 and go1.27). It and decode_field_v1.go split on that behaviour, not on the name of
// the tag: when Go retires the experiment the tag goes away, and decode_field_v1.go would be built on json
// v2, putting its raw path (map keys, indices, the client's spelling) into a key of Fields. The test
// TestDecode_WrongTypeKeyIsBuiltFromTheType fails then, so that toolchain bump cannot go unnoticed; the
// tags must then be rewritten.

import (
	"encoding"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// maxFieldPath is the longest dotted Field that is read: a path of struct fields is short, and a longer
// one is a payload built to make the matching slow.
const maxFieldPath = 1024

// maxDeref bounds the pointers followed from one type: a type such as `type P *P` never reaches a
// non-pointer, and is not a place any JSON decoder can reach either.
const maxDeref = 16

// typeFieldPath is the key of Fields for a type error: the path of the type's own names (the name in each
// json tag, or the Go name), from the body to the value, or "" when it is not exact by construction,
// / which leaves the key out (the caller names the whole body): a missing key is safe, and a guessed one
// goes back to the client.
//
// On json v2 the Field of the error encoding/json hands over is the payload's own path: its spelling of
// each name, every slice index and every map key, joined by dots (so a key with a dot is ambiguous; json
// v2's own source says so). It is read over the type, and it is used only when two things hold, so that
// no second decode is needed and no method runs twice:
//
//  1. No type reachable from typ decodes itself (see decodesAny). A method's own error has a Field
//     relative to its type, or invented, and the decoder passes it on, so only an error of json's own is
//     a path.
//  2. The Field reads over typ in exactly one way, and the reading ends on the error's Type (see
//     walker.dotted). A dot in a key or in a tag name can make a second reading, and then the Field says
//     nothing about which member failed.
func typeFieldPath(typ reflect.Type, typeErr *json.UnmarshalTypeError) string {
	if typ == nil || decodesAny(typ) {
		return ""
	}
	w := &walker{fieldsOf: map[reflect.Type][]jsonField{}}
	names, ok := w.dotted(typ, typeErr.Field, typeErr.Type)
	if !ok {
		return ""
	}
	return strings.Join(names, ".")
}

// selfDecoding caches decodesAny per type (reflect.Type to bool): a type's answer never changes and the
// handler asks it for every refused body. A sync.Map, as handlers run on many goroutines.
var selfDecoding sync.Map

var timeType = reflect.TypeFor[time.Time]()

// decodesAny reports whether a type reachable from t decodes itself: through pointers, slices, arrays,
// maps (keys too: json decodes a key with encoding.TextUnmarshaler) and struct fields, embedded ones
// included. A type that does has a method that decides the error and its Field.
func decodesAny(t reflect.Type) bool {
	if got, ok := selfDecoding.Load(t); ok {
		return got.(bool)
	}
	got := reaches(t, map[reflect.Type]bool{})
	selfDecoding.Store(t, got)
	return got
}

// reaches walks the type graph once: seen holds the types visited, so a type that refers to itself ends.
func reaches(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	// time.Time has UnmarshalJSON, but json v2 decodes it with its own arshaler, and its errors carry
	// json's own path (TestDecode_WrongTypeKeyOfATimeIsJSONsOwnPath pins it).
	if t == timeType {
		return false
	}
	if decodesItself(t) {
		return true
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return reaches(t.Elem(), seen)
	case reflect.Map:
		return reaches(t.Key(), seen) || reaches(t.Elem(), seen)
	case reflect.Struct:
		for _, f := range jsonFields(t, nil) {
			if reaches(f.typ, seen) {
				return true
			}
		}
	}
	return false
}

// decodesItself reports whether t, or a pointer to it, has a method json calls to decode it.
func decodesItself(t reflect.Type) bool {
	if t.Kind() == reflect.Interface {
		return false
	}
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		p.Implements(reflect.TypeFor[jsonv2.UnmarshalerFrom]()) ||
		p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}

// walkState is a place in a walk: a type and an offset into the path.
type walkState struct {
	t   reflect.Type
	off int
}

// walker matches a dotted Field against a type. fieldsOf caches jsonFields per type.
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

// dotted reads a dotted path over t, as the decoder's Field spells it (the payload's names, with a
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
	if off > len(d.path) { // past the end: every token is read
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

// skipDot is the offset after the dot at off. A dot that ends the path leaves an empty token to read (a
// map key that is empty), at the offset len(path); with no dot the path is read to its end, and the offset
// is past it: len(path)+1.
func skipDot(off, end int) int {
	if off < end {
		return off + 1
	}
	return end + 1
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
// name; see decode_field_v1.go for what v1 reports). It does not apply Go's rule of which of two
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
