package gomoney_test

import (
	"fmt"
	"strconv"
	"testing"

	money "github.com/Rhymond/go-money"
	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

// numericText is every numeric code as the three-digit string go-money looks it up by, made once
// before any timer starts: its fastest correct input.
var numericText = func() (text [1000]string) {
	for n := range text {
		text[n] = fmt.Sprintf("%03d", n)
	}
	return text
}()

// The candidate never calls money.AddCurrency: the table is a package variable every importer
// shares, which is part of what the gates measure.
var candidate = benchkit.Candidate{
	Name: "gomoney",
	ByNumeric: func(n int) (string, int, bool, bool) {
		if n < 0 || n >= len(numericText) {
			return "", 0, false, false
		}
		c := money.GetCurrencyByNumericCode(numericText[n])
		if c == nil {
			return "", 0, false, false
		}
		// go-money has no "no minor units": every currency has a fraction, so hasMinor is always true.
		return c.Code, c.Fraction, true, true
	},
	ByAlpha: func(code string) (int, bool) {
		c := money.GetCurrency(code)
		if c == nil {
			return 0, false
		}
		// go-money holds currencies with no numeric code: found, but with the wrong one.
		if c.NumericCode == "" {
			return 0, true
		}
		n, err := strconv.Atoi(c.NumericCode)
		if err != nil {
			return 0, true
		}
		return n, true
	},
}

var sinkCurrency *money.Currency

func TestGates(t *testing.T)  { benchkit.RunGates(t, candidate) }
func TestMemory(t *testing.T) { benchkit.RunMemory(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }

// BenchmarkNumericHitSprintf is prima's path: the three-digit string is formatted inside the loop
// (finding).
func BenchmarkNumericHitSprintf(b *testing.B) {
	b.ReportAllocs()
	numerics := benchkit.Numerics(b)
	i := 0
	for b.Loop() {
		sinkCurrency = money.GetCurrencyByNumericCode(fmt.Sprintf("%03d", numerics[i]))
		i++
		if i == len(numerics) {
			i = 0
		}
	}
}
