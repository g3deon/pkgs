//go:build goexperiment.jsonv2 && go1.27

package httpserver_test

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"testing"
)

// A type that decodes itself through json v2 returns json v2's own *SemanticError. Its pointer is
// relative to the method's type, so the Field that json v2 puts in the legacy error is shorter than the
// payload's path, and the key keeps it only because the path in front of it ends on a type that decodes
// itself.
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
	fields, _ := refuseInto[oeLines](t, `{"lines":[{},{"id":"x"}]}`)

	requireKey(t, fields, "lines.id")
}

// A member whose name ends with the fault's name is not the fault: "xids" ends with "ids", and the key
// is "body", not "in.xids".
func TestDecode_WrongTypeKeyIsNotASuffixOfALongerName(t *testing.T) {
	type xFilter struct {
		XIDs []int64 `json:"xids,string"`
	}
	type xRoot struct {
		In  xFilter `json:"in"`
		IDs []int64 `json:"ids"`
	}

	fields, _ := refuseInto[xRoot](t, `{"in":{"xids":[1]},"ids":"x"}`)

	requireKey(t, fields, "body")
}

// The Field of a method's own error is empty when the method fails on the value it was given: json v2
// reports the type, and the key is the field that holds the type.
func TestDecode_WrongTypeKeyOfAMethodThatReturnsJSONv2sOwnErrorWithNoField(t *testing.T) {
	fields, _ := refuseInto[oeLines](t, `{"lines":[5]}`)

	requireKey(t, fields, "lines")
}

// A type that decodes itself with json v2's UnmarshalJSONFrom, reads the value and decodes it again: json v2
// leaves its error's pointer relative to the type ("/id"), which the walk cannot place over the body's type,
// so the key is "body" and never names a member that the pointer happens to match.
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
	fields, _ := refuseInto[oeFroms](t, `{"froms":[{"id":"x"}]}`)

	requireKey(t, fields, "body")
}
