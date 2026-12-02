// Package benchkit holds what the objectstore benchmarks share: the object sizes, a deterministic
// payload, a reader that hides every shortcut, the MinIO gate and the live-heap measure.
package benchkit

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"sync"
	"testing"
)

// Sizes are the object sizes every Put and Get benchmark runs: a small one (request overhead), one
// part-sized one and one that needs several parts in S3.
var Sizes = []struct {
	Name  string
	Bytes int
}{
	{"1KiB", 1 << 10},
	{"1MiB", 1 << 20},
	{"32MiB", 32 << 20},
}

// Payload returns n pseudo-random bytes (xorshift64): the same n gives the same bytes on every run,
// and they do not compress, so no store or link gains from a pattern.
func Payload(n int) []byte {
	p := make([]byte, n)
	state := uint64(0x9E3779B97F4A7C15)
	for i := range p {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		p[i] = byte(state)
	}
	return p
}

// onlyReader has Read and nothing else: no Len, Seek or WriteTo for a store to size or copy the
// body by.
type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

// OnlyReader hides everything r has beyond Read, so a store sees a stream of unknown length, the
// way a request body arrives.
func OnlyReader(r io.Reader) io.Reader { return onlyReader{r} }

const envMinIO = "OBJECTSTORE_S3_TEST_URL"

var skipNote sync.Once

// NeedMinIO returns the URL of the MinIO to test against, user and secret in its userinfo, or skips
// b. The SKIP line goes to stdout once per process, in the form benchtable reads, so a run with no
// server says why a benchmark is missing.
func NeedMinIO(b testing.TB) *url.URL {
	b.Helper()
	raw := os.Getenv(envMinIO)
	if raw == "" {
		skipNote.Do(func() { fmt.Printf("--- SKIP: %s: needs %s\n", b.Name(), envMinIO) })
		b.Skip("needs " + envMinIO)
	}
	u, err := url.Parse(raw)
	if err != nil {
		b.Fatalf("%s is not a URL", envMinIO)
	}
	return u
}

// SampleEvery is how many bytes a reader lets pass between two calls of LiveHeapGrowth's sample.
const SampleEvery = 8 << 20

// LiveHeapGrowth runs fn and returns the largest live heap it saw minus the live heap before it.
// fn gets sample, which its reader calls every SampleEvery (8 MiB) bytes it hands out: a store that
// buffers shows at least the bytes passed so far. Each sample collects first, so garbage waiting
// for the collector does not count.
func LiveHeapGrowth(fn func(sample func())) uint64 {
	// Two collections: a sync.Pool buffer survives the first in its victim cache.
	runtime.GC()
	baseline := heapLive()
	peak := baseline
	fn(func() {
		if h := heapLive(); h > peak {
			peak = h
		}
	})
	return peak - baseline
}

func heapLive() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
