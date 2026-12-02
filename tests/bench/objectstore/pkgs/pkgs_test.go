package pkgs_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
	"go.g3deon.com/pkgs/objectstore/memory"
	"go.g3deon.com/pkgs/tests/bench/objectstore/benchkit"
)

// These benchmarks measure the Store API of the two drivers that need no server, on its hot paths, so
// a later change can be compared with them. The local ones write to the machine's temporary
// directory, so their times depend on its disk and are only comparable with each other on one machine.

// Results go to package-level variables so the compiler cannot drop the calls.
var (
	sinkInfo  objectstore.Info
	sinkCount int
)

func newMemory(testing.TB) objectstore.Store { return memory.New() }

func newLocal(b testing.TB) objectstore.Store {
	b.Helper()
	s, err := local.Open(local.Config{Root: b.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	return s
}

// put stores payload under key, outside the timed loop of the caller.
func put(b *testing.B, s objectstore.Store, key string, payload []byte) {
	b.Helper()
	if _, err := s.Put(context.Background(), key, bytes.NewReader(payload), objectstore.PutOptions{}); err != nil {
		b.Fatal(err)
	}
}

func benchPut(b *testing.B, open func(testing.TB) objectstore.Store) {
	for _, size := range benchkit.Sizes {
		b.Run(size.Name, func(b *testing.B) {
			s := open(b)
			ctx := context.Background()
			payload := benchkit.Payload(size.Bytes)

			b.SetBytes(int64(size.Bytes))
			b.ReportAllocs()
			for b.Loop() {
				info, err := s.Put(ctx, "o", benchkit.OnlyReader(bytes.NewReader(payload)), objectstore.PutOptions{})
				if err != nil {
					b.Fatal(err)
				}
				sinkInfo = info
			}
		})
	}
}

func benchGet(b *testing.B, open func(testing.TB) objectstore.Store) {
	for _, size := range benchkit.Sizes {
		b.Run(size.Name, func(b *testing.B) {
			s := open(b)
			ctx := context.Background()
			put(b, s, "o", benchkit.Payload(size.Bytes))

			b.SetBytes(int64(size.Bytes))
			b.ReportAllocs()
			for b.Loop() {
				rc, info, err := s.Get(ctx, "o")
				if err != nil {
					b.Fatal(err)
				}
				n, err := io.Copy(io.Discard, rc)
				if err != nil {
					b.Fatal(err)
				}
				if err := rc.Close(); err != nil {
					b.Fatal(err)
				}
				if n != int64(size.Bytes) {
					b.Fatalf("read %d bytes, want %d", n, size.Bytes)
				}
				sinkInfo = info
			}
		})
	}
}

func benchStat(b *testing.B, open func(testing.TB) objectstore.Store) {
	s := open(b)
	ctx := context.Background()
	put(b, s, "o", benchkit.Payload(1<<10))

	b.ReportAllocs()
	for b.Loop() {
		info, err := s.Stat(ctx, "o")
		if err != nil {
			b.Fatal(err)
		}
		sinkInfo = info
	}
}

func benchList100(b *testing.B, open func(testing.TB) objectstore.Store) {
	const keys = 100
	s := open(b)
	ctx := context.Background()
	payload := benchkit.Payload(1 << 10)
	for i := range keys {
		put(b, s, fmt.Sprintf("l/%03d", i), payload)
	}

	b.ReportAllocs()
	for b.Loop() {
		n := 0
		for _, err := range s.List(ctx, "l/") {
			if err != nil {
				b.Fatal(err)
			}
			n++
		}
		if n != keys {
			b.Fatalf("listed %d keys, want %d", n, keys)
		}
		sinkCount = n
	}
}

func BenchmarkMemoryPut(b *testing.B)     { benchPut(b, newMemory) }
func BenchmarkMemoryGet(b *testing.B)     { benchGet(b, newMemory) }
func BenchmarkMemoryStat(b *testing.B)    { benchStat(b, newMemory) }
func BenchmarkMemoryList100(b *testing.B) { benchList100(b, newMemory) }
func BenchmarkLocalPut(b *testing.B)      { benchPut(b, newLocal) }
func BenchmarkLocalGet(b *testing.B)      { benchGet(b, newLocal) }
func BenchmarkLocalStat(b *testing.B)     { benchStat(b, newLocal) }
func BenchmarkLocalList100(b *testing.B)  { benchList100(b, newLocal) }
