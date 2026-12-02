package currency_test

import (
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
