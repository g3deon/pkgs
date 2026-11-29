package fault

import (
	"errors"
	"maps"
)

// walk visits err and then what it wraps, depth first, through Unwrap() error and Unwrap() []error,
// until visit returns true. It reports whether visit did, which is how a search stops at the first
// match. errors.Is and errors.As cannot be used for this: they match on equality or type, and a
// code match here is by kind as well.
func walk(err error, visit func(error) bool) bool {
	if err == nil {
		return false
	}
	if visit(err) {
		return true
	}
	switch u := err.(type) {
	case interface{ Unwrap() error }:
		return walk(u.Unwrap(), visit)
	case interface{ Unwrap() []error }:
		for _, inner := range u.Unwrap() {
			if walk(inner, visit) {
				return true
			}
		}
	}
	return false
}

// Is reports whether any fault in err's chain has the code. A kind matches every module code of that
// kind. A plain error matches nothing, not even Internal: Is answers "was this reported as a fault
// with that code", where CodeOf answers "what do I treat it as".
func Is(err error, code Code) bool {
	return walk(err, func(e error) bool {
		f, ok := e.(*faultError)
		return ok && (f.code == code || f.code.Kind() == code)
	})
}

// CodeOf is the code of the outermost fault in err's chain, Internal when err is not a fault, and
// the zero Code when err is nil.
func CodeOf(err error) Code {
	if err == nil {
		return Code{}
	}
	if f := outermost(err); f != nil {
		return f.code
	}
	return Internal
}

// Expected reports whether the caller caused the failure err describes; a plain error never is.
func Expected(err error) bool {
	return CodeOf(err).Expected()
}

// FieldsOf is a copy of the first Fields in err's chain, or nil when there is none; the copy keeps a
// reader from changing what the next one sees.
func FieldsOf(err error) Fields {
	var found Fields
	walk(err, func(e error) bool {
		f, ok := e.(Fields)
		if ok {
			found = maps.Clone(f)
		}
		return ok
	})
	return found
}

// MetadataOf is a copy of the outermost fault's metadata, or nil when it has none. Faults further
// in the chain are not looked at: their metadata was meant for whoever handled them there.
func MetadataOf(err error) Metadata {
	f := outermost(err)
	if f == nil {
		return nil
	}
	return maps.Clone(f.metadata)
}

func outermost(err error) *faultError {
	var f *faultError
	if errors.As(err, &f) {
		return f
	}
	return nil
}
