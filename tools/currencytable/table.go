package currencytable

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// currency is one row of the generated table.
type currency struct {
	code, name string
	number     int
	minor      int // -1: ISO gives none
	fund       bool
	withdrawn  bool
}

// Generate returns the formatted source of currency/table.go for list one and list three.
//
// previous is the table.go being replaced, or nil for the first generation. With one, Generate
// refuses an output that leaves a numeric code of the old table unassigned, gives it to another
// alphabetic code, or drops a constant, unless the code is in allow: list one and list three are
// not published together, so a code can leave one before the other records it, and a stored row
// must never become unreadable without a person having read why.
func Generate(one, three io.Reader, previous []byte, allow []string) ([]byte, error) {
	l1, err := readList(one, listOne)
	if err != nil {
		return nil, err
	}
	l3, err := readList(three, listThree)
	if err != nil {
		return nil, err
	}
	current, err := currentCurrencies(l1.entries)
	if err != nil {
		return nil, err
	}
	withdrawn, err := withdrawnCurrencies(l3.entries, current)
	if err != nil {
		return nil, err
	}
	all := append(current, withdrawn...)

	if previous != nil {
		prev, err := readPrevious(previous)
		if err != nil {
			return nil, err
		}
		if err := guard(prev, all, allow); err != nil {
			return nil, err
		}
	}
	return render(all, l1.published, l3.published)
}

// currentCurrencies is list one: every entry with a code, one currency per code.
func currentCurrencies(entries []entry) ([]currency, error) {
	byCode := map[string]currency{}
	byNumber := map[int]string{}
	var order []string
	for _, e := range entries {
		if e.code == "" {
			continue // "No universal currency": a country with none
		}
		c, err := parseCurrent(e)
		if err != nil {
			return nil, err
		}
		if seen, ok := byCode[c.code]; ok {
			if seen != c {
				return nil, fmt.Errorf("%s: its entries disagree: %+v and %+v", c.code, seen, c)
			}
			continue
		}
		if other, ok := byNumber[c.number]; ok {
			return nil, fmt.Errorf("numeric code %03d belongs to both %s and %s", c.number, other, c.code)
		}
		byCode[c.code], byNumber[c.number] = c, c.code
		order = append(order, c.code)
	}
	out := make([]currency, 0, len(order))
	for _, code := range order {
		out = append(out, byCode[code])
	}
	return out, nil
}

func parseCurrent(e entry) (currency, error) {
	if err := checkCode(e.code); err != nil {
		return currency{}, err
	}
	if err := checkName(e); err != nil {
		return currency{}, err
	}
	number, err := parseNumber(e.code, e.number)
	if err != nil {
		return currency{}, err
	}
	minor := -1
	if e.minor != "N.A." {
		if !isDigits(e.minor) || len(e.minor) > 2 {
			return currency{}, fmt.Errorf("%s: minor units %q are neither digits nor N.A.", e.code, e.minor)
		}
		minor, _ = strconv.Atoi(e.minor)
	}
	return currency{code: e.code, name: e.name, number: number, minor: minor, fund: e.fund}, nil
}

// withdrawnCurrencies is list three's contribution: the entries whose code and numeric code no
// current currency uses, one per numeric code, the one withdrawn last.
func withdrawnCurrencies(entries []entry, current []currency) ([]currency, error) {
	usedCodes := map[string]bool{}
	usedNumbers := map[int]bool{}
	for _, c := range current {
		usedCodes[c.code], usedNumbers[c.number] = true, true
	}

	type candidate struct {
		currency
		date string
	}
	best := map[int]candidate{}
	for _, e := range entries {
		if e.code == "" {
			continue
		}
		if err := checkCode(e.code); err != nil {
			return nil, err
		}
		if err := checkName(e); err != nil {
			return nil, err
		}
		if e.number == "" {
			continue // XFO, XFU, XRE: nothing a row could store
		}
		number, err := parseNumber(e.code, e.number)
		if err != nil {
			return nil, err
		}
		if usedCodes[e.code] || usedNumbers[number] {
			continue
		}
		date, err := withdrawalKey(e.withdrawn)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.code, err)
		}
		c := candidate{currency{code: e.code, name: e.name, number: number, minor: -1, withdrawn: true}, date}
		// Later date wins; a tie keeps the smallest code, then the smallest name, so the file's
		// order never decides.
		if b, ok := best[number]; !ok || cmp.Or(
			-cmp.Compare(c.date, b.date), cmp.Compare(c.code, b.code), cmp.Compare(c.name, b.name),
		) < 0 {
			best[number] = c
		}
	}

	numbersOf := map[string]int{}
	var out []currency
	for _, number := range slices.Sorted(maps.Keys(best)) {
		c := best[number].currency
		if other, ok := numbersOf[c.code]; ok {
			return nil, fmt.Errorf("withdrawn code %s would keep two numeric codes, %03d and %03d", c.code, other, number)
		}
		numbersOf[c.code] = number
		out = append(out, c)
	}
	return out, nil
}

// yearMonth finds a year, or a year and a month, in a free-text withdrawal date. The word
// boundary keeps "1989-1990" from being read as "1989-19".
var yearMonth = regexp.MustCompile(`\b\d{4}(?:-\d{2})?\b`)

// withdrawalKey is the greatest "YYYY-MM" the text names, a bare year counting as "YYYY-12":
// "1978 to 1981" is 1981-12 and "1990-07 to 1990-09" is 1990-09.
func withdrawalKey(text string) (string, error) {
	found := yearMonth.FindAllString(text, -1)
	if len(found) == 0 {
		return "", fmt.Errorf("withdrawal date %q holds no year", text)
	}
	best := ""
	for _, f := range found {
		if len(f) == 4 {
			f += "-12"
		}
		best = max(best, f)
	}
	return best, nil
}

func checkCode(code string) error {
	if len(code) != 3 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return fmt.Errorf("code %q is not three letters A-Z", code)
	}
	return nil
}

// checkName refuses a name with a control character: the name is written into a `//` comment of
// the generated source, where a newline would start a line of code.
func checkName(e entry) error {
	if strings.IndexFunc(e.name, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s: the name %q holds a control character", e.code, e.name)
	}
	return nil
}

// parseNumber reads a numeric code: three digits, never 000 (the zero value of Currency).
func parseNumber(code, text string) (int, error) {
	if len(text) != 3 || !isDigits(text) {
		return 0, fmt.Errorf("%s: numeric code %q is not three digits", code, text)
	}
	n, _ := strconv.Atoi(text)
	if n == 0 {
		return 0, fmt.Errorf("%s: numeric code 000 cannot be assigned", code)
	}
	return n, nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// guard refuses what would make a stored row unreadable or break a program that names a constant.
func guard(prev previousTable, now []currency, allow []string) error {
	byNumber := map[int]string{}
	codes := map[string]bool{}
	for _, c := range now {
		byNumber[c.number], codes[c.code] = c.code, true
	}

	problems := map[string][]string{} // code -> why
	for number, code := range prev.codes {
		switch holder, ok := byNumber[number]; {
		case !ok:
			problems[code] = append(problems[code], fmt.Sprintf("numeric code %03d is no longer assigned", number))
		case holder != code:
			problems[code] = append(problems[code], fmt.Sprintf("numeric code %03d now belongs to %s", number, holder))
		}
	}
	// A backstop for a previous file this generator did not write: one of its own always declares
	// exactly the constants of its infos, so the loop above has already named these codes.
	for name := range prev.constants {
		if !codes[name] {
			problems[name] = append(problems[name], "its constant would be removed")
		}
	}
	for _, code := range allow {
		delete(problems, code)
	}
	if len(problems) == 0 {
		return nil
	}

	var lines []string
	for _, code := range slices.Sorted(maps.Keys(problems)) {
		reasons := problems[code]
		slices.Sort(reasons)
		lines = append(lines, code+": "+strings.Join(reasons, "; "))
	}
	return fmt.Errorf("the new table would break what the previous one allowed:\n  %s\nif that is intended, pass -allow %s",
		strings.Join(lines, "\n  "), strings.Join(slices.Sorted(maps.Keys(problems)), ","))
}
