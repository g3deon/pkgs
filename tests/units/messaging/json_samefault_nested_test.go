package messaging_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// A second decode with json v2's own rules can stop on a member that json v1's options let pass (a name
// that folds to two fields, a `string` option on a slice, a struct json cannot fill), deeper in the body
// than the fault the first decode reported, and in a place whose path ends with the fault's path. The
// pair then must not name that member: the sender chooses it. Every type below has such a member at one
// depth and the real fault at another; json v1, with no second decode, names the real one.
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
	// jxOpaque2 and jxTwo are two struct types: the member json v2 stops on and the fault do not have the
	// same Go type.
	jxOpaque2 struct{ w int }
	jxTwoRoot struct {
		In  jxOpIn    `json:"in"`
		Tok jxOpaque2 `json:"tok"`
	}
)

func TestJSON_FieldPairIsLeftOutWhenAnEarlierMemberOfTheSameTypeIsRefused(t *testing.T) {
	t.Parallel()
	_ = jxOpaque{}.v
	_ = jxOpaque2{}.w
	tests := []struct {
		name   string
		run    func(string) error
		body   string
		wantV1 string
	}{
		{"a case twin at two depths", refuse[jxTwRoot], `{"in":{"Name":1},"name":5}`, "name"},
		{"a case twin at two depths, spelled in another case", refuse[jxTwRoot], `{"in":{"Name":1},"Name":5}`, "name"},
		{"a string option on a nested slice, a twin of it at the root", refuse[jxQuery], `{"filter":{"ids":[1]},"ids":"x"}`, "ids"},
		{"an opaque struct at two depths", refuse[jxOpRoot], `{"in":{"tok":{}},"tok":5}`, "tok"},
		{"an atomic.Int64 at two depths", refuse[jxCntRoot], `{"a":{"n":{}},"n":5}`, "n"},
		{"a type that refers to itself", refuse[jxSelf], `{"self":{"sl":[1]},"sl":"x"}`, "sl"},
		{"two different struct types", refuse[jxTwoRoot], `{"in":{"tok":{}},"tok":5}`, "tok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := tt.wantV1
			if jsonV2 {
				want = ""
			}

			err := tt.run(tt.body)

			requireField(t, err, want)
		})
	}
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
func TestJSON_FieldPairOfAMethodThatAnswersDifferentlyTheSecondTime(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		diff   string
		wantV2 string
	}{
		{"the same error", "none", "h.qty"},
		{"another Field", "field", ""},
		{"another Type", "type", ""},
		{"another Value", "value", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := "h.qty" // json v1 asks the method once
			if jsonV2 {
				want = tt.wantV2
			}

			err := refuse[fxRoot](fmt.Sprintf(`{"h":{"id":%d,"diff":%q}}`, fxIDs.Add(1), tt.diff))

			requireField(t, err, want)
		})
	}
}

// jxNum holds a json.Number, which reports no Field under legacy semantics.
type jxNum struct {
	Num json.Number `json:"num"`
}

// A json.Number is refused by json v2 with a path and no Field to compare, and the pair is its name.
func TestJSON_FieldPairOfAJSONNumber(t *testing.T) {
	t.Parallel()

	err := refuse[jxNum](`{"num":{}}`)

	requireField(t, err, "num")
}

// jxFold holds a twin of its own member under another case, and a member of its own type: json v2 stops
// on the member "Name" as ambiguous, and json v1 puts the 5 into the first of the two, a jxFold, and fails
// there. Both stop on the same member, which json v2 reports under the name of the field: the pair is
// "name" on both, and is the field that json v1 names.
type jxFold struct {
	Self *jxFold `json:"name"`
	B    int     `json:"NAME"`
}

func TestJSON_FieldPairOfAFoldedTwinOfItsOwnType(t *testing.T) {
	t.Parallel()

	err := refuse[jxFold](`{"Name":5}`)

	requireField(t, err, "name")
}
