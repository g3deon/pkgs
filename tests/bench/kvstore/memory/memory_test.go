package memory_test

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/memory"
)

// These benchmarks measure the package's own API through kvstore.Store on the in-memory store, with
// the workload the candidate clients were measured on: a 64-byte value and a 60 s TTL. They have no
// server, so they always run.
const (
	valueBytes = 64
	benchTTL   = 60 * time.Second
	// raceTTL is SetIfAbsent's TTL, see newStore.
	raceTTL = time.Millisecond
)

// newStore returns the store a benchmark runs on. Every other benchmark runs on the real clock.
// SetIfAbsent writes a fresh key per iteration, so with a 60 s TTL the map would grow with b.N and
// the benchmark would measure the garbage collector. Instead it uses a TTL of 1 ms and a fake clock
// that advances 1 ms at each reading: every entry has expired by the next call, and the store's
// own sweep, which runs after a bounded number of writes, keeps the map near 1024 entries.
func newStore(op string) kvstore.Store {
	if op != "SetIfAbsent" {
		return memory.New()
	}
	var ticks atomic.Int64
	base := time.Now()
	return memory.New(memory.WithClock(func() time.Time {
		return base.Add(time.Duration(ticks.Add(1)) * time.Millisecond)
	}))
}

// operation returns the call one iteration makes, after any seeding the benchmark needs.
func operation(ctx context.Context, s kvstore.Store, op string, value []byte) (func() error, error) {
	key := "bench:key"
	switch op {
	case "Get":
		if err := s.Set(ctx, key, value, benchTTL); err != nil {
			return nil, err
		}
		return func() error {
			_, ok, err := s.Get(ctx, key)
			if err == nil && !ok {
				err = errors.New("seeded key is absent")
			}
			return err
		}, nil
	case "Set":
		return func() error { return s.Set(ctx, key, value, benchTTL) }, nil
	case "SetIfAbsent":
		var n atomic.Int64
		return func() error {
			_, err := s.SetIfAbsent(ctx, key+":"+strconv.FormatInt(n.Add(1), 10), value, raceTTL)
			return err
		}, nil
	case "Increment":
		return func() error {
			_, err := s.Increment(ctx, key, benchTTL)
			return err
		}, nil
	}
	return nil, errors.New("unknown operation " + op)
}

func run(b *testing.B, op string, parallel bool) {
	ctx := context.Background()
	s := newStore(op)
	do, err := operation(ctx, s, op, bytes.Repeat([]byte{'v'}, valueBytes))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	if !parallel {
		for range b.N {
			if err := do(); err != nil {
				b.Fatal(err)
			}
		}
		return
	}
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := do(); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func BenchmarkGet(b *testing.B)                 { run(b, "Get", false) }
func BenchmarkSet(b *testing.B)                 { run(b, "Set", false) }
func BenchmarkSetIfAbsent(b *testing.B)         { run(b, "SetIfAbsent", false) }
func BenchmarkIncrement(b *testing.B)           { run(b, "Increment", false) }
func BenchmarkGetParallel(b *testing.B)         { run(b, "Get", true) }
func BenchmarkSetParallel(b *testing.B)         { run(b, "Set", true) }
func BenchmarkSetIfAbsentParallel(b *testing.B) { run(b, "SetIfAbsent", true) }
func BenchmarkIncrementParallel(b *testing.B)   { run(b, "Increment", true) }
