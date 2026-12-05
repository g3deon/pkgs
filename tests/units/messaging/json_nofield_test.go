package messaging_test

import "testing"

// The bodies of the exact-rule check JZ-1 to JZ-5 (docs/superpowers/reviews/2026-12-05-go127-json-v2-review.md):
// each made the walker that rebuilt json v2's path name a WRONG field. The ruling is that json v2 names no
// field, ever: the fault keeps its code and reason ("Wrong type") and carries no "field" pair. json v1
// takes the pair from the decoder's own Field, which holds the type's names, and is unchanged.

type (
	jzS struct {
		A int `json:"a"`
	}
	jzS8 struct {
		A int8 `json:"a"`
	}
	jzSU struct {
		A uint `json:"a"`
	}
	// JZ-1: a map key that does not decode.
	jzMapInt struct {
		M map[int]jzS `json:"m"`
	}
	jzMapInt8 struct {
		M map[int8]jzS8 `json:"m"`
	}
	jzMapIntList struct {
		M map[int][]jzS `json:"m"`
	}
	jzMapUint struct {
		M map[uint]map[string]jzSU `json:"m"`
	}
	// JZ-2: tag names that json v2 reads differently from json v1.
	jzQuoted struct {
		X int `json:"'Q'"`
		Y int `json:"q"`
	}
	jzBackslash struct {
		X int `json:"a\\b"`
		Y int `json:"x"`
	}
	jzQuote struct {
		X int `json:"a\"b"`
		Y int `json:"x"`
	}
	// JZ-3: two members with one name at one depth, and a case twin. go vet refuses a struct that repeats a
	// tag, so the two members are in two embedded structs (the review's second form of the case).
	jzEmbA struct {
		V int
	}
	jzEmbB struct {
		V int
	}
	jzDupEmbedded struct {
		jzEmbA
		jzEmbB
		Twin int `json:"v"`
	}
	// JZ-4: a tag with a dot next to a case twin.
	jzDotTag struct {
		X int `json:"a.b"`
		Y struct {
			B int `json:"b"`
		} `json:"A"`
	}
	jzDotTagMap struct {
		M map[string]int `json:"a"`
		Z int            `json:"A.B"`
	}
	// JZ-5: a nil embedded pointer to an unexported struct, and a case twin of the holder's own type.
	jzInner struct {
		E int `json:"e"`
	}
	jzNilEmb struct {
		*jzInner
		Self *jzNilEmb `json:"E"`
	}
)

// TestJSON_JZBodiesNameNoFieldOnJSONV2: wantV1 is the pair on json v1 ("malformed" is the reason "Malformed JSON" with no pair); json v2 gives
// the reason "Wrong type" and no pair for every body here.
func TestJSON_JZBodiesNameNoFieldOnJSONV2(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		run    func(string) error
		body   string
		wantV1 string
	}{
		{"JZ-1 a key that is not an int, with a dot", refuse[jzMapInt], `{"m":{"x.a":1}}`, "m"},
		{"JZ-1 a key that is not an int", refuse[jzMapInt], `{"m":{"x":{"a":1}}}`, "m"},
		{"JZ-1 an int8 key that overflows", refuse[jzMapInt8], `{"m":{"300.a":{}}}`, "m"},
		{"JZ-1 a key over a slice value", refuse[jzMapIntList], `{"m":{"x.0.a":[]}}`, "m"},
		{"JZ-1 a uint key over a map value", refuse[jzMapUint], `{"m":{"-1.z.a":{}}}`, "m"},
		{"JZ-2 a single-quoted tag name", refuse[jzQuoted], `{"Q":"s"}`, "q"},
		{"JZ-2 a tag name with a backslash", refuse[jzBackslash], `{"X":"s"}`, "X"},
		{"JZ-2 a tag name with a quote", refuse[jzQuote], `{"X":"s"}`, "X"},
		{"JZ-3 two embedded structs of one name and a case twin", refuse[jzDupEmbedded], `{"V":"s"}`, "v"},
		{"JZ-4 a dotted tag and a nested case twin", refuse[jzDotTag], `{"a":{"b":"s"}}`, "A.b"},
		{"JZ-4 a map and a dotted case twin", refuse[jzDotTagMap], `{"a.b":"s"}`, "A.B"},
		{"JZ-5 a nil embedded pointer to an unexported struct", refuse[jzNilEmb], `{"e":1}`, "malformed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.run(tt.body)

			if jsonV2 {
				requireRefusalNoField(t, err, "Wrong type")
				return
			}
			if tt.wantV1 == "malformed" {
				requireRefusalNoField(t, err, "Malformed JSON")
				return
			}
			requireField(t, err, tt.wantV1)
		})
	}
}
