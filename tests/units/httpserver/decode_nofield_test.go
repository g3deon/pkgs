package httpserver_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

// The bodies of the exact-rule check JZ-1 to JZ-6 (docs/superpowers/reviews/2026-12-05-go127-json-v2-review.md):
// each made the walker that rebuilt json v2's path name a WRONG field in Fields. The ruling is that json v2
// names no field, ever: the key is "body" and the reason is still "Wrong type". json v1 takes the key from
// the decoder's own Field, which holds the type's names, and is unchanged.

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

// TestDecode_JZBodiesKeyIsBodyOnJSONV2: wantV1 is the key on json v1; json v2 gives "body" with the
// reason "Wrong type" for every body here, except JZ-5, which json v1 refuses as a malformed body.
func TestDecode_JZBodiesKeyIsBodyOnJSONV2(t *testing.T) {
	tests := []struct {
		name   string
		run    func(*testing.T, string) (map[string]string, string)
		body   string
		wantV1 string
	}{
		{"JZ-1 a key that is not an int, with a dot", refuseInto[jzMapInt], `{"m":{"x.a":1}}`, "m"},
		{"JZ-1 a key that is not an int", refuseInto[jzMapInt], `{"m":{"x":{"a":1}}}`, "m"},
		{"JZ-1 an int8 key that overflows", refuseInto[jzMapInt8], `{"m":{"300.a":{}}}`, "m"},
		{"JZ-1 a key over a slice value", refuseInto[jzMapIntList], `{"m":{"x.0.a":[]}}`, "m"},
		{"JZ-1 a uint key over a map value", refuseInto[jzMapUint], `{"m":{"-1.z.a":{}}}`, "m"},
		{"JZ-2 a single-quoted tag name", refuseInto[jzQuoted], `{"Q":"s"}`, "q"},
		{"JZ-2 a tag name with a backslash", refuseInto[jzBackslash], `{"X":"s"}`, "X"},
		{"JZ-2 a tag name with a quote", refuseInto[jzQuote], `{"X":"s"}`, "X"},
		{"JZ-3 two embedded structs of one name and a case twin", refuseInto[jzDupEmbedded], `{"V":"s"}`, "v"},
		{"JZ-4 a dotted tag and a nested case twin", refuseInto[jzDotTag], `{"a":{"b":"s"}}`, "A.b"},
		{"JZ-4 a map and a dotted case twin", refuseInto[jzDotTagMap], `{"a.b":"s"}`, "A.B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, _ := tt.run(t, tt.body)

			if jsonV2 {
				requireKey(t, fields, "body")
				return
			}
			requireKey(t, fields, tt.wantV1)
		})
	}
}

// JZ-5: json v1 refuses the body as malformed, json v2 as a wrong type; neither names a field.
func TestDecode_JZ5NilEmbeddedPointerNamesNoField(t *testing.T) {
	fields, _ := refuseInto[jzNilEmb](t, `{"e":1}`)

	if jsonV2 {
		requireKey(t, fields, "body")
		return
	}
	if len(fields) != 1 || fields["body"] != "Malformed JSON" {
		t.Errorf("fields = %v, want body: Malformed JSON on json v1", fields)
	}
}

type (
	// jzCustom has a method that returns a type error with a Field of its own choice.
	jzCustom struct{}
	// jzHolder has a field that Decode is given pre-set, so the static type hides the method.
	jzHolder struct {
		P any `json:"p"`
		Q int `json:"q"`
	}
)

func (*jzCustom) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "x", Type: reflect.TypeFor[int](), Field: "q"}
}

// JZ-6: Decode into a pre-filled value whose interface field holds a type that decodes itself. json v1
// puts the holder's path in front of the method's Field ("p.q"); json v2 passes the Field on unchanged
// ("q", the wrong member) and names no field now.
func TestDecode_JZ6PreSetInterfaceFieldNamesNoField(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 4 << 20})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		v := &jzHolder{P: &jzCustom{}}
		if err := c.Decode(v); err != nil {
			return err
		}
		return c.JSON(200, v)
	})

	res := do(t, srv, "POST", "/x", `{"p":{}}`, "Content-Type", jsonType)

	wantCode(t, res, 400, 90102)
	if jsonV2 {
		requireKey(t, res.Env.Error.Fields, "body")
		return
	}
	requireKey(t, res.Env.Error.Fields, "p.q")
}
