package messaging_test

import (
	"sync"
	"testing"
	"time"
)

// On json v2 the pair is left out when a type that decodes itself is reachable from T, wherever the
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

func TestJSON_FieldPairIsLeftOutWhenATypeThatDecodesItselfIsReachable(t *testing.T) {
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
			want := "bad"
			if jsonV2 {
				want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
			}

			err := tt.run(`{"bad":"x"}`)

			requireField(t, err, want)
		})
	}
}

// What is not reachable by json is not a reason to leave the pair out: a field json skips (unexported, or
// tagged "-"), a type with no method, and time.Time, which json v2 decodes with its own code.
func TestJSON_FieldPairIsKeptWhenNoTypeThatDecodesItselfIsReachable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  func(string) error
	}{
		{"a type with no method", refuse[reachRoot[sdPlain]]},
		{"an unexported field and a field tagged -", refuse[reachRoot[sdHidden]]},
		{"a time.Time", refuse[reachRoot[time.Time]]},
		{"a pointer to a time.Time", refuse[reachRoot[*time.Time]]},
		{"a slice of time.Time", refuse[reachRoot[[]time.Time]]},
		{"a map of pointers to time.Time", refuse[reachRoot[map[string]*time.Time]]},
		{"an interface", refuse[reachRoot[any]]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(`{"bad":"x"}`)

			requireField(t, err, "bad")
		})
	}
}

// The answer for a type is the same for every handler on every goroutine, and a type that refers to
// itself ends.
func TestJSON_FieldPairIsTheSameOnManyGoroutines(t *testing.T) {
	t.Parallel()
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if err := refuse[reachRoot[sdSelf]](`{"bad":"x"}`); jsonV2 == hasPair(err) {
					t.Errorf("error = %v, want a pair only on json v1", err)
					return
				}
				if err := refuse[reachRoot[sdPlain]](`{"bad":"x"}`); !hasPair(err) {
					t.Errorf("error = %v, want a pair", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// T itself decodes itself: json v1 passes its error on with the Field it chose, json v2 names no field.
func TestJSON_FieldPairIsLeftOutWhenTDecodesItself(t *testing.T) {
	t.Parallel()
	want := "q"
	if jsonV2 {
		want = "" // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
	}

	err := refuse[jyText](`"x"`)

	requireField(t, err, want)
}
