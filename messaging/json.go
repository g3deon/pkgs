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
// because events grow by adding fields. The decode fault names the topic, the type and the reason
// (Malformed JSON or Wrong type, with the field's path for the latter), and never quotes the payload.
func JSON[T any](h func(ctx context.Context, msg Message, v T) error) Handler {
	typeName := reflect.TypeFor[T]().String()
	return func(ctx context.Context, msg Message) error {
		var v T
		if err := json.Unmarshal(msg.Body, &v); err != nil {
			return Permanent(decodeFault(msg.Topic, typeName, err))
		}
		return h(ctx, msg, v)
	}
}

// decodeFault turns encoding/json's error into a fault without wrapping it: a SyntaxError and an
// UnmarshalTypeError can quote a byte or a value of the payload, which never reaches an error.
func decodeFault(topic, typeName string, err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field == "" {
			return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType)
		}
		return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonWrongType, "field", typeErr.Field)
	}
	return fault.New(ErrDecode, "topic", topic, "type", typeName, "reason", reasonMalformedJSON)
}
