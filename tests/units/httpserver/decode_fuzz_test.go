package httpserver_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

// The types FuzzDecodeFieldsKey decodes into: maps, slices, arrays, pointers, a type that refers to
// itself, embedded structs, names that differ only in case, `string` options (one on a slice, which
// json v2 refuses and json v1 ignores), a struct with no exported field (json v2 refuses an object for
// it), a time.Time, tags with a dot, "~" and "/", and the interfaces json treats apart. fzSelfRoot holds
// the types that decode themselves (the alias idiom, currency.Amount, json.Number): on json v2 nothing
// of it has a pair.
type (
	FzBase struct {
		BID int `json:"bid"`
	}
	FzPtrBase struct {
		PB string `json:"pb"`
	}
	fzLeaf struct {
		N int    `json:"n"`
		S string `json:"s"`
	}
	// fzLine decodes itself through an alias with defaults, so its own errors carry its own Field.
	fzLine struct {
		ID  int `json:"id"`
		Qty int `json:"qty"`
	}
	// fzTwins has two names that differ only in case.
	fzTwins struct {
		A   int    `json:"name"`
		B   string `json:"NAME"`
		Qty int    `json:"qty"`
	}
	// fzOpaque has no exported field and no json tag.
	fzOpaque struct{ v int }
	fzRoot   struct {
		FzBase
		*FzPtrBase
		ID          string                          `json:"id"`
		Qty         int                             `json:"qty"`
		Arr         [2]*fzLeaf                      `json:"arr"`
		M           map[string]map[string][]*fzLeaf `json:"m"`
		Ptr         *fzLeaf                         `json:"ptr"`
		Self        *fzRoot                         `json:"self"`
		Kids        map[string]*fzRoot              `json:"kids"`
		Currency    string                          `json:"currency"`
		AmountMinor int64                           `json:"amountMinor"`
		Tw          fzTwins                         `json:"tw"`
		Name        fzTwins                         `json:"name"`
		Str         int                             `json:"str,string"`
		SA          any                             `json:"sa,string"`
		SL          []int                           `json:"sl,string"`
		Op          fzOpaque                        `json:"op"`
		Dot         int                             `json:"a.b"`
		Esc         int                             `json:"x~y/z"`
		Any         any                             `json:"any"`
		When        time.Time                       `json:"when"`
		Whens       []*time.Time                    `json:"whens"`
		Str2        fmt.Stringer                    `json:"stringer"`
		NoTag       bool
		Skip        int `json:"-"`
		hidden      int
	}
	// fzSelfRoot holds types that decode themselves, with the members a root of the same names has.
	fzSelfRoot struct {
		Lines       []fzLine         `json:"lines"`
		Total       currency.Amount  `json:"total"`
		Fee         *currency.Amount `json:"fee"`
		Num         json.Number      `json:"num"`
		Currency    string           `json:"currency"`
		AmountMinor int64            `json:"amountMinor"`
		ID          int              `json:"id"`
		Qty         int              `json:"qty"`
	}
)

func (l *fzLine) UnmarshalJSON(b []byte) error {
	type alias fzLine
	a := alias{Qty: 1}
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = fzLine(a)
	return nil
}

// fzTarget is one root type: the route that decodes into it, and the first decode Decode does (the
// first JSON value, with unknown fields refused).
type fzTarget struct {
	route  string
	decode func([]byte) error
}

func fzTargetOf[T any](route string) fzTarget {
	return fzTarget{
		route: route,
		decode: func(b []byte) error {
			var raw json.RawMessage
			if err := json.NewDecoder(bytes.NewReader(b)).Decode(&raw); err != nil {
				return err
			}
			into := json.NewDecoder(bytes.NewReader(raw))
			into.DisallowUnknownFields()
			var v T
			return into.Decode(&v)
		},
	}
}

func fzRoute[T any](srv *httpserver.Server, route string) {
	srv.Group("").Post(route, func(c *httpserver.Ctx) error {
		var v T
		if err := c.Decode(&v); err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})
}

var fzTargets = []fzTarget{
	fzTargetOf[fzRoot]("/root"),
	fzTargetOf[[]fzRoot]("/slice"),
	fzTargetOf[map[string]fzRoot]("/map"),
	fzTargetOf[*fzRoot]("/pointer"),
	fzTargetOf[fzTwins]("/twins"),
	fzTargetOf[fzSelfRoot]("/self"),
	fzTargetOf[jzMapInt]("/jzmap"),
	fzTargetOf[jzQuoted]("/jzquoted"),
	fzTargetOf[jzDupEmbedded]("/jzdup"),
	fzTargetOf[jzDotTag]("/jzdottag"),
	fzTargetOf[jzDotTagMap]("/jzdotmap"),
	fzTargetOf[jzNilEmb]("/jznil"),
}

// FuzzDecodeFieldsKey sends any body to Ctx.Decode on a real server, into the types above. It never
// panics, and the key of a "Wrong type" in Fields is exact: on json v1 the decoder's own Field cut to 64
// bytes, and on json v2 always "body", whatever the type and the body (lead engineer, 2026-12-05). The
// oracle compares the whole string, computed here and not by the package.
func FuzzDecodeFieldsKey(f *testing.F) {
	log, err := logger.New(io.Discard, logger.Config{Level: "error"})
	if err != nil {
		f.Fatalf("logger.New: %v", err)
	}
	srv, err := httpserver.New(httpserver.Config{BodyLimit: 4 << 20}, log)
	if err != nil {
		f.Fatalf("httpserver.New: %v", err)
	}
	fzRoute[fzRoot](srv, "/root")
	fzRoute[[]fzRoot](srv, "/slice")
	fzRoute[map[string]fzRoot](srv, "/map")
	fzRoute[*fzRoot](srv, "/pointer")
	fzRoute[fzTwins](srv, "/twins")
	fzRoute[fzSelfRoot](srv, "/self")
	fzRoute[jzMapInt](srv, "/jzmap")
	fzRoute[jzQuoted](srv, "/jzquoted")
	fzRoute[jzDupEmbedded](srv, "/jzdup")
	fzRoute[jzDotTag](srv, "/jzdottag")
	fzRoute[jzDotTagMap](srv, "/jzdotmap")
	fzRoute[jzNilEmb](srv, "/jznil")
	seeds := []struct {
		which uint8
		body  string
	}{
		// J-1: an Amount's inner member next to a root member of the same name, and the alias idiom.
		{5, `{"total":{"amountMinor":5,"currency":214}}`},
		{5, `{"total":"x"}`},
		{5, `{"fee":{"amountMinor":"5","currency":"DOP"}}`},
		{5, `{"id":"o1","lines":[{"id":"x"}]}`},
		{5, `{"lines":[5]}`},
		{5, `{"num":{}}`},
		{5, `{"qty":"s"}`},
		// J-2: a map key with a dot.
		{0, `{"m":{"x.ptr":{"k.n":[{"n":"s"}]}}}`},
		{0, `{"m":{"a/b~c":{"":[null,{"s":5}]}}}`},
		// JF-1: names that fold to two fields, a string option on any.
		{0, `{"tw":{"Name":1,"qty":"s"}}`},
		{4, `{"Name":1,"qty":"s"}`},
		{0, `{"sa":1,"qty":"s"}`},
		{0, `{"Bid":"x"}`},
		// JX-1: the same, deeper in the body, on a member whose path ends with the path of the fault.
		{0, `{"tw":{"Name":1},"Name":5}`},
		{0, `{"self":{"sl":[1]},"sl":"x"}`},
		{0, `{"self":{"op":{}},"op":5}`},
		{0, `{"kids":{"k":{"sl":[1]}},"sl":"x"}`},
		// JY-1: a dot in a map key makes two pointers one Field (a wrong field on the old walker).
		{0, `{"kids":{"x.self":{"sl":[1]},"x":{"self":{"sl":"s"}}}}`},
		{0, `{"kids":{"x.self":{"op":{}},"x":{"self":{"op":5}}}}`},
		{0, `{"kids":{"x.self":{"tw":{"Name":1}},"x":{"self":{"tw":5}}}}`},
		{0, `{"m":{"a.b":{"c.d":[{"n":"s"}]}}}`},
		{0, `{"kids":{"a.self.kids.b":{"qty":"s"}}}`},
		// Escapes, names with a dot, case, embedded structs, interfaces and json's own types.
		{0, `{"kids":{"":0}}`},
		{0, `{"x~y/z":"s","a.b":"t"}`},
		{0, `{"QTY":"s"}`},
		{0, `{"bid":"x","pb":5}`},
		{0, `{"str":"abc"}`},
		{0, `{"when":5}`},
		{0, `{"whens":[null,{}]}`},
		{0, `{"stringer":5}`},
		{0, `{"arr":[null,{"n":"s"}]}`},
		{0, `{"self":{"self":{"qty":"s"}}}`},
		{1, `[{"qty":1},{"qty":"s"}]`},
		{2, `{"k.1":{"ptr":{"n":true}}}`},
		{3, `{"Ptr":{"S":5}}`},
		{0, `5`},
		{0, `{"qty":`},
		// JZ-1 to JZ-5: the bodies of the exact-rule check; json v2 names no field for any of them.
		{6, `{"m":{"x.a":1}}`},
		{7, `{"Q":"s"}`},
		{8, `{"V":"s"}`},
		{9, `{"a":{"b":"s"}}`},
		{10, `{"a.b":"s"}`},
		{11, `{"e":1}`},
	}
	for _, s := range seeds {
		f.Add(s.which, s.body)
	}
	f.Fuzz(func(t *testing.T, which uint8, body string) {
		target := fzTargets[int(which)%len(fzTargets)]
		first := target.decode([]byte(body))
		req := httptest.NewRequest("POST", target.route, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := srv.Test(req)
		if err != nil {
			t.Fatalf("srv.Test: %v", err)
		}
		raw, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatalf("reading the answer: %v", err)
		}
		var env envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("body %q: the answer %q is not an envelope", body, raw)
		}
		var typeErr *json.UnmarshalTypeError
		isTypeErr := errors.As(first, &typeErr)
		var keys []string
		if env.Error != nil {
			for k, v := range env.Error.Fields {
				if v == "Wrong type" {
					keys = append(keys, k)
				}
			}
		}
		switch {
		case !isTypeErr && len(keys) > 0:
			t.Fatalf("body %q: Fields %v has a Wrong type, but the first decode's error is %v", body, env.Error.Fields, first)
		case !isTypeErr:
			return
		case len(keys) != 1:
			t.Fatalf("body %q: answer %q, want one Wrong type in Fields (the first decode's error is %v)", body, raw, first)
		}
		want := "body"
		if pair := fzExpectedPair(typeErr); pair != "" {
			want = fzCut(pair, 64)
		}
		if keys[0] != want {
			t.Fatalf("body %q: key = %q, want %q (decoder's Field %q, Type %v)", body, keys[0], want, typeErr.Field, typeErr.Type)
		}
		for seg := range strings.SplitSeq(keys[0], ".") {
			if seg != "" && strings.Trim(seg, "0123456789") == "" {
				t.Fatalf("body %q: key %q holds an index", body, keys[0])
			}
		}
	})
}

// fzCut cuts s to n bytes, not in the middle of a character, as the server does.
func fzCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// fzExpectedPair is the pair the package must give for a type error of the first decode, computed here and
// never by the package. json v1: the decoder's own Field. json v2: none, whatever the type and the body:
// the Field of json v2's error is not a reliable path, so no field is named and the key is "body" (lead
// engineer, 2026-12-05).
func fzExpectedPair(typeErr *json.UnmarshalTypeError) string {
	if jsonV2 {
		return ""
	}
	return typeErr.Field
}
