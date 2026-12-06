package password_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
)

// slowConfig is one slot and a hash that takes long enough (a few hundred milliseconds, more under
// -race) for a test to call the hasher while it is busy.
var slowConfig = password.Config{Memory: 131072, Iterations: 4, MaxConcurrent: 1}

// holdSlot starts a hash on h that keeps its only slot for the rest of the test, returns once the slot
// is taken, and returns the function that waits for the hash to end.
func holdSlot(t *testing.T, h *password.Hasher) (wait func()) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := h.Hash(context.Background(), "the holder")
		done <- err
	}()
	waitAllSlotsHeld(t, h)
	return func() {
		t.Helper()
		if err := <-done; err != nil {
			t.Errorf("the hash that held the slot failed: %v", err)
		}
	}
}

// waitAllSlotsHeld returns once every slot of h is taken, seen by a probe that times out waiting for
// one, instead of guessing how long the scheduler takes. It needs two timeouts in a row, since one
// could be a probe that was too slow to start on a loaded machine. A probe that finds a slot free
// hashes, and the loop tries again. The probe is a Hash, so a test about Verify stays about Verify.
func waitAllSlotsHeld(t *testing.T, h *password.Hasher) {
	t.Helper()
	giveUp := time.Now().Add(30 * time.Second)
	for timeouts := 0; timeouts < 2; {
		if time.Now().After(giveUp) {
			t.Fatal("the slots were not all held within 30 s")
		}
		ctx, cancel := withShortDeadline(t)
		_, err := h.Hash(ctx, "probe")
		cancel()
		switch {
		case fault.Is(err, password.ErrTimeout):
			timeouts++
		case err == nil:
			timeouts = 0
		default:
			t.Fatalf("probe Hash error = %v", err)
		}
	}
}

func withShortDeadline(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 10*time.Millisecond)
}

// finishes fails the test when call does not return within 10 s: a slot that never comes back, or a
// call that blocks, becomes a failure instead of a hung suite.
func finishes(t *testing.T, what string, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return within 10 s", what)
	}
}

func TestCap_ContextEndsWhileWaiting(t *testing.T) {
	t.Parallel()
	h := newHasher(t, slowConfig)
	wait := holdSlot(t, h)
	defer wait()

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := withShortDeadline(t)
		defer cancel()
		got, err := h.Hash(ctx, "waiting")
		if !fault.Is(err, password.ErrTimeout) {
			t.Fatalf("Hash error = %v, want ErrTimeout", err)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Hash error = %v, want it to wrap context.DeadlineExceeded", err)
		}
		if got != "" {
			t.Errorf("Hash = %q, want nothing hashed", got)
		}
	})

	t.Run("Verify waits for a slot", func(t *testing.T) {
		// A fresh deadline, live when Verify starts, so only the held slot can make it time out; a
		// Verify that took no slot would hash validStored and answer ErrMismatch.
		ctx, cancel := withShortDeadline(t)
		defer cancel()
		if err := h.Verify(ctx, "waiting", validStored); !fault.Is(err, password.ErrTimeout) {
			t.Errorf("Verify error = %v, want ErrTimeout", err)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(10*time.Millisecond, cancel)
		got, err := h.Hash(ctx, "waiting")
		if !fault.Is(err, password.ErrCanceled) {
			t.Fatalf("Hash error = %v, want ErrCanceled", err)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Hash error = %v, want it to wrap context.Canceled", err)
		}
		if got != "" {
			t.Errorf("Hash = %q, want nothing hashed", got)
		}
	})
}

// endsOnWait is a context that is live until someone asks for its Done channel and over from then on,
// though the channel never closes. A hasher asks for it only to wait for a slot, so the context ends
// exactly while a free slot is being taken: the moment a select may pick the slot over the end.
type endsOnWait struct {
	context.Context
	err    error
	waited atomic.Bool
	never  chan struct{}
}

func newEndsOnWait(err error) *endsOnWait {
	return &endsOnWait{Context: context.Background(), err: err, never: make(chan struct{})}
}

func (c *endsOnWait) Done() <-chan struct{} {
	c.waited.Store(true)
	return c.never
}

func (c *endsOnWait) Err() error {
	if c.waited.Load() {
		return c.err
	}
	return nil
}

func TestCap_ContextEndsWhileTakingTheSlot_NothingHashed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveErr  error
		wantCode fault.Code
	}{
		{"deadline", context.DeadlineExceeded, password.ErrTimeout},
		{"canceled", context.Canceled, password.ErrCanceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newHasher(t, password.Config{Memory: 8, Iterations: 1, MaxConcurrent: 1})
			stored := mustHash(t, h, "right")

			// Each call is guarded: a refused call that kept the only slot would block the next one
			// forever, since this context's Done never closes.
			finishes(t, "Hash", func() {
				got, err := h.Hash(newEndsOnWait(tt.giveErr), "right")
				if !fault.Is(err, tt.wantCode) || !errors.Is(err, tt.giveErr) {
					t.Errorf("Hash error = %v, want %v wrapping %v", err, tt.wantCode, tt.giveErr)
				}
				if got != "" {
					t.Errorf("Hash = %q, want nothing hashed", got)
				}
			})
			finishes(t, "Verify after the refused Hash", func() {
				// The right password: a nil error would mean the hash was computed.
				err := h.Verify(newEndsOnWait(tt.giveErr), "right", stored)
				if !fault.Is(err, tt.wantCode) || !errors.Is(err, tt.giveErr) {
					t.Errorf("Verify error = %v, want %v wrapping %v", err, tt.wantCode, tt.giveErr)
				}
			})

			// The slot those calls took was given back: the only one is free for the next call.
			finishes(t, "a Hash after the refused calls", func() {
				if _, err := h.Hash(context.Background(), "right"); err != nil {
					t.Errorf("Hash error = %v", err)
				}
			})
		})
	}
}

func TestCap_ContextAlreadyEnded_NothingHashed(t *testing.T) {
	t.Parallel()
	h := fastHasher(t)
	stored := mustHash(t, h, "right")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	tests := []struct {
		name     string
		giveCtx  context.Context
		wantCode fault.Code
		wantErr  error
	}{
		{"canceled", canceled, password.ErrCanceled, context.Canceled},
		{"expired", expired, password.ErrTimeout, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The slot is free, so only the context can be why nothing happens.
			got, err := h.Hash(tt.giveCtx, "right")
			if !fault.Is(err, tt.wantCode) || !errors.Is(err, tt.wantErr) {
				t.Errorf("Hash error = %v, want %v wrapping %v", err, tt.wantCode, tt.wantErr)
			}
			if got != "" {
				t.Errorf("Hash = %q, want nothing hashed", got)
			}
			// The right password: a nil error would mean the hash was computed.
			err = h.Verify(tt.giveCtx, "right", stored)
			if !fault.Is(err, tt.wantCode) || !errors.Is(err, tt.wantErr) {
				t.Errorf("Verify error = %v, want %v wrapping %v", err, tt.wantCode, tt.wantErr)
			}
		})
	}
}

// The cap is MaxConcurrent, neither less nor more: two holders verify a slow hash on a hasher of two
// slots, and both must get a slot at once (each gives up after half a hash, so with one slot the
// second would time out behind the first); once both slots are held, a third call times out (with
// more slots, the probes and the third call would hash). The stored hash costs the hasher's Memory,
// so each holder takes one slot; its 64 iterations make it slow, not heavier, and keep a probe (one
// iteration) cheap, so a probe that wins a slot before a holder starts is out of the way at once.
func TestCap_NoMoreThanMaxConcurrent(t *testing.T) {
	t.Parallel()
	const mem = 2048
	// The costly hash also measures how long one takes here, -race and load included.
	start := time.Now()
	costly := mustHash(t, newHasher(t, password.Config{Memory: mem, Iterations: 64, MaxConcurrent: 1}), "right")
	oneHash := time.Since(start)

	h := newHasher(t, password.Config{Memory: mem, Iterations: 1, MaxConcurrent: 2})
	holders := make(chan error, 2)
	for range 2 {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), oneHash/2)
			defer cancel()
			holders <- h.Verify(ctx, "right", costly)
		}()
	}

	waitAllSlotsHeld(t, h)
	ctx, cancel := withShortDeadline(t)
	defer cancel()
	if got, err := h.Hash(ctx, "third"); !fault.Is(err, password.ErrTimeout) || got != "" {
		t.Errorf("third Hash = %q, %v; want nothing hashed and ErrTimeout while both slots are held", got, err)
	}

	for range 2 {
		if err := <-holders; err != nil {
			t.Errorf("holder Verify error = %v, want nil: two slots let both run at once", err)
		}
	}
}

// A stored hash costlier than the hasher's Memory holds one slot per Memory, rounded up, and at most
// every slot, so MaxConcurrent × Memory bounds a Verify that follows older, higher settings too. Here
// a 128 MiB hash on a hasher of 8 KiB and three slots takes all three: a single Verify leaves no slot
// for a probe, and it still verifies.
func TestCap_CostlyStoredHashHoldsEverySlotItNeeds(t *testing.T) {
	t.Parallel()
	costly := mustHash(t, newHasher(t, slowConfig), "right")
	h := newHasher(t, password.Config{Memory: 8, Iterations: 1, MaxConcurrent: 3})

	holder := make(chan error, 1)
	go func() { holder <- h.Verify(context.Background(), "right", costly) }()

	waitAllSlotsHeld(t, h)
	ctx, cancel := withShortDeadline(t)
	defer cancel()
	if got, err := h.Hash(ctx, "probe"); !fault.Is(err, password.ErrTimeout) || got != "" {
		t.Errorf("Hash = %q, %v; want ErrTimeout while one costly Verify holds every slot", got, err)
	}
	if err := <-holder; err != nil {
		t.Errorf("costly Verify error = %v, want nil: a hash costlier than every slot runs alone", err)
	}
}

// A Verify that needs several slots and gives up while it has taken only some gives them all back.
// One slot is held by a slow Verify of the hasher's own cost; a Verify of a hash twice that cost takes
// the free slot, waits for the other and times out; then the free slot must be free again.
func TestCap_PartialTakeIsGivenBack(t *testing.T) {
	t.Parallel()
	const mem = 16384
	slow := mustHash(t, newHasher(t, password.Config{Memory: mem, Iterations: 64, MaxConcurrent: 1}), "right")
	double := mustHash(t, newHasher(t, password.Config{Memory: 2 * mem, Iterations: 1, MaxConcurrent: 1}), "right")
	h := newHasher(t, password.Config{Memory: mem, Iterations: 1, MaxConcurrent: 2})

	holder := make(chan error, 1)
	go func() { holder <- h.Verify(context.Background(), "right", slow) }()
	defer func() {
		if err := <-holder; err != nil {
			t.Errorf("holder Verify error = %v", err)
		}
	}()
	waitOneSlotHeld(t, h, double)

	ctx, cancel := withShortDeadline(t)
	defer cancel()
	if err := h.Verify(ctx, "right", double); !fault.Is(err, password.ErrTimeout) {
		t.Fatalf("Verify of the double hash error = %v, want ErrTimeout while a slot is held", err)
	}
	finishes(t, "a Hash on the slot the timed-out Verify gave back", func() {
		if _, err := h.Hash(context.Background(), "after"); err != nil {
			t.Errorf("Hash error = %v", err)
		}
	})
}

// waitOneSlotHeld returns once a Verify of stored, which needs both of h's two slots, times out twice
// in a row: one slot is held. A Verify that finds both free hashes, and the loop tries again.
func waitOneSlotHeld(t *testing.T, h *password.Hasher, stored string) {
	t.Helper()
	giveUp := time.Now().Add(30 * time.Second)
	for timeouts := 0; timeouts < 2; {
		if time.Now().After(giveUp) {
			t.Fatal("the slot was not held within 30 s")
		}
		ctx, cancel := withShortDeadline(t)
		_, err := h.Hash(ctx, "probe")
		cancel()
		switch {
		case fault.Is(err, password.ErrTimeout):
			// A probe too slow to start on a loaded machine, or the holder not started yet: try again.
			timeouts = 0
			continue
		case err != nil:
			t.Fatalf("probe Hash error = %v", err)
		}
		ctx, cancel = withShortDeadline(t)
		err = h.Verify(ctx, "right", stored)
		cancel()
		switch {
		case fault.Is(err, password.ErrTimeout):
			timeouts++
		case err == nil:
			timeouts = 0
		default:
			t.Fatalf("probe Verify error = %v", err)
		}
	}
}

// A stored hash whose cost is not a multiple of Memory rounds up: 8 KiB over one slot's Memory takes
// two, so the bound holds for any stored cost. One slow Verify of it leaves no slot for a probe.
func TestCap_StoredCostRoundsUp(t *testing.T) {
	t.Parallel()
	const mem = 8192
	stored := mustHash(t, newHasher(t, password.Config{Memory: mem + 8, Iterations: 64, MaxConcurrent: 1}), "right")
	h := newHasher(t, password.Config{Memory: mem, Iterations: 1, MaxConcurrent: 2})

	holder := make(chan error, 1)
	go func() { holder <- h.Verify(context.Background(), "right", stored) }()
	waitAllSlotsHeld(t, h)
	if err := <-holder; err != nil {
		t.Errorf("Verify error = %v", err)
	}
}

// Costly Verify calls that each need several slots, mixed with Hash calls that need one, all finish:
// two of them never hold part of the slots each and wait for each other.
func TestCap_SeveralCostlyVerifiesDoNotDeadlock(t *testing.T) {
	t.Parallel()
	const mem = 8192
	double := mustHash(t, newHasher(t, password.Config{Memory: 2 * mem, Iterations: 1, MaxConcurrent: 1}), "right")
	h := newHasher(t, password.Config{Memory: mem, Iterations: 1, MaxConcurrent: 3})

	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			if i%2 == 0 {
				if err := h.Verify(context.Background(), "right", double); err != nil {
					t.Errorf("Verify error = %v", err)
				}
				return
			}
			if _, err := h.Hash(context.Background(), "right"); err != nil {
				t.Errorf("Hash error = %v", err)
			}
		})
	}
	finishes(t, "6 costly Verify and 6 Hash calls on 3 slots", wg.Wait)
}

// The slots come back after every outcome of a call (a hash, a match, a mismatch), with more callers
// than slots, and nobody stays waiting. A leaked slot would hang it, which the guard turns into a
// failure.
func TestCap_SlotsComeBack(t *testing.T) {
	t.Parallel()
	h := newHasher(t, password.Config{Memory: 8192, Iterations: 1, MaxConcurrent: 2})
	stored := mustHash(t, h, "right")

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			switch i % 3 {
			case 0:
				if _, err := h.Hash(ctx, "right"); err != nil {
					t.Errorf("Hash error = %v", err)
				}
			case 1:
				if err := h.Verify(ctx, "right", stored); err != nil {
					t.Errorf("Verify error = %v", err)
				}
			default:
				if err := h.Verify(ctx, "wrong", stored); !fault.Is(err, password.ErrMismatch) {
					t.Errorf("Verify error = %v, want ErrMismatch", err)
				}
			}
		}()
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("8 callers on 2 slots did not finish in 30 s: a slot was not released")
	}
}

// Only New makes a Hasher: one declared as a zero value has no slots, and a call that needs one
// panics at once instead of blocking forever.
func TestHasher_NotMadeByNew_Panics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(h *password.Hasher)
	}{
		{"Hash", func(h *password.Hasher) { _, _ = h.Hash(context.Background(), "right") }},
		{"Verify", func(h *password.Hasher) { _ = h.Verify(context.Background(), "right", validStored) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var h password.Hasher
			var recovered any
			finishes(t, tt.name+" on a zero Hasher", func() {
				defer func() { recovered = recover() }()
				tt.call(&h)
			})
			if recovered == nil {
				t.Fatalf("%s on a zero Hasher did not panic", tt.name)
			}
			if text := fmt.Sprint(recovered); !strings.Contains(text, "password:") || !strings.Contains(text, "New") {
				t.Errorf("panic = %q, want a message of package password naming New", text)
			}
		})
	}
}
