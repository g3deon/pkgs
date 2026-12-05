package httpserver_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Types where a second decode, with json v2's own rules, stops on another member than the first one
// (json v1's options, legacy errors) did. The key is kept only when both stopped on the same fault.
type (
	// fcTwins have names that differ only in case: json v2 calls a member that folds to both ambiguous.
	fcTwins struct {
		A   int `json:"name"`
		B   int `json:"NAME"`
		Qty int `json:"qty"`
	}
	fcLink struct {
		URL  string `json:"url"`
		Link string `json:"URL"`
		Qty  int    `json:"qty"`
	}
	// fcStrAny has a `string` option on a type that cannot take it, which json v2 refuses.
	fcStrAny struct {
		A   any `json:"a,string"`
		Qty int `json:"qty"`
	}
	FcEmbName struct {
		A int `json:"name"`
	}
	fcEmbTwin struct {
		FcEmbName
		B string `json:"NAME"`
	}
	// fcNonce refuses a value it has already seen, as a replay guard does.
	fcNonce  string
	fcSigned struct {
		Nonce fcNonce `json:"nonce"`
		Qty   int     `json:"qty"`
	}
)

var fcSeen sync.Map

// fcNonces numbers the bodies of the replay test, which runs again under -cpu 1,4 in the same process.
var fcNonces atomic.Int64

func (n *fcNonce) UnmarshalJSON(b []byte) error {
	if _, dup := fcSeen.LoadOrStore(string(b), true); dup {
		return errors.New("replayed")
	}
	*n = fcNonce(b)
	return nil
}

// A body that stops on one member in the first decode and on another in the second names no key on
// json v2 (it would name the wrong one, which the client chooses by the case it spells a name in, and the
// key goes back to the client), and names the member of the first decode on json v1, which has no second
// decode. Never name, url, a or nonce.
func TestDecode_WrongTypeKeyIsLeftOutWhenTheSecondDecodeStopsElsewhere(t *testing.T) {
	tests := []struct {
		name     string
		run      func(*testing.T, string) (map[string]string, string)
		giveBody func() string
		wantV1   string
	}{
		{"names that fold to two fields", refuseInto[fcTwins], func() string { return `{"Name":1,"qty":"s"}` }, "qty"},
		{"the same, with url", refuseInto[fcLink], func() string { return `{"Url":"x","qty":"s"}` }, "qty"},
		{"a string option on an interface", refuseInto[fcStrAny], func() string { return `{"a":1,"qty":"s"}` }, "qty"},
		{"a replay guard", refuseInto[fcSigned], func() string {
			return fmt.Sprintf(`{"nonce":"n-%d","qty":"s"}`, fcNonces.Add(1))
		}, "qty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.wantV1
			if jsonV2 {
				want = "body"
			}

			fields, _ := tt.run(t, tt.giveBody())

			if wantFields := map[string]string{want: "Wrong type"}; !maps.Equal(fields, wantFields) {
				t.Errorf("fields = %v, want %v", fields, wantFields)
			}
		})
	}
}

// json v1 takes the embedded struct's field for the name (no error at all, so the handler runs); json v2
// puts the value into the twin that is a string and fails there, and names no key, since the walker's
// first declared fold is not json's.
func TestDecode_WrongTypeKeyOfAnEmbeddedStructWithACaseTwin(t *testing.T) {
	if !jsonV2 {
		t.Skip("json v1 accepts this body: there is no refusal to name")
	}

	fields, _ := refuseInto[fcEmbTwin](t, `{"Name":5}`)

	if wantFields := map[string]string{"body": "Wrong type"}; !maps.Equal(fields, wantFields) {
		t.Errorf("fields = %v, want %v", fields, wantFields)
	}
}

// A name with an escaped character is read back as it is: "~1" is the name x~1y, not x/y.
func TestDecode_WrongTypeKeyOfANameThatHoldsAnEscape(t *testing.T) {
	type tildeOne struct {
		T int `json:"x~1y"`
	}

	fields, _ := refuseInto[tildeOne](t, `{"x~1y":"s"}`)

	if wantFields := map[string]string{"x~1y": "Wrong type"}; !maps.Equal(fields, wantFields) {
		t.Errorf("fields = %v, want %v", fields, wantFields)
	}
}

// The alias idiom over twins: the method's Field is the name as the body spells it, and an exact match
// ends the reading (a folded pass after it would read it two ways and drop the key).
type (
	fcTwinLine struct {
		A int `json:"name"`
		B int `json:"NAME"`
	}
	fcTwinLineAlias fcTwinLine
	fcTwinLines     struct {
		Lines []fcTwinLineAlias `json:"lines"`
	}
)

func (l *fcTwinLineAlias) UnmarshalJSON(b []byte) error {
	var a fcTwinLine
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = fcTwinLineAlias(a)
	return nil
}

func TestDecode_WrongTypeKeyOfAMethodsFieldThatIsAnExactTwin(t *testing.T) {
	fields, _ := refuseInto[fcTwinLines](t, `{"lines":[{"NAME":"x"}]}`)

	if wantFields := map[string]string{"lines.NAME": "Wrong type"}; !maps.Equal(fields, wantFields) {
		t.Errorf("fields = %v, want %v", fields, wantFields)
	}
}

// fcHidden has an unexported field that json ignores, next to an exported one that matches its name.
type fcHidden struct {
	x jfLeaf
	X int
}

func TestDecode_WrongTypeKeyIgnoresAnUnexportedField(t *testing.T) {
	_ = fcHidden{}.x

	fields, _ := refuseInto[fcHidden](t, `{"x":"s"}`)

	if wantFields := map[string]string{"X": "Wrong type"}; !maps.Equal(fields, wantFields) {
		t.Errorf("fields = %v, want %v", fields, wantFields)
	}
}

// rcSelf is a pointer type that refers to itself: no number of dereferences reaches a non-pointer.
type rcSelf *rcSelf

// rcSelfHolder decodes itself and fails with a Field that crosses the pointer type that refers to
// itself, so the walk over the method's Field has to end on it.
type rcSelfHolder struct {
	X rcSelf `json:"x"`
}

func (*rcSelfHolder) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "number", Type: reflect.TypeFor[int](), Field: "x.q"}
}

type rcSelfRoot struct {
	In rcSelfHolder `json:"in"`
}

func TestDecode_WrongTypeKeyEndsOnAPointerTypeThatRefersToItself(t *testing.T) {
	want := "in.x.q" // json v1 prefixes the method's Field with the holder's path
	if jsonV2 {
		want = "in" // the method's Field cannot be read over the type, so the key stops at its holder
	}
	done := make(chan map[string]string, 1)
	go func() {
		fields, _ := refuseInto[rcSelfRoot](t, `{"in":{}}`)
		done <- fields
	}()
	select {
	case fields := <-done:
		if wantFields := map[string]string{want: "Wrong type"}; !maps.Equal(fields, wantFields) {
			t.Errorf("fields = %v, want %v", fields, wantFields)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Decode did not return: the walk follows a pointer type that refers to itself forever")
	}
}
