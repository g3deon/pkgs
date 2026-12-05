//go:build goexperiment.jsonv2 && !go1.27

package messaging

import (
	"encoding/json"
	"reflect"
)

// typeFieldPath is the "field" pair of a type error on Go 1.26 built with GOEXPERIMENT=jsonv2: its
// encoding/json reports json v2's raw path (map keys, slice indexes and the payload's spelling), and
// the API that json_field_v2.go reads the type's own path with is Go 1.27's, so the pair is left out
// there. A missing pair is safe; the raw path would not be.
func typeFieldPath(reflect.Type, []byte, *json.UnmarshalTypeError) string { return "" }
