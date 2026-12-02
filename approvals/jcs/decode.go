package jcs

import (
	"bytes"
	"encoding/json"
	"reflect"

	"go.g3deon.com/pkgs/approvals/internal/codes"
	"go.g3deon.com/pkgs/fault"
)

// Decode reads doc into v, which must be a non-nil pointer, only if Parse accepts it, and then with
// encoding/json's Decoder set to UseNumber and DisallowUnknownFields. An executor decodes the
// arguments it runs with this, from the bytes the verifier accepted: the reader already refused
// duplicate and case-colliding names, so encoding/json's own habits (last duplicate wins, names
// matched without regard to case) cannot give the executor another reading than the one hashed.
//
// A refusal is ErrInvalidArgs with a fixed reason: the parser's own, or "Not decodable" when the
// document does not fit v. encoding/json's text is never used, because it quotes the document.
// A v that is not a non-nil pointer is a bug in the caller (ErrInvalidCall).
func Decode(doc []byte, maxBytes int, v any) error {
	if rv := reflect.ValueOf(v); rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fault.New(codes.ErrInvalidCall, "argument", "v")
	}
	if _, reason := parse(doc, maxBytes); reason != "" {
		return fault.New(ErrInvalidArgs, "reason", reason)
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fault.New(ErrInvalidArgs, "reason", "Not decodable")
	}
	return nil
}
