package jcs_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
)

const (
	euro    = "\xe2\x82\xac"     // U+20AC
	eAcute  = "\xc3\xa9"         // U+00E9
	oDia    = "\xc3\xb6"         // U+00F6
	c80     = "\xc2\x80"         // U+0080
	dalet   = "\xef\xac\xb3"     // U+FB33
	emoji   = "\xf0\x9f\x98\x80" // U+1F600
	uD7FF   = "\xed\x9f\xbf"
	uE000   = "\xee\x80\x80"
	uFFFD   = "\xef\xbf\xbd"
	u10000  = "\xf0\x90\x80\x80"
	u10400  = "\xf0\x90\x90\x80"
	u10401  = "\xf0\x90\x90\x81"
	u10FFFD = "\xf4\x8f\xbf\xbd"
)

// obj is {"a":1,"b":2} with the two names, raw.
func obj(a string, an int, b string, bn int) string {
	return `{"` + a + `":` + strconv.Itoa(an) + `,"` + b + `":` + strconv.Itoa(bn) + `}`
}

func canonical(t *testing.T, doc string) string {
	t.Helper()
	got, err := jcs.Canonicalize([]byte(u(doc)), maxBytes)
	if err != nil {
		t.Fatalf("Canonicalize(%q) error = %v", doc, err)
	}
	return string(got)
}

// RFC 8785 §3.2.3: the UTF-16 sort. The input is the RFC's test data; the expected property order
// is the RFC's "Expected argument order after sorting property strings". A byte-wise (UTF-8) sort
// would put U+1F600 after U+FB33, so this test pins the UTF-16 rule.
func TestCanonicalize_RFC8785_Section323_SortOrder(t *testing.T) {
	t.Parallel()
	doc := `{
       "~u20ac": "Euro Sign",
       "\r": "Carriage Return",
       "~ufb33": "Hebrew Letter Dalet With Dagesh",
       "1": "One",
       "~ud83d~ude00": "Emoji: Grinning Face",
       "~u0080": "Control",
       "~u00f6": "Latin Small Letter O With Diaeresis"
     }`
	want := "{" +
		`"\r":"Carriage Return",` +
		`"1":"One",` +
		"\"" + c80 + "\":\"Control\"," +
		"\"" + oDia + "\":\"Latin Small Letter O With Diaeresis\"," +
		"\"" + euro + "\":\"Euro Sign\"," +
		"\"" + emoji + "\":\"Emoji: Grinning Face\"," +
		"\"" + dalet + "\":\"Hebrew Letter Dalet With Dagesh\"" +
		"}"
	if got := canonical(t, doc); got != want {
		t.Errorf("Canonicalize =\n%s\nwant\n%s", got, want)
	}
}

// RFC 8785 §3.2.3, "including a name outside the BMP ordered against one in U+E000-U+FFFF": a
// supplementary character's first UTF-16 unit is a high surrogate (U+D800-U+DBFF), below U+E000.
func TestCanonicalize_UTF16Sort_SupplementaryBeforeE000(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveDoc string
		want    string
	}{
		{"U+10000 before U+E000", obj(uE000, 1, u10000, 2), obj(u10000, 2, uE000, 1)},
		{"U+10FFFD before U+FFFD", obj(uFFFD, 1, u10FFFD, 2), obj(u10FFFD, 2, uFFFD, 1)},
		{"U+D7FF before U+10000", obj(u10000, 1, uD7FF, 2), obj(uD7FF, 2, u10000, 1)},
		{"same high surrogate, low decides", obj(u10401, 1, u10400, 2), obj(u10400, 2, u10401, 1)},
		{"prefix is shorter first", `{"ab":1,"a":2,"":3,"aa":4}`, `{"":3,"a":2,"aa":4,"ab":1}`},
		{"supplementary then more text", obj(u10000+"b", 1, u10000+"a", 2), obj(u10000+"a", 2, u10000+"b", 1)},
		{"upper before lower case", `{"a":1,"B":2}`, `{"B":2,"a":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := canonical(t, tt.giveDoc); got != tt.want {
				t.Errorf("Canonicalize(%q) = %q, want %q", tt.giveDoc, got, tt.want)
			}
		})
	}
}

// RFC 8785 §3.2.2's sample with its non-integer numbers removed (they are refusal tests in
// TestParse_Refusals: "numbers/B ..." and below), and §3.2.3's sorted form of it.
func TestCanonicalize_RFC8785_Section322_StringsAndLiterals(t *testing.T) {
	t.Parallel()
	doc := `{
       "string": "~u20ac$~u000F~u000aA'~u0042~u0022~u005c\\\"\/",
       "literals": [null, true, false]
     }`
	want := `{"literals":[null,true,false],"string":"` + euro + `$\u000f\nA'B\"\\\\\"/"}`
	if got := canonical(t, doc); got != want {
		t.Errorf("Canonicalize =\n%s\nwant\n%s", got, want)
	}
}

// RFC 8785 §3.2.2's own numbers are refused, one by one: the design allows integers only.
func TestParse_RFC8785_Section322_NumbersAreRefused(t *testing.T) {
	t.Parallel()
	for _, num := range []string{"333333333.33333329", "1E30", "4.50", "2e-3", "0.000000000000000000000000001"} {
		t.Run(num, func(t *testing.T) {
			t.Parallel()
			_, err := jcs.Parse([]byte(`{"numbers":[`+num+`]}`), maxBytes)
			wantMalformed(t, err, "Not an integer", "")
		})
	}
}

// RFC 8785 §3.2.2.2: every control character, the predefined short forms, lowercase \u00xx, and the
// characters that stay as they are.
func TestCanonicalize_RFC8785_Section3222_StringEscaping(t *testing.T) {
	t.Parallel()
	var doc, want strings.Builder
	doc.WriteString(`"`)
	want.WriteString(`"`)
	for c := 0; c < 0x20; c++ {
		fmt.Fprintf(&doc, `\u%04X`, c) // uppercase in the input: the output must be lowercase
		switch c {
		case 0x08:
			want.WriteString(`\b`)
		case 0x09:
			want.WriteString(`\t`)
		case 0x0a:
			want.WriteString(`\n`)
		case 0x0c:
			want.WriteString(`\f`)
		case 0x0d:
			want.WriteString(`\r`)
		default:
			fmt.Fprintf(&want, `\u%04x`, c)
		}
	}
	// Written as escapes in the input, raw in the output: / and the DEL, non-ASCII, the line
	// separator and a surrogate pair.
	doc.WriteString(`\/~u007f~u00e9~u20ac~u2028~ud83d~ude00`)
	want.WriteString("/\x7f" + eAcute + euro + "\xe2\x80\xa8" + emoji)
	// Quote and backslash are escaped, whichever way they came in.
	doc.WriteString(`\"\\~u0022~u005c"`)
	want.WriteString(`\"\\\"\\"`)
	if got := canonical(t, doc.String()); got != want.String() {
		t.Errorf("Canonicalize =\n%q\nwant\n%q", got, want.String())
	}
}

func TestCanonicalize_NamesAreEscapedLikeStrings(t *testing.T) {
	t.Parallel()
	got := canonical(t, `{"~u000a~u0022~u001f":1}`)
	if want := `{"\n\"\u001f":1}`; got != want {
		t.Errorf("Canonicalize = %s, want %s", got, want)
	}
}

func TestCanonicalize_Shapes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveDoc string
		want    string
	}{
		{"whitespace is dropped", " { \"b\" : [ 1 , 2 ] ,\n\t\"a\" : { } } ", `{"a":{},"b":[1,2]}`},
		{"array order is kept, objects inside are sorted", `[{"b":1,"a":2},{"d":3,"c":4}]`, `[{"a":2,"b":1},{"c":4,"d":3}]`},
		{"nested objects are sorted", `{"z":{"y":1,"x":2},"a":[{"n":1,"m":2}]}`, `{"a":[{"m":2,"n":1}],"z":{"x":2,"y":1}}`},
		{"integers", `[0,-1,10,9007199254740991,-9007199254740991]`, `[0,-1,10,9007199254740991,-9007199254740991]`},
		{"literals", `[null,true,false]`, `[null,true,false]`},
		{"top-level scalar", ` "a" `, `"a"`},
		{"top-level integer", ` 7 `, `7`},
		{"empty containers", `[[],{},[{}]]`, `[[],{},[{}]]`},
		{"escaped and raw spellings meet", `{"~u00e9":"` + eAcute + `"}`, "{\"" + eAcute + "\":\"" + eAcute + "\"}"},
		{"name equal after unescaping keeps one spelling", `{"b":1,"~u0061":2}`, `{"a":2,"b":1}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := canonical(t, tt.giveDoc); got != tt.want {
				t.Errorf("Canonicalize(%q) = %q, want %q", tt.giveDoc, got, tt.want)
			}
		})
	}
}

// The canonical form of a canonical form is itself, and a reordered document with the same
// members has the same canonical form: the property signatures rely on.
func TestCanonicalize_IsAFixedPointAndOrderFree(t *testing.T) {
	t.Parallel()
	a := canonical(t, `{"b":[{"y":1,"x":"~u00e9"}],"a":null,"c":"~ud83d~ude00"}`)
	b := canonical(t, `{"c":"`+emoji+`","a":null,"b":[{"x":"`+eAcute+`","y":1}]}`)
	if a != b {
		t.Fatalf("reordered documents differ: %q vs %q", a, b)
	}
	if again := canonical(t, a); again != a {
		t.Errorf("Canonicalize(Canonicalize(x)) = %q, want %q", again, a)
	}
}

func TestCanonicalize_AgreesWithEncodingJSONOnTheValue(t *testing.T) {
	t.Parallel()
	doc := u(`{"b":[1,2,{"z":"~u00e9~ud83d~ude00","a":null}],"a":true,"c":-5}`)
	read := func(s string) any {
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("encoding/json cannot read %q: %v", s, err)
		}
		return v
	}
	if fmt.Sprint(read(doc)) != fmt.Sprint(read(canonical(t, doc))) {
		t.Errorf("the canonical form reads as another value than the document")
	}
}

func TestCanonicalize_Refusals(t *testing.T) {
	t.Parallel()
	_, err := jcs.Canonicalize([]byte(`{"a":1,"A":2}`), maxBytes)
	wantMalformed(t, err, "Case-colliding name", "")
	_, err = jcs.Canonicalize([]byte(`[1,2,3]`), 3)
	wantMalformed(t, err, "Too long", "")
}

// CanonicalizeArgs is the variant for the caller's arguments: the same rules, ErrInvalidArgs.
func TestCanonicalizeArgs(t *testing.T) {
	t.Parallel()
	got, err := jcs.CanonicalizeArgs([]byte(`{"b":1,"a":[2]}`), maxBytes)
	if err != nil || string(got) != `{"a":[2],"b":1}` {
		t.Fatalf("CanonicalizeArgs = %q, %v", got, err)
	}
	tests := []struct {
		name       string
		giveDoc    string
		giveMax    int
		wantReason string
	}{
		{"fraction", `{"a":1.0}`, maxBytes, "Not an integer"},
		{"case collision", `{"a":1,"A":2}`, maxBytes, "Case-colliding name"},
		{"too long", `{"a":1}`, 2, "Too long"},
		{"empty", ``, maxBytes, "Syntax"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := jcs.CanonicalizeArgs([]byte(tt.giveDoc), tt.giveMax)
			if !fault.Is(err, jcs.ErrInvalidArgs) {
				t.Fatalf("error = %v, want ErrInvalidArgs", err)
			}
			if fault.Is(err, jcs.ErrMalformed) {
				t.Errorf("error = %v, must not also be ErrMalformed", err)
			}
			if want := " reason=" + tt.wantReason; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %q, want it to end with %q", err, want)
			}
		})
	}
}

func TestDecode(t *testing.T) {
	t.Parallel()
	t.Run("into a struct", func(t *testing.T) {
		t.Parallel()
		var v struct {
			Name   string `json:"name"`
			Amount int64  `json:"amount"`
		}
		if err := jcs.Decode([]byte(`{"name":"x","amount":12345}`), maxBytes, &v); err != nil {
			t.Fatalf("Decode error = %v", err)
		}
		if v.Name != "x" || v.Amount != 12345 {
			t.Errorf("Decode = %+v, want x and 12345", v)
		}
	})
	t.Run("numbers arrive as json.Number in an any", func(t *testing.T) {
		t.Parallel()
		var v any
		if err := jcs.Decode([]byte(`{"n":9007199254740991}`), maxBytes, &v); err != nil {
			t.Fatalf("Decode error = %v", err)
		}
		n, ok := v.(map[string]any)["n"].(json.Number)
		if !ok || n.String() != "9007199254740991" {
			t.Errorf("n = %#v, want json.Number 9007199254740991", v.(map[string]any)["n"])
		}
	})
	t.Run("unknown field is refused", func(t *testing.T) {
		t.Parallel()
		var v struct {
			A int `json:"a"`
		}
		err := jcs.Decode([]byte(`{"a":1,"secretField":2}`), maxBytes, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) {
			t.Fatalf("error = %v, want ErrInvalidArgs", err)
		}
		if strings.Contains(err.Error(), "secretField") {
			t.Errorf("error = %q, must not hold the caller's field name", err)
		}
	})
	t.Run("case collision is refused before encoding/json sees it", func(t *testing.T) {
		t.Parallel()
		var v any
		err := jcs.Decode([]byte(`{"a":1,"A":2}`), maxBytes, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.HasSuffix(err.Error(), " reason=Case-colliding name") {
			t.Errorf("error = %v, want ErrInvalidArgs, Case-colliding name", err)
		}
	})
	t.Run("kelvin sign and long s read as the same field in a struct, so they are refused", func(t *testing.T) {
		t.Parallel()
		var v struct {
			K int `json:"k"`
			S int `json:"s"`
		}
		for _, doc := range []string{u(`{"k":1,"~u212a":2}`), u(`{"s":1,"~u017f":2}`)} {
			err := jcs.Decode([]byte(doc), maxBytes, &v)
			if !fault.Is(err, jcs.ErrInvalidArgs) {
				t.Errorf("Decode(%s) error = %v, want ErrInvalidArgs", doc, err)
			}
		}
	})
	t.Run("document rules apply", func(t *testing.T) {
		t.Parallel()
		for _, doc := range []string{`{"a":1.0}`, `{"a":1,"a":2}`, `{"a":1} x`, "\xef\xbb\xbf{}", `{"a":"\ud800"}`, `{`} {
			var v any
			if err := jcs.Decode([]byte(doc), maxBytes, &v); !fault.Is(err, jcs.ErrInvalidArgs) {
				t.Errorf("Decode(%q) error = %v, want ErrInvalidArgs", doc, err)
			}
		}
	})
	t.Run("size limit", func(t *testing.T) {
		t.Parallel()
		var v any
		err := jcs.Decode([]byte(`{"a":1}`), 3, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.HasSuffix(err.Error(), " reason=Too long") {
			t.Errorf("error = %v, want ErrInvalidArgs, Too long", err)
		}
	})
	t.Run("a type the document does not fit is refused without quoting it", func(t *testing.T) {
		t.Parallel()
		var v struct {
			A int `json:"a"`
		}
		err := jcs.Decode([]byte(`{"a":"text-the-caller-sent"}`), maxBytes, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) {
			t.Fatalf("error = %v, want ErrInvalidArgs", err)
		}
		if strings.Contains(err.Error(), "text-the-caller-sent") {
			t.Errorf("error = %q, must not hold the caller's text", err)
		}
	})
	t.Run("an array target is refused, since encoding/json would drop what does not fit", func(t *testing.T) {
		t.Parallel()
		var arr [2]int
		err := jcs.Decode([]byte(`[1,2,3]`), maxBytes, &arr)
		wantTargetFault(t, err, "Array target")
		if arr != [2]int{} {
			t.Errorf("target = %v, want it untouched", arr)
		}
		var inStruct struct {
			A struct{ B [3]string } `json:"a"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"a":{"B":["x"]}}`), maxBytes, &inStruct), "Array target")
		var inSlice [][2]int
		wantTargetFault(t, jcs.Decode([]byte(`[[1,2]]`), maxBytes, &inSlice), "Array target")
		var inMap map[string][1]int
		wantTargetFault(t, jcs.Decode([]byte(`{"a":[1]}`), maxBytes, &inMap), "Array target")
		var viaPointer struct{ P *[1]int }
		wantTargetFault(t, jcs.Decode([]byte(`{"P":[1]}`), maxBytes, &viaPointer), "Array target")
		var empty [0]int
		wantTargetFault(t, jcs.Decode([]byte(`[]`), maxBytes, &empty), "Array target")
	})
	t.Run("a map whose key is not a string is refused", func(t *testing.T) {
		t.Parallel()
		var m map[int]string
		wantTargetFault(t, jcs.Decode([]byte(`{"1":"a"}`), maxBytes, &m), "Map key not a string")
		var nested struct{ M map[bool][]string }
		wantTargetFault(t, jcs.Decode([]byte(`{"M":{}}`), maxBytes, &nested), "Map key not a string")
		type name string
		var ok map[name]int
		if err := jcs.Decode([]byte(`{"a":1}`), maxBytes, &ok); err != nil || ok["a"] != 1 {
			t.Errorf("map with a string-kind key = %v, %v, want accepted", ok, err)
		}
	})
	t.Run("float32 and complex targets are refused: an integer up to 2^53-1 rounds there", func(t *testing.T) {
		t.Parallel()
		var inStruct struct{ F float32 }
		wantTargetFault(t, jcs.Decode([]byte(`{"F":16777217}`), maxBytes, &inStruct), "Inexact number target")
		var top float32
		wantTargetFault(t, jcs.Decode([]byte(`16777217`), maxBytes, &top), "Inexact number target")
		var inSlice []float32
		wantTargetFault(t, jcs.Decode([]byte(`[1]`), maxBytes, &inSlice), "Inexact number target")
		var inMap map[string]float32
		wantTargetFault(t, jcs.Decode([]byte(`{"a":1}`), maxBytes, &inMap), "Inexact number target")
		var viaPointer struct{ P *float32 }
		wantTargetFault(t, jcs.Decode([]byte(`{"P":1}`), maxBytes, &viaPointer), "Inexact number target")
		var c64 struct{ C complex64 }
		wantTargetFault(t, jcs.Decode([]byte(`{"C":1}`), maxBytes, &c64), "Inexact number target")
		var c128 struct{ C complex128 }
		wantTargetFault(t, jcs.Decode([]byte(`{"C":1}`), maxBytes, &c128), "Inexact number target")
		if inStruct.F != 0 {
			t.Errorf("target = %v, want it untouched", inStruct)
		}
	})
	t.Run("float64 stays: every integer the reader accepts is exact in it", func(t *testing.T) {
		t.Parallel()
		var v struct{ F float64 }
		if err := jcs.Decode([]byte(`{"F":9007199254740991}`), maxBytes, &v); err != nil || v.F != 9007199254740991 {
			t.Errorf("Decode = %v, %v, want 9007199254740991", v.F, err)
		}
		if err := jcs.Decode([]byte(`{"F":-9007199254740991}`), maxBytes, &v); err != nil || v.F != -9007199254740991 {
			t.Errorf("Decode = %v, %v, want -9007199254740991", v.F, err)
		}
	})
	t.Run("a field with the string option is refused: it reads text as a number", func(t *testing.T) {
		t.Parallel()
		var a struct {
			N int `json:"n,string"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"n":"12"}`), maxBytes, &a), "String option target")
		var b struct {
			N int `json:",string"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"N":"12"}`), maxBytes, &b), "String option target")
		var c struct {
			N int64 `json:"n,omitempty,string"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"n":"12"}`), maxBytes, &c), "String option target")
		var nested []struct {
			N bool `json:"n,string"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`[{"n":"true"}]`), maxBytes, &nested), "String option target")
		// Other options and a skipped field are fine.
		var ok struct {
			N    int `json:"n,omitempty"`
			Skip int `json:"-,"`
			Gone int `json:"-"`
		}
		if err := jcs.Decode([]byte(`{"n":3,"-":4}`), maxBytes, &ok); err != nil || ok.N != 3 || ok.Skip != 4 {
			t.Errorf("Decode = %+v, %v, want N 3, Skip 4", ok, err)
		}
		var skipped struct {
			Gone int `json:"-,string"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"-":"1"}`), maxBytes, &skipped), "String option target")
	})
	t.Run("json.Number targets are refused, json.Number inside an any is not", func(t *testing.T) {
		t.Parallel()
		var field struct{ N json.Number }
		wantTargetFault(t, jcs.Decode([]byte(`{"N":1}`), maxBytes, &field), "Number target")
		var top json.Number
		wantTargetFault(t, jcs.Decode([]byte(`1`), maxBytes, &top), "Number target")
		var inSlice []json.Number
		wantTargetFault(t, jcs.Decode([]byte(`[1]`), maxBytes, &inSlice), "Number target")
		var inMap map[string]json.Number
		wantTargetFault(t, jcs.Decode([]byte(`{"a":1}`), maxBytes, &inMap), "Number target")
		var viaPointer struct{ P *json.Number }
		wantTargetFault(t, jcs.Decode([]byte(`{"P":1}`), maxBytes, &viaPointer), "Number target")
		var free any
		if err := jcs.Decode([]byte(`[1]`), maxBytes, &free); err != nil {
			t.Errorf("any target error = %v, want accepted", err)
		}
	})
	t.Run("a byte slice reads as standard base64, the one reading of the hashed text", func(t *testing.T) {
		t.Parallel()
		var v struct{ B []byte }
		if err := jcs.Decode([]byte(`{"B":"aGk="}`), maxBytes, &v); err != nil || string(v.B) != "hi" {
			t.Errorf("Decode = %q, %v, want hi", v.B, err)
		}
	})
	t.Run("a recursive type is walked once", func(t *testing.T) {
		t.Parallel()
		type node struct {
			Name string  `json:"name"`
			Next *node   `json:"next"`
			Kids []*node `json:"kids"`
		}
		var n node
		if err := jcs.Decode([]byte(`{"name":"a","next":{"name":"b"},"kids":[{"name":"c"}]}`), maxBytes, &n); err != nil || n.Next.Name != "b" || n.Kids[0].Name != "c" {
			t.Errorf("recursive decode = %+v, %v", n, err)
		}
	})
	t.Run("null anywhere is refused: a field would keep a value the person never saw", func(t *testing.T) {
		t.Parallel()
		for _, doc := range []string{`{"name":null}`, `null`, `[null]`, `{"a":{"b":[1,null]}}`} {
			v := struct{ Name string }{Name: "preset"}
			var any1 any
			for _, target := range []any{&v, &any1} {
				err := jcs.Decode([]byte(doc), maxBytes, target)
				if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.HasSuffix(err.Error(), " reason=Null") {
					t.Errorf("Decode(%s) error = %v, want ErrInvalidArgs, Null", doc, err)
				}
			}
			if v.Name != "preset" {
				t.Errorf("Decode(%s) changed the target to %+v", doc, v)
			}
		}
	})
	t.Run("a type with its own text decoder is not refused as an array", func(t *testing.T) {
		t.Parallel()
		var v struct {
			ID textID `json:"id"`
		}
		if err := jcs.Decode([]byte(`{"id":"ab"}`), maxBytes, &v); err != nil || v.ID != (textID{'a', 'b'}) {
			t.Errorf("Decode = %v, %v; want [a b], nil", v.ID, err)
		}
	})
	t.Run("a decoder promoted from an embedded field is refused: the other fields would stay zero", func(t *testing.T) {
		t.Parallel()
		var v struct {
			lenientBase
			Amount int64  `json:"amount"`
			To     string `json:"to"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"amount":500,"to":"acct"}`), maxBytes, &v), "Promoted decoder")
		var p struct {
			*lenientBase
			Amount int64 `json:"amount"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"amount":500}`), maxBytes, &p), "Promoted decoder")
		var i struct {
			json.Unmarshaler
			Amount int64 `json:"amount"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"amount":500}`), maxBytes, &i), "Promoted decoder")
	})
	t.Run("a map key type with its own text decoder is refused: two keys could become one", func(t *testing.T) {
		t.Parallel()
		var v struct {
			M map[trimKey]int `json:"m"`
		}
		wantTargetFault(t, jcs.Decode([]byte(`{"m":{"k":1,"k ":2}}`), maxBytes, &v), "Map key decoder")
	})
	t.Run("CanonicalizeArgs refuses null like Decode", func(t *testing.T) {
		t.Parallel()
		_, err := jcs.CanonicalizeArgs([]byte(`{"a":null}`), maxBytes)
		if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.HasSuffix(err.Error(), " reason=Null") {
			t.Errorf("CanonicalizeArgs error = %v, want ErrInvalidArgs, Null", err)
		}
	})
	t.Run("a refused document leaves the target untouched", func(t *testing.T) {
		t.Parallel()
		type target struct {
			A int    `json:"a"`
			B string `json:"b"`
		}
		v := target{A: 7, B: "kept"}
		// The first member decodes, the second does not fit: nothing may reach v.
		err := jcs.Decode([]byte(`{"a":1,"b":2}`), maxBytes, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) {
			t.Fatalf("error = %v, want ErrInvalidArgs", err)
		}
		if v != (target{A: 7, B: "kept"}) {
			t.Errorf("target = %+v, want it untouched", v)
		}
		err = jcs.Decode([]byte(`{"a":1,"unknown":2}`), maxBytes, &v)
		if !fault.Is(err, jcs.ErrInvalidArgs) || v != (target{A: 7, B: "kept"}) {
			t.Errorf("unknown member: error = %v, target = %+v, want it untouched", err, v)
		}
		if err := jcs.Decode([]byte(`{"a":1,"b":"x"}`), maxBytes, &v); err != nil || v != (target{A: 1, B: "x"}) {
			t.Errorf("success: error = %v, target = %+v", err, v)
		}
	})
	t.Run("a target that is not a pointer is a call bug", func(t *testing.T) {
		t.Parallel()
		var s struct{}
		for _, target := range []any{nil, s, (*struct{})(nil)} {
			if err := jcs.Decode([]byte(`{}`), maxBytes, target); !fault.Is(err, fault.Internal) {
				t.Errorf("Decode into %T error = %v, want an Internal fault", target, err)
			}
		}
	})
}

// wantTargetFault checks a target the decoder cannot read faithfully: a caller's bug (ErrInvalidCall
// with argument=v), with the fixed reason in its own pair.
func wantTargetFault(t *testing.T, err error, reason string) {
	t.Helper()
	if !fault.Is(err, fault.Internal) {
		t.Fatalf("error = %v, want an Internal fault (ErrInvalidCall)", err)
	}
	if want := " argument=v reason=" + reason; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

// textID is a fixed-size array with its own text decoder, like uuid.UUID.
type textID [2]byte

func (id *textID) UnmarshalText(b []byte) error {
	if len(b) != 2 {
		return errors.New("textID: want two bytes")
	}
	copy(id[:], b)
	return nil
}

// lenientBase has a decoder that accepts anything: embedded, it would be promoted to the outer type.
type lenientBase struct{}

func (*lenientBase) UnmarshalJSON([]byte) error { return nil }

// trimKey is a string map key whose text decoder trims spaces, so "k" and "k " read alike.
type trimKey string

func (k *trimKey) UnmarshalText(b []byte) error {
	*k = trimKey(strings.TrimSpace(string(b)))
	return nil
}
