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
)

// TestAllocs_Hits does not call t.Parallel: AllocsPerRun counts the allocations of every goroutine,
// and a top-level test that is not parallel runs while all the parallel ones are paused.
func TestAllocs_Hits(t *testing.T) {
	const (
		giveCode    = "DOP"
		giveNumeric = 214
	)
	c := currency.DOP
	tests := []struct {
		name string
		run  func()
	}{
		{"Parse", func() { sinkCurrency, sinkErr = currency.Parse(giveCode) }},
		{"FromNumeric", func() { sinkCurrency, sinkErr = currency.FromNumeric(giveNumeric) }},
		{"Valid", func() { sinkBool = c.Valid() }},
		{"Numeric", func() { sinkInt = c.Numeric() }},
		{"Code", func() { sinkString = c.Code() }},
		{"String", func() { sinkString = c.String() }},
		{"Name", func() { sinkString = c.Name() }},
		{"MinorUnits", func() { sinkInt, sinkBool = c.MinorUnits() }},
		{"IsFund", func() { sinkBool = c.IsFund() }},
		{"Withdrawn", func() { sinkBool = c.Withdrawn() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := testing.AllocsPerRun(1000, tt.run); got != 0 {
				t.Errorf("%s allocates %v times per call, want 0", tt.name, got)
			}
		})
	}
}
