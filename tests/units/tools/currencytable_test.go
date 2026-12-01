package tools_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/currencytable"
)

const (
	ctListOne   = "../../../tools/currencytable/iso4217/list-one.xml"
	ctListThree = "../../../tools/currencytable/iso4217/list-three.xml"
	ctTable     = "../../../currency/table.go"
	ctRegen     = "cd tools && go run ./cmd/currencytable -one currencytable/iso4217/list-one.xml -three currencytable/iso4217/list-three.xml -previous ../currency/table.go -out ../currency/table.go"
)

func ctRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ctGenerate(t *testing.T, one, three string, previous []byte, allow ...string) ([]byte, error) {
	t.Helper()
	return currencytable.Generate(strings.NewReader(one), strings.NewReader(three), previous, allow)
}

func ctFixture(t *testing.T, name string) string {
	t.Helper()
	return string(ctRead(t, filepath.Join("testdata", "currencytable", name)))
}

// ctCommitted generates from the committed lists, with the committed table as previous.
func ctCommitted(t *testing.T, previous []byte) []byte {
	t.Helper()
	out, err := ctGenerate(t, string(ctRead(t, ctListOne)), string(ctRead(t, ctListThree)), previous)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// ctRow is one entry of the generated `infos` array, read back from the source.
type ctRow struct {
	numeric                 int
	code, name              string
	minor                   int
	fund, withdrawn         bool
	hasMinor, hasFundOrWthd bool
}

// ctParsed is a generated file read with go/parser, never with regexps.
type ctParsed struct {
	header    string
	constants map[string]ctConst // by code
	infos     []ctRow            // in source order
	byAlpha   map[int]int        // packed index -> numeric code, in source order below
	alphaKeys []int
	dates     map[string]string
}

type ctConst struct {
	numeric   int
	comment   string
	withdrawn bool
}

func ctParse(t *testing.T, src []byte) ctParsed {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "table.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("generated source does not parse: %v", err)
	}
	p := ctParsed{
		constants: map[string]ctConst{},
		byAlpha:   map[int]int{},
		dates:     map[string]string{},
	}
	p.header = strings.SplitN(string(src), "\n", 2)[0]
	if file.Name.Name != "currency" {
		t.Errorf("package = %q, want currency", file.Name.Name)
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			switch {
			case gen.Tok == token.CONST && ctTypeName(vs.Type) == "Currency":
				c := ctConst{numeric: ctInt(t, vs.Values[0])}
				if vs.Comment != nil {
					c.comment = strings.TrimSpace(strings.TrimPrefix(vs.Comment.List[0].Text, "//"))
					c.withdrawn = strings.HasSuffix(c.comment, "// withdrawn")
				}
				p.constants[vs.Names[0].Name] = c
			case gen.Tok == token.CONST:
				s, _ := strconv.Unquote(vs.Values[0].(*ast.BasicLit).Value)
				p.dates[vs.Names[0].Name] = s
			case gen.Tok == token.VAR && vs.Names[0].Name == "infos":
				for _, el := range vs.Values[0].(*ast.CompositeLit).Elts {
					kv := el.(*ast.KeyValueExpr)
					row := ctRow{numeric: ctInt(t, kv.Key)}
					for _, f := range kv.Value.(*ast.CompositeLit).Elts {
						fkv := f.(*ast.KeyValueExpr)
						switch fkv.Key.(*ast.Ident).Name {
						case "code":
							row.code, _ = strconv.Unquote(fkv.Value.(*ast.BasicLit).Value)
						case "name":
							row.name, _ = strconv.Unquote(fkv.Value.(*ast.BasicLit).Value)
						case "minor":
							row.minor, row.hasMinor = ctInt(t, fkv.Value), true
						case "fund":
							row.fund = fkv.Value.(*ast.Ident).Name == "true"
						case "withdrawn":
							row.withdrawn = fkv.Value.(*ast.Ident).Name == "true"
						}
					}
					p.infos = append(p.infos, row)
				}
			case gen.Tok == token.VAR && vs.Names[0].Name == "byAlpha":
				for _, el := range vs.Values[0].(*ast.CompositeLit).Elts {
					kv := el.(*ast.KeyValueExpr)
					k := ctInt(t, kv.Key)
					p.byAlpha[k] = ctInt(t, kv.Value)
					p.alphaKeys = append(p.alphaKeys, k)
				}
			}
		}
	}
	return p
}

func ctTypeName(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// ctInt reads an integer literal, with a leading minus when there is one.
func ctInt(t *testing.T, e ast.Expr) int {
	t.Helper()
	sign := 1
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.SUB {
		sign, e = -1, u.X
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		t.Fatalf("not an integer literal: %T", e)
	}
	n, err := strconv.ParseInt(lit.Value, 0, 32)
	if err != nil {
		t.Fatal(err)
	}
	return sign * int(n)
}

func TestGenerate_CommittedFileIsUpToDate(t *testing.T) {
	t.Parallel()
	committed := ctRead(t, ctTable)

	got := ctCommitted(t, committed)

	if bytes.Equal(got, committed) {
		return
	}
	gl, wl := strings.Split(string(got), "\n"), strings.Split(string(committed), "\n")
	for i := 0; i < max(len(gl), len(wl)); i++ {
		g, w := "<end of file>", "<end of file>"
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			t.Fatalf("currency/table.go is stale: line %d is\n  %s\nbut the generator writes\n  %s\nRegenerate it with:\n  %s", i+1, w, g, ctRegen)
		}
	}
	t.Fatalf("currency/table.go differs from the generator's output; regenerate it with:\n  %s", ctRegen)
}

func TestGenerate_CommittedListsCounts(t *testing.T) {
	t.Parallel()
	p := ctParse(t, ctCommitted(t, nil))

	var withdrawn, funds, noMinor int
	for _, c := range p.constants {
		if c.withdrawn {
			withdrawn++
		}
	}
	for _, r := range p.infos {
		if r.fund {
			funds++
		}
		if r.minor == -1 && !r.withdrawn {
			noMinor++
		}
	}

	for _, tt := range []struct {
		name      string
		got, want int
	}{
		{"constants", len(p.constants), 257},
		{"constants without // withdrawn", len(p.constants) - withdrawn, 178},
		{"constants with // withdrawn", withdrawn, 79},
		{"infos", len(p.infos), 257},
		{"fund: true", funds, 10},
		{"list-one entries with minor: -1", noMinor, 13},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
}

func TestGenerate_Shape(t *testing.T) {
	t.Parallel()
	out := ctCommitted(t, nil)
	p := ctParse(t, out)

	wantHeader := "// Code generated by tools/cmd/currencytable from ISO 4217 list one (published 2026-09-17) and list three (published 2026-01-01). DO NOT EDIT."
	if p.header != wantHeader {
		t.Errorf("header = %q, want %q", p.header, wantHeader)
	}
	if p.dates["listOnePublished"] != "2026-09-17" || p.dates["listThreePublished"] != "2026-01-01" {
		t.Errorf("dates = %v", p.dates)
	}
	if !slices.IsSortedFunc(p.infos, func(a, b ctRow) int { return a.numeric - b.numeric }) {
		t.Error("infos are not sorted by numeric code")
	}
	if !slices.IsSorted(p.alphaKeys) {
		t.Error("byAlpha is not sorted by index")
	}
	if len(p.byAlpha) != len(p.infos) {
		t.Errorf("byAlpha has %d entries, infos %d", len(p.byAlpha), len(p.infos))
	}
	// The two arrays and the constants must say the same thing.
	for _, r := range p.infos {
		if got := p.byAlpha[ctPack(r.code)]; got != r.numeric {
			t.Errorf("byAlpha[%s] = %d, want %d", r.code, got, r.numeric)
		}
		c, ok := p.constants[r.code]
		if !ok || c.numeric != r.numeric {
			t.Errorf("constant %s = %+v, want numeric %d", r.code, c, r.numeric)
		}
		if c.withdrawn != r.withdrawn {
			t.Errorf("%s: constant says withdrawn=%v, infos says %v", r.code, c.withdrawn, r.withdrawn)
		}
	}
	// Numeric codes are written as decimal: Go reads 048 as octal.
	if bytes.Contains(out, []byte("\n\t048:")) || bytes.Contains(out, []byte("= 048")) {
		t.Error("a numeric code is written with a leading zero")
	}
	if !bytes.Equal(out, ctCommitted(t, nil)) {
		t.Error("two generations of the same lists differ")
	}
}

func ctPack(code string) int {
	return int(code[0]-'A')*676 + int(code[1]-'A')*26 + int(code[2]-'A')
}

func TestGenerate_Rules(t *testing.T) {
	t.Parallel()
	type want struct {
		code      string
		numeric   int
		name      string
		minor     int
		fund      bool
		withdrawn bool
	}
	tests := []struct {
		name       string
		one        string
		three      string
		want       []want
		wantAbsent []string
	}{
		{
			name: "an entry with no Ccy is skipped, and so is the country it names",
			one:  "one-basic.xml", three: "three-basic.xml",
			want:       []want{{code: "DOP", numeric: 214, name: "Dominican Peso", minor: 2}},
			wantAbsent: []string{"No universal currency"},
		},
		{
			name: "one code in two countries gives one constant",
			one:  "one-basic.xml", three: "three-basic.xml",
			want: []want{{code: "XCD", numeric: 951, name: "East Caribbean Dollar", minor: 2}},
		},
		{
			name: "a trailing space in a name is trimmed",
			one:  "one-basic.xml", three: "three-basic.xml",
			want: []want{{code: "KMF", numeric: 174, name: "Comorian Franc", minor: 0}},
		},
		{
			name: "N.A. minor units become -1",
			one:  "one-basic.xml", three: "three-basic.xml",
			want: []want{{code: "XAU", numeric: 959, name: "Gold", minor: -1}},
		},
		{
			name: "IsFund true becomes fund",
			one:  "one-basic.xml", three: "three-basic.xml",
			want: []want{{code: "CLF", numeric: 990, name: "Unidad de Fomento", minor: 4, fund: true}},
		},
		{
			name: "a current code in list three is skipped",
			one:  "one-basic.xml", three: "three-basic.xml",
			want: []want{{code: "EUR", numeric: 978, name: "Euro", minor: 2}},
		},
		{
			name: "an entry with no CcyNbr is skipped",
			one:  "one-basic.xml", three: "three-basic.xml",
			want:       []want{{code: "BGN", numeric: 975, name: "Bulgarian Lev", minor: -1, withdrawn: true}},
			wantAbsent: []string{"XFO", "Gold-Franc"},
		},
		{
			name: "a numeric code used in list one is skipped, and the withdrawn code with it",
			one:  "one-basic.xml", three: "three-basic.xml",
			want:       []want{{code: "XCG", numeric: 532, name: "Caribbean Guilder", minor: 2}},
			wantAbsent: []string{"ANG", "Netherlands Antillean Guilder"},
		},
		{
			name: "two codes on one free numeric code keep the later date",
			one:  "one-basic.xml", three: "three-basic.xml",
			want:       []want{{code: "CSD", numeric: 891, name: "Serbian Dinar", minor: -1, withdrawn: true}},
			wantAbsent: []string{"YUM", "New Dinar"},
		},
		{
			name: "a repeated code gives one constant, named by its latest entry, with the no-break space a space",
			one:  "one-basic.xml", three: "three-basic.xml",
			want:       []want{{code: "ZWD", numeric: 716, name: "Zimbabwe Dollar", minor: -1, withdrawn: true}},
			wantAbsent: []string{"Zimbabwe Dollar (old)", " "},
		},
		{
			name: "1978 to 1981 is 1981-12, not 1978",
			one:  "one-empty.xml", three: "three-date-1978-to-1981.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name: "1989 to 1990 is 1990-12, after 1990-03",
			one:  "one-empty.xml", three: "three-date-1989-to-1990.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name: "1989-1990 is read as two years, not as 1989-19",
			one:  "one-empty.xml", three: "three-date-1989-1990.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name: "1990-07 to 1990-09 is 1990-09, after 1990-08",
			one:  "one-empty.xml", three: "three-date-1990-07-to-09.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name: "a tie keeps the smallest code, whatever the order",
			one:  "one-empty.xml", three: "three-date-tie.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ctGenerate(t, ctFixture(t, tt.one), ctFixture(t, tt.three), nil)
			if err != nil {
				t.Fatal(err)
			}
			p := ctParse(t, out)
			for _, w := range tt.want {
				c, ok := p.constants[w.code]
				if !ok {
					t.Errorf("no constant %s", w.code)
					continue
				}
				if c.numeric != w.numeric || c.withdrawn != w.withdrawn {
					t.Errorf("constant %s = %+v, want numeric %d withdrawn %v", w.code, c, w.numeric, w.withdrawn)
				}
				var rows []ctRow
				for _, r := range p.infos {
					if r.code == w.code {
						rows = append(rows, r)
					}
				}
				if len(rows) != 1 {
					t.Errorf("%s has %d infos entries, want 1", w.code, len(rows))
					continue
				}
				got := rows[0]
				if got.numeric != w.numeric || got.name != w.name || got.minor != w.minor || got.fund != w.fund || got.withdrawn != w.withdrawn {
					t.Errorf("infos for %s = %+v, want %+v", w.code, got, w)
				}
			}
			for _, absent := range tt.wantAbsent {
				if bytes.Contains(out, []byte(absent)) {
					t.Errorf("output holds %q, want it absent", absent)
				}
			}
		})
	}
}

// ctEntry is one entry of an inline list; it is a way to write the refusals' tiny lists.
type ctEntry struct{ name, code, number, minor, date string }

func ctXML(table, entry, published string, entries ...ctEntry) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString("<ISO_4217")
	if published != "" {
		fmt.Fprintf(&b, ` Pblshd=%q`, published)
	}
	fmt.Fprintf(&b, ">\n<%s>\n", table)
	for _, e := range entries {
		fmt.Fprintf(&b, "<%s><CtryNm>X</CtryNm><CcyNm>%s</CcyNm>", entry, e.name)
		for _, f := range []struct{ tag, v string }{{"Ccy", e.code}, {"CcyNbr", e.number}, {"CcyMnrUnts", e.minor}, {"WthdrwlDt", e.date}} {
			if f.v != "" {
				fmt.Fprintf(&b, "<%s>%s</%s>", f.tag, f.v, f.tag)
			}
		}
		fmt.Fprintf(&b, "</%s>\n", entry)
	}
	fmt.Fprintf(&b, "</%s>\n</ISO_4217>\n", table)
	return b.String()
}

func ctOne(published string, entries ...ctEntry) string {
	return ctXML("CcyTbl", "CcyNtry", published, entries...)
}

func ctThree(published string, entries ...ctEntry) string {
	return ctXML("HstrcCcyTbl", "HstrcCcyNtry", published, entries...)
}

const ctDate = "2026-01-01"

func TestGenerate_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		one   string
		three string
		want  string // what the error must name
	}{
		{"code with a digit", ctOne("2026-09-17", ctEntry{"A", "US1", "840", "2", ""}), ctThree(ctDate), "US1"},
		{"lowercase code", ctOne("2026-09-17", ctEntry{"A", "usd", "840", "2", ""}), ctThree(ctDate), "usd"},
		{"two-digit numeric code", ctOne("2026-09-17", ctEntry{"A", "USD", "84", "2", ""}), ctThree(ctDate), "84"},
		{"four-digit numeric code", ctOne("2026-09-17", ctEntry{"A", "USD", "8400", "2", ""}), ctThree(ctDate), "8400"},
		{"non-numeric numeric code", ctOne("2026-09-17", ctEntry{"A", "USD", "84A", "2", ""}), ctThree(ctDate), "84A"},
		{"minor units in words", ctOne("2026-09-17", ctEntry{"A", "USD", "840", "two", ""}), ctThree(ctDate), "two"},
		{
			"two list-one codes with one numeric code",
			ctOne("2026-09-17", ctEntry{"A", "USD", "840", "2", ""}, ctEntry{"B", "XYZ", "840", "2", ""}), ctThree(ctDate), "840",
		},
		{
			"one list-one code with two numeric codes",
			ctOne("2026-09-17", ctEntry{"A", "USD", "840", "2", ""}, ctEntry{"A", "USD", "841", "2", ""}), ctThree(ctDate), "USD",
		},
		{
			"one list-one code with two minor units",
			ctOne("2026-09-17", ctEntry{"A", "USD", "840", "2", ""}, ctEntry{"A", "USD", "840", "3", ""}), ctThree(ctDate), "USD",
		},
		{
			"a withdrawn code that would keep two numeric codes",
			ctOne("2026-09-17"),
			ctThree(ctDate, ctEntry{"A", "QQA", "900", "", "2001-01"}, ctEntry{"A", "QQA", "901", "", "2002-01"}), "QQA",
		},
		{
			"a withdrawal date that holds no year",
			ctOne("2026-09-17"),
			ctThree(ctDate, ctEntry{"A", "QQA", "900", "", "soon"}, ctEntry{"B", "QQB", "900", "", "2002-01"}), "QQA",
		},
		{"a list one with no Pblshd", ctOne("", ctEntry{"A", "USD", "840", "2", ""}), ctThree(ctDate), "list one"},
		{"a list three with no Pblshd", ctOne("2026-09-17", ctEntry{"A", "USD", "840", "2", ""}), ctThree(""), "list three"},
		{"a list that is not XML", "not xml", ctThree(ctDate), "list one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ctGenerate(t, tt.one, tt.three, nil)
			if err == nil {
				t.Fatalf("got no error, output:\n%s", out)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not name %q", err, tt.want)
			}
			if out != nil {
				t.Errorf("a refusal returned %d bytes", len(out))
			}
		})
	}
}

func TestGenerate_PreviousGuard(t *testing.T) {
	t.Parallel()
	usd := ctEntry{"A", "USD", "840", "2", ""}
	dop := ctEntry{"A", "DOP", "214", "2", ""}
	xcg := ctEntry{"A", "XCG", "532", "2", ""}
	angWithdrawn := ctEntry{"A", "ANG", "532", "", "2025-03"}
	dopWithdrawn := ctEntry{"A", "DOP", "214", "", "2026-02"}
	xyz := ctEntry{"A", "XYZ", "214", "2", ""}

	tests := []struct {
		name          string
		prevOne       string
		prevThree     string
		one           string
		three         string
		allow         []string
		wantNames     string // empty: accepted
		wantConstants []string
		wantAbsent    []string
	}{
		{
			name:    "a numeric code missing from the new lists is refused",
			prevOne: ctOne("2026-09-17", usd, dop), prevThree: ctThree(ctDate),
			one: ctOne("2026-12-17", usd), three: ctThree(ctDate),
			wantNames: "DOP",
		},
		{
			name:    "with that code allowed, it is accepted",
			prevOne: ctOne("2026-09-17", usd, dop), prevThree: ctThree(ctDate),
			one: ctOne("2026-12-17", usd), three: ctThree(ctDate),
			allow:         []string{"DOP"},
			wantConstants: []string{"USD"}, wantAbsent: []string{"DOP"},
		},
		{
			name:    "an allow for another code does not help",
			prevOne: ctOne("2026-09-17", usd, dop), prevThree: ctThree(ctDate),
			one: ctOne("2026-12-17", usd), three: ctThree(ctDate),
			allow:     []string{"USD"},
			wantNames: "DOP",
		},
		{
			name:    "a numeric code that moves to another code is refused",
			prevOne: ctOne("2026-09-17", usd), prevThree: ctThree(ctDate, angWithdrawn),
			one: ctOne("2026-12-17", usd, xcg), three: ctThree(ctDate, angWithdrawn),
			wantNames: "ANG",
		},
		{
			name:    "the move is accepted with the old code allowed",
			prevOne: ctOne("2026-09-17", usd), prevThree: ctThree(ctDate, angWithdrawn),
			one: ctOne("2026-12-17", usd, xcg), three: ctThree(ctDate, angWithdrawn),
			allow:         []string{"ANG"},
			wantConstants: []string{"USD", "XCG"}, wantAbsent: []string{"ANG"},
		},
		{
			name:    "a numeric code that changes its alphabetic code is refused",
			prevOne: ctOne("2026-09-17", dop), prevThree: ctThree(ctDate),
			one: ctOne("2026-12-17", xyz), three: ctThree(ctDate),
			wantNames: "DOP",
		},
		{
			name:    "a code moving from list one to list three keeps its number and constant with no allow",
			prevOne: ctOne("2026-09-17", usd, dop), prevThree: ctThree(ctDate),
			one: ctOne("2026-12-17", usd), three: ctThree(ctDate, dopWithdrawn),
			wantConstants: []string{"USD", "DOP"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			previous, err := ctGenerate(t, tt.prevOne, tt.prevThree, nil)
			if err != nil {
				t.Fatalf("previous: %v", err)
			}

			out, err := ctGenerate(t, tt.one, tt.three, previous, tt.allow...)

			if tt.wantNames != "" {
				if err == nil {
					t.Fatalf("got no error, output:\n%s", out)
				}
				if !strings.Contains(err.Error(), tt.wantNames) {
					t.Errorf("error %q does not name %q", err, tt.wantNames)
				}
				if out != nil {
					t.Errorf("a refusal returned %d bytes", len(out))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			p := ctParse(t, out)
			for _, code := range tt.wantConstants {
				if _, ok := p.constants[code]; !ok {
					t.Errorf("constant %s is missing", code)
				}
			}
			for _, code := range tt.wantAbsent {
				if _, ok := p.constants[code]; ok {
					t.Errorf("constant %s is still there", code)
				}
			}
		})
	}

	t.Run("the same lists as previous give identical output", func(t *testing.T) {
		t.Parallel()
		one, three := ctOne("2026-09-17", usd, dop), ctThree(ctDate, angWithdrawn)
		first, err := ctGenerate(t, one, three, nil)
		if err != nil {
			t.Fatal(err)
		}
		second, err := ctGenerate(t, one, three, first)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, second) {
			t.Errorf("output changed:\n%s\n---\n%s", first, second)
		}
	})

	t.Run("a previous file that is not a table is refused", func(t *testing.T) {
		t.Parallel()
		out, err := ctGenerate(t, ctOne("2026-09-17", usd), ctThree(ctDate), []byte("package currency\n"))
		if err == nil {
			t.Fatalf("got no error, output:\n%s", out)
		}
	})
}
