package messaging_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Types of the table below: each one pins a rule of how the pair is built from the type.
type (
	wLeaf struct {
		Qty int `json:"qty"`
	}
	// wTwins have names that differ only in case: an exact match wins over a folded one.
	wTwins struct {
		A int    `json:"name"`
		B string `json:"NAME"`
	}
	wByKey struct {
		ByKey map[string]wLeaf `json:"byKey"`
	}
	wValues struct {
		MV map[string]int `json:"mv"`
	}
	// wPrefix has a name that is the start of another's.
	wPrefix struct {
		A  wLeaf `json:"a"`
		AB int   `json:"ab"`
	}
	// wEscaped has names that a JSON Pointer escapes.
	wEscaped struct {
		Tilde int `json:"x~y"`
		Slash int `json:"a/b"`
	}
	// wHidden has an unexported field that json ignores, next to an exported one that matches its name.
	wHidden struct {
		x wLeaf
		X int
	}
	// Node embeds a pointer to itself.
	Node struct {
		*Node
		V int `json:"v"`
	}
	wOptions struct {
		Qty int `json:"qty,omitempty"`
		Q   int `json:",omitempty"`
	}
	wLines struct {
		Lines []wLeaf `json:"lines"`
	}
	// Base is embedded: json promotes its fields into the object.
	Base struct {
		ID int `json:"id"`
	}
	wEmbedded struct {
		Base
	}
	wEmbeddedPtr struct {
		*Base
	}
	wFolds struct {
		Kelvin int `json:"kelvin"`
		Long   int `json:"s"`
	}
	wQuoted struct {
		Q int `json:"q,string"`
	}
	wTime struct {
		T time.Time `json:"t"`
	}
	wNumber struct {
		Num json.Number `json:"num"`
	}
	wRecursive struct {
		P *wRecursive `json:"p"`
		Q int         `json:"q"`
	}
	wRecMap struct {
		M map[string]wRecMap `json:"m"`
		N int                `json:"n"`
	}
)

// A wrong value is named by the type's own names: a tag option does not change a name, a name that is
// the start of another is not the other, an unexported field is not a member, and a name that a JSON
// Pointer escapes is the name itself.
func TestJSON_FieldPairIsBuiltFromTheTypesNames(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		run       func(string) error
		giveBody  string
		wantField string // json v1; json v2 names no field
	}{
		{"an exact name wins over a folded one", refuse[wTwins], `{"NAME":5}`, "NAME"},
		{"the other twin", refuse[wTwins], `{"name":"x"}`, "name"},
		{"a folded name takes the first declared", refuse[wTwins], `{"Name":"x"}`, "name"},
		{"an empty map key", refuse[wByKey], `{"byKey":{"":{"qty":"s"}}}`, "byKey.qty"},
		{"a map key is never the end of the pair", refuse[wValues], `{"mv":{"secret":"s"}}`, "mv"},
		{"a name that is a prefix of another", refuse[wPrefix], `{"ab":"x"}`, "ab"},
		{"the prefixed name", refuse[wPrefix], `{"a":{"qty":"x"}}`, "a.qty"},
		{"a tilde in a name", refuse[wEscaped], `{"x~y":"s"}`, "x~y"},
		{"a slash in a name", refuse[wEscaped], `{"a/b":"s"}`, "a/b"},
		{"an unexported field is not a member", refuse[wHidden], `{"x":"s"}`, "X"},
		{"a type that embeds a pointer to itself", refuse[Node], `{"v":"x"}`, "v"},
		{"a tag option on a named field", refuse[wOptions], `{"qty":"x"}`, "qty"},
		{"a tag with options and no name", refuse[wOptions], `{"Q":"x"}`, "Q"},
		{"the tenth element", refuse[wLines], `{"lines":[{},{},{},{},{},{},{},{},{},{"qty":"s"}]}`, "lines.qty"},
		{"a map key of 500 bytes", refuse[wByKey], `{"byKey":{"` + strings.Repeat("k", 500) + `":{"qty":"s"}}}`, "byKey.qty"},
		{"a map key of 1100 bytes", refuse[wByKey], `{"byKey":{"` + strings.Repeat("k", 1100) + `":{"qty":"s"}}}`, "byKey.qty"},
		{"a case fold that changes the length (KELVIN SIGN)", refuse[wFolds], "{\"Kelvin\":\"x\"}", "kelvin"},
		{"a case fold that changes the length (LONG S)", refuse[wFolds], "{\"ſ\":\"x\"}", "s"},
		{"a nesting of 2000 levels", refuse[wRecursive], strings.Repeat(`{"p":`, 2000) + `{"q":"x"}` + strings.Repeat(`}`, 2000), strings.Repeat("p.", 2000) + "q"},
		{"keys of dots over a type that refers to itself", refuse[wRecMap], `{"m":{"` + strings.Repeat("m.", 300) + `z":{"n":"x"}}}`, "m.n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(tt.giveBody)

			requireField(t, err, tt.wantField)
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "kkkk") {
				t.Errorf("error = %q, want nothing of the payload", err)
			}
		})
	}
}

// An embedded struct's field is named by the embedded type's name in front of it on json v1, which reports
// Go names of its own there; json v2 names no field.
func TestJSON_FieldPairOfAnEmbeddedStruct(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		run      func(string) error
		giveBody string
	}{
		{"a struct", refuse[wEmbedded], `{"id":"x"}`},
		{"a pointer to a struct", refuse[wEmbeddedPtr], `{"id":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(tt.giveBody)

			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			requireField(t, err, "Base.id")
		})
	}
}

// What json v1 and json v2 do not report the same, and the doc of JSON says: a bad `,string` value or a
// number into a time.Time, or a string into a json.Number, is a wrong type on v2 and a malformed body on v1.
// A json.Number that gets an object is a wrong type on both, with its field on v1 only. json v2 names no
// field.
func TestJSON_ReasonsThatDifferByJSONSetting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		run      func(string) error
		giveBody string
		wantV1   string // the pair, or "malformed" for that reason
	}{
		{"a bad quoted number", refuse[wQuoted], `{"q":"abc"}`, "malformed"},
		{"a number that is not quoted", refuse[wQuoted], `{"q":5}`, "malformed"},
		{"a number into a time.Time", refuse[wTime], `{"t":5}`, "malformed"},
		{"an object into a json.Number", refuse[wNumber], `{"num":{}}`, "num"},
		{"a string that is no number into a json.Number", refuse[wNumber], `{"num":"abc"}`, "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(tt.giveBody)

			if tt.wantV1 == "malformed" && !jsonV2 {
				requireRefusalNoField(t, err, "Malformed JSON")
				return
			}
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			requireField(t, err, tt.wantV1)
		})
	}
}
