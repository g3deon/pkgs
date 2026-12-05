//go:build goexperiment.jsonv2 && go1.27

package messaging_test

import (
	"strings"
	"testing"
	"time"
)

// On json v2 the Field of the decoder's error is the payload's own path (names as the payload spells
// them, slice indexes and map keys, joined by dots). The pair keeps it only when it reads over the type
// in exactly one way and the reading ends on the error's Type. These are the readings: each type has a
// shape that makes the Field read one way, two ways or no way, and a body that gives that Field.
type (
	// roEnds: the key "x.a" is also the member "a" of the key "x", and that reading ends on a string,
	// not on the int that failed.
	roEndsA struct {
		N string `json:"n"`
	}
	roEndsInner struct {
		A roEndsA `json:"a"`
		N int     `json:"n"`
	}
	roEnds struct {
		M map[string]roEndsInner `json:"m"`
	}
	// roEmptyIndex: the key "k." followed by an index is also the key "k" followed by an empty token,
	// which is no slice index, and then the member "0".
	roEmptyZ struct {
		Q int `json:"q"`
	}
	roEmptyL struct {
		Z roEmptyZ `json:"0"`
		Q int      `json:"q"`
	}
	roEmpty struct {
		M map[string][]roEmptyL `json:"m"`
	}
	// roSplit: every way to split the path gives the same names.
	roSplit struct {
		MM map[string]map[string]int `json:"mm"`
	}
)

func TestJSON_FieldPairIsKeptOnlyWhenTheFieldReadsOneWay(t *testing.T) {
	t.Parallel()
	long := func(n int) string { return strings.Repeat("k", n) }
	tests := []struct {
		name string
		run  func(string) error
		body string
		want string
	}{
		{"a reading that ends elsewhere is not one", refuse[roEnds], `{"m":{"x.a":{"n":"s"}}}`, "m.n"},
		{"every split gives the same names", refuse[roSplit], `{"mm":{"a":{"b.c":"s"}}}`, "mm"},
		{"an empty token is no slice index", refuse[roEmpty], `{"m":{"k.":[{"q":"x"}]}}`, "m.q"},
		{"names in another case", refuse[amb], `{"M":{"ZA":{"N":"s"}}}`, "m.n"},
		{"an empty map key ends the Field", refuse[wByKey], `{"byKey":{"":5}}`, "byKey"},
		{"an index of 10", refuse[wLines], `{"lines":[{},{},{},{},{},{},{},{},{},{},{"qty":"s"}]}`, "lines.qty"},
		{"an index of 100", refuse[wLines], `{"lines":[` + strings.Repeat(`{},`, 100) + `{"qty":"s"}]}`, "lines.qty"},
		// "byKey." and ".qty" are 10 bytes: a Field of 1024 bytes is read, one of 1025 is not.
		{"a Field of 1024 bytes", refuse[wByKey], `{"byKey":{"` + long(1014) + `":{"qty":"s"}}}`, "byKey.qty"},
		{"a Field of 1025 bytes", refuse[wByKey], `{"byKey":{"` + long(1015) + `":{"qty":"s"}}}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(tt.body)

			requireField(t, err, tt.want)
			if strings.Contains(err.Error(), "kkkk") {
				t.Errorf("error = %q, want nothing of the payload", err)
			}
		})
	}
}

// A path of dots can be split in a number of ways that grows with its length: the readings of a place
// are remembered, or this does not finish.
func TestJSON_FieldPairOfAPathOfDotsIsQuick(t *testing.T) {
	t.Parallel()
	for _, key := range []string{
		strings.Repeat("m.", 500) + "n",
		strings.Repeat("m.", 300) + "z",
	} {
		done := make(chan error, 1)
		go func() { done <- refuse[wRecMap](`{"m":{"` + key + `":{"n":"x"}}}`) }()

		select {
		case err := <-done:
			requireField(t, err, "")
		case <-time.After(5 * time.Second):
			t.Fatalf("the pair of a key of %d bytes of dots was not built in 5s", len(key))
		}
	}
}
