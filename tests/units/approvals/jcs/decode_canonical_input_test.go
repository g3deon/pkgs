package jcs_test

import (
	"encoding/json"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Security review I-1, round 3. A document has one byte form whatever its spelling: after the reader
// accepts it, Decode hands encoding/json the canonical bytes of the parsed document, the bytes ArgsHash
// hashes, not the bytes it received. RFC 8785 escapes only the quote, the backslash and the control
// characters, so "\u005a" is read as Z. Without it, Go 1.27's encoding/json (json v2 unescapes a string
// before it parses a time) accepted "2024-01-01T00:00:00\u005a" and Go 1.26's (time.Time.UnmarshalJSON
// parses the raw bytes) refused it: a document that was signed could fail on an executor of the other
// toolchain. Every decoder sees the canonical bytes, a json.RawMessage and a custom UnmarshalJSON
// included. These tests are run on Go 1.27 with and without GOEXPERIMENT=nojsonv2 (Go 1.26 is assumed to read as nojsonv2 does).

var utc = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func TestDecodeCanonical_TimeWithEscapedCharactersReadsAsItsPlainForm(t *testing.T) {
	t.Parallel()
	plus := time.Date(2024, 1, 1, 0, 0, 0, 0, time.FixedZone("", 3600))
	cases := []struct {
		name string
		doc  string
		want time.Time
	}{
		{"Z escaped", `"2024-01-01T00:00:00~u005a"`, utc},
		{"Z escaped, capital hex", `"2024-01-01T00:00:00~u005A"`, utc},
		{"plus escaped", `"2024-01-01T00:00:00~u002b01:00"`, plus},
		{"plus escaped, capital hex", `"2024-01-01T00:00:00~u002B01:00"`, plus},
		{"a digit escaped", `"~u0032024-01-01T00:00:00Z"`, utc},
		{"colon escaped", `"2024-01-01T00~u003a00:00Z"`, utc},
		{"T escaped", `"2024-01-01~u0054~u0030~u0030:00:00Z"`, utc},
		{"plain", `"2024-01-01T00:00:00Z"`, utc},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var plain struct{ T time.Time }
			if err := jcs.Decode([]byte(u(`{"T":`+c.doc+`}`)), maxBytes, &plain); err != nil || !plain.T.Equal(c.want) {
				t.Errorf("time.Time: error = %v, T = %v, want %v", err, plain.T, c.want)
			}
			var ptr struct{ T *time.Time }
			if err := jcs.Decode([]byte(u(`{"T":`+c.doc+`}`)), maxBytes, &ptr); err != nil || ptr.T == nil || !ptr.T.Equal(c.want) {
				t.Errorf("*time.Time: error = %v, T = %v, want %v", err, ptr.T, c.want)
			}
			var m struct{ M map[string]time.Time }
			if err := jcs.Decode([]byte(u(`{"M":{"k":`+c.doc+`}}`)), maxBytes, &m); err != nil || !m.M["k"].Equal(c.want) {
				t.Errorf("map[string]time.Time: error = %v, M = %v, want %v", err, m.M, c.want)
			}
			var s []time.Time
			if err := jcs.Decode([]byte(u(`[`+c.doc+`]`)), maxBytes, &s); err != nil || len(s) != 1 || !s[0].Equal(c.want) {
				t.Errorf("[]time.Time: error = %v, s = %v, want %v", err, s, c.want)
			}
		})
	}
}

func TestDecodeCanonical_ATimeThatIsNotRFC3339IsRefusedOnEveryToolchain(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{
		`"2024-01-01"`,
		`"2024-01-01T00:00:00"`,
		`"2024-01-01t00:00:00z"`,
		`"2024-01-01T00:00:00+0100"`,
		`"2024-13-01T00:00:00Z"`,
		`" 2024-01-01T00:00:00Z"`,
		`"2024-01-01T00:00:00Z "`,
		`"2024-01-01T00:00:00Z~u000a"`,
		`"2024-01-01T00:00:00Z~u0022"`,
		`"2024-01-01T00:00:00~u005cZ"`,
		`20240101`,
		`[]`,
	} {
		var v struct{ T time.Time }
		wantRefused(t, jcs.Decode([]byte(u(`{"T":`+doc+`}`)), maxBytes, &v), notDecodable, doc)
	}
}

func TestDecodeCanonical_RawMessageReceivesTheCanonicalBytes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, doc, want string
	}{
		{"members sorted", `{"R":{"b":1,"a":2}}`, `{"a":2,"b":1}`},
		{"whitespace gone", `{"R": { "b" : "x" , "a" : [ 1 , 2 ] } }`, `{"a":[1,2],"b":"x"}`},
		{"escapes plain", `{"R":{"~u0062":"~u0041"}}`, `{"b":"A"}`},
		{"escapes that stay", `{"R":"a~u000ab~u0022c~u005cd"}`, `"a\nb\"c\\d"`},
		{"a control that has no short form", `{"R":"~u0001"}`, `"\u0001"`},
		{"a number", `{"R": -12 }`, `-12`},
		{"a string, written plain", `{"R":"é/x"}`, `"é/x"`},
		{"the member after it", `{"R":[true,{"z":1,"y":2}],"S":1}`, `[true,{"y":2,"z":1}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var v struct {
				R json.RawMessage
				S int64
			}
			if err := jcs.Decode([]byte(u(c.doc)), maxBytes, &v); err != nil {
				t.Fatalf("Decode error = %v", err)
			}
			if string(v.R) != c.want {
				t.Errorf("R = %s, want %s", v.R, c.want)
			}
		})
	}
}

// recorder keeps the bytes its UnmarshalJSON was given.
type recorder struct{ Got string }

func (r *recorder) UnmarshalJSON(b []byte) error { r.Got = string(b); return nil }

func TestDecodeCanonical_ACustomUnmarshalJSONReceivesTheCanonicalBytes(t *testing.T) {
	t.Parallel()
	var field struct {
		C recorder `json:"c"`
	}
	if err := jcs.Decode([]byte(u(`{ "c" : { "z" : "~u0041" , "a" : 1 } }`)), maxBytes, &field); err != nil || field.C.Got != `{"a":1,"z":"A"}` {
		t.Errorf("field: error = %v, got %q", err, field.C.Got)
	}
	var whole recorder
	if err := jcs.Decode([]byte(u(`{ "b" : 1 , "~u0061" : 2 }`)), maxBytes, &whole); err != nil || whole.Got != `{"a":2,"b":1}` {
		t.Errorf("whole document: error = %v, got %q", err, whole.Got)
	}
	var items []recorder
	if err := jcs.Decode([]byte(u(`[ {"b":1,"a":2} , "~u005a" ]`)), maxBytes, &items); err != nil || len(items) != 2 || items[0].Got != `{"a":2,"b":1}` || items[1].Got != `"Z"` {
		t.Errorf("slice: error = %v, got %+v", err, items)
	}
}

func TestDecodeCanonical_TheSameValueInAnySpellingGivesTheSameBytes(t *testing.T) {
	t.Parallel()
	// Four spellings of one document: one set of bytes reaches the decoder.
	var first string
	for i, doc := range []string{
		`{"R":{"a":"A","b":[1,2]}}`,
		`{ "R" : { "b" : [ 1 , 2 ] , "a" : "~u0041" } }`,
		`{"~u0052":{"~u0062":[1,2],"~u0061":"A"}}`,
		"{\n\t\"R\":\r\n{\"b\":[1,\n2],\"a\":\"A\"}\n}",
	} {
		var v struct{ R json.RawMessage }
		if err := jcs.Decode([]byte(u(doc)), maxBytes, &v); err != nil {
			t.Fatalf("spelling %d: Decode error = %v", i, err)
		}
		if i == 0 {
			first = string(v.R)
		} else if string(v.R) != first {
			t.Errorf("spelling %d: R = %s, want %s", i, v.R, first)
		}
	}
}
