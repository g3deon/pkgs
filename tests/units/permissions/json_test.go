package permissions_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// The vectors pin the structural cases; these tests add the ones whose bytes are awkward to write in
// a JSON file, and the order the readers check in.

func TestParseSet_Malformed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveDoc string
	}{
		{"invalid UTF-8 inside a string", "[\"atta:jobs.retry\xff\"]"},
		{"invalid UTF-8 outside a string", "[\xff]"},
		{"an encoded surrogate in UTF-8", "[\"\xed\xa0\x80\"]"},
		{"a truncated UTF-8 sequence", "[\"\xe2\x82\"]"},
		{"a literal newline in a string", "[\"atta:jobs.retry\n\"]"},
		{"a literal tab in a string", "[\"atta:\tjobs.retry\"]"},
		{"a literal tab after an escape", "[\"a\\n\tb\"]"},
		{"an escaped single quote", "[\"a:b\\'c\"]"},
		{"resources with no permission", "[{\"resources\":[\"1\"]}]"},
		{"a literal control byte in a key", "[{\"perm\x01ission\":\"a:b.c\"}]"},
		{"single quotes", "['atta:jobs.retry']"},
		{"a bad escape", "[\"atta:\\x\"]"},
		{"a short unicode escape", "[\"\\u12\"]"},
		{"a unicode escape with a non-hex digit", "[\"\\u12g4\"]"},
		{"an escape at the end", "[\"atta\\"},
		{"a high surrogate followed by a letter", "[\"\\ud83dx\"]"},
		{"a high surrogate followed by another escape", "[\"\\ud83d\\n\"]"},
		{"a high surrogate followed by a high one", "[\"\\ud83d\\ud83d\"]"},
		{"a high surrogate followed by a non-surrogate escape", "[\"\\ud83d\\u0041\"]"},
		{"a low surrogate first", "[\"\\ude00\\ud83d\"]"},
		{"a lone surrogate in a key", "[{\"\\ud800\":\"a:b.c\"}]"},
		{"a number", "[1.5]"},
		{"true", "[true]"},
		{"false", "[false]"},
		{"a comma first", "[,\"a:b.c\"]"},
		{"two commas", "[\"a:b.c\",,\"a:b.d\"]"},
		{"a missing comma", "[\"a:b.c\" \"a:b.d\"]"},
		{"an object at the top", "{\"permission\":\"a:b.c\"}"},
		{"a missing colon", "[{\"permission\" \"a:b.c\"}]"},
		{"a trailing comma in an object", "[{\"permission\":\"a:b.c\",}]"},
		{"an unclosed object", "[{\"permission\":\"a:b.c\""},
		{"a key that is not a string", "[{1:\"a:b.c\"}]"},
		{"resources not an array", "[{\"permission\":\"a:b.c.selected\",\"resources\":{}}]"},
		{"resources with null inside", "[{\"permission\":\"a:b.c.selected\",\"resources\":[null]}]"},
		{"resources with an array inside", "[{\"permission\":\"a:b.c.selected\",\"resources\":[[\"1\"]]}]"},
		{"a key spelled in capitals", "[{\"PERMISSION\":\"a:b.c\"}]"},
		{"a key with a space", "[{\"permission \":\"a:b.c\"}]"},
		{"a key repeated after another", "[{\"resources\":[],\"permission\":\"a:b.c\",\"resources\":[]}]"},
		{"a repeated key spelled with an escape", "[{\"\\u0070ermission\":\"a:b.c\",\"permission\":\"a:b.c\"}]"},
		{"trailing garbage", "[] x"},
		{"a second document", "[][]"},
		{"a NUL after the document", "[]\x00"},
		{"a byte order mark", "\xef\xbb\xbf[]"},
		{"only whitespace", " \n"},
		{"a form feed as whitespace", "\f[]"},
		{"a vertical tab as whitespace", "\v[]"},
		{"a no-break space as whitespace", "\u00a0[]"},
		{"a malformed document hides a bad permission", "[\"atta:jobs.*\", \"oops]"},
		{"a malformed element after a bad permission", "[\"atta:jobs.*\", 5]"},
		{"a bad element after the cap", "[" + strings.Repeat("\"a:b.c\",", permissions.MaxGrants+1) + "5]"},
		// The key deny: the literal true or false and nothing else, at most once (rows 6 to 26 and 30 to 37 of
		// the set table of the plan; rows 27 to 29 hold an escape and stay in the vectors).
		{"deny null", `[{"permission":"atta:jobs.retry","deny":null}]`},
		{"deny 1", `[{"permission":"atta:jobs.retry","deny":1}]`},
		{"deny 0", `[{"permission":"atta:jobs.retry","deny":0}]`},
		{"deny the string true", `[{"permission":"atta:jobs.retry","deny":"true"}]`},
		{"deny the string false", `[{"permission":"atta:jobs.retry","deny":"false"}]`},
		{"deny an array", `[{"permission":"atta:jobs.retry","deny":[true]}]`},
		{"deny an object", `[{"permission":"atta:jobs.retry","deny":{}}]`},
		{"deny True", `[{"permission":"atta:jobs.retry","deny":True}]`},
		{"deny TRUE", `[{"permission":"atta:jobs.retry","deny":TRUE}]`},
		{"deny tru", `[{"permission":"atta:jobs.retry","deny":tru}]`},
		{"deny truee", `[{"permission":"atta:jobs.retry","deny":truee}]`},
		{"deny true1", `[{"permission":"atta:jobs.retry","deny":true1}]`},
		{"deny falsetrue", `[{"permission":"atta:jobs.retry","deny":falsetrue}]`},
		{"deny with no value", `[{"permission":"atta:jobs.retry","deny":}]`},
		{"deny with no colon", `[{"permission":"atta:jobs.retry","deny"}]`},
		{"Deny", `[{"permission":"atta:jobs.retry","Deny":true}]`},
		{"DENY", `[{"permission":"atta:jobs.retry","DENY":true}]`},
		{"denied", `[{"permission":"atta:jobs.retry","denied":true}]`},
		{"deny twice true", `[{"permission":"atta:jobs.retry","deny":true,"deny":true}]`},
		{"deny true then false", `[{"permission":"atta:jobs.retry","deny":true,"deny":false}]`},
		{"deny twice false", `[{"permission":"atta:jobs.retry","deny":false,"deny":false}]`},
		{"deny with no permission", `[{"deny":true}]`},
		{"deny and resources with no permission", `[{"deny":true,"resources":["1"]}]`},
		{"deny true with resources null", `[{"permission":"atta:jobs.retry","deny":true,"resources":null}]`},
		{"the array a serde struct of three fields reads, null", `[["atta:jobs.retry",null,true]]`},
		{"the same with resources", `[["atta:agents.edit.selected",["12"],true]]`},
		{"an array of two", `[["atta:jobs.retry",true]]`},
		{"a bare true", `[true]`},
		{"a permission that is true", `[{"permission":true}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.ParseSet([]byte(tt.giveDoc))
			wantFault(t, err, permissions.ErrInvalidSet, "Malformed JSON", map[string]string{"grant": "-"})
			if got.Len() != 0 {
				t.Errorf("ParseSet returned %q with an error, want the zero Set", describe(got))
			}
		})
	}
}

func TestParseSet_Accepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		giveDoc       string
		wantCanonical string
	}{
		{"every whitespace byte JSON has", " \t\r\n[ \t\r\n\"a:b.c\" \t\r\n, \t\r\n{ \"permission\" \t: \"a:b.d\" } ]\r\n", `["a:b.c","a:b.d"]`},
		{"an escaped key", `[{"\u0070\u0065rmission":"a:b.c"}]`, `["a:b.c"]`},
		{"escaped letters in the value", `["\u0061:b.c"]`, `["a:b.c"]`},
		{"an empty object key order", `[{"resources":["2","1"],"permission":"a:b.c.d"}]`, `[{"permission":"a:b.c.d","resources":["1","2"]}]`},
		{"deny false is no key", `[{"permission":"a:b.c","deny":false},{"permission":"a:b.d.e","resources":["1"],"deny":false}]`, `["a:b.c",{"permission":"a:b.d.e","resources":["1"]}]`},
		{"the keys in the order deny, resources, permission", `[{"deny":true,"resources":["2","1"],"permission":"a:b.c.d"}]`, `[{"permission":"a:b.c.d","resources":["1","2"],"deny":true}]`},
		{"a denial is always an object", `[{"permission":"a:b.c","deny":true}]`, `[{"permission":"a:b.c","deny":true}]`},
		{"a grant then a denial of one text, in either order", `[{"permission":"a:b.c","deny":true},"a:b.c"]`, `["a:b.c",{"permission":"a:b.c","deny":true}]`},
		{"own without resources", `["a:b.c.own",{"permission":"a:b.c.own"}]`, `["a:b.c.own"]`},
		{"an escaped deny key", `[{"permission":"a:b.c","d` + `\` + `u0065ny":true}]`, `[{"permission":"a:b.c","deny":true}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set, err := permissions.ParseSet([]byte(tt.giveDoc))
			if err != nil {
				t.Fatalf("ParseSet(%q) error = %v", tt.giveDoc, err)
			}
			got, err := json.Marshal(set)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.wantCanonical {
				t.Errorf("canonical = %s, want %s", got, tt.wantCanonical)
			}
		})
	}
}

func TestParseSet_SemanticFaultsNameTheGrant(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveDoc    string
		wantCode   string
		wantReason string
		wantPairs  map[string]string
	}{
		{"a bad permission", `["a:b.c","a:b.*"]`, "invalid_permission", "Invalid character",
			map[string]string{"grant": "1"}},
		{"resources on an unscoped grant", `["a:b.c",{"permission":"a:b.c","resources":["1"]}]`, "invalid_grant", "Resources not allowed",
			map[string]string{"grant": "1", "permission": "a:b.c"}},
		{"an empty list on an unscoped grant is a key given", `[{"permission":"a:b.c","resources":[]}]`, "invalid_grant", "Resources not allowed",
			map[string]string{"grant": "0"}},
		{"an absent list on a limited grant", `[{"permission":"a:b.c.d"}]`, "invalid_grant", "No resources",
			map[string]string{"grant": "0"}},
		{"a bad resource", `["a:b.c",{"permission":"a:b.c.d","resources":["1","!"]}]`, "invalid_grant", "Invalid resource",
			map[string]string{"grant": "1", "resourceIndex": "1"}},
		{"own with resources", `["a:b.c",{"permission":"a:b.c.own","resources":["1"]}]`, "invalid_grant", "Resources not allowed",
			map[string]string{"grant": "1", "permission": "a:b.c.own"}},
		{"an empty list on own", `[{"permission":"a:b.c.own","resources":[]}]`, "invalid_grant", "Resources not allowed",
			map[string]string{"grant": "0"}},
		{"own cannot be denied", `["a:b.c",{"permission":"a:b.c.own","deny":true}]`, "invalid_grant", "Own cannot be denied",
			map[string]string{"grant": "1", "permission": "a:b.c.own"}},
		{"own denied with resources is still own", `[{"permission":"a:b.c.own","resources":["*"],"deny":true}]`, "invalid_grant", "Own cannot be denied",
			map[string]string{"grant": "0"}},
		{"a denial of a list needs resources", `[{"permission":"a:b.c.d","deny":true}]`, "invalid_grant", "No resources",
			map[string]string{"grant": "0"}},
		{"a denial with a bad resource", `[{"permission":"a:b.c.d","resources":["1","*"],"deny":true}]`, "invalid_grant", "Invalid resource",
			map[string]string{"grant": "0", "resourceIndex": "1"}},
		{"a denial with a bad text", `[{"permission":"a:b.*","deny":true}]`, "invalid_permission", "Invalid character",
			map[string]string{"grant": "0"}},
		{"a NUL in a permission", `["a:b.c\u0000"]`, "invalid_permission", "Invalid character",
			map[string]string{"grant": "0"}},
		{"the first bad grant decides", `["a:b.*",{"permission":"a:b.c","resources":["1"]}]`, "invalid_permission", "Invalid character",
			map[string]string{"grant": "0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := permissions.ParseSet([]byte(tt.giveDoc))
			wantFault(t, err, codeNamed(t, tt.wantCode), tt.wantReason, tt.wantPairs)
		})
	}
}

func TestParseSet_TooLarge(t *testing.T) {
	t.Parallel()
	// Too large is decided by the length alone, before anything is read, so a document that is
	// neither JSON nor UTF-8 is still "Too large" when it is over the cap.
	doc := strings.Repeat("\xff", permissions.MaxDocumentBytes+1)
	_, err := permissions.ParseSet([]byte(doc))
	wantFault(t, err, permissions.ErrInvalidSet, "Too large", nil)
}

func TestParseSet_TooManyGrantsAsWritten(t *testing.T) {
	t.Parallel()
	// Repeats count: the cap is on the document, not on the merged set.
	doc := "[" + strings.Repeat(`"a:b.c",`, permissions.MaxGrants) + `"a:b.c"]`
	_, err := permissions.ParseSet([]byte(doc))
	wantFault(t, err, permissions.ErrInvalidSet, "Too many grants", nil)

	doc = "[" + strings.Repeat(`"a:b.c",`, permissions.MaxGrants-1) + `"a:b.c"]`
	if _, err := permissions.ParseSet([]byte(doc)); err != nil {
		t.Errorf("ParseSet at the cap error = %v", err)
	}
}

func TestParseSet_TooManyGrantsLosesToMalformed(t *testing.T) {
	t.Parallel()
	doc := "[" + strings.Repeat(`"a:b.c",`, permissions.MaxGrants+5) + `{"permission":}]`
	_, err := permissions.ParseSet([]byte(doc))
	wantFault(t, err, permissions.ErrInvalidSet, "Malformed JSON", nil)
}

func TestSet_MarshalJSON(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `["godeye:x.y",{"permission":"atta:agents.edit.selected","resources":["7","12","7"]},"atta:jobs.retry"]`)
	got, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"permission":"atta:agents.edit.selected","resources":["12","7"]},"atta:jobs.retry","godeye:x.y"]`
	if string(got) != want {
		t.Errorf("Marshal = %s, want %s", got, want)
	}

	// A pointer marshals the same.
	got, err = json.Marshal(&set)
	if err != nil || string(got) != want {
		t.Errorf("Marshal(&set) = %s, %v, want %s", got, err, want)
	}
}

func TestSet_MarshalJSON_Denials(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"b:x.y","deny":true},"b:x.y","a:x.y.own",{"permission":"a:x.y.selected","resources":["7","1"],"deny":true},{"permission":"a:x.y.selected","resources":["9"]},"a:x.y.all",{"permission":"a:x.y.all","deny":true}]`)
	got, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	// Sorted by text, bytewise, and for one text the grant before the denial; a denial is an object whose
	// keys are permission, resources, deny.
	want := `["a:x.y.all",{"permission":"a:x.y.all","deny":true},"a:x.y.own",{"permission":"a:x.y.selected","resources":["9"]},{"permission":"a:x.y.selected","resources":["1","7"],"deny":true},"b:x.y",{"permission":"b:x.y","deny":true}]`
	if string(got) != want {
		t.Errorf("Marshal = %s, want %s", got, want)
	}
}

func TestSet_MarshalJSON_ZeroSet(t *testing.T) {
	t.Parallel()
	var s permissions.Set
	got, err := json.Marshal(s)
	if err != nil || string(got) != "[]" {
		t.Errorf("Marshal(zero Set) = %s, %v, want []", got, err)
	}
}

func TestSet_MarshalJSON_BuiltWithNewSetMayExceedTheDocumentCap(t *testing.T) {
	t.Parallel()
	// A Set from NewSet is not limited by the document cap; MarshalJSON writes it anyway.
	resources := make([]string, permissions.MaxResources)
	grants := make([]permissions.Grant, 0, permissions.MaxGrants)
	for i := range resources {
		resources[i] = repeat("r", 60) + itoa(1000+i)
	}
	for i := 0; i < permissions.MaxGrants; i++ {
		grants = append(grants, mustGrant(t, "atta:d.p"+itoa(i)+".selected", resources...))
	}
	set, err := permissions.NewSet(grants...)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) <= permissions.MaxDocumentBytes {
		t.Fatalf("document = %d bytes, want over the cap", len(got))
	}
}

func TestSet_UnmarshalJSON(t *testing.T) {
	t.Parallel()
	type token struct {
		Subject string          `json:"sub"`
		Granted permissions.Set `json:"permissions"`
	}
	var tok token
	err := json.Unmarshal([]byte(`{"sub":"u1","permissions":["atta:jobs.retry",{"permission":"atta:agents.edit.selected","resources":["12"]}]}`), &tok)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := describe(tok.Granted), []string{"atta:agents.edit.selected|12", "atta:jobs.retry|"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unmarshaled grants = %q, want %q", got, want)
	}

	// The strict reader runs on the element, so what encoding/json would fold or keep is refused.
	err = json.Unmarshal([]byte(`{"permissions":[{"Permission":"atta:jobs.retry"}]}`), &tok)
	wantFault(t, err, permissions.ErrInvalidSet, "Malformed JSON", nil)
	// tok held a set from the first decode; a failed decode into it does not keep the old one.
	if tok.Granted.Len() != 0 {
		t.Errorf("after a failed decode the set holds %q, want the zero Set", describe(tok.Granted))
	}

	err = json.Unmarshal([]byte(`{"permissions":null}`), &tok)
	wantFault(t, err, permissions.ErrInvalidSet, "Malformed JSON", nil)
}

func TestSet_UnmarshalJSON_FailureLeavesTheZeroSet(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveDoc string
	}{
		{"malformed", `[5]`},
		{"a refused permission", `["a:b.*"]`},
		{"over the cap", "[" + strings.Repeat(`"a:b.c",`, permissions.MaxGrants) + `"a:b.c"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// A reused receiver holds a set, and a failed decode must not keep it.
			set := mustSet(t, `["atta:jobs.retry"]`)
			if err := set.UnmarshalJSON([]byte(tt.giveDoc)); err == nil {
				t.Fatalf("UnmarshalJSON(%q) error = nil", tt.giveDoc)
			}
			if set.Len() != 0 || set.Can("atta:jobs.retry") {
				t.Errorf("after a failed decode the set holds %q, want the zero Set", describe(set))
			}
		})
	}
}

func TestSet_RoundTripIsAFixedPoint(t *testing.T) {
	t.Parallel()
	docs := []string{
		`[]`,
		`["a:b.c"]`,
		` [ "z:b.c" , {"resources":["b","a","b"],"permission":"a:b.c.d"}, "a:b.c.all" ] `,
		`[{"deny":true,"permission":"a:b.c"},"a:b.c",{"deny":true,"resources":["b","a"],"permission":"a:b.c.d"},"a:b.c.own"]`,
	}
	for _, doc := range docs {
		first, err := json.Marshal(mustSet(t, doc))
		if err != nil {
			t.Fatal(err)
		}
		second, err := json.Marshal(mustSet(t, string(first)))
		if err != nil {
			t.Fatal(err)
		}
		if string(first) != string(second) {
			t.Errorf("Marshal(ParseSet(%q)) = %s, then %s", doc, first, second)
		}
		if len(first) > len(doc) {
			t.Errorf("canonical %s is longer than the input %q", first, doc)
		}
	}
}
