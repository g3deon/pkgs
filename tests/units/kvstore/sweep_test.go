package kvstore_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

func TestMemory_GetRemovesExpired(t *testing.T) {
	s, clk := newMemory()
	ctx := context.Background()
	if err := s.Set(ctx, "k", []byte("v"), time.Second); err != nil {
		t.Fatal(err)
	}
	clk.Advance(time.Second)
	if _, ok, _ := s.Get(ctx, "k"); ok {
		t.Fatal("expired value read")
	}
	if n := s.Len(); n != 0 {
		t.Fatalf("Len() = %d after Get found an expired entry, want 0", n)
	}
}

func TestMemory_SweepBoundsEntries(t *testing.T) {
	s, clk := newMemory()
	ctx := context.Background()
	set := func(key string, ttl time.Duration) {
		t.Helper()
		if err := s.Set(ctx, key, []byte("v"), ttl); err != nil {
			t.Fatal(err)
		}
	}

	for i := range 2000 {
		set(fmt.Sprint("a", i), time.Second)
	}
	if n := s.Len(); n != 2000 {
		t.Fatalf("Len() = %d after 2000 distinct keys, want 2000", n)
	}

	// Every one of them is expired now; a sweep runs inside these 2000 writes and leaves only the
	// live key.
	clk.Advance(2 * time.Second)
	for range 2000 {
		set("live", time.Hour)
	}
	if n := s.Len(); n != 1 {
		t.Fatalf("Len() = %d after the sweep, want 1", n)
	}

	// 999 more keys expire, and 1024 further writes are enough to reach the sweep threshold
	// whatever the count was at the last sweep.
	for i := range 999 {
		set(fmt.Sprint("b", i), time.Second)
	}
	clk.Advance(2 * time.Second)
	for range 1024 {
		set("live", time.Hour)
	}
	if n := s.Len(); n != 1 {
		t.Fatalf("Len() = %d after the second sweep, want 1", n)
	}
}

// TestMemory_SweepThresholdGrowsWithLiveEntries pins the amortization: with many live entries a
// sweep waits for as many writes as the last sweep left, so a write stays O(1) on average. A fixed
// threshold of 1024 would scan all of them every 1024 writes.
func TestMemory_SweepThresholdGrowsWithLiveEntries(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	const live = 3000

	for i := range live {
		if err := s.Set(ctx, fmt.Sprint("live", i), []byte("v"), time.Hour); err != nil {
			t.Fatal(err)
		}
	}

	// Each probe is written after the previous ones have expired, so a sweep shows as a Len that
	// does not grow by one. A sweep runs before its own write is stored, so what it leaves is the
	// live entries and Len is that plus the probe.
	probe := func(i int) (swept bool) {
		t.Helper()
		before := s.Len()
		clk.Advance(2 * time.Millisecond)
		if err := s.Set(ctx, fmt.Sprint("probe", i), []byte("v"), time.Millisecond); err != nil {
			t.Fatal(err)
		}
		return s.Len() != before+1
	}

	var i int
	for ; !probe(i); i++ {
		if i > 2*live {
			t.Fatal("no sweep within the first 6000 writes")
		}
	}
	if n := s.Len(); n != live+1 {
		t.Fatalf("Len() = %d after a sweep, want %d live entries and the probe", n, live)
	}

	// The next sweep needs as many writes as that sweep left.
	writes := 0
	for {
		writes++
		i++
		if probe(i) {
			break
		}
		if writes > 2*live {
			t.Fatal("no second sweep within 6000 writes")
		}
	}
	if writes != live {
		t.Fatalf("second sweep after %d writes, want %d (the entries the first one left)", writes, live)
	}
}

// TestMemory_RefusedWritesDoNotCountTowardSweep: only a write that changes the store counts, so a
// caller hammering a taken marker or a non-counter cannot trigger sweeps.
func TestMemory_RefusedWritesDoNotCountTowardSweep(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	set := func(key string, ttl time.Duration) {
		t.Helper()
		if err := s.Set(ctx, key, []byte("v"), ttl); err != nil {
			t.Fatal(err)
		}
	}

	set("live", time.Hour)   // write 1
	set("gone", time.Second) // write 2
	clk.Advance(2 * time.Second)

	for range 2000 {
		if stored, err := s.SetIfAbsent(ctx, "live", []byte("w"), time.Hour); err != nil || stored {
			t.Fatalf("SetIfAbsent on a taken key = %v, %v; want false, nil", stored, err)
		}
		if _, err := s.Increment(ctx, "live", time.Hour); !fault.Is(err, kvstore.ErrNotCounter) {
			t.Fatalf("Increment on a non-counter: err = %v, want ErrNotCounter", err)
		}
	}
	if n := s.Len(); n != 2 {
		t.Fatalf("Len() = %d after 4000 refused writes, want 2: they must not sweep", n)
	}

	// Writes 3 to 1023 are accepted and sweep nothing; the 1024th does.
	for range 1021 {
		set("live", time.Hour)
	}
	if n := s.Len(); n != 2 {
		t.Fatalf("Len() = %d after 1023 accepted writes, want 2", n)
	}
	set("live", time.Hour)
	if n := s.Len(); n != 1 {
		t.Fatalf("Len() = %d after the 1024th accepted write, want 1", n)
	}
}
