//go:build !goexperiment.jsonv2

package messaging

import "reflect"

// typeFieldPath is the "field" pair of a type error. On json v1 encoding/json already reports the path
// of the type's own JSON names, with no map key and no slice index, so it is used as it is.
func typeFieldPath(_ reflect.Type, field string) string { return field }
