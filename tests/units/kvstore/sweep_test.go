package kvstore_test

import (
	"context"
	"fmt"
	"testing"
	"time"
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
