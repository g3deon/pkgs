package currency_test

import (
	"encoding/xml"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
)

// The two lists are read here with a reader of their own, not the generator's, so the table and the
// data are checked by two implementations that share no code.
const (
	listOneFile   = "../../../tools/currencytable/iso4217/list-one.xml"
	listThreeFile = "../../../tools/currencytable/iso4217/list-three.xml"
)

type entry struct {
	Name struct {
		Text   string `xml:",chardata"`
		IsFund string `xml:"IsFund,attr"`
	} `xml:"CcyNm"`
	Code  string `xml:"Ccy"`
	Num   string `xml:"CcyNbr"`
	Minor string `xml:"CcyMnrUnts"`
}

type list struct {
	Published string  `xml:"Pblshd,attr"`
	Current   []entry `xml:"CcyTbl>CcyNtry"`
	Historic  []entry `xml:"HstrcCcyTbl>HstrcCcyNtry"`
}

func readList(t *testing.T, file string) list {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var l list
	if err := xml.Unmarshal(data, &l); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	return l
}

// listOneByCode is list one by code: its entries repeat once per country and agree with each other,
// and an entry with no code is skipped.
func listOneByCode(t *testing.T) map[string]entry {
	t.Helper()
	byCode := map[string]entry{}
	for _, e := range readList(t, listOneFile).Current {
		if e.Code != "" {
			byCode[e.Code] = e
		}
	}
	return byCode
}

func TestTable_ListOne(t *testing.T) {
	t.Parallel()
	for code, e := range listOneByCode(t) {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			wantNumeric, err := strconv.Atoi(e.Num)
			if err != nil {
				t.Fatalf("list one numeric code %q: %v", e.Num, err)
			}
			wantMinor, wantHasMinor := 0, false
			if e.Minor != "N.A." {
				if wantMinor, err = strconv.Atoi(e.Minor); err != nil {
					t.Fatalf("list one minor units %q: %v", e.Minor, err)
				}
				wantHasMinor = true
			}

			got, err := currency.Parse(code)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", code, err)
			}
			if got.Numeric() != wantNumeric {
				t.Errorf("Parse(%q).Numeric() = %d, want %d", code, got.Numeric(), wantNumeric)
			}
			if want := strings.TrimSpace(e.Name.Text); got.Name() != want {
				t.Errorf("%s Name() = %q, want %q", code, got.Name(), want)
			}
			if gotMinor, gotHas := got.MinorUnits(); gotMinor != wantMinor || gotHas != wantHasMinor {
				t.Errorf("%s MinorUnits() = %d, %v, want %d, %v", code, gotMinor, gotHas, wantMinor, wantHasMinor)
			}
			if want := e.Name.IsFund == "true"; got.IsFund() != want {
				t.Errorf("%s IsFund() = %v, want %v", code, got.IsFund(), want)
			}
			if got.Withdrawn() {
				t.Errorf("%s Withdrawn() = true, want false", code)
			}
			if got.Code() != code {
				t.Errorf("%s Code() = %q", code, got.Code())
			}
			byNumeric, err := currency.FromNumeric(wantNumeric)
			if err != nil || byNumeric != got {
				t.Errorf("FromNumeric(%d) = %v, %v, want %v", wantNumeric, byNumeric, err, got)
			}
		})
	}
}

func TestTable_EveryOtherCodeIsWithdrawn(t *testing.T) {
	t.Parallel()
	inOne := map[int]bool{}
	for _, e := range listOneByCode(t) {
		n, err := strconv.Atoi(e.Num)
		if err != nil {
			t.Fatalf("list one numeric code %q: %v", e.Num, err)
		}
		inOne[n] = true
	}
	// A code in list three is found by its code and numeric code together.
	inThree := map[string]bool{}
	for _, e := range readList(t, listThreeFile).Historic {
		if e.Num != "" {
			inThree[e.Code+" "+strconv.Itoa(mustAtoi(t, e.Num))] = true
		}
	}

	for n := 1; n <= 999; n++ {
		if inOne[n] {
			continue
		}
		c, err := currency.FromNumeric(n)
		if err != nil {
			continue
		}
		if !c.Withdrawn() {
			t.Errorf("FromNumeric(%d) = %v, not in list one but not withdrawn", n, c)
		}
		if !inThree[c.Code()+" "+strconv.Itoa(n)] {
			t.Errorf("FromNumeric(%d) = %v, which list three does not hold under that numeric code", n, c)
		}
		if minor, has := c.MinorUnits(); minor != 0 || has {
			t.Errorf("%v MinorUnits() = %d, %v, want 0, false", c, minor, has)
		}
	}
}

func mustAtoi(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("numeric code %q: %v", s, err)
	}
	return n
}

func TestTable_Count(t *testing.T) {
	t.Parallel()
	var current, withdrawn int
	for n := 1; n <= 999; n++ {
		c, err := currency.FromNumeric(n)
		if err != nil {
			continue
		}
		if c.Withdrawn() {
			withdrawn++
		} else {
			current++
		}
		// Both lookups must name the same currency.
		if back, err := currency.Parse(c.Code()); err != nil || back != c {
			t.Errorf("Parse(%q) = %v, %v, want %v", c.Code(), back, err, c)
		}
	}
	if current != 178 || withdrawn != 79 {
		t.Errorf("table holds %d current and %d withdrawn currencies, want 178 and 79", current, withdrawn)
	}
}

func TestTable_PublicationDates(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../../../currency/table.go")
	if err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(string(src), "\n")
	for name, file := range map[string]string{"list one": listOneFile, "list three": listThreeFile} {
		published := readList(t, file).Published
		if published == "" {
			t.Fatalf("%s has no Pblshd", name)
		}
		if !strings.Contains(header, "(published "+published+")") {
			t.Errorf("table.go's first line %q does not hold %s's date %q", header, name, published)
		}
	}

	// doc.go states both dates in prose, where nothing generates them: read it as one line of words,
	// so a change of wrapping does not matter.
	doc, err := os.ReadFile("../../../currency/doc.go")
	if err != nil {
		t.Fatal(err)
	}
	words := strings.Fields(strings.ReplaceAll(string(doc), "//", " "))
	text := strings.Join(words, " ")
	for _, tt := range []struct{ name, file, want string }{
		{"list one", listOneFile, "list one (current, published %s)"},
		{"list three", listThreeFile, "list three (published %s)"},
	} {
		want := fmt.Sprintf(tt.want, readList(t, tt.file).Published)
		if !strings.Contains(text, want) {
			t.Errorf("doc.go does not say %q for %s", want, tt.name)
		}
	}
}
