package httpserver_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// A second decode with json v2's own rules can stop on a member that json v1's options let pass (a name
// that folds to two fields, a `string` option on a slice, a struct json cannot fill), deeper in the body
// than the fault the first decode reported, and in a place whose path ends with the fault's path. The key
// then must not name that member: the client chooses it, and the key goes back to it. Every type below
// has such a member at one depth and the real fault at another; json v1, with no second decode, names
// the real one.
type (
	// jxTw holds two members that differ only in case, twice: deep ("in") and at the root ("name").
	jxTw struct {
		A int `json:"name"`
		B int `json:"NAME"`
	}
	jxTwRoot struct {
		In  jxTw `json:"in"`
		Who jxTw `json:"name"`
	}
	// jxFilter has a `string` option on a slice, which json v1 ignores and json v2 refuses.
	jxFilter struct {
		IDs []int64 `json:"ids,string"`
	}
	jxQuery struct {
		Filter jxFilter `json:"filter"`
		IDs    []int64  `json:"ids"`
	}
	// jxOpaque has a field and no exported one: json v2 refuses an object for it.
	jxOpaque struct{ v int }
	jxOpIn   struct {
		Tok jxOpaque `json:"tok"`
	}
	jxOpRoot struct {
		In  jxOpIn   `json:"in"`
		Tok jxOpaque `json:"tok"`
	}
	jxCnt struct {
		N atomic.Int64 `json:"n"`
	}
	jxCntRoot struct {
		A jxCnt        `json:"a"`
		N atomic.Int64 `json:"n"`
	}
	// jxSelf refers to itself: the member that json v2 refuses is one level down, and the fault is at the
	// root, under the same name.
	jxSelf struct {
		Self *jxSelf `json:"self"`
		SL   []int   `json:"sl,string"`
	}
	// jxOpaque2 is a second struct type: the member json v2 stops on and the fault do not have the same
	// Go type.
	jxOpaque2 struct{ w int }
	jxTwoRoot struct {
		In  jxOpIn    `json:"in"`
		Tok jxOpaque2 `json:"tok"`
	}
)

func requireKey(t *testing.T, fields map[string]string, want string) {
	t.Helper()
	if wantFields := map[string]string{want: "Wrong type"}; !maps.Equal(fields, wantFields) {
		t.Errorf("fields = %v, want %v", fields, wantFields)
	}
}

func TestDecode_WrongTypeKeyIsLeftOutWhenAnEarlierMemberOfTheSameTypeIsRefused(t *testing.T) {
	_ = jxOpaque{}.v
	_ = jxOpaque2{}.w
	tests := []struct {
		name   string
		run    func(*testing.T, string) (map[string]string, string)
		body   string
		wantV1 string
	}{
		{"a case twin at two depths", refuseInto[jxTwRoot], `{"in":{"Name":1},"name":5}`, "name"},
		{"a case twin at two depths, spelled in another case", refuseInto[jxTwRoot], `{"in":{"Name":1},"Name":5}`, "name"},
		{"a string option on a nested slice, a twin of it at the root", refuseInto[jxQuery], `{"filter":{"ids":[1]},"ids":"x"}`, "ids"},
		{"an opaque struct at two depths", refuseInto[jxOpRoot], `{"in":{"tok":{}},"tok":5}`, "tok"},
		{"an atomic.Int64 at two depths", refuseInto[jxCntRoot], `{"a":{"n":{}},"n":5}`, "n"},
		{"a type that refers to itself", refuseInto[jxSelf], `{"self":{"sl":[1]},"sl":"x"}`, "sl"},
		{"two different struct types", refuseInto[jxTwoRoot], `{"in":{"tok":{}},"tok":5}`, "tok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.wantV1
			if jsonV2 {
				want = "body"
			}

			fields, _ := tt.run(t, tt.body)

			requireKey(t, fields, want)
		})
	}
}

// A json.Number reports no Field under legacy semantics: the re-decode stops on it with a path and no
// Field to compare, and the key is its name.
func TestDecode_WrongTypeKeyOfAJSONNumber(t *testing.T) {
	fields, _ := refuseInto[jxNum](t, `{"num":{}}`)

	requireKey(t, fields, "num")
}

// fxRoot holds a type that decodes itself and answers with a type error. The second time it is asked
// about a body it answers with an error that differs from the first by one member.
type (
	fxRoot struct {
		H fxFlip `json:"h"`
	}
	fxFlip struct {
		Qty int `json:"qty"`
	}
)

var (
	fxSeen sync.Map
	// fxIDs numbers the bodies: the test runs again under -cpu 1,4 in the same process.
	fxIDs atomic.Int64
)

func (*fxFlip) UnmarshalJSON(b []byte) error {
	var in struct {
		ID   int64
		Diff string
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	err := &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[int](), Field: "qty"}
	if _, again := fxSeen.LoadOrStore(in.ID, true); again {
		switch in.Diff {
		case "field":
			err.Field = "other"
		case "type":
			err.Type = reflect.TypeFor[string]()
		case "value":
			err.Value = "number"
		}
	}
	return err
}

// A method's type error is trusted when the second decode gets the same one: the same Field, Type and
// Value. One that differs in any of the three is not the fault the first decode reported.
func TestDecode_WrongTypeKeyOfAMethodThatAnswersDifferentlyTheSecondTime(t *testing.T) {
	tests := []struct {
		name   string
		diff   string
		wantV2 string
	}{
		{"the same error", "none", "h.qty"},
		{"another Field", "field", "body"},
		{"another Type", "type", "body"},
		{"another Value", "value", "body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := "h.qty" // json v1 asks the method once
			if jsonV2 {
				want = tt.wantV2
			}

			fields, _ := refuseInto[fxRoot](t, fmt.Sprintf(`{"h":{"id":%d,"diff":%q}}`, fxIDs.Add(1), tt.diff))

			requireKey(t, fields, want)
		})
	}
}

// jxNum holds a json.Number, which reports no Field under legacy semantics.
type jxNum struct {
	Num json.Number `json:"num"`
}

// jxFold holds a twin of its own member under another case, and a member of its own type: json v2 stops
// on the member "Name" as ambiguous, and json v1 puts the 5 into the first of the two, a jxFold, and fails
// there. Both stop on the same member, which json v2 reports under the name of the field: the key is
// "name" on both, and is the field that json v1 names.
type jxFold struct {
	Self *jxFold `json:"name"`
	B    int     `json:"NAME"`
}

func TestDecode_WrongTypeKeyOfAFoldedTwinOfItsOwnType(t *testing.T) {
	fields, _ := refuseInto[jxFold](t, `{"Name":5}`)

	requireKey(t, fields, "name")
}
