//go:build cgo

package cgo_test

import (
	"os"
	"testing"

	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
	"go.g3deon.com/pkgs/tests/bench/currency/cgo"
)

// The C tables are filled from the committed list before any test or timer runs.
func TestMain(m *testing.M) {
	entries, err := benchkit.ListOne()
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		cgo.Set(e.Numeric, e.Code, e.Minor)
	}
	os.Exit(m.Run())
}

var candidate = benchkit.Candidate{
	Name:      "cgo",
	ByNumeric: cgo.ByNumeric,
	ByAlpha:   cgo.ByAlpha,
}

func TestGates(t *testing.T) { benchkit.RunGates(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }
