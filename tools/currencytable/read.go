// Package currencytable generates currency/table.go from the two ISO 4217 lists SIX Group
// publishes: list one (the currencies in use) and list three (the withdrawn ones). The rules that
// decide which codes the table holds are in table.go; this file reads the inputs.
package currencytable

import (
	"encoding/xml"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"strconv"
	"strings"
)

// entry is one list entry as written, before any rule is applied.
type entry struct {
	name, code, number, minor, withdrawn string
	fund                                 bool
}

// list is a whole file: its publication date and its entries in file order.
type list struct {
	published string
	entries   []entry
}

type document struct {
	XMLName   xml.Name   `xml:"ISO_4217"`
	Published string     `xml:"Pblshd,attr"`
	Current   []xmlEntry `xml:"CcyTbl>CcyNtry"`
	Historic  []xmlEntry `xml:"HstrcCcyTbl>HstrcCcyNtry"`
}

type xmlEntry struct {
	Name struct {
		Text   string `xml:",chardata"`
		IsFund string `xml:"IsFund,attr"`
	} `xml:"CcyNm"`
	Code      string `xml:"Ccy"`
	Number    string `xml:"CcyNbr"`
	Minor     string `xml:"CcyMnrUnts"`
	Withdrawn string `xml:"WthdrwlDt"`
}

// readList reads a list; which says "list one" or "list three" in an error.
func readList(r io.Reader, which string) (list, error) {
	var doc document
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return list{}, fmt.Errorf("%s: %w", which, err)
	}
	if doc.Published == "" {
		return list{}, fmt.Errorf("%s: no Pblshd attribute, so its publication date is unknown", which)
	}
	raw := doc.Current
	if which == listThree {
		raw = doc.Historic
	}
	l := list{published: doc.Published}
	for _, e := range raw {
		l.entries = append(l.entries, entry{
			name:      cleanName(e.Name.Text),
			code:      e.Code,
			number:    e.Number,
			minor:     e.Minor,
			withdrawn: e.Withdrawn,
			// Only list one's own value counts: list three spells it "WAHR" twice and its funds are
			// never read.
			fund: e.Name.IsFund == "true",
		})
	}
	return l, nil
}

const (
	listOne   = "list one"
	listThree = "list three"
)

// cleanName turns a no-break space into a space and trims the ends. Nothing else is touched, so
// the names stay as ISO wrote them.
func cleanName(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\u00a0", " "))
}

// previousTable is what a generated file said: which code held each numeric code. It comes from the
// constants, which every layout of the table declares, one per row, so one reader serves the flat
// layout of round 1 and the compact one alike.
type previousTable struct {
	codes map[int]string // numeric code -> alphabetic code
}

// readPrevious reads the table.go being replaced, with go/parser: the constants of type Currency.
func readPrevious(src []byte) (previousTable, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "table.go", src, 0)
	if err != nil {
		return previousTable{}, fmt.Errorf("previous table: %w", err)
	}
	prev := previousTable{codes: map[int]string{}}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 || !isIdent(vs.Type, "Currency") {
				continue
			}
			name := vs.Names[0].Name
			n, err := intLiteral(vs.Values[0])
			if err != nil {
				return previousTable{}, fmt.Errorf("previous table: constant %s: %w", name, err)
			}
			if other, ok := prev.codes[n]; ok {
				return previousTable{}, fmt.Errorf("previous table: constants %s and %s share numeric code %d", other, name, n)
			}
			prev.codes[n] = name
		}
	}
	if len(prev.codes) == 0 {
		return previousTable{}, fmt.Errorf("previous table: no Currency constants, so it is not a generated table")
	}
	return prev, nil
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func intLiteral(e ast.Expr) (int, error) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, fmt.Errorf("not an integer literal")
	}
	n, err := strconv.ParseInt(lit.Value, 0, 32)
	return int(n), err
}
