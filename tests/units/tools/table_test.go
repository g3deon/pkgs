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

func TestRender_OneCollapsibleBlockPerPackage(t *testing.T) {
	out := string(benchtable.Render(sampleReport(), "go1.26.0", "2026-11-30"))

	want := `Measured on Apple M5, darwin/arm64, go1.26.0, 2026-11-30, median of 5 runs.

<details><summary><b>fault</b> (2 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| ` + "`Is`" + ` | 412 ns | 0 B | 0 |
| ` + "`Wrap/deep`" + ` | 1.23 µs | 1.50 KiB | 3 |

</details>

<details><summary><b>sqlite</b> (1 benchmark)</summary>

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

func bench(name string, ns float64) benchtable.Benchmark {
	return benchtable.Benchmark{Name: name, Time: ns}
}

// A package whose labels are libraries measured on the same benchmarks gets one table that puts
// their times side by side, before each library's own table.
func TestRender_CandidatesOfOnePackageAreComparedSideBySide(t *testing.T) {
	rep := benchtable.Report{CPU: "Apple M5", GOOS: "darwin", GOARCH: "arm64", Runs: 5,
		Packages: []benchtable.Package{
			{Label: "currency/gomoney", Benchmarks: []benchtable.Benchmark{bench("NumericHit", 566), bench("AmountNew", 15.2)}},
			{Label: "currency/pkgs", Benchmarks: []benchtable.Benchmark{bench("NumericHit", 3.05), bench("Scan", 2.12), bench("AmountNew", 1.63)}},
			{Label: "currency/xtext", Benchmarks: []benchtable.Benchmark{bench("NumericHit", 1.84)}},
		}}

	out := string(benchtable.Render(rep, "go1.26.0", "2026-11-30"))

	want := `<details><summary><b>currency</b> (6 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | ` + "`gomoney`" + ` | ` + "`pkgs`" + ` | ` + "`xtext`" + ` |
|---|---:|---:|---:|
| ` + "`NumericHit`" + ` | 566 ns | 3.05 ns | **1.84 ns** |
| ` + "`AmountNew`" + ` | 15.2 ns | **1.63 ns** | — |

#### currency/gomoney

| Benchmark | Time/op | Bytes/op | Allocs/op |
`
	if !strings.Contains(out, want) {
		t.Fatalf("got:\n%s\nwant it to contain:\n%s", out, want)
	}
	if strings.Count(out, "<details>") != 1 || strings.Count(out, "#### currency/") != 3 || !strings.HasSuffix(out, "|\n\n</details>\n") {
		t.Fatalf("want one block holding a subtitle per library:\n%s", out)
	}
}

// A benchmark only one library ran compares nothing, and a library that shares no benchmark with
// the others (an in-memory store beside network clients) stays out of the comparison.
func TestRender_ComparisonKeepsOnlySharedBenchmarksAndTheLibrariesThatRanThem(t *testing.T) {
	rep := benchtable.Report{Runs: 5, Packages: []benchtable.Package{
		{Label: "kvstore/goredis", Benchmarks: []benchtable.Benchmark{bench("Get/redis", 71400), bench("Only", 1)}},
		{Label: "kvstore/memory", Benchmarks: []benchtable.Benchmark{bench("Get", 51.4)}},
		{Label: "kvstore/redis", Benchmarks: []benchtable.Benchmark{bench("Get/redis", 61600)}},
	}}

	out := string(benchtable.Render(rep, "go1.26.0", "2026-11-30"))

	if !strings.Contains(out, "| Benchmark | `goredis` | `redis` |\n") {
		t.Fatalf("want goredis and redis compared, memory left out:\n%s", out)
	}
	if strings.Count(out, "`Only`") != 1 {
		t.Fatalf("a benchmark only one library ran was compared:\n%s", out)
	}
	if !strings.Contains(out, "| `Get/redis` | 71.4 µs | **61.6 µs** |") {
		t.Fatalf("got:\n%s", out)
	}
}

// A package measured on its own, or whose libraries share no benchmark, has no comparison table.
func TestRender_NothingSharedMeansNoComparison(t *testing.T) {
	rep := benchtable.Report{Runs: 5, Packages: []benchtable.Package{
		{Label: "objectstore/miniogo", Benchmarks: []benchtable.Benchmark{bench("S3/Stat", 1)}},
		{Label: "objectstore/pkgs", Benchmarks: []benchtable.Benchmark{bench("MemoryStat", 1)}},
	}}

	out := string(benchtable.Render(rep, "go1.26.0", "2026-11-30"))

	if strings.Contains(out, "Time per operation") || strings.Contains(out, "#### Comparison") || strings.Count(out, "#### objectstore/") != 2 {
		t.Fatalf("got:\n%s", out)
	}
}
