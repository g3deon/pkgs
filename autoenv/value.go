package autoenv

import "reflect"

// setValue puts text into v and reports whether it could. Only strings so far.
func setValue(v reflect.Value, text string) bool {
	if v.Kind() != reflect.String {
		return false
	}
	v.SetString(text)
	return true
}
