package approvals_test

import (
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// envelopeLimit is the manifest envelope's size limit (docs: 512 KiB).
const envelopeLimit = 512 * 1024

// worstEnvelopes are documents of exactly the envelope limit whose parsed form is the largest for
// their size: a value per two bytes. The "signatures" member carries them, so Verifier.OpenGenesis and
// Manifest.Next parse them as part of the envelope before any signature is checked (and then refuse
// the document: the cost is the parse).
func worstEnvelopes() map[string][]byte {
	pad := func(items, prefix, suffix string) []byte {
		head, tail := prefix, suffix
		body := strings.Repeat(items, (envelopeLimit-len(head)-len(tail))/len(items))
		doc := head + body + tail
		// Pad with spaces after the closing brace so that the document is exactly the limit.
		return []byte(doc + strings.Repeat(" ", envelopeLimit-len(doc)))
	}
	return map[string][]byte{
		"integers [1,1,...]":  pad("1,", `{"body":"","signatures":[`, `1]}`),
		"arrays [[],[],...]":  pad("[],", `{"body":"","signatures":[`, `[]]}`),
		"objects [{},{},...]": pad("{},", `{"body":"","signatures":[`, `{}]}`),
	}
}

// heapObjects reads the live-plus-unswept heap in bytes without stopping the world.
func heapObjects(sample []metrics.Sample) uint64 {
	metrics.Read(sample)
	return sample[0].Value.Uint64()
}

// measure runs f once and returns the bytes it allocated in all (TotalAlloc, which never falls and so
// is above any peak) and the peak of the heap while it ran, minus the heap before it, sampled
// every 50 microseconds from another goroutine (so a figure can miss a spike shorter than that).
func measure(f func()) (total, peak uint64) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	base := heapObjects(sample)
	var highest atomic.Uint64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		for {
			if v := heapObjects(s); v > highest.Load() {
				highest.Store(v)
			}
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Microsecond):
			}
		}
	}()
	f()
	close(stop)
	wg.Wait()
	runtime.ReadMemStats(&after)
	if m := highest.Load(); m > base {
		peak = m - base
	}
	return after.TotalAlloc - before.TotalAlloc, peak
}

// TestEnvelopeMemory measures what the docs say a parsed manifest envelope costs (audit S5):
// run `go test -run TestEnvelopeMemory -v -count=1` in this module, on an idle machine, without -race.
// It logs the figures and fails only if the peak is more than 200 times the document, a loose guard
// above the measured one (about 140 times) so that a regression in the reader shows. Method: TotalAlloc is the delta of
// runtime.MemStats around one call; the peak is the highest "/memory/classes/heap/objects:bytes" seen
// by a sampler goroutine during it (live objects plus garbage not yet swept), minus the heap before the
// call, after a forced GC; the best of five runs for each, so one noisy run does not hide a peak.
func TestEnvelopeMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("-race inflates the heap: the figures are for a build without it")
	}
	v, m, _, _, _, _ := setup(t)
	const mib = float64(1 << 20)
	t.Logf("Go %s, GOMAXPROCS %d, GOGC default, document %d bytes", runtime.Version(), runtime.GOMAXPROCS(0), envelopeLimit)
	for name, doc := range worstEnvelopes() {
		paths := map[string]func(){
			"jcs.Parse":   func() { _, _ = jcs.Parse(doc, envelopeLimit) },
			"OpenGenesis": func() { _, _ = v.OpenGenesis(doc) },
			"Next":        func() { _, _ = m.Next(v, doc) },
		}
		for path, call := range paths {
			var totalMax, peakMax uint64
			for i := 0; i < 5; i++ {
				total, peak := measure(call)
				totalMax, peakMax = max(totalMax, total), max(peakMax, peak)
			}
			t.Logf("%-22s %-12s total allocation %6.1f MiB (%.0fx), peak heap %6.1f MiB (%.0fx)",
				name, path, float64(totalMax)/mib, float64(totalMax)/envelopeLimit,
				float64(peakMax)/mib, float64(peakMax)/envelopeLimit)
			if peakMax > 200*envelopeLimit {
				t.Errorf("%s %s: peak heap %d bytes is over 200 times the document", name, path, peakMax)
			}
		}
	}
}
