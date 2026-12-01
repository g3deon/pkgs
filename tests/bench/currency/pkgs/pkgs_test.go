package pkgs_test

import (
	"database/sql/driver"
	"encoding/json"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

var candidate = benchkit.Candidate{
	Name: "go.g3deon.com/pkgs/currency",
	ByNumeric: func(n int) (string, int, bool, bool) {
		c, err := currency.FromNumeric(n)
		if err != nil {
			return "", 0, false, false
		}
		minor, hasMinor := c.MinorUnits()
		return c.Code(), minor, hasMinor, true
	},
	ByAlpha: func(code string) (int, bool) {
		c, err := currency.Parse(code)
		if err != nil {
			return 0, false
		}
		return c.Numeric(), true
	},
}

func TestGates(t *testing.T)  { benchkit.RunGates(t, candidate) }
func TestMemory(t *testing.T) { benchkit.RunMemory(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }

// The encodings are findings of this package alone: go-money has no equivalent to compare with.
var (
	sinkScanTarget currency.Currency
	sinkBytes      []byte
	sinkValue      driver.Value
	sinkErr        error
)

// Each benchmark's input is made outside the loop, and a failure stops it before it is timed.
func BenchmarkScan(b *testing.B) {
	b.ReportAllocs()
	var c currency.Currency
	for b.Loop() {
		sinkErr = c.Scan(int64(214))
	}
	sinkScanTarget = c
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

// Value uses USD (840), not DOP (214): the runtime boxes an integer below 256 without allocating, and
// an assigned numeric code above that is what a real row costs.
func BenchmarkValue(b *testing.B) {
	b.ReportAllocs()
	c := currency.USD
	for b.Loop() {
		sinkValue, sinkErr = c.Value()
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkMarshalText(b *testing.B) {
	b.ReportAllocs()
	c := currency.DOP
	for b.Loop() {
		sinkBytes, sinkErr = c.MarshalText()
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkUnmarshalText(b *testing.B) {
	b.ReportAllocs()
	var c currency.Currency
	give := []byte("DOP")
	for b.Loop() {
		sinkErr = c.UnmarshalText(give)
	}
	sinkScanTarget = c
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkJSONRoundTrip(b *testing.B) {
	b.ReportAllocs()
	type body struct {
		C currency.Currency `json:"currency"`
	}
	give := body{C: currency.DOP}
	var got body
	for b.Loop() {
		sinkBytes, sinkErr = json.Marshal(give)
		if sinkErr != nil {
			b.Fatal(sinkErr)
		}
		if sinkErr = json.Unmarshal(sinkBytes, &got); sinkErr != nil {
			b.Fatal(sinkErr)
		}
	}
	sinkScanTarget = got.C
}
