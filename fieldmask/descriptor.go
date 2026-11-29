package fieldmask

import (
	"reflect"
	"strings"
	"sync"

	"go.g3deon.com/pkgs/fault"
)

// field is one field a path can name.
type field struct {
	name  string
	index int
	// elem is the struct type a path goes on into (the field's type, or what it points to), nil when
	// the field ends every path that reaches it.
	elem reflect.Type
}

// description is what a mask needs to know about one struct type: the names of its fields, or why it
// cannot have any.
type description struct {
	fields []field
	byName map[string]field
	// err is the 91603 fault of a type that cannot be masked. It is cached with the rest, so a type
	// that is wrong costs one look, not one per request.
	err error
}

// descriptions caches one description per struct type for the life of the program. Two goroutines
// meeting a type for the first time may both build it; LoadOrStore keeps one of them.
var descriptions sync.Map // reflect.Type -> *description

// describe returns the description of struct type t. The first mask that meets a type pays for it.
func describe(t reflect.Type) *description {
	if d, ok := descriptions.Load(t); ok {
		return d.(*description)
	}
	d, _ := descriptions.LoadOrStore(t, describeStruct(t))
	return d.(*description)
}

// describeStruct looks at t's own fields and never at the types they hold: a type that contains
// itself would not end otherwise, and a type no mask reaches is nobody's concern. The order of the
// checks below is the order of the naming rules in the design.
func describeStruct(t reflect.Type) *description {
	d := &description{byName: make(map[string]field, t.NumField())}
	d.fields = make([]field, 0, t.NumField())
	for i := range t.NumField() {
		sf := t.Field(i)
		tag := sf.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")

		elem := sf.Type
		if elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		isStruct := elem.Kind() == reflect.Struct

		// An embedded struct with no json name is promoted by encoding/json, so a path made of JSON
		// names would disagree with the Go struct; refusing it is loud, guessing is not. An unexported
		// one is refused even with a name: reflect cannot set it, so Keep could neither clear it whole
		// nor make the struct a *struct points to.
		if sf.Anonymous && isStruct && (name == "" || !sf.IsExported()) {
			d.err = fault.New(ErrUnsupportedType, "type", t.String(), "field", sf.Name)
			return d
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		if _, taken := d.byName[name]; taken {
			// encoding/json drops both fields when both carry the name in a tag and keeps the tagged one
			// when only one does: either way a path could not say which field it means.
			d.err = fault.New(ErrUnsupportedType, "type", t.String(), "field", sf.Name)
			return d
		}
		f := field{name: name, index: i}
		if isStruct {
			f.elem = elem
		}
		d.fields = append(d.fields, f)
		d.byName[name] = f
	}
	return d
}
