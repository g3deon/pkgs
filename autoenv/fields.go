package autoenv

import (
	"encoding"
	"reflect"
	"slices"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// field is one setting of the target: a leaf of the struct walk.
type field struct {
	variable string   // the variable's name; empty when the field has none
	key      []string // the document path; nil when the field has none
	path     string   // the Go path, as HTTP.Port
	index    []int    // from the root struct, through nested and embedded structs
	typ      reflect.Type
	tag      reflect.StructTag
}

// pairs are the failure's pairs that name the setting, in the documented order; the caller adds
// the rest. The key is nil until a document gives fields one.
func (f field) pairs(more ...any) []any {
	args := make([]any, 0, 8+len(more))
	if f.variable != "" {
		args = append(args, "variable", f.variable)
	}
	if f.key != nil {
		args = append(args, "key", strings.Join(f.key, "."))
	}
	args = append(args, "field", f.path)
	return append(args, more...)
}

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

// walker collects the fields of a struct type once per Load, so each layer is a lookup and not a
// reflection pass.
type walker struct {
	prefix      string
	envTagsOnly bool
	fields      []field
	seen        map[string]bool // the variables taken so far
	// stack holds the struct types being walked: a type that contains itself would otherwise
	// recurse until the program dies, which no recover can stop.
	stack []reflect.Type
}

func collect(t reflect.Type, o *options) ([]field, error) {
	w := walker{prefix: o.prefix, envTagsOnly: o.envTagsOnly, seen: map[string]bool{}}
	if err := w.walk(t, nil, "", nil); err != nil {
		return nil, err
	}
	return w.fields, nil
}

// walk adds the settings of the struct type t. names are the parent segments of derived names, path
// and index say where t sits in the target.
func (w *walker) walk(t reflect.Type, names []string, path string, index []int) error {
	if slices.Contains(w.stack, t) {
		return fault.New(ErrUnsupportedType, "field", path, "type", t.String())
	}
	w.stack = append(w.stack, t)
	defer func() { w.stack = w.stack[:len(w.stack)-1] }()

	for i := range t.NumField() {
		sf := t.Field(i)
		envTag := sf.Tag.Get("env")
		jsonTag := sf.Tag.Get("json")
		if envTag == "-" || envTag == "" && jsonTag == "-" {
			continue
		}

		structType := sf.Type
		pointer := structType.Kind() == reflect.Pointer
		if pointer {
			structType = structType.Elem()
		}
		nested := structType.Kind() == reflect.Struct && !reflect.PointerTo(structType).Implements(textUnmarshaler)

		// As encoding/json does, an unexported embedded struct is walked for its exported fields; an
		// unexported embedded pointer is not, since reflect cannot allocate through it.
		if !sf.IsExported() && !(sf.Anonymous && nested && !pointer) {
			continue
		}

		fieldPath := sf.Name
		if path != "" {
			fieldPath = path + "." + sf.Name
		}
		fieldIndex := append(slices.Clone(index), i)

		segment := segmentOf(sf, envTag, jsonTag)
		if nested {
			childNames := names
			// An embedded struct is a mixin unless its tag names it, as in encoding/json.
			if !sf.Anonymous || tagNames(envTag, jsonTag) {
				childNames = append(slices.Clone(names), segment)
			}
			if err := w.walk(structType, childNames, fieldPath, fieldIndex); err != nil {
				return err
			}
			continue
		}

		variable := envTag
		if variable == "" && !w.envTagsOnly {
			variable = w.derive(append(slices.Clone(names), segment))
		}
		if variable == "" {
			continue
		}
		// Refused on every Load, given a value or not: a struct bug should not wait for production's
		// variables to show.
		if !supported(sf.Type) {
			return fault.New(ErrUnsupportedType, "field", fieldPath, "type", sf.Type.String())
		}
		// A setting has one home: two fields on one variable would share a value unseen.
		if w.seen[variable] {
			return fault.New(ErrUnsupportedType, "field", fieldPath, "variable", variable)
		}
		w.seen[variable] = true
		w.fields = append(w.fields, field{
			variable: variable,
			path:     fieldPath,
			index:    fieldIndex,
			typ:      sf.Type,
			tag:      sf.Tag,
		})
	}
	return nil
}

// tagNames reports whether the tags give the field a name of its own; a json tag with only options
// (",omitempty") does not.
func tagNames(envTag, jsonTag string) bool {
	name, _, _ := strings.Cut(jsonTag, ",")
	return envTag != "" || name != ""
}

// segmentOf is the field's part of a derived name: its env tag as written (it names its children
// the way it names itself), else its json name or Go name in SNAKE_CASE.
func segmentOf(sf reflect.StructField, envTag, jsonTag string) string {
	if envTag != "" {
		return envTag
	}
	if name, _, _ := strings.Cut(jsonTag, ","); name != "" {
		return snakeCase(name)
	}
	return snakeCase(sf.Name)
}

// derive joins the segments and puts the prefix before them, all uppercase.
func (w *walker) derive(segments []string) string {
	if w.prefix != "" {
		segments = append([]string{w.prefix}, segments...)
	}
	return strings.ToUpper(strings.Join(segments, "_"))
}

// fieldValue is the field at index below root. A nil pointer on the way is allocated: the caller
// has a value for the field, and a *struct is only made when one of its fields gets one.
func fieldValue(root reflect.Value, index []int) reflect.Value {
	v := root
	for _, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	return v
}
