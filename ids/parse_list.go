package ids

import (
	"math"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// ParseList reads a comma-separated list of 1 to max positive IDs and returns them in the order they
// first appear, repeats dropped. An item is the canonical decimal text of a positive int64: ASCII
// digits only, no sign, no leading zero, no spaces, from 1 to 9223372036854775807.
//
// The cap counts the items as written, repeats included, and is checked before any item is read, so
// a list over the cap costs one scan for the commas and allocates only the fault. The first bad
// item, from the left, decides the fault, and no fault holds the text given. ParseList panics when
// max is below 1: the cap is a constant of the caller, never input.
func ParseList(raw string, max int) ([]int64, error) {
	if max < 1 {
		panic("ids: ParseList needs a max of at least 1")
	}
	count := strings.Count(raw, ",") + 1
	if count > max {
		return nil, fault.New(ErrTooManyIDs, "count", count, "max", max)
	}
	if raw == "" {
		return nil, fault.New(ErrInvalidList, "reason", "Empty")
	}

	list := make([]int64, 0, count)
	var seen map[int64]struct{}
	if count > 1 {
		seen = make(map[int64]struct{}, count)
	}
	for index, start := 0, 0; start <= len(raw); index++ {
		end := start
		for end < len(raw) && raw[end] != ',' {
			end++
		}
		id, reason := parseItem(raw[start:end])
		if reason != "" {
			return nil, fault.New(ErrInvalidList, "reason", reason, "index", index)
		}
		start = end + 1
		if seen == nil {
			list = append(list, id)
			continue
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			list = append(list, id)
		}
	}
	return list, nil
}

// parseItem is snowflake.Parse's rule, copied so ids does not import a generator: the whole item is
// scanned before a range is reported, so a long text with a letter is "Not a decimal number".
func parseItem(s string) (id int64, reason string) {
	if s == "" {
		return 0, "Empty item"
	}
	var n uint64
	overflow := false
	for i := 0; i < len(s); i++ {
		d := s[i]
		if d < '0' || d > '9' {
			return 0, "Not a decimal number"
		}
		if overflow {
			continue
		}
		digit := uint64(d - '0')
		if n > (math.MaxInt64-digit)/10 {
			overflow = true
			continue
		}
		n = n*10 + digit
	}
	// As in snowflake.Parse: a leading zero is a misspelling, "0" alone is a number below the range.
	if s[0] == '0' && len(s) > 1 {
		return 0, "Not a decimal number"
	}
	if overflow || n == 0 {
		return 0, "Out of range"
	}
	return int64(n), ""
}
