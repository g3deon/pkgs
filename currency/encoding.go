package currency

import (
	"database/sql/driver"
	"fmt"

	"go.g3deon.com/pkgs/fault"
)

// maxNumericDigits is the length of the largest numeric code, 999. Scan reads no more than this many
// digits, so a long text is refused without being read to its end.
const maxNumericDigits = 3

// AppendText appends the alphabetic code to b. It is how a Currency travels as text and in JSON, also
// as a map key. A currency that is not valid, the zero value above all, is ErrInvalidValue: a
// forgotten required currency fails the response and never reaches a body as "".
func (c Currency) AppendText(b []byte) ([]byte, error) {
	code := c.info().code
	if code == "" {
		return b, invalidValue(c)
	}
	return append(b, code...), nil
}

// MarshalText is the alphabetic code in a new slice.
func (c Currency) MarshalText() ([]byte, error) {
	return c.AppendText(nil)
}

// UnmarshalText is Parse over bytes, which are never copied into a string, so any case is read and
// the currency is written back in uppercase. encoding/json calls it only for a string, so a JSON
// number is refused as a type error, and *c keeps its value when the text is refused.
func (c *Currency) UnmarshalText(b []byte) error {
	parsed, err := parse(b)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// Value is the numeric code as an int64, what an INTEGER column holds. A currency that is not valid
// is ErrInvalidValue, so the zero value is never written as 0; a nullable column is
// sql.Null[Currency], which writes NULL without calling Value.
func (c Currency) Value() (driver.Value, error) {
	if c.info().code == "" {
		return nil, invalidValue(c)
	}
	return int64(c), nil
}

// Scan reads a column: an int64, which is what SQLite, Turso and PostgreSQL give for an INTEGER, or
// a []byte or string of one to three ASCII digits, which a text protocol gives. Anything else is
// ErrInvalidStored, never the client's mistake: the row is the program's own data. NULL is refused
// too, and a nullable column scans into sql.Null[Currency]. *c keeps its value when the row is
// refused, and the error never holds the text read.
func (c *Currency) Scan(src any) error {
	var (
		parsed Currency
		err    error
	)
	switch v := src.(type) {
	case int64:
		parsed, err = fromStored(v)
	case []byte:
		parsed, err = scanDigits(v)
	case string:
		parsed, err = scanDigits(v)
	case nil:
		err = fault.New(ErrInvalidStored, "reason", "NULL")
	default:
		err = fault.New(ErrInvalidStored, "reason", "Unsupported type", "type", fmt.Sprintf("%T", src))
	}
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}

// scanDigits reads one to three ASCII digits by hand: no strconv, no sign, no space, so the text is
// never converted to a string and a long one is refused at its fourth byte. Leading zeros count
// ("008" is ALL).
func scanDigits[T ~string | ~[]byte](text T) (Currency, error) {
	if len(text) == 0 || len(text) > maxNumericDigits {
		return 0, fault.New(ErrInvalidStored, "reason", "Not an integer")
	}
	n := int64(0)
	for i := 0; i < len(text); i++ {
		if text[i] < '0' || text[i] > '9' {
			return 0, fault.New(ErrInvalidStored, "reason", "Not an integer")
		}
		n = n*10 + int64(text[i]-'0')
	}
	return fromStored(n)
}

// fromStored is FromNumeric for a stored number, with its own fault: a row the table does not know
// is the program's, not a client's.
func fromStored(n int64) (Currency, error) {
	if n < 1 || n > 999 {
		return 0, fault.New(ErrInvalidStored, "reason", "Out of range", "numericCode", n)
	}
	if byNumeric[n] == 0 {
		return 0, fault.New(ErrInvalidStored, "reason", "Not assigned", "numericCode", n)
	}
	return Currency(n), nil
}

func invalidValue(c Currency) error {
	return fault.New(ErrInvalidValue, "numericCode", int(c))
}
