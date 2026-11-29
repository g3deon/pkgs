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
// checked, but never describes the type, since nothing was asked of it.
func (m Mask) Check(v any) error {
	t, err := structType(v)
	if err != nil {
		return err
	}
	if m.IsEmpty() {
		return nil
	}
	var bad fault.Fields
	if err := checkNode(m.root, describe(t), "", &bad); err != nil {
		return err
	}
	return fault.Wrap(bad, ErrInvalidMask, "type", t.String())
}

// structType is v's struct type, looking through one pointer.
func structType(v any) (reflect.Type, error) {
	t := reflect.TypeOf(v)
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil, fault.New(ErrNotStruct, "type", fmt.Sprintf("%T", v))
	}
	return t, nil
}

// checkNode matches the children of n with d's fields. prefix is the path down to n, so a bad path is
// reported as the client wrote it. A 91603 found further down wins over the client's bad paths: it is
// the program's bug, and the client could not fix it.
func checkNode(n *node, d *description, prefix string, bad *fault.Fields) error {
	if d.err != nil {
		return d.err
	}
	for seg, child := range n.children {
		path := prefix + seg
		f, ok := d.byName[seg]
		if !ok {
			markUnknown(child, path, bad)
			continue
		}
		if len(child.children) == 0 {
			continue
		}
		if f.elem == nil {
			// The field is real; only what a path wants beyond it is not.
			markBelow(child, path, bad)
			continue
		}
		if err := checkNode(child, describe(f.elem), path+".", bad); err != nil {
			return err
		}
	}
	return nil
}

// markUnknown lists every path of the mask that ends at or under n, the node of an unknown path.
func markUnknown(n *node, path string, bad *fault.Fields) {
	if n.whole {
		if *bad == nil {
			*bad = fault.Fields{}
		}
		(*bad)[path] = unknownField
	}
	markBelow(n, path, bad)
}

// markBelow lists the paths that end under n, leaving the one that ends at n alone.
func markBelow(n *node, path string, bad *fault.Fields) {
	for seg, child := range n.children {
		markUnknown(child, path+"."+seg, bad)
	}
}
