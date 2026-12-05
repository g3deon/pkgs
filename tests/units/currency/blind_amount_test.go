package currency_test

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

// Blind tests of Amount, written from `go doc -all` only.

var blindAmtAllKinds = []fault.Code{
	fault.NotFound, fault.InvalidArgument, fault.AlreadyExists, fault.Unauthenticated,
	fault.PermissionDenied, fault.FailedPrecondition, fault.ResourceExhausted, fault.Canceled,
	fault.DeadlineExceeded, fault.Unavailable, fault.Unimplemented, fault.Internal, fault.Aborted,
}

var blindAmtPairKey = regexp.MustCompile(` [A-Za-z]+=`)

// blindAmtPairs reads a fault's pairs from its text, "<number> <message> k=v k=v", where a value
// may hold spaces but never "=".
func blindAmtPairs(err error) map[string]string {
	text := err.Error()
	locs := blindAmtPairKey.FindAllStringIndex(text, -1)
	pairs := make(map[string]string, len(locs))
	for i, l := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		pairs[text[l[0]+1:l[1]-1]] = text[l[1]:end]
	}
	return pairs
}

// blindAmtCheckFault checks that err is the fault code, outermost, with exactly the pairs given.
func blindAmtCheckFault(t *testing.T, err error, code fault.Code, pairs map[string]string) {
	t.Helper()
	if err == nil {
		t.Errorf("error = nil, want %v", code)
		return
	}
	if got := fault.CodeOf(err); got != code {
		t.Errorf("CodeOf(%q) = %v, want %v", err, got, code)
		return
	}
	if !fault.Is(err, code) {
		t.Errorf("fault.Is(%q, %v) = false", err, code)
	}
	if !strings.HasPrefix(err.Error(), code.String()) {
		t.Errorf("error text %q does not start with %q", err, code.String())
	}
	got := blindAmtPairs(err)
	if len(got) != len(pairs) {
		t.Errorf("pairs of %q = %v, want %v", err, got, pairs)
		return
	}
	for k, v := range pairs {
		if got[k] != v {
			t.Errorf("pair %s of %q = %q, want %q", k, err, got[k], v)
		}
	}
}

func blindAmtNotFault(t *testing.T, err error) {
	t.Helper()
	for _, k := range blindAmtAllKinds {
		if fault.Is(err, k) {
			t.Errorf("fault.Is(%q, %v) = true, want an encoding/json error", err, k)
		}
	}
}

func blindAmtMust(t *testing.T, minor int64, c currency.Currency) currency.Amount {
	t.Helper()
	a, err := currency.NewAmount(minor, c)
	if err != nil {
		t.Fatalf("NewAmount(%d, %v) = %v", minor, c, err)
	}
	return a
}

func blindAmtMajor(a currency.Amount) string {
	b, ok := a.AppendMajor(nil)
	if !ok {
		return "<false>"
	}
	return string(b)
}

func blindAmtFits(x *big.Int) bool {
	return x.IsInt64()
}

// ---------------------------------------------------------------------------------------------
// Construction, the zero Amount, accessors.

func TestBlindAmtNewAmountAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveMin  int64
		giveCur  currency.Currency
		wantSign int
	}{
		{"DOP", 150025, currency.DOP, 1},
		{"zero DOP", 0, currency.DOP, 0},
		{"negative refund", -500, currency.DOP, -1},
		{"MaxInt64", math.MaxInt64, currency.USD, 1},
		{"MinInt64", math.MinInt64, currency.USD, -1},
		{"JPY", 1500, currency.JPY, 1},
		{"no minor units XAU", 7, currency.XAU, 1},
		{"no minor units XDR", -7, currency.XDR, -1},
		{"withdrawn BGN", 150025, currency.BGN, 1},
		{"withdrawn ADP", 1, currency.ADP, 1},
		{"reassigned XCG", 1, currency.XCG, 1},
		{"testing XTS", 1, currency.XTS, 1},
		{"XXX", 1, currency.XXX, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, err := currency.NewAmount(tt.giveMin, tt.giveCur)
			if err != nil {
				t.Fatalf("NewAmount = %v", err)
			}
			if !a.Valid() {
				t.Errorf("Valid = false")
			}
			if a == (currency.Amount{}) {
				t.Errorf("a == Amount{}, want a valid Amount")
			}
			if a.Minor() != tt.giveMin {
				t.Errorf("Minor = %d, want %d", a.Minor(), tt.giveMin)
			}
			if a.Currency() != tt.giveCur {
				t.Errorf("Currency = %v, want %v", a.Currency(), tt.giveCur)
			}
			if a.Sign() != tt.wantSign {
				t.Errorf("Sign = %d, want %d", a.Sign(), tt.wantSign)
			}
		})
	}
}

func TestBlindAmtNewAmountRefusesInvalidCurrency(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveCur currency.Currency
		wantNum string
	}{
		{"zero currency", 0, "0"},
		{"unassigned 1", currency.Currency(1), "1"},
		{"above 999", currency.Currency(1000), "1000"},
		{"max uint16", currency.Currency(math.MaxUint16), "65535"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a, err := currency.NewAmount(42, tt.giveCur)
			blindAmtCheckFault(t, err, currency.ErrInvalidValue, map[string]string{"numericCode": tt.wantNum})
			if a != (currency.Amount{}) {
				t.Errorf("NewAmount on error = %v, want the zero Amount", a)
			}
		})
	}
}

func TestBlindAmtZeroAmount(t *testing.T) {
	t.Parallel()
	var z currency.Amount
	if z.Valid() {
		t.Errorf("zero Valid = true")
	}
	if z.Currency() != currency.Currency(0) {
		t.Errorf("zero Currency = %v", z.Currency())
	}
	if z.Minor() != 0 {
		t.Errorf("zero Minor = %d", z.Minor())
	}
	if z.Sign() != 0 {
		t.Errorf("zero Sign = %d", z.Sign())
	}
	if z.SameCurrency(z) {
		t.Errorf("zero SameCurrency(zero) = true")
	}
	if got := z.String(); got != "0 minor units of Currency(0)" {
		t.Errorf("zero String = %q", got)
	}
	dop0 := blindAmtMust(t, 0, currency.DOP)
	if dop0 == z {
		t.Errorf("DOP 0.00 == Amount{}, want different")
	}
	if dop0.Sign() != 0 {
		t.Errorf("DOP 0.00 Sign = %d", dop0.Sign())
	}
}

func TestBlindAmtShape(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(currency.Amount{}); got != 16 {
		t.Errorf("Sizeof(Amount) = %d, want 16", got)
	}
	var a any = currency.Amount{}
	if _, ok := a.(interface{ IsZero() bool }); ok {
		t.Errorf("Amount has IsZero, the doc says it has none")
	}
	if _, ok := a.(driver.Valuer); ok {
		t.Errorf("Amount is a driver.Valuer, the doc says it is not")
	}
	var p any = &currency.Amount{}
	if _, ok := p.(sql.Scanner); ok {
		t.Errorf("*Amount is a sql.Scanner, the doc says it is not")
	}
	if _, ok := p.(interface{ IsZero() bool }); ok {
		t.Errorf("*Amount has IsZero")
	}
}

func TestBlindAmtEquality(t *testing.T) {
	t.Parallel()
	a := blindAmtMust(t, 5, currency.DOP)
	tests := []struct {
		name string
		give currency.Amount
		want bool
	}{
		{"same", blindAmtMust(t, 5, currency.DOP), true},
		{"other minor", blindAmtMust(t, 6, currency.DOP), false},
		{"other currency", blindAmtMust(t, 5, currency.USD), false},
		{"zero", currency.Amount{}, false},
	}
	for _, tt := range tests {
		if got := a == tt.give; got != tt.want {
			t.Errorf("%s: == is %v, want %v", tt.name, got, tt.want)
		}
	}
	m := map[currency.Amount]int{a: 1}
	if m[blindAmtMust(t, 5, currency.DOP)] != 1 {
		t.Errorf("Amount does not work as a map key")
	}
}

func TestBlindAmtSameCurrency(t *testing.T) {
	t.Parallel()
	dop := blindAmtMust(t, 1, currency.DOP)
	tests := []struct {
		name  string
		giveA currency.Amount
		giveB currency.Amount
		want  bool
	}{
		{"same currency", dop, blindAmtMust(t, -9, currency.DOP), true},
		{"itself", dop, dop, true},
		{"other currency", dop, blindAmtMust(t, 1, currency.USD), false},
		{"zero on the right", dop, currency.Amount{}, false},
		{"zero on the left", currency.Amount{}, dop, false},
		{"zero both", currency.Amount{}, currency.Amount{}, false},
		{"withdrawn", blindAmtMust(t, 1, currency.BGN), blindAmtMust(t, 2, currency.BGN), true},
	}
	for _, tt := range tests {
		if got := tt.giveA.SameCurrency(tt.giveB); got != tt.want {
			t.Errorf("%s: SameCurrency = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestBlindAmtSign(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give int64
		want int
	}{
		{math.MinInt64, -1}, {-1, -1}, {0, 0}, {1, 1}, {math.MaxInt64, 1},
	}
	for _, tt := range tests {
		if got := blindAmtMust(t, tt.give, currency.DOP).Sign(); got != tt.want {
			t.Errorf("Sign(%d) = %d, want %d", tt.give, got, tt.want)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Arithmetic.

func TestBlindAmtAddSubLimits(t *testing.T) {
	t.Parallel()
	const maxI, minI = math.MaxInt64, math.MinInt64
	pairs := [][2]int64{
		{maxI, 1}, {maxI, 0}, {maxI, -1}, {minI, -1}, {minI, 0}, {minI, 1},
		{maxI, maxI}, {minI, minI}, {maxI, minI}, {minI, maxI},
		{0, minI}, {0, maxI}, {-1, minI}, {-1, maxI}, {1, minI}, {1, maxI},
		{maxI / 2, maxI/2 + 1}, {maxI / 2, maxI/2 + 2}, {minI / 2, minI / 2}, {minI / 2, minI/2 - 1},
		{150025, -150025}, {0, 0},
	}
	for _, p := range pairs {
		x, y := p[0], p[1]
		a := blindAmtMust(t, x, currency.DOP)
		b := blindAmtMust(t, y, currency.DOP)
		for _, op := range []string{"Add", "Sub"} {
			t.Run(fmt.Sprintf("%s(%d,%d)", op, x, y), func(t *testing.T) {
				var got currency.Amount
				var err error
				want := new(big.Int)
				if op == "Add" {
					got, err = a.Add(b)
					want.Add(big.NewInt(x), big.NewInt(y))
				} else {
					got, err = a.Sub(b)
					want.Sub(big.NewInt(x), big.NewInt(y))
				}
				if !blindAmtFits(want) {
					blindAmtCheckFault(t, err, currency.ErrOverflow, map[string]string{"operation": op})
					return
				}
				if err != nil {
					t.Fatalf("%s = %v, want %s", op, err, want)
				}
				if got != blindAmtMust(t, want.Int64(), currency.DOP) {
					t.Errorf("%s = %v (%d), want %s", op, got, got.Minor(), want)
				}
			})
		}
	}
}

func TestBlindAmtMismatchBeforeOverflow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveA    currency.Amount
		giveB    currency.Amount
		wantCur  string
		wantOthr string
	}{
		{"DOP max + JPY 1", blindAmtMust(t, math.MaxInt64, currency.DOP), blindAmtMust(t, 1, currency.JPY), "DOP", "JPY"},
		{"JPY min + DOP min", blindAmtMust(t, math.MinInt64, currency.JPY), blindAmtMust(t, math.MinInt64, currency.DOP), "JPY", "DOP"},
		{"withdrawn BGN + XAU", blindAmtMust(t, math.MaxInt64, currency.BGN), blindAmtMust(t, math.MaxInt64, currency.XAU), "BGN", "XAU"},
		{"small values", blindAmtMust(t, 1, currency.USD), blindAmtMust(t, 1, currency.EUR), "USD", "EUR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// Ambiguous: the doc names the pairs `currency`, `otherCurrency`; the receiver's code is
			// read as `currency` and the argument's as `otherCurrency`.
			want := map[string]string{"currency": tt.wantCur, "otherCurrency": tt.wantOthr}
			_, err := tt.giveA.Add(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrCurrencyMismatch, want)
			_, err = tt.giveA.Sub(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrCurrencyMismatch, want)
			_, err = tt.giveA.Compare(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrCurrencyMismatch, want)
		})
	}
}

func TestBlindAmtZeroOperand(t *testing.T) {
	t.Parallel()
	dop := blindAmtMust(t, math.MaxInt64, currency.DOP)
	var z currency.Amount
	tests := []struct {
		name  string
		giveA currency.Amount
		giveB currency.Amount
	}{
		{"zero right", dop, z},
		{"zero left", z, dop},
		{"zero both", z, z},
	}
	want := map[string]string{"numericCode": "0"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := tt.giveA.Add(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrInvalidValue, want)
			_, err = tt.giveA.Sub(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrInvalidValue, want)
			_, err = tt.giveA.Compare(tt.giveB)
			blindAmtCheckFault(t, err, currency.ErrInvalidValue, want)
		})
	}
}

func TestBlindAmtCompare(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveA, giveB int64
		want         int
	}{
		{1, 2, -1}, {2, 1, 1}, {5, 5, 0},
		{math.MinInt64, math.MaxInt64, -1}, {math.MaxInt64, math.MinInt64, 1},
		{math.MinInt64, math.MinInt64, 0}, {-1, 0, -1}, {0, -1, 1},
		{math.MinInt64, 1, -1}, {1, math.MinInt64, 1},
	}
	for _, tt := range tests {
		got, err := blindAmtMust(t, tt.giveA, currency.DOP).Compare(blindAmtMust(t, tt.giveB, currency.DOP))
		if err != nil || got != tt.want {
			t.Errorf("Compare(%d,%d) = %d, %v; want %d", tt.giveA, tt.giveB, got, err, tt.want)
		}
	}
}

func TestBlindAmtAddKeepsCurrency(t *testing.T) {
	t.Parallel()
	for _, c := range []currency.Currency{currency.XAU, currency.BGN, currency.JPY} {
		got, err := blindAmtMust(t, 3, c).Sub(blindAmtMust(t, 5, c))
		if err != nil || got != blindAmtMust(t, -2, c) {
			t.Errorf("%v: 3 - 5 = %v, %v", c, got, err)
		}
	}
}

func TestBlindAmtFaultCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		code     fault.Code
		wantNum  int
		wantKind fault.Code
		wantMsg  string
		wantExp  bool
	}{
		{currency.ErrUnknownCurrency, 90301, fault.InvalidArgument, "Unknown currency", true},
		{currency.ErrInvalidValue, 90302, fault.Internal, "The currency value is not a known currency", false},
		{currency.ErrInvalidStored, 90303, fault.Internal, "The stored currency is invalid", false},
		{currency.ErrCurrencyMismatch, 90304, fault.InvalidArgument, "The amounts are in different currencies", true},
		{currency.ErrOverflow, 90305, fault.InvalidArgument, "The amount is out of range", true},
		{currency.ErrInvalidAmount, 90306, fault.InvalidArgument, "Invalid amount", true},
	}
	for _, tt := range tests {
		if tt.code.Number() != tt.wantNum || tt.code.Kind() != tt.wantKind ||
			tt.code.Message() != tt.wantMsg || tt.code.Expected() != tt.wantExp {
			t.Errorf("%d: got number %d kind %v message %q expected %v",
				tt.wantNum, tt.code.Number(), tt.code.Kind(), tt.code.Message(), tt.code.Expected())
		}
	}
	_, err := blindAmtMust(t, math.MaxInt64, currency.DOP).Add(blindAmtMust(t, 1, currency.DOP))
	if !fault.Expected(err) || !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("overflow: Expected = %v, Is(InvalidArgument) = %v", fault.Expected(err), fault.Is(err, fault.InvalidArgument))
	}
	_, err = currency.Amount{}.Add(currency.Amount{})
	if fault.Expected(err) || !fault.Is(err, fault.Internal) {
		t.Errorf("zero: Expected = %v, Is(Internal) = %v", fault.Expected(err), fault.Is(err, fault.Internal))
	}
}

// ---------------------------------------------------------------------------------------------
// Split.

func blindAmtCheckSplit(t *testing.T, a currency.Amount, n int) {
	t.Helper()
	parts := a.Split(n)
	if len(parts) != n {
		t.Fatalf("Split(%d) of %d: %d parts", n, a.Minor(), len(parts))
	}
	sum := new(big.Int)
	q := a.Minor() / int64(n)
	r := a.Minor() % int64(n)
	extra := r
	if extra < 0 {
		extra = -extra
	}
	unit := int64(a.Sign())
	for i, p := range parts {
		if p.Currency() != a.Currency() {
			t.Errorf("part %d currency %v, want %v", i, p.Currency(), a.Currency())
		}
		want := q
		if int64(i) < extra {
			want = q + unit
		}
		if p.Minor() != want {
			t.Errorf("Split(%d) of %d: part %d = %d, want %d", n, a.Minor(), i, p.Minor(), want)
		}
		sum.Add(sum, big.NewInt(p.Minor()))
	}
	if sum.Cmp(big.NewInt(a.Minor())) != 0 {
		t.Errorf("Split(%d) of %d sums to %s", n, a.Minor(), sum)
	}
}

func TestBlindAmtSplit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveMinor int64
		giveN     int
	}{
		{100, 3}, {-100, 3}, {100, 1}, {-100, 1}, {0, 4}, {2, 5}, {-2, 5}, {1, 1000},
		{math.MaxInt64, 1}, {math.MinInt64, 1}, {math.MaxInt64, 2}, {math.MinInt64, 2},
		{math.MaxInt64, 3}, {math.MinInt64, 3}, {math.MinInt64, 7}, {math.MaxInt64, 7},
		{math.MinInt64 + 1, 2}, {math.MaxInt64, math.MaxInt16},
		{150025, 4}, {-150025, 4}, {7, 7}, {-7, 7}, {6, 7}, {-6, 7},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d/%d", tt.giveMinor, tt.giveN), func(t *testing.T) {
			t.Parallel()
			blindAmtCheckSplit(t, blindAmtMust(t, tt.giveMinor, currency.DOP), tt.giveN)
		})
	}
}

func TestBlindAmtSplitDocExample(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give string
		want []string
	}{
		{"1.00", []string{"0.34", "0.33", "0.33"}},
		{"-1.00", []string{"-0.34", "-0.33", "-0.33"}},
	}
	for _, tt := range tests {
		a, err := currency.ParseAmount(tt.give, currency.DOP)
		if err != nil {
			t.Fatalf("ParseAmount(%q) = %v", tt.give, err)
		}
		var got []string
		for _, p := range a.Split(3) {
			got = append(got, blindAmtMajor(p))
		}
		if strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("DOP %s in 3 = %v, want %v", tt.give, got, tt.want)
		}
	}
}

func TestBlindAmtSplitZero(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 3, 10} {
		parts := currency.Amount{}.Split(n)
		if len(parts) != n {
			t.Errorf("zero Split(%d): %d parts", n, len(parts))
			continue
		}
		for i, p := range parts {
			if p != (currency.Amount{}) {
				t.Errorf("zero Split(%d) part %d = %v", n, i, p)
			}
		}
	}
}

func TestBlindAmtSplitPanics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		giveA currency.Amount
		giveN int
	}{
		{"zero n", blindAmtMust(t, 100, currency.DOP), 0},
		{"negative n", blindAmtMust(t, 100, currency.DOP), -1},
		{"MinInt n", blindAmtMust(t, 100, currency.DOP), math.MinInt},
		// Ambiguous: "it panics when n is below 1" read as holding for the zero Amount too.
		{"zero Amount, zero n", currency.Amount{}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if recover() == nil {
					t.Errorf("Split(%d) did not panic", tt.giveN)
				}
			}()
			_ = tt.giveA.Split(tt.giveN)
		})
	}
}

// ---------------------------------------------------------------------------------------------
// ParseAmount.

func TestBlindAmtParseAmountAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give     string
		giveCur  currency.Currency
		wantMin  int64
		wantNote string
	}{
		{"1500.25", currency.DOP, 150025, ""},
		{"1500.2", currency.DOP, 150020, "padded"},
		{"1500", currency.DOP, 150000, ""},
		{"0", currency.DOP, 0, ""},
		{"0.05", currency.DOP, 5, ""},
		{"-0.05", currency.DOP, -5, ""},
		{"-1500.25", currency.DOP, -150025, ""},
		{"0.5", currency.DOP, 50, ""},
		{"007", currency.DOP, 700, "leading zeros are digits"},
		{"-0", currency.DOP, 0, "minus zero"},
		{"-0.00", currency.DOP, 0, "minus zero"},
		{"92233720368547758.07", currency.DOP, math.MaxInt64, "max"},
		{"-92233720368547758.08", currency.DOP, math.MinInt64, "min"},
		{"92233720368547758", currency.DOP, 9223372036854775800, ""},
		{"1500", currency.JPY, 1500, ""},
		{"-1500", currency.JPY, -1500, ""},
		{"9223372036854775807", currency.JPY, math.MaxInt64, "max"},
		{"-9223372036854775808", currency.JPY, math.MinInt64, "min"},
		// Ambiguous: leading zeros never overflow, so a long run of them is still a number.
		{"000000000000000000000000000001.5", currency.DOP, 150, "many leading zeros"},
	}
	for _, tt := range tests {
		t.Run(tt.giveCur.String()+" "+tt.give, func(t *testing.T) {
			t.Parallel()
			a, err := currency.ParseAmount(tt.give, tt.giveCur)
			if err != nil {
				t.Fatalf("ParseAmount(%q) = %v", tt.give, err)
			}
			if a != blindAmtMust(t, tt.wantMin, tt.giveCur) {
				t.Errorf("ParseAmount(%q) = %d %v, want %d", tt.give, a.Minor(), a.Currency(), tt.wantMin)
			}
		})
	}
}

func TestBlindAmtParseAmountRefuses(t *testing.T) {
	t.Parallel()
	const (
		empty   = "Empty"
		notNum  = "Not a decimal number"
		tooMany = "Too many decimals"
		rng     = "Out of range"
	)
	tests := []struct {
		give       string
		giveCur    currency.Currency
		wantReason string
	}{
		{"", currency.DOP, empty},
		{"-", currency.DOP, notNum},
		{"+1", currency.DOP, notNum},
		{" 1", currency.DOP, notNum},
		{"1 ", currency.DOP, notNum},
		{"1,000", currency.DOP, notNum},
		{"1_000", currency.DOP, notNum},
		{"1'000", currency.DOP, notNum},
		{"1e3", currency.DOP, notNum},
		{"1E3", currency.DOP, notNum},
		{"1.5e2", currency.DOP, notNum},
		{".5", currency.DOP, notNum},
		{"-.5", currency.DOP, notNum},
		{"1.", currency.DOP, notNum},
		{"1..2", currency.DOP, notNum},
		{"1.2.3", currency.DOP, notNum},
		{"--1", currency.DOP, notNum},
		{"-+1", currency.DOP, notNum},
		{"1-", currency.DOP, notNum},
		{"0x10", currency.DOP, notNum},
		{"NaN", currency.DOP, notNum},
		{"Inf", currency.DOP, notNum},
		{"١٢", currency.DOP, notNum},
		{"１２", currency.DOP, notNum},
		{"1,5", currency.DOP, notNum},
		{"1.2x", currency.DOP, notNum},
		{"1.234x", currency.DOP, notNum},
		{"1.23456789x", currency.DOP, notNum},
		{"$1", currency.DOP, notNum},
		{"1\x00", currency.DOP, notNum},
		{"1.234", currency.DOP, tooMany},
		{"0.001", currency.DOP, tooMany},
		{"-1.999", currency.DOP, tooMany},
		{"1.000", currency.DOP, tooMany},
		{"92233720368547758.08", currency.DOP, rng},
		{"-92233720368547758.09", currency.DOP, rng},
		{"92233720368547759", currency.DOP, rng},
		{"9223372036854775808", currency.JPY, rng},
		{"-9223372036854775809", currency.JPY, rng},
		{"99999999999999999999", currency.DOP, rng},
		{"99999999999999999999x", currency.DOP, rng},
		{"99999999999999999999x", currency.JPY, rng},
		{"-99999999999999999999.x", currency.DOP, rng},
		{"99999999999999999999.999", currency.DOP, rng},
	}
	for _, tt := range tests {
		t.Run(tt.giveCur.String()+" "+strconv.Quote(tt.give), func(t *testing.T) {
			t.Parallel()
			_, err := currency.ParseAmount(tt.give, tt.giveCur)
			want := map[string]string{"reason": tt.wantReason}
			if tt.wantReason == tooMany {
				want["minorUnits"] = "2"
			}
			blindAmtCheckFault(t, err, currency.ErrInvalidAmount, want)
			if err != nil && len(tt.give) >= 3 && strings.Contains(err.Error(), tt.give) {
				t.Errorf("error %q holds the text given", err)
			}
		})
	}
}

func TestBlindAmtParseAmountJPYDecimals(t *testing.T) {
	t.Parallel()
	// Ambiguous: JPY has 0 minor units, so "1.5" has the shape of a number with too many
	// decimals; only the code is asserted, and the reason must be a documented one.
	for _, give := range []string{"1.5", "1.0", "1."} {
		_, err := currency.ParseAmount(give, currency.JPY)
		if fault.CodeOf(err) != currency.ErrInvalidAmount {
			t.Errorf("ParseAmount(%q, JPY) = %v, want 90306", give, err)
			continue
		}
		r := blindAmtPairs(err)["reason"]
		if r != "Too many decimals" && r != "Not a decimal number" {
			t.Errorf("ParseAmount(%q, JPY) reason %q", give, r)
		}
		if r == "Too many decimals" && blindAmtPairs(err)["minorUnits"] != "0" {
			t.Errorf("ParseAmount(%q, JPY) = %v, want minorUnits=0", give, err)
		}
	}
}

func TestBlindAmtParseAmountMinorUnitsPair(t *testing.T) {
	t.Parallel()
	// The minor units of currencies other than DOP and JPY are read from MinorUnits, not assumed.
	for _, c := range []currency.Currency{currency.BHD, currency.KWD, currency.USD, currency.EUR, currency.CLF} {
		mu, ok := c.MinorUnits()
		if !ok {
			continue
		}
		text := "1." + strings.Repeat("1", mu+1)
		_, err := currency.ParseAmount(text, c)
		blindAmtCheckFault(t, err, currency.ErrInvalidAmount,
			map[string]string{"reason": "Too many decimals", "minorUnits": strconv.Itoa(mu)})
		if mu == 0 {
			continue
		}
		text = "1." + strings.Repeat("1", mu)
		a, err := currency.ParseAmount(text, c)
		if err != nil {
			t.Errorf("%v ParseAmount(%q) = %v", c, text, err)
			continue
		}
		want, _ := strconv.ParseInt("1"+strings.Repeat("1", mu), 10, 64)
		if a.Minor() != want {
			t.Errorf("%v ParseAmount(%q) = %d, want %d", c, text, a.Minor(), want)
		}
		if got := blindAmtMajor(a); got != text {
			t.Errorf("%v AppendMajor = %q, want %q", c, got, text)
		}
	}
}

func TestBlindAmtParseAmountNoMinorUnits(t *testing.T) {
	t.Parallel()
	for _, c := range []currency.Currency{currency.XAU, currency.XDR, currency.BGN, currency.ADP} {
		_, err := currency.ParseAmount("1", c)
		blindAmtCheckFault(t, err, currency.ErrInvalidAmount, map[string]string{"reason": "No minor units"})
		// Ambiguous: which refusal an empty or malformed text gets for such a currency.
		for _, give := range []string{"", "x", "1.5"} {
			if _, err := currency.ParseAmount(give, c); fault.CodeOf(err) != currency.ErrInvalidAmount {
				t.Errorf("%v ParseAmount(%q) = %v, want 90306", c, give, err)
			}
		}
	}
}

func TestBlindAmtParseAmountInvalidCurrency(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give    string
		giveCur currency.Currency
		wantNum string
	}{
		{"1500.25", 0, "0"},
		{"1", currency.Currency(1000), "1000"},
		// Ambiguous: an invalid currency read as checked before the text.
		{"", 0, "0"},
		{"garbage", currency.Currency(1), "1"},
	}
	for _, tt := range tests {
		a, err := currency.ParseAmount(tt.give, tt.giveCur)
		blindAmtCheckFault(t, err, currency.ErrInvalidValue, map[string]string{"numericCode": tt.wantNum})
		if a.Valid() {
			t.Errorf("ParseAmount(%q, %d) built a valid Amount %v", tt.give, tt.giveCur, a)
		}
	}
}

func TestBlindAmtParseAmountHugeText(t *testing.T) {
	t.Parallel()
	huge := strings.Repeat("9", 1<<20) + "x"
	_, err := currency.ParseAmount(huge, currency.DOP)
	blindAmtCheckFault(t, err, currency.ErrInvalidAmount, map[string]string{"reason": "Out of range"})
	if err != nil && len(err.Error()) > 200 {
		t.Errorf("error text is %d bytes long", len(err.Error()))
	}
	neg := "-" + huge
	_, err = currency.ParseAmount(neg, currency.JPY)
	blindAmtCheckFault(t, err, currency.ErrInvalidAmount, map[string]string{"reason": "Out of range"})
}

func TestBlindAmtParseAmountNoTextInFault(t *testing.T) {
	t.Parallel()
	for _, give := range []string{"secret-1500", "1500.25zz", "12.345", "123456789012345678901234", "ÿÿÿ", "<script>"} {
		_, err := currency.ParseAmount(give, currency.DOP)
		if err == nil {
			t.Errorf("ParseAmount(%q) = nil error", give)
			continue
		}
		if strings.Contains(err.Error(), give) {
			t.Errorf("error %q holds the text %q", err, give)
		}
		for k := range blindAmtPairs(err) {
			if k != "reason" && k != "minorUnits" {
				t.Errorf("unexpected pair %q in %q", k, err)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------------
// AppendMajor and String.

func TestBlindAmtAppendMajor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveMin int64
		giveCur currency.Currency
		want    string
	}{
		{150025, currency.DOP, "1500.25"},
		{-5, currency.DOP, "-0.05"},
		{5, currency.DOP, "0.05"},
		{0, currency.DOP, "0.00"},
		{-150025, currency.DOP, "-1500.25"},
		{100, currency.DOP, "1.00"},
		{150020, currency.DOP, "1500.20"},
		{math.MaxInt64, currency.DOP, "92233720368547758.07"},
		{math.MinInt64, currency.DOP, "-92233720368547758.08"},
		{1500, currency.JPY, "1500"},
		{0, currency.JPY, "0"},
		{-1, currency.JPY, "-1"},
		{math.MinInt64, currency.JPY, "-9223372036854775808"},
		{math.MaxInt64, currency.JPY, "9223372036854775807"},
	}
	for _, tt := range tests {
		a := blindAmtMust(t, tt.giveMin, tt.giveCur)
		got, ok := a.AppendMajor([]byte("x="))
		if !ok || string(got) != "x="+tt.want {
			t.Errorf("AppendMajor(%d %v) = %q, %v; want %q", tt.giveMin, tt.giveCur, got, ok, "x="+tt.want)
		}
		if s := a.String(); s != tt.want+" "+tt.giveCur.Code() {
			t.Errorf("String(%d %v) = %q", tt.giveMin, tt.giveCur, s)
		}
	}
}

func TestBlindAmtAppendMajorFalse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       currency.Amount
		wantString string
	}{
		{"zero", currency.Amount{}, "0 minor units of Currency(0)"},
		{"XAU", blindAmtMust(t, 150025, currency.XAU), "150025 minor units of XAU"},
		{"withdrawn BGN", blindAmtMust(t, 150025, currency.BGN), "150025 minor units of BGN"},
		{"XDR negative", blindAmtMust(t, -5, currency.XDR), "-5 minor units of XDR"},
		{"withdrawn min", blindAmtMust(t, math.MinInt64, currency.ADP), "-9223372036854775808 minor units of ADP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			buf := make([]byte, 3, 32)
			copy(buf, "abc")
			got, ok := tt.give.AppendMajor(buf)
			if ok {
				t.Errorf("AppendMajor ok = true")
			}
			if string(got) != "abc" || len(got) != 3 {
				t.Errorf("AppendMajor changed b: %q", got)
			}
			got, ok = tt.give.AppendMajor(nil)
			if ok || len(got) != 0 {
				t.Errorf("AppendMajor(nil) = %q, %v", got, ok)
			}
			if s := tt.give.String(); s != tt.wantString {
				t.Errorf("String = %q, want %q", s, tt.wantString)
			}
			if s := fmt.Sprint(tt.give); s != tt.wantString {
				t.Errorf("fmt.Sprint = %q, want %q", s, tt.wantString)
			}
		})
	}
}

func TestBlindAmtAppendMajorAllocs(t *testing.T) {
	a := blindAmtMust(t, math.MinInt64, currency.DOP)
	buf := make([]byte, 0, 64)
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = a.AppendMajor(buf[:0])
	})
	if allocs != 0 {
		t.Errorf("AppendMajor with room allocates %v times", allocs)
	}
}

// ---------------------------------------------------------------------------------------------
// The examples in the documentation.

func TestBlindAmtDocExamples(t *testing.T) {
	t.Parallel()
	t.Run("ExampleNewAmount", func(t *testing.T) {
		var minor int64 = 150025
		var cur currency.Currency
		_ = cur.Scan(int64(214))
		a, err := currency.NewAmount(minor, cur)
		if got := fmt.Sprintln(a, err); got != "1500.25 DOP <nil>\n" {
			t.Errorf("got %q", got)
		}
	})
	t.Run("ParseAmount 1500.25", func(t *testing.T) {
		a, err := currency.ParseAmount("1500.25", currency.DOP)
		if err != nil || a.Minor() != 150025 || a.String() != "1500.25 DOP" {
			t.Errorf("got %v %d %v", a, a.Minor(), err)
		}
	})
	t.Run("JSON", func(t *testing.T) {
		b, err := json.Marshal(blindAmtMust(t, 150025, currency.DOP))
		if err != nil || string(b) != `{"amountMinor":150025,"currency":"DOP"}` {
			t.Errorf("got %s %v", b, err)
		}
	})
	t.Run("usage Parse", func(t *testing.T) {
		_, err := currency.Parse("US")
		if got := fmt.Sprintln(err); got != "90301 Unknown currency reason=Not three letters\n" {
			t.Errorf("got %q", got)
		}
	})
}

// ---------------------------------------------------------------------------------------------
// JSON.

func TestBlindAmtMarshalJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveMin int64
		giveCur currency.Currency
		want    string
	}{
		{150025, currency.DOP, `{"amountMinor":150025,"currency":"DOP"}`},
		{-5, currency.DOP, `{"amountMinor":-5,"currency":"DOP"}`},
		{0, currency.DOP, `{"amountMinor":0,"currency":"DOP"}`},
		{math.MaxInt64, currency.USD, `{"amountMinor":9223372036854775807,"currency":"USD"}`},
		{math.MinInt64, currency.USD, `{"amountMinor":-9223372036854775808,"currency":"USD"}`},
		{9007199254740993, currency.JPY, `{"amountMinor":9007199254740993,"currency":"JPY"}`},
		{5, currency.XAU, `{"amountMinor":5,"currency":"XAU"}`},
		{150025, currency.BGN, `{"amountMinor":150025,"currency":"BGN"}`},
	}
	for _, tt := range tests {
		a := blindAmtMust(t, tt.giveMin, tt.giveCur)
		got, err := a.MarshalJSON()
		if err != nil || string(got) != tt.want {
			t.Errorf("MarshalJSON = %s, %v; want %s", got, err, tt.want)
		}
		got, err = json.Marshal(struct {
			P currency.Amount `json:"premium"`
		}{a})
		if err != nil || string(got) != `{"premium":`+tt.want+`}` {
			t.Errorf("json.Marshal = %s, %v", got, err)
		}
		var back currency.Amount
		if err := json.Unmarshal([]byte(tt.want), &back); err != nil || back != a {
			t.Errorf("round trip of %s = %v, %v", tt.want, back, err)
		}
	}
}

func TestBlindAmtMarshalJSONZero(t *testing.T) {
	t.Parallel()
	got, err := currency.Amount{}.MarshalJSON()
	blindAmtCheckFault(t, err, currency.ErrInvalidValue, map[string]string{"numericCode": "0"})
	if len(got) != 0 {
		t.Errorf("MarshalJSON of zero wrote %q", got)
	}
	body, err := json.Marshal(struct {
		P currency.Amount `json:"premium"`
	}{})
	if err == nil || !fault.Is(err, currency.ErrInvalidValue) {
		t.Errorf("json.Marshal of a zero field = %s, %v; want 90302", body, err)
	}
}

func TestBlindAmtOmitZero(t *testing.T) {
	t.Parallel()
	type body struct {
		A currency.Amount  `json:"a,omitzero"`
		P *currency.Amount `json:"p,omitempty"`
	}
	got, err := json.Marshal(body{})
	if err != nil || string(got) != `{}` {
		t.Errorf("zero omitzero = %s, %v", got, err)
	}
	got, err = json.Marshal(body{A: blindAmtMust(t, 0, currency.DOP)})
	if err != nil || string(got) != `{"a":{"amountMinor":0,"currency":"DOP"}}` {
		t.Errorf("DOP 0.00 omitzero = %s, %v", got, err)
	}
}

func TestBlindAmtUnmarshalJSONAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		give    string
		wantMin int64
		wantCur currency.Currency
	}{
		{"canonical", `{"amountMinor":150025,"currency":"DOP"}`, 150025, currency.DOP},
		{"lowercase code", `{"amountMinor":150025,"currency":"dop"}`, 150025, currency.DOP},
		{"mixed case code", `{"amountMinor":1,"currency":"uSd"}`, 1, currency.USD},
		{"reversed order", `{"currency":"DOP","amountMinor":150025}`, 150025, currency.DOP},
		{"whitespace", " {\n\t\"amountMinor\" : 150025 ,\r\n \"currency\" : \"DOP\" }\n", 150025, currency.DOP},
		{"member names any case", `{"AMOUNTMINOR":7,"Currency":"DOP"}`, 7, currency.DOP},
		{"member names lower", `{"amountminor":7,"currency":"DOP"}`, 7, currency.DOP},
		{"negative", `{"amountMinor":-5,"currency":"DOP"}`, -5, currency.DOP},
		{"zero", `{"amountMinor":0,"currency":"DOP"}`, 0, currency.DOP},
		{"minus zero", `{"amountMinor":-0,"currency":"DOP"}`, 0, currency.DOP},
		{"2^53+1", `{"amountMinor":9007199254740993,"currency":"USD"}`, 9007199254740993, currency.USD},
		{"2^53+1 negative", `{"amountMinor":-9007199254740993,"currency":"USD"}`, -9007199254740993, currency.USD},
		{"max", `{"amountMinor":9223372036854775807,"currency":"USD"}`, math.MaxInt64, currency.USD},
		{"min", `{"amountMinor":-9223372036854775808,"currency":"USD"}`, math.MinInt64, currency.USD},
		{"near max odd", `{"amountMinor":9223372036854775805,"currency":"USD"}`, 9223372036854775805, currency.USD},
		{"duplicate amount, last wins", `{"amountMinor":1,"amountMinor":2,"currency":"DOP"}`, 2, currency.DOP},
		{"duplicate currency, last wins", `{"amountMinor":1,"currency":"USD","currency":"DOP"}`, 1, currency.DOP},
		{"duplicate in other case", `{"amountMinor":1,"AMOUNTMINOR":3,"currency":"DOP"}`, 3, currency.DOP},
		{"escaped code", `{"amountMinor":1,"currency":"DOP"}`, 1, currency.DOP},
		{"escaped member", `{"amountMinor":1,"currency":"DOP"}`, 1, currency.DOP},
		{"withdrawn", `{"amountMinor":1,"currency":"bgn"}`, 1, currency.BGN},
		{"no minor units", `{"amountMinor":1,"currency":"XAU"}`, 1, currency.XAU},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var a currency.Amount
			if err := a.UnmarshalJSON([]byte(tt.give)); err != nil {
				t.Fatalf("UnmarshalJSON = %v", err)
			}
			if a != blindAmtMust(t, tt.wantMin, tt.wantCur) {
				t.Errorf("got %d %v, want %d %v", a.Minor(), a.Currency(), tt.wantMin, tt.wantCur)
			}
			var outer struct {
				P currency.Amount `json:"premium"`
			}
			if err := json.Unmarshal([]byte(`{"premium":`+tt.give+`}`), &outer); err != nil || outer.P != a {
				t.Errorf("through encoding/json: %v, %v", outer.P, err)
			}
		})
	}
}

func TestBlindAmtUnmarshalJSONNull(t *testing.T) {
	t.Parallel()
	preset := blindAmtMust(t, 7, currency.USD)
	a := preset
	if err := a.UnmarshalJSON([]byte("null")); err != nil || a != preset {
		t.Errorf("null = %v, %v; want unchanged", a, err)
	}
	var outer struct {
		P currency.Amount `json:"premium"`
	}
	if err := json.Unmarshal([]byte(`{"premium":null}`), &outer); err != nil || outer.P != (currency.Amount{}) {
		t.Errorf("premium null = %v, %v", outer.P, err)
	}
	outer.P = preset
	if err := json.Unmarshal([]byte(`{"premium":null}`), &outer); err != nil || outer.P != preset {
		t.Errorf("premium null over a value = %v, %v", outer.P, err)
	}
}

func TestBlindAmtUnmarshalJSONFaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		give      string
		wantCode  fault.Code
		wantPairs map[string]string
		ambiguous bool
	}{
		{"missing amountMinor", `{"currency":"DOP"}`, currency.ErrInvalidAmount, map[string]string{"reason": "Missing amountMinor"}, false},
		{"missing currency", `{"amountMinor":150025}`, currency.ErrInvalidAmount, map[string]string{"reason": "Missing currency"}, false},
		// Ambiguous: which member an empty object reports missing.
		{"empty object", `{}`, currency.ErrInvalidAmount, nil, true},
		{"unknown currency", `{"amountMinor":1,"currency":"QZX"}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Not assigned"}, false},
		{"unknown lowercase", `{"amountMinor":1,"currency":"qzx"}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Not assigned"}, false},
		{"four letters", `{"amountMinor":1,"currency":"DOPP"}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Not three letters"}, false},
		{"digits", `{"amountMinor":1,"currency":"214"}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Not three letters"}, false},
		{"empty code", `{"amountMinor":1,"currency":""}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Empty"}, false},
		{"non-ASCII code", `{"amountMinor":1,"currency":"ÜSD"}`, currency.ErrUnknownCurrency, map[string]string{"reason": "Not three letters"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			preset := blindAmtMust(t, 7, currency.USD)
			a := preset
			err := a.UnmarshalJSON([]byte(tt.give))
			if tt.ambiguous {
				if fault.CodeOf(err) != tt.wantCode {
					t.Errorf("err = %v, want %v", err, tt.wantCode)
				} else if r := blindAmtPairs(err)["reason"]; r != "Missing amountMinor" && r != "Missing currency" {
					t.Errorf("reason = %q", r)
				}
			} else {
				blindAmtCheckFault(t, err, tt.wantCode, tt.wantPairs)
			}
			if a != preset {
				t.Errorf("*a = %v after a failure, want %v", a, preset)
			}
			if err != nil && (strings.Contains(err.Error(), "QZX") || strings.Contains(err.Error(), "qzx") ||
				strings.Contains(err.Error(), "DOPP") || strings.Contains(err.Error(), "ÜSD")) {
				t.Errorf("error %q holds the text given", err)
			}
			var outer struct {
				P currency.Amount `json:"premium"`
			}
			outer.P = preset
			err = json.Unmarshal([]byte(`{"premium":`+tt.give+`}`), &outer)
			if !fault.Is(err, tt.wantCode) {
				t.Errorf("through encoding/json = %v, want %v", err, tt.wantCode)
			}
			if outer.P != preset {
				t.Errorf("outer field = %v after a failure", outer.P)
			}
		})
	}
}

func TestBlindAmtUnmarshalJSONEncodingErrors(t *testing.T) {
	t.Parallel()
	const (
		syntax  = "syntax"
		typeErr = "type"
		unknown = "unknown"
	)
	tests := []struct {
		name string
		give string
		want string
	}{
		{"unknown member", `{"amountMinor":1,"currency":"DOP","note":"x"}`, unknown},
		{"typo member", `{"amountMinr":1,"currency":"DOP"}`, unknown},
		{"amount as string", `{"amountMinor":"150025","currency":"DOP"}`, typeErr},
		{"amount float", `{"amountMinor":1.5,"currency":"DOP"}`, typeErr},
		{"amount float zero frac", `{"amountMinor":1.0,"currency":"DOP"}`, typeErr},
		{"amount exponent", `{"amountMinor":1e2,"currency":"DOP"}`, typeErr},
		{"amount above int64", `{"amountMinor":9223372036854775808,"currency":"DOP"}`, typeErr},
		{"amount below int64", `{"amountMinor":-9223372036854775809,"currency":"DOP"}`, typeErr},
		{"amount huge", `{"amountMinor":99999999999999999999999,"currency":"DOP"}`, typeErr},
		{"amount bool", `{"amountMinor":true,"currency":"DOP"}`, typeErr},
		{"currency number", `{"amountMinor":1,"currency":214}`, typeErr},
		{"currency object", `{"amountMinor":1,"currency":{}}`, typeErr},
		{"array", `[1,"DOP"]`, typeErr},
		{"number", `150025`, typeErr},
		{"string", `"1500.25 DOP"`, typeErr},
		{"leading zero", `{"amountMinor":01,"currency":"DOP"}`, syntax},
		{"plus sign", `{"amountMinor":+1,"currency":"DOP"}`, syntax},
		{"truncated", `{"amountMinor":1,`, syntax},
		{"trailing garbage", `{"amountMinor":1,"currency":"DOP"}x`, syntax},
		{"trailing comma", `{"amountMinor":1,"currency":"DOP",}`, syntax},
		{"single quotes", `{'amountMinor':1,'currency':'DOP'}`, syntax},
		{"empty input", ``, syntax},
		{"unterminated string", `{"amountMinor":1,"currency":"DOP}`, syntax},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			preset := blindAmtMust(t, 7, currency.USD)
			a := preset
			err := a.UnmarshalJSON([]byte(tt.give))
			if err == nil {
				t.Fatalf("UnmarshalJSON(%s) = nil, got %v", tt.give, a)
			}
			if a != preset {
				t.Errorf("*a = %v after a failure", a)
			}
			blindAmtNotFault(t, err)
			switch tt.want {
			case syntax:
				var se *json.SyntaxError
				if !errors.As(err, &se) {
					t.Errorf("err = %T %v, want *json.SyntaxError", err, err)
				}
			case typeErr:
				var te *json.UnmarshalTypeError
				if !errors.As(err, &te) {
					t.Errorf("err = %T %v, want *json.UnmarshalTypeError", err, err)
					break
				}
				var o blindAmtOracle
				dec := json.NewDecoder(strings.NewReader(tt.give))
				dec.DisallowUnknownFields()
				var ote *json.UnmarshalTypeError
				if errors.As(dec.Decode(&o), &ote) && te.Field != ote.Field {
					t.Errorf("Field = %q, encoding/json names %q", te.Field, ote.Field)
				}
			case unknown:
				var se *json.SyntaxError
				var te *json.UnmarshalTypeError
				if errors.As(err, &se) || errors.As(err, &te) {
					t.Errorf("err = %T %v, want encoding/json's unknown field error", err, err)
				}
				if !strings.Contains(err.Error(), "unknown field") {
					t.Errorf("err = %v, want encoding/json's unknown field error", err)
				}
			}
		})
	}
}

func TestBlindAmtUnmarshalJSONFieldPath(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give string
		want string
	}{
		{`{"amountMinor":"x","currency":"DOP"}`, "premium.amountMinor"},
		{`{"amountMinor":9223372036854775808,"currency":"DOP"}`, "premium.amountMinor"},
		{`{"amountMinor":1.5,"currency":"DOP"}`, "premium.amountMinor"},
		{`{"amountMinor":1,"currency":214}`, "premium.currency"},
	}
	for _, tt := range tests {
		var outer struct {
			Premium currency.Amount `json:"premium"`
		}
		err := json.Unmarshal([]byte(`{"premium":`+tt.give+`}`), &outer)
		var te *json.UnmarshalTypeError
		if !errors.As(err, &te) {
			t.Errorf("%s: err = %T %v, want *json.UnmarshalTypeError", tt.give, err, err)
			continue
		}
		// edited: the "premium." prefix is added by the decoder that calls UnmarshalJSON, not by the
		// package (doc: "encoding/json's own errors, returned as they are"); json v2, the default since
		// Go 1.27, does not add it, so the path is the one the build setting gives (outer_path_*_test.go).
		want := tt.want
		if !outerDecoderPrefixes {
			want = strings.TrimPrefix(want, "premium.")
		}
		if !strings.Contains(err.Error(), want) || te.Field != want {
			t.Errorf("%s: err = %v, Field = %q, want it to name %s", tt.give, err, te.Field, want)
		}
	}
}

func TestBlindAmtUnmarshalJSONHalfValid(t *testing.T) {
	t.Parallel()
	// A valid amountMinor followed by a bad currency, and the other way round, must leave *a as
	// it was: "It sets *a only when both members are present and valid".
	for _, give := range []string{
		`{"amountMinor":42,"currency":"ZZZ"}`,
		`{"currency":"DOP","amountMinor":"x"}`,
		`{"amountMinor":42,"currency":"DOP","extra":1}`,
		`{"amountMinor":42}`,
		`{"currency":"DOP"}`,
	} {
		preset := blindAmtMust(t, 7, currency.USD)
		a := preset
		if err := a.UnmarshalJSON([]byte(give)); err == nil || a != preset {
			t.Errorf("UnmarshalJSON(%s) = %v, a = %v; want an error and *a unchanged", give, err, a)
		}
	}
}

func TestBlindAmtUnmarshalJSONAllocs(t *testing.T) {
	tests := []struct {
		name      string
		give      string
		ambiguous bool
	}{
		{"canonical", `{"amountMinor":150025,"currency":"DOP"}`, false},
		{"negative", `{"amountMinor":-5,"currency":"DOP"}`, false},
		{"min", `{"amountMinor":-9223372036854775808,"currency":"USD"}`, false},
		// Ambiguous: "the code in any case when read; a body of that shape is read without
		// allocating" read as including a lowercase code.
		{"lowercase code", `{"amountMinor":150025,"currency":"dop"}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(tt.give)
			var want currency.Amount
			if err := json.Unmarshal(body, &want); err != nil || !want.Valid() {
				t.Fatalf("Unmarshal(%s) = %v, %v", tt.give, want, err)
			}
			var a currency.Amount
			var err error
			allocs := testing.AllocsPerRun(100, func() {
				a = currency.Amount{}
				err = a.UnmarshalJSON(body)
			})
			if err != nil || a != want {
				t.Fatalf("UnmarshalJSON(%s) = %v, %v; want %v", tt.give, a, err, want)
			}
			if allocs != 0 {
				t.Errorf("UnmarshalJSON(%s) allocates %v times", tt.give, allocs)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// The case rule of Parse and UnmarshalText.

func TestBlindAmtCurrencyCase(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give       string
		want       currency.Currency
		wantReason string
	}{
		{"USD", currency.USD, ""},
		{"usd", currency.USD, ""},
		{"Usd", currency.USD, ""},
		{"uSd", currency.USD, ""},
		{"dOP", currency.DOP, ""},
		{"bgn", currency.BGN, ""},
		{"", 0, "Empty"},
		{"US", 0, "Not three letters"},
		{"USDD", 0, "Not three letters"},
		{"us1", 0, "Not three letters"},
		{"U$D", 0, "Not three letters"},
		{"usd ", 0, "Not three letters"},
		{" usd", 0, "Not three letters"},
		{"ÜSD", 0, "Not three letters"},
		{"KWD", 0, "Not three letters"}, // Kelvin sign folds to k in Unicode, not in ASCII.
		{"ſek", 0, "Not three letters"}, // long s folds to s in Unicode.
		{"u\x00d", 0, "Not three letters"},
		{"zzz", 0, "Not assigned"},
		{"ZZZ", 0, "Not assigned"},
	}
	for _, tt := range tests {
		t.Run(strconv.Quote(tt.give), func(t *testing.T) {
			t.Parallel()
			c, err := currency.Parse(tt.give)
			var ut currency.Currency = currency.EUR
			errT := ut.UnmarshalText([]byte(tt.give))
			if tt.wantReason == "" {
				if err != nil || c != tt.want {
					t.Errorf("Parse = %v, %v; want %v", c, err, tt.want)
				}
				if errT != nil || ut != tt.want {
					t.Errorf("UnmarshalText = %v, %v; want %v", ut, errT, tt.want)
				}
				if b, err := ut.MarshalText(); err != nil || string(b) != strings.ToUpper(tt.give) {
					t.Errorf("MarshalText = %q, %v", b, err)
				}
				return
			}
			blindAmtCheckFault(t, err, currency.ErrUnknownCurrency, map[string]string{"reason": tt.wantReason})
			blindAmtCheckFault(t, errT, currency.ErrUnknownCurrency, map[string]string{"reason": tt.wantReason})
			if ut != currency.EUR {
				t.Errorf("UnmarshalText changed *c to %v on a refusal", ut)
			}
			if len(tt.give) >= 3 && err != nil && strings.Contains(strings.ToUpper(err.Error()), strings.ToUpper(tt.give)) {
				t.Errorf("error %q holds the text given", err)
			}
		})
	}
}

func TestBlindAmtCurrencyJSONCase(t *testing.T) {
	t.Parallel()
	var v struct {
		C currency.Currency `json:"c"`
	}
	if err := json.Unmarshal([]byte(`{"c":"Usd"}`), &v); err != nil || v.C != currency.USD {
		t.Fatalf("Unmarshal = %v, %v", v.C, err)
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) != `{"c":"USD"}` {
		t.Errorf("Marshal = %s, %v", b, err)
	}
	v.C = currency.EUR
	err = json.Unmarshal([]byte(`{"c":840}`), &v)
	var te *json.UnmarshalTypeError
	if !errors.As(err, &te) {
		t.Errorf("number = %T %v, want *json.UnmarshalTypeError", err, err)
	}
	if v.C != currency.EUR {
		t.Errorf("number changed the currency to %v", v.C)
	}
}

// ---------------------------------------------------------------------------------------------
// Fuzz targets: the mandated run executes only their seeds, so every edge is a seed.

func FuzzBlindAmtArith(f *testing.F) {
	const maxI, minI = math.MaxInt64, math.MinInt64
	for _, p := range [][2]int64{
		{maxI, 1}, {minI, -1}, {maxI, minI}, {minI, maxI}, {0, minI}, {-1, minI}, {minI, minI},
		{maxI, maxI}, {1, 2}, {0, 0}, {-1, maxI}, {maxI / 2, maxI/2 + 1},
	} {
		f.Add(p[0], p[1])
	}
	f.Fuzz(func(t *testing.T, x, y int64) {
		a, _ := currency.NewAmount(x, currency.DOP)
		b, _ := currency.NewAmount(y, currency.DOP)
		sum := new(big.Int).Add(big.NewInt(x), big.NewInt(y))
		got, err := a.Add(b)
		if sum.IsInt64() {
			if err != nil || got.Minor() != sum.Int64() || got.Currency() != currency.DOP {
				t.Errorf("Add(%d,%d) = %v, %v", x, y, got, err)
			}
		} else if fault.CodeOf(err) != currency.ErrOverflow || blindAmtPairs(err)["operation"] != "Add" {
			t.Errorf("Add(%d,%d) = %v, %v; want 90305", x, y, got, err)
		}
		diff := new(big.Int).Sub(big.NewInt(x), big.NewInt(y))
		got, err = a.Sub(b)
		if diff.IsInt64() {
			if err != nil || got.Minor() != diff.Int64() || got.Currency() != currency.DOP {
				t.Errorf("Sub(%d,%d) = %v, %v", x, y, got, err)
			}
		} else if fault.CodeOf(err) != currency.ErrOverflow || blindAmtPairs(err)["operation"] != "Sub" {
			t.Errorf("Sub(%d,%d) = %v, %v; want 90305", x, y, got, err)
		}
		cmp, err := a.Compare(b)
		if want := big.NewInt(x).Cmp(big.NewInt(y)); err != nil || cmp != want {
			t.Errorf("Compare(%d,%d) = %d, %v; want %d", x, y, cmp, err, want)
		}
	})
}

func FuzzBlindAmtSplit(f *testing.F) {
	for _, s := range []struct {
		x int64
		n uint16
	}{
		{100, 3}, {-100, 3}, {math.MinInt64, 2}, {math.MinInt64, 3}, {math.MaxInt64, 3},
		{math.MaxInt64, 1}, {math.MinInt64, 1}, {1, 65535}, {-1, 2}, {0, 9},
	} {
		f.Add(s.x, s.n)
	}
	f.Fuzz(func(t *testing.T, x int64, n uint16) {
		if n == 0 {
			n = 1
		}
		blindAmtCheckSplit(t, blindAmtMust(t, x, currency.DOP), int(n))
	})
}

func FuzzBlindAmtMajorRoundTrip(f *testing.F) {
	for _, x := range []int64{0, 1, -1, 5, -5, 150025, math.MaxInt64, math.MinInt64, 100, -100, 99} {
		for i := range uint8(5) {
			f.Add(x, i)
		}
	}
	// Minor units are read from MinorUnits; only DOP's 2 and JPY's 0 are stated by the doc.
	pick := []currency.Currency{currency.DOP, currency.JPY, currency.BHD, currency.CLF, currency.KWD}
	f.Fuzz(func(t *testing.T, x int64, which uint8) {
		c := pick[int(which)%len(pick)]
		mu, ok := c.MinorUnits()
		if !ok {
			t.Skipf("%v has no minor units", c)
		}
		a := blindAmtMust(t, x, c)
		text, ok := a.AppendMajor(nil)
		if !ok {
			t.Fatalf("AppendMajor(%d %v) = false", x, c)
		}
		if mu > 0 {
			dot := bytes.IndexByte(text, '.')
			if dot < 0 || len(text)-dot-1 != mu {
				t.Errorf("AppendMajor(%d) = %q, want %d digits after the point", x, text, mu)
			}
		} else if bytes.IndexByte(text, '.') >= 0 {
			t.Errorf("AppendMajor(%d JPY) = %q has a point", x, text)
		}
		back, err := currency.ParseAmount(string(text), c)
		if err != nil || back != a {
			t.Errorf("ParseAmount(%q) = %v, %v; want %d", text, back, err, x)
		}
		if a.String() != string(text)+" "+c.Code() {
			t.Errorf("String = %q", a.String())
		}
	})
}

var (
	blindAmtShape    = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
	blindAmtMaxInt64 = big.NewInt(math.MaxInt64)
	blindAmtMinInt64 = big.NewInt(math.MinInt64)
)

// blindAmtRefParse is a reference reading of ParseAmount's grammar for a currency of mu digits.
// It returns the minor units, or the reason when the documentation fixes one ("" when it does not).
func blindAmtRefParse(s string, mu int) (int64, bool, string) {
	if s == "" {
		return 0, false, "Empty"
	}
	// The range is judged as the digits arrive, so a reason is fixed only while the digits read
	// before the first other character are few enough never to overflow.
	lead := strings.TrimLeft(strings.TrimPrefix(s, "-"), "0")
	digits := 0
	for _, ch := range []byte(lead) {
		if ch == '.' {
			continue
		}
		if ch < '0' || ch > '9' {
			break
		}
		digits++
	}
	short := digits <= 15
	if !blindAmtShape.MatchString(s) {
		if short && (mu > 0 || !strings.Contains(s, ".")) {
			return 0, false, "Not a decimal number"
		}
		return 0, false, ""
	}
	neg := strings.HasPrefix(s, "-")
	body := strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(body, ".")
	if len(frac) > mu {
		// Ambiguous: for a currency with no digits ("1.5" in JPY) the point itself may be the bad
		// shape, so no reason is fixed there.
		if short && mu > 0 {
			return 0, false, "Too many decimals"
		}
		return 0, false, ""
	}
	all := whole + frac + strings.Repeat("0", mu-len(frac))
	v, _ := new(big.Int).SetString(all, 10)
	if neg {
		v.Neg(v)
	}
	if v.Cmp(blindAmtMaxInt64) > 0 || v.Cmp(blindAmtMinInt64) < 0 {
		return 0, false, "Out of range"
	}
	return v.Int64(), true, ""
}

func FuzzBlindAmtParseAmount(f *testing.F) {
	for _, s := range []string{
		"", "-", "0", "-0", "1500.25", "1500.2", "1.234", "1.234x", "1.", ".5", "+1", " 1", "1e3",
		"92233720368547758.07", "92233720368547758.08", "-92233720368547758.08", "-92233720368547758.09",
		"99999999999999999999x", "9223372036854775807", "-9223372036854775808", "9223372036854775808",
		"007", "1,000", "١", "0.001", "1.00", "000000000000000000000000000001",
	} {
		f.Add(s, false)
		f.Add(s, true)
	}
	reasons := map[string]bool{
		"Empty": true, "Not a decimal number": true, "Too many decimals": true, "Out of range": true,
	}
	f.Fuzz(func(t *testing.T, s string, yen bool) {
		c, mu := currency.DOP, 2
		if yen {
			c, mu = currency.JPY, 0
		}
		got, err := currency.ParseAmount(s, c)
		want, ok, reason := blindAmtRefParse(s, mu)
		if ok {
			if err != nil || got.Minor() != want || got.Currency() != c {
				t.Errorf("ParseAmount(%q, %v) = %v, %v; want %d", s, c, got, err, want)
			}
			return
		}
		if err == nil {
			t.Fatalf("ParseAmount(%q, %v) = %v, want a refusal", s, c, got)
		}
		if fault.CodeOf(err) != currency.ErrInvalidAmount {
			t.Fatalf("ParseAmount(%q, %v) = %v, want 90306", s, c, err)
		}
		pairs := blindAmtPairs(err)
		if !reasons[pairs["reason"]] {
			t.Errorf("ParseAmount(%q) reason %q", s, pairs["reason"])
		}
		if reason != "" && pairs["reason"] != reason {
			t.Errorf("ParseAmount(%q, %v) reason %q, want %q", s, c, pairs["reason"], reason)
		}
		for k, v := range pairs {
			switch {
			case k == "reason":
			case k == "minorUnits" && pairs["reason"] == "Too many decimals" && v == strconv.Itoa(mu):
			default:
				t.Errorf("ParseAmount(%q) pair %s=%q", s, k, v)
			}
		}
		if !strings.HasPrefix(err.Error(), currency.ErrInvalidAmount.String()) {
			t.Errorf("error %q", err)
		}
	})
}

// blindAmtOracle decodes the body with encoding/json alone, as the documentation says the
// package does for anything off its fast path.
type blindAmtOracle struct {
	AmountMinor *int64             `json:"amountMinor"`
	Currency    *currency.Currency `json:"currency"`
}

func FuzzBlindAmtUnmarshalJSON(f *testing.F) {
	for _, s := range []string{
		`{"amountMinor":150025,"currency":"DOP"}`, `{"currency":"dop","amountMinor":-5}`,
		`{"amountMinor":9223372036854775807,"currency":"USD"}`, `{"amountMinor":9223372036854775808,"currency":"USD"}`,
		`{"amountMinor":01,"currency":"DOP"}`, `{"amountMinor":1.5,"currency":"DOP"}`, `{"AmountMinor":1,"CURRENCY":"usd"}`,
		`{"amountMinor":1,"amountMinor":2,"currency":"DOP"}`, `{"amountMinor":1}`, `{"currency":"DOP"}`, `{}`,
		`{"amountMinor":1,"currency":"DOP","x":0}`, `{"amountMinor":1,"currency":"DOP"}`, `[]`, `1`, `"x"`,
		`{"amountMinor":1,"currency":"ZZZ"}`, `{"amountMinor":1,"currency":214}`, `{"amountMinor":1e2,"currency":"DOP"}`,
		`{"amountMinor":-0,"currency":"DOP"}`, `{"amountMinor":1,"currency":"DOP"} `, `{"amountMinor":1,"currency":"DOP"}x`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if bytes.Contains(b, []byte("null")) {
			return // a null member is left out of the oracle: the doc does not say what it means.
		}
		preset := blindAmtMust(t, 7, currency.EUR)
		a := preset
		err := a.UnmarshalJSON(b)
		if !json.Valid(b) {
			if err == nil {
				t.Fatalf("UnmarshalJSON(%q) = nil for invalid JSON, got %v", b, a)
			}
			if a != preset {
				t.Errorf("*a changed on a failure")
			}
			return
		}
		var o blindAmtOracle
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		oerr := dec.Decode(&o)
		switch {
		case oerr != nil:
			if err == nil {
				t.Errorf("UnmarshalJSON(%q) = %v, encoding/json refuses it: %v", b, a, oerr)
			}
			if fault.Is(oerr, currency.ErrUnknownCurrency) && fault.CodeOf(err) != currency.ErrUnknownCurrency {
				t.Errorf("UnmarshalJSON(%q) = %v, want 90301 as encoding/json gives %v", b, err, oerr)
			}
			var ote *json.UnmarshalTypeError
			var te *json.UnmarshalTypeError
			if errors.As(oerr, &ote) && !errors.As(err, &te) {
				t.Errorf("UnmarshalJSON(%q) = %T %v, want *json.UnmarshalTypeError", b, err, err)
			}
		case o.AmountMinor == nil || o.Currency == nil:
			if fault.CodeOf(err) != currency.ErrInvalidAmount {
				t.Errorf("UnmarshalJSON(%q) = %v, want 90306 for a missing member", b, err)
			}
		default:
			if err != nil {
				t.Fatalf("UnmarshalJSON(%q) = %v, encoding/json reads it", b, err)
			}
			if a.Minor() != *o.AmountMinor || a.Currency() != *o.Currency {
				t.Errorf("UnmarshalJSON(%q) = %d %v, want %d %v", b, a.Minor(), a.Currency(), *o.AmountMinor, *o.Currency)
			}
			return
		}
		if a != preset {
			t.Errorf("UnmarshalJSON(%q) changed *a to %v on a failure", b, a)
		}
	})
}

func FuzzBlindAmtJSONRoundTrip(f *testing.F) {
	for _, x := range []int64{0, 1, -1, math.MaxInt64, math.MinInt64, 1 << 53, 1<<53 + 1, -(1<<53 + 1)} {
		f.Add(x, uint16(214))
		f.Add(x, uint16(959))
		f.Add(x, uint16(975))
	}
	f.Fuzz(func(t *testing.T, x int64, code uint16) {
		c := currency.Currency(code)
		a, err := currency.NewAmount(x, c)
		if !c.Valid() {
			if fault.CodeOf(err) != currency.ErrInvalidValue || a != (currency.Amount{}) {
				t.Errorf("NewAmount(%d, %d) = %v, %v; want 90302", x, code, a, err)
			}
			return
		}
		b, err := json.Marshal(a)
		want := `{"amountMinor":` + strconv.FormatInt(x, 10) + `,"currency":"` + c.Code() + `"}`
		if err != nil || string(b) != want {
			t.Fatalf("Marshal = %s, %v; want %s", b, err, want)
		}
		var back currency.Amount
		lower := bytes.Replace(b, []byte(c.Code()), []byte(strings.ToLower(c.Code())), 1)
		if err := json.Unmarshal(lower, &back); err != nil || back != a {
			t.Errorf("Unmarshal(%s) = %v, %v", lower, back, err)
		}
	})
}

func FuzzBlindAmtCurrencyCase(f *testing.F) {
	for _, s := range []string{"usd", "USD", "Usd", "dOp", "zzz", "us", "usdd", "", "KWD", "U$D", "bgn"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := currency.Parse(s)
		three := len(s) == 3
		for i := 0; three && i < 3; i++ {
			ch := s[i] | 0x20
			three = ch >= 'a' && ch <= 'z'
		}
		if !three {
			want := "Not three letters"
			if s == "" {
				want = "Empty"
			}
			if fault.CodeOf(err) != currency.ErrUnknownCurrency || blindAmtPairs(err)["reason"] != want {
				t.Errorf("Parse(%q) = %v, %v; want reason %q", s, c, err, want)
			}
			return
		}
		up, uerr := currency.Parse(strings.ToUpper(s))
		if c != up || (err == nil) != (uerr == nil) {
			t.Errorf("Parse(%q) = %v, %v; Parse(upper) = %v, %v", s, c, err, up, uerr)
		}
		if err == nil && c.Code() != strings.ToUpper(s) {
			t.Errorf("Parse(%q).Code() = %q", s, c.Code())
		}
		var ut currency.Currency
		if terr := ut.UnmarshalText([]byte(s)); ut != c || (terr == nil) != (err == nil) {
			t.Errorf("UnmarshalText(%q) = %v, %v; Parse = %v, %v", s, ut, terr, c, err)
		}
	})
}
