package tools_test

import (
	"errors"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/benchtable"
)

const benchRoot = "go.g3deon.com/pkgs/tests/bench/"

// benchBlock is what `go test -bench` prints for one package: the header, the lines, PASS and ok.
func benchBlock(pkg string, lines ...string) string {
	head := []string{"goos: darwin", "goarch: arm64", "pkg: " + benchRoot + pkg, "cpu: Apple M5"}
	tail := []string{"PASS", "ok  \t" + benchRoot + pkg + "\t0.5s"}
	return strings.Join(append(append(head, lines...), tail...), "\n") + "\n"
}

// benchLine is one result line, as -benchmem prints it.
func benchLine(name, ns, bytes, allocs string) string {
	return "Benchmark" + name + "-10  \t     100\t" + ns + " ns/op\t" + bytes + " B/op\t" + allocs + " allocs/op"
}

func readBench(t *testing.T, in string) benchtable.Report {
	t.Helper()
	rep, err := benchtable.Read(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestRead_OneResult_NameCleanedAndMachineKept(t *testing.T) {
	rep := readBench(t, benchBlock("fault", benchLine("Next", "54.16", "24", "1")))

	if rep.CPU != "Apple M5" || rep.GOOS != "darwin" || rep.GOARCH != "arm64" {
		t.Errorf("machine = %q %q %q", rep.CPU, rep.GOOS, rep.GOARCH)
	}
	if rep.Runs != 1 {
		t.Errorf("Runs = %d, want 1", rep.Runs)
	}
	if len(rep.Packages) != 1 || rep.Packages[0].Label != "fault" {
		t.Fatalf("got %+v, want the package fault", rep.Packages)
	}
	got := rep.Packages[0].Benchmarks
	want := benchtable.Benchmark{Name: "Next", Time: 54.16, Bytes: 24, Allocs: 1}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRead_Median(t *testing.T) {
	tests := []struct {
		name       string
		ns         []string
		allocs     []string
		wantTime   float64
		wantAllocs float64
	}{
		{"odd count takes the middle value", []string{"30", "10", "20"}, []string{"3", "1", "2"}, 20, 2},
		{"even count averages the two middle values", []string{"10", "50", "20", "30"}, []string{"1", "4", "2", "3"}, 25, 2.5},
		{"one run is its own median", []string{"7.5"}, []string{"2"}, 7.5, 2},
		{"an outlier does not move it", []string{"10", "11", "12", "9000", "10"}, []string{"2", "2", "2", "90", "2"}, 11, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var lines []string
			for i, ns := range tt.ns {
				lines = append(lines, benchLine("X", ns, "100", tt.allocs[i]))
			}

			rep := readBench(t, benchBlock("fault", lines...))

			b := rep.Packages[0].Benchmarks[0]
			if b.Time != tt.wantTime || b.Allocs != tt.wantAllocs || b.Bytes != 100 {
				t.Errorf("got %+v, want time %v, bytes 100, allocs %v", b, tt.wantTime, tt.wantAllocs)
			}
			if rep.Runs != len(tt.ns) {
				t.Errorf("Runs = %d, want %d", rep.Runs, len(tt.ns))
			}
		})
	}
}

func TestRead_NamesWithSubBenchmarksAndWithoutProcsSuffix(t *testing.T) {
	in := benchBlock("httpserver/fiber",
		"BenchmarkEngine/GetJSON/Serial-10  \t 10\t 56958 ns/op\t 1580 B/op\t 11 allocs/op",
		"BenchmarkKeep_Flat/pkgs \t 10\t 225.0 ns/op\t 0 B/op\t 0 allocs/op",
	)

	got := readBench(t, in).Packages[0].Benchmarks

	if len(got) != 2 || got[0].Name != "Engine/GetJSON/Serial" || got[1].Name != "Keep_Flat/pkgs" {
		t.Fatalf("got %+v", got)
	}
}

func TestRead_CustomMetricsAreIgnored(t *testing.T) {
	in := benchBlock("password",
		"BenchmarkHash-10  \t 100\t 5000000 ns/op\t 12.50 MB/s\t 19922 B/op\t 7 allocs/op\t 3.00 hashes/s",
	)

	b := readBench(t, in).Packages[0].Benchmarks[0]

	if b.Time != 5000000 || b.Bytes != 19922 || b.Allocs != 7 {
		t.Fatalf("got %+v", b)
	}
}

func TestRead_GroupsByPackageLabelInSortedOrder(t *testing.T) {
	in := benchBlock("sqlite/mattn", benchLine("Insert", "100", "10", "1")) +
		benchBlock("fault", benchLine("Is", "5", "0", "0")) +
		benchBlock("httpserver/fiber", benchLine("Get", "9", "1", "1"))

	rep := readBench(t, in)

	var labels []string
	for _, p := range rep.Packages {
		labels = append(labels, p.Label)
	}
	if got := strings.Join(labels, ","); got != "fault,httpserver/fiber,sqlite/mattn" {
		t.Fatalf("labels = %s", got)
	}
}

func TestRead_PathOutsideTheBenchRoot_KeepsItsFullPath(t *testing.T) {
	in := "pkg: example.test/other\n" + benchLine("X", "1", "0", "0") + "\nPASS\nok  \texample.test/other\t1s\n"

	rep := readBench(t, in)

	if rep.Packages[0].Label != "example.test/other" {
		t.Fatalf("label = %q", rep.Packages[0].Label)
	}
}

func TestRead_BenchmarksKeepTheOrderTheyFirstAppeared(t *testing.T) {
	in := benchBlock("fault",
		benchLine("Zeta", "1", "0", "0"), benchLine("Alpha", "1", "0", "0"),
		benchLine("Zeta", "2", "0", "0"), benchLine("Alpha", "2", "0", "0"),
	)

	got := readBench(t, in).Packages[0].Benchmarks

	if len(got) != 2 || got[0].Name != "Zeta" || got[1].Name != "Alpha" {
		t.Fatalf("got %+v", got)
	}
}

func TestRead_PackagesWithNoTestFiles_AreIgnored(t *testing.T) {
	in := "?   \t" + benchRoot + "snowflake/benchkit\t[no test files]\n" +
		benchBlock("fault", benchLine("Is", "5", "0", "0"))

	rep := readBench(t, in)

	if len(rep.Packages) != 1 {
		t.Fatalf("got %+v, want only fault", rep.Packages)
	}
}

func TestRead_SkippedPackage_IsOmittedSilently(t *testing.T) {
	skipped := "goos: darwin\ngoarch: arm64\npkg: " + benchRoot + "postgres\ncpu: Apple M5\n" +
		"--- SKIP: BenchmarkInsert\n    setup_bench_test.go:97: needs POSTGRES_TEST_URL\nPASS\nok  \t" + benchRoot + "postgres\t0.1s\n"
	in := skipped + benchBlock("fault", benchLine("Is", "5", "0", "0"))

	rep := readBench(t, in)

	if len(rep.Packages) != 1 || rep.Packages[0].Label != "fault" {
		t.Fatalf("got %+v, want only fault", rep.Packages)
	}
}

func TestRead_SkipDoesNotLeakIntoTheNextPackage(t *testing.T) {
	skipped := "--- SKIP: BenchmarkInsert\nPASS\nok  \t" + benchRoot + "postgres\t0.1s\n"
	empty := "PASS\nok  \t" + benchRoot + "turso\t0.1s\n"

	_, err := benchtable.Read(strings.NewReader(skipped + empty + benchBlock("fault", benchLine("Is", "5", "0", "0"))))

	if !errors.Is(err, benchtable.ErrNoBenchmarks) || !strings.Contains(err.Error(), "turso") {
		t.Fatalf("got %v, want ErrNoBenchmarks naming turso", err)
	}
}

func TestRead_PackageWithoutBenchmarkLines_Fails(t *testing.T) {
	in := benchBlock("fault", benchLine("Is", "5", "0", "0")) +
		"PASS\nok  \t" + benchRoot + "logger\t0.1s\n"

	rep, err := benchtable.Read(strings.NewReader(in))

	if !errors.Is(err, benchtable.ErrNoBenchmarks) {
		t.Fatalf("got %v, want ErrNoBenchmarks", err)
	}
	if !strings.Contains(err.Error(), benchRoot+"logger") {
		t.Errorf("the error must name the package, got %q", err)
	}
	if len(rep.Packages) != 0 {
		t.Errorf("a failed read returns nothing, got %+v", rep)
	}
}

func TestRead_NoInput_Fails(t *testing.T) {
	for _, in := range []string{"", "goos: darwin\nPASS\n"} {
		if _, err := benchtable.Read(strings.NewReader(in)); !errors.Is(err, benchtable.ErrNoBenchmarks) {
			t.Errorf("Read(%q) = %v, want ErrNoBenchmarks", in, err)
		}
	}
}

func TestRead_FailLines_Fail(t *testing.T) {
	good := benchBlock("fault", benchLine("Is", "5", "0", "0"))
	tests := []struct {
		name string
		give string
		want string
	}{
		{"a failed package", "--- FAIL: BenchmarkBroken\n    d_test.go:5: boom\nFAIL\nexit status 1\nFAIL\t" + benchRoot + "bad\t0.262s\n", "bad"},
		{"a build failure", "# " + benchRoot + "build [build.test]\nbuild/e_test.go:5:33: undefined: undefined\nFAIL\t" + benchRoot + "build [build failed]\n", "build"},
		{"a bare FAIL", "FAIL\n", "FAIL"},
		{"a failed benchmark without its package line", "--- FAIL: BenchmarkBroken\n", "FAIL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep, err := benchtable.Read(strings.NewReader(good + tt.give))

			if !errors.Is(err, benchtable.ErrFailed) {
				t.Fatalf("got %v, want ErrFailed", err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("the error must say %q, got %q", tt.want, err)
			}
			if len(rep.Packages) != 0 {
				t.Errorf("a failed read returns nothing, got %+v", rep)
			}
		})
	}
}

func TestRead_EveryFailedPackageIsReported(t *testing.T) {
	in := "FAIL\t" + benchRoot + "one [build failed]\nFAIL\t" + benchRoot + "two [build failed]\n"

	_, err := benchtable.Read(strings.NewReader(in))

	if err == nil || !strings.Contains(err.Error(), "one") || !strings.Contains(err.Error(), "two") {
		t.Fatalf("got %v, want both packages named", err)
	}
}

func TestRead_RunCountsThatDiffer_Fail(t *testing.T) {
	in := benchBlock("fault",
		benchLine("A", "1", "0", "0"), benchLine("A", "1", "0", "0"), benchLine("A", "1", "0", "0"),
		benchLine("B", "1", "0", "0"), benchLine("B", "1", "0", "0"),
	)

	_, err := benchtable.Read(strings.NewReader(in))

	if !errors.Is(err, benchtable.ErrUneven) || !strings.Contains(err.Error(), "B") {
		t.Fatalf("got %v, want ErrUneven naming B", err)
	}
}

func TestRead_ResultSplitByOutput_Fails(t *testing.T) {
	tests := []struct {
		name string
		give string
	}{
		{"output after the name", "BenchmarkIs-10  \tconnection refused\n     100\t 5 ns/op\t 0 B/op\t 0 allocs/op"},
		{"numbers cut short", "BenchmarkIs-10  \t 100\t 5"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := benchtable.Read(strings.NewReader(benchBlock("fault", benchLine("Is", "5", "0", "0"), tt.give)))

			if !errors.Is(err, benchtable.ErrFailed) || !strings.Contains(err.Error(), "Is") {
				t.Fatalf("got %v, want ErrFailed naming Is", err)
			}
		})
	}
}

func TestRead_BareNameFromVerboseOutput_IsIgnored(t *testing.T) {
	in := benchBlock("httpserver/fiber", "BenchmarkEngine", "BenchmarkEngine/Get-10  \t 10\t 9 ns/op\t 1 B/op\t 1 allocs/op")

	got := readBench(t, in).Packages[0].Benchmarks

	if len(got) != 1 || got[0].Name != "Engine/Get" {
		t.Fatalf("got %+v", got)
	}
}

func TestRead_ResultsWithoutBenchmem_Fail(t *testing.T) {
	in := benchBlock("fault", "BenchmarkIs-10  \t 100\t 5 ns/op")

	_, err := benchtable.Read(strings.NewReader(in))

	if err == nil || !strings.Contains(err.Error(), "-benchmem") {
		t.Fatalf("got %v, want a hint to use -benchmem", err)
	}
}

func TestRead_ResultsFromTwoMachines_Fail(t *testing.T) {
	other := strings.Replace(benchBlock("logger", benchLine("Info", "5", "0", "0")), "Apple M5", "Intel Xeon", 1)
	in := benchBlock("fault", benchLine("Is", "5", "0", "0")) + other

	_, err := benchtable.Read(strings.NewReader(in))

	if !errors.Is(err, benchtable.ErrMixedMachines) {
		t.Fatalf("got %v, want ErrMixedMachines", err)
	}
}

func TestRead_OutputCutOffInsideAPackage_Fails(t *testing.T) {
	in := "goos: darwin\ngoarch: arm64\npkg: " + benchRoot + "fault\ncpu: Apple M5\n" + benchLine("Is", "5", "0", "0") + "\n"

	_, err := benchtable.Read(strings.NewReader(in))

	if !errors.Is(err, benchtable.ErrFailed) || !strings.Contains(err.Error(), "fault") {
		t.Fatalf("got %v, want ErrFailed naming fault", err)
	}
}
