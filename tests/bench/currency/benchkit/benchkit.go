// Package benchkit holds the gates, findings and benchmarks every currency lookup candidate is
// measured by. A candidate's package only adapts its library to Candidate; each one is its own test
// binary, so two libraries never share a process or a package variable.
//
// The expected answers are read from the committed ISO 4217 lists, never typed here.
package benchkit

import (
	"encoding/xml"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The lists, relative to a candidate's package directory, which is where `go test` runs.
const (
	listOneFile   = "../../../../tools/currencytable/iso4217/list-one.xml"
	listThreeFile = "../../../../tools/currencytable/iso4217/list-three.xml"
)

const (
	// repeats is how many times numeric_deterministic asks for each numeric code. go-money's map
	// order decides between two holders of 532 at random, so one call proves nothing.
	repeats = 1000
	// maxCode is the largest numeric code ISO assigns: three digits.
	maxCode = 999
	// shown is how many codes a failing gate names per kind.
	shown = 10

	// missNumeric and missAlpha are in neither committed list (grepped from the XML).
	missNumeric = 1
	missAlpha   = "AAA"
)

// Candidate is one currency library as the benchmark sees it.
type Candidate struct {
	Name string
	// ByNumeric looks a currency up by its numeric code (1 to 999). hasMinor is false when ISO gives
	// the currency no minor units (`N.A.`).
	ByNumeric func(n int) (alpha string, minor int, hasMinor bool, ok bool)
	// ByAlpha looks a currency up by its alphabetic code. A candidate that finds a currency it holds
	// no numeric code for answers 0, true: found, and wrong, which the gate reports.
	ByAlpha func(code string) (numeric int, ok bool)
}

// Sinks keep the compiler from discarding what a benchmark makes.
var (
	sinkAlpha    string
	sinkNumber   int
	sinkMinor    int
	sinkHasMinor bool
	sinkOK       bool
)

// entry is one currency of list one, as ISO writes it.
type entry struct {
	code     string
	numeric  int
	minor    int
	hasMinor bool
}

// lists is what the benchmarks and gates need from the two files.
type lists struct {
	// one holds list one's currencies by code; the three entries without a code are left out.
	one map[string]entry
	// codes is list one's codes in alphabetical order, so every run rotates through the same inputs.
	codes []string
	// numerics is list one's numeric codes, ascending.
	numerics []int
	// numericsKnown and codesKnown hold every code either list names, current or withdrawn.
	numericsKnown map[int]bool
	codesKnown    map[string]bool
}

type xmlEntry struct {
	Code  string `xml:"Ccy"`
	Num   string `xml:"CcyNbr"`
	Minor string `xml:"CcyMnrUnts"`
}

type xmlList struct {
	Current  []xmlEntry `xml:"CcyTbl>CcyNtry"`
	Historic []xmlEntry `xml:"HstrcCcyTbl>HstrcCcyNtry"`
}

var (
	loadOnce sync.Once
	loaded   lists
	loadErr  error
)

// load reads both lists once per process.
func load(tb testing.TB) lists {
	tb.Helper()
	loadOnce.Do(func() { loaded, loadErr = read() })
	if loadErr != nil {
		tb.Fatal(loadErr)
	}
	return loaded
}

// Entry is one currency of list one, for a candidate that builds its own table from the committed
// list instead of holding ISO's facts itself.
type Entry struct {
	Code    string
	Numeric int
	// Minor is the minor units, or -1 when ISO gives none (`N.A.`).
	Minor int
}

// ListOne is list one's currencies in the order of their alphabetic codes. It reads the committed XML
// and takes no testing.TB, so a package that is not a test can fill its table with it.
func ListOne() ([]Entry, error) {
	loadOnce.Do(func() { loaded, loadErr = read() })
	if loadErr != nil {
		return nil, loadErr
	}
	entries := make([]Entry, 0, len(loaded.codes))
	for _, code := range loaded.codes {
		e := loaded.one[code]
		minor := -1
		if e.hasMinor {
			minor = e.minor
		}
		entries = append(entries, Entry{Code: code, Numeric: e.numeric, Minor: minor})
	}
	return entries, nil
}

// Unload forgets the lists, so a candidate that filled its own table from ListOne does not leave the
// XML's entries on the heap that TestMemory measures.
func Unload() {
	loadOnce = sync.Once{}
	loaded = lists{}
	loadErr = nil
}

// Numerics is list one's numeric codes in ascending order.
func Numerics(tb testing.TB) []int {
	tb.Helper()
	return load(tb).numerics
}

// Codes is list one's alphabetic codes in alphabetical order.
func Codes(tb testing.TB) []string {
	tb.Helper()
	return load(tb).codes
}

func read() (lists, error) {
	one, err := readFile(listOneFile)
	if err != nil {
		return lists{}, err
	}
	three, err := readFile(listThreeFile)
	if err != nil {
		return lists{}, err
	}

	l := lists{
		one:           map[string]entry{},
		numericsKnown: map[int]bool{},
		codesKnown:    map[string]bool{},
	}
	for _, x := range one.Current {
		code := strings.TrimSpace(x.Code)
		if code == "" {
			continue
		}
		e, err := parse(code, x)
		if err != nil {
			return lists{}, fmt.Errorf("%s: %w", listOneFile, err)
		}
		l.one[code] = e
		l.codesKnown[code] = true
		l.numericsKnown[e.numeric] = true
	}
	for _, x := range three.Historic {
		code := strings.TrimSpace(x.Code)
		if code == "" {
			continue
		}
		l.codesKnown[code] = true
		// Three entries of list three have no numeric code.
		if num := strings.TrimSpace(x.Num); num != "" {
			n, err := strconv.Atoi(num)
			if err != nil {
				return lists{}, fmt.Errorf("%s: %s numeric code %q: %w", listThreeFile, code, num, err)
			}
			l.numericsKnown[n] = true
		}
	}
	for code, e := range l.one {
		l.codes = append(l.codes, code)
		l.numerics = append(l.numerics, e.numeric)
	}
	slices.Sort(l.codes)
	slices.Sort(l.numerics)

	// The miss benchmarks need inputs that neither list assigns: a later ISO list could assign one.
	if l.numericsKnown[missNumeric] {
		return lists{}, fmt.Errorf("numeric code %d is in a committed list: NumericMiss is a hit", missNumeric)
	}
	if l.codesKnown[missAlpha] {
		return lists{}, fmt.Errorf("code %s is in a committed list: AlphaMiss is a hit", missAlpha)
	}
	return l, nil
}

func readFile(name string) (xmlList, error) {
	data, err := os.ReadFile(name)
	if err != nil {
		return xmlList{}, err
	}
	var l xmlList
	if err := xml.Unmarshal(data, &l); err != nil {
		return xmlList{}, fmt.Errorf("%s: %w", name, err)
	}
	return l, nil
}

func parse(code string, x xmlEntry) (entry, error) {
	n, err := strconv.Atoi(strings.TrimSpace(x.Num))
	if err != nil {
		return entry{}, fmt.Errorf("%s numeric code %q: %w", code, x.Num, err)
	}
	e := entry{code: code, numeric: n}
	if minor := strings.TrimSpace(x.Minor); minor != "N.A." {
		if e.minor, err = strconv.Atoi(minor); err != nil {
			return entry{}, fmt.Errorf("%s minor units %q: %w", code, x.Minor, err)
		}
		e.hasMinor = true
	}
	return e, nil
}

// RunGates prints one line per gate, `gate <candidate> <name>: pass` or `gate <candidate> <name>: FAIL
// <why>`, and one finding line. It never fails the test: the winner's rule reads the lines.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	l := load(t)
	Report(t, c.Name, "iso_list_one", isoListOne(c, l))
	Report(t, c.Name, "numeric_deterministic", numericDeterministic(c))

	// A candidate that lacks list-one codes meets misses inside the scored rotations, which a lookup
	// that scans pays for in full.
	numeric, alpha := 0, 0
	for _, e := range l.one {
		if _, _, _, ok := c.ByNumeric(e.numeric); ok {
			numeric++
		}
		if _, ok := c.ByAlpha(e.code); ok {
			alpha++
		}
	}
	fmt.Fprintf(t.Output(), "finding %s list_one_answered: %d of %d by numeric code, %d of %d by alphabetic code\n",
		c.Name, numeric, len(l.one), alpha, len(l.one))
}

// Report prints a gate's line: pass when err is nil, FAIL with its text otherwise.
func Report(t *testing.T, candidate, gate string, err error) {
	t.Helper()
	if err != nil {
		fmt.Fprintf(t.Output(), "gate %s %s: FAIL %v\n", candidate, gate, err)
		return
	}
	fmt.Fprintf(t.Output(), "gate %s %s: pass\n", candidate, gate)
}

// tally counts the codes that went wrong in one way and keeps the first few to name them.
type tally struct {
	n     int
	first []string
}

func (t *tally) add(what string) {
	t.n++
	if len(t.first) < shown {
		t.first = append(t.first, what)
	}
}

// isoListOne: every list-one code is found both ways with its numeric code and minor units; a code
// that is in neither list is not found. Withdrawn codes may answer.
func isoListOne(c Candidate, l lists) error {
	var (
		missing  tally // a list-one code a lookup does not find
		mismatch tally // found, but the numeric code, code or minor units differ
		spurious tally // answers for a code in neither list
	)
	for _, code := range l.codes {
		want := l.one[code]
		numeric, ok := c.ByAlpha(code)
		switch {
		case !ok:
			missing.add(code + " by alpha")
		case numeric != want.numeric:
			mismatch.add(fmt.Sprintf("%s numeric %d, want %d", code, numeric, want.numeric))
		}

		alpha, minor, hasMinor, ok := c.ByNumeric(want.numeric)
		switch {
		case !ok:
			missing.add(code + " by numeric")
		case alpha != code:
			mismatch.add(fmt.Sprintf("%03d is %s, want %s", want.numeric, alpha, code))
		case hasMinor != want.hasMinor || (hasMinor && minor != want.minor):
			mismatch.add(fmt.Sprintf("%s minor units %s, want %s", code, minorText(minor, hasMinor), minorText(want.minor, want.hasMinor)))
		}
	}
	for n := 1; n <= maxCode; n++ {
		if l.numericsKnown[n] {
			continue
		}
		if alpha, _, _, ok := c.ByNumeric(n); ok {
			spurious.add(fmt.Sprintf("numeric %03d answers %s", n, alpha))
		}
	}
	for _, code := range everyAlpha() {
		if l.codesKnown[code] {
			continue
		}
		if _, ok := c.ByAlpha(code); ok {
			spurious.add("alpha " + code)
		}
	}

	var problems []string
	for _, p := range []struct {
		what string
		t    tally
	}{
		{"lookups find nothing", missing},
		{"answers disagree", mismatch},
		{"answers for a code in neither list", spurious},
	} {
		if p.t.n > 0 {
			problems = append(problems, fmt.Sprintf("%d %s (%s)", p.t.n, p.what, strings.Join(p.t.first, ", ")))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

func minorText(minor int, has bool) string {
	if !has {
		return "none"
	}
	return strconv.Itoa(minor)
}

// everyAlpha is AAA to ZZZ.
func everyAlpha() []string {
	codes := make([]string, 0, 26*26*26)
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			for c := 'A'; c <= 'Z'; c++ {
				codes = append(codes, string([]rune{a, b, c}))
			}
		}
	}
	return codes
}

// numericDeterministic: a numeric code that answers answers the same currency on each of 1000 calls.
func numericDeterministic(c Candidate) error {
	// The whole answer is compared, not only the code: a different minor unit is a different currency.
	answer := func(n int) (text string, ok bool) {
		alpha, minor, hasMinor, ok := c.ByNumeric(n)
		return alpha + "/" + minorText(minor, hasMinor), ok
	}
	var varies []string
	for n := 1; n <= maxCode; n++ {
		first, ok := answer(n)
		if !ok {
			continue
		}
		for range repeats - 1 {
			if again, _ := answer(n); again != first {
				varies = append(varies, fmt.Sprintf("%03d", n))
				break
			}
		}
	}
	if len(varies) > 0 {
		return fmt.Errorf("%d numeric codes vary: %s", len(varies), strings.Join(varies[:min(len(varies), shown)], ", "))
	}
	return nil
}

// NumericHit rotates through every list-one numeric code (scored).
func NumericHit(b *testing.B, c Candidate) {
	b.ReportAllocs()
	numerics := Numerics(b)
	i := 0
	for b.Loop() {
		sinkAlpha, sinkMinor, sinkHasMinor, sinkOK = c.ByNumeric(numerics[i])
		i++
		if i == len(numerics) {
			i = 0
		}
	}
}

// AlphaHit rotates through every list-one alphabetic code (scored).
func AlphaHit(b *testing.B, c Candidate) {
	b.ReportAllocs()
	codes := Codes(b)
	i := 0
	for b.Loop() {
		sinkNumber, sinkOK = c.ByAlpha(codes[i])
		i++
		if i == len(codes) {
			i = 0
		}
	}
}

// NumericMiss looks up numeric code 1, which neither list assigns (finding).
func NumericMiss(b *testing.B, c Candidate) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAlpha, sinkMinor, sinkHasMinor, sinkOK = c.ByNumeric(missNumeric)
	}
}

// AlphaMiss looks up AAA, which neither list assigns (finding).
func AlphaMiss(b *testing.B, c Candidate) {
	b.ReportAllocs()
	for b.Loop() {
		sinkNumber, sinkOK = c.ByAlpha(missAlpha)
	}
}

// The inputs of RunMemory's lookups: USD, whose numeric code and minor units were grepped from list
// one. They are only to wake a table that is built on first use.
const (
	memoryNumeric = 840
	memoryAlpha   = "USD"
)

// RunMemory prints the heap after a collection, `memory <candidate> <phase>: HeapAlloc=<bytes>
// HeapObjects=<n> Sys=<bytes>`, before and after one lookup by numeric code and one by alphabetic
// code, so a table built on first use shows up in the second line. A candidate with no lookups is the
// baseline: the same binary without a library, and the difference is what a library costs. It never
// fails the test. Memory outside Go's heap (C arrays) is not in these numbers.
func RunMemory(t *testing.T, c Candidate) {
	t.Helper()
	// TestGates may have run first in this binary and left the lists loaded: they are the test's, not
	// the library's.
	Unload()
	printMemory(t, c.Name, "start")
	if c.ByNumeric != nil {
		sinkAlpha, sinkMinor, sinkHasMinor, sinkOK = c.ByNumeric(memoryNumeric)
	}
	if c.ByAlpha != nil {
		sinkNumber, sinkOK = c.ByAlpha(memoryAlpha)
	}
	printMemory(t, c.Name, "after_lookups")
}

func printMemory(t *testing.T, name, phase string) {
	t.Helper()
	// Twice: the first collection can leave finalizer-freed objects for the second.
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Fprintf(t.Output(), "memory %s %s: HeapAlloc=%d HeapObjects=%d Sys=%d\n", name, phase, m.HeapAlloc, m.HeapObjects, m.Sys)
}
