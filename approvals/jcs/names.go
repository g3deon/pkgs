package jcs

import (
	"reflect"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// checkNames walks the parsed document v beside the type t it is about to be decoded into, as
// checkTarget walks the type, and returns the reason to refuse it, "" when every object member that fills
// a struct field is named exactly as the field's JSON name. encoding/json matches a member to a field
// without regard to case (Unicode simple folding), so {"AMOUNTMINOR":1} would fill a field tagged
// "amountMinor" while a map reader or any reader that looks names up exactly sees no such name: two
// readings of one hashed document (security review I-1).
//
// The walk follows what encoding/json would fill: pointers are looked through, a struct's members are
// checked against its field set (see fieldsOf) and each member's value against the field's type, a
// slice's elements and a map's values against the element type. A map's keys are taken as they are: a
// map target never folds. It stops at an interface (encoding/json fills maps there, exact by
// construction) and at a type with its own UnmarshalJSON or UnmarshalText (its author's decoder). A
// value of another kind than the type expects ends the walk there: encoding/json refuses it afterwards.
//
// For a member that is not exactly one of the struct's names the order is fixed: if it matches a field
// without regard to case it is reasonNameNotExact, otherwise reasonNotDecodable (what
// DisallowUnknownFields would have said). The first such member in document order, depth first, decides.
// The recursion is as deep as the document, which Parse bounds.
func checkNames(v Value, t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		if hasDecoder(t.Elem()) {
			return ""
		}
		t = t.Elem()
	}
	if hasDecoder(t) {
		return ""
	}
	switch t.Kind() {
	case reflect.Slice:
		if v.kind != KindArray {
			return ""
		}
		for _, item := range v.items {
			if reason := checkNames(item, t.Elem()); reason != "" {
				return reason
			}
		}
	case reflect.Map:
		if v.kind != KindObject {
			return ""
		}
		for _, m := range v.members {
			if reason := checkNames(m.Value, t.Elem()); reason != "" {
				return reason
			}
		}
	case reflect.Struct:
		if v.kind != KindObject {
			return ""
		}
		fs := fieldsOf(t)
		for _, m := range v.members {
			ft, ok := fs.exact[m.Name]
			if !ok {
				if _, folded := fs.folded[foldName(m.Name)]; folded {
					return reasonNameNotExact
				}
				return reasonNotDecodable
			}
			if reason := checkNames(m.Value, ft); reason != "" {
				return reason
			}
		}
	}
	return ""
}

// nameSet is what encoding/json would match a member name against in one struct type.
type nameSet struct {
	exact  map[string]reflect.Type // the JSON name of each field that can be filled, and its type
	folded map[string]struct{}     // the same names folded, which is how encoding/json falls back
}

var nameSets sync.Map // reflect.Type -> *nameSet

// fieldsOf returns the name set of struct type t, computed once and kept for every later Decode.
func fieldsOf(t reflect.Type) *nameSet {
	if s, ok := nameSets.Load(t); ok {
		return s.(*nameSet)
	}
	s, _ := nameSets.LoadOrStore(t, newNameSet(t))
	return s.(*nameSet)
}

// jsonField is one candidate of encoding/json's typeFields, the names and depths that decide dominance.
type jsonField struct {
	name   string
	tagged bool
	index  []int
	typ    reflect.Type // the field's type as declared
	ft     reflect.Type // the same, one pointer looked through, as encoding/json explores embedded structs
}

// newNameSet follows encoding/json's typeFields: the tag's name if the json tag gives a valid one, else
// the Go field name; "-" and unexported non-embedded fields are out; an embedded struct (or pointer to
// one) with no name of its own contributes its fields one level deeper; among fields of one name the
// shallowest wins, at one depth a tagged one wins, and a name still ambiguous is dropped.
func newNameSet(t reflect.Type) *nameSet {
	var (
		current, next    []jsonField
		count, nextCount map[reflect.Type]int
		fields           []jsonField
		visited          = map[reflect.Type]bool{}
	)
	next = []jsonField{{typ: t, ft: t}}
	for len(next) > 0 {
		current, next = next, current[:0]
		count, nextCount = nextCount, map[reflect.Type]int{}
		for _, f := range current {
			if visited[f.ft] {
				continue
			}
			visited[f.ft] = true
			for i := 0; i < f.ft.NumField(); i++ {
				sf := f.ft.Field(i)
				if sf.Anonymous {
					et := sf.Type
					if et.Kind() == reflect.Pointer {
						et = et.Elem()
					}
					if !sf.IsExported() && et.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				// checkTarget has refused every tag whose name is not valid, so a name here is valid or empty.
				name, _, _ := strings.Cut(tag, ",")
				index := make([]int, len(f.index)+1)
				copy(index, f.index)
				index[len(f.index)] = i
				ft := sf.Type
				if ft.Name() == "" && ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if name != "" || !sf.Anonymous || ft.Kind() != reflect.Struct {
					tagged := name != ""
					if name == "" {
						name = sf.Name
					}
					fields = append(fields, jsonField{name: name, tagged: tagged, index: index, typ: sf.Type, ft: ft})
					if count[f.ft] > 1 {
						// A type reached twice at one level: its fields are ambiguous with themselves.
						fields = append(fields, fields[len(fields)-1])
					}
					continue
				}
				nextCount[ft]++
				if nextCount[ft] == 1 {
					next = append(next, jsonField{index: index, typ: ft, ft: ft})
				}
			}
		}
	}
	sort.Slice(fields, func(i, j int) bool {
		x := fields
		if x[i].name != x[j].name {
			return x[i].name < x[j].name
		}
		if len(x[i].index) != len(x[j].index) {
			return len(x[i].index) < len(x[j].index)
		}
		if x[i].tagged != x[j].tagged {
			return x[i].tagged
		}
		return indexLess(x[i].index, x[j].index)
	})
	set := &nameSet{exact: map[string]reflect.Type{}, folded: map[string]struct{}{}}
	for i := 0; i < len(fields); {
		j := i + 1
		for j < len(fields) && fields[j].name == fields[i].name {
			j++
		}
		group := fields[i:j]
		i = j
		// The dominant field is the first, unless the next one is as shallow and as tagged: ambiguous.
		if len(group) > 1 && len(group[0].index) == len(group[1].index) && group[0].tagged == group[1].tagged {
			continue
		}
		set.exact[group[0].name] = group[0].typ
		set.folded[foldName(group[0].name)] = struct{}{}
	}
	return set
}

func indexLess(a, b []int) bool {
	for k := range a {
		if k >= len(b) {
			return false
		}
		if a[k] != b[k] {
			return a[k] < b[k]
		}
	}
	return len(a) < len(b)
}

// validTagName is encoding/json's isValidTag: letters, digits and a fixed set of punctuation.
func validTagName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		switch {
		case strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c):
		case !unicode.IsLetter(c) && !unicode.IsDigit(c):
			return false
		}
	}
	return true
}
