package jcs_test

import (
	"bytes"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
)

const maxBytes = 1 << 16

// u turns "~u" into a backslash-u, so a test document can spell a JSON escape without the source
// holding one that an editor or a tool might decode.
func u(s string) string { return strings.ReplaceAll(s, "~u", "\\u") }

// wantMalformed checks the fault code, part=json and the fixed reason, and that the text never
// repeats the document: a reason is a closed list, not a quotation.
func wantMalformed(t *testing.T, err error, wantReason string, doc string) {
	t.Helper()
	if !fault.Is(err, jcs.ErrMalformed) {
		t.Fatalf("error = %v, want ErrMalformed", err)
	}
	text := err.Error()
	if !strings.Contains(text, " part=json") {
		t.Errorf("error = %q, want the pair part=json", text)
	}
	if want := " reason=" + wantReason; !strings.HasSuffix(text, want) {
		t.Errorf("error = %q, want it to end with %q", text, want)
	}
	if len(doc) >= 4 && strings.Contains(text, doc) {
		t.Errorf("error = %q, must not repeat the document", text)
	}
}

func TestParse_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveDoc    string
		wantReason string
	}{
		// RFC 8259 §8.1 and §3.2.2.2: the bytes must be valid UTF-8.
		{"utf8/overlong slash", "\"\xc0\xaf\"", "Invalid UTF-8"},
		{"utf8/overlong nul", "\"\xc0\x80\"", "Invalid UTF-8"},
		{"utf8/surrogate code point encoded", "\"\xed\xa0\x80\"", "Invalid UTF-8"},
		{"utf8/low surrogate code point encoded", "\"\xed\xbf\xbf\"", "Invalid UTF-8"},
		{"utf8/truncated three bytes", "\"\xe2\x82\"", "Invalid UTF-8"},
		{"utf8/truncated at the end of the document", "\"\xe2\x82", "Invalid UTF-8"},
		{"utf8/above U+10FFFF", "\"\xf4\x90\x80\x80\"", "Invalid UTF-8"},
		{"utf8/stray continuation byte", "\"\x80\"", "Invalid UTF-8"},
		{"utf8/0xff", "\"\xff\"", "Invalid UTF-8"},
		{"utf8/invalid in a name", "{\"\xff\":1}", "Invalid UTF-8"},

		// RFC 7493 §2.1: no Unicode noncharacters, raw or escaped: U+FDD0 to U+FDEF and U+xxFFFE, U+xxFFFF.
		{"noncharacter/raw U+FDD0", "\"\xef\xb7\x90\"", "Noncharacter"},
		{"noncharacter/raw U+FDEF", "\"\xef\xb7\xaf\"", "Noncharacter"},
		{"noncharacter/raw U+FFFE", "\"\xef\xbf\xbe\"", "Noncharacter"},
		{"noncharacter/raw U+FFFF", "\"\xef\xbf\xbf\"", "Noncharacter"},
		{"noncharacter/raw U+1FFFE", "\"\xf0\x9f\xbf\xbe\"", "Noncharacter"},
		{"noncharacter/raw U+10FFFF", "\"\xf4\x8f\xbf\xbf\"", "Noncharacter"},
		{"noncharacter/raw in a name", "{\"\xef\xbf\xbf\":1}", "Noncharacter"},
		{"noncharacter/raw among text", "\"a\xef\xb7\x90b\"", "Noncharacter"},
		{"noncharacter/escaped U+FDD0", `"~ufdd0"`, "Noncharacter"},
		{"noncharacter/escaped U+FDEF", `"~uFDEF"`, "Noncharacter"},
		{"noncharacter/escaped U+FFFE", `"~ufffe"`, "Noncharacter"},
		{"noncharacter/escaped U+FFFF", `"~uffff"`, "Noncharacter"},
		{"noncharacter/escaped pair U+1FFFE", `"~ud83f~udffe"`, "Noncharacter"},
		{"noncharacter/escaped pair U+10FFFF", `"~udbff~udfff"`, "Noncharacter"},
		{"noncharacter/escaped in a name", `{"~ufffe":1}`, "Noncharacter"},

		// RFC 8785 §3.2.2.2 (a lone surrogate must stop a JCS implementation) and RFC 7493 §2.1.
		{"surrogate/lone high", `"\ud800"`, "Lone surrogate"},
		{"surrogate/lone low then text", `"\udc00x"`, "Lone surrogate"},
		{"surrogate/high then plain escape", `"\ud800~u0041"`, "Lone surrogate"},
		{"surrogate/high then text", `"\ud800x"`, "Lone surrogate"},
		{"surrogate/high then high", `"\ud800\ud800"`, "Lone surrogate"},
		{"surrogate/low then high", `"\udc00\ud800"`, "Lone surrogate"},
		{"surrogate/high at the end of the string", `"\udbff"`, "Lone surrogate"},
		{"surrogate/uppercase hex", `"\uD800"`, "Lone surrogate"},
		{"surrogate/in a name", `{"\ud800":1}`, "Lone surrogate"},
		// Audit S6: the edges of the low-surrogate range after a high one, and of the lone-low case.
		{"surrogate/high then the unit below the low range", `"\ud800\udbff"`, "Lone surrogate"},
		{"surrogate/high then the unit above the low range", `"\ud800\ue000"`, "Lone surrogate"},
		{"surrogate/lone low at its first unit", `"\udc00"`, "Lone surrogate"},
		{"surrogate/lone low at its last unit", `"\udfff"`, "Lone surrogate"},
		{"surrogate/lone high at its last unit", `"\udbff"`, "Lone surrogate"},
		{"surrogate/the unit below the surrogates is a plain character", `"\ud7ff\udc00"`, "Lone surrogate"},

		// RFC 8259 §7: U+0000 to U+001F must be escaped.
		{"control/nul", "\"\x00\"", "Control character"},
		{"control/newline", "\"a\nb\"", "Control character"},
		{"control/tab", "\"a\tb\"", "Control character"},
		{"control/0x1f", "\"\x1f\"", "Control character"},
		{"control/in a name", "{\"a\nb\":1}", "Control character"},

		// RFC 7493 §2.3 (no duplicate names) and the design's case rule.
		{"duplicate/raw", `{"a":1,"a":2}`, "Duplicate name"},
		{"duplicate/after unescaping", `{"a":1,"~u0061":2}`, "Duplicate name"},
		{"duplicate/escaped both", `{"~u0061":1,"~u0061":2}`, "Duplicate name"},
		{"duplicate/at depth", `{"x":{"a":1,"a":2}}`, "Duplicate name"},
		{"duplicate/in an array", `[{"a":1,"a":2}]`, "Duplicate name"},
		{"duplicate/empty name twice", `{"":1,"":2}`, "Duplicate name"},
		{"case/amount", `{"amount":1,"Amount":2}`, "Case-colliding name"},
		{"case/all caps", `{"amount":1,"AMOUNT":2}`, "Case-colliding name"},
		{"case/at depth", `{"x":{"amount":1,"Amount":2}}`, "Case-colliding name"},
		{"case/in an array", `[{"amount":1,"Amount":2}]`, "Case-colliding name"},
		{"case/after unescaping", `{"amount":1,"~u0041mount":2}`, "Case-colliding name"},
		// encoding/json matches names by Unicode simple folding (bytes.EqualFold): the Kelvin sign
		// reads as "k" and the long s as "s", so an executor could read either member.
		{"case/kelvin sign", `{"k":1,"~u212a":2}`, "Case-colliding name"},
		{"case/long s", `{"s":1,"~u017f":2}`, "Case-colliding name"},
		{"case/kelvin sign raw", "{\"K\":1,\"\xe2\x84\xaa\":2}", "Case-colliding name"},

		// The design's integer rule; RFC 8785 Appendix B lines that hold non-integers or leave the range.
		{"number/1.0", `1.0`, "Not an integer"},
		{"number/1e2", `1e2`, "Not an integer"},
		{"number/1E2", `1E2`, "Not an integer"},
		{"number/minus zero", `-0`, "Not an integer"},
		{"number/leading zero", `01`, "Not an integer"},
		{"number/double zero", `00`, "Not an integer"},
		{"number/negative leading zero", `-01`, "Not an integer"},
		{"number/fraction after zero", `0.5`, "Not an integer"},
		{"number/negative fraction", `-0.5`, "Not an integer"},
		{"number/max safe plus one", `9007199254740992`, "Number out of range"},
		{"number/min safe minus one", `-9007199254740992`, "Number out of range"},
		{"number/2^68", `295147905179352830000`, "Number out of range"},
		{"number/many digits", `99999999999999999999`, "Number out of range"},
		// Audit S6: 2^63 and 2^64+1 wrap an int64 (to -2^63 and to 1) when their digits are added up, so
		// only the digit-count guard refuses them.
		{"number/2^63", `9223372036854775808`, "Number out of range"},
		{"number/2^64+1", `18446744073709551617`, "Number out of range"},
		{"number/-2^63", `-9223372036854775808`, "Number out of range"},
		{"number/exponent overflow", `1e400`, "Not an integer"},
		{"number/B 5e-324", `5e-324`, "Not an integer"},
		{"number/B -5e-324", `-5e-324`, "Not an integer"},
		{"number/B 1.7976931348623157e+308", `1.7976931348623157e+308`, "Not an integer"},
		{"number/B -1.7976931348623157e+308", `-1.7976931348623157e+308`, "Not an integer"},
		{"number/B 9.999999999999997e+22", `9.999999999999997e+22`, "Not an integer"},
		{"number/B 1.0000000000000001e+23", `1.0000000000000001e+23`, "Not an integer"},
		{"number/B 999999999999999700000", `999999999999999700000`, "Number out of range"},
		{"number/B 999999999999999900000", `999999999999999900000`, "Number out of range"},
		{"number/B 1e+21", `1e+21`, "Not an integer"},
		{"number/B 9.999999999999997e-7", `9.999999999999997e-7`, "Not an integer"},
		{"number/B 333333333.3333332", `333333333.3333332`, "Not an integer"},
		{"number/B 333333333.33333325", `333333333.33333325`, "Not an integer"},
		{"number/B 333333333.3333334", `333333333.3333334`, "Not an integer"},
		{"number/B 333333333.33333343", `333333333.33333343`, "Not an integer"},
		{"number/B max double", `1.7976931348623157e+308`, "Not an integer"},
		{"number/B 1e+23", `1e+23`, "Not an integer"},
		{"number/B 0.000001", `0.000001`, "Not an integer"},
		{"number/B 333333333.3333333", `333333333.3333333`, "Not an integer"},
		{"number/B negative fraction", `-0.0000033333333333333333`, "Not an integer"},
		{"number/B 1424953923781206.2", `1424953923781206.2`, "Not an integer"},
		{"number/in an array", `[1,2.5]`, "Not an integer"},
		{"number/trailing dot", `1.`, "Not an integer"},
		{"number/plus sign", `+1`, "Syntax"},
		{"number/leading dot", `.5`, "Syntax"},
		{"number/lone minus", `-`, "Syntax"},
		{"number/minus then letter", `-a`, "Syntax"},
		{"number/NaN", `NaN`, "Syntax"},
		{"number/Infinity", `Infinity`, "Syntax"},
		{"number/hex", `0x10`, "Trailing text"},

		// RFC 8259 grammar.
		{"syntax/empty", ``, "Syntax"},
		{"syntax/only whitespace", " \n", "Syntax"},
		{"syntax/trailing comma in an array", `[1,]`, "Syntax"},
		{"syntax/trailing comma in an object", `{"a":1,}`, "Syntax"},
		{"syntax/leading comma", `[,1]`, "Syntax"},
		{"syntax/unquoted name", `{a:1}`, "Syntax"},
		{"syntax/single quotes", `{'a':1}`, "Syntax"},
		{"syntax/missing colon", `{"a" 1}`, "Syntax"},
		{"syntax/missing comma", `[1 2]`, "Syntax"},
		{"syntax/missing value", `{"a":}`, "Syntax"},
		{"syntax/unterminated string", `"abc`, "Syntax"},
		{"syntax/unterminated array", `[1`, "Syntax"},
		{"syntax/unterminated object", `{"a":1`, "Syntax"},
		{"syntax/lone brace", `{`, "Syntax"},
		{"syntax/bad escape", `"\x"`, "Syntax"},
		{"syntax/escape at the end", `"\`, "Syntax"},
		{"syntax/short unicode escape", `"\u12"`, "Syntax"},
		{"syntax/non-hex unicode escape", `"\uzzzz"`, "Syntax"},
		{"syntax/truncated surrogate pair", `"\ud83d\ude`, "Syntax"},
		{"syntax/comment", `[1] // x`, "Trailing text"},
		{"syntax/truncated literal", `nul`, "Syntax"},
		{"syntax/capital literal", `True`, "Syntax"},
		{"syntax/literal then letters", `truex`, "Trailing text"},
		{"syntax/literal in array then letters", `[truex]`, "Syntax"},
		{"syntax/form feed is not whitespace", "\f1", "Syntax"},
		{"syntax/no-break space is not whitespace", "\xc2\xa01", "Syntax"},
		{"syntax/vertical tab is not whitespace", "\v1", "Syntax"},
		{"syntax/name is not a string", `{1:1}`, "Syntax"},
		{"syntax/lone close", `]`, "Syntax"},

		{"trailing/second value", `1 2`, "Trailing text"},
		{"trailing/after object", `{}x`, "Trailing text"},
		{"trailing/extra bracket", `[]]`, "Trailing text"},
		{"trailing/two objects", `{}{}`, "Trailing text"},
		{"trailing/nul byte", "{}\x00", "Trailing text"},

		{"bom/before an object", "\xef\xbb\xbf{}", "Byte order mark"},
		{"bom/alone", "\xef\xbb\xbf", "Byte order mark"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v, err := jcs.Parse([]byte(u(tt.giveDoc)), maxBytes)
			wantMalformed(t, err, tt.wantReason, tt.giveDoc)
			if v.Kind() != 0 {
				t.Errorf("Parse(%q) value kind = %v, want the zero Value with the error", tt.giveDoc, v.Kind())
			}
			if _, err := jcs.Canonicalize([]byte(u(tt.giveDoc)), maxBytes); !fault.Is(err, jcs.ErrMalformed) {
				t.Errorf("Canonicalize(%q) error = %v, want ErrMalformed", tt.giveDoc, err)
			}
		})
	}
}

func TestParse_Accepted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveDoc  string
		wantKind jcs.Kind
	}{
		{"null", `null`, jcs.KindNull},
		{"true", `true`, jcs.KindBool},
		{"false", `false`, jcs.KindBool},
		{"zero", `0`, jcs.KindInteger},
		{"negative one", `-1`, jcs.KindInteger},
		{"ten", `10`, jcs.KindInteger},
		{"max safe integer", `9007199254740991`, jcs.KindInteger},
		{"min safe integer", `-9007199254740991`, jcs.KindInteger},
		{"empty string", `""`, jcs.KindString},
		{"string", `"abc"`, jcs.KindString},
		{"empty array", `[]`, jcs.KindArray},
		{"empty object", `{}`, jcs.KindObject},
		{"whitespace everywhere", " \t\r\n{ \"a\" : [ 1 , 2 ] , \"b\" : null }\n ", jcs.KindObject},
		{"same name in two scopes", `{"a":1,"b":{"a":2}}`, jcs.KindObject},
		{"same name in two array items", `[{"a":1},{"a":2}]`, jcs.KindArray},
		{"names differing by more than case", `{"amount":1,"amounts":2,"amoun":3}`, jcs.KindObject},
		{"raw DEL in a string", "\"\x7f\"", jcs.KindString},
		{"raw non-ASCII", "\"\xc3\xa9\xe2\x82\xac\xf0\x9f\x98\x80\"", jcs.KindString},
		{"escaped nul", `"\u0000"`, jcs.KindString},
		{"valid surrogate pair", `"~ud83d~ude00"`, jcs.KindString},
		{"valid pair in uppercase hex", `"~uD83D~uDE00"`, jcs.KindString},
		{"pair from its first to its first low unit", `"~ud800~udc00"`, jcs.KindString},
		{"pair from its first to its last low unit", `"~ud800~udfff"`, jcs.KindString},
		{"pair from its last high unit to its first low unit", `"~udbff~udc00"`, jcs.KindString},
		{"the units next to the surrogates", `"~ud7ff~ue000"`, jcs.KindString},
		{"line separator raw", "\"\xe2\x80\xa8\"", jcs.KindString},
		{"U+FFFD as the real character", "\"\xef\xbf\xbd\"", jcs.KindString},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v, err := jcs.Parse([]byte(u(tt.giveDoc)), maxBytes)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.giveDoc, err)
			}
			if v.Kind() != tt.wantKind {
				t.Errorf("Parse(%q) kind = %v, want %v", tt.giveDoc, v.Kind(), tt.wantKind)
			}
		})
	}
}

func TestParse_Value(t *testing.T) {
	t.Parallel()
	v, err := jcs.Parse([]byte(u(`{"b":[1,-2,"x~u00e9",null,true],"a":{"k":false}}`)), maxBytes)
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	members := v.Members()
	if len(members) != 2 || members[0].Name != "b" || members[1].Name != "a" {
		t.Fatalf("Members() = %+v, want the members in document order b, a", members)
	}
	items := members[0].Value.Items()
	if len(items) != 5 {
		t.Fatalf("Items() has %d items, want 5", len(items))
	}
	if items[0].Int() != 1 || items[1].Int() != -2 {
		t.Errorf("integers = %d, %d, want 1, -2", items[0].Int(), items[1].Int())
	}
	if items[2].String() != "x\xc3\xa9" {
		t.Errorf("string = %q, want %q", items[2].String(), "x\xc3\xa9")
	}
	if items[3].Kind() != jcs.KindNull || !items[4].Bool() {
		t.Errorf("literals = %v, %v, want null and true", items[3].Kind(), items[4].Bool())
	}
	inner, ok := v.Lookup("a")
	if !ok || inner.Kind() != jcs.KindObject {
		t.Fatalf("Lookup(a) = %v, %v, want the object", inner.Kind(), ok)
	}
	if k, ok := inner.Lookup("k"); !ok || k.Kind() != jcs.KindBool || k.Bool() {
		t.Errorf("Lookup(k) = %v, %v, want false", k.Bool(), ok)
	}
	if _, ok := v.Lookup("A"); ok {
		t.Error("Lookup(A) found a member: names match exactly")
	}
	if _, ok := v.Lookup("missing"); ok {
		t.Error("Lookup(missing) found a member")
	}
}

func TestParse_Depth(t *testing.T) {
	t.Parallel()
	nest := func(open, closer string, n int) string {
		return strings.Repeat(open, n) + strings.Repeat(closer, n)
	}
	nestObjects := func(n int) string {
		return strings.Repeat(`{"a":`, n) + `1` + strings.Repeat(`}`, n)
	}
	tests := []struct {
		name       string
		giveDoc    string
		wantReason string // empty when accepted
	}{
		{"32 arrays", nest("[", "]", 32), ""},
		{"33 arrays", nest("[", "]", 33), "Too deep"},
		{"32 objects", nestObjects(32), ""},
		{"33 objects", nestObjects(33), "Too deep"},
		{"33 mixed", strings.Repeat(`[{"a":`, 16) + `[1]` + strings.Repeat(`}]`, 16), "Too deep"},
		{"32 mixed", strings.Repeat(`[{"a":`, 15) + `[[1]]` + strings.Repeat(`}]`, 15), ""},
		{"very deep is refused without recursing to the end", nest("[", "]", 100000), "Too deep"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := jcs.Parse([]byte(tt.giveDoc), 1<<20)
			if tt.wantReason == "" {
				if err != nil {
					t.Fatalf("Parse error = %v, want accepted", err)
				}
				return
			}
			wantMalformed(t, err, tt.wantReason, "")
		})
	}
}

func TestParse_Size(t *testing.T) {
	t.Parallel()
	doc := []byte(`{"a":"bcdef"}`)
	tests := []struct {
		name       string
		giveMax    int
		wantReason string
	}{
		{"exactly the limit", len(doc), ""},
		{"one byte over", len(doc) - 1, "Too long"},
		{"zero limit", 0, "Too long"},
		{"negative limit", -1, "Too long"},
		{"far above", 1 << 20, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := jcs.Parse(doc, tt.giveMax)
			if tt.wantReason == "" {
				if err != nil {
					t.Fatalf("Parse error = %v, want accepted", err)
				}
				return
			}
			wantMalformed(t, err, tt.wantReason, "")
		})
	}
}

// The size check runs before anything else reads the document, so an over-long document with a
// syntax error is "Too long".
func TestParse_SizeIsCheckedFirst(t *testing.T) {
	t.Parallel()
	_, err := jcs.Parse(bytes.Repeat([]byte("x"), 100), 10)
	wantMalformed(t, err, "Too long", "")
}

func TestParse_ErrorNeverHoldsTheInput(t *testing.T) {
	t.Parallel()
	const secret = "s3cret-argument-value"
	docs := []string{
		`{"` + secret + `":1,"` + secret + `":2}`,
		`{"` + secret + `":1.5}`,
		`"` + secret + "\x00\"",
		`["` + secret + `"] ` + secret,
	}
	for _, doc := range docs {
		_, err := jcs.Parse([]byte(doc), maxBytes)
		if err == nil {
			t.Fatalf("Parse(%q) accepted", doc)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("Parse(%q) error = %q, must not hold the document", doc, err)
		}
	}
}

// The characters next to the noncharacters are ordinary text.
func TestParse_NearNoncharactersAreAccepted(t *testing.T) {
	t.Parallel()
	for name, doc := range map[string]string{
		"U+FDCF raw":       "\"\xef\xb7\x8f\"",
		"U+FDF0 raw":       "\"\xef\xb7\xb0\"",
		"U+FFFD raw":       "\"\xef\xbf\xbd\"",
		"U+FFFD escaped":   `"~ufffd"`,
		"U+FDCF escaped":   `"~ufdcf"`,
		"U+FDF0 escaped":   `"~ufdf0"`,
		"U+E000 escaped":   `"~ue000"`,
		"U+1FFFD raw":      "\"\xf0\x9f\xbf\xbd\"",
		"U+10FFFD escaped": `"~udbff~udffd"`,
		"U+1F600 escaped":  `"~ud83d~ude00"`,
	} {
		if _, err := jcs.Parse([]byte(u(doc)), maxBytes); err != nil {
			t.Errorf("%s: error = %v, want accepted", name, err)
		}
	}
}
