package jcs_test

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// A golden check of Decode over declared named types, the ones reflect.StructOf cannot build (unexported
// embeds, pointers to them, marshal methods, IsZero, self-pointers, time.Time, json.RawMessage, any,
// named byte slices). A test binary sees one toolchain setting only, so this test does not compare two
// readings: each case states, by hand, what a document must read as (the exact JSON names of its fields,
// the value each text stands for, what must be refused and why), and every setting has to meet it. It
// is run on Go 1.27 with and without GOEXPERIMENT=nojsonv2 (Go 1.26 is assumed to read as nojsonv2 does); the differential test of
// decode_differential_test.go covers generated StructOf types.
//
// For each accepted type, generated documents (a fixed seed, so a failure can be rebuilt) hold the field
// names spelled plainly, with escapes (\u00xx, first character or all), case variants (which must be
// refused as "Name not exact"), unknown names, each value in several spellings (escaped characters,
// whitespace) and random sets of two or three members in any order, some with a variant or an unknown
// name among them: the first offending member in document order decides the reason, an accepted document
// fills exactly the fields it names with the values they stand for, and nothing else.

// gValue is the text of a JSON value and what the field must hold after reading it.
type gValue struct {
	text string // JSON, with ~u for a backslash-u (see u)
	want any
}

// gBad is a value text that must be refused as the reason says.
type gBad struct{ text, reason string }

// gField is one name a document may use for the type, the values it takes and a reader of what it filled.
type gField struct {
	name   string
	values []gValue
	bad    []gBad
	get    func(p any) any
}

type gCase struct {
	name    string
	zero    func() any
	refuse  string            // when the type itself must be refused (ErrInvalidCall): its reason
	fields  []gField          // the names of the type, as encoding/json v1 computes them
	shadows []func(p any) any // fields no name of the document may fill: they stay zero
	unknown []string          // names that match nothing, not even by case
	docs    []string          // for a refused type: documents to try
}

func newOf[T any]() func() any { return func() any { return new(T) } }

func readOf[T any](f func(*T) any) func(any) any { return func(p any) any { return f(p.(*T)) } }

var (
	gStrings = []gValue{
		{`"a"`, "a"},
		{`"~u0061b"`, "ab"},
		{`"x~u0022y~u005cz"`, `x"y\z`},
		{`"l1\nl2\t\"q\" \\ \/"`, "l1\nl2\t\"q\" \\ /"},
		{`"é€"`, "é€"},
		{`"~ud83d~ude00"`, "😀"},
		{`"ctl~u0001~u001f"`, "ctl\x01\x1f"},
		{`"~u00e9"`, "é"},
	}
	gInts = []gValue{
		{`7`, int64(7)},
		{`-3`, int64(-3)},
		{`9007199254740991`, int64(9007199254740991)},
	}
	gBytes = []gValue{
		{`"aGk="`, "hi"},
		{`"aGVs\nbG8="`, "hello"},
		{`"aGVsbG9="`, "hello"},
		{`[104,105]`, "hi"},
		{`"~u0061GVsbG8="`, "hello"},
	}
	gBadBytes   = []gBad{{`"!!!"`, notDecodable}, {`"aGk"`, notDecodable}, {`[256]`, notDecodable}, {`{}`, notDecodable}}
	gInstant    = "2024-01-01T00:00:00Z"
	gTimeValues = []gValue{
		{`"2024-01-01T00:00:00Z"`, gInstant},
		{`"2024-01-01T00:00:00~u005a"`, gInstant},
		{`"2024-01-01T00:00:00~u005A"`, gInstant},
		{`"2024-01-01T01:00:00~u002b01:00"`, gInstant},
		{`"2024-01-01T01:00:00+01:00"`, gInstant},
		{`"2023-12-31T23:00:00~u002d01:00"`, gInstant},
		{`"2024-01-01T00:00:00.5~u005a"`, "2024-01-01T00:00:00.5Z"},
	}
	gBadTimes = []gBad{
		{`"2024-01-01"`, notDecodable},
		{`"2024-01-01T00:00:00"`, notDecodable},
		{`"2024-01-01t00:00:00z"`, notDecodable},
		{`"2024-01-01T00:00:00Z\n"`, notDecodable},
		{`"2024-01-01T00:00:00Z~u0022"`, notDecodable},
		{`" 2024-01-01T00:00:00Z"`, notDecodable},
		{`20240101`, notDecodable},
		{`[]`, notDecodable},
	}
	gRaw = []gValue{
		{`{"b":1,"a":2}`, `{"a":2,"b":1}`},
		{`{ "b" : "~u0041" , "~u0061" : [ 1 , 2 ] }`, `{"a":[1,2],"b":"A"}`},
		{`"x~u000a~u0022"`, `"x\n\""`},
		{`[1, 2 ,true]`, `[1,2,true]`},
		{`7`, `7`},
		{`"~u005a"`, `"Z"`},
	}
	gAny = []gValue{
		{`{"b":1,"a":[2,"x"]}`, `{"a":[2,"x"],"b":1}`},
		{`{ "~u0062" : { "z" : 1 , "y" : "~u0041" } }`, `{"b":{"y":"A","z":1}}`},
		{`"s"`, `"s"`},
		{`"~u0073\n"`, `"s\n"`},
		{`3`, `3`},
		{`-9007199254740991`, `-9007199254740991`},
		{`true`, `true`},
		{`[]`, `[]`},
		{`{}`, `{}`},
	}
)

// Plain, tagged and ignored fields.
type gPlain struct {
	A    string
	B    int64  `json:"b"`
	C    string `json:"-"`
	D    string `json:"d,omitempty"`
	E    string `json:",omitzero"`
	F    string `json:"-,"`
	G    string `json:"Tag Name!"`
	H    string `json:"é1"`
	priv string
}

// GBase is exported and embedded as a value, as a pointer and under a tag.
type GBase struct {
	X int64 `json:"x"`
	N string
}

type (
	gEmbExp    struct{ GBase }
	gEmbExpPtr struct{ *GBase }
	gEmbExpTag struct {
		GBase `json:"base"`
	}
	gEmbExpPtrT struct {
		*GBase `json:"base"`
	}
	gEmbExpOwn struct {
		GBase
		Y string `json:"y"`
	}
)

// gInner is unexported and embedded; the same with methods json v2 reads as marshalers.
type (
	gInner struct {
		X int64
		Z string `json:"z"`
	}
	gInnerM struct {
		X int64
		Z string `json:"z"`
	}
	gInnerT struct {
		X int64
		Z string `json:"z"`
	}
	gInnerZ struct {
		X int64
		Z string `json:"z"`
	}
	gInnerP struct {
		X int64
		Z string `json:"z"`
	}
	gInnerD struct{ gInnerM } // a marshal method promoted into the unexported type
)

func (gInnerM) MarshalJSON() ([]byte, error)  { return []byte(`{}`), nil }
func (gInnerT) MarshalText() ([]byte, error)  { return []byte(`x`), nil }
func (gInnerZ) IsZero() bool                  { return false }
func (*gInnerP) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }

type (
	gUnexp    struct{ gInner }
	gUnexpM   struct{ gInnerM }
	gUnexpT   struct{ gInnerT }
	gUnexpZ   struct{ gInnerZ }
	gUnexpP   struct{ gInnerP }
	gUnexpD   struct{ gInnerD }
	gUnexpOpt struct {
		gInner `json:",omitempty"`
	}
	gUnexpZeroOpt struct {
		gInnerZ `json:",omitzero"`
		Y       string `json:"y"`
	}
	gUnexpDash struct {
		gInnerM `json:"-"`
		Y       string `json:"y"`
	}
)

// Exported types with methods, embedded.
type (
	GMarsh struct {
		X int64 `json:"x"`
		N string
	}
	GText struct {
		X int64 `json:"x"`
		N string
	}
	GZero struct {
		X int64 `json:"x"`
		N string
	}
)

func (GMarsh) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }
func (GText) MarshalText() ([]byte, error)  { return []byte(`x`), nil }
func (GZero) IsZero() bool                  { return false }

type (
	gExpMarsh struct{ GMarsh }
	gExpText  struct{ GText }
	gExpZero  struct {
		GZero `json:",omitzero"`
		Y     string `json:"y"`
	}
	gExpMarshTag struct {
		GMarsh `json:"m"`
	}
)

// Marshal-only methods on plain fields.
type (
	gMT struct {
		X int64 `json:"x"`
		N string
	}
	gMJ struct {
		X int64 `json:"x"`
		N string
	}
	gZ struct {
		X int64 `json:"x"`
		N string
	}
	gMethods struct {
		T gMT `json:"t"`
		J gMJ `json:"j,omitempty"`
		Z gZ  `json:"z,omitzero"`
		P *gMJ
	}
)

func (gMT) MarshalText() ([]byte, error) { return []byte(`x`), nil }
func (gMJ) MarshalJSON() ([]byte, error) { return []byte(`{}`), nil }
func (gZ) IsZero() bool                  { return true }

// Self-pointers: exported, so encoding/json allocates the pointer.
type (
	GSelfTag struct {
		*GSelfTag `json:"s"`
		X         int64 `json:"x"`
	}
	GSelfBare struct {
		*GSelfBare
		X int64 `json:"x"`
	}
)

type (
	gTimesT struct {
		T time.Time
		P *time.Time           `json:"p"`
		D time.Duration        `json:"d"`
		M map[string]time.Time `json:"m"`
		L []time.Time          `json:"l"`
	}
	gRawT struct {
		R json.RawMessage
		P *json.RawMessage `json:"p"`
	}
	gAnyT struct {
		V any
		P *any           `json:"p"`
		M map[string]any `json:"m"`
		S []any          `json:"s"`
	}
	gBlob   []byte
	gOctet  byte
	gBytesT struct {
		B []byte
		N gBlob    `json:"n"`
		O []gOctet `json:"o"`
	}
	gNested struct {
		L []gPlain          `json:"l"`
		M map[string]gPlain `json:"m"`
		P *gPlain           `json:"p"`
	}
)

// Dominance: the shallowest wins, at one depth a tagged field wins, a type reached twice is ambiguous.
type (
	GInnerX struct {
		X int64
		K string
	}
	gDom struct {
		GInnerX
		X string
	}
	GTaggedV struct {
		V string `json:"V"`
	}
	GBareV struct {
		V string
		W string
	}
	gDomTag struct {
		GTaggedV
		GBareV
	}
	gTwice struct {
		holderA
		holderB
		Y int64 `json:"x"`
	}
	gUnexpFields struct {
		a int64
		B int64
	}
)

func chain(s *GSelfTag) any {
	var xs []int64
	for ; s != nil; s = s.GSelfTag {
		xs = append(xs, s.X)
	}
	return xs
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func rawText(r *json.RawMessage) any {
	if r == nil {
		return ""
	}
	return string(*r)
}

func marshalled(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return "error: " + err.Error()
	}
	return string(b)
}

// intField and strField make a field that reads one value off the target.
func intF[T any](name string, f func(*T) int64) gField {
	return gField{name: name, values: gInts, get: readOf(func(p *T) any { return f(p) })}
}

func strF[T any](name string, f func(*T) string) gField {
	return gField{name: name, values: gStrings, get: readOf(func(p *T) any { return f(p) })}
}

var goldenCases = []gCase{
	{
		name: "plain, tagged, dash, options, symbols",
		zero: newOf[gPlain](),
		fields: []gField{
			strF("A", func(p *gPlain) string { return p.A }),
			intF("b", func(p *gPlain) int64 { return p.B }),
			strF("d", func(p *gPlain) string { return p.D }),
			strF("E", func(p *gPlain) string { return p.E }),
			strF("-", func(p *gPlain) string { return p.F }),
			strF("Tag Name!", func(p *gPlain) string { return p.G }),
			strF("é1", func(p *gPlain) string { return p.H }),
		},
		shadows: []func(any) any{readOf(func(p *gPlain) any { return p.C })},
		unknown: []string{"C", "priv", "zz"},
	},
	{
		name: "exported embed, value",
		zero: newOf[gEmbExp](),
		fields: []gField{
			intF("x", func(p *gEmbExp) int64 { return p.X }),
			strF("N", func(p *gEmbExp) string { return p.N }),
		},
	},
	{
		name: "exported embed, pointer",
		zero: newOf[gEmbExpPtr](),
		fields: []gField{
			intF("x", func(p *gEmbExpPtr) int64 {
				if p.GBase == nil {
					return 0
				}
				return p.X
			}),
			strF("N", func(p *gEmbExpPtr) string {
				if p.GBase == nil {
					return ""
				}
				return p.N
			}),
		},
	},
	{
		name: "exported embed, tagged",
		zero: newOf[gEmbExpTag](),
		fields: []gField{{
			name:   "base",
			values: []gValue{{`{"x":3,"N":"n"}`, "3/n"}, {`{"~u0078":4,"N":"~u006e"}`, "4/n"}, {`{}`, "0/"}},
			bad:    []gBad{{`{"X":3}`, notExact}, {`{"n":"a"}`, notExact}, {`{"q":1}`, notDecodable}},
			get:    readOf(func(p *gEmbExpTag) any { return fmt.Sprintf("%d/%s", p.GBase.X, p.GBase.N) }),
		}},
		unknown: []string{"x", "N", "GBase"},
	},
	{
		name: "exported embed, pointer, tagged",
		zero: newOf[gEmbExpPtrT](),
		fields: []gField{{
			name:   "base",
			values: []gValue{{`{"x":3,"N":"n"}`, "3/n"}, {`{}`, "0/"}},
			bad:    []gBad{{`{"X":3}`, notExact}},
			get: readOf(func(p *gEmbExpPtrT) any {
				if p.GBase == nil {
					return ""
				}
				return fmt.Sprintf("%d/%s", p.GBase.X, p.GBase.N)
			}),
		}},
		unknown: []string{"x"},
	},
	{
		name: "exported embed with a field of its own",
		zero: newOf[gEmbExpOwn](),
		fields: []gField{
			intF("x", func(p *gEmbExpOwn) int64 { return p.X }),
			strF("N", func(p *gEmbExpOwn) string { return p.N }),
			strF("y", func(p *gEmbExpOwn) string { return p.Y }),
		},
	},
	{
		name: "unexported embed, value",
		zero: newOf[gUnexp](),
		fields: []gField{
			intF("X", func(p *gUnexp) int64 { return p.X }),
			strF("z", func(p *gUnexp) string { return p.Z }),
		},
		unknown: []string{"gInner"},
	},
	{
		name: "unexported embed with MarshalJSON, value",
		zero: newOf[gUnexpM](),
		fields: []gField{
			intF("X", func(p *gUnexpM) int64 { return p.X }),
			strF("z", func(p *gUnexpM) string { return p.Z }),
		},
		unknown: []string{"gInnerM"},
	},
	{
		name: "unexported embed with MarshalText, value",
		zero: newOf[gUnexpT](),
		fields: []gField{
			intF("X", func(p *gUnexpT) int64 { return p.X }),
			strF("z", func(p *gUnexpT) string { return p.Z }),
		},
	},
	{
		name: "unexported embed with IsZero, value",
		zero: newOf[gUnexpZ](),
		fields: []gField{
			intF("X", func(p *gUnexpZ) int64 { return p.X }),
			strF("z", func(p *gUnexpZ) string { return p.Z }),
		},
	},
	{
		name: "unexported embed with a pointer-receiver MarshalJSON, value",
		zero: newOf[gUnexpP](),
		fields: []gField{
			intF("X", func(p *gUnexpP) int64 { return p.X }),
			strF("z", func(p *gUnexpP) string { return p.Z }),
		},
	},
	{
		name: "unexported embed with a method promoted into it, value",
		zero: newOf[gUnexpD](),
		fields: []gField{
			intF("X", func(p *gUnexpD) int64 { return p.X }),
			strF("z", func(p *gUnexpD) string { return p.Z }),
		},
	},
	{
		name: "unexported embed, options only",
		zero: newOf[gUnexpOpt](),
		fields: []gField{
			intF("X", func(p *gUnexpOpt) int64 { return p.X }),
			strF("z", func(p *gUnexpOpt) string { return p.Z }),
		},
	},
	{
		name: "unexported embed, IsZero and omitzero without a name",
		zero: newOf[gUnexpZeroOpt](),
		fields: []gField{
			intF("X", func(p *gUnexpZeroOpt) int64 { return p.X }),
			strF("z", func(p *gUnexpZeroOpt) string { return p.Z }),
			strF("y", func(p *gUnexpZeroOpt) string { return p.Y }),
		},
	},
	{
		name: "unexported embed tagged dash",
		zero: newOf[gUnexpDash](),
		fields: []gField{
			strF("y", func(p *gUnexpDash) string { return p.Y }),
		},
		unknown: []string{"X", "z"},
	},
	{
		name: "exported embed with MarshalJSON, untagged",
		zero: newOf[gExpMarsh](),
		fields: []gField{
			intF("x", func(p *gExpMarsh) int64 { return p.X }),
			strF("N", func(p *gExpMarsh) string { return p.N }),
		},
	},
	{
		name: "exported embed with MarshalText, untagged",
		zero: newOf[gExpText](),
		fields: []gField{
			intF("x", func(p *gExpText) int64 { return p.X }),
			strF("N", func(p *gExpText) string { return p.N }),
		},
	},
	{
		name: "exported embed with IsZero and omitzero",
		zero: newOf[gExpZero](),
		fields: []gField{
			intF("x", func(p *gExpZero) int64 { return p.X }),
			strF("N", func(p *gExpZero) string { return p.N }),
			strF("y", func(p *gExpZero) string { return p.Y }),
		},
	},
	{
		name: "exported embed with MarshalJSON, tagged",
		zero: newOf[gExpMarshTag](),
		fields: []gField{{
			name:   "m",
			values: []gValue{{`{"x":3,"N":"n"}`, "3/n"}, {`{}`, "0/"}},
			bad:    []gBad{{`{"X":3}`, notExact}},
			get:    readOf(func(p *gExpMarshTag) any { return fmt.Sprintf("%d/%s", p.GMarsh.X, p.GMarsh.N) }),
		}},
	},
	{
		name: "marshal-only methods on plain fields",
		zero: newOf[gMethods](),
		fields: []gField{
			structF("t", func(p *gMethods) string { return fmt.Sprintf("%d/%s", p.T.X, p.T.N) }),
			structF("j", func(p *gMethods) string { return fmt.Sprintf("%d/%s", p.J.X, p.J.N) }),
			structF("z", func(p *gMethods) string { return fmt.Sprintf("%d/%s", p.Z.X, p.Z.N) }),
			structF("P", func(p *gMethods) string {
				if p.P == nil {
					return "0/"
				}
				return fmt.Sprintf("%d/%s", p.P.X, p.P.N)
			}),
		},
	},
	{
		name: "exported self-pointer, tagged",
		zero: newOf[GSelfTag](),
		fields: []gField{
			intF("x", func(p *GSelfTag) int64 { return p.X }),
			{
				name:   "s",
				values: []gValue{{`{"x":1}`, []int64{1}}, {`{"x":1,"s":{"x":2}}`, []int64{1, 2}}, {`{"s":{"s":{"x":3}}}`, []int64{0, 0, 3}}},
				bad:    []gBad{{`{"X":1}`, notExact}, {`{"s":{"S":{}}}`, notExact}},
				get:    readOf(func(p *GSelfTag) any { return chain(p.GSelfTag) }),
			},
		},
	},
	{
		name: "exported self-pointer, untagged",
		zero: newOf[GSelfBare](),
		fields: []gField{
			intF("x", func(p *GSelfBare) int64 { return p.X }),
		},
		shadows: []func(any) any{readOf(func(p *GSelfBare) any { return p.GSelfBare == nil })},
	},
	{
		name: "time.Time, Duration, pointers, maps and slices of them",
		zero: newOf[gTimesT](),
		fields: []gField{
			{name: "T", values: gTimeValues, bad: gBadTimes, get: readOf(func(p *gTimesT) any { return instant(p.T) })},
			{name: "p", values: gTimeValues, bad: gBadTimes, get: readOf(func(p *gTimesT) any {
				if p.P == nil {
					return ""
				}
				return instant(*p.P)
			})},
			{
				name:   "d",
				values: []gValue{{`1500`, int64(1500)}, {`-7`, int64(-7)}, {`9007199254740991`, int64(9007199254740991)}},
				bad:    []gBad{{`"1s"`, notDecodable}, {`"1500"`, notDecodable}, {`[]`, notDecodable}},
				get:    readOf(func(p *gTimesT) any { return int64(p.D) }),
			},
			{
				name: "m",
				values: []gValue{
					{`{"k":"2024-01-01T00:00:00Z"}`, map[string]string{"k": gInstant}},
					{`{"k":"2024-01-01T00:00:00~u005a","~u006b2":"2024-01-01T01:00:00~u002b01:00"}`, map[string]string{"k": gInstant, "k2": gInstant}},
				},
				bad: []gBad{{`{"k":"2024-01-01"}`, notDecodable}, {`{"k":"2024-01-01T00:00:00Z\n"}`, notDecodable}},
				get: readOf(func(p *gTimesT) any {
					if p.M == nil {
						return map[string]string(nil)
					}
					out := map[string]string{}
					for k, v := range p.M {
						out[k] = instant(v)
					}
					return out
				}),
			},
			{
				name: "l",
				values: []gValue{
					{`["2024-01-01T00:00:00Z"]`, []string{gInstant}},
					{`["2024-01-01T00:00:00~u005a","2024-01-01T01:00:00~u002b01:00"]`, []string{gInstant, gInstant}},
					{`[]`, []string{}},
				},
				bad: []gBad{{`["2024-01-01T00:00:00Z",""]`, notDecodable}},
				get: readOf(func(p *gTimesT) any {
					if p.L == nil {
						return []string(nil)
					}
					out := []string{}
					for _, v := range p.L {
						out = append(out, instant(v))
					}
					return out
				}),
			},
		},
	},
	{
		name: "json.RawMessage, value and pointer",
		zero: newOf[gRawT](),
		fields: []gField{
			{name: "R", values: gRaw, get: readOf(func(p *gRawT) any { return string(p.R) })},
			{name: "p", values: gRaw, get: readOf(func(p *gRawT) any { return rawText(p.P) })},
		},
	},
	{
		name: "any, *any, maps and slices of any",
		zero: newOf[gAnyT](),
		fields: []gField{
			{name: "V", values: gAny, get: readOf(func(p *gAnyT) any { return marshalled(p.V) })},
			{name: "p", values: gAny, get: readOf(func(p *gAnyT) any {
				if p.P == nil {
					return "nil"
				}
				return marshalled(*p.P)
			})},
			{
				name:   "m",
				values: []gValue{{`{"B":1,"a":[2]}`, `{"B":1,"a":[2]}`}, {`{"~u0061":"x"}`, `{"a":"x"}`}, {`{}`, `{}`}},
				get:    readOf(func(p *gAnyT) any { return marshalled(p.M) }),
			},
			{
				name:   "s",
				values: []gValue{{`[1,"a",{"b":true}]`, `[1,"a",{"b":true}]`}, {`[]`, `[]`}},
				get:    readOf(func(p *gAnyT) any { return marshalled(p.S) }),
			},
		},
	},
	{
		name: "byte slices, named and with a named element",
		zero: newOf[gBytesT](),
		fields: []gField{
			{name: "B", values: gBytes, bad: gBadBytes, get: readOf(func(p *gBytesT) any { return string(p.B) })},
			{name: "n", values: gBytes, bad: gBadBytes, get: readOf(func(p *gBytesT) any { return string(p.N) })},
			{name: "o", values: gBytes, bad: gBadBytes, get: readOf(func(p *gBytesT) any {
				out := make([]byte, len(p.O))
				for i, o := range p.O {
					out[i] = byte(o)
				}
				return string(out)
			})},
		},
	},
	{
		name: "structs in slices, maps and pointers",
		zero: newOf[gNested](),
		fields: []gField{
			{
				name:   "l",
				values: []gValue{{`[{"A":"x","b":1},{"E":"~u0079"}]`, "x/1|y/0"}, {`[]`, ""}},
				bad:    []gBad{{`[{"a":"x"}]`, notExact}, {`[{"A":"x"},{"B":1}]`, notExact}, {`[{"C":"x"}]`, notDecodable}},
				get: readOf(func(p *gNested) any {
					var parts []string
					for _, e := range p.L {
						parts = append(parts, fmt.Sprintf("%s%s/%d", e.A, e.E, e.B))
					}
					return strings.Join(parts, "|")
				}),
			},
			{
				name:   "m",
				values: []gValue{{`{"k":{"A":"x"},"j":{"b":2}}`, "j:0|k:0"}, {`{}`, ""}},
				bad:    []gBad{{`{"k":{"a":"x"}}`, notExact}},
				get: readOf(func(p *gNested) any {
					var parts []string
					for k := range p.M {
						parts = append(parts, k+":0")
					}
					sortStrings(parts)
					return strings.Join(parts, "|")
				}),
			},
			{
				name:   "p",
				values: []gValue{{`{"A":"x"}`, "x"}, {`{}`, ""}},
				bad:    []gBad{{`{"AA":"x"}`, notDecodable}, {`{"a":"x"}`, notExact}},
				get: readOf(func(p *gNested) any {
					if p.P == nil {
						return "nil"
					}
					return p.P.A
				}),
			},
		},
	},
	{
		name: "dominance: the outer field over a promoted one",
		zero: newOf[gDom](),
		fields: []gField{
			strF("X", func(p *gDom) string { return p.X }),
			strF("K", func(p *gDom) string { return p.K }),
		},
		shadows: []func(any) any{readOf(func(p *gDom) any { return p.GInnerX.X })},
	},
	{
		name: "dominance: a tagged field over an untagged one at one depth",
		zero: newOf[gDomTag](),
		fields: []gField{
			strF("V", func(p *gDomTag) string { return p.GTaggedV.V }),
			strF("W", func(p *gDomTag) string { return p.W }),
		},
		shadows: []func(any) any{readOf(func(p *gDomTag) any { return p.GBareV.V })},
	},
	{
		name: "a type reached twice at one level is ambiguous",
		zero: newOf[gTwice](),
		fields: []gField{
			intF("x", func(p *gTwice) int64 { return p.Y }),
		},
		shadows: []func(any) any{
			readOf(func(p *gTwice) any { return p.holderA.X }),
			readOf(func(p *gTwice) any { return p.holderB.X }),
		},
	},
	{
		name: "unexported fields are no names",
		zero: newOf[gUnexpFields](),
		fields: []gField{
			intF("B", func(p *gUnexpFields) int64 { return p.B }),
		},
		unknown: []string{"a", "A"},
	},

	// The types Decode refuses before it looks at a document.
	{name: "refused: unexported embed with a marshal method and a name", refuse: unexportedEmbedTag, zero: newOf[gRefTagM](), docs: []string{`{"in":{"X":7}}`, `{}`}},
	{name: "refused: unexported embed with IsZero and omitzero and a name", refuse: unexportedEmbedTag, zero: newOf[gRefTagZ](), docs: []string{`{"in":{"X":7}}`, `{}`}},
	{name: "refused: unexported embed with a name and no method", refuse: unexportedEmbedTag, zero: newOf[gRefTagPlain](), docs: []string{`{"in":{"X":7}}`, `{}`}},
	{name: "refused: unexported embedded pointer with a name", refuse: unexportedEmbedTag, zero: newOf[gRefPtrTag](), docs: []string{`{"in":{"X":7}}`, `{}`}},
	{name: "refused: unexported embedded pointer", refuse: unexportedEmbedPointer, zero: newOf[gRefPtr](), docs: []string{`{"X":7}`, `{}`}},
	{name: "refused: unexported self-pointer, untagged", refuse: unexportedEmbedPointer, zero: newOf[gRefSelf](), docs: []string{`{"X":7}`, `{}`}},
	{name: "refused: unexported self-pointer, tagged", refuse: unexportedEmbedTag, zero: newOf[gRefSelfTag](), docs: []string{`{"s":{"X":7}}`, `{}`}},
	{name: "refused: a streaming decoder on a named string", refuse: streamingDecoder, zero: newOf[gRefStream](), docs: []string{`{"c":"x"}`, `{}`}},
	{name: "refused: a promoted decoder", refuse: "Promoted decoder", zero: newOf[gRefPromoted](), docs: []string{`{"c":"x"}`, `{}`}},
}

// structF is a field whose values are a struct {"x":..,"N":..} read as "x/N".
func structF[T any](name string, f func(*T) string) gField {
	return gField{
		name:   name,
		values: []gValue{{`{"x":3,"N":"n"}`, "3/n"}, {`{"~u0078":4,"N":"~u006e"}`, "4/n"}, {`{}`, "0/"}},
		bad:    []gBad{{`{"X":3}`, notExact}, {`{"n":"a"}`, notExact}, {`{"q":1}`, notDecodable}},
		get:    readOf(func(p *T) any { return f(p) }),
	}
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

type (
	gRefTagM struct {
		gInnerM `json:"in"`
		In      Other
	}
	gRefTagZ struct {
		gInnerZ `json:"in,omitzero"`
		In      Other
	}
	gRefTagPlain struct {
		gInner `json:"in"`
		In     Other
	}
	gRefPtrTag struct {
		*gInner `json:"in"`
	}
	gRefPtr struct {
		*gInner
	}
	gRefSelf struct {
		*gRefSelf
		Y int64 `json:"y"`
	}
	gRefSelfTag struct {
		*gRefSelfTag `json:"s"`
		Y            int64 `json:"y"`
	}
	gRefStream struct {
		C streamString `json:"c"`
	}
	gRefPromoted struct {
		recorder
		C string `json:"c"`
	}
)

func TestDecodeGolden(t *testing.T) {
	t.Parallel()
	total := 0
	for _, c := range goldenCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.refuse != "" {
				for _, doc := range c.docs {
					wantTypeRefused(t, doc, c.zero(), c.refuse)
				}
				return
			}
			runGolden(t, c)
		})
		total++
	}
	if total < 30 {
		t.Errorf("%d golden cases, want at least 30", total)
	}
}

// spellings returns the JSON text of a member name: plain, its first character escaped and all of them.
func spellings(name string) []string {
	var first, all strings.Builder
	first.WriteByte('"')
	all.WriteByte('"')
	for i, r := range name {
		esc := fmt.Sprintf("~u%04x", r)
		if r >= 0x10000 {
			panic("name outside the BMP")
		}
		all.WriteString(esc)
		if i == 0 {
			first.WriteString(esc)
		} else {
			first.WriteRune(r)
		}
	}
	first.WriteByte('"')
	all.WriteByte('"')
	return []string{`"` + name + `"`, first.String(), all.String()}
}

// variants are spellings of name that differ from it only in case.
func variants(name string) []string {
	r, size := utf8.DecodeRuneInString(name)
	out := []string{strings.ToUpper(name), strings.ToLower(name)}
	swapped := strings.ToUpper(string(r))
	if swapped == string(r) {
		swapped = strings.ToLower(string(r))
	}
	out = append(out, swapped+name[size:])
	return out
}

type gMember struct {
	name  string // the member's name, decoded
	key   string // its JSON spelling
	value string // its JSON value text
	field *gField
	want  any
}

func runGolden(t *testing.T, c gCase) {
	h := fnv.New64a()
	h.Write([]byte(c.name))
	rng := rand.New(rand.NewPCG(20261204, h.Sum64()))

	exact := map[string]*gField{}
	for i := range c.fields {
		exact[c.fields[i].name] = &c.fields[i]
	}
	for i := range c.fields {
		for j := i + 1; j < len(c.fields); j++ {
			if strings.EqualFold(c.fields[i].name, c.fields[j].name) {
				t.Fatalf("the case names %q and %q, which differ only in case: the reader refuses such a document", c.fields[i].name, c.fields[j].name)
			}
		}
	}
	// oracle is what a document of these members must give, from the declared names alone: the first
	// member that is not an exact name decides.
	oracle := func(members []gMember) string {
		for _, m := range members {
			if _, ok := exact[m.name]; ok {
				continue
			}
			for n := range exact {
				if strings.EqualFold(n, m.name) {
					return notExact
				}
			}
			return notDecodable
		}
		return ""
	}
	zeroValue := func(f *gField) any { return f.get(c.zero()) }

	docs := 0
	check := func(members []gMember, forced string) {
		t.Helper()
		var parts []string
		for _, m := range members {
			parts = append(parts, m.key+pick(rng, []string{":", " : ", "\n:\t"})+m.value)
		}
		doc := pick(rng, []string{"", " ", "\n"}) + "{" + strings.Join(parts, pick(rng, []string{",", " , ", ",\n"})) + pick(rng, []string{"", " "}) + "}"
		doc = u(doc)
		want := forced
		if want == "" {
			want = oracle(members)
		}
		docs++
		p := c.zero()
		err := decodeNoPanic(t, []byte(doc), p)
		if want != "" {
			wantRefused(t, err, want, doc)
			// A refused document leaves the target as it was: nothing is filled.
			for i := range c.fields {
				if got := c.fields[i].get(p); !reflect.DeepEqual(got, zeroValue(&c.fields[i])) {
					t.Fatalf("Decode(%q) was refused and still filled %q with %#v", doc, c.fields[i].name, got)
				}
			}
			return
		}
		if err != nil {
			t.Fatalf("Decode(%q) error = %v, want it accepted", doc, err)
		}
		filled := map[string]any{}
		for _, m := range members {
			filled[m.name] = m.want
		}
		for i := range c.fields {
			f := &c.fields[i]
			expect, ok := filled[f.name]
			if !ok {
				expect = zeroValue(f)
			}
			if got := f.get(p); !reflect.DeepEqual(got, expect) {
				t.Fatalf("Decode(%q): field %q = %#v, want %#v", doc, f.name, got, expect)
			}
		}
		for i, s := range c.shadows {
			if got := s(p); !reflect.DeepEqual(got, s(c.zero())) {
				t.Fatalf("Decode(%q): shadowed field %d = %#v, want it untouched", doc, i, got)
			}
		}
	}

	member := func(f *gField, spelling string, v gValue) gMember {
		return gMember{name: f.name, key: spelling, value: v.text, field: f, want: v.want}
	}

	for i := range c.fields {
		f := &c.fields[i]
		// Every value of the field, under every spelling of its name.
		for vi, v := range f.values {
			for si, s := range spellings(f.name) {
				if si > 0 && vi > 1 {
					continue
				}
				check([]gMember{member(f, s, v)}, "")
			}
		}
		// Values the field refuses.
		for _, b := range f.bad {
			check([]gMember{{name: f.name, key: `"` + f.name + `"`, value: b.text, field: f}}, b.reason)
		}
		// Case variants of the name: refused, unless the variant is another field's exact name.
		for _, vn := range variants(f.name) {
			if _, ok := exact[vn]; ok || vn == f.name {
				continue
			}
			v := gValue{text: `0`}
			if len(f.values) > 0 {
				v = f.values[0]
			}
			for _, s := range spellings(vn) {
				check([]gMember{{name: vn, key: s, value: v.text, field: f, want: v.want}}, "")
			}
		}
	}
	for _, n := range append([]string{"zz", "ZZ", "_"}, c.unknown...) {
		check([]gMember{{name: n, key: `"` + n + `"`, value: `1`}}, notDecodable)
	}
	// The empty object is always read, and fills nothing.
	check(nil, "")

	// Random sets of members: fold-distinct names, in any order, a few with a variant or an unknown name.
	if len(c.fields) == 0 {
		return
	}
	for range 150 {
		n := 1 + rng.IntN(min(3, len(c.fields)))
		order := rng.Perm(len(c.fields))[:n]
		var members []gMember
		for _, idx := range order {
			f := &c.fields[idx]
			if len(f.values) == 0 {
				continue
			}
			v := f.values[rng.IntN(len(f.values))]
			s := spellings(f.name)[rng.IntN(3)]
			m := member(f, s, v)
			switch rng.IntN(8) {
			case 0:
				vn := pick(rng, variants(f.name))
				if _, ok := exact[vn]; !ok {
					m.name, m.key = vn, pick(rng, spellings(vn))
				}
			case 1:
				m.name, m.key = "zz"+f.name, `"zz`+f.name+`"`
			}
			members = append(members, m)
		}
		if len(members) == 0 || foldCollision(members) {
			continue
		}
		check(members, "")
	}
	if docs < 40 {
		t.Errorf("only %d documents generated for the case", docs)
	}
}

func foldCollision(ms []gMember) bool {
	for i := range ms {
		for j := i + 1; j < len(ms); j++ {
			if strings.EqualFold(ms[i].name, ms[j].name) {
				return true
			}
		}
	}
	return false
}

func pick[T any](rng *rand.Rand, xs []T) T { return xs[rng.IntN(len(xs))] }
