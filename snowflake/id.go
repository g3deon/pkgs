package snowflake

import (
	"strconv"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// One epoch for all of G3deon, so IDs from two projects compare by time. It is Twitter's and
// bwmarrin's default, which the projects that already store IDs use: changing it would sort new IDs
// before old ones.
const (
	epochMillis  int64 = 1288834974657
	nodeBits           = 10
	sequenceBits       = 12
	timeShift          = nodeBits + sequenceBits
	maxNode            = 1<<nodeBits - 1
	maxSequence        = 1<<sequenceBits - 1
	maxMillis    int64 = 1<<41 - 1
)

// maxIDDigits is the length of the largest int64, 9223372036854775807. A longer text is out of range
// whatever its digits, so it is refused without being converted.
const maxIDDigits = 19

// ID is a Snowflake ID. Its text is decimal; in JSON it is a string, because JavaScript numbers lose
// precision above 2^53. database/sql stores it as an int64 with no Scanner or Valuer.
type ID int64

// Parse reads the canonical decimal text of a positive ID: ASCII digits only, no sign, no leading
// zero, no spaces, at most 9223372036854775807. Anything else is ErrInvalidID. The text is never put
// in the error: it comes from a client and may be a secret that was sent to the wrong field.
func Parse(s string) (ID, error) {
	if s == "" {
		return 0, invalidID("Empty")
	}
	// The scan comes before the length check so a long text with a letter is reported as not
	// decimal, and one pass over the bytes is all a long text of digits costs.
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, invalidID("Not a decimal number")
		}
	}
	if s[0] == '0' && len(s) > 1 {
		return 0, invalidID("Not a decimal number")
	}
	if len(s) > maxIDDigits || s == "0" {
		return 0, invalidID("Out of range")
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, invalidID("Out of range")
	}
	return ID(n), nil
}

func invalidID(reason string) error {
	return fault.New(ErrInvalidID, "reason", reason)
}

// String is the decimal text, the digits the database and a SQL console show.
func (id ID) String() string { return strconv.FormatInt(int64(id), 10) }

// MarshalText is the decimal text; encoding/json writes it as a string, also as a map key.
func (id ID) MarshalText() ([]byte, error) {
	return strconv.AppendInt(nil, int64(id), 10), nil
}

// UnmarshalText is Parse. encoding/json calls it only for a string, so a JSON number is refused as a
// type error, and leaves *id as it was when the text is refused.
func (id *ID) UnmarshalText(b []byte) error {
	parsed, err := Parse(string(b))
	if err != nil {
		return err
	}
	*id = parsed
	return nil
}

// Time is the millisecond the ID was made, in UTC.
func (id ID) Time() time.Time {
	return time.UnixMilli(int64(id)>>timeShift + epochMillis).UTC()
}

// Node is the node that made the ID.
func (id ID) Node() int {
	return int(int64(id) >> sequenceBits & maxNode)
}
