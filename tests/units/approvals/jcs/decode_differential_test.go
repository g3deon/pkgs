package jcs_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// A differential test of the name check against encoding/json itself, whichever toolchain runs it. Struct
// types are generated with reflect.StructOf from ordinary tags (plain, case variants, "-", "-,",
// omitempty, omitzero, embeds of any depth, embeds reached twice, embedded pointers), and for each one:
//
//   - every name Decode accepts fills exactly the field whose JSON name it is: after Decode the target
//     marshals back to the document, so encoding/json writes under the name Decode was given the field it
//     was read into (a reading that put the member into another field, which json v2 did for tags v1
//     ignores, would write another name);
//   - every name encoding/json writes for a filled value is accepted, and reads back to the same document.
//
// The seed is fixed, so a failure names a type that can be rebuilt.

const differentialTypes = 4000

var (
	diffGoNames  = []string{"A", "B", "X", "Y", "Name", "NAME", "Kind"}
	diffTagNames = []string{"x", "X", "y", "name", "Name", "kind", "Kind", "a-b", "A", "Tag Name!", "é1"}
)

type diffGen struct {
	rng  *rand.Rand
	pool []reflect.Type // struct types made so far, embedded again later to reach one type by two paths
	wrap int
}

func (g *diffGen) pick(names []string) string { return names[g.rng.IntN(len(names))] }

// tag returns a json tag for a field: no tag half of the time, else a name, "-", "-," or options.
func (g *diffGen) tag() reflect.StructTag {
	switch g.rng.IntN(14) {
	case 0, 1, 2, 3, 4, 5, 6:
		return ""
	case 7, 8, 9:
		return reflect.StructTag(`json:"` + g.pick(diffTagNames) + `"`)
	case 10:
		return `json:"-"`
	case 11:
		return `json:"-,"`
	case 12:
		return reflect.StructTag(`json:"` + g.pick(append(diffTagNames, "")) + `,omitempty"`)
	default:
		return reflect.StructTag(`json:"` + g.pick(append(diffTagNames, "")) + `,omitzero"`)
	}
}

// embedTag is a tag for an embedded field: mostly none (it is promoted), sometimes a name (it is a field).
func (g *diffGen) embedTag() reflect.StructTag {
	switch g.rng.IntN(10) {
	case 0:
		return reflect.StructTag(`json:"` + g.pick(diffTagNames) + `"`)
	case 1:
		return `json:"-"`
	case 2:
		return `json:",omitempty"`
	}
	return ""
}

func (g *diffGen) structType(depth int) reflect.Type {
	n := 1 + g.rng.IntN(4)
	var fields []reflect.StructField
	usedNames := map[string]bool{}
	usedTypes := map[reflect.Type]bool{}
	for i := range n {
		if depth < 3 && g.rng.IntN(3) == 0 {
			sub := g.subType(depth + 1)
			if usedTypes[sub] {
				sub = g.wrapped(sub)
			}
			usedTypes[sub] = true
			ft := sub
			if g.rng.IntN(4) == 0 {
				ft = reflect.PointerTo(sub)
			}
			fields = append(fields, reflect.StructField{Name: fmt.Sprintf("E%d", i), Type: ft, Anonymous: true, Tag: g.embedTag()})
			continue
		}
		name := g.pick(diffGoNames)
		for usedNames[name] {
			name = fmt.Sprintf("%s%d", g.pick(diffGoNames), g.rng.IntN(100))
		}
		usedNames[name] = true
		fields = append(fields, reflect.StructField{Name: name, Type: reflect.TypeFor[string](), Tag: g.tag()})
	}
	t := reflect.StructOf(fields)
	g.pool = append(g.pool, t)
	return t
}

// subType is a struct to embed: often one made before, so the same type is reached by two paths.
func (g *diffGen) subType(depth int) reflect.Type {
	if len(g.pool) > 0 && g.rng.IntN(2) == 0 {
		return g.pool[g.rng.IntN(len(g.pool))]
	}
	return g.structType(depth)
}

// wrapped returns a new struct type that embeds t beside a field json ignores, so t is reached by one
// more path at the same level while the two embedded types differ.
func (g *diffGen) wrapped(t reflect.Type) reflect.Type {
	g.wrap++
	return reflect.StructOf([]reflect.StructField{
		{Name: "Inner", Type: t, Anonymous: true},
		{Name: fmt.Sprintf("W%d", g.wrap), Type: reflect.TypeFor[string](), Tag: `json:"-"`},
	})
}

// diffNames collects every name a document could use for t: Go names, tag names, their case variants.
func diffNames(t reflect.Type, into map[string]bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := range t.NumField() {
		f := t.Field(i)
		tagName, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		for _, n := range []string{f.Name, tagName} {
			if n == "" || n == "-" && f.Tag.Get("json") == "-" {
				continue
			}
			into[n] = true
			into[strings.ToUpper(n)] = true
			into[strings.ToLower(n)] = true
			if n[0] >= 0x80 {
				continue
			}
			into[strings.ToUpper(n[:1])+n[1:]] = true
			into[strings.ToLower(n[:1])+n[1:]] = true
		}
		diffNames(f.Type, into)
	}
	into["-"] = true
}

// fillAll sets every string of v to "v", allocating embedded pointers.
func fillAll(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("v")
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		fillAll(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			fillAll(v.Field(i))
		}
	}
}

// written returns the names encoding/json writes for v and what it wrote them as.
func written(t *testing.T, v any) (names []string, doc []byte) {
	t.Helper()
	doc, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal(%T): %v", v, err)
	}
	var flat map[string]any
	if err := json.Unmarshal(doc, &flat); err != nil {
		t.Fatalf("Unmarshal(%s): %v", doc, err)
	}
	for k := range flat {
		names = append(names, k)
	}
	return names, doc
}

func TestDecodeNames_DifferentialAgainstEncodingJSON(t *testing.T) {
	t.Parallel()
	g := &diffGen{rng: rand.New(rand.NewPCG(20261204, 1))}
	var accepted, refused, wrote int
	for n := range differentialTypes {
		typ := g.structType(0)
		desc := fmt.Sprintf("type #%d %v", n, typ)

		// The empty object always reads: a generated type is a valid target.
		if err := jcs.Decode([]byte(`{}`), maxBytes, reflect.New(typ).Interface()); err != nil {
			t.Fatalf("%s: Decode({}) error = %v", desc, err)
		}

		names := map[string]bool{}
		diffNames(typ, names)
		for name := range names {
			key, err := json.Marshal(name)
			if err != nil {
				t.Fatal(err)
			}
			doc := `{` + string(key) + `:"v"}`
			target := reflect.New(typ)
			if err := jcs.Decode([]byte(doc), maxBytes, target.Interface()); err != nil {
				refused++
				continue
			}
			accepted++
			got, back := written(t, target.Interface())
			// Whatever field Decode filled, encoding/json writes it under exactly the name of the member.
			var flat map[string]any
			if err := json.Unmarshal(back, &flat); err != nil {
				t.Fatalf("%s: Unmarshal(%s): %v", desc, back, err)
			}
			filled := 0
			for k, val := range flat {
				if s, _ := val.(string); s != "v" {
					continue
				}
				filled++
				if k != name {
					t.Fatalf("%s: Decode(%s) filled the field that encoding/json writes as %q (%s)", desc, doc, k, back)
				}
			}
			if filled != 1 {
				t.Fatalf("%s: Decode(%s) accepted it and filled %d fields (%s: %v)", desc, doc, filled, back, got)
			}
		}

		// Every name encoding/json writes is accepted and reads back to the same document.
		full := reflect.New(typ)
		fillAll(full)
		_, doc := written(t, full.Interface())
		again := reflect.New(typ)
		err := jcs.Decode(doc, maxBytes, again.Interface())
		if err != nil && strings.HasSuffix(err.Error(), " reason=Case-colliding name") {
			// Two written names that differ only in case: the reader refuses that document before the
			// name check, as it refuses every document with such a pair.
			continue
		}
		if err != nil {
			t.Fatalf("%s: Decode(%s), the names encoding/json writes, error = %v", desc, doc, err)
		}
		if _, back := written(t, again.Interface()); string(back) != string(doc) {
			t.Fatalf("%s: Decode(%s) then Marshal gave %s", desc, doc, back)
		}
		wrote++
	}
	if accepted < 5000 || refused < 5000 || wrote < differentialTypes/2 {
		t.Errorf("accepted=%d refused=%d wrote=%d: the generator no longer reaches both sides", accepted, refused, wrote)
	}
	t.Logf("%d types: %d names accepted, %d refused, %d documents of written names", differentialTypes, accepted, refused, wrote)
}
