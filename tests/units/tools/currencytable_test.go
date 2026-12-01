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
		giveOne    string
		giveThree  string
		want       []want
		wantAbsent []string
	}{
		{
			name:    "an entry with no Ccy is skipped, and so is the country it names",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want:       []want{{code: "DOP", numeric: 214, name: "Dominican Peso", minor: 2}},
			wantAbsent: []string{"No universal currency"},
		},
		{
			name:    "one code in two countries gives one constant",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want: []want{{code: "XCD", numeric: 951, name: "East Caribbean Dollar", minor: 2}},
		},
		{
			name:    "a trailing space in a name is trimmed",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want: []want{{code: "KMF", numeric: 174, name: "Comorian Franc", minor: 0}},
		},
		{
			name:    "N.A. minor units become -1",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want: []want{{code: "XAU", numeric: 959, name: "Gold", minor: -1}},
		},
		{
			name:    "IsFund true becomes fund",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want: []want{{code: "CLF", numeric: 990, name: "Unidad de Fomento", minor: 4, fund: true}},
		},
		{
			name:    "a current code in list three is skipped",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want: []want{{code: "EUR", numeric: 978, name: "Euro", minor: 2}},
		},
		{
			name:    "an entry with no CcyNbr is skipped",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want:       []want{{code: "BGN", numeric: 975, name: "Bulgarian Lev", minor: -1, withdrawn: true}},
			wantAbsent: []string{"XFO", "Gold-Franc"},
		},
		{
			name:    "a numeric code used in list one is skipped, and the withdrawn code with it",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want:       []want{{code: "XCG", numeric: 532, name: "Caribbean Guilder", minor: 2}},
			wantAbsent: []string{"ANG", "Netherlands Antillean Guilder"},
		},
		{
			name:    "two codes on one free numeric code keep the later date",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want:       []want{{code: "CSD", numeric: 891, name: "Serbian Dinar", minor: -1, withdrawn: true}},
			wantAbsent: []string{"YUM", "New Dinar"},
		},
		{
			name:    "a repeated code gives one constant, named by its latest entry, with the no-break space a space",
			giveOne: "one-basic.xml", giveThree: "three-basic.xml",
			want:       []want{{code: "ZWD", numeric: 716, name: "Zimbabwe Dollar", minor: -1, withdrawn: true}},
			wantAbsent: []string{"Zimbabwe Dollar (old)", "\u00a0"},
		},
		{
			name:    "1978 to 1981 is 1981-12, not 1978",
			giveOne: "one-empty.xml", giveThree: "three-date-1978-to-1981.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name:    "1989 to 1990 is 1990-12, after 1990-03",
			giveOne: "one-empty.xml", giveThree: "three-date-1989-to-1990.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name:    "1989-1990 is read as two years, not as 1989-19",
			giveOne: "one-empty.xml", giveThree: "three-date-1989-1990.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name:    "1990-07 to 1990-09 is 1990-09, after 1990-08",
			giveOne: "one-empty.xml", giveThree: "three-date-1990-07-to-09.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
		{
			name:    "a tie keeps the smallest code, whatever the order",
			giveOne: "one-empty.xml", giveThree: "three-date-tie.xml",
			want: []want{{code: "QQA", numeric: 900, name: "Test A", minor: -1, withdrawn: true}}, wantAbsent: []string{"QQB"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ctGenerate(t, ctFixture(t, tt.giveOne), ctFixture(t, tt.giveThree), nil)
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
		name      string
		giveOne   string
		giveThree string
		want      string // what the error must name
	}{
		{"code with a digit", ctOne("2026-09-17", ctEntry{name: "A", code: "US1", number: "840", minor: "2"}), ctThree(ctDate), "US1"},
		{"lowercase code", ctOne("2026-09-17", ctEntry{name: "A", code: "usd", number: "840", minor: "2"}), ctThree(ctDate), "usd"},
		{"two-digit numeric code", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "84", minor: "2"}), ctThree(ctDate), "84"},
		{"four-digit numeric code", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "8400", minor: "2"}), ctThree(ctDate), "8400"},
		{"non-numeric numeric code", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "84A", minor: "2"}), ctThree(ctDate), "84A"},
		{"minor units in words", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "two"}), ctThree(ctDate), "two"},
		{"minor units of three digits", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "123"}), ctThree(ctDate), "123"},
		{"numeric code 000, the zero value", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "000", minor: "2"}), ctThree(ctDate), "000"},
		{"a newline in a current name", ctOne("2026-09-17", ctEntry{name: "Dollar&#10;func x() {}", code: "USD", number: "840", minor: "2"}), ctThree(ctDate), "USD"},
		{"a tab in a current name", ctOne("2026-09-17", ctEntry{name: "Dol&#9;lar", code: "USD", number: "840", minor: "2"}), ctThree(ctDate), "USD"},
		{"a newline in a withdrawn name", ctOne("2026-09-17"), ctThree(ctDate, ctEntry{name: "Old&#10;func x() {}", code: "QQA", number: "900", date: "2001-01"}), "QQA"},
		{"a newline in the name of a skipped withdrawn entry", ctOne("2026-09-17", ctEntry{name: "Dollar", code: "USD", number: "840", minor: "2"}), ctThree(ctDate, ctEntry{name: "Old&#10;x", code: "USD", number: "840", date: "2001-01"}), "USD"},
		{
			"two list-one codes with one numeric code",
			ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}, ctEntry{name: "B", code: "XYZ", number: "840", minor: "2"}), ctThree(ctDate), "840",
		},
		{
			"one list-one code with two numeric codes",
			ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}, ctEntry{name: "A", code: "USD", number: "841", minor: "2"}), ctThree(ctDate), "USD",
		},
		{
			"one list-one code with two minor units",
			ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}, ctEntry{name: "A", code: "USD", number: "840", minor: "3"}), ctThree(ctDate), "USD",
		},
		{
			"a withdrawn code that would keep two numeric codes",
			ctOne("2026-09-17"),
			ctThree(ctDate, ctEntry{name: "A", code: "QQA", number: "900", date: "2001-01"}, ctEntry{name: "A", code: "QQA", number: "901", date: "2002-01"}), "QQA",
		},
		{
			"a withdrawal date that holds no year",
			ctOne("2026-09-17"),
			ctThree(ctDate, ctEntry{name: "A", code: "QQA", number: "900", date: "soon"}, ctEntry{name: "B", code: "QQB", number: "900", date: "2002-01"}), "QQA",
		},
		{"a list one with no Pblshd", ctOne("", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}), ctThree(ctDate), "list one"},
		{"a list three with no Pblshd", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}), ctThree(""), "list three"},
		{"a list that is not XML", "not xml", ctThree(ctDate), "list one"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out, err := ctGenerate(t, tt.giveOne, tt.giveThree, nil)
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
	usd := ctEntry{name: "A", code: "USD", number: "840", minor: "2"}
	dop := ctEntry{name: "A", code: "DOP", number: "214", minor: "2"}
	xcg := ctEntry{name: "A", code: "XCG", number: "532", minor: "2"}
	angWithdrawn := ctEntry{name: "A", code: "ANG", number: "532", date: "2025-03"}
	dopWithdrawn := ctEntry{name: "A", code: "DOP", number: "214", date: "2026-02"}
	xyz := ctEntry{name: "A", code: "XYZ", number: "214", minor: "2"}

	tests := []struct {
		name          string
		givePrevOne   string
		givePrevThree string
		giveOne       string
		giveThree     string
		giveAllow     []string
		wantNames     string // empty: accepted
		wantConstants []string
		wantAbsent    []string
	}{
		{
			name:        "a numeric code missing from the new lists is refused",
			givePrevOne: ctOne("2026-09-17", usd, dop), givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17", usd), giveThree: ctThree(ctDate),
			wantNames: "DOP",
		},
		{
			name:        "with that code allowed, it is accepted",
			givePrevOne: ctOne("2026-09-17", usd, dop), givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17", usd), giveThree: ctThree(ctDate),
			giveAllow:     []string{"DOP"},
			wantConstants: []string{"USD"}, wantAbsent: []string{"DOP"},
		},
		{
			name:        "an allow for another code does not help",
			givePrevOne: ctOne("2026-09-17", usd, dop), givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17", usd), giveThree: ctThree(ctDate),
			giveAllow: []string{"USD"},
			wantNames: "DOP",
		},
		{
			name:        "a numeric code that moves to another code is refused",
			givePrevOne: ctOne("2026-09-17", usd), givePrevThree: ctThree(ctDate, angWithdrawn),
			giveOne: ctOne("2026-12-17", usd, xcg), giveThree: ctThree(ctDate, angWithdrawn),
			wantNames: "ANG",
		},
		{
			name:        "the move is accepted with the old code allowed",
			givePrevOne: ctOne("2026-09-17", usd), givePrevThree: ctThree(ctDate, angWithdrawn),
			giveOne: ctOne("2026-12-17", usd, xcg), giveThree: ctThree(ctDate, angWithdrawn),
			giveAllow:     []string{"ANG"},
			wantConstants: []string{"USD", "XCG"}, wantAbsent: []string{"ANG"},
		},
		{
			name:        "a numeric code that changes its alphabetic code is refused",
			givePrevOne: ctOne("2026-09-17", dop), givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17", xyz), giveThree: ctThree(ctDate),
			wantNames: "DOP",
		},
		{
			name:          "a numeric code left free while its constant stays is refused",
			givePrevOne:   ctOne("2026-09-17", dop),
			givePrevThree: ctThree(ctDate),
			giveOne:       ctOne("2026-12-17", ctEntry{name: "A", code: "DOP", number: "215", minor: "2"}),
			giveThree:     ctThree(ctDate),
			wantNames:     "DOP",
		},
		{
			name:          "that is accepted with the code allowed",
			givePrevOne:   ctOne("2026-09-17", dop),
			givePrevThree: ctThree(ctDate),
			giveOne:       ctOne("2026-12-17", ctEntry{name: "A", code: "DOP", number: "215", minor: "2"}),
			giveThree:     ctThree(ctDate),
			giveAllow:     []string{"DOP"},
			wantConstants: []string{"DOP"},
		},
		{
			name:          "two codes that swap numeric codes are refused, constants and all",
			givePrevOne:   ctOne("2026-09-17", dop, usd),
			givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17",
				ctEntry{name: "A", code: "DOP", number: "840", minor: "2"},
				ctEntry{name: "A", code: "USD", number: "214", minor: "2"}),
			giveThree: ctThree(ctDate),
			wantNames: "DOP",
		},
		{
			name:          "a numeric code taken by another code is refused, naming the old holder",
			givePrevOne:   ctOne("2026-09-17", dop, usd),
			givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17",
				ctEntry{name: "A", code: "DOP", number: "840", minor: "2"},
				ctEntry{name: "A", code: "USD", number: "215", minor: "2"}),
			giveThree: ctThree(ctDate),
			wantNames: "USD",
		},
		{
			name:        "a code moving from list one to list three keeps its number and constant with no allow",
			givePrevOne: ctOne("2026-09-17", usd, dop), givePrevThree: ctThree(ctDate),
			giveOne: ctOne("2026-12-17", usd), giveThree: ctThree(ctDate, dopWithdrawn),
			wantConstants: []string{"USD", "DOP"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			previous, err := ctGenerate(t, tt.givePrevOne, tt.givePrevThree, nil)
			if err != nil {
				t.Fatalf("previous: %v", err)
			}

			out, err := ctGenerate(t, tt.giveOne, tt.giveThree, previous, tt.giveAllow...)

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

// ctWrite saves content in a new temporary directory and returns the path.
func ctWrite(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func ctCommand(t *testing.T, args ...string) (stdout string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = currencytable.Command(args, &out, &errOut)
	return out.String(), err
}

func TestCurrencytableCommand_AllowIsSplitAndTrimmed(t *testing.T) {
	t.Parallel()
	usd := ctEntry{name: "A", code: "USD", number: "840", minor: "2"}
	dop := ctEntry{name: "A", code: "DOP", number: "214", minor: "2"}
	xcg := ctEntry{name: "A", code: "XCG", number: "532", minor: "2"}
	previous, err := ctGenerate(t, ctOne("2026-09-17", usd, dop, xcg), ctThree(ctDate), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	one := write("one.xml", ctOne("2026-12-17", usd))
	three := write("three.xml", ctThree(ctDate))
	prev := write("table.go", string(previous))

	tests := []struct {
		name      string
		giveAllow string
		wantNames []string // empty: accepted
	}{
		{"both codes, with spaces around them", " DOP , XCG ", nil},
		{"both codes, plain", "DOP,XCG", nil},
		{"a trailing comma and an empty item", "DOP,,XCG,", nil},
		{"one of the two is not enough", " DOP ", []string{"XCG"}},
		{"nothing allowed", "", []string{"DOP", "XCG"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := filepath.Join(dir, strings.ReplaceAll(tt.name, " ", "_")+".go")

			stdout, err := ctCommand(t, "-one", one, "-three", three, "-previous", prev, "-allow", tt.giveAllow, "-out", out)

			if stdout != "" {
				t.Errorf("stdout = %q, want nothing when -out is given", stdout)
			}
			if len(tt.wantNames) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				if got := ctParse(t, ctRead(t, out)); len(got.constants) != 1 {
					t.Errorf("constants = %v, want only USD", got.constants)
				}
				return
			}
			if err == nil {
				t.Fatal("got no error")
			}
			for _, code := range tt.wantNames {
				if !strings.Contains(err.Error(), code) {
					t.Errorf("error %q does not name %s", err, code)
				}
			}
			if _, statErr := os.Stat(out); statErr == nil {
				t.Error("a refusal wrote -out")
			}
		})
	}
}

func TestCurrencytableCommand_MissingPreviousIsTheFirstGeneration(t *testing.T) {
	t.Parallel()
	one := ctWrite(t, "one.xml", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}))
	three := ctWrite(t, "three.xml", ctThree(ctDate))
	absent := filepath.Join(t.TempDir(), "nowhere", "table.go")

	stdout, err := ctCommand(t, "-one", one, "-three", three, "-previous", absent)

	if err != nil {
		t.Fatal(err)
	}
	if got := ctParse(t, []byte(stdout)); got.constants["USD"].numeric != 840 {
		t.Errorf("stdout is not the table: constants = %v", got.constants)
	}
}

func TestCurrencytableCommand_RefusalLeavesOutUntouched(t *testing.T) {
	t.Parallel()
	one := ctWrite(t, "one.xml", ctOne("2026-09-17", ctEntry{name: "A", code: "US1", number: "840", minor: "2"}))
	three := ctWrite(t, "three.xml", ctThree(ctDate))
	out := ctWrite(t, "table.go", "old content")

	stdout, err := ctCommand(t, "-one", one, "-three", three, "-out", out)

	if err == nil || !strings.Contains(err.Error(), "US1") {
		t.Fatalf("got %v, want an error naming US1", err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing", stdout)
	}
	if got := string(ctRead(t, out)); got != "old content" {
		t.Errorf("-out was rewritten: %q", got)
	}
}

func TestCurrencytableCommand_Flags(t *testing.T) {
	t.Parallel()
	one := ctWrite(t, "one.xml", ctOne("2026-09-17", ctEntry{name: "A", code: "USD", number: "840", minor: "2"}))
	tests := []struct {
		name     string
		giveArgs []string
	}{
		{"no flags", nil},
		{"no list three", []string{"-one", one}},
		{"a list that is not there", []string{"-one", one, "-three", filepath.Join(t.TempDir(), "nope.xml")}},
		{"an unknown flag", []string{"-one", one, "-three", one, "-nope"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, err := ctCommand(t, tt.giveArgs...)
			if err == nil {
				t.Error("got no error")
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}
		})
	}
}
