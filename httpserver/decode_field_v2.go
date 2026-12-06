//go:build goexperiment.jsonv2

package httpserver

import (
	"encoding/json"
	"reflect"
)

// typeFieldPath is the key of Fields for a type error on json v2 (Go 1.27's default, or Go 1.26 with
// GOEXPERIMENT=jsonv2): none, so the answer names the whole body ("body"). The Field of json v2's error is
// not a reliable path (it is the client's own, and what it points at is not always a value of the error's
// Type), so no field is named: a missing key is safe, a guessed one goes back to the client (lead engineer,
// 2026-12-05). decode_field_v1.go, built on json v1, gives the full path.
func typeFieldPath(reflect.Type, *json.UnmarshalTypeError) string { return "" }
