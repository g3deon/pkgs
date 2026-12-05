//go:build goexperiment.jsonv2 && go1.27

package messaging_test

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"testing"
)

// A type that decodes itself through json v2 returns json v2's own *SemanticError. Its pointer is
// relative to the method's type, so the Field that json v2 puts in the legacy error is shorter than the
// payload's path, so no field is named.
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

func TestJSON_FieldPairOfAMethodThatReturnsJSONv2sOwnError(t *testing.T) {
	t.Parallel()

	err := refuse[oeLines](`{"lines":[{},{"id":"x"}]}`)

	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	requireField(t, err, "")
}

// The Field of a method's own error is empty when the method fails on the value it was given.
func TestJSON_FieldPairOfAMethodThatReturnsJSONv2sOwnErrorWithNoField(t *testing.T) {
	t.Parallel()

	err := refuse[oeLines](`{"lines":[5]}`)

	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	requireField(t, err, "")
}

// A type that decodes itself with json v2's UnmarshalJSONFrom, reads the value and decodes it again: json v2
// leaves its error's pointer relative to the type ("/id"), so the pair is left out and never names a member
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

func TestJSON_FieldPairOfATypeThatDecodesItselfWithARelativePointer(t *testing.T) {
	t.Parallel()

	err := refuse[oeFroms](`{"froms":[{"id":"x"}]}`)

	requireField(t, err, "")
}
