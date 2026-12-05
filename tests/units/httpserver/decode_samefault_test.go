package httpserver_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

// Types that json v2 refuses members of, which json v1's options let pass, next to the member that really
// fails: the key is the real one.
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

// Names that fold to two fields, a `string` option json v2 refuses and a replay guard: the first decode
// stops on the real fault on both settings, so the key is the same, except for the replay guard, a type
// that decodes itself (key "body" on json v2). Never name, url, a or nonce.
func TestDecode_WrongTypeKeyOfBodiesThatJSONv2RefusesDifferently(t *testing.T) {

	tests := []struct {
		name     string
		run      func(*testing.T, string) (map[string]string, string)
		giveBody func() string
		wantV1   string
		wantV2   string
	}{
		{"names that fold to two fields", refuseInto[fcTwins], func() string { return `{"Name":1,"qty":"s"}` }, "qty", "qty"},
		{"the same, with url", refuseInto[fcLink], func() string { return `{"Url":"x","qty":"s"}` }, "qty", "qty"},
		{"a string option on an interface", refuseInto[fcStrAny], func() string { return `{"a":1,"qty":"s"}` }, "qty", "qty"},
		{"a replay guard", refuseInto[fcSigned], func() string {
			return fmt.Sprintf(`{"nonce":"n-%d","qty":"s"}`, fcNonces.Add(1))
		}, "qty", ""}, // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			want := tt.wantV1
			if jsonV2 {
				want = tt.wantV2
			}

			fields, _ := tt.run(t, tt.giveBody())

			requireKey(t, fields, keyOf(want))
		})
	}
}

// json v1 takes the embedded struct's field for the name (no error at all); json v2 puts the value into
// the twin that is a string and fails there. The error's Type is string, and only the twin "NAME" is one,
// so the Field reads one way and the key is "NAME".
func TestDecode_WrongTypeKeyOfAnEmbeddedStructWithACaseTwin(t *testing.T) {
	if !jsonV2 {
		t.Skip("json v1 accepts this body: there is no refusal to name")
	}

	fields, _ := refuseInto[fcEmbTwin](t, `{"Name":5}`)

	requireKey(t, fields, "NAME")
}

// A name with an escaped character is read back as it is: "~1" is the name x~1y, not x/y.
func TestDecode_WrongTypeKeyOfANameThatHoldsAnEscape(t *testing.T) {

	type tildeOne struct {
		T int `json:"x~1y"`
	}

	fields, _ := refuseInto[tildeOne](t, (`{"x~1y":"s"}`))

	requireKey(t, fields, keyOf("x~1y"))
}

// Twins in a slice: the Field spells the name as the body does, an exact match ends the reading (a folded
// pass after it would read it two ways and drop the key).
type (
	fcTwinLine struct {
		A int `json:"name"`
		B int `json:"NAME"`
	}
	fcTwinLines struct {
		Lines []fcTwinLine `json:"lines"`
	}
)

func TestDecode_WrongTypeKeyOfAFieldThatIsAnExactTwin(t *testing.T) {

	fields, _ := refuseInto[fcTwinLines](t, (`{"lines":[{"NAME":"x"}]}`))

	requireKey(t, fields, keyOf("lines.NAME"))
}
