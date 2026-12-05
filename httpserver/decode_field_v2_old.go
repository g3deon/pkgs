//go:build goexperiment.jsonv2 && !go1.27

package httpserver

import (
	"encoding/json"
	"reflect"
)

// typeFieldPath is the key of Fields for a type error on Go 1.26 built with GOEXPERIMENT=jsonv2: its
// encoding/json reports json v2's raw path (map keys, slice indexes and the client's spelling), and the
// API that decode_field_v2.go reads the type's own path with is Go 1.27's, so the key is left out there
// (the answer names the body). A missing key is safe; the raw path would not be.
func typeFieldPath(reflect.Type, []byte, *json.UnmarshalTypeError) string { return "" }
