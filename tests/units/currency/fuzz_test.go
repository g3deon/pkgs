package currency_test

import (
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"", "DOP", "USD", "BGN", "ZWG", "AAA", "ANG", "usd", " USD", "USD ", "US", "USDD", "ÜSD", "U1D",
		"@AA", "AA@", "[AA", "ZZ[", "ZZz", "`AA", "@@@", "ZZZ", "\x00\x00\x00", "\xff\xff\xff",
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
			if give[i] < 'A' || give[i] > 'Z' {
				t.Fatalf("Parse(%q) accepted the byte %q", give, give[i])
			}
		}
		if got.Code() != give || !got.Valid() {
			t.Fatalf("Parse(%q) = %v with code %q, want the same code and a valid currency", give, got, got.Code())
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
