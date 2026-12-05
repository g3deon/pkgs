package httpserver_test

import (
	"go.g3deon.com/pkgs/httpserver"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// On json v2 the key is left out when a type that decodes itself is reachable from T, wherever the
// member that failed is: the rule does not look at where the method is, only at whether the error can be
// a method's. json v1 has no such rule: it names the member.
type (
	sdJSON  struct{}
	sdText  struct{}
	sdPlain struct{ N int }

	sdInner struct {
		In sdJSON `json:"in"`
	}
	sdEmbedded struct {
		sdInner
	}
	sdHidden struct {
		hidden sdJSON
		Hide   sdJSON `json:"-"`
	}
	sdDeep struct {
		In [1]sdText `json:"in"`
	}
	// sdSelf refers to itself through a pointer, a slice and a map, with a method type at the bottom.
	sdSelf struct {
		Next *sdSelf            `json:"next"`
		List []sdSelf           `json:"list"`
		Kids map[string]*sdSelf `json:"kids"`
		Leaf sdText             `json:"leaf"`
	}
)

func (*sdJSON) UnmarshalJSON([]byte) error  { return nil }
func (*sdText) UnmarshalText([]byte) error  { return nil }
func (sdText) MarshalText() ([]byte, error) { return nil, nil }

// reachRoot has a member that fails ("bad") and one that holds T, which the body never sets.
type reachRoot[T any] struct {
	Bad int `json:"bad"`
	X   T   `json:"x"`
}

func TestDecode_WrongTypeKeyIsLeftOutWhenATypeThatDecodesItselfIsReachable(t *testing.T) {

	tests := []struct {
		name string
		run  func(*testing.T, string) (map[string]string, string)
	}{
		{"a type with UnmarshalJSON", refuseInto[reachRoot[sdJSON]]},
		{"a type with UnmarshalText", refuseInto[reachRoot[sdText]]},
		{"through a pointer", refuseInto[reachRoot[*sdJSON]]},
		{"through a slice", refuseInto[reachRoot[[]sdJSON]]},
		{"through an array", refuseInto[reachRoot[[2]sdText]]},
		{"through a map's value", refuseInto[reachRoot[map[string]sdJSON]]},
		{"through a map's key", refuseInto[reachRoot[map[sdText]int]]},
		{"through a struct's field", refuseInto[reachRoot[sdInner]]},
		{"through an embedded struct", refuseInto[reachRoot[sdEmbedded]]},
		{"through the fields of a struct in an array in a struct", refuseInto[reachRoot[sdDeep]]},
		{"through a chain of pointers, slices and maps", refuseInto[reachRoot[map[string][]*sdDeep]]},
		{"through a type that refers to itself", refuseInto[reachRoot[sdSelf]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			want := "bad"
			if jsonV2 {
				want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
			}

			fields, _ := tt.run(t, `{"bad":"x"}`)

			requireKey(t, fields, keyOf(want))
		})
	}
}

// What is not reachable by json is not a reason to leave the key out: a field json skips (unexported, or
// tagged "-"), a type with no method, and time.Time, which json v2 decodes with its own code.
func TestDecode_WrongTypeKeyIsKeptWhenNoTypeThatDecodesItselfIsReachable(t *testing.T) {

	tests := []struct {
		name string
		run  func(*testing.T, string) (map[string]string, string)
	}{
		{"a type with no method", refuseInto[reachRoot[sdPlain]]},
		{"an unexported field and a field tagged -", refuseInto[reachRoot[sdHidden]]},
		{"a time.Time", refuseInto[reachRoot[time.Time]]},
		{"a pointer to a time.Time", refuseInto[reachRoot[*time.Time]]},
		{"a slice of time.Time", refuseInto[reachRoot[[]time.Time]]},
		{"a map of pointers to time.Time", refuseInto[reachRoot[map[string]*time.Time]]},
		{"an interface", refuseInto[reachRoot[any]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			fields, _ := tt.run(t, `{"bad":"x"}`)

			requireKey(t, fields, "bad")
		})
	}
}

// The answer for a type is the same for every request on every goroutine, and a type that refers to
// itself ends.
func TestDecode_WrongTypeKeyIsTheSameOnManyGoroutines(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 4 << 20})
	post := func(path string, into func() any) {
		srv.Group("").Post(path, func(c *httpserver.Ctx) error {
			v := into()
			return c.Decode(v)
		})
	}
	post("/self", func() any { return new(reachRoot[sdSelf]) })
	post("/plain", func() any { return new(reachRoot[sdPlain]) })
	want := map[string]string{"/self": "bad", "/plain": "bad"}
	if jsonV2 {
		want["/self"] = "body"
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				for path, key := range want {
					req := httptest.NewRequest("POST", path, strings.NewReader(`{"bad":"x"}`))
					req.Header.Set("Content-Type", jsonType)
					res, err := srv.Test(req)
					if err != nil {
						t.Errorf("srv.Test: %v", err)
						return
					}
					raw, _ := io.ReadAll(res.Body)
					res.Body.Close()
					if !strings.Contains(string(raw), `"`+key+`":"Wrong type"`) {
						t.Errorf("%s: answer = %s, want the key %q", path, raw, key)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

// T itself decodes itself: json v1 passes its error on with the Field it chose, json v2 names no field.
func TestDecode_WrongTypeKeyIsLeftOutWhenTDecodesItself(t *testing.T) {

	want := "q"
	if jsonV2 {
		want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	}

	fields, _ := refuseInto[jyText](t, (`"x"`))

	requireKey(t, fields, keyOf(want))
}
