//go:build goexperiment.jsonv2

package messaging_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// On json v2 the error that a type's own UnmarshalJSON returns is passed on with a Field relative to
// that type, spelled as the method chose, so the pair can only keep it when it reads over the type in
// exactly one way and ends on the error's Type. The fixture below is a method whose error is built
// from the body ({"field": ..., "type": ...}), so every spelling of Field is one body.

// probeFail returns the *json.UnmarshalTypeError that b asks for: the Field it holds and the Type
// named "int" or "string" ("none" is a nil Type).
func probeFail(b []byte) error {
	var in struct{ Field, Type string }
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	var typ reflect.Type
	switch in.Type {
	case "int":
		typ = reflect.TypeFor[int]()
	case "string":
		typ = reflect.TypeFor[string]()
	}
	return &json.UnmarshalTypeError{Value: "string", Type: typ, Field: in.Field}
}

// Each p-type has the members of the type it is defined from and an UnmarshalJSON of its own.
type (
	pAmb      amb
	pValues   wValues
	pLines    wLines
	pTwins    wTwins
	pPrefix   wPrefix
	pEscaped  wEscaped
	pHidden   wHidden
	pOptions  wOptions
	pEmbedded wEmbedded
	pFolds    wFolds
	pByKey    wByKey
	pRecMap   wRecMap
	pNested   struct {
		MM map[string]map[string]int `json:"mm"`
	}
	pNode struct {
		*pNode
		V int `json:"v"`
	}
	pSub struct {
		A   ambLeaf `json:"a"`
		Sub pAmb    `json:"sub"`
	}
)

func (*pAmb) UnmarshalJSON(b []byte) error      { return probeFail(b) }
func (*pValues) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pLines) UnmarshalJSON(b []byte) error    { return probeFail(b) }
func (*pTwins) UnmarshalJSON(b []byte) error    { return probeFail(b) }
func (*pPrefix) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pEscaped) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pHidden) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pOptions) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pEmbedded) UnmarshalJSON(b []byte) error { return probeFail(b) }
func (*pFolds) UnmarshalJSON(b []byte) error    { return probeFail(b) }
func (*pByKey) UnmarshalJSON(b []byte) error    { return probeFail(b) }
func (*pRecMap) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pNested) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pNode) UnmarshalJSON(b []byte) error     { return probeFail(b) }

// holder is the body's own member "h", which holds the type under test.
type holder[T any] struct {
	H T `json:"h"`
}

// fail is the body that makes the p-type at "h" return an error with this Field and Type.
func fail(field, typ string) string {
	quoted, _ := json.Marshal(field)
	return `{"h":{"field":` + string(quoted) + `,"type":"` + typ + `"}}`
}

func TestJSON_FieldPairKeepsAMethodsFieldOnlyWhenItReadsOneWay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		run       func(string) error
		giveField string
		giveType  string
		wantField string // "h" is the type's own field: the method's Field was not kept
	}{
		{"a key that ends in the name of a member", refuse[holder[pAmb]], "m.za.n", "int", "h.m.n"},
		{"a key, then a member", refuse[holder[pAmb]], "m.k.n", "int", "h.m.n"},
		{"ambiguous: the key looks like a member", refuse[holder[pAmb]], "m.x.a.n", "int", "h"},
		{"a reading that ends elsewhere is not one", refuse[holder[pAmb]], "m.x.a.n", "string", "h"},
		{"no type to end on", refuse[holder[pAmb]], "m.za.n", "none", "h"},
		{"an empty map key", refuse[holder[pAmb]], "m..n", "int", "h.m.n"},
		{"names in another case", refuse[holder[pAmb]], "M.ZA.N", "int", "h.m.n"},
		{"every split gives the same names", refuse[holder[pNested]], "mm.a.b.c", "int", "h.mm"},
		{"a map key ends no path", refuse[holder[pValues]], "mv.secret", "int", "h.mv"},
		{"a map that ends the path", refuse[holder[pValues]], "mv", "int", "h"},
		{"an index of 9", refuse[holder[pLines]], "lines.9.qty", "int", "h.lines.qty"},
		{"an index of 10", refuse[holder[pLines]], "lines.10.qty", "int", "h.lines.qty"},
		{"a word is not an index", refuse[holder[pLines]], "lines.x.qty", "int", "h"},
		{"an exact name wins over a folded one", refuse[holder[pTwins]], "NAME", "string", "h.NAME"},
		{"the other twin", refuse[holder[pTwins]], "name", "int", "h.name"},
		{"a name that is a prefix of another", refuse[holder[pPrefix]], "ab", "int", "h.ab"},
		{"the prefixed name", refuse[holder[pPrefix]], "a.qty", "int", "h.a.qty"},
		{"a tilde in a name", refuse[holder[pEscaped]], "x~0y", "int", "h.x~y"},
		{"a slash in a name", refuse[holder[pEscaped]], "a~1b", "int", "h.a/b"},
		{"an unexported field is not a member", refuse[holder[pHidden]], "x", "int", "h.X"},
		{"a tag option on a named field", refuse[holder[pOptions]], "qty", "int", "h.qty"},
		{"a tag with options and no name", refuse[holder[pOptions]], "Q", "int", "h.Q"},
		{"an embedded struct's field", refuse[holder[pEmbedded]], "id", "int", "h.id"},
		{"a case fold that changes the length", refuse[holder[pFolds]], "Kelvin", "int", "h.kelvin"},
		{"a type that embeds a pointer to itself", refuse[holder[pNode]], "v", "int", "h.v"},
		{"a path of 500 bytes of keys", refuse[holder[pByKey]], "byKey." + strings.Repeat("k", 500) + ".qty", "int", "h.byKey.qty"},
		{"a path over the bound of 1024 bytes", refuse[holder[pByKey]], "byKey." + strings.Repeat("k", 1100) + ".qty", "int", "h"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(fail(tt.giveField, tt.giveType))

			requireField(t, err, tt.wantField)
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "kkkk") {
				t.Errorf("error = %q, want nothing of the payload", err)
			}
		})
	}
}

// A path of dots can be split in a number of ways that grows with its length: the readings of a place
// are remembered, or this does not finish.
func TestJSON_FieldPairOfAPathOfDotsIsQuick(t *testing.T) {
	t.Parallel()
	for _, field := range []string{
		strings.Repeat("m.", 500) + "n",
		strings.Repeat("m.", 300) + "z",
	} {
		done := make(chan error, 1)
		go func() { done <- refuse[holder[pRecMap]](fail(field, "int")) }()

		select {
		case err := <-done:
			requireField(t, err, "h")
		case <-time.After(5 * time.Second):
			t.Fatalf("the pair of a path of %d bytes of dots was not built in 5s", len(field))
		}
	}
}

// The path of the type's own field is built from the pointer, so a method deeper in the body is
// reached through the members before it.
func TestJSON_FieldPairOfAMethodDeeperInTheBody(t *testing.T) {
	t.Parallel()

	err := refuse[holder[pSub]](`{"h":{"sub":{"field":"m.za.n","type":"int"}}}`)

	requireField(t, err, "h.sub.m.n")
}
