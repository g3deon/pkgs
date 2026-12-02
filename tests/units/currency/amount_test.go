package currency_test

import (
	"math"
	"math/big"
	"slices"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

// amount builds a valid Amount for a test that is not about construction.
func amount(t testing.TB, minor int64, c currency.Currency) currency.Amount {
	t.Helper()
	a, err := currency.NewAmount(minor, c)
	if err != nil {
		t.Fatalf("NewAmount(%d, %v) error = %v", minor, c, err)
	}
	return a
}

func minorsOf(parts []currency.Amount) []int64 {
	minors := make([]int64, len(parts))
	for i, p := range parts {
		minors[i] = p.Minor()
	}
	return minors
}

func TestNewAmount(t *testing.T) {
	t.Parallel()

	t.Run("holds the minor units and the currency", func(t *testing.T) {
		t.Parallel()
		got, err := currency.NewAmount(150025, currency.DOP)
		if err != nil {
			t.Fatalf("NewAmount(150025, DOP) error = %v", err)
		}
		if got.Minor() != 150025 || got.Currency() != currency.DOP || !got.Valid() {
			t.Errorf("NewAmount(150025, DOP) = %d %v valid=%v, want 150025 DOP true", got.Minor(), got.Currency(), got.Valid())
		}
	})

	t.Run("accepts every int64 and every currency in the table", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			giveMinor int64
			giveCur   currency.Currency
		}{
			{"MinInt64", math.MinInt64, currency.DOP},
			{"MaxInt64", math.MaxInt64, currency.DOP},
			{"withdrawn BGN", 5, currency.BGN},
			{"no minor units XAU", 5, currency.XAU},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := currency.NewAmount(tt.giveMinor, tt.giveCur)
				if err != nil {
					t.Fatalf("NewAmount(%d, %v) error = %v", tt.giveMinor, tt.giveCur, err)
				}
				if got.Minor() != tt.giveMinor || got.Currency() != tt.giveCur || !got.Valid() {
					t.Errorf("NewAmount(%d, %v) = %d %v valid=%v", tt.giveMinor, tt.giveCur, got.Minor(), got.Currency(), got.Valid())
				}
			})
		}
	})

	t.Run("refuses a currency that is not valid", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			give     currency.Currency
			wantText string
		}{
			{"zero value", 0, "90302 The currency value is not a known currency numericCode=0"},
			{"not assigned", 1, "90302 The currency value is not a known currency numericCode=1"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := currency.NewAmount(5, tt.give)
				checkInvalidValue(t, "NewAmount", err, tt.wantText)
				if got != (currency.Amount{}) {
					t.Errorf("NewAmount(5, %v) = %v, want the zero Amount with an error", tt.give, got)
				}
			})
		}
	})
}

// TestAmount_Zero has one subtest per row of the design's "The zero Amount" table. MarshalJSON,
// AppendMajor and String belong to the text file.
func TestAmount_Zero(t *testing.T) {
	t.Parallel()
	var zero currency.Amount
	dop1 := amount(t, 1, currency.DOP)
	const wantText = "90302 The currency value is not a known currency numericCode=0"

	t.Run("Valid, Minor, Sign and Currency", func(t *testing.T) {
		t.Parallel()
		if zero.Valid() {
			t.Error("Amount{}.Valid() = true, want false")
		}
		if got := zero.Minor(); got != 0 {
			t.Errorf("Amount{}.Minor() = %d, want 0", got)
		}
		if got := zero.Sign(); got != 0 {
			t.Errorf("Amount{}.Sign() = %d, want 0", got)
		}
		if got := zero.Currency(); got != 0 {
			t.Errorf("Amount{}.Currency() = %v, want Currency(0)", got)
		}
	})

	t.Run("SameCurrency is false for every operand", func(t *testing.T) {
		t.Parallel()
		if zero.SameCurrency(zero) {
			t.Error("Amount{}.SameCurrency(Amount{}) = true, want false")
		}
		if zero.SameCurrency(dop1) {
			t.Error("Amount{}.SameCurrency(DOP 1) = true, want false")
		}
		if dop1.SameCurrency(zero) {
			t.Error("DOP 1.SameCurrency(Amount{}) = true, want false")
		}
	})

	t.Run("Add, Sub and Compare refuse a zero operand on either side", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			give func() (currency.Amount, int, error)
		}{
			{"Add zero left", func() (currency.Amount, int, error) { a, err := zero.Add(dop1); return a, 0, err }},
			{"Add zero right", func() (currency.Amount, int, error) { a, err := dop1.Add(zero); return a, 0, err }},
			{"Add both zero", func() (currency.Amount, int, error) { a, err := zero.Add(zero); return a, 0, err }},
			{"Sub zero left", func() (currency.Amount, int, error) { a, err := zero.Sub(dop1); return a, 0, err }},
			{"Sub zero right", func() (currency.Amount, int, error) { a, err := dop1.Sub(zero); return a, 0, err }},
			{"Compare zero left", func() (currency.Amount, int, error) { n, err := zero.Compare(dop1); return currency.Amount{}, n, err }},
			{"Compare zero right", func() (currency.Amount, int, error) { n, err := dop1.Compare(zero); return currency.Amount{}, n, err }},
			{"Compare both zero", func() (currency.Amount, int, error) { n, err := zero.Compare(zero); return currency.Amount{}, n, err }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				a, n, err := tt.give()
				checkInvalidValue(t, tt.name, err, wantText)
				if a != (currency.Amount{}) || n != 0 {
					t.Errorf("%s = %v, %d, want the zero results with an error", tt.name, a, n)
				}
			})
		}
	})

	t.Run("Split gives n zero Amounts", func(t *testing.T) {
		t.Parallel()
		got := zero.Split(3)
		if len(got) != 3 {
			t.Fatalf("Amount{}.Split(3) has %d parts, want 3", len(got))
		}
		for i, p := range got {
			if p != (currency.Amount{}) {
				t.Errorf("part %d = %v, want the zero Amount", i, p)
			}
		}
	})

	t.Run("equals the zero Amount with ==", func(t *testing.T) {
		t.Parallel()
		if zero != (currency.Amount{}) {
			t.Error("Amount{} != Amount{}")
		}
	})
}

func TestAmount_Equality(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		giveA currency.Amount
		giveB currency.Amount
		want  bool
	}{
		{"same minor units and currency", amount(t, 5, currency.DOP), amount(t, 5, currency.DOP), true},
		{"same minor units, other currency", amount(t, 5, currency.DOP), amount(t, 5, currency.USD), false},
		{"DOP 0 is not the zero Amount", amount(t, 0, currency.DOP), currency.Amount{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.giveA == tt.giveB; got != tt.want {
				t.Errorf("%v == %v is %v, want %v", tt.giveA, tt.giveB, got, tt.want)
			}
		})
	}
}

func TestAmount_Sign(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveMinor int64
		want      int
	}{
		{"negative", -3, -1},
		{"zero", 0, 0},
		{"positive", 7, 1},
		{"MinInt64", math.MinInt64, -1},
		{"MaxInt64", math.MaxInt64, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := amount(t, tt.giveMinor, currency.DOP).Sign(); got != tt.want {
				t.Errorf("Sign() of %d = %d, want %d", tt.giveMinor, got, tt.want)
			}
		})
	}
}

func TestAmount_AddSub(t *testing.T) {
	t.Parallel()
	const (
		outOfRangeAdd = "90305 The amount is out of range operation=Add"
		outOfRangeSub = "90305 The amount is out of range operation=Sub"
	)
	tests := []struct {
		name      string
		giveA     currency.Amount
		giveB     currency.Amount
		sub       bool
		wantMinor int64
		wantCur   currency.Currency
		wantFault fault.Code
		wantText  string
	}{
		{name: "Add", giveA: amount(t, 150, currency.DOP), giveB: amount(t, 25, currency.DOP), wantMinor: 175, wantCur: currency.DOP},
		{name: "Sub to a negative", giveA: amount(t, 150, currency.DOP), giveB: amount(t, 175, currency.DOP), sub: true, wantMinor: -25, wantCur: currency.DOP},
		{name: "Add past MaxInt64", giveA: amount(t, math.MaxInt64, currency.DOP), giveB: amount(t, 1, currency.DOP), wantFault: currency.ErrOverflow, wantText: outOfRangeAdd},
		{name: "Add past MinInt64", giveA: amount(t, math.MinInt64, currency.DOP), giveB: amount(t, -1, currency.DOP), wantFault: currency.ErrOverflow, wantText: outOfRangeAdd},
		{name: "Sub past MinInt64", giveA: amount(t, math.MinInt64, currency.DOP), giveB: amount(t, 1, currency.DOP), sub: true, wantFault: currency.ErrOverflow, wantText: outOfRangeSub},
		{name: "Sub MinInt64 from 0", giveA: amount(t, 0, currency.DOP), giveB: amount(t, math.MinInt64, currency.DOP), sub: true, wantFault: currency.ErrOverflow, wantText: outOfRangeSub},
		{name: "Sub past MaxInt64", giveA: amount(t, math.MaxInt64, currency.DOP), giveB: amount(t, -1, currency.DOP), sub: true, wantFault: currency.ErrOverflow, wantText: outOfRangeSub},
		{name: "Add MaxInt64 and MinInt64", giveA: amount(t, math.MaxInt64, currency.DOP), giveB: amount(t, math.MinInt64, currency.DOP), wantMinor: -1, wantCur: currency.DOP},
		{name: "Sub MinInt64 from itself", giveA: amount(t, math.MinInt64, currency.DOP), giveB: amount(t, math.MinInt64, currency.DOP), sub: true, wantMinor: 0, wantCur: currency.DOP},
		{name: "Add to MaxInt64 exactly", giveA: amount(t, math.MaxInt64-1, currency.DOP), giveB: amount(t, 1, currency.DOP), wantMinor: math.MaxInt64, wantCur: currency.DOP},
		{name: "Sub to MinInt64 exactly", giveA: amount(t, math.MinInt64+1, currency.DOP), giveB: amount(t, 1, currency.DOP), sub: true, wantMinor: math.MinInt64, wantCur: currency.DOP},
		{name: "Add other currency", giveA: amount(t, 1, currency.DOP), giveB: amount(t, 1, currency.USD), wantFault: currency.ErrCurrencyMismatch, wantText: "90304 The amounts are in different currencies currency=DOP otherCurrency=USD"},
		{name: "Sub other currency", giveA: amount(t, 1, currency.USD), giveB: amount(t, 1, currency.DOP), sub: true, wantFault: currency.ErrCurrencyMismatch, wantText: "90304 The amounts are in different currencies currency=USD otherCurrency=DOP"},
		{name: "the mismatch comes before the overflow", giveA: amount(t, math.MaxInt64, currency.DOP), giveB: amount(t, 1, currency.USD), wantFault: currency.ErrCurrencyMismatch, wantText: "90304 The amounts are in different currencies currency=DOP otherCurrency=USD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var (
				got currency.Amount
				err error
			)
			if tt.sub {
				got, err = tt.giveA.Sub(tt.giveB)
			} else {
				got, err = tt.giveA.Add(tt.giveB)
			}
			if tt.wantFault != (fault.Code{}) {
				if !fault.Is(err, tt.wantFault) {
					t.Fatalf("error = %v, want %v", err, tt.wantFault)
				}
				if kind := fault.CodeOf(err).Kind(); kind != fault.InvalidArgument {
					t.Errorf("kind = %v, want InvalidArgument", kind)
				}
				if text := err.Error(); text != tt.wantText {
					t.Errorf("err = %q, want %q", text, tt.wantText)
				}
				if got != (currency.Amount{}) {
					t.Errorf("result = %v, want the zero Amount with an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
			if got.Minor() != tt.wantMinor || got.Currency() != tt.wantCur {
				t.Errorf("result = %d %v, want %d %v", got.Minor(), got.Currency(), tt.wantMinor, tt.wantCur)
			}
		})
	}
}

func TestAmount_Compare(t *testing.T) {
	t.Parallel()
	dop5 := amount(t, 5, currency.DOP)
	tests := []struct {
		name      string
		giveA     currency.Amount
		giveB     currency.Amount
		want      int
		wantFault bool
	}{
		{name: "less", giveA: dop5, giveB: amount(t, 7, currency.DOP), want: -1},
		{name: "equal", giveA: dop5, giveB: amount(t, 5, currency.DOP), want: 0},
		{name: "greater", giveA: dop5, giveB: amount(t, 3, currency.DOP), want: 1},
		{name: "MinInt64 against MaxInt64", giveA: amount(t, math.MinInt64, currency.DOP), giveB: amount(t, math.MaxInt64, currency.DOP), want: -1},
		{name: "MaxInt64 against MinInt64", giveA: amount(t, math.MaxInt64, currency.DOP), giveB: amount(t, math.MinInt64, currency.DOP), want: 1},
		{name: "other currency", giveA: dop5, giveB: amount(t, 5, currency.USD), wantFault: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.giveA.Compare(tt.giveB)
			if tt.wantFault {
				if !fault.Is(err, currency.ErrCurrencyMismatch) {
					t.Fatalf("Compare error = %v, want ErrCurrencyMismatch", err)
				}
				if got != 0 {
					t.Errorf("Compare = %d, want 0 with an error", got)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("Compare = %d, %v, want %d", got, err, tt.want)
			}
		})
	}
}

func TestAmount_SameCurrency(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		giveA currency.Amount
		giveB currency.Amount
		want  bool
	}{
		{"DOP and DOP", amount(t, 1, currency.DOP), amount(t, 2, currency.DOP), true},
		{"DOP and USD", amount(t, 1, currency.DOP), amount(t, 1, currency.USD), false},
		{"DOP and the zero Amount", amount(t, 1, currency.DOP), currency.Amount{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.giveA.SameCurrency(tt.giveB); got != tt.want {
				t.Errorf("SameCurrency = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAmount_Split(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveMinor  int64
		giveN      int
		wantMinors []int64
	}{
		{"100 in 3", 100, 3, []int64{34, 33, 33}},
		{"-100 in 3", -100, 3, []int64{-34, -33, -33}},
		{"2 in 3", 2, 3, []int64{1, 1, 0}},
		{"0 in 2", 0, 2, []int64{0, 0}},
		{"7 in 1", 7, 1, []int64{7}},
		{"exact", 90, 3, []int64{30, 30, 30}},
		{"MaxInt64 in 2", math.MaxInt64, 2, []int64{4611686018427387904, 4611686018427387903}},
		{"MinInt64 in 2", math.MinInt64, 2, []int64{-4611686018427387904, -4611686018427387904}},
		{"MinInt64 in 1", math.MinInt64, 1, []int64{math.MinInt64}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := amount(t, tt.giveMinor, currency.DOP).Split(tt.giveN)
			if !slices.Equal(minorsOf(got), tt.wantMinors) {
				t.Errorf("Split(%d) of %d = %v, want %v", tt.giveN, tt.giveMinor, minorsOf(got), tt.wantMinors)
			}
			for i, p := range got {
				if p.Currency() != currency.DOP {
					t.Errorf("part %d currency = %v, want DOP", i, p.Currency())
				}
			}
		})
	}

	t.Run("MinInt64 in 3 sums exactly", func(t *testing.T) {
		t.Parallel()
		got := amount(t, math.MinInt64, currency.DOP).Split(3)
		sum := new(big.Int)
		for _, p := range got {
			sum.Add(sum, big.NewInt(p.Minor()))
		}
		if want := big.NewInt(math.MinInt64); sum.Cmp(want) != 0 {
			t.Errorf("parts %v sum to %v, want %v", minorsOf(got), sum, want)
		}
		if len(got) != 3 {
			t.Errorf("Split(3) has %d parts, want 3", len(got))
		}
	})
}

func TestAmount_SplitPanics(t *testing.T) {
	t.Parallel()
	const want = "currency: Split needs n of at least 1"
	tests := []struct {
		name  string
		giveN int
	}{
		{"zero", 0},
		{"negative", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				if got := recover(); got != want {
					t.Errorf("Split(%d) panicked with %v, want %q", tt.giveN, got, want)
				}
			}()
			amount(t, 100, currency.DOP).Split(tt.giveN)
			t.Errorf("Split(%d) did not panic", tt.giveN)
		})
	}
}
