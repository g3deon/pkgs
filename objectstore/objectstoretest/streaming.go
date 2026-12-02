package objectstoretest

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"io"
	"runtime"
	"testing"

	"go.g3deon.com/pkgs/objectstore"
)

const (
	defaultMaxBuffered = 8 << 20
	defaultLargeObject = 64 << 20
	// sampleEvery is how many bytes pass between two looks at the live heap.
	sampleEvery = 8 << 20
)

func (s *suite) maxBuffered() int64 {
	if s.opts.MaxBuffered > 0 {
		return s.opts.MaxBuffered
	}
	return defaultMaxBuffered
}

func (s *suite) largeObject() int64 {
	if s.opts.LargeObject > 0 {
		return s.opts.LargeObject
	}
	return defaultLargeObject
}

// streaming checks that neither Put nor Get holds the object whole. Its subtests are not parallel and
// run before any other group, so nothing else moves the heap while it is measured.
func (s *suite) streaming(t *testing.T) {
	// A store that held the whole object would add LargeObject bytes; if that is no more than the
	// allowance, the check could not tell a buffer from a stream.
	if s.largeObject() <= s.maxBuffered() {
		t.Fatalf("Options.LargeObject (%d) must be larger than MaxBuffered (%d): the streaming check cannot see a buffer of the whole object otherwise",
			s.largeObject(), s.maxBuffered())
	}
	store := s.newStore(t)
	const key = "streaming/large"
	var wantSum []byte // what the Put subtest stored; empty when it did not run

	t.Run("Put", func(t *testing.T) {
		// The store must outlive the measurement: a store that keeps the object on the heap (memory)
		// would otherwise be collected the moment nothing uses it, and take its bytes off the heap.
		defer runtime.KeepAlive(store)
		if s.opts.BuffersPuts {
			t.Skip("the store holds the whole object in a Put (Options.BuffersPuts)")
		}
		size := s.largeObject()
		gen := newGenerator(size)
		info, err := store.Put(bg, key, gen, objectstore.PutOptions{})
		if err != nil {
			t.Fatalf("Put of %d bytes: %v", size, err)
		}
		if info.Size != size || gen.produced != size {
			t.Errorf("Put Size = %d after the body gave %d bytes, want %d", info.Size, gen.produced, size)
		}
		if growth := gen.growth(); growth > s.maxBuffered() {
			t.Errorf("a Put of %d bytes grew the live heap by %d bytes, over the %d allowed (it holds the object, or a part of it that is too large)",
				size, growth, s.maxBuffered())
		}
		wantSum = gen.hash.Sum(nil)
	})

	t.Run("Get", func(t *testing.T) {
		defer runtime.KeepAlive(store) // see Put: the measurement must see the store's own bytes too
		size := s.largeObject()
		if wantSum == nil {
			// The Put subtest was skipped or failed: store the object here, unmeasured.
			gen := newGenerator(size)
			if _, err := store.Put(bg, key, gen, objectstore.PutOptions{}); err != nil {
				t.Fatalf("Put of %d bytes: %v", size, err)
			}
			wantSum = gen.hash.Sum(nil)
		}

		out := newSink()
		rc, info, err := store.Get(bg, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		defer rc.Close()
		if info.Size != size {
			t.Errorf("Get Size = %d, want %d", info.Size, size)
		}
		out.sample() // a Get that buffers inside the call shows here, before the first Read
		// Only Read is used, never the reader's WriteTo: the object arrives in the pieces a caller's
		// loop would see, and the reader is live when each is sampled.
		n, err := io.Copy(out, struct{ io.Reader }{rc})
		if err != nil {
			t.Fatalf("reading %d bytes: %v", size, err)
		}
		out.sample() // the last look, with the reader still open (deferred Close) and the object read
		if n != size {
			t.Errorf("read %d bytes, want %d", n, size)
		}
		if got := out.hash.Sum(nil); !bytes.Equal(got, wantSum) {
			t.Error("the bytes read back do not hash to the bytes written")
		}
		if growth := out.growth(); growth > s.maxBuffered() {
			t.Errorf("a Get of %d bytes grew the live heap by %d bytes, over the %d allowed (it holds the object, or a part of it that is too large)",
				size, growth, s.maxBuffered())
		}
	})
}

// heapLive is the live heap: a collection first, so garbage waiting to be collected does not count.
func heapLive() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// heapWatch keeps the largest live heap seen, sampled each time the bytes passed cross a multiple of
// sampleEvery, and once at the end. A store that buffers shows at least the bytes passed so far.
type heapWatch struct {
	baseline, peak uint64
	next           int64
	ended          bool
}

func newHeapWatch() heapWatch {
	// Two collections: a sync.Pool buffer survives the first in its victim cache, and a baseline that
	// counted it would hide that much growth when a later sample no longer sees it.
	runtime.GC()
	return heapWatch{baseline: heapLive(), next: sampleEvery}
}

// end takes the last sample, once, whatever the size: an object smaller than sampleEvery would
// otherwise never be looked at.
func (w *heapWatch) end() {
	if !w.ended {
		w.ended = true
		w.sample()
	}
}

// at is called with how many bytes have passed.
func (w *heapWatch) at(passed int64) {
	if passed < w.next {
		return
	}
	w.sample()
	for passed >= w.next {
		w.next += sampleEvery
	}
}

func (w *heapWatch) sample() {
	if h := heapLive(); h > w.peak {
		w.peak = h
	}
}

// growth is the largest live heap seen minus the baseline.
func (w *heapWatch) growth() int64 { return int64(w.peak) - int64(w.baseline) }

// generator is a body of size pseudo-random bytes (xorshift64), hashed as they are produced. It
// has only Read, so a store cannot learn its length or copy it by a shortcut.
type generator struct {
	heapWatch
	size, produced int64
	state          uint64
	hash           hash.Hash
}

func newGenerator(size int64) *generator {
	// The baseline is taken last: the heap it measures from already holds the generator.
	g := &generator{size: size, state: 0x9E3779B97F4A7C15, hash: sha256.New()}
	g.heapWatch = newHeapWatch()
	return g
}

func (g *generator) Read(p []byte) (int, error) {
	g.at(g.produced)
	if g.produced >= g.size {
		g.end() // the Put still holds whatever it buffered: this is the Read that returns io.EOF
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), g.size-g.produced)]
	g.fill(p)
	g.hash.Write(p)
	g.produced += int64(len(p))
	return len(p), nil
}

func (g *generator) fill(p []byte) {
	for len(p) >= 8 {
		binary.LittleEndian.PutUint64(p, g.step())
		p = p[8:]
	}
	if len(p) > 0 {
		var tail [8]byte
		binary.LittleEndian.PutUint64(tail[:], g.step())
		copy(p, tail[:])
	}
}

func (g *generator) step() uint64 {
	x := g.state
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	g.state = x
	return x
}

// sink is a writer that hashes what it receives. It has only Write, so io.Copy uses its own buffer.
type sink struct {
	heapWatch
	n    int64
	hash hash.Hash
}

func newSink() *sink {
	w := &sink{hash: sha256.New()}
	w.heapWatch = newHeapWatch()
	return w
}

func (w *sink) Write(p []byte) (int, error) {
	if w.n == 0 {
		w.sample() // after the first Read: a reader that buffers everything on it shows here
	}
	w.at(w.n)
	w.hash.Write(p)
	w.n += int64(len(p))
	return len(p), nil
}
