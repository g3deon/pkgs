package httpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"reflect"
	"strconv"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

// Bounds on client-chosen text that reaches a log line or a fault.
const (
	maxFieldBytes = 64
	// maxMaskBytes keeps fieldmask's fault, which lists every bad path, as small as the request.
	maxMaskBytes = 1024
)

const (
	bodyKey = "body"
	// unknownFieldPrefix is encoding/json's text for DisallowUnknownFields: the error has no type to
	// match, and the name it quotes is the only place the decoder says which field it was.
	unknownFieldPrefix = "json: unknown field "
)

// Decode reads the body, a JSON value, into v, which must be a non-nil pointer. It is strict: the
// media type must be application/json (its parameters are ignored, even malformed ones), at most
// Config.BodyLimit bytes are read, unknown fields are refused and only whitespace may follow the value.
// A body that is the value null is as empty as no body at all, so a handler never gets an empty
// request. Every refusal is ErrInvalidBody with one entry in Fields; no value of the body is ever put
// in an error, because a body may hold what must not be logged.
//
// A key that repeats is not refused: encoding/json keeps the last one.
//
// A value of the wrong type is Fields{"<path>": "Wrong type"}, where the path is the type's own names (the
// name in the json tag, or the Go field's) from the body to the value, joined by dots ("ship.city") and cut
// to 64 bytes. It is never the client's spelling (a "SHIP" is "ship"), a map key or a slice index, which are
// the client's: on json v2 it is built from the type, and on json v1 it is the decoder's own Field, which
// holds only the type's names (but the Field that a type's own UnmarshalJSON returns is passed on, with the
// path of the holder in front of it, as the method wrote it). The key is "body" when no struct field is on the
// path (the wrong value is the body itself, or an element of a slice or a map whose type is not a
// struct) and when the path cannot be matched to the type exactly, which is never guessed. Where a
// field's type decodes itself, with its own UnmarshalJSON or UnmarshalText, and fails with a
// *json.UnmarshalTypeError, json v1 (Go 1.26, or GOEXPERIMENT=nojsonv2) adds the error's own path to the
// field's ("premium.amountMinor" for a currency.Amount); json v2 (Go 1.27's default) adds it only when
// it reads over the type's exported fields in exactly one way and ends on the error's Type, up to 1024
// bytes, so a type that decodes through a shape of its own, such as currency.Amount, is named by the
// field that holds it ("premium"). An embedded struct's field is named by its own name on json v2
// ("id") and with the embedded type's name in front of it on json v1 ("Base.id"). On json v2 a body
// with a wrong type is decoded a second time, so a type's UnmarshalJSON runs twice for it. The key is kept
// only when that second decode stopped on the fault the first one reported (the same Go type, at the same
// path, or inside a type that decodes itself, where a method's own Field is relative to the type): json
// v2 also refuses what json v1's options let pass (a name that folds to two fields, a `string` option on
// a slice or an interface, a struct with no exported field) and a stateful UnmarshalJSON may answer
// differently the second time, so it can stop on another member, and then the key is "body". On Go 1.26
// built with GOEXPERIMENT=jsonv2 the key is always "body".
//
// A fault that a field's own UnmarshalJSON or UnmarshalText returns is passed on as it is, so a
// domain type may validate itself. encoding/json matches names without regard to case, so a name
// that differs from a field's only in case is not unknown.
func (c *Ctx) Decode(v any) error {
	if rv := reflect.ValueOf(v); rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fault.New(ErrEncoding, "type", fmt.Sprintf("%T", v))
	}
	if mediaType(c.x.header("Content-Type")) != "application/json" {
		return invalidBody("Expected application/json")
	}
	dec := json.NewDecoder(c.x.body(c.bodyLimit))
	// The value is read whole first: decoding straight into v would leave it untouched for null, which
	// is how an empty request would reach the handler.
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return c.decodeFailure(err, nil, nil)
	}
	if string(raw) == "null" {
		return invalidBody("Required")
	}
	into := json.NewDecoder(bytes.NewReader(raw))
	into.DisallowUnknownFields()
	if err := into.Decode(v); err != nil {
		return c.decodeFailure(err, raw, reflect.TypeOf(v).Elem())
	}
	// A second read must find the end: the limit holds for what follows the value too.
	var extra json.RawMessage
	switch err := dec.Decode(&extra); {
	case err == io.EOF:
		return nil
	case c.x.bodyExceeded():
		return c.tooLarge()
	}
	return invalidBody("Trailing data")
}

// mediaType is the Content-Type's media type, lowercase. A parameter that does not parse (charset=)
// makes mime.ParseMediaType refuse the whole header, so the text before the first ";" is used: only
// the type decides, as the parameters are ignored.
func mediaType(contentType string) string {
	if media, _, err := mime.ParseMediaType(contentType); err == nil {
		return media
	}
	media, _, _ := strings.Cut(contentType, ";")
	return strings.ToLower(strings.TrimSpace(media))
}

// decodeFailure turns what encoding/json reports into one entry of Fields, never carrying the
// error's own text: a syntax error quotes a byte of the body and a type error can quote a value. The key
// of a wrong type is built from typ, the type decoded into, and raw, the body (see typeFieldPath), and
// is the whole body when no key can be built exactly.
func (c *Ctx) decodeFailure(err error, raw []byte, typ reflect.Type) error {
	var typeErr *json.UnmarshalTypeError
	switch {
	// First: a body cut at the limit can fail in any way, and the size is what the client can act on.
	case c.x.bodyExceeded():
		return c.tooLarge()
	case fault.Is(err, fault.CodeOf(err)):
		return err
	case errors.Is(err, io.EOF):
		return invalidBody("Required")
	case errors.As(err, &typeErr):
		return invalidField(cut(fieldOrBody(typeFieldPath(typ, raw, typeErr)), maxFieldBytes), "Wrong type")
	case strings.HasPrefix(err.Error(), unknownFieldPrefix):
		name := strings.TrimPrefix(err.Error(), unknownFieldPrefix)
		if unquoted, uerr := strconv.Unquote(name); uerr == nil {
			name = unquoted
		}
		return invalidBody("Unknown field", "field", cut(name, maxFieldBytes))
	}
	// A syntax error, a cut-short value, or a plain error from a custom unmarshaler: the client sent
	// something the type cannot hold, and the cause may quote it.
	return invalidBody("Malformed JSON")
}

func (c *Ctx) tooLarge() error {
	return invalidBody("Too large", fault.Metadata{"maxBytes": strconv.FormatInt(c.bodyLimit, 10)})
}

// fieldOrBody names the whole body when the wrong value is the body itself, or when no key can be built
// exactly.
func fieldOrBody(field string) string {
	if field == "" {
		return bodyKey
	}
	return field
}

func invalidBody(reason string, args ...any) error {
	return invalidField(bodyKey, reason, args...)
}

func invalidField(field, reason string, args ...any) error {
	return fault.Wrap(fault.Fields{field: reason}, ErrInvalidBody, args...)
}

// QueryInt is the query parameter as an integer; def when it is absent or empty. Ranges are the
// use case's to check.
func (c *Ctx) QueryInt(name string, def int) (int, error) {
	raw := c.Query(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		// Not wrapped: the error's text quotes the client's value.
		return 0, fault.Wrap(fault.Fields{name: "Not an integer"}, ErrInvalidParameter)
	}
	return n, nil
}

// UpdateMask reads the updateMask query parameter, the paths a PATCH changes, and applies it to v,
// a pointer to the struct Decode just filled: every field the mask does not name is zeroed, so v
// holds only what the client asked to change. It returns the mask, so the handler or a use case can
// ask Covers.
//
// A path under a nil pointer is covered and still leaves the pointer nil: the client asked to set
// it and sent no parent, which in AIP-134 means "clear it". A PATCH request type nests value structs
// (Bill address) so the parent is always there and reads as the clear; a pointer is for the type where
// "absent" must differ from "empty", and its handler checks for nil before reading under it.
func (c *Ctx) UpdateMask(v any) (fieldmask.Mask, error) {
	const param = "updateMask"
	raw := c.Query(param)
	// Before parsing, so the mask's own fault, which lists every bad path, is bounded.
	if len(raw) > maxMaskBytes {
		return fieldmask.Mask{}, fault.Wrap(fault.Fields{param: "Too long"}, ErrInvalidParameter)
	}
	mask, err := fieldmask.Parse(raw)
	if err != nil {
		return fieldmask.Mask{}, err
	}
	if mask.IsEmpty() {
		return fieldmask.Mask{}, fault.Wrap(fault.Fields{param: "Required"}, ErrInvalidParameter)
	}
	if err := mask.Keep(v); err != nil {
		return fieldmask.Mask{}, err
	}
	return mask, nil
}
