package httpserver_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// Members that json v2 refuses and json v1's options let pass (a name that folds to two fields, a
// `string` option on a slice, a struct json cannot fill), deeper in the body than the real fault and in a
// place whose path ends with the fault's path. The key is the real fault's, exactly, on both settings:
// it comes from the first decode, which stops on the real one, and the Field has one reading.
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

func TestDecode_WrongTypeKeyNamesTheRealFaultNextToAnEarlierRefusedMember(t *testing.T) {

	_ = jxOpaque{}.v
	_ = jxOpaque2{}.w
	tests := []struct {
		name string
		run  func(*testing.T, string) (map[string]string, string)
		body string
		want string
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

			fields, _ := tt.run(t, tt.body)

			requireKey(t, fields, keyOf(tt.want))
		})
	}
}

// fxRoot holds a type that decodes itself. A method must never run twice for a body, whatever the
// setting: the package decodes once, and its key never needs a second run.
type (
	fxRoot struct {
		H fxCount `json:"h"`
	}
	fxCount struct {
		Qty int `json:"qty"`
	}
)

var (
	fxCalls sync.Map // body id (int64) to the number of times the method ran
	// fxIDs numbers the bodies: the test runs again under -cpu 1,4 in the same process.
	fxIDs atomic.Int64
)

func (*fxCount) UnmarshalJSON(b []byte) error {
	var in struct{ ID int64 }
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	n, _ := fxCalls.LoadOrStore(in.ID, new(atomic.Int64))
	n.(*atomic.Int64).Add(1)
	return &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[int](), Field: "qty"}
}

func TestJSON_AMethodNeverRunsTwice(t *testing.T) {

	id := fxIDs.Add(1)

	fields, _ := refuseInto[fxRoot](t, (fmt.Sprintf(`{"h":{"id":%d}}`, id)))

	n, _ := fxCalls.Load(id)
	if got := n.(*atomic.Int64).Load(); got != 1 {
		t.Errorf("the method ran %d times, want 1", got)
	}
	want := "h.qty" // json v1 prefixes the method's Field with the holder's path
	if jsonV2 {
		want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	}
	requireKey(t, fields, keyOf(want))
}

// jxNum holds a json.Number, which reports no Field under legacy semantics.
type jxNum struct {
	Num json.Number `json:"num"`
}

// A json.Number is refused with its field on json v1; json v2 gives its own error, a type that decodes
// itself, so no key there.
func TestDecode_WrongTypeKeyOfAJSONNumber(t *testing.T) {

	want := "num"
	if jsonV2 {
		want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	}

	fields, _ := refuseInto[jxNum](t, (`{"num":{}}`))

	requireKey(t, fields, keyOf(want))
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

	fields, _ := refuseInto[jxFold](t, (`{"Name":5}`))

	requireKey(t, fields, keyOf("name"))
}
