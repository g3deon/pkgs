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
// the rest.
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
	documentTag string
	// leaves and sections are the document key paths taken so far, by the fields' leaves and by the
	// levels above them.
	leaves, sections map[string]bool
	fields           []field
	seen             map[string]bool // the variables taken so far
	// stack holds the struct types being walked: a type that contains itself would otherwise
	// recurse until the program dies, which no recover can stop.
	stack []reflect.Type
}

func collect(t reflect.Type, o *options) ([]field, error) {
	w := walker{prefix: o.prefix, envTagsOnly: o.envTagsOnly, documentTag: o.documentTag,
		seen: map[string]bool{}, leaves: map[string]bool{}, sections: map[string]bool{}}
	if err := w.walk(t, scope{keyed: o.documentTag != ""}, "", nil); err != nil {
		return nil, err
	}
	return w.fields, nil
}

// scope is where a struct sits: the parent segments of its fields' derived names and of their
// document keys. keyed is false below a struct the document tag leaves out, so its fields have no
// key.
type scope struct {
	names []string
	key   []string
	keyed bool
}

// walk adds the settings of the struct type t. in says where t's fields' names and keys start;
// path and index say where t sits in the target.
func (w *walker) walk(t reflect.Type, in scope, path string, index []int) error {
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
		docName, omitted := w.documentName(sf)
		hasKey := docName != "" && !omitted
		// A tag that asks for a value on a struct that is walked, or on a field with no source, would
		// never be read: a forgotten env tag must fail the load, not pass as an empty setting.
		hasSettingTag := hasTag(sf.Tag, "required", "default", "options")
		if nested && hasSettingTag {
			return fault.New(ErrUnsupportedType, "field", fieldPath, "type", sf.Type.String())
		}
		if nested {
			child := in
			// An embedded struct is a mixin unless its tag names it, as in encoding/json.
			if !sf.Anonymous || tagNames(envTag, jsonTag) {
				child.names = append(slices.Clone(in.names), segment)
			}
			// A struct the document tag does not name adds no level; one it leaves out ("-") hides
			// its fields from the document, as the decoder would.
			if hasKey {
				child.key = append(slices.Clone(in.key), docName)
			} else if omitted {
				child.keyed = false
			}
			if err := w.walk(structType, child, fieldPath, fieldIndex); err != nil {
				return err
			}
			continue
		}

		variable := envTag
		if variable == "" && !w.envTagsOnly {
			variable = w.derive(append(slices.Clone(in.names), segment))
		}
		var key []string
		if hasKey && in.keyed {
			key = append(slices.Clone(in.key), docName)
		}
		if variable == "" && key == nil {
			if hasSettingTag {
				return fault.New(ErrUnsupportedType, "field", fieldPath, "type", sf.Type.String())
			}
			continue
		}
		// Refused on every Load, given a value or not: a struct bug should not wait for production's
		// variables to show.
		if !supported(sf.Type) {
			return fault.New(ErrUnsupportedType, "field", fieldPath, "type", sf.Type.String())
		}
		// A setting has one home: two fields on one variable would share a value unseen.
		if variable != "" {
			if w.seen[variable] {
				return fault.New(ErrUnsupportedType, "field", fieldPath, "variable", variable)
			}
			w.seen[variable] = true
		}
		if key != nil {
			if err := w.claimKey(key, fieldPath); err != nil {
				return err
			}
		}
		w.fields = append(w.fields, field{
			variable: variable,
			key:      key,
			path:     fieldPath,
			index:    fieldIndex,
			typ:      sf.Type,
			tag:      sf.Tag,
		})
	}
	return nil
}

func hasTag(tag reflect.StructTag, names ...string) bool {
	for _, name := range names {
		if _, ok := tag.Lookup(name); ok {
			return true
		}
	}
	return false
}

// documentName is the name in the field's document tag, without its options; empty when the
// field has none. omitted is true for a bare dash, which the document never holds ("-," is the
// name "-", as in yaml).
func (w *walker) documentName(sf reflect.StructField) (name string, omitted bool) {
	if w.documentTag == "" {
		return "", false
	}
	tag := sf.Tag.Get(w.documentTag)
	if tag == "-" {
		return "", true
	}
	name, _, _ = strings.Cut(tag, ",")
	return name, false
}

// claimKey gives a leaf its key, which has one home as a variable does: two fields on one key, or
// a leaf on a key that is another field's section, would read each other's values unseen.
func (w *walker) claimKey(key []string, path string) error {
	taken := func() error {
		return fault.New(ErrUnsupportedType, "field", path, "key", strings.Join(key, "."))
	}
	for i := 1; i < len(key); i++ {
		if w.leaves[strings.Join(key[:i], "\x00")] {
			return taken()
		}
	}
	full := strings.Join(key, "\x00")
	if w.leaves[full] || w.sections[full] {
		return taken()
	}
	w.leaves[full] = true
	for i := 1; i < len(key); i++ {
		w.sections[strings.Join(key[:i], "\x00")] = true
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
