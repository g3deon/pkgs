package pkgs_test

import (
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

var candidate = benchkit.Candidate{
	Name: "pkgs",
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

func TestGates(t *testing.T) { benchkit.RunGates(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }
