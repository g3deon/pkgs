//go:build goexperiment.jsonv2 && go1.27

package httpserver_test

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"testing"
)

// JY-3 with json v2's own API: a type that decodes itself through jsonv2.Unmarshal returns an error whose
// pointer is relative to the type ("/q"), on UnmarshalJSONFrom and on UnmarshalText alike. The root has a
// member "q" of the same Go type, which the relative pointer would match if it were read over the root.
type (
	jyFrom     struct{ Q int }
	jyFromRoot struct {
		O jyFrom `json:"o"`
		Q int    `json:"q"`
	}
	jyTextV2     struct{ Q int }
	jyTextV2Root struct {
		T jyTextV2 `json:"t"`
		Q int      `json:"q"`
	}
)

func (f *jyFrom) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	var in struct {
		Q int `json:"q"`
	}
	if err := jsonv2.Unmarshal(raw, &in); err != nil {
		return err
	}
	f.Q = in.Q
	return nil
}

func (f *jyTextV2) UnmarshalText(b []byte) error {
	var in struct {
		Q int `json:"q"`
	}
	if err := jsonv2.Unmarshal(b, &in); err != nil {
		return err
	}
	f.Q = in.Q
	return nil
}

func TestDecode_WrongTypeKeyOfATypeThatDecodesItselfWithJSONv2IsLeftOut(t *testing.T) { // JY-3

	tests := []struct {
		name string
		run  func(*testing.T, string) (map[string]string, string)
		body string
	}{
		{"UnmarshalJSONFrom", refuseInto[jyFromRoot], `{"o":{"q":"s"}}`},
		{"UnmarshalText", refuseInto[jyTextV2Root], `{"t":"{\"q\":\"s\"}"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			fields, _ := tt.run(t, tt.body)

			requireKey(t, fields, "body")
		})
	}
}
