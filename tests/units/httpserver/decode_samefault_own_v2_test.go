//go:build goexperiment.jsonv2 && go1.27

package httpserver_test

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"testing"
)

// A type that decodes itself through json v2 returns json v2's own *SemanticError. Its pointer is
// relative to the method's type, so the Field that json v2 puts in the legacy error is shorter than the
// payload's path: the path is unprovable, and there is no key.
type (
	oeLine struct {
		ID int `json:"id"`
	}
	oeLineV2 oeLine
	oeLines  struct {
		Lines []oeLineV2 `json:"lines"`
	}
)

func (l *oeLineV2) UnmarshalJSON(b []byte) error { return jsonv2.Unmarshal(b, (*oeLine)(l)) }

func TestDecode_WrongTypeKeyOfAMethodThatReturnsJSONv2sOwnError(t *testing.T) {

	fields, _ := refuseInto[oeLines](t, (`{"lines":[{},{"id":"x"}]}`))

	// json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	requireKey(t, fields, keyOf(""))
}

// A member whose name ends with the fault's name is not the fault: "xids" ends with "ids". The Field of
// the first decode is the root's own "ids", which has one reading, so the key is "ids", never "in.xids".
func TestDecode_WrongTypeKeyIsNotASuffixOfALongerName(t *testing.T) {

	type xFilter struct {
		XIDs []int64 `json:"xids,string"`
	}
	type xRoot struct {
		In  xFilter `json:"in"`
		IDs []int64 `json:"ids"`
	}

	fields, _ := refuseInto[xRoot](t, (`{"in":{"xids":[1]},"ids":"x"}`))

	requireKey(t, fields, keyOf("ids"))
}

// The Field of a method's own error is empty when the method fails on the value it was given.
func TestDecode_WrongTypeKeyOfAMethodThatReturnsJSONv2sOwnErrorWithNoField(t *testing.T) {

	fields, _ := refuseInto[oeLines](t, (`{"lines":[5]}`))

	// json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	requireKey(t, fields, keyOf(""))
}

// A type that decodes itself with json v2's UnmarshalJSONFrom, reads the value and decodes it again: json v2
// leaves its error's pointer relative to the type ("/id"), so the key is left out and never names a member
// that the pointer happens to match.
type (
	oeFromIn struct {
		ID int `json:"id"`
	}
	oeFrom  oeFromIn
	oeFroms struct {
		Froms []oeFrom `json:"froms"`
	}
)

func (f *oeFrom) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	return jsonv2.Unmarshal(raw, (*oeFromIn)(f))
}

func TestDecode_WrongTypeKeyOfATypeThatDecodesItselfWithARelativePointer(t *testing.T) {

	fields, _ := refuseInto[oeFroms](t, (`{"froms":[{"id":"x"}]}`))

	requireKey(t, fields, keyOf(""))
}
