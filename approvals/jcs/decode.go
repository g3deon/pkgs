package jcs

import (
	"bytes"
	"encoding"
	"encoding/json"
	"reflect"
	"strings"

	"go.g3deon.com/pkgs/approvals/internal/codes"
	"go.g3deon.com/pkgs/fault"
)

// The reasons of Decode that are not the parser's. A target the decoder cannot read faithfully is the
// caller's bug (ErrInvalidCall, argument=v) and says why in its own "reason" pair.
const (
	reasonNotDecodable  = "Not decodable"
	reasonNull          = "Null"
	reasonArrayTarget   = "Array target"
	reasonMapKey        = "Map key not a string"
	reasonInexact       = "Inexact number target"
	reasonStringOption  = "String option target"
	reasonNumberTarget  = "Number target"
	reasonPromoted      = "Promoted decoder"
	reasonMapKeyDecoder = "Map key decoder"
	reasonNameNotExact  = "Name not exact"
)

// Decode reads doc into v, which must be a non-nil pointer, only if Parse accepts it, and then with
// encoding/json's Decoder set to UseNumber and DisallowUnknownFields. An executor decodes the
// arguments it runs with this, from the bytes the verifier accepted: the reader already refused
// duplicate and case-colliding names, and Decode itself refuses a member name that is not exactly the
// name of the field it would fill, so encoding/json's own habits (last duplicate wins, names matched
// without regard to case) cannot give the executor another reading than the one hashed. More habits of
// encoding/json are closed, because each would hand the executor something other than what was hashed:
//
//   - a member name must be byte-equal to the JSON name of the struct field it fills ("Name not
//     exact", security review I-1): encoding/json matches names to fields without regard to case
//     (Unicode simple folding), so {"AMOUNTMINOR":999999} filled a field tagged "amountMinor" while a
//     map target, or any reader that looks names up exactly, saw no such name. The JSON name is the
//     tag's name if the json tag gives one, else the Go field name, and a field promoted from an
//     embedded struct follows encoding/json's dominance rules (the shallowest wins, at one depth a
//     tagged field wins, an ambiguous name is dropped). The check goes through struct fields, slice
//     elements, map values and pointers. A map target keeps every key as written, and an any field
//     receives maps with the document's own names, so neither is checked; nor is a type with its own
//     UnmarshalJSON or UnmarshalText, which reads its value as its author wrote it. A member that
//     matches a field only without regard to case is "Name not exact"; one that matches no field at
//     all is "Not decodable", as before; the first offending member in document order decides;
//   - a Go array (a fixed-size [N]T anywhere in the target, through pointers, structs, slices and
//     maps) is refused, because encoding/json drops the elements that do not fit and zeroes the ones
//     that are missing; use a slice. A type with its own UnmarshalJSON or UnmarshalText (uuid.UUID)
//     is not looked into: its decoder reads it, and is its author's to make faithful. A custom
//     decoder that calls encoding/json itself loses every guarantee listed here, unknown-field
//     refusal included. So does a json.RawMessage field: Decode fills it with the bytes of that
//     member, and decoding them later with encoding/json brings back its habits (unknown members
//     ignored, null accepted, a number read as float64), so decode those bytes with Decode too;
//   - a map whose key kind is not a string is refused, and so is a key type with its own
//     UnmarshalText ("Map key decoder"), which could read two members as one key;
//   - a struct embedding a type with its own UnmarshalJSON or UnmarshalText, directly, through a
//     pointer, an interface or a deeper embed, is refused ("Promoted decoder"): encoding/json would
//     call the promoted decoder for the whole struct and leave the other fields zero. Name the field
//     instead of embedding it;
//   - a float32, complex64 or complex128 anywhere in the target is refused ("Inexact number target"):
//     the reader accepts integers up to 2^53-1, which a float32 rounds (16777217 reads as 16777216);
//     float64 is exact over the whole range and stays;
//   - a struct field with the ",string" option is refused ("String option target"), and so is a
//     json.Number target ("Number target", an any still receives json.Number): either lets the
//     executor read text as a number, or a number as text, differently from what was hashed. A
//     []byte field has one reading per document: encoding/json reads a string as standard base64
//     (with padding), and the hashed text is that base64 text. It does not have one document per
//     value: "aGVs\nbG8=" (with an escaped line feed, which the base64 decoder skips) and
//     "aGVsbG9=" (non-zero trailing bits) both read as "hello", and [104,105] fills a []byte as well
//     as a base64 string does. The documents hash differently, so the person approved one of them:
//     compare decoded bytes, never assume the document was the usual spelling;
//   - null anywhere in the document is refused (ErrInvalidArgs, reason "Null"), because encoding/json
//     leaves a non-pointer field unchanged on null, so a value preset in the target would be run
//     without the person having seen it; absent means absent.
//
// The document is decoded into a fresh zero value of v's type and copied into *v only on success, so a
// refused document never leaves v half written, and *v's previous value is not a default: whatever
// the document does not name is zero.
//
// A refusal of the document is ErrInvalidArgs with a fixed reason: the parser's own, "Null", "Not
// decodable" when the document does not fit v (a member that matches no field), or "Name not exact" (a
// member that matches a field only without regard to case). encoding/json's text is never used, because it quotes
// the document. A v that is not a non-nil pointer, or whose type holds an array or a map keyed by a
// non-string, a float32, a complex number, a ",string" field or a json.Number, is a bug in the
// caller (ErrInvalidCall, argument=v, and a "reason" of "Array target", "Map key not a string", "Map key decoder", "Promoted decoder",
// "Inexact number target", "String option target" or "Number target").
func Decode(doc []byte, maxBytes int, v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fault.New(codes.ErrInvalidCall, "argument", "v")
	}
	if reason := checkTarget(rv.Type().Elem(), map[reflect.Type]bool{}); reason != "" {
		return fault.New(codes.ErrInvalidCall, "argument", "v", "reason", reason)
	}
	root, reason := parse(doc, maxBytes)
	if reason != "" {
		return fault.New(ErrInvalidArgs, "reason", reason)
	}
	if hasNull(root) {
		return fault.New(ErrInvalidArgs, "reason", reasonNull)
	}
	if reason := checkNames(root, rv.Type().Elem()); reason != "" {
		return fault.New(ErrInvalidArgs, "reason", reason)
	}
	fresh := reflect.New(rv.Type().Elem())
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(fresh.Interface()); err != nil {
		return fault.New(ErrInvalidArgs, "reason", reasonNotDecodable)
	}
	rv.Elem().Set(fresh.Elem())
	return nil
}

// checkTarget walks a type the way encoding/json would fill it and returns the reason it must be
// refused, "" when every part can be read faithfully. seen stops the walk at a type it has entered
// already, so a recursive type is walked once. An interface is fine: encoding/json fills it with
// maps, slices and json.Number, never arrays. A field tagged "-" is never filled.
func checkTarget(t reflect.Type, seen map[reflect.Type]bool) string {
	if seen[t] {
		return ""
	}
	seen[t] = true
	// A struct embedding a type with a decoder gets that decoder promoted: encoding/json then calls it
	// for the whole struct and the struct's other fields stay zero with no error. Refused: the
	// struct's author wrote no decoder. (A struct that declares its own as well is refused too; name
	// the field instead of embedding it.)
	if t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			if f := t.Field(i); f.Anonymous && promotesDecoder(f.Type) {
				return reasonPromoted
			}
		}
	}
	// A type with its own decoder (uuid.UUID is a [16]byte with UnmarshalText) is read by that
	// decoder, not by encoding/json's array rule: it is its author's to read faithfully.
	if hasDecoder(t) {
		return ""
	}
	if t == jsonNumber {
		return reasonNumberTarget
	}
	switch t.Kind() {
	case reflect.Array:
		return reasonArrayTarget
	case reflect.Float32, reflect.Complex64, reflect.Complex128:
		return reasonInexact
	case reflect.Pointer, reflect.Slice:
		return checkTarget(t.Elem(), seen)
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			return reasonMapKey
		}
		// encoding/json passes each key through the key type's own text decoder, which could read
		// two members as one key ("k" and "k "), so the person approved two entries and one runs.
		if hasDecoder(t.Key()) {
			return reasonMapKeyDecoder
		}
		return checkTarget(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if !f.IsExported() && !f.Anonymous || tag == "-" {
				continue
			}
			if _, options, _ := strings.Cut(tag, ","); hasOption(options, "string") {
				return reasonStringOption
			}
			if reason := checkTarget(f.Type, seen); reason != "" {
				return reason
			}
		}
	}
	return ""
}

// hasOption reports whether a comma-separated list of tag options holds name.
func hasOption(options, name string) bool {
	for options != "" {
		var o string
		o, options, _ = strings.Cut(options, ",")
		if o == name {
			return true
		}
	}
	return false
}

var (
	jsonNumber      = reflect.TypeFor[json.Number]()
	jsonUnmarshaler = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// hasDecoder reports whether encoding/json reads t with t's own UnmarshalJSON or UnmarshalText.
func hasDecoder(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	return pt.Implements(jsonUnmarshaler) || pt.Implements(textUnmarshaler)
}

// promotesDecoder reports whether embedding a field of type t gives the outer struct a decoder: t
// itself or *t has one, or t is a pointer to such a type, or an interface that declares one.
func promotesDecoder(t reflect.Type) bool {
	if t.Implements(jsonUnmarshaler) || t.Implements(textUnmarshaler) || hasDecoder(t) {
		return true
	}
	return t.Kind() == reflect.Pointer && hasDecoder(t.Elem())
}

// hasNull reports whether a null is anywhere in v. Parse bounds the depth, so the recursion is short.
func hasNull(v Value) bool {
	switch v.kind {
	case KindNull:
		return true
	case KindArray:
		for _, item := range v.items {
			if hasNull(item) {
				return true
			}
		}
	case KindObject:
		for _, m := range v.members {
			if hasNull(m.Value) {
				return true
			}
		}
	}
	return false
}
