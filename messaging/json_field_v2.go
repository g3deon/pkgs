//go:build goexperiment.jsonv2

package messaging

import (
	"reflect"
	"slices"
	"strings"
)

// maxFieldPath is the longest decoder path read: a path of struct fields is short, and a longer one is
// a payload built to make the matching slow.
const maxFieldPath = 1024

// typeFieldPath is the "field" pair of a type error, from the Go type. On json v2 (encoding/json's
// default since Go 1.27) the error's Field is the payload's own path: its spelling of each name, every
// slice index and every map key, joined by dots and escaped as a JSON Pointer ("~" as "~0", "/" as "~1").
// That is payload, and the pair never holds it, so the path is walked again over t: each object member
// is matched to a struct field (exactly, else ignoring case, as encoding/json does) and replaced by the
// name in its json tag (or the Go name), and a slice index or a map key is dropped, since it names no
// field. A path that cannot be matched, or that names no struct field at all, is "" and the pair is left
// out: a missing pair is safe, a guessed one could hold a map key.
func typeFieldPath(t reflect.Type, field string) string {
	if field == "" || len(field) > maxFieldPath {
		return ""
	}
	w := pathWalker{path: field, dead: map[walkState]struct{}{}}
	names, ok := w.walk(t, 0)
	if !ok {
		return ""
	}
	return strings.Join(names, ".")
}

// walkState is a place in the walk: a type and an offset into the path.
type walkState struct {
	t   reflect.Type
	off int
}

// pathWalker matches path against a type. A map key or a JSON name may hold a dot, so every place a
// segment can end is tried; dead remembers the states that matched nothing, which keeps that polynomial.
type pathWalker struct {
	path string
	dead map[walkState]struct{}
}

// walk matches path[off:] against t and returns the names of the struct fields it crosses.
func (w *pathWalker) walk(t reflect.Type, off int) ([]string, bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if off >= len(w.path) {
		return nil, true
	}
	state := walkState{t, off}
	if _, ok := w.dead[state]; ok {
		return nil, false
	}
	rest := w.path[off:]
	switch t.Kind() {
	case reflect.Struct:
		for _, exact := range [...]bool{true, false} {
			for _, f := range jsonFields(t, nil) {
				n, ok := segmentLen(rest, f.name, exact)
				if !ok {
					continue
				}
				if names, ok := w.walk(f.typ, skipDot(off+n, len(w.path))); ok {
					return append([]string{f.name}, names...), true
				}
			}
		}
	case reflect.Slice, reflect.Array:
		// An index is digits and nothing else.
		n := 0
		for n < len(rest) && '0' <= rest[n] && rest[n] <= '9' {
			n++
		}
		if n > 0 && (n == len(rest) || rest[n] == '.') {
			if names, ok := w.walk(t.Elem(), skipDot(off+n, len(w.path))); ok {
				return names, true
			}
		}
	case reflect.Map:
		// A key is any text up to a dot or the end of the path (it may be empty).
		for n := 0; n <= len(rest); n++ {
			if n < len(rest) && rest[n] != '.' {
				continue
			}
			if names, ok := w.walk(t.Elem(), skipDot(off+n, len(w.path))); ok {
				return names, true
			}
		}
	}
	w.dead[state] = struct{}{}
	return nil, false
}

// skipDot is the offset after the dot at off, or off when there is none to skip (the end of the path).
func skipDot(off, end int) int {
	if off < end {
		return off + 1
	}
	return off
}

// segmentLen reports whether rest starts with name as a whole segment (the name as a JSON Pointer token,
// then a dot or the end), exactly or, when exact is false, ignoring case, and gives the segment's length.
func segmentLen(rest, name string, exact bool) (int, bool) {
	name = pointerEscaper.Replace(name)
	if len(rest) < len(name) || (len(rest) > len(name) && rest[len(name)] != '.') {
		return 0, false
	}
	head := rest[:len(name)]
	if head != name && (exact || !strings.EqualFold(head, name)) {
		return 0, false
	}
	return len(name), true
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

// jsonField is a struct field as encoding/json sees it: its name in the payload and its type.
type jsonField struct {
	name string
	typ  reflect.Type
}

// jsonFields lists the fields encoding/json reads into a struct: exported fields without `json:"-"`,
// named by their tag or their Go name, and the fields of an embedded struct without a tag name, which
// are promoted into the object. It does not apply Go's rule of which of two same-named fields wins:
// walk tries them all, and the name is the same. seen holds the embedded structs being listed, so a
// type that embeds a pointer to itself ends.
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
			et := f.Type
			for et.Kind() == reflect.Pointer {
				et = et.Elem()
			}
			if et.Kind() == reflect.Struct {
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
