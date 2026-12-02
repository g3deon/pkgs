package currency_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strconv"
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

// referenceUnmarshalJSON is Amount.UnmarshalJSON as it was before its fast path: a null check, a
// validity check, an inner decoder that refuses unknown members, and the two presence checks. The
// method must answer exactly as this does, whatever path it takes. It is written with the public API
// only, and its two faults are the ones the method returns.
func referenceUnmarshalJSON(b []byte, a *currency.Amount) error {
	// bytes.TrimSpace would also trim \v, \f, U+0085 and U+00A0, which are not JSON whitespace.
	if bytes.Equal(bytes.Trim(b, " \t\n\r"), []byte("null")) {
		return nil
	}
	if !json.Valid(b) {
		return json.Unmarshal(b, new(any))
	}
	// Named as the method's own type, because encoding/json's type errors print the struct's name.
	type amountJSON struct {
		AmountMinor *int64             `json:"amountMinor"`
		Currency    *currency.Currency `json:"currency"`
	}
	var in amountJSON
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	switch {
	case in.AmountMinor == nil:
		return fault.New(currency.ErrInvalidAmount, "reason", "Missing amountMinor")
	case in.Currency == nil:
		return fault.New(currency.ErrInvalidAmount, "reason", "Missing currency")
	}
	got, err := currency.NewAmount(*in.AmountMinor, *in.Currency)
	if err != nil {
		return err
	}
	*a = got
	return nil
}

// sameError reports whether two errors are the same answer: both nil, or the same text, the same fault
// code and the same kind of encoding/json error with the same field.
func sameError(a, b error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	// The reference lives in package currency_test, and a type error prints the type's package.
	text := func(err error) string { return strings.ReplaceAll(err.Error(), "currency_test.", "currency.") }
	if text(a) != text(b) || fault.CodeOf(a) != fault.CodeOf(b) {
		return false
	}
	var ta, tb *json.UnmarshalTypeError
	if errors.As(a, &ta) != errors.As(b, &tb) {
		return false
	}
	return ta == nil || (ta.Field == tb.Field && ta.Value == tb.Value && ta.Offset == tb.Offset)
}

// jsonBodySeeds are the canonical bodies and every way of leaving the canonical shape that the fast
// path must hand to the slow one.
var jsonBodySeeds = []string{
	``, `null`, ` null `, "\vnull", "\fnull", "null\v", "\u00a0null", "\u0085null", " \t\n\rnull \t\n\r", "nul", "nullx", `{}`, `{"amountMinor":150025,"currency":"DOP"}`, `{"currency":"DOP","amountMinor":150025}`,
	" \t\r\n{ \"amountMinor\" \t:\r\n150025 , \"currency\"\n: \"DOP\" }\n ", `{"amountMinor":5,"currency":"dop"}`,
	`{"amountMinor":9223372036854775807,"currency":"USD"}`, `{"amountMinor":-9223372036854775808,"currency":"USD"}`,
	`{"amountMinor":9223372036854775808,"currency":"USD"}`, `{"amountMinor":-9223372036854775809,"currency":"USD"}`,
	`{"amountMinor":9007199254740993,"currency":"DOP"}`, `{"amountMinor":-9007199254740993,"currency":"DOP"}`,
	`{"amountMinor":-0,"currency":"DOP"}`, `{"amountMinor":0,"currency":"DOP"}`, `{"amountMinor":007,"currency":"DOP"}`,
	`{"amountMinor":-,"currency":"DOP"}`, `{"amountMinor":+5,"currency":"DOP"}`, `{"amountMinor":1.0,"currency":"DOP"}`,
	`{"amountMinor":1e3,"currency":"DOP"}`, `{"amountMinor":1E3,"currency":"DOP"}`, `{"amountMinor":"5","currency":"DOP"}`,
	`{"amountMinor":5,"currency":"D\u004fP"}`, `{"amountMinor":5,"currency":"DO\\P"}`, `{"amountMinor":5,"currency":"D\"P"}`,
	`{"amountMinor":5,"currency":"DOP\n"}`, "{\"amountMinor\":5,\"currency\":\"D\x00P\"}", `{"amountMinor":5,"currency":"XYZ"}`,
	`{"amountMinor":5,"currency":""}`, `{"amountMinor":5,"currency":214}`, `{"amountMinor":5,"currency":null}`,
	`{"amountMinor":null,"currency":"DOP"}`, `{"amountMinor":5}`, `{"currency":"DOP"}`,
	`{"amountMinor":1,"amountMinor":2}`, `{"currency":"DOP","currency":"USD"}`,
	`{"amountMinor":1,"amountMinor":2,"currency":"DOP"}`, `{"amountMinor":1,"currency":"DOP","currency":"USD"}`,
	`{"AMOUNTMINOR":5,"CURRENCY":"DOP"}`, `{"amountminor":5,"currency":"DOP"}`, `{"amount\u004dinor":5,"currency":"DOP"}`,
	`{"amountMinor":5,"currency":"DOP","x":1}`, `{"amountMinor":5,"x":1}`, `{"x":1,"amountMinor":5,"currency":"DOP"}`,
	`{"amountMinor":5,"currency":"DOP"} x`, `{"amountMinor":5,"currency":"DOP"}{}`, `{"amountMinor":5,"currency":"DOP"`,
	`{"amountMinor":5,"currency":"DOP",}`, `{"amountMinor":5 "currency":"DOP"}`, `{"amountMinor":5,,"currency":"DOP"}`,
	`{amountMinor:5,"currency":"DOP"}`, `[1]`, `"x"`, `1`, `[]`, `true`, `{"amountMinor":5,"currency":"DOP"}}`,
	"\v{\"amountMinor\":5,\"currency\":\"DOP\"}", "{\"amountMinor\":5,\"currency\":\"DOP\"}\x00",
	"{\"amountMinor\":5,\"currency\":\"D\xc3\x96P\"}", `{"amountMinor":5,"currency":"DOP"}  `,
}

// FuzzAmountUnmarshalJSONFastPath compares the method with referenceUnmarshalJSON for every input: the
// same Amount, the same error text, the same fault code and the same encoding/json error. The fast path
// that reads the canonical body by hand must never answer differently from the slow one, whichever it
// takes, and a failure must leave the Amount as it was.
func FuzzAmountUnmarshalJSONFastPath(f *testing.F) {
	for _, seed := range jsonBodySeeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, give []byte) {
		preset := amount(t, 7, currency.USD)
		got, want := preset, preset
		gotErr, wantErr := got.UnmarshalJSON(give), referenceUnmarshalJSON(give, &want)
		if got != want || !sameError(gotErr, wantErr) {
			t.Fatalf("UnmarshalJSON(%.60q) = %v, %v; the slow path gives %v, %v", give, got, gotErr, want, wantErr)
		}
	})
}

// FuzzAmountUnmarshalJSONCanonical builds a canonical body from its parts, in either order and with
// JSON whitespace between the tokens: it must read as exactly the Amount that NewAmount builds, and as
// the reference does.
func FuzzAmountUnmarshalJSONCanonical(f *testing.F) {
	for _, seed := range []struct {
		m     int64
		i     uint16
		order bool
		ws    uint8
		lower bool
	}{
		{150025, 0, false, 0, false}, {0, 3, true, 1, true}, {math.MaxInt64, 7, false, 2, false},
		{math.MinInt64, 9, true, 3, true}, {9007199254740993, 4, false, 4, true},
		{-9007199254740993, 5, true, 5, false}, {-1, 6, false, 255, true}, {5, 8, true, 0, true},
	} {
		f.Add(seed.m, seed.i, seed.order, seed.ws, seed.lower)
	}
	all := everyCurrency()
	spaces := [4]string{"", " ", "\t\n", "\r \t"}
	f.Fuzz(func(t *testing.T, m int64, i uint16, order bool, ws uint8, lower bool) {
		c := all[int(i)%len(all)]
		sp := func(k uint) string { return spaces[(ws>>(2*(k%4)))&3] }
		minor := sp(0) + `"amountMinor"` + sp(1) + ":" + sp(2) + strconv.FormatInt(m, 10) + sp(3)
		cur := sp(1) + `"currency"` + sp(2) + ":" + sp(3) + `"` + c.Code() + `"` + sp(0)
		if lower { // the lowercase spelling, which Parse reads as the same currency
			cur = strings.ToLower(cur)
		}
		first, second := minor, cur
		if order {
			first, second = cur, minor
		}
		body := sp(2) + "{" + first + "," + second + "}" + sp(1)
		want := amount(t, m, c)
		var got currency.Amount
		if err := got.UnmarshalJSON([]byte(body)); err != nil || got != want {
			t.Fatalf("UnmarshalJSON(%q) = %v, %v, want %v", body, got, err, want)
		}
		ref := currency.Amount{}
		if err := referenceUnmarshalJSON([]byte(body), &ref); err != nil || ref != want {
			t.Fatalf("the reference read %q as %v, %v, want %v", body, ref, err, want)
		}
	})
}
