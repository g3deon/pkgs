package httpserver_test

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"reflect"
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
	typ    reflect.Type
	decode func([]byte) error
}

func fzTargetOf[T any](route string) fzTarget {
	return fzTarget{
		route: route,
		typ:   reflect.TypeFor[T](),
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
}

// FuzzDecodeFieldsKey sends any body to Ctx.Decode on a real server, into the types above. It never
// panics, and the key of a "Wrong type" in Fields is exact (see fzExpectedPair), cut to 64 bytes: on
// json v1 the decoder's own Field, on json v2 the one reading of the decoder's Field over the type's
// names, and "body" when a type that decodes itself is reachable, the Field is longer than 1024 bytes or
// it reads two ways. A key that is a subsequence of that path, or a prefix of it, fails: the oracle
// compares the whole string, computed here and not by the package.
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
		// JY-1: a dot in a map key makes two pointers one Field: two readings, no pair.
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
		if pair := fzExpectedPair(target.typ, typeErr); pair != "" {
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

// fzExpectedPair is the pair the package must give for a type error of the first decode, computed here
// from the type and the decoder's own error, never from the package. json v1: the decoder's own Field.
// json v2: the names of the one reading of the Field that ends on the error's Type, or "" when a type
// that decodes itself is reachable, the Field is over 1024 bytes, or it has no reading or more than one.
func fzExpectedPair(root reflect.Type, typeErr *json.UnmarshalTypeError) string {
	if !jsonV2 {
		return typeErr.Field
	}
	if fzReaches(root, map[reflect.Type]bool{}) || len(typeErr.Field) > 1024 || typeErr.Field == "" {
		return ""
	}
	var readings []string
	fzRead(root, strings.Split(typeErr.Field, "."), typeErr.Type, nil, &readings)
	if len(readings) != 1 {
		return ""
	}
	return readings[0]
}

var fzTimeType = reflect.TypeFor[time.Time]()

// fzReaches reports whether a type that decodes itself is reachable from t (time.Time is not one: json
// v2 decodes it with its own code).
func fzReaches(t reflect.Type, seen map[reflect.Type]bool) bool {
	if seen[t] || t == fzTimeType {
		return false
	}
	seen[t] = true
	if t.Kind() != reflect.Interface {
		p := reflect.PointerTo(t)
		if p.Implements(reflect.TypeFor[json.Unmarshaler]()) || p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
			return true
		}
	}
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return fzReaches(t.Elem(), seen)
	case reflect.Map:
		return fzReaches(t.Key(), seen) || fzReaches(t.Elem(), seen)
	case reflect.Struct:
		for _, f := range fzFields(t) {
			if fzReaches(f.typ, seen) {
				return true
			}
		}
	}
	return false
}

// fzRead collects, in readings, the names (joined by dots) of every way the tokens of a dotted Field can
// be read over t and end on want: a struct field takes one or more tokens (its name may hold dots; the
// name is matched as JSON Pointer spells it, exactly, else ignoring case), a slice or array takes one
// token of digits, and a map key takes one or more tokens. Distinct readings only.
func fzRead(t reflect.Type, tokens []string, want reflect.Type, names []string, readings *[]string) {
	t = fzDeref(t)
	if len(tokens) == 0 {
		if t == fzDeref(want) {
			joined := strings.Join(names, ".")
			for _, r := range *readings {
				if r == joined {
					return
				}
			}
			*readings = append(*readings, joined)
		}
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		for _, exact := range []bool{true, false} {
			found := false
			for _, f := range fzFields(t) {
				spelled := strings.NewReplacer("~", "~0", "/", "~1").Replace(f.name)
				for n := 1; n <= len(tokens); n++ {
					seg := strings.Join(tokens[:n], ".")
					if seg == spelled || (!exact && strings.EqualFold(seg, spelled)) {
						found = true
						fzRead(f.typ, tokens[n:], want, append(append([]string(nil), names...), f.name), readings)
					}
				}
			}
			if found {
				break
			}
		}
	case reflect.Slice, reflect.Array:
		if tok := tokens[0]; tok != "" && strings.Trim(tok, "0123456789") == "" {
			fzRead(t.Elem(), tokens[1:], want, names, readings)
		}
	case reflect.Map:
		for n := 1; n <= len(tokens); n++ {
			fzRead(t.Elem(), tokens[n:], want, names, readings)
		}
	}
}

type fzField struct {
	name string
	typ  reflect.Type
}

// fzFields lists the names a pair may use for t's fields: the json name of each exported field, the
// promoted fields of an embedded struct.
func fzFields(t reflect.Type) []fzField {
	var fields []fzField
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			if et := fzDeref(f.Type); et.Kind() == reflect.Struct {
				fields = append(fields, fzFields(et)...)
				continue
			}
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		fields = append(fields, fzField{name, f.Type})
	}
	return fields
}

func fzDeref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}
