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

// The reasons of Decode that are not the parser's. A target the decoder cannot read faithfully is
// the caller's bug (ErrInvalidCall, argument=v) and says why in its own "reason" pair.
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
	reasonTagName       = "Tag name"
	reasonTagOption     = "Tag option"
	reasonStreaming     = "Streaming decoder"
	reasonEmbedTag      = "Unexported embed tag"
	reasonEmbedPointer  = "Unexported embed pointer"
	reasonPanic         = "Decoder panic"
)

// Decode reads doc into v, which must be a non-nil pointer, only if Parse accepts it, and then with
// encoding/json's Decoder set to UseNumber and DisallowUnknownFields. An executor decodes the
// arguments it runs with this, from Approval.Args (the bytes the verifier hashed): the reader
// already refused duplicate and case-colliding names, and Decode itself refuses a member name that
// is not exactly the name of the field it would fill, so encoding/json's own habits (last duplicate
// wins, names matched without regard to case) cannot give the executor another reading than the one
// hashed. More habits of encoding/json are closed, because each would hand the executor something
// other than what was hashed:
//
//   - encoding/json is handed the canonical bytes of the parsed document, the same bytes ArgsHash
//     hashes, not the bytes Decode received (security review I-1, round 3). A document has one byte
//     form whatever its spelling: members sorted, no whitespace, and only the quote, the backslash
//     and the control characters escaped (RFC 8785), so "\u005a" is Z. It matters to every decoder
//     that reads raw bytes: Go 1.27's encoding/json unescaped a string before it parsed a time and
//     Go 1.26's time.Time.UnmarshalJSON did not, so "2024-01-01T00:00:00\u005a" was accepted by one
//     and refused by the other. A json.RawMessage and a custom UnmarshalJSON receive the canonical
//     bytes of their member (a RawMessage holding {"b":1,"a":2} in the document holds
//     {"a":2,"b":1}), so what they hold is what was hashed, and the same on every toolchain. A
//     decoder that is handed text, not bytes (UnmarshalText, a string field), gets the unescaped
//     text as before;
//   - a member name must be byte-equal to the JSON name of the struct field it fills ("Name not
//     exact", security review I-1): encoding/json matches names to fields without regard to case
//     (Unicode simple folding), so {"AMOUNTMINOR":999999} filled a field tagged "amountMinor" while
//     a map target, or any reader that looks names up exactly, saw no such name. The JSON name is
//     the tag's name if the json tag gives a valid one (see "Tag name" below), else the Go field
//     name, and a field promoted from an embedded struct follows encoding/json's dominance rules
//     (the shallowest wins, at one depth a tagged field wins, an ambiguous name is dropped). A
//     member's name is compared after unescaping, as the reader decodes it: {"\u0061mountMinor":1}
//     is the name amountMinor and is accepted, like {"amountMinor":1}. The check goes through
//     struct fields, slice elements, map values and pointers. A map target keeps every key as
//     written, and an any field receives maps with the document's own names, so neither is checked;
//     nor is a type with its own UnmarshalJSON or UnmarshalText, which reads its value as its
//     author wrote it. A member that matches a field only without regard to case is "Name not
//     exact"; one that matches no field at all is "Not decodable", as before; the first offending
//     member in document order decides;
//   - a Go array (a fixed-size [N]T anywhere in the target, through pointers, structs, slices and
//     maps) is refused, because encoding/json drops the elements that do not fit and zeroes the
//     ones that are missing; use a slice. A field tagged "-" is never filled and is not looked
//     into. A type with its own UnmarshalJSON or UnmarshalText (uuid.UUID) is not looked into: its
//     decoder reads it, and is its author's to make faithful. A custom decoder that calls
//     encoding/json itself loses every guarantee listed here, unknown-field refusal included. So
//     does a json.RawMessage field: Decode fills it with the canonical bytes of that member, and
//     decoding them later with encoding/json brings back its habits (unknown members ignored, null
//     accepted, a number read as float64), so decode those bytes with Decode too;
//   - a map whose key kind is not a string is refused, and so is a key type with its own
//     UnmarshalText ("Map key decoder"), which could read two members as one key. A key type with
//     only UnmarshalJSON is refused too, to keep the rule simple: encoding/json never calls it on a
//     key, so that half is conservative;
//   - a struct embedding a type with its own UnmarshalJSON or UnmarshalText, directly, through a
//     pointer, an interface or a deeper embed, is refused ("Promoted decoder"): encoding/json would
//     call the promoted decoder for the whole struct and leave the other fields zero. Name the
//     field instead of embedding it;
//   - an UNEXPORTED embedded field is refused when its json tag has a name ("Unexported embed tag",
//     security review I-1, round 3): for an unexported embedded struct, encoding/json v1 reads it
//     as a field of that name, while json v2 drops it if its type has any marshal or unmarshal
//     method (promoted ones and pointer receivers included) or IsZero with "omitzero", so the
//     member went into the field named like it on one toolchain and into another field, or nowhere,
//     on the other. Both ignore an unexported embedded non-struct; it is refused as well only to
//     keep the rule simple. An unexported embedded POINTER to a struct is refused too, tag or not
//     ("Unexported embed pointer"): encoding/json cannot allocate it, so a member for it panics in
//     reflect when the field has a tag name and is refused otherwise, on both toolchains. Embed the
//     struct by value, or export its type. An unexported embedded struct by value with no tag name,
//     or tagged "-", is fine, and so is any exported embed (a tag name there is a field of that
//     name on both readings);
//   - a float32, complex64 or complex128 anywhere in the target is refused ("Inexact number
//     target"): the reader accepts integers up to 2^53-1, which a float32 rounds (16777217 reads as
//     16777216); float64 is exact over the whole range and stays;
//   - a struct field with the ",string" option is refused ("String option target"), and so is a
//     json.Number target ("Number target", an any still receives json.Number): either lets the
//     executor read text as a number, or a number as text, differently from what was hashed. A
//     []byte field has one reading per document: encoding/json reads a string as standard base64
//     (with padding), and the hashed text is that base64 text. It does not have one document per
//     value: "aGVs\nbG8=" (with an escaped line feed: the canonical bytes keep it as the escape \n,
//     encoding/json unescapes it and the base64 decoder skips it) and "aGVsbG9=" (non-zero trailing
//     bits) both read as "hello", and [104,105] fills a []byte as well as a base64 string does. The
//     documents hash differently, so the person approved one of them: compare decoded bytes, never
//     assume the document was the usual spelling;
//   - a json tag that encoding/json could read two ways is refused at the type level, before the
//     document is looked at ("Tag name", "Tag option", "Streaming decoder"), on every field,
//     embedded ones exported or not included. A tag name that is not a valid tag name (letters,
//     digits and !#$%&()*+-./:;<=>?@[]^_{|}~ and space; "-" is spelled "-,") is "Tag name":
//     encoding/json v1 ignores it and uses the Go name, json v2 reads the name up to the first
//     comma or quote ("in\"valid" is "in") and accepts "x€" as it stands. A tag option other than
//     omitempty and omitzero is "Tag option" (",embed", ",inline", "case:ignore", "format:x", an
//     unknown one, an empty one): v2 honours some of them (",embed" promotes a struct's fields and
//     makes a map field a catch-all that DisallowUnknownFields does not stop) and v1 ignores them
//     all. ",string" keeps "String option target". The tag "-" and the name "-" given by "-," are
//     fine. A type with a method named UnmarshalJSONFrom, own, promoted from an embedded type or on
//     a pointer receiver, of any kind (a struct, a named string), anywhere in the target, is
//     "Streaming decoder": Go 1.27's encoding/json calls it and Go 1.26's never does, so one
//     document would be read by two decoders. No exception, embedded or plain field;
//   - null anywhere in the document is refused (ErrInvalidArgs, reason "Null"), because
//     encoding/json leaves a non-pointer field unchanged on null, so a value preset in the target
//     would be run without the person having seen it; absent means absent;
//   - a panic raised while decoding (a custom decoder's, or reflect's on a type none of the rules
//     above foresaw) is recovered: Decode returns ErrInvalidCall, argument=v, reason "Decoder
//     panic", and never the panic's text, which could quote the document. *v is untouched.
//
// Toolchains: on Go 1.27 encoding/json runs on json v2 in v1 mode (GOEXPERIMENT=nojsonv2 gives the
// classic v1 back, and Go 1.26, the module's directive, is v1). v2 reads some struct tags and
// embedded fields another way and ignores tag errors, and the field set computed here is v1's. The
// refusals above are meant to keep the readings equal, and the guarantee is as strong as the tests
// that check it: the units module's tests, run on Go 1.27 default (json v2 in v1 mode) and on Go
// 1.27 with GOEXPERIMENT=nojsonv2, assert that the types they declare and the document spellings
// they try are accepted or refused as written down, with the same values, on both settings (a
// golden table of declared named types with unexported and exported embeds, marshal methods,
// IsZero, self-pointers, time.Time, json.RawMessage, any and named byte slices, and a differential
// test on thousands of generated struct types); each refusal reason has a test that fails without
// it. Go 1.26 is assumed to read as nojsonv2 does (it is the same v1 code), which the coordinator
// checks with -race; it is not run here. It is not a proof for every type: a type decoded by
// another package's own methods is its author's, and a difference in a case nobody tried is
// possible. A new toolchain release needs the same run.
//
// The document is decoded into a fresh zero value of v's type and copied into *v only on success,
// so a refused document never leaves v half written, and *v's previous value is not a default:
// whatever the document does not name is zero.
//
// A refusal of the document is ErrInvalidArgs with a fixed reason: the parser's own, "Null", "Not
// decodable" when the document does not fit v (a member that matches no field, a value of another
// type, a time that is not RFC 3339) or "Name not exact" (a member that matches a field only
// without regard to case). encoding/json's text is never used, because it quotes the document. A v
// that is not a non-nil pointer is a bug in the caller (ErrInvalidCall, argument=v, no reason); so
// is a v whose type cannot be read faithfully, with the reason "Array target", "Map key not a
// string", "Map key decoder", "Promoted decoder", "Inexact number target", "String option target",
// "Number target", "Tag name", "Tag option", "Streaming decoder", "Unexported embed tag" or
// "Unexported embed pointer", and so is a decoder that panics, with the reason "Decoder panic".
func Decode(doc []byte, maxBytes int, v any) (err error) {
	// encoding/json lets a panic raised by a decoder or by reflect through. Whatever the cause (a type
	// this package did not foresee, a custom UnmarshalJSON), it is the caller's call that cannot be
	// served, and the panic's text, which could quote the document, is not used.
	defer func() {
		if recover() != nil {
			err = fault.New(codes.ErrInvalidCall, "argument", "v", "reason", reasonPanic)
		}
	}()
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
	// encoding/json reads the canonical bytes of the document (the ones ArgsHash hashes), not the
	// bytes received: a decoder that reads raw bytes (time.Time's UnmarshalJSON, a json.RawMessage, a
	// custom UnmarshalJSON) would otherwise see one value in as many spellings as the document has,
	// and the two toolchains disagree on some (Go 1.27 unescapes "Z" before it parses a time, Go 1.26
	// does not).
	dec := json.NewDecoder(bytes.NewReader(root.Canonical()))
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
	// json.Number is refused for its own reason on every toolchain: Go 1.27 gives it a
	// UnmarshalJSONFrom method, which would otherwise hide that reason there.
	if t == jsonNumber {
		return reasonNumberTarget
	}
	// Go 1.27's encoding/json calls a UnmarshalJSONFrom method, which Go 1.26 never looks at: the same
	// document would be read by two decoders depending on the toolchain. Any such type is refused,
	// embedded or not, before anything else is asked of it (a pointer is looked through: the type it
	// points to is asked).
	if t.Kind() != reflect.Pointer && hasStreamingDecoder(t) {
		return reasonStreaming
	}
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
		if hasStreamingDecoder(t.Key()) {
			return reasonStreaming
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
			// An unexported embedded field is read one way by v1 (a tag name makes it a field of that name)
			// and another by v2 (a type with a marshal or unmarshal method, or IsZero with omitzero, is
			// dropped), and encoding/json can allocate no unexported embedded pointer: its member panics in
			// reflect when the field has a tag name, and is refused otherwise. None of that is a reading to
			// rely on.
			if !f.IsExported() {
				if name, _, _ := strings.Cut(tag, ","); name != "" {
					return reasonEmbedTag
				}
				if f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct {
					return reasonEmbedPointer
				}
			}
			if reason := checkTag(tag); reason != "" {
				return reason
			}
			if reason := checkTarget(f.Type, seen); reason != "" {
				return reason
			}
		}
	}
	return ""
}

// checkTag returns the reason a json struct tag must be refused, "" when encoding/json reads it the
// same way on every toolchain. Go 1.27 runs encoding/json on json v2 in v1 mode: v2 ignores a tag
// error where v1 falls back to the Go name, parses a tag name by its own rules (to the first comma,
// quote or backslash, so "in\"valid" is "in") and honours options v1 does not know (",embed"
// promotes a struct's fields or makes a map a catch-all, "case:ignore" folds names). So the name
// must be a valid v1 tag name or empty (empty keeps the Go name; "-," names a field "-", which both
// read alike) and the only options are omitempty and omitzero, which change what is written and
// never what is read. ",string" has its own reason, since it changes how a value is read. The tag
// "-" is handled by the caller: no field.
func checkTag(tag string) string {
	name, options, _ := strings.Cut(tag, ",")
	if name != "" && !validTagName(name) {
		return reasonTagName
	}
	if hasOption(options, "string") {
		return reasonStringOption
	}
	for options != "" {
		var o string
		o, options, _ = strings.Cut(options, ",")
		if o != "omitempty" && o != "omitzero" {
			return reasonTagOption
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

// streamingMethod is the name of Go 1.27's json v2 streaming decoder method (UnmarshalJSONFrom).
const streamingMethod = "UnmarshalJSONFrom"

// hasStreamingDecoder reports whether t, or a pointer to t, has a method named UnmarshalJSONFrom:
// its own, or one promoted from an embedded type. It goes by the name, whatever the signature, so
// no import of json v2 is needed and the answer is the same on every toolchain.
func hasStreamingDecoder(t reflect.Type) bool {
	if _, ok := t.MethodByName(streamingMethod); ok {
		return true
	}
	_, ok := reflect.PointerTo(t).MethodByName(streamingMethod)
	return ok
}

// promotesDecoder reports whether embedding a field of type t gives the outer struct a decoder: t
// itself or *t has one, or t is a pointer to such a type, or an interface that declares one.
func promotesDecoder(t reflect.Type) bool {
	if t.Implements(jsonUnmarshaler) || t.Implements(textUnmarshaler) || hasDecoder(t) {
		return true
	}
	return t.Kind() == reflect.Pointer && hasDecoder(t.Elem())
}

// hasNull reports whether a null is anywhere in v. Parse bounds the depth, so the recursion is
// short.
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
