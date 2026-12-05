package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"go.g3deon.com/pkgs/fault"
)

// The reasons of a body that does not decode.
const (
	reasonMalformedJSON = "Malformed JSON"
	reasonWrongType     = "Wrong type"
)

// JSON adapts a handler of T: the body is decoded into a T first, and a body that does not decode is
// Permanent(ErrDecode), since the same bytes will never decode later. Unknown fields are accepted,
// because events grow by adding fields. The decode fault names the topic, the type and the reason, and
// never quotes the payload. The reason "Wrong type" is a value of a type the Go type cannot hold; on json
// v1 it has the pair "field", the full path of the type's own names (never a map key, a slice index or the
// payload's spelling), left out when no struct field is on the path. On json v2 no field is named: the
// fault carries no pair, because the decoder's Field is not a reliable path. "Malformed JSON" is every
// other decode error, such as a syntax error, truncated input or an empty body. json v1 and json v2 differ
// in the reason of a bad ",string" value, a number for a time.Time and a string for a json.Number, in a nil
// embedded pointer to an unexported struct and in a ",format:" tag option: see the package doc.
func JSON[T any](h func(ctx context.Context, msg Message, v T) error) Handler {
	typ := reflect.TypeFor[T]()
	return func(ctx context.Context, msg Message) error {
		var v T
		if err := json.Unmarshal(msg.Body, &v); err != nil {
			return Permanent(decodeFault(msg.Topic, typ, err))
		}
		return h(ctx, msg, v)
	}
}

// decodeFault turns encoding/json's error into a fault without wrapping it: a SyntaxError and an
// UnmarshalTypeError can quote a byte or a value of the payload, which never reaches an error. The
// "field" pair is typeFieldPath's: the decoder's own Field on json v1, and none on json v2.
func decodeFault(topic string, typ reflect.Type, err error) error {
	typeName := typ.String()
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if field := typeFieldPath(typ, typeErr); field != "" {
			return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType, "field", field)
		}
		return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType)
	}
	return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonMalformedJSON)
}
