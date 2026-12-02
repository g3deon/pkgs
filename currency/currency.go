package currency

import (
	"strconv"

	"go.g3deon.com/pkgs/fault"
)

// Currency is an ISO 4217 currency, held as its numeric code (DOP is 214). The zero Currency is no
// currency: numeric code 0 is never assigned. A Currency compares with ==, works as a map key and is
// 2 bytes.
type Currency uint16

// info is one row of the generated table. minor is -1 when ISO gives no minor units; an empty code
// is the empty row 0, which a numeric code nobody holds reads.
type info struct {
	code, name string
	minor      int8
	fund       bool
	withdrawn  bool
}

// Parse reads an alphabetic code: exactly three ASCII uppercase letters that name a currency in the
// table, so one currency has one spelling in keys and logs. Anything else is ErrUnknownCurrency, and
// the error never holds the text given.
func Parse(code string) (Currency, error) { return parse(code) }

// parse is Parse over a string or bytes, so UnmarshalText reads its bytes in place. Converting them
// with string(b) would also be allocation-free on a hit, but it would copy a long refused input (a
// 1 MiB body field, say) to the heap before the length check could refuse it.
func parse[T ~string | ~[]byte](code T) (Currency, error) {
	if len(code) == 0 {
		return 0, fault.New(ErrUnknownCurrency, "reason", "Empty")
	}
	if len(code) != 3 || !upper(code[0]) || !upper(code[1]) || !upper(code[2]) {
		return 0, fault.New(ErrUnknownCurrency, "reason", "Not three uppercase letters")
	}
	// A prefix no code uses reads block 0, which is all zeros, so a miss needs no extra branch.
	numeric := byAlpha[byPrefix[int(code[0]-'A')*26+int(code[1]-'A')]][code[2]-'A']
	if numeric == 0 {
		return 0, fault.New(ErrUnknownCurrency, "reason", "Not assigned")
	}
	return Currency(numeric), nil
}

func upper(b byte) bool { return 'A' <= b && b <= 'Z' }

// FromNumeric reads a numeric code, 1 to 999, that names a currency in the table; anything else is
// ErrUnknownCurrency. A database column's int64 goes through Scan instead.
func FromNumeric(code int) (Currency, error) {
	if code < 1 || code > 999 {
		return 0, fault.New(ErrUnknownCurrency, "reason", "Out of range", "numericCode", code)
	}
	if byNumeric[code] == 0 {
		return 0, fault.New(ErrUnknownCurrency, "reason", "Not assigned", "numericCode", code)
	}
	return Currency(code), nil
}

// info is the table's row of c, or row 0 for a value outside the table. Row 0 is always empty (the
// generator never writes it, and it refuses numeric code 000, the zero Currency, so byNumeric[0] is
// 0 too), so every accessor answers its zero value instead of indexing out of range, and a pointer
// saves copying the 40-byte row.
func (c Currency) info() *info {
	if c >= Currency(len(byNumeric)) {
		return &infos[0]
	}
	return &infos[byNumeric[c]]
}

// Valid reports whether c names a currency in the table; the zero Currency does not.
func (c Currency) Valid() bool { return c.info().code != "" }

// Numeric is the numeric code, such as 214 for DOP. It is the number held, even for an invalid c.
func (c Currency) Numeric() int { return int(c) }

// Code is the alphabetic code, such as "DOP", or "" when c is not valid.
func (c Currency) Code() string { return c.info().code }

// String is Code, or "Currency(<n>)" when c is not valid, so a log shows the bug instead of nothing.
func (c Currency) String() string {
	if code := c.info().code; code != "" {
		return code
	}
	return "Currency(" + strconv.Itoa(int(c)) + ")"
}

// Name is ISO's English name, such as "Dominican Peso", or "" when c is not valid.
func (c Currency) Name() string { return c.info().name }

// MinorUnits is the number of digits after the decimal point (2 for DOP) and true. It is 0 and false
// where ISO gives none (XAU, XDR...), for a withdrawn code, whose list says nothing about it, and
// for an invalid c.
func (c Currency) MinorUnits() (int, bool) {
	i := c.info()
	if i.code == "" || i.minor < 0 {
		return 0, false
	}
	return int(i.minor), true
}

// IsFund reports whether ISO marks the code as a fund (BOV, CLF, USN...).
func (c Currency) IsFund() bool { return c.info().fund }

// Withdrawn reports whether the code comes from ISO's list of withdrawn codes: it can be read, but
// ISO no longer assigns it.
func (c Currency) Withdrawn() bool { return c.info().withdrawn }
