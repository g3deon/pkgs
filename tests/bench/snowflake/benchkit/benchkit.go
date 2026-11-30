// Package benchkit holds the gates, findings and benchmarks every snowflake generator candidate is
// measured by. A candidate's package only adapts its library to Candidate; each one is its own test
// binary, so two libraries never share a process or a package variable.
package benchkit

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// EpochMillis is the epoch every candidate must make IDs on: the design's, which is also bwmarrin's
// default.
const EpochMillis = 1288834974657

// Candidate is one generator library as the benchmark sees it.
type Candidate struct {
	Name string
	// New makes a generator for a node, or refuses a node outside 0..1023.
	New    func(node int) (next func() int64, err error)
	Parse  func(string) (int64, error)
	Format func(int64) string
}

const (
	idText        = "2127372066616274945"
	idValue int64 = 2127372066616274945
	// batch is how many IDs a fresh generator makes without ever waiting: below the 4096 a
	// millisecond holds, so a timed loop measures the generator, not the wait at exhaustion.
	batch      = 4000
	goroutines = 8
	timeShift  = 22
	nodeShift  = 12
	nodeMask   = 1023
)

// Sinks keep the compiler from discarding what a benchmark makes. The concurrent ones are written
// once per goroutine, after its loop, so the write is not what is timed.
var (
	sinkID     int64
	sinkText   string
	sinkShared atomic.Int64
)

// RunGates prints one line per gate, `gate <candidate> <name>: pass` or `gate <candidate> <name>: FAIL
// <why>`, and one finding line. It never fails the test: the winner's rule reads the lines.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	Report(t, c.Name, "unique_increasing", uniqueIncreasing(c))
	Report(t, c.Name, "rate_and_time", rateAndTime(c))
	Report(t, c.Name, "layout", layout(c))
	ratio, err := exhaustionCPU(c)
	if err != nil {
		fmt.Fprintf(t.Output(), "finding %s exhaustion_cpu: unavailable (%v)\n", c.Name, err)
		return
	}
	fmt.Fprintf(t.Output(), "finding %s exhaustion_cpu: %.2f\n", c.Name, ratio)
}

// Report prints a gate's line: pass when err is nil, FAIL with its text otherwise. A candidate's
// package uses it for a gate only that library can answer.
func Report(t *testing.T, candidate, gate string, err error) {
	t.Helper()
	if err != nil {
		fmt.Fprintf(t.Output(), "gate %s %s: FAIL %v\n", candidate, gate, err)
		return
	}
	fmt.Fprintf(t.Output(), "gate %s %s: pass\n", candidate, gate)
}

// uniqueIncreasing: node 1; 8 goroutines of 50 000 IDs; all 400 000 distinct and each goroutine's
// strictly increasing.
func uniqueIncreasing(c Candidate) error {
	const each = 50_000
	next, err := c.New(1)
	if err != nil {
		return err
	}
	made := make([][]int64, goroutines)
	var wg sync.WaitGroup
	for w := range goroutines {
		wg.Go(func() {
			ids := make([]int64, each)
			for i := range ids {
				ids[i] = next()
			}
			made[w] = ids
		})
	}
	wg.Wait()

	var all []int64
	for w, ids := range made {
		for i := 1; i < len(ids); i++ {
			if ids[i] <= ids[i-1] {
				return fmt.Errorf("goroutine %d: ID %d is not above the one before it", w, i)
			}
		}
		all = append(all, ids...)
	}
	slices.Sort(all)
	if distinct := len(slices.Compact(all)); distinct != goroutines*each {
		return fmt.Errorf("%d distinct IDs of %d", distinct, goroutines*each)
	}
	return nil
}

// rateAndTime: 100 000 IDs on one goroutine; at most 4096 per millisecond, and each one's time within
// a millisecond of the wall clock around its call.
func rateAndTime(c Candidate) error {
	const count = 100_000
	next, err := c.New(1)
	if err != nil {
		return err
	}
	perMillisecond := make(map[int64]int)
	for range count {
		before := time.Now().UnixMilli()
		id := next()
		after := time.Now().UnixMilli()

		ms := id >> timeShift
		perMillisecond[ms]++
		if at := ms + EpochMillis; at < before-1 || at > after+1 {
			return fmt.Errorf("ID %d is at %d ms, the call ran between %d and %d", id, at, before, after)
		}
	}
	for ms, n := range perMillisecond {
		if n > 1<<12 {
			return fmt.Errorf("%d IDs in millisecond %d", n, ms)
		}
	}
	return nil
}

// layout: the node sits in bits 12 to 21, and a node outside 0..1023 is refused.
func layout(c Candidate) error {
	for _, node := range []int{0, 1023} {
		next, err := c.New(node)
		if err != nil {
			return fmt.Errorf("node %d refused: %w", node, err)
		}
		if got := (next() >> nodeShift) & nodeMask; got != int64(node) {
			return fmt.Errorf("node %d decodes as %d", node, got)
		}
	}
	for _, node := range []int{-1, 1024} {
		if _, err := c.New(node); err == nil {
			return fmt.Errorf("node %d accepted", node)
		}
	}
	return nil
}

// exhaustionCPU is the process's CPU time over 200 ms of a tight Next loop on one goroutine, divided
// by the wall time: a wait that spins reads near 1, one that sleeps well below.
func exhaustionCPU(c Candidate) (float64, error) {
	next, err := c.New(1)
	if err != nil {
		return 0, err
	}
	before, err := cpuTime()
	if err != nil {
		return 0, err
	}
	start := time.Now()
	for time.Since(start) < 200*time.Millisecond {
		sinkID = next()
	}
	wall := time.Since(start)
	after, err := cpuTime()
	if err != nil {
		return 0, err
	}
	return float64(after-before) / float64(wall), nil
}

func cpuTime() (time.Duration, error) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, err
	}
	user := time.Duration(ru.Utime.Sec)*time.Second + time.Duration(ru.Utime.Usec)*time.Microsecond
	system := time.Duration(ru.Stime.Sec)*time.Second + time.Duration(ru.Stime.Usec)*time.Microsecond
	return user + system, nil
}

// fresh makes a generator off the clock: a new one never waits for its first 4096 IDs.
func fresh(b *testing.B, c Candidate) func() int64 {
	b.Helper()
	b.StopTimer()
	next, err := c.New(1)
	if err != nil {
		b.Fatal(err)
	}
	b.StartTimer()
	return next
}

// Next is one goroutine below the cap (scored).
func Next(b *testing.B, c Candidate) {
	b.ReportAllocs()
	var next func() int64
	i := 0
	for b.Loop() {
		if i%batch == 0 {
			next = fresh(b, c)
		}
		sinkID = next()
		i++
	}
}

// NextContended is 8 goroutines sharing a generator below the cap (scored). b.N counts IDs, so it is
// the one benchmark that loops on b.N: a round is the unit of work, not an iteration.
func NextContended(b *testing.B, c Candidate) {
	b.ReportAllocs()
	for made := 0; made < b.N; {
		n := min(batch, b.N-made)
		next := fresh(b, c)
		var wg sync.WaitGroup
		for w := range goroutines {
			count := n / goroutines
			if w < n%goroutines {
				count++
			}
			wg.Go(func() {
				var last int64
				for range count {
					last = next()
				}
				sinkShared.Store(last)
			})
		}
		wg.Wait()
		made += n
	}
}

// NextSaturated is a tight loop: it runs at the cap of 4096 IDs a millisecond (finding).
func NextSaturated(b *testing.B, c Candidate) {
	b.ReportAllocs()
	next, err := c.New(1)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		sinkID = next()
	}
}

// NextParallelSaturated is the same cap with every CPU asking (finding).
func NextParallelSaturated(b *testing.B, c Candidate) {
	b.ReportAllocs()
	next, err := c.New(1)
	if err != nil {
		b.Fatal(err)
	}
	b.RunParallel(func(pb *testing.PB) {
		var last int64
		for pb.Next() {
			last = next()
		}
		sinkShared.Store(last)
	})
}

// Parse is the candidate's parser on a canonical ID (finding).
func Parse(b *testing.B, c Candidate) {
	b.ReportAllocs()
	for b.Loop() {
		id, err := c.Parse(idText)
		if err != nil {
			b.Fatal(err)
		}
		sinkID = id
	}
}

// Format is the candidate's text of an ID (finding).
func Format(b *testing.B, c Candidate) {
	b.ReportAllocs()
	for b.Loop() {
		sinkText = c.Format(idValue)
	}
}
