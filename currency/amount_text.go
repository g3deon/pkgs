package currency

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"

	"go.g3deon.com/pkgs/fault"
)

// ParseAmount reads major units as decimal text, such as "1500.25" for DOP: an optional "-", one or
// more ASCII digits, then optionally "." and 1 to MinorUnits digits. Fewer digits than MinorUnits are
// padded ("1500.2" is 150020 minor units). There is no float and no rounding, because a float cannot
// hold 0.1 and a rounding rule is the domain's, so a text with more digits than the currency has is
// refused. There is no exponent, no "+", no space and no grouping. The text is read by hand, once, with
// no strconv and no regexp. A bad shape beats too many decimals, so "1.234x" is not a number at all.
// The range is the exception: it is judged as the digits arrive, and the read stops at the first digit
// that overflows, so a 1 MiB text of nines is not read to its end and "99999999999999999999x" is "Out
// of range".
//
// An invalid c is ErrInvalidValue: the currency is the program's to supply. A currency without minor
// units (XAU, a withdrawn code) is ErrInvalidAmount, "No minor units", because there is no decimal
// point to place. Every other refusal is ErrInvalidAmount, and its pairs never hold the text.
func ParseAmount(major string, c Currency) (Amount, error) {
	if !c.Valid() {
		return Amount{}, invalidValue(c)
	}
	digits, ok := c.MinorUnits()
	if !ok {
		return Amount{}, invalidAmount("No minor units")
	}
	if major == "" {
		return Amount{}, invalidAmount("Empty")
	}

	i, neg := 0, false
	if major[0] == '-' {
		i, neg = 1, true
	}
	// The magnitude is a uint64 so that math.MinInt64, whose magnitude no int64 holds, can be read.
	limit := uint64(math.MaxInt64)
	if neg {
		limit++
	}
	var mag uint64
	push := func(d byte) bool {
		if mag > (limit-uint64(d))/10 {
			return false
		}
		mag = mag*10 + uint64(d)
		return true
	}

	start := i
	for ; i < len(major) && isDigit(major[i]); i++ {
		if !push(major[i] - '0') {
			return Amount{}, invalidAmount("Out of range")
		}
	}
	if i == start {
		return Amount{}, invalidAmount("Not a decimal number")
	}

	fraction := 0
	if i < len(major) && major[i] == '.' {
		for i++; i < len(major) && isDigit(major[i]); i++ {
			if fraction == digits {
				// The shape comes first: "1.234x" is not a number at all, whatever its digits.
				for ; i < len(major) && isDigit(major[i]); i++ {
				}
				if i != len(major) {
					return Amount{}, invalidAmount("Not a decimal number")
				}
				return Amount{}, fault.New(ErrInvalidAmount, "reason", "Too many decimals", "minorUnits", digits)
			}
			fraction++
			if !push(major[i] - '0') {
				return Amount{}, invalidAmount("Out of range")
			}
		}
		if fraction == 0 {
			return Amount{}, invalidAmount("Not a decimal number")
		}
	}
	if i != len(major) {
		return Amount{}, invalidAmount("Not a decimal number")
	}
	for ; fraction < digits; fraction++ {
		if !push(0) {
			return Amount{}, invalidAmount("Out of range")
		}
	}

	minor := int64(mag)
	if neg {
		minor = int64(-mag) // wraps to math.MinInt64 for a magnitude of 2^63, which is the value
	}
	return Amount{minor: minor, cur: c}, nil
}

func isDigit(b byte) bool { return '0' <= b && b <= '9' }

func invalidAmount(reason string) error {
	return fault.New(ErrInvalidAmount, "reason", reason)
}

// AppendMajor appends the major units as decimal text, with exactly MinorUnits digits after the point
// ("1500.25", "-0.05", "1500" for JPY) and no grouping or symbol: it is for a machine that wants a
// decimal, and a locale's formatting is the frontend's. It is false, and b is unchanged, when a is
// the zero Amount or its currency has no minor units (XAU, a withdrawn code). It formats a uint64
// magnitude, so math.MinInt64 works, and it allocates only when b has no room.
func (a Amount) AppendMajor(b []byte) ([]byte, bool) {
	digits, ok := a.cur.MinorUnits()
	if !ok {
		return b, false
	}
	mag := uint64(a.minor)
	if a.minor < 0 {
		b = append(b, '-')
		mag = -mag
	}
	var scratch [20]byte // the 20 digits of math.MaxUint64
	text := strconv.AppendUint(scratch[:0], mag, 10)

	whole := len(text) - digits
	if whole <= 0 {
		b = append(b, '0')
	} else {
		b = append(b, text[:whole]...)
	}
	if digits == 0 {
		return b, true
	}
	b = append(b, '.')
	for ; whole < 0; whole++ {
		b = append(b, '0')
	}
	return append(b, text[max(whole, 0):]...), true
}

// String is for logs: "1500.25 DOP", with the number first as SI units are written. When AppendMajor
// is false it is "150025 minor units of BGN", and for the zero Amount "0 minor units of Currency(0)",
// which shows the bug instead of hiding it.
func (a Amount) String() string {
	var scratch [48]byte
	if text, ok := a.AppendMajor(scratch[:0]); ok {
		return string(append(append(text, ' '), a.cur.Code()...))
	}
	return strconv.FormatInt(a.minor, 10) + " minor units of " + a.cur.String()
}

// MarshalJSON is {"amountMinor":150025,"currency":"DOP"}: the integer as a JSON number, over the whole
// int64 range with nothing lost in Go, and the currency as Currency writes it. The zero Amount is
// ErrInvalidValue, as encoding a zero Currency is: a required amount nobody set must fail the
// response and never reach a body. An optional one is a pointer or has omitzero, which leaves the
// zero Amount out without calling this and still writes DOP 0.00, because Amount has no IsZero.
func (a Amount) MarshalJSON() ([]byte, error) {
	if a.cur == 0 {
		return nil, invalidValue(0)
	}
	b := make([]byte, 0, 64)
	b = append(b, `{"amountMinor":`...)
	b = strconv.AppendInt(b, a.minor, 10)
	b = append(b, `,"currency":"`...)
	b = append(b, a.cur.Code()...)
	return append(b, `"}`...), nil
}

// amountJSON is the wire shape. The members are pointers so that a missing one differs from a zero.
type amountJSON struct {
	AmountMinor *int64    `json:"amountMinor"`
	Currency    *Currency `json:"currency"`
}

// UnmarshalJSON reads what MarshalJSON writes. It sets *a only when both members are present and
// valid, so a failure leaves it as it was.
//
// A type error, an unknown member and a syntax error are encoding/json's own errors, returned as they
// are: httpserver names the field from them (the outer decoder prefixes its path, as in
// "premium.amountMinor"), and an error built here would lose it. The inner decoder reads the integer
// as an int64, so nothing passes through a float64 and a number above 2^53 is exact. Unknown members
// are refused, as a typo in a member name would otherwise read as "missing". Member names match in any
// case, as encoding/json does for every body. A repeated member: the last one wins, as encoding/json
// does. A failure of Currency's own (90301) passes through unwrapped.
//
// null is a no-op, which is encoding/json's convention for a type that is called on it: *a is
// unchanged, a new struct's field stays the zero Amount, and the domain refuses it as missing.
func (a *Amount) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	// encoding/json hands over one whole value, but a direct call may not, and a Decoder would stop
	// after the first value and ignore the rest.
	if !json.Valid(b) {
		return json.Unmarshal(b, new(any))
	}
	var in amountJSON
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	switch {
	case in.AmountMinor == nil:
		return invalidAmount("Missing amountMinor")
	case in.Currency == nil:
		return invalidAmount("Missing currency")
	}
	*a = Amount{minor: *in.AmountMinor, cur: *in.Currency}
	return nil
}
