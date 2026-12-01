package tools_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/benchtable"
)

func sampleReport() benchtable.Report {
	return benchtable.Report{
		CPU: "Apple M5", GOOS: "darwin", GOARCH: "arm64", Runs: 5,
		Packages: []benchtable.Package{
			{Label: "fault", Benchmarks: []benchtable.Benchmark{
				{Name: "Is", Time: 412, Bytes: 0, Allocs: 0},
				{Name: "Wrap/deep", Time: 1230, Bytes: 1536, Allocs: 2.5},
			}},
			{Label: "sqlite/mattn", Benchmarks: []benchtable.Benchmark{
				{Name: "Insert", Time: 18.4e6, Bytes: 19 * 1024 * 1024, Allocs: 120},
			}},
		},
	}
}

func TestRender_HeaderNamesTheMachineTheToolchainTheDateAndTheRuns(t *testing.T) {
	out := string(benchtable.Render(sampleReport(), "go1.26.0", "2026-11-30"))

	want := "Measured on Apple M5, darwin/arm64, go1.26.0, 2026-11-30, median of 5 runs.\n"
	if !strings.HasPrefix(out, want) {
		t.Fatalf("got:\n%s\nwant it to start with %q", out, want)
	}
}

func TestRender_MissingCPU_SaysSo(t *testing.T) {
	rep := sampleReport()
	rep.CPU = ""

	out := string(benchtable.Render(rep, "go1.26.0", "2026-11-30"))

	if !strings.HasPrefix(out, "Measured on an unknown CPU, darwin/arm64,") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestRender_OneDetailsBlockPerPackageWithItsTable(t *testing.T) {
	out := string(benchtable.Render(sampleReport(), "go1.26.0", "2026-11-30"))

	want := `Measured on Apple M5, darwin/arm64, go1.26.0, 2026-11-30, median of 5 runs.

<details><summary><b>fault</b> (2 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| ` + "`Is`" + ` | 412 ns | 0 B | 0 |
| ` + "`Wrap/deep`" + ` | 1.23 µs | 1.50 KiB | 3 |

</details>

<details><summary><b>sqlite/mattn</b> (1 benchmark)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| ` + "`Insert`" + ` | 18.4 ms | 19.0 MiB | 120 |

</details>
`
	if out != want {
		t.Fatalf("got:\n%s\nwant:\n%s", out, want)
	}
}

// GitHub draws a Markdown table inside <details> only with a blank line after <summary>.
func TestRender_BlankLinesKeepTheTableRenderable(t *testing.T) {
	out := string(benchtable.Render(sampleReport(), "go1.26.0", "2026-11-30"))

	if !strings.Contains(out, "</summary>\n\n| Benchmark") || !strings.Contains(out, "|\n\n</details>") {
		t.Fatalf("a table needs a blank line on each side:\n%s", out)
	}
}

func TestRender_EndsWithOneNewline(t *testing.T) {
	out := string(benchtable.Render(sampleReport(), "go1.26.0", "2026-11-30"))

	if !strings.HasSuffix(out, "</details>\n") || strings.HasSuffix(out, "\n\n") {
		t.Fatalf("got %q", out[len(out)-20:])
	}
}

func TestRender_ThroughRead_IsDeterministic(t *testing.T) {
	in := benchBlock("fault", benchLine("Is", "412", "0", "0")) + benchBlock("logger", benchLine("Info", "5.5", "24", "1"))

	a := benchtable.Render(readBench(t, in), "go1.26.0", "2026-11-30")
	b := benchtable.Render(readBench(t, in), "go1.26.0", "2026-11-30")

	if string(a) != string(b) {
		t.Fatalf("two renders differ:\n%s\n%s", a, b)
	}
}
