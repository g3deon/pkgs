package xtext_test

import (
	"testing"

	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
	"golang.org/x/text/currency"
)

// x/text holds no numeric codes, so a currency it finds answers 0, true: found, with a wrong numeric
// code, which iso_list_one reports. It has no lookup by number either, so ByNumeric never finds
// anything and NumericHit measures misses. No numeric path is invented for it.
var candidate = benchkit.Candidate{
	Name: "golang.org/x/text/currency",
	ByNumeric: func(int) (string, int, bool, bool) {
		return "", 0, false, false
	},
	ByAlpha: func(code string) (int, bool) {
		if _, err := currency.ParseISO(code); err != nil {
			return 0, false
		}
		return 0, true
	},
}

func TestGates(t *testing.T)  { benchkit.RunGates(t, candidate) }
func TestMemory(t *testing.T) { benchkit.RunMemory(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }
