package kvstore_test

import (
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore/kvstoretest"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestClock(t *testing.T) {
	t.Parallel()

	c := kvstoretest.NewClock(t0)
	if got := c.Now(); !got.Equal(t0) {
		t.Fatalf("Now() = %v, want %v", got, t0)
	}

	c.Advance(90 * time.Second)
	if got, want := c.Now(), t0.Add(90*time.Second); !got.Equal(want) {
		t.Fatalf("after Advance(90s), Now() = %v, want %v", got, want)
	}

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 100 {
				c.Advance(time.Millisecond)
			}
		})
	}
	wg.Wait()
	if got, want := c.Now(), t0.Add(90*time.Second+1600*time.Millisecond); !got.Equal(want) {
		t.Fatalf("after 1600 concurrent advances, Now() = %v, want %v", got, want)
	}
}
