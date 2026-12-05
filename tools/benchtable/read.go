// Package benchtable turns the output of `go test -bench . -benchmem -count N`, run in many
// modules and concatenated, into the Markdown the README shows: a collapsible block per package
// holding the candidates it was measured against side by side and a table per benchmark package,
// every benchmark at the median of its runs.
package benchtable

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var (
	// ErrNoBenchmarks is a package that printed no benchmark line, or an input with none at all. A
	// table that left the package out would look as if it had never been measured.
	ErrNoBenchmarks = errors.New("no benchmark results")
	// ErrFailed is a package that did not build, a benchmark that failed, or output that stops
	// before a package's own ok line.
	ErrFailed = errors.New("benchmarks failed")
	// ErrUneven is a benchmark that ran a different number of times than the others, so "median of
	// N runs" would be false for it.
	ErrUneven = errors.New("benchmarks ran a different number of times")
	// ErrMixedMachines is output from more than one CPU or platform: one header cannot name both.
	ErrMixedMachines = errors.New("results come from different machines")
)

// labelPrefix is the import path every benchmark module shares; a package is shown without it.
const labelPrefix = "go.g3deon.com/pkgs/tests/bench/"

// Benchmark is one benchmark at the median of its runs.
type Benchmark struct {
	// Name is the benchmark without its Benchmark prefix and its -GOMAXPROCS suffix.
	Name   string
	Time   float64 // ns/op
	Bytes  float64 // B/op
	Allocs float64 // allocs/op
}

// Package is the benchmarks of one package, in the order they first ran.
type Package struct {
	Label      string
	Benchmarks []Benchmark
}

// Report is everything the table says.
type Report struct {
	CPU, GOOS, GOARCH string
	// Runs is how many times every benchmark ran (-count).
	Runs     int
	Packages []Package // sorted by label
}

type run struct{ time, bytes, allocs float64 }

// block is what one package has printed since the previous package's closing line.
type block struct {
	pkg     string // from its pkg: line; tests-only and failed packages print none
	names   []string
	runs    map[string][]run
	skipped bool
}

type parser struct {
	rep       Report
	cur       block
	packages  map[string]*block // by label
	problems  []error
	namedFail bool // a FAIL line named its package
	sawFail   bool // any FAIL line
}

// Read reads the output of one or many modules' benchmarks. It returns the first problem of every
// package at once, and then no report: a table with a package missing is worse than none.
func Read(r io.Reader) (Report, error) {
	p := parser{packages: map[string]*block{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		p.line(sc.Text())
	}
	if err := sc.Err(); err != nil {
		return Report{}, fmt.Errorf("reading benchmarks: %w", err)
	}
	return p.finish()
}

func (p *parser) line(line string) {
	switch {
	case strings.HasPrefix(line, "goos: "):
		p.machine(&p.rep.GOOS, "goos", strings.TrimPrefix(line, "goos: "))
	case strings.HasPrefix(line, "goarch: "):
		p.machine(&p.rep.GOARCH, "goarch", strings.TrimPrefix(line, "goarch: "))
	case strings.HasPrefix(line, "cpu: "):
		p.machine(&p.rep.CPU, "cpu", strings.TrimPrefix(line, "cpu: "))
	case strings.HasPrefix(line, "pkg: "):
		p.cur.pkg = strings.TrimPrefix(line, "pkg: ")
	case strings.HasPrefix(line, "Benchmark"):
		p.result(line)
	case strings.HasPrefix(line, "--- SKIP"):
		p.cur.skipped = true
	case line == "FAIL" || strings.HasPrefix(line, "--- FAIL"):
		p.sawFail = true
	default:
		p.closing(line)
	}
}

// closing handles the lines that end a package: ok, FAIL <pkg> and "? <pkg> [no test files]".
func (p *parser) closing(line string) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return
	}
	switch fields[0] {
	case "ok":
		p.closePackage(fields[1])
	case "FAIL":
		p.namedFail = true
		p.problems = append(p.problems, fmt.Errorf("%w: %s", ErrFailed, strings.Join(fields, " ")))
		p.cur = block{}
	case "?":
		p.cur = block{}
	}
}

func (p *parser) machine(dst *string, what, value string) {
	switch {
	case *dst == "":
		*dst = value
	case *dst != value:
		p.problems = append(p.problems, fmt.Errorf("%w: %s %q and %q", ErrMixedMachines, what, *dst, value))
	}
}

// result reads `BenchmarkX-10  100  54.16 ns/op  24 B/op  1 allocs/op`, with any custom metric
// pairs in between. A name alone is what -v prints before sub-benchmarks. Anything else is a result
// that output written while the benchmark ran has split, which go test prints after the name: its
// numbers land on a line of their own, so the run would be lost without a word.
func (p *parser) result(line string) {
	fields := strings.Fields(line)
	if len(fields) == 1 {
		return
	}
	name := cleanName(fields[0])
	if _, err := strconv.ParseInt(fields[1], 10, 64); err != nil || len(fields) < 4 {
		p.problems = append(p.problems, fmt.Errorf("%w: %s: unreadable result line, output written while it ran?", ErrFailed, name))
		return
	}
	var got run
	var haveTime, haveBytes, haveAllocs bool
	for i := 2; i+1 < len(fields); i += 2 {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			p.problems = append(p.problems, fmt.Errorf("%s: unreadable value %q", name, fields[i]))
			return
		}
		switch fields[i+1] {
		case "ns/op":
			got.time, haveTime = v, true
		case "B/op":
			got.bytes, haveBytes = v, true
		case "allocs/op":
			got.allocs, haveAllocs = v, true
		}
	}
	if !haveTime || !haveBytes || !haveAllocs {
		p.problems = append(p.problems, fmt.Errorf("%s: needs ns/op, B/op and allocs/op; run with -benchmem", name))
		return
	}
	if p.cur.runs == nil {
		p.cur.runs = map[string][]run{}
	}
	if _, seen := p.cur.runs[name]; !seen {
		p.cur.names = append(p.cur.names, name)
	}
	p.cur.runs[name] = append(p.cur.runs[name], got)
}

// closePackage files what the package printed under its label. A package that printed no result is
// an error unless it skipped everything.
func (p *parser) closePackage(path string) {
	b := p.cur
	p.cur = block{}
	switch {
	case len(b.names) > 0:
		label := strings.TrimPrefix(cmp.Or(b.pkg, path), labelPrefix)
		p.add(label, b)
	case b.skipped:
	default:
		p.problems = append(p.problems, fmt.Errorf("%s: %w", path, ErrNoBenchmarks))
	}
}

// add merges a block into its package: the same package twice in the input is one table.
func (p *parser) add(label string, b block) {
	have, ok := p.packages[label]
	if !ok {
		p.packages[label] = &b
		return
	}
	for _, name := range b.names {
		if _, seen := have.runs[name]; !seen {
			have.names = append(have.names, name)
		}
		have.runs[name] = append(have.runs[name], b.runs[name]...)
	}
}

func (p *parser) finish() (Report, error) {
	if len(p.cur.names) > 0 {
		p.problems = append(p.problems, fmt.Errorf("%w: output ends inside %s, before its ok or FAIL line", ErrFailed, p.cur.pkg))
	}
	if p.sawFail && !p.namedFail {
		p.problems = append(p.problems, fmt.Errorf("%w: a FAIL line with no package", ErrFailed))
	}

	rep := Report{CPU: p.rep.CPU, GOOS: p.rep.GOOS, GOARCH: p.rep.GOARCH}
	for _, label := range slices.Sorted(maps.Keys(p.packages)) {
		for _, name := range p.packages[label].names {
			rep.Runs = max(rep.Runs, len(p.packages[label].runs[name]))
		}
	}
	for _, label := range slices.Sorted(maps.Keys(p.packages)) {
		b := p.packages[label]
		pkg := Package{Label: label}
		for _, name := range b.names {
			runs := b.runs[name]
			if len(runs) != rep.Runs {
				p.problems = append(p.problems, fmt.Errorf("%w: %s %s ran %d times, others %d", ErrUneven, label, name, len(runs), rep.Runs))
			}
			pkg.Benchmarks = append(pkg.Benchmarks, Benchmark{
				Name:   name,
				Time:   median(runs, func(r run) float64 { return r.time }),
				Bytes:  median(runs, func(r run) float64 { return r.bytes }),
				Allocs: median(runs, func(r run) float64 { return r.allocs }),
			})
		}
		rep.Packages = append(rep.Packages, pkg)
	}

	if len(p.problems) == 0 && len(rep.Packages) == 0 {
		p.problems = append(p.problems, ErrNoBenchmarks)
	}
	if len(p.problems) > 0 {
		return Report{}, errors.Join(p.problems...)
	}
	return rep, nil
}

// cleanName drops the Benchmark prefix and the -GOMAXPROCS suffix, which go test adds only when it
// is not 1.
func cleanName(s string) string {
	s = strings.TrimPrefix(s, "Benchmark")
	if i := strings.LastIndexByte(s, '-'); i > 0 {
		if _, err := strconv.ParseUint(s[i+1:], 10, 16); err == nil {
			return s[:i]
		}
	}
	return s
}

// median of one metric over the runs; the mean of the two middle values when there is an even count.
func median(runs []run, metric func(run) float64) float64 {
	values := make([]float64, len(runs))
	for i, r := range runs {
		values[i] = metric(r)
	}
	slices.Sort(values)
	n := len(values)
	if n%2 == 1 {
		return values[n/2]
	}
	return (values[n/2-1] + values[n/2]) / 2
}
