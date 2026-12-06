package jcs_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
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

// FuzzDecodeAgreement checks that Decode into an any (what an executor reads) and Canonicalize (what
// was hashed) are two views of one document (audit S9): when Decode accepts, encoding/json writes the
// value it read back out, and canonicalizing that gives the same bytes as canonicalizing the document.
// A document that Decode read as one value and the hash covered as another would fail here.
func FuzzDecodeAgreement(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add([]byte(u(s)))
	}
	f.Add([]byte(`{"k":"<>&   \u007f","n":[1,-2,3]}`))
	f.Add([]byte(`{"a":{"b":{"c":[{"d":9007199254740991}]}}}`))
	// encoding/json writes each of < > & as a six-byte escape, so this 3,000-byte string marshals to 18,000
	// bytes: over the size limit of the document it came from (found by the first fuzz run).
	f.Add([]byte(`"` + strings.Repeat(">", 3000) + `"`))
	f.Fuzz(func(t *testing.T, doc []byte) {
		const limit = 1 << 14
		var got any
		if err := jcs.Decode(doc, limit, &got); err != nil {
			return
		}
		canon, err := jcs.Canonicalize(doc, limit)
		if err != nil {
			t.Fatalf("Decode accepted %q but Canonicalize refused: %v", doc, err)
		}
		again, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("the value Decode read from %q does not marshal: %v", doc, err)
		}
		// encoding/json may write up to six bytes for one (\u003e for >), so the document's limit is
		// not the limit of what it writes back.
		recanon, err := jcs.Canonicalize(again, 8*limit)
		if err != nil {
			t.Fatalf("encoding/json wrote %q from the value of %q, which Canonicalize refuses: %v", again, doc, err)
		}
		if !bytes.Equal(canon, recanon) {
			t.Fatalf("Decode and Canonicalize disagree on %q: canonical %q, the decoded value canonicalizes to %q", doc, canon, recanon)
		}
	})
}

// FuzzCompareUTF16 checks the order of a canonical object's members against an independent one:
// RFC 8785 §3.2.3 sorts names by their UTF-16 code units, which utf16.Encode gives (audit S9).
func FuzzCompareUTF16(f *testing.F) {
	f.Add("€", "\r", "דּ", "1")
	f.Add("\U0001F600", "\u0080", "ö", "￮")
	f.Add("\U0001F600", "דּ", "\U00010000", "￿")
	f.Add("a", "b", "c", "d")
	f.Add("퟿", "", "\U00010000", "\U0010fffd")
	f.Add("", "\x00", "\x7f", "Ā")
	f.Fuzz(func(t *testing.T, a, b, c, d string) {
		names := []string{a, b, c, d}
		var sb strings.Builder
		sb.WriteByte('{')
		for i, n := range names {
			if !utf8.ValidString(n) {
				t.Skip("encoding/json would rewrite the name")
			}
			enc, err := json.Marshal(n)
			if err != nil {
				t.Skip()
			}
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.Write(enc)
			sb.WriteString(":0")
		}
		sb.WriteByte('}')
		doc := []byte(sb.String())
		const limit = 1 << 14
		canon, err := jcs.Canonicalize(doc, limit)
		if err != nil {
			return // duplicates, folding collisions, noncharacters: refused, not ordered
		}
		v, err := jcs.Parse(canon, limit)
		if err != nil {
			t.Fatalf("the canonical form %q of an accepted document is refused: %v", canon, err)
		}
		members := v.Members()
		if len(members) != len(names) {
			t.Fatalf("%d members in %q, want %d", len(members), canon, len(names))
		}
		for i := 1; i < len(members); i++ {
			prev, cur := utf16.Encode([]rune(members[i-1].Name)), utf16.Encode([]rune(members[i].Name))
			if slices.Compare(prev, cur) >= 0 {
				t.Fatalf("members %q and %q are out of UTF-16 order in %q", members[i-1].Name, members[i].Name, canon)
			}
		}
		got := make([]string, len(members))
		for i, m := range members {
			got[i] = m.Name
		}
		slices.Sort(got)
		want := slices.Clone(names)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("the canonical form %q holds other names than %q", canon, names)
		}
	})
}
