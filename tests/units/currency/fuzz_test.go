package currency_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"", "DOP", "USD", "BGN", "ZWG", "AAA", "ANG", "usd", " USD", "USD ", "US", "USDD", "ÜSD", "U1D",
		"@AA", "AA@", "[AA", "ZZ[", "ZZz", "`AA", "@@@", "ZZZ", "\x00\x00\x00", "\xff\xff\xff",
		"\u212a", "\u017fD", "``A", "{{{",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, give string) {
		got, err := currency.Parse(give)
		if err != nil {
			if got != 0 || !fault.Is(err, currency.ErrUnknownCurrency) {
				t.Fatalf("Parse(%q) = %v, %v, want 0 and ErrUnknownCurrency", give, got, err)
			}
			return
		}
		if len(give) != 3 {
			t.Fatalf("Parse(%q) accepted a text of length %d", give, len(give))
		}
		for i := 0; i < len(give); i++ {
			if b := give[i]; (b < 'A' || b > 'Z') && (b < 'a' || b > 'z') {
				t.Fatalf("Parse(%q) accepted the byte %q", give, b)
			}
		}
		// Every byte is ASCII by now, so ToUpper is plain ASCII folding here.
		if got.Code() != strings.ToUpper(give) || !got.Valid() {
			t.Fatalf("Parse(%q) = %v with code %q, want the code in uppercase and a valid currency", give, got, got.Code())
		}
		if lower, err := currency.Parse(strings.ToLower(give)); err != nil || lower != got {
			t.Fatalf("Parse(%q) = %v, %v, want %v, as Parse(%q) gave", strings.ToLower(give), lower, err, got, give)
		}
	})
}

func FuzzFromNumeric(f *testing.F) {
	for _, seed := range []int{0, 1, 8, 48, 214, 532, 840, 891, 975, 999, 1000, -1, 1 << 62, -1 << 63} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, give int) {
		got, err := currency.FromNumeric(give)
		if err != nil {
			if got != 0 || !fault.Is(err, currency.ErrUnknownCurrency) {
				t.Fatalf("FromNumeric(%d) = %v, %v, want 0 and ErrUnknownCurrency", give, got, err)
			}
			return
		}
		if got.Numeric() != give || !got.Valid() {
			t.Fatalf("FromNumeric(%d) = %v, want a valid currency with that numeric code", give, got)
		}
		if back, err := currency.Parse(got.Code()); err != nil || back != got {
			t.Fatalf("Parse(%q) = %v, %v, want %v", got.Code(), back, err, got)
		}
	})
}
