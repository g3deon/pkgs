package baseline_test

import (
	"testing"

	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

// The baseline is a test binary with benchkit and no currency library: what the others measure above
// it is what their library costs.
func TestMemory(t *testing.T) { benchkit.RunMemory(t, benchkit.Candidate{Name: "baseline"}) }
