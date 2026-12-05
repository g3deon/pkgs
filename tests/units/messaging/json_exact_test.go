package messaging_test

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
)

// The reproductions of an earlier check (JY-1 to JY-3): each type below gave a wrong pair on json v2 when
// the pair came from a second decode. json v2 now names no field, ever, and json v1 takes its Field from
// the type and is unchanged.

type (
	// jyP1 refuses a `string` option on a slice on json v2 and ignores it on json v1.
	jyP1Inner struct {
		B []int            `json:"b,string"`
		N map[string][]int `json:"n"`
	}
	jyP1Root struct {
		M map[string]jyP1Inner `json:"m"`
	}
	// jyP2 has names that differ only in case.
	jyP2Inner struct {
		A int            `json:"name"`
		B int            `json:"NAME"`
		N map[string]int `json:"n"`
	}
	jyP2Root struct {
		M map[string]jyP2Inner `json:"m"`
	}
	// jyP4 has a struct with no exported field, which json v2 refuses an object for.
	jyOpaque  struct{ v int }
	jyP4Inner struct {
		Op jyOpaque            `json:"op"`
		N  map[string]jyOpaque `json:"n"`
	}
	jyP4Root struct {
		M map[string]jyP4Inner `json:"m"`
	}
	// jyP5 has an atomic.Int64, which json v2 refuses an object for.
	jyP5Inner struct {
		C atomic.Int64            `json:"c"`
		N map[string]atomic.Int64 `json:"n"`
	}
	jyP5Root struct {
		M map[string]jyP5Inner `json:"m"`
	}
	// jyP6 has a tag with a dot next to a map under the first half of it.
	jyP6Ax struct {
		B []int `json:"b,string"`
	}
	jyP6Root struct {
		AX jyP6Ax           `json:"a.x"`
		A  map[string][]int `json:"a"`
	}
	// jySelf refers to itself through a pointer and a map.
	jySelf struct {
		Self *jySelf            `json:"self"`
		Kids map[string]*jySelf `json:"kids"`
		SL   []int              `json:"sl,string"`
	}
)

// A dot in a map key (or in a tag) makes two different pointers read as one dotted Field: the sender
// writes the key. The Field then has more than one reading over the type, so there is no pair on json v2;
// json v1 names the member from the type.
func TestJSON_FieldPairIsLeftOutWhenTheFieldHasTwoReadings(t *testing.T) { // JY-1
	t.Parallel()
	tests := []struct {
		name   string
		run    func(string) error
		body   string
		wantV1 string
	}{
		{"a string option on a slice, a key with dots", refuse[jyP1Root], `{"m":{"k.n.z":{"b":[1]},"k":{"n":{"z.b":"x"}}}}`, "m.n"},
		{"case twins, a key with dots", refuse[jyP2Root], `{"m":{"k.n.z":{"Name":1},"k":{"n":{"z.Name":"x"}}}}`, "m.n"},
		{"an opaque struct, a key with dots", refuse[jyP4Root], `{"m":{"k.n.z":{"op":{}},"k":{"n":{"z.op":5}}}}`, "m.n"},
		{"an atomic.Int64, a key with dots", refuse[jyP5Root], `{"m":{"k.n.z":{"c":{}},"k":{"n":{"z.c":"s"}}}}`, "m.n"},
		{"a tag with a dot and a map", refuse[jyP6Root], `{"a.x":{"b":[1]},"a":{"x.b":"s"}}`, "a"},
		{"a type that refers to itself through a map", refuse[jySelf], `{"kids":{"x.self":{"sl":[1]},"x":{"self":{"sl":"s"}}}}`, "kids.self.sl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := tt.wantV1
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).

			err := tt.run(tt.body)

			requireField(t, err, want)
		})
	}
}

// jyUniq refuses a value it has seen before, as a replay or uniqueness guard does: the same error, at
// another member.
type (
	jyUniq string
	jyPair struct {
		X jyUniq `json:"x"`
		Y jyUniq `json:"y"`
	}
)

var (
	jySeen sync.Map
	// jyIDs numbers the bodies: the test runs again under -cpu 1,4 in the same process.
	jyIDs atomic.Int64
)

func (u *jyUniq) UnmarshalJSON(b []byte) error {
	if _, again := jySeen.LoadOrStore(string(b), true); again {
		return &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[jyUniq]()}
	}
	*u = jyUniq(b)
	return nil
}

// A method must never run twice: a stateful one answers at the member the sender chooses. json v2 names
// no member (the type decodes itself); json v1 names the one that failed.
func TestJSON_FieldPairOfAStatefulMethodIsLeftOut(t *testing.T) { // JY-2
	t.Parallel()
	id := jyIDs.Add(1)

	err := refuse[jyPair](fmt.Sprintf(`{"x":"id%d","y":"id%d"}`, id, id))

	want := "y"
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	requireField(t, err, want)
}

// jyText decodes itself from text and fails with a Field relative to itself, which the walk would read
// over the root: the root has a member with that name and type. json v1 puts the holder's path in front
// of it ("o.q"); json v2 gives the Field as it is.
type (
	jyText struct{ Q int }
	jyRoot struct {
		O jyText `json:"o"`
		Q int    `json:"q"`
	}
)

var _ encoding.TextUnmarshaler = (*jyText)(nil)

func (*jyText) UnmarshalText([]byte) error {
	return &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[int](), Field: "q"}
}

func TestJSON_FieldPairOfATypeWithARelativeFieldIsLeftOut(t *testing.T) { // JY-3
	t.Parallel()

	err := refuse[jyRoot](`{"o":"x"}`)

	want := "o.q"
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	requireField(t, err, want)
}
