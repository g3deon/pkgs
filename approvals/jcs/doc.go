// Package jcs is the strict JSON reader of the approvals module, the canonical form of RFC 8785
// restricted to integers, and the strict decoder an executor uses. Every JSON the module reads goes
// through Parse, never through encoding/json's struct decoding, which accepts duplicate names (the
// last wins), matches names without regard to case, replaces invalid UTF-8 and reads numbers as
// float64.
//
// Parse follows the grammar of RFC 8259 and the I-JSON subset of RFC 7493, and refuses, each with
// ErrMalformed (part=json) and one fixed reason (a reason never quotes the document):
//
//   - "Too long": more bytes than the caller's limit, checked before anything else;
//   - "Byte order mark": a leading U+FEFF (the client-data reader strips one itself first);
//   - "Syntax": the grammar is broken, an escape is unknown or short, the document is empty;
//   - "Trailing text": anything but whitespace after the value;
//   - "Invalid UTF-8": an overlong form, an encoded surrogate, a value above U+10FFFF, a stray
//     continuation byte or a truncated sequence;
//   - "Lone surrogate": a backslash-u escape of a surrogate that is not half of a valid pair;
//   - "Control character": U+0000 to U+001F unescaped in a string;
//   - "Noncharacter": a Unicode noncharacter, raw or as an escape (RFC 7493 §2.1): U+FDD0 to U+FDEF
//     and U+FFFE and U+FFFF of every plane (U+1FFFE, U+10FFFF...), in a value or in a name;
//   - "Duplicate name": two members of one object with equal names, after unescaping;
//   - "Case-colliding name": two members whose names differ only under Unicode simple case folding,
//     the match encoding/json makes between a name and a struct field (bytes.EqualFold): "amount"
//     and "Amount", but also "k" and the Kelvin sign, "s" and the long s. An executor that matches
//     names without regard to case could otherwise read a member the canonical form ordered
//     differently. The design asked for ASCII folding; this is the stricter reading that closes the
//     two-readings gap for non-ASCII names too;
//   - "Not an integer": a number that is not -?(0|[1-9][0-9]*): a fraction, an exponent, -0, a
//     leading zero;
//   - "Number out of range": an integer beyond plus or minus (2^53-1);
//   - "Too deep": containers nested more than 32 deep (32 is accepted).
//
// Whitespace between tokens (space, tab, line feed, carriage return) is accepted and dropped by
// Canonicalize.
//
// Canonicalize writes RFC 8785's form: members sorted recursively by their names' UTF-16 code units
// (§3.2.3, which is not byte order: U+1F600 sorts before U+FB33), array order kept, no whitespace,
// strings escaped as §3.2.2.2 says (the five short escapes, other controls as lowercase
// backslash-u00xx, quote and backslash escaped, everything else as it is, DEL and the slash included)
// and integers in decimal. Every number the reader accepts is an integer, so ECMAScript's float
// serialization (§3.2.2.3) is not needed and not written.
//
// Decode reads a document into a value only after Parse accepts it, with encoding/json's Decoder set
// to UseNumber and DisallowUnknownFields, and hands that decoder the canonical bytes of the parsed
// document (the bytes ArgsHash hashes), not the bytes it received: a document has one byte form
// whatever its spelling, so a time written "2024-01-01T00:00:00\u005a" reads as the same value on
// every toolchain, and a json.RawMessage or a custom UnmarshalJSON receives the canonical bytes of its
// member ({"b":1,"a":2} arrives as {"a":2,"b":1}), not "the bytes of that member as written". An
// executor decodes the arguments it runs with it, from the bytes the verifier accepted, so both read
// the same values. It also refuses what encoding/json would
// read differently from what was hashed (ErrInvalidCall, argument v, with a reason): a target holding
// a Go array ("Array target"; a type with its own UnmarshalJSON or UnmarshalText, such as uuid.UUID,
// is read by its decoder and not looked into), a map keyed by a non-string ("Map key not a string") or
// by a type with its own UnmarshalText or UnmarshalJSON ("Map key decoder"; the UnmarshalJSON half is
// conservative, encoding/json never calls it on a key), a float32 or complex number ("Inexact
// number target": a float32 rounds an integer above 2^24; float64 is exact over every integer the
// reader accepts), a struct field with the ",string" option ("String option target"), a json.Number
// ("Number target"), a struct embedding a type with its own decoder ("Promoted decoder"), a json
// tag encoding/json could read two ways (a name that is not a valid tag name, "Tag name"; an option
// other than omitempty and omitzero, "Tag option"; the ",string" option keeps "String option target"),
// a type with an UnmarshalJSONFrom method of any kind, which Go 1.27's encoding/json calls and Go
// 1.26's does not ("Streaming decoder"), an unexported embedded field whose tag has a name ("Unexported
// embed tag": v1 reads an unexported embedded struct as a field of that name, v2 may drop it; both
// ignore a non-struct one, refused too to keep the rule simple) and an unexported embedded pointer
// to a struct ("Unexported embed pointer": encoding/json cannot allocate it). A panic raised while
// decoding is recovered and returned as ErrInvalidCall, argument v, reason "Decoder panic". It refuses
// null anywhere in the document (ErrInvalidArgs, reason "Null"). A []byte field reads as
// standard base64, whose text is what was hashed, so it has one reading per document, though not one
// document per value (an escaped line feed, which the base64 decoder skips, and non-zero trailing bits
// are other documents for the same bytes). It fills a fresh value that
// it copies into the caller's only on success. CanonicalizeArgs is Canonicalize for the caller's own
// arguments: the same rules, with ErrInvalidArgs, and null refused as Decode refuses it. Decode and
// CanonicalizeArgs return ErrInvalidArgs with the parser's reason, and Decode "Not decodable" when a
// document does not fit the target and "Name not exact" when a member name matches a struct field only
// without regard to case; encoding/json's text is never used, because it quotes the
// document.
//
// Value.Canonical is the canonical form of a value already parsed.
//
// # Usage
//
// Decode refuses a member whose name is not byte-equal to the JSON name of the struct field it would
// fill ("Name not exact"), so {"NAME":"x"} is refused into a field tagged "name" instead of filling
// it as encoding/json would (security review I-1). Together with the reader's refusal of two names that
// fold together, a document has one reading for a struct target and for a map or any reader that
// looks names up exactly. A map target and an any field keep the names as written. A program that
// shows the person the arguments should still show the canonical document itself, and a reader of
// another language must look names up exactly too, never folded.
//
// Toolchains: on Go 1.27 encoding/json runs on json v2 in v1 mode, which ignores a struct-tag error,
// parses tag names by its own rules, drops some unexported embedded fields and honours options such as
// ",embed"; GOEXPERIMENT=nojsonv2 gives the classic v1 back, which is also what Go 1.26 (the module's
// directive) uses. The field set the name check computes is v1's, and the refusals above are meant to
// keep the readings equal. What is checked: the units module's tests run on Go 1.27 default and on Go
// 1.27 with GOEXPERIMENT=nojsonv2, and assert that declared named types (unexported and exported
// embeds, marshal methods, IsZero, self-pointers, time.Time, json.RawMessage, any, named byte slices)
// and thousands of generated struct types are accepted or refused as written down, with the same
// values, on both settings. Go 1.26 is assumed to read as nojsonv2 does, and is not run by those tests.
// This is a tested guarantee for those types and spellings, not a proof for every type: a type decoded
// by another package's own methods is its author's, and a new toolchain release needs the same run. A
// member's name is compared after unescaping, so {"\u0061mountMinor":1} is the name amountMinor.
//
// The canonical form, the strict reader and the strict decoder in use; tests/units/approvals/jcs/example_test.go holds this example as a test.
//
//	// The canonical form sorts members by UTF-16 code units and drops whitespace.
//	canon, err := jcs.Canonicalize([]byte(` {"b":2,"a":{"y":1,"x":[true,null]}} `), 1<<16)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(string(canon))
//
//	// The strict reader refuses a document with two readings: names that differ only by case, a
//	// number that is not an integer.
//	_, err = jcs.Parse([]byte(`{"amount":1,"Amount":2}`), 1<<16)
//	fmt.Println(err)
//	_, err = jcs.Parse([]byte(`{"amount":1.0}`), 1<<16)
//	fmt.Println(err)
//
//	// An executor decodes the arguments it runs with Decode, from the bytes that were verified.
//	var args struct {
//		B int `json:"b"`
//	}
//	err = jcs.Decode([]byte(`{"b":2}`), 1<<16, &args)
//	fmt.Println(args.B, err)
//	// Output:
//	// {"a":{"x":[true,null],"y":1},"b":2}
//	// 91901 The approval receipt is malformed part=json reason=Case-colliding name
//	// 91901 The approval receipt is malformed part=json reason=Not an integer
//	// 2 <nil>
package jcs
