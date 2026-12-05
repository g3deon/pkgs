package messaging_test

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

func TestJSON_FieldPairWithATypeThatDecodesItselfReachable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  func(string) error
	}{
		{"a type with UnmarshalJSON", refuse[reachRoot[sdJSON]]},
		{"a type with UnmarshalText", refuse[reachRoot[sdText]]},
		{"through a pointer", refuse[reachRoot[*sdJSON]]},
		{"through a slice", refuse[reachRoot[[]sdJSON]]},
		{"through an array", refuse[reachRoot[[2]sdText]]},
		{"through a map's value", refuse[reachRoot[map[string]sdJSON]]},
		{"through a map's key", refuse[reachRoot[map[sdText]int]]},
		{"through a struct's field", refuse[reachRoot[sdInner]]},
		{"through an embedded struct", refuse[reachRoot[sdEmbedded]]},
		{"through the fields of a struct in an array in a struct", refuse[reachRoot[sdDeep]]},
		{"through a chain of pointers, slices and maps", refuse[reachRoot[map[string][]*sdDeep]]},
		{"through a type that refers to itself", refuse[reachRoot[sdSelf]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			want := "bad" // json v1

			err := tt.run(`{"bad":"x"}`)

			requireField(t, err, want)
		})
	}
}

// T itself decodes itself: json v1 passes its error on with the Field it chose, json v2 names no field.
func TestJSON_FieldPairWhenTDecodesItself(t *testing.T) {
	t.Parallel()
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	want := "q" // json v1

	err := refuse[jyText](`"x"`)

	requireField(t, err, want)
}
