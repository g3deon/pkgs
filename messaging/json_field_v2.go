//go:build goexperiment.jsonv2

package messaging

import (
	"encoding/json"
	"reflect"
)

// typeFieldPath is the "field" pair of a type error on json v2 (Go 1.27's default, or Go 1.26 with
// GOEXPERIMENT=jsonv2): none. The Field of json v2's error is not a reliable path (it is the payload's own,
// and what it points at is not always a value of the error's Type), so no field is named: a missing pair is
// safe, a guessed one could be a wrong field (lead engineer, 2026-12-05). json_field_v1.go, built on json v1,
// gives the full path.
func typeFieldPath(reflect.Type, *json.UnmarshalTypeError) string { return "" }
