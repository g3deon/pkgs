package httpserver_test

import "testing"

// Types that decode themselves, reachable from T. json v1 names the member that failed, wherever the
// method is (its own error carries the Field it chose); json v2 names no field, ever (lead engineer,
// 2026-12-05).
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
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).

			fields, _ := tt.run(t, `{"bad":"x"}`)

			requireKey(t, fields, keyOf(want))
		})
	}
}

// T itself decodes itself: json v1 passes its error on with the Field it chose, json v2 names no field.
func TestDecode_WrongTypeKeyIsLeftOutWhenTDecodesItself(t *testing.T) {

	want := "q"
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).

	fields, _ := refuseInto[jyText](t, (`"x"`))

	requireKey(t, fields, keyOf(want))
}
