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
// never quotes the payload. The reason "Wrong type" is a value of a type the Go type cannot hold, with
// the pair "field", the path of struct field names (never a map key or a slice index, which are
// payload); "Malformed JSON" is every other decode error, such as a syntax error, truncated input or an
// empty body.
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
// "field" pair is not the error's Field as it is: json v1 and json v2 spell it differently (v2's is the
// payload's own path), so typeFieldPath gives the type's names on both.
func decodeFault(topic string, typ reflect.Type, err error) error {
	typeName := typ.String()
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if field := typeFieldPath(typ, typeErr.Field); field != "" {
			return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType, "field", field)
		}
		return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType)
	}
	return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonMalformedJSON)
}
