//go:build !goexperiment.jsonv2

package httpserver

import (
	"encoding/json"
	"reflect"
)

// This file is for a toolchain whose encoding/json is json v1 (Go 1.26, or Go 1.27 with
// GOEXPERIMENT=nojsonv2: the build tag !goexperiment.jsonv2). decode_field_v2.go is for json v2. It splits
// on the behaviour, not on the tag's name: when Go retires the experiment the tag goes away, and this
// file would be built on json v2, putting its raw path (map keys and indices) into a key of Fields. The
// test TestDecode_WrongTypeKeyIsBuiltFromTheType fails then, so that toolchain bump cannot go unnoticed.

// typeFieldPath is the key of Fields for a type error. On json v1 encoding/json reports the path of names
// it took from the type, never from the payload: each struct member is the name of its field's json tag
// (or the Go name), and no map key and no slice index is in it, so it is used as it is. Two things in it
// are Go names that no payload holds: an embedded struct's field is reported with the embedded type's
// name in front ("Base.id", where json v2's path is "id"), and so is an unexported embedded struct's.
// The error of a type's own UnmarshalJSON has the path of the body in front of it, as json v1 adds it.
func typeFieldPath(_ reflect.Type, _ []byte, typeErr *json.UnmarshalTypeError) string {
	return typeErr.Field
}
