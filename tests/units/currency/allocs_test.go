package currency_test

import (
	"math"
	"testing"

	"go.g3deon.com/pkgs/currency"
)

var (
	sinkCurrency currency.Currency
	sinkErr      error
	sinkBool     bool
	sinkInt      int
	sinkString   string
	sinkBytes    []byte
)

// MarshalText and Value are not here: the first must return a new slice and the second boxes an int64
// above 255 into a driver.Value, which the design exempts.
//
// TestAllocs_Hits does not call t.Parallel: AllocsPerRun counts the allocations of every goroutine,
// and a top-level test that is not parallel runs while all the parallel ones are paused.
func TestAllocs_Hits(t *testing.T) {
	const (
		giveCode    = "DOP"
		giveLower   = "dop"
		giveNumeric = 214
	)
	c := currency.DOP
	giveText := []byte(giveCode)
	giveLowerText := []byte(giveLower)
	buf := make([]byte, 0, 8)
	var target currency.Currency
	tests := []struct {
		name string
		run  func()
	}{
		{"Parse", func() { sinkCurrency, sinkErr = currency.Parse(giveCode) }},
		{"Parse lowercase", func() { sinkCurrency, sinkErr = currency.Parse(giveLower) }},
		{"FromNumeric", func() { sinkCurrency, sinkErr = currency.FromNumeric(giveNumeric) }},
		{"Valid", func() { sinkBool = c.Valid() }},
		{"Numeric", func() { sinkInt = c.Numeric() }},
		{"Code", func() { sinkString = c.Code() }},
		{"String", func() { sinkString = c.String() }},
		{"Name", func() { sinkString = c.Name() }},
		{"MinorUnits", func() { sinkInt, sinkBool = c.MinorUnits() }},
		{"IsFund", func() { sinkBool = c.IsFund() }},
		{"Withdrawn", func() { sinkBool = c.Withdrawn() }},
		{"UnmarshalText", func() { sinkErr = target.UnmarshalText(giveText) }},
		{"UnmarshalText lowercase", func() { sinkErr = target.UnmarshalText(giveLowerText) }},
		{"Scan int64", func() { sinkErr = target.Scan(int64(giveNumeric)) }},
		{"AppendText", func() { sinkBytes, sinkErr = c.AppendText(buf[:0]) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(1000, tt.run); got != 0 {
				t.Errorf("%s allocates %v times per call, want 0", tt.name, got)
			}
		})
	}
}

var (
	sinkAmount currency.Amount
	sinkInt64  int64
)

// Split is not here: it allocates its slice, which the design exempts, as do String, MarshalJSON and
// every failure that builds a fault. UnmarshalJSON allocates only off its fast path, the canonical
// body read by hand, which is what is measured here. The same rule as above applies: no t.Parallel.
func TestAllocs_Amount(t *testing.T) {
	a, err := currency.NewAmount(150025, currency.DOP)
	if err != nil {
		t.Fatal(err)
	}
	b, err := currency.NewAmount(2500, currency.DOP)
	if err != nil {
		t.Fatal(err)
	}
	lowest, err := currency.NewAmount(math.MinInt64, currency.DOP)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 0, 32)
	body := []byte(`{"amountMinor":150025,"currency":"DOP"}`)
	spaced := []byte(" {\n\t\"currency\" : \"dop\" ,\r\"amountMinor\" : -9223372036854775808 } \n")
	var target currency.Amount
	tests := []struct {
		name string
		run  func()
	}{
		{"NewAmount", func() { sinkAmount, sinkErr = currency.NewAmount(150025, currency.DOP) }},
		{"Minor", func() { sinkInt64 = a.Minor() }},
		{"Currency", func() { sinkCurrency = a.Currency() }},
		{"Valid", func() { sinkBool = a.Valid() }},
		{"Sign", func() { sinkInt = a.Sign() }},
		{"SameCurrency", func() { sinkBool = a.SameCurrency(b) }},
		{"Add", func() { sinkAmount, sinkErr = a.Add(b) }},
		{"Sub", func() { sinkAmount, sinkErr = a.Sub(b) }},
		{"Compare", func() { sinkInt, sinkErr = a.Compare(b) }},
		{"ParseAmount", func() { sinkAmount, sinkErr = currency.ParseAmount("1500.25", currency.DOP) }},
		{"ParseAmount negative", func() { sinkAmount, sinkErr = currency.ParseAmount("-92233720368547758.08", currency.DOP) }},
		{"UnmarshalJSON canonical body", func() { sinkErr = target.UnmarshalJSON(body) }},
		{"UnmarshalJSON canonical body, either order, spaced", func() { sinkErr = target.UnmarshalJSON(spaced) }},
		{"AppendMajor", func() { sinkBytes, sinkBool = a.AppendMajor(buf[:0]) }},
		{"AppendMajor MinInt64", func() { sinkBytes, sinkBool = lowest.AppendMajor(buf[:0]) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(1000, tt.run); got != 0 {
				t.Errorf("%s allocates %v times per call, want 0", tt.name, got)
			}
		})
	}
}
