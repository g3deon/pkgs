package bwmarrin_test

import (
	"errors"
	"testing"

	bw "github.com/bwmarrin/snowflake"
	"go.g3deon.com/pkgs/tests/bench/snowflake/benchkit"
)

// The candidate never assigns bw.Epoch, bw.NodeBits or bw.StepBits: they are package variables every
// importer shares, which is what the epoch_local gate is about.
var candidate = benchkit.Candidate{
	Name: "bwmarrin",
	New: func(node int) (func() int64, error) {
		n, err := bw.NewNode(int64(node))
		if err != nil {
			return nil, err
		}
		return func() int64 { return int64(n.Generate()) }, nil
	},
	Parse: func(s string) (int64, error) {
		id, err := bw.ParseString(s)
		return int64(id), err
	},
	Format: func(v int64) string { return bw.ID(v).String() },
}

func TestGates(t *testing.T) {
	benchkit.RunGates(t, candidate)
	var epochErr error
	if bw.Epoch != benchkit.EpochMillis {
		epochErr = errors.New("needs a package-level epoch")
	}
	benchkit.Report(t, candidate.Name, "epoch_local", epochErr)
}

func BenchmarkNext(b *testing.B)                  { benchkit.Next(b, candidate) }
func BenchmarkNextContended(b *testing.B)         { benchkit.NextContended(b, candidate) }
func BenchmarkNextSaturated(b *testing.B)         { benchkit.NextSaturated(b, candidate) }
func BenchmarkNextParallelSaturated(b *testing.B) { benchkit.NextParallelSaturated(b, candidate) }
func BenchmarkParse(b *testing.B)                 { benchkit.Parse(b, candidate) }
func BenchmarkFormat(b *testing.B)                { benchkit.Format(b, candidate) }
