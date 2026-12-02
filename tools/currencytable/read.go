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

// previousTable is what a generated file said: which code held each numeric code and which
// constants it declared.
type previousTable struct {
	codes     map[int]string // numeric code -> alphabetic code, from infos
	constants map[string]int // constant name -> numeric code
}

// readPrevious reads the table.go being replaced, with go/parser: the keys and the code field of
// `infos`, and the constants of type Currency.
func readPrevious(src []byte) (previousTable, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "table.go", src, 0)
	if err != nil {
		return previousTable{}, fmt.Errorf("previous table: %w", err)
	}
	prev := previousTable{codes: map[int]string{}, constants: map[string]int{}}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || len(vs.Values) != 1 {
				continue
			}
			switch {
			case gen.Tok == token.CONST && isIdent(vs.Type, "Currency"):
				n, err := intLiteral(vs.Values[0])
				if err != nil {
					return previousTable{}, fmt.Errorf("previous table: constant %s: %w", vs.Names[0].Name, err)
				}
				prev.constants[vs.Names[0].Name] = n
			case gen.Tok == token.VAR && vs.Names[0].Name == "infos":
				if err := readPreviousInfos(prev.codes, vs.Values[0]); err != nil {
					return previousTable{}, err
				}
			}
		}
	}
	if len(prev.codes) == 0 {
		return previousTable{}, fmt.Errorf("previous table: no infos entries, so it is not a generated table")
	}
	return prev, nil
}

func readPreviousInfos(into map[int]string, value ast.Expr) error {
	lit, ok := value.(*ast.CompositeLit)
	if !ok {
		return fmt.Errorf("previous table: infos is not a composite literal")
	}
	for _, el := range lit.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			return fmt.Errorf("previous table: an infos element has no numeric key")
		}
		n, err := intLiteral(kv.Key)
		if err != nil {
			return fmt.Errorf("previous table: infos key: %w", err)
		}
		fields, ok := kv.Value.(*ast.CompositeLit)
		if !ok {
			return fmt.Errorf("previous table: infos[%d] is not a composite literal", n)
		}
		for _, f := range fields.Elts {
			fkv, ok := f.(*ast.KeyValueExpr)
			if !ok || !isIdent(fkv.Key, "code") {
				continue
			}
			s, ok := fkv.Value.(*ast.BasicLit)
			if !ok || s.Kind != token.STRING {
				return fmt.Errorf("previous table: infos[%d] code is not a string", n)
			}
			code, err := strconv.Unquote(s.Value)
			if err != nil {
				return fmt.Errorf("previous table: infos[%d] code: %w", n, err)
			}
			into[n] = code
		}
	}
	return nil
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
