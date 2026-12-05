//go:build goexperiment.jsonv2 && go1.27

package httpserver_test

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"go.g3deon.com/pkgs/httpserver"
	"io"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// sdFrom decodes itself with json v2's UnmarshalJSONFrom only.
type sdFrom struct{}

func (*sdFrom) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	_, err := dec.ReadValue()
	return err
}

func TestDecode_WrongTypeKeyIsLeftOutWhenATypeWithUnmarshalJSONFromIsReachable(t *testing.T) {

	tests := []struct {
		name string
		run  func(*testing.T, string) (map[string]string, string)
	}{
		{"a field", refuseInto[reachRoot[sdFrom]]},
		{"a slice", refuseInto[reachRoot[[]sdFrom]]},
		{"a map's value", refuseInto[reachRoot[map[string]*sdFrom]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			fields, _ := tt.run(t, `{"bad":"x"}`)

			// json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
			requireKey(t, fields, "body")
		})
	}
}

// time.Time has UnmarshalJSON, and is exempt from the rule only because json v2 decodes it with its own
// code: its errors carry json's own path and Type, which this test reads from encoding/json itself. If a
// release changes that, this fails, and the exemption must go.
func TestDecode_WrongTypeKeyOfATimeIsJSONsOwnPath(t *testing.T) {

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

			var v root
			var typeErr *json.UnmarshalTypeError
			if err := json.Unmarshal([]byte(tt.body), &v); !errors.As(err, &typeErr) {
				t.Fatalf("json.Unmarshal error = %v, want an UnmarshalTypeError", err)
			}
			if typeErr.Field != tt.wantField || typeErr.Type != reflect.TypeFor[time.Time]() {
				t.Fatalf("decoder's error has Field %q and Type %v, want %q and time.Time", typeErr.Field, typeErr.Type, tt.wantField)
			}

			fields, _ := refuseInto[root](t, tt.body)

			requireKey(t, fields, keyOf(tt.wantPair))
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

func TestDecode_TheAnswerForATypeIsCached(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 4 << 20})
	srv.Group("").Post("/small", func(c *httpserver.Ctx) error { return c.Decode(new(reachSmall)) })
	srv.Group("").Post("/big", func(c *httpserver.Ctx) error { return c.Decode(new(reachBig)) })
	post := func(path string) func() {
		return func() {
			req := httptest.NewRequest("POST", path, strings.NewReader(`{"bad":"x"}`))
			req.Header.Set("Content-Type", jsonType)
			res, err := srv.Test(req)
			if err != nil {
				t.Fatalf("srv.Test: %v", err)
			}
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}
	small, big := post("/small"), post("/big")
	small()
	big()

	allocsSmall := testing.AllocsPerRun(300, small)
	allocsBig := testing.AllocsPerRun(300, big)

	// The request costs the same for both but for the walk of the type graph, whose map grows with the
	// graph: a few allocations, where the answer cached per type costs none.
	if allocsBig-allocsSmall > 1 {
		t.Errorf("a refusal of a big type allocates %v times, of a small one %v: the walk of the type graph is not cached", allocsBig, allocsSmall)
	}
}
