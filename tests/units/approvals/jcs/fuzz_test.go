package jcs_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Seeds that reach every rule of the reader. testdata/fuzz/<Name>/ holds the same kind of entries
// so `go test` replays them without -fuzz.
var fuzzSeeds = []string{
	`{"a":1,"b":[true,false,null,"x"],"c":{"d":-5}}`,
	`{"b":1,"a":2}`,
	`"~u20ac$~u000F~u000aA'~u0042~u0022~u005c\\\"\/"`,
	`"~ud83d~ude00"`,
	`{"~u20ac":1,"\r":2,"~ufb33":3,"1":4,"~ud83d~ude00":5,"~u0080":6,"~u00f6":7}`,
	`{"amount":1,"Amount":2}`,
	`{"a":1,"a":2}`,
	`[1.0]`,
	`[9007199254740991,-9007199254740991,0]`,
	`[9007199254740992]`,
	"\"\xc0\xaf\"",
	`"\ud800"`,
	"\xef\xbb\xbf{}",
	`[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[1]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]]`,
	` { "k" : [ ] , "~u212a" : { } } `,
}

// readAny reads a document that jcs accepted with encoding/json, as an independent check of what it
// holds. Accepted documents have no duplicate names, so the maps are comparable.
func readAny(t *testing.T, doc []byte) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(string(doc)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("encoding/json cannot read an accepted document %q: %v", doc, err)
	}
	return v
}

func FuzzParse(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(u(s)))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		const limit = 1 << 14
		_, err := jcs.Parse(doc, limit)
		if err != nil {
			return
		}
		canon, err := jcs.Canonicalize(doc, limit)
		if err != nil {
			t.Fatalf("Parse accepted %q but Canonicalize refused: %v", doc, err)
		}
		if _, err := jcs.Parse(canon, limit); err != nil {
			t.Fatalf("Parse refused the canonical form %q of an accepted document: %v", canon, err)
		}
		again, err := jcs.Canonicalize(canon, limit)
		if err != nil || string(again) != string(canon) {
			t.Fatalf("the canonical form is not a fixed point: %q then %q (%v)", canon, again, err)
		}
	})
}

func FuzzCanonicalize(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(u(s)))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		const limit = 1 << 14
		canon, err := jcs.Canonicalize(doc, limit)
		if err != nil {
			return
		}
		if !utf8.Valid(canon) {
			t.Fatalf("canonical form of %q is not UTF-8: %q", doc, canon)
		}
		if len(canon) > len(doc) {
			t.Fatalf("canonical form of %q is longer than the document: %q", doc, canon)
		}
		if strings.ContainsAny(string(canon), "\n\r\t") {
			t.Fatalf("canonical form of %q holds raw whitespace controls: %q", doc, canon)
		}
		// The value must not change: encoding/json reads the document and its canonical form alike.
		if !reflect.DeepEqual(readAny(t, doc), readAny(t, canon)) {
			t.Fatalf("canonical form %q reads as another value than %q", canon, doc)
		}
	})
}
