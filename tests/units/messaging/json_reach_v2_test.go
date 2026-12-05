//go:build goexperiment.jsonv2 && go1.27

package messaging_test

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"reflect"
	"testing"
	"time"
)

// sdFrom decodes itself with json v2's UnmarshalJSONFrom only.
type sdFrom struct{}

func (*sdFrom) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	_, err := dec.ReadValue()
	return err
}

func TestJSON_FieldPairIsLeftOutWhenATypeWithUnmarshalJSONFromIsReachable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  func(string) error
	}{
		{"a field", refuse[reachRoot[sdFrom]]},
		{"a slice", refuse[reachRoot[[]sdFrom]]},
		{"a map's value", refuse[reachRoot[map[string]*sdFrom]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(`{"bad":"x"}`)

			// json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
			requireField(t, err, "")
		})
	}
}

// time.Time has UnmarshalJSON, and is exempt from the rule only because json v2 decodes it with its own
// code: its errors carry json's own path and Type, which this test reads from encoding/json itself. If a
// release changes that, this fails, and the exemption must go.
func TestJSON_FieldPairOfATimeIsJSONsOwnPath(t *testing.T) {
	t.Parallel()
	type (
		inner struct {
			T time.Time `json:"t"`
		}
		root struct {
			In  inner                `json:"in"`
			L   []inner              `json:"l"`
			M   map[string]*inner    `json:"m"`
			Arr [1]time.Time         `json:"arr"`
			P   *time.Time           `json:"p"`
			Ms  map[string]time.Time `json:"ms"`
		}
	)
	tests := []struct {
		name      string
		body      string
		wantField string // the decoder's own Field
		wantPair  string
	}{
		{"a field", `{"in":{"t":5}}`, "in.t", "in.t"},
		{"in a slice", `{"l":[{},{"t":{}}]}`, "l.1.t", "l.t"},
		{"in a map", `{"m":{"k":{"t":true}}}`, "m.k.t", "m.t"},
		{"in an array", `{"arr":[5]}`, "arr.0", "arr"},
		{"behind a pointer", `{"p":5}`, "p", "p"},
		{"as a map's value", `{"ms":{"k":5}}`, "ms.k", "ms"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var v root
			var typeErr *json.UnmarshalTypeError
			if err := json.Unmarshal([]byte(tt.body), &v); !errors.As(err, &typeErr) {
				t.Fatalf("json.Unmarshal error = %v, want an UnmarshalTypeError", err)
			}
			if typeErr.Field != tt.wantField || typeErr.Type != reflect.TypeFor[time.Time]() {
				t.Fatalf("decoder's error has Field %q and Type %v, want %q and time.Time", typeErr.Field, typeErr.Type, tt.wantField)
			}

			err := refuse[root](tt.body)

			requireField(t, err, tt.wantPair)
		})
	}
}

// reachLevel nests a type in itself to give a graph of many types: with the answer cached per type a
// refusal costs the same whatever the graph, and without it every refusal walks the graph again.
type reachLevel[T any] struct {
	Bad int               `json:"bad"`
	A   T                 `json:"a"`
	B   []T               `json:"b"`
	C   map[string]*T     `json:"c"`
	D   [2]map[string][]T `json:"d"`
}

type (
	reachSmall = reachLevel[sdPlain]
	reachBig   = reachLevel[reachLevel[reachLevel[reachLevel[reachLevel[reachLevel[reachLevel[reachLevel[sdPlain]]]]]]]]
)

func TestJSON_TheAnswerForATypeIsCached(t *testing.T) {
	small := func() { _ = refuse[reachSmall](`{"bad":"x"}`) }
	big := func() { _ = refuse[reachBig](`{"bad":"x"}`) }
	small()
	big()

	allocsSmall := testing.AllocsPerRun(50, small)
	allocsBig := testing.AllocsPerRun(50, big)

	if allocsBig > allocsSmall {
		t.Errorf("a refusal of a big type allocates %v times, of a small one %v: the walk of the type graph is not cached", allocsBig, allocsSmall)
	}
}
