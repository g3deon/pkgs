//go:build goexperiment.jsonv2

package httpserver_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"
)

// On json v2 the error that a type's own UnmarshalJSON returns is passed on with a Field relative to
// that type, spelled as the method chose, so the key of Fields can only keep it when it reads over the
// type in exactly one way and ends on the error's Type. The fixture below is a method whose error is
// built from the body ({"field": ..., "type": ...}), so every spelling of Field is one body.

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

// Each p-type has its own UnmarshalJSON and the members shown.
type (
	pAmb   jfAmb
	pLines struct {
		Lines []jfLeaf `json:"lines"`
	}
	pValues struct {
		MV map[string]int `json:"mv"`
	}
	pByKey struct {
		ByKey map[string]jfLeaf `json:"byKey"`
	}
	pNested struct {
		MM map[string]map[string]int `json:"mm"`
	}
	pRecMap struct {
		M map[string]pRecMap `json:"m"`
		N int                `json:"n"`
	}
	pTwins struct {
		A int    `json:"name"`
		B string `json:"NAME"`
	}
	pEscaped struct {
		Tilde int `json:"x~y"`
		Slash int `json:"a/b"`
	}
	pHidden struct {
		x jfLeaf
		X int
	}
	pOptions struct {
		Qty int `json:"qty,omitempty"`
		Q   int `json:",omitempty"`
	}
	pFolds struct {
		Kelvin int `json:"kelvin"`
	}
	pNode struct {
		*pNode
		V int `json:"v"`
	}
	pSub struct {
		A   jfAmbLeaf `json:"a"`
		Sub pAmb      `json:"sub"`
	}
)

func (*pAmb) UnmarshalJSON(b []byte) error     { return probeFail(b) }
func (*pLines) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pValues) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pByKey) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pNested) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pRecMap) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pTwins) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pEscaped) UnmarshalJSON(b []byte) error { return probeFail(b) }
func (*pHidden) UnmarshalJSON(b []byte) error  { return probeFail(b) }
func (*pOptions) UnmarshalJSON(b []byte) error { return probeFail(b) }
func (*pFolds) UnmarshalJSON(b []byte) error   { return probeFail(b) }
func (*pNode) UnmarshalJSON(b []byte) error    { return probeFail(b) }

// jfHolder is the body's own member "h", which holds the type under test.
type jfHolder[T any] struct {
	H T `json:"h"`
}

// fail is the body that makes the p-type at "h" return an error with this Field and Type.
func fail(field, typ string) string {
	quoted, _ := json.Marshal(field)
	return `{"h":{"field":` + string(quoted) + `,"type":"` + typ + `"}}`
}

func TestDecode_WrongTypeKeepsAMethodsFieldOnlyWhenItReadsOneWay(t *testing.T) {
	tests := []struct {
		name      string
		run       func(*testing.T, string) (map[string]string, string)
		giveField string
		giveType  string
		wantKey   string // "h" is the type's own field: the method's Field was not kept
	}{
		{"a key that ends in the name of a member", refuseInto[jfHolder[pAmb]], "m.za.n", "int", "h.m.n"},
		{"a key, then a member", refuseInto[jfHolder[pAmb]], "m.k.n", "int", "h.m.n"},
		{"ambiguous: the key looks like a member", refuseInto[jfHolder[pAmb]], "m.x.a.n", "int", "h"},
		{"a reading that ends elsewhere is not one", refuseInto[jfHolder[pAmb]], "m.x.a.n", "string", "h"},
		{"no type to end on", refuseInto[jfHolder[pAmb]], "m.za.n", "none", "h"},
		{"an empty map key", refuseInto[jfHolder[pAmb]], "m..n", "int", "h.m.n"},
		{"names in another case", refuseInto[jfHolder[pAmb]], "M.ZA.N", "int", "h.m.n"},
		{"every split gives the same names", refuseInto[jfHolder[pNested]], "mm.a.b.c", "int", "h.mm"},
		{"a map key ends no path", refuseInto[jfHolder[pValues]], "mv.secret", "int", "h.mv"},
		{"an index of 9", refuseInto[jfHolder[pLines]], "lines.9.qty", "int", "h.lines.qty"},
		{"an index of 10", refuseInto[jfHolder[pLines]], "lines.10.qty", "int", "h.lines.qty"},
		{"a word is not an index", refuseInto[jfHolder[pLines]], "lines.x.qty", "int", "h"},
		{"an exact name wins over a folded one", refuseInto[jfHolder[pTwins]], "NAME", "string", "h.NAME"},
		{"the other twin", refuseInto[jfHolder[pTwins]], "name", "int", "h.name"},
		{"a tilde in a name", refuseInto[jfHolder[pEscaped]], "x~0y", "int", "h.x~y"},
		{"a slash in a name", refuseInto[jfHolder[pEscaped]], "a~1b", "int", "h.a/b"},
		{"an unexported field is not a member", refuseInto[jfHolder[pHidden]], "x", "int", "h.X"},
		{"a tag option on a named field", refuseInto[jfHolder[pOptions]], "qty", "int", "h.qty"},
		{"a tag with options and no name", refuseInto[jfHolder[pOptions]], "Q", "int", "h.Q"},
		{"a case fold that changes the length", refuseInto[jfHolder[pFolds]], "Kelvin", "int", "h.kelvin"},
		{"a type that embeds a pointer to itself", refuseInto[jfHolder[pNode]], "v", "int", "h.v"},
		{"a path of 500 bytes of keys", refuseInto[jfHolder[pByKey]], "byKey." + strings.Repeat("k", 500) + ".qty", "int", "h.byKey.qty"},
		{"a path over the bound of 1024 bytes", refuseInto[jfHolder[pByKey]], "byKey." + strings.Repeat("k", 1100) + ".qty", "int", "h"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, answer := tt.run(t, fail(tt.giveField, tt.giveType))

			if want := map[string]string{tt.wantKey: "Wrong type"}; !maps.Equal(fields, want) {
				t.Errorf("fields = %v, want %v", fields, want)
			}
			if strings.Contains(answer, "secret") || strings.Contains(answer, "kkkk") {
				t.Errorf("answer = %q, want nothing of the payload", answer)
			}
		})
	}
}

// The key of the type's own field is built from the pointer, so a method deeper in the body is reached
// through the members before it.
func TestDecode_WrongTypeOfAMethodDeeperInTheBody(t *testing.T) {
	fields, _ := refuseInto[jfHolder[pSub]](t, `{"h":{"sub":{"field":"m.za.n","type":"int"}}}`)

	if want := map[string]string{"h.sub.m.n": "Wrong type"}; !maps.Equal(fields, want) {
		t.Errorf("fields = %v, want %v", fields, want)
	}
}

// A path of dots can be split in a number of ways that grows with its length: the readings of a place
// are remembered, or this does not finish.
func TestDecode_WrongTypeOfAPathOfDotsIsQuick(t *testing.T) {
	for _, field := range []string{
		strings.Repeat("m.", 500) + "n",
		strings.Repeat("m.", 300) + "z",
	} {
		done := make(chan map[string]string, 1)
		go func() {
			fields, _ := refuseInto[jfHolder[pRecMap]](t, fail(field, "int"))
			done <- fields
		}()

		select {
		case fields := <-done:
			if want := map[string]string{"h": "Wrong type"}; !maps.Equal(fields, want) {
				t.Errorf("fields = %v, want %v", fields, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("the key of a path of %d bytes of dots was not built in 5s", len(field))
		}
	}
}
