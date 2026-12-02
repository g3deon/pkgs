package currency_test

import (
	"encoding/json"
	"math"
	"math/big"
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

func FuzzAmountAddSub(f *testing.F) {
	for _, seed := range [][2]int64{
		{0, 0}, {1, 1}, {-1, -1}, {math.MaxInt64, 1}, {math.MaxInt64, -1}, {math.MinInt64, 1},
		{math.MinInt64, -1}, {0, math.MinInt64}, {math.MinInt64, math.MinInt64},
		{math.MaxInt64, math.MaxInt64}, {math.MaxInt64, math.MinInt64},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, giveA, giveB int64) {
		a, b := amount(t, giveA, currency.DOP), amount(t, giveB, currency.DOP)
		tests := []struct {
			name string
			run  func() (currency.Amount, error)
			want *big.Int
		}{
			{"Add", func() (currency.Amount, error) { return a.Add(b) }, new(big.Int).Add(big.NewInt(giveA), big.NewInt(giveB))},
			{"Sub", func() (currency.Amount, error) { return a.Sub(b) }, new(big.Int).Sub(big.NewInt(giveA), big.NewInt(giveB))},
		}
		for _, tt := range tests {
			got, err := tt.run()
			if !tt.want.IsInt64() {
				if !fault.Is(err, currency.ErrOverflow) || got != (currency.Amount{}) {
					t.Fatalf("%s(%d, %d) = %v, %v, want the zero Amount and ErrOverflow", tt.name, giveA, giveB, got, err)
				}
				continue
			}
			if err != nil || got.Minor() != tt.want.Int64() || got.Currency() != currency.DOP {
				t.Fatalf("%s(%d, %d) = %v, %v, want %v DOP", tt.name, giveA, giveB, got, err, tt.want)
			}
		}
	})
}

func FuzzAmountSplit(f *testing.F) {
	for _, seed := range []struct {
		m int64
		n uint8
	}{
		{100, 3}, {-100, 3}, {0, 2}, {7, 1}, {2, 3}, {math.MaxInt64, 2}, {math.MinInt64, 2},
		{math.MinInt64, 3}, {math.MinInt64, 1}, {math.MaxInt64, 255}, {math.MinInt64, 255}, {-1, 255},
	} {
		f.Add(seed.m, seed.n)
	}
	f.Fuzz(func(t *testing.T, m int64, n uint8) {
		if n == 0 {
			t.Skip("Split panics below 1")
		}
		parts := amount(t, m, currency.DOP).Split(int(n))
		if len(parts) != int(n) {
			t.Fatalf("Split(%d) of %d has %d parts", n, m, len(parts))
		}
		sum := new(big.Int)
		lo, hi := parts[0].Minor(), parts[0].Minor()
		var prev uint64
		for i, p := range parts {
			if p.Currency() != currency.DOP {
				t.Fatalf("part %d of %d in %d has currency %v", i, m, n, p.Currency())
			}
			v := p.Minor()
			sum.Add(sum, big.NewInt(v))
			lo, hi = min(lo, v), max(hi, v)
			if v != 0 && (v < 0) != (m < 0) {
				t.Fatalf("part %d = %d has not the sign of %d", i, v, m)
			}
			// uint64 holds |math.MinInt64|, which an int64 cannot.
			mag := uint64(v)
			if v < 0 {
				mag = -uint64(v)
			}
			if i > 0 && mag > prev {
				t.Fatalf("part %d = %d is larger than an earlier part of %d in %d: %v", i, v, m, n, minorsOf(parts))
			}
			prev = mag
		}
		if sum.Cmp(big.NewInt(m)) != 0 {
			t.Fatalf("parts of %d in %d sum to %v", m, n, sum)
		}
		if new(big.Int).Sub(big.NewInt(hi), big.NewInt(lo)).Cmp(big.NewInt(1)) > 0 {
			t.Fatalf("parts of %d in %d differ by more than 1: %v", m, n, minorsOf(parts))
		}
	})
}

// everyCurrency is each currency in the table, in numeric order, for a fuzz target to pick from.
func everyCurrency() []currency.Currency {
	var all []currency.Currency
	for n := 1; n <= 999; n++ {
		if c, err := currency.FromNumeric(n); err == nil {
			all = append(all, c)
		}
	}
	return all
}

func FuzzParseAmount(f *testing.F) {
	for _, seed := range []string{
		"", "0", "-0", "0.00", "1500.25", "1500.2", "-0.05", "007.50", "1500.", ".5", "+1", "1e3", " 1", "1 ",
		"1,500", "-", "--1", "1.2.3", "１", "1.234", "92233720368547758.07", "92233720368547758.08",
		"-92233720368547758.08", "-92233720368547758.09", "99999999999999999999", "s3cr3t", "\x00", "\xff",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, give string) {
		got, err := currency.ParseAmount(give, currency.DOP)
		wantMinor, wantOK := oracleDOP(give)
		if err != nil {
			if got != (currency.Amount{}) || !fault.Is(err, currency.ErrInvalidAmount) {
				t.Fatalf("ParseAmount(%.40q) = %v, %v, want the zero Amount and ErrInvalidAmount", give, got, err)
			}
			if wantOK {
				t.Fatalf("ParseAmount(%.40q) refused a text whose value is %v minor units", give, wantMinor)
			}
			return
		}
		if !wantOK || got.Minor() != wantMinor.Int64() || got.Currency() != currency.DOP {
			t.Fatalf("ParseAmount(%.40q) = %v, the oracle says %v, %v", give, got, wantMinor, wantOK)
		}
		text, ok := got.AppendMajor(nil)
		if !ok {
			t.Fatalf("ParseAmount(%.40q) = %v, but AppendMajor refuses it", give, got)
		}
		back, err := currency.ParseAmount(string(text), currency.DOP)
		if err != nil || back != got {
			t.Fatalf("ParseAmount(%.40q) = %v, whose text %q reads back as %v, %v", give, got, text, back, err)
		}
	})
}

// oracleDOP is ParseAmount's rule for DOP (two digits) written a second way, so that a mistake in the
// code under test is not repeated here: the shape is checked byte by byte with no shared helper, and
// the value is computed with math/big. It reports false for a text ParseAmount must refuse: a bad
// shape, more than two fraction digits, or a value outside int64.
func oracleDOP(text string) (*big.Int, bool) {
	rest, neg := text, false
	if strings.HasPrefix(rest, "-") {
		rest, neg = rest[1:], true
	}
	whole, fraction, hasPoint := strings.Cut(rest, ".")
	allDigits := func(s string) bool {
		for i := 0; i < len(s); i++ {
			if !strings.ContainsRune("0123456789", rune(s[i])) {
				return false
			}
		}
		return true
	}
	if whole == "" || !allDigits(whole) || !allDigits(fraction) || (hasPoint && (fraction == "" || len(fraction) > 2)) {
		return nil, false
	}
	digits := whole + (fraction + "00")[:2]
	value, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, false
	}
	if neg {
		value.Neg(value)
	}
	return value, value.IsInt64()
}

// The text of any valid Amount reads back as the same Amount, in every currency that has minor units,
// and its JSON does in every currency.
func FuzzAmountText(f *testing.F) {
	for _, seed := range []struct {
		m int64
		i uint16
	}{
		{0, 0}, {1, 1}, {-1, 2}, {150025, 3}, {math.MaxInt64, 4}, {math.MinInt64, 5}, {-5, 60}, {12345, 100},
	} {
		f.Add(seed.m, seed.i)
	}
	all := everyCurrency()
	f.Fuzz(func(t *testing.T, m int64, i uint16) {
		c := all[int(i)%len(all)]
		a := amount(t, m, c)
		if text, ok := a.AppendMajor(nil); ok {
			if _, has := c.MinorUnits(); !has {
				t.Fatalf("AppendMajor(%d %v) = %q, true, want false: no minor units", m, c, text)
			}
			back, err := currency.ParseAmount(string(text), c)
			if err != nil || back != a {
				t.Fatalf("ParseAmount(%q, %v) = %v, %v, want %v", text, c, back, err, a)
			}
		} else if _, has := c.MinorUnits(); has {
			t.Fatalf("AppendMajor(%d %v) = false, want the text", m, c)
		}
		wire, err := json.Marshal(a)
		if err != nil {
			t.Fatalf("Marshal(%d %v) error = %v", m, c, err)
		}
		var back currency.Amount
		if err := json.Unmarshal(wire, &back); err != nil || back != a {
			t.Fatalf("Unmarshal(%s) = %v, %v, want %v", wire, back, err, a)
		}
	})
}

func FuzzAmountUnmarshalJSON(f *testing.F) {
	for _, seed := range []string{
		``, `null`, `{}`, `{"amountMinor":150025,"currency":"DOP"}`, `{"amountMinor":5,"currency":"dop"}`,
		`{"amountMinor":9223372036854775808,"currency":"DOP"}`, `{"amountMinor":1.5,"currency":"DOP"}`,
		`{"amountMinor":5}`, `{"currency":"DOP"}`, `{"amountMinor":5,"currency":"XYZ","x":1}`, `[1]`, `"x"`,
		`{"amountMinor":5,"currency":"DOP"} x`, `{"amountMinor":-9223372036854775808,"currency":"BGN"}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, give []byte) {
		preset := amount(t, 7, currency.USD)
		got := preset
		if err := got.UnmarshalJSON(give); err != nil {
			if got != preset {
				t.Fatalf("UnmarshalJSON(%.40q) = %v after an error, want %v, unchanged", give, got, preset)
			}
			return
		}
		if got == preset {
			return // null: a no-op
		}
		if !got.Valid() {
			t.Fatalf("UnmarshalJSON(%.40q) accepted and gave the zero Amount", give)
		}
		wire, err := got.MarshalJSON()
		if err != nil {
			t.Fatalf("MarshalJSON(%v) error = %v", got, err)
		}
		var back currency.Amount
		if err := back.UnmarshalJSON(wire); err != nil || back != got {
			t.Fatalf("UnmarshalJSON(%s) = %v, %v, want %v", wire, back, err, got)
		}
	})
}
