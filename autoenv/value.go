package autoenv

import (
	"encoding"
	"reflect"
	"strconv"
	"strings"
	"time"
)

var (
	durationType = reflect.TypeFor[time.Duration]()
	byteType     = reflect.TypeFor[byte]()
)

// isText reports whether t reads itself from text: its pointer implements encoding.TextUnmarshaler.
// It is asked first everywhere, so a type may decide how its own text reads, even a slice type.
func isText(t reflect.Type) bool {
	return t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(textUnmarshaler)
}

// isScalar reports whether t is one text gives whole: the kinds strconv reads, time.Duration and
// the types that read themselves.
func isScalar(t reflect.Type) bool {
	if isText(t) {
		return true
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// indirect is t without its pointer, if it is one.
func indirect(t reflect.Type) reflect.Type {
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// isList reports whether text is split on commas for t, which is not a pointer.
func isList(t reflect.Type) bool {
	return !isText(t) && t.Kind() == reflect.Slice
}

// supported reports whether setValue can fill a field of type t: a scalar, a slice of scalars, or a
// pointer to either. Anything deeper is a mistake in the struct, not a setting. A []byte is refused
// because its text could mean numbers or characters.
func supported(t reflect.Type) bool {
	t = indirect(t)
	if isList(t) {
		return t.Elem() != byteType && isScalar(t.Elem())
	}
	return isScalar(t)
}

// setValue puts text into v and reports whether it could; v is left as it was when it could not.
// The reason is not returned, because a parser's error quotes the text and the text may be a
// secret.
func setValue(v reflect.Value, text string) bool {
	if v.Kind() == reflect.Pointer {
		p := reflect.New(v.Type().Elem())
		if !setValue(p.Elem(), text) {
			return false
		}
		v.Set(p)
		return true
	}
	if isText(v.Type()) {
		u, _ := v.Addr().Interface().(encoding.TextUnmarshaler)
		return u.UnmarshalText([]byte(text)) == nil
	}
	if v.Kind() == reflect.Slice {
		return setList(v, text)
	}
	return setScalar(v, text)
}

func setList(v reflect.Value, text string) bool {
	items := strings.Split(text, ",")
	list := reflect.MakeSlice(v.Type(), len(items), len(items))
	for i, item := range items {
		if !setValue(list.Index(i), strings.TrimSpace(item)) {
			return false
		}
	}
	v.Set(list)
	return true
}

func setScalar(v reflect.Value, text string) bool {
	switch {
	case v.Type() == durationType:
		d, err := time.ParseDuration(text)
		if err != nil {
			return false
		}
		v.SetInt(int64(d))
	case v.Kind() == reflect.String:
		v.SetString(text)
	case v.Kind() == reflect.Bool:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return false
		}
		v.SetBool(b)
	case v.CanInt():
		n, err := strconv.ParseInt(text, 10, v.Type().Bits())
		if err != nil {
			return false
		}
		v.SetInt(n)
	case v.CanUint():
		n, err := strconv.ParseUint(text, 10, v.Type().Bits())
		if err != nil {
			return false
		}
		v.SetUint(n)
	case v.CanFloat():
		f, err := strconv.ParseFloat(text, v.Type().Bits())
		if err != nil {
			return false
		}
		v.SetFloat(f)
	default:
		return false
	}
	return true
}
