package pkgs_test

import (
	"testing"

	"go.g3deon.com/pkgs/snowflake"
	"go.g3deon.com/pkgs/tests/bench/snowflake/benchkit"
)

var candidate = benchkit.Candidate{
	Name: "pkgs",
	New: func(node int) (func() int64, error) {
		gen, err := snowflake.New(snowflake.Config{Node: node})
		if err != nil {
			return nil, err
		}
		return gen.Next, nil
	},
	Parse: func(s string) (int64, error) {
		id, err := snowflake.Parse(s)
		return int64(id), err
	},
	Format: func(v int64) string { return snowflake.ID(v).String() },
}

func TestGates(t *testing.T) {
	benchkit.RunGates(t, candidate)
	// The epoch is a constant of the package: nothing another importer shares can change it.
	benchkit.Report(t, candidate.Name, "epoch_local", nil)
}

func BenchmarkNext(b *testing.B)                  { benchkit.Next(b, candidate) }
func BenchmarkNextContended(b *testing.B)         { benchkit.NextContended(b, candidate) }
func BenchmarkNextSaturated(b *testing.B)         { benchkit.NextSaturated(b, candidate) }
func BenchmarkNextParallelSaturated(b *testing.B) { benchkit.NextParallelSaturated(b, candidate) }
func BenchmarkParse(b *testing.B)                 { benchkit.Parse(b, candidate) }
func BenchmarkFormat(b *testing.B)                { benchkit.Format(b, candidate) }
