package fieldmask

import (
	"fmt"
	"reflect"

	"go.g3deon.com/pkgs/fault"
)

const unknownField = "Unknown field"

// Check reports every path of the mask that names nothing in v's type: a field that does not exist,
// or a segment after a field a path cannot go through (a slice, a map, a scalar). v only gives the
// type, so Check((*T)(nil)) and Check(T{}) are the same, and a mask can be checked before there is a
// value. All the bad paths are in one 91601 fault, so a client fixes its request in one round.
//
// A v that is not a struct or a pointer to one is 91602, and a struct type with a field that cannot be
// named is 91603: bugs of the program, not of the client. An empty mask still gets its value's kind
// checked, but never describes the type, since nothing was asked of it. A type is described only
// where a path walks into it: a path that stops at a field does not describe the field's type.
//
// A valid mask allocates nothing once the types are cached, because Keep runs Check on every request.
func (m Mask) Check(v any) error {
	t, err := structType(v)
	if err != nil {
		return err
	}
	if m.IsEmpty() {
		return nil
	}
	d := describe(t)
	var u unknowns
	if err := checkNode(m.root, d, "", &u); err != nil || !u.found {
		return err
	}
	// Only a failure pays for the path strings: the walk is run again to name what it found.
	u.collect, u.fields = true, fault.Fields{}
	if err := checkNode(m.root, d, "", &u); err != nil {
		return err
	}
	return fault.Wrap(u.fields, ErrInvalidMask, "type", t.String())
}

// structType is v's struct type, looking through one pointer.
func structType(v any) (reflect.Type, error) {
	t := reflect.TypeOf(v)
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil, notStruct(v)
	}
	return t, nil
}

func notStruct(v any) error {
	return fault.New(ErrNotStruct, "type", fmt.Sprintf("%T", v))
}

// Keep zeroes every field of *v the mask does not name, for a v the caller owns, such as a request
// body just decoded: it changes what v points to, through pointers too. A field named whole is left,
// one named only by sub-paths is walked into (a nil pointer stays nil), and a field no path reaches
// is set to its zero value. Fields a path can never name (json:"-", unexported) are not touched.
//
// v must be a non-nil pointer to a struct (91602). The mask is checked first and v is left as it was
// when that fails. An empty mask keeps everything. Like Check, it allocates nothing once the types
// are cached.
func (m Mask) Keep(v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return notStruct(v)
	}
	if err := m.Check(v); err != nil || m.IsEmpty() {
		return err
	}
	sv := rv.Elem()
	keepNode(m.root, describe(sv.Type()), sv)
	return nil
}

// keepNode applies the children of n to the struct sv. Check has already passed, so a child that is
// not named whole has sub-paths, and its field is a struct or a pointer to one.
func keepNode(n *node, d *description, sv reflect.Value) {
	for _, f := range d.fields {
		child := n.children[f.name]
		switch {
		case child == nil:
			sv.Field(f.index).SetZero()
		case child.whole:
		default:
			fv := sv.Field(f.index)
			if fv.Kind() == reflect.Pointer {
				if fv.IsNil() {
					continue
				}
				fv = fv.Elem()
			}
			keepNode(child, describe(f.elem), fv)
		}
	}
}

// unknowns is what a walk finds. The first walk only learns whether anything is bad; the second one,
// with collect set, builds the paths.
type unknowns struct {
	found   bool
	collect bool
	fields  fault.Fields
}

// checkNode matches the children of n with d's fields, in the mask's sorted order. prefix is the path
// down to n, kept only when collecting, so a bad path is reported as the client wrote it. A 91603
// found further down wins over the client's bad paths: it is the program's bug, and the client could
// not fix it.
func checkNode(n *node, d *description, prefix string, u *unknowns) error {
	if d.err != nil {
		return d.err
	}
	for _, seg := range n.names {
		child := n.children[seg]
		path := ""
		if u.collect {
			path = prefix + seg
		}
		f, ok := d.byName[seg]
		switch {
		case !ok:
			markUnknown(child, path, u)
		case len(child.children) == 0:
		case f.elem == nil:
			// The field is real; only what a path wants beyond it is not.
			markBelow(child, path, u)
		default:
			if err := checkNode(child, describe(f.elem), path+".", u); err != nil {
				return err
			}
		}
	}
	return nil
}

// markUnknown records every path of the mask that ends at or under n, the node of an unknown path.
func markUnknown(n *node, path string, u *unknowns) {
	u.found = true
	if !u.collect {
		return
	}
	if n.whole {
		u.fields[path] = unknownField
	}
	markBelow(n, path, u)
}

// markBelow records the paths that end under n, leaving the one that ends at n alone.
func markBelow(n *node, path string, u *unknowns) {
	for _, seg := range n.names {
		if u.collect {
			markUnknown(n.children[seg], path+"."+seg, u)
		} else {
			u.found = true
			return
		}
	}
}
