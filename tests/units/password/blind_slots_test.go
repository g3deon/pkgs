package password_test

// Blind tests of the slot rule, written from the package's go doc alone:
//
//	Hash and Verify share MaxConcurrent slots of Memory KiB each [...] Verify [...] holds one
//	slot per Memory KiB of the stored hash, rounded up: a hash made with older, higher settings
//	still verifies, waiting for as many slots as it needs, and one costlier than every slot
//	together takes them all and runs alone [...] Iterations make a hash slower, not heavier,
//	so they do not count.
//
// A slot being held is observed only through probes: a call whose weight is known, run with a
// short deadline, that times out twice in a row while a slow "holder" call is still running. A
// holder is a Verify of a forged stored hash (random salt and key, so it always ends in
// ErrMismatch) whose memory sets its weight and whose iterations set how long it runs. Times are
// calibrated at run time, so the same test works with and without -race.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
)

// blindSlotsHolderTarget is how long a holder should run at least.
const blindSlotsHolderTarget = 400 * time.Millisecond

// blindSlotsCalibration is measured once: the cost of one KiB-iteration of Argon2id on this
// machine (with or without -race) and a slot size that lets a one-slot holder at 64 iterations
// run for about blindSlotsHolderTarget.
var blindSlotsCalibration struct {
	once     sync.Once
	nsPerKiB float64
	slot     uint32
	err      error
}

func blindSlotsCalibrate(t *testing.T) (nsPerKiB float64, slot uint32) {
	t.Helper()
	c := &blindSlotsCalibration
	c.once.Do(func() {
		h, err := password.New(password.Config{Memory: 8192, Iterations: 1, MaxConcurrent: 1})
		if err != nil {
			c.err = err
			return
		}
		const m, iters = 8192, 2
		encoded := blindSlotsForged(m, iters)
		best := time.Duration(math.MaxInt64)
		for range 3 {
			start := time.Now()
			err := h.Verify(context.Background(), "calibration", encoded)
			d := time.Since(start)
			if !fault.Is(err, password.ErrMismatch) {
				c.err = fmt.Errorf("calibration Verify = %v, want ErrMismatch", err)
				return
			}
			best = min(best, d)
		}
		c.nsPerKiB = float64(best.Nanoseconds()) / float64(m*iters)
		// A small memory is cheaper per KiB than 8 MiB (it fits in the caches), so the slot size
		// is measured again at the size it picks, until the size stops growing; otherwise a holder
		// ends early on some CPUs (fixed by the lead, 2026-12-06, after CI's amd64 runners).
		slot := uint64(0)
		for range 6 {
			s := uint64(math.Ceil(float64(blindSlotsHolderTarget.Nanoseconds()) / (64 * c.nsPerKiB)))
			s = min(max((s+7)/8*8, 256), 8192)
			if s <= slot {
				break
			}
			slot = s
			hs, err := password.New(password.Config{Memory: uint32(slot), Iterations: 1, MaxConcurrent: 1})
			if err != nil {
				c.err = err
				return
			}
			const it = 8
			encoded := blindSlotsForged(uint32(slot), it)
			best := time.Duration(math.MaxInt64)
			for range 3 {
				start := time.Now()
				_ = hs.Verify(context.Background(), "calibration", encoded)
				best = min(best, time.Since(start))
			}
			c.nsPerKiB = float64(best.Nanoseconds()) / float64(slot*it)
		}
		c.slot = uint32(slot)
	})
	if c.err != nil {
		t.Fatalf("calibration: %v", c.err)
	}
	return c.nsPerKiB, c.slot
}

// blindSlotsCost estimates how long one hash of m KiB and iters iterations takes.
func blindSlotsCost(t *testing.T, m, iters uint32) time.Duration {
	ns, _ := blindSlotsCalibrate(t)
	return time.Duration(ns * float64(m) * float64(iters))
}

// blindSlotsLimit is a probe's deadline. It bounds only the wait for slots (a started hash runs to
// its end whatever the context), so twice the probe's cost is enough. It was 4 times: then a holder
// for a probe of three slots needed about 72 iterations, over the 64 a hash may have, and on CI's
// two-CPU runners the holder ended before the probes could see it (fixed by the lead, 2026-12-06).
func blindSlotsLimit(t *testing.T, m, iters uint32) time.Duration {
	return max(30*time.Millisecond, 2*blindSlotsCost(t, m, iters))
}

// blindSlotsIters picks the iterations that make a hash of m KiB last about d, within 1 to 64.
func blindSlotsIters(t *testing.T, m uint32, d time.Duration) uint32 {
	ns, _ := blindSlotsCalibrate(t)
	it := math.Ceil(float64(d.Nanoseconds()) / (ns * float64(m)))
	return uint32(min(max(it, 1), 64))
}

// blindSlotsForged is a canonical PHC string with a random salt and key: Verify parses it and
// hashes with its parameters, then answers ErrMismatch for any password.
func blindSlotsForged(m, iters uint32) string {
	salt, key := make([]byte, 16), make([]byte, 32)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(key)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=1$%s$%s", m, iters,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func blindSlotsNew(t *testing.T, cfg password.Config) *password.Hasher {
	t.Helper()
	h, err := password.New(cfg)
	if err != nil {
		t.Fatalf("New(%+v) = %v", cfg, err)
	}
	return h
}

// blindSlotsHolder is a call running in its own goroutine.
type blindSlotsHolder struct {
	done chan struct{}
	err  error
}

func (hd *blindSlotsHolder) alive() bool {
	select {
	case <-hd.done:
		return false
	default:
		return true
	}
}

// blindSlotsHold runs call in a goroutine; the test waits for it on cleanup, so no hash burns
// CPU under the next test.
func blindSlotsHold(t *testing.T, call func() error) *blindSlotsHolder {
	t.Helper()
	hd := &blindSlotsHolder{done: make(chan struct{})}
	go func() {
		defer close(hd.done)
		hd.err = call()
	}()
	t.Cleanup(func() {
		select {
		case <-hd.done:
		case <-time.After(60 * time.Second):
			t.Error("a holder call did not return within 60 s (hang)")
		}
	})
	return hd
}

// blindSlotsWait waits for a holder and checks it ended as a Verify of a forged hash or a Hash
// should: verified (ErrMismatch or nil), never refused.
func blindSlotsWait(t *testing.T, hd *blindSlotsHolder) {
	t.Helper()
	select {
	case <-hd.done:
	case <-time.After(60 * time.Second):
		t.Fatal("a holder call did not return within 60 s (hang)")
	}
	if hd.err != nil && !fault.Is(hd.err, password.ErrMismatch) {
		t.Errorf("holder call = %v, want it run to the end (nil or ErrMismatch), never refused", hd.err)
	}
}

type blindSlotsOutcome int

const (
	blindSlotsRan blindSlotsOutcome = iota
	blindSlotsBlocked
	blindSlotsUnexpected
)

// blindSlotsProbe is a call of known weight run under a short deadline.
type blindSlotsProbe struct {
	name string
	try  func() (blindSlotsOutcome, error)
}

// blindSlotsClassify reads what a call that waited under a deadline returned.
func blindSlotsClassify(err error) blindSlotsOutcome {
	switch {
	case err == nil || fault.Is(err, password.ErrMismatch):
		return blindSlotsRan
	case fault.Is(err, password.ErrTimeout) && errors.Is(err, context.DeadlineExceeded):
		return blindSlotsBlocked
	default:
		return blindSlotsUnexpected
	}
}

// blindSlotsVerifyProbe verifies a forged hash of m KiB at one iteration: it weighs
// ceil(m / Memory) slots and is cheap.
func blindSlotsVerifyProbe(t *testing.T, h *password.Hasher, m uint32) *blindSlotsProbe {
	encoded := blindSlotsForged(m, 1)
	limit := blindSlotsLimit(t, m, 1)
	return &blindSlotsProbe{
		name: fmt.Sprintf("Verify of m=%d", m),
		try: func() (blindSlotsOutcome, error) {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			err := h.Verify(ctx, "probe", encoded)
			return blindSlotsClassify(err), err
		},
	}
}

// blindSlotsUntilHeld probes blocked until it times out twice in a row while hd runs. It
// reports held when that happened and ranCount, the times blocked ran while hd was running.
func blindSlotsUntilHeld(t *testing.T, hd *blindSlotsHolder, blocked *blindSlotsProbe) (held bool, ranCount int) {
	t.Helper()
	consecutive := 0
	giveUp := time.Now().Add(60 * time.Second) // a holder that hangs without holding slots
	for consecutive < 2 {
		if time.Now().After(giveUp) {
			t.Fatalf("%s never timed out twice in a row within 60 s while the holder ran", blocked.name)
		}
		o, err := blocked.try()
		if !hd.alive() {
			return false, ranCount
		}
		switch o {
		case blindSlotsBlocked:
			consecutive++
		case blindSlotsRan:
			consecutive = 0
			ranCount++
		default:
			t.Fatalf("%s returned %v, want it to run or time out", blocked.name, err)
		}
	}
	return true, ranCount
}

// blindSlotsObserve checks, while a holder started by start runs, that blocked times out twice in
// a row (the holder holds at least what blocked misses) and then, when runs is not nil, that runs
// completes (the holder holds no more). An attempt whose holder ends too early is inconclusive and
// is retried; three attempts are made at most.
func blindSlotsObserve(t *testing.T, start func() *blindSlotsHolder, blocked, runs *blindSlotsProbe) {
	t.Helper()
	var reasons []string
	for attempt := 1; attempt <= 3; attempt++ {
		hd := start()
		held, ranCount := blindSlotsUntilHeld(t, hd, blocked)
		if !held {
			blindSlotsWait(t, hd)
			if ranCount >= 3 {
				reasons = append(reasons, fmt.Sprintf(
					"attempt %d: %s ran %d times while the holder ran: the holder held fewer slots than the doc says",
					attempt, blocked.name, ranCount))
			} else {
				reasons = append(reasons, fmt.Sprintf(
					"attempt %d: inconclusive, the holder ended before two timeouts in a row (machine too slow or loaded?)", attempt))
			}
			t.Logf("retrying: %s", reasons[len(reasons)-1])
			continue
		}
		if runs == nil {
			blindSlotsWait(t, hd)
			return
		}
		ranAlive, blockedAlive := false, 0
		for range 3 {
			o, err := runs.try()
			if !hd.alive() {
				break
			}
			if o == blindSlotsRan {
				ranAlive = true
				break
			}
			if o == blindSlotsUnexpected {
				t.Fatalf("%s returned %v, want it to run", runs.name, err)
			}
			blockedAlive++
		}
		blindSlotsWait(t, hd)
		if ranAlive {
			return
		}
		if blockedAlive == 3 {
			reasons = append(reasons, fmt.Sprintf(
				"attempt %d: %s timed out 3 times while the holder ran: the holder held more slots than the doc says",
				attempt, runs.name))
		} else {
			reasons = append(reasons, fmt.Sprintf(
				"attempt %d: inconclusive, the holder ended before %s could be tried (machine too slow or loaded?)",
				attempt, runs.name))
		}
		t.Logf("retrying: %s", reasons[len(reasons)-1])
	}
	t.Errorf("slot observation failed:\n  %s", strings.Join(reasons, "\n  "))
}

// blindSlotsVerifyHolder starts a Verify of a forged m KiB hash lasting about d.
func blindSlotsVerifyHolder(t *testing.T, h *password.Hasher, m uint32, d time.Duration) func() *blindSlotsHolder {
	iters := blindSlotsIters(t, m, d)
	return func() *blindSlotsHolder {
		encoded := blindSlotsForged(m, iters)
		return blindSlotsHold(t, func() error { return h.Verify(context.Background(), "holder", encoded) })
	}
}

// blindSlotsHolderTime is how long a holder must run for probes with deadlines up to limit.
func blindSlotsHolderTime(limit time.Duration) time.Duration {
	return max(blindSlotsHolderTarget, 6*limit)
}

// "Verify [...] holds one slot per Memory KiB of the stored hash, rounded up". For each stored
// memory with expected weight w, a hasher of w+1 slots is used: while the holder runs, a two-slot
// probe must time out (it holds at least w) and a one-slot probe must run (it holds at most w).
func TestBlindSlotsVerifyHoldsOneSlotPerMemoryRoundedUp(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	half := max(s/2/8*8, 8)
	cases := []struct {
		name   string
		memory uint32
		weight int
	}{
		{"half a slot rounds up to one", half, 1},
		{"exactly one slot", s, 1},
		{"one KiB over one slot rounds up to two", s + 1, 2},
		{"exactly two slots", 2 * s, 2},
		{"8 KiB over two slots rounds up to three", 2*s + 8, 3},
		{"exactly three slots", 3 * s, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: tc.weight + 1})
			blocked := blindSlotsVerifyProbe(t, h, s+8) // two slots
			runs := blindSlotsVerifyProbe(t, h, 8)      // one slot
			d := blindSlotsHolderTime(blindSlotsLimit(t, s+8, 1))
			blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, tc.memory, d), blocked, runs)
		})
	}
}

// "rounded up": a stored hash far smaller than a slot (8 KiB, the least the format allows) still
// takes one slot, never zero: with the only slot held, it waits.
func TestBlindSlotsTinyStoredHashStillTakesASlot(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 1})
	blocked := blindSlotsVerifyProbe(t, h, 8)
	d := blindSlotsHolderTime(blindSlotsLimit(t, 8, 1))
	blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, s, d), blocked, nil)
}

// "Iterations make a hash slower, not heavier, so they do not count": a stored hash of one slot
// at 64 iterations (64 times the hasher's) still holds one slot.
func TestBlindSlotsIterationsDoNotCount(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
	blocked := blindSlotsVerifyProbe(t, h, s+8)
	runs := blindSlotsVerifyProbe(t, h, 8)
	start := func() *blindSlotsHolder {
		encoded := blindSlotsForged(s, 64)
		return blindSlotsHold(t, func() error { return h.Verify(context.Background(), "holder", encoded) })
	}
	blindSlotsObserve(t, start, blocked, runs)
}

// "Hash and Verify share MaxConcurrent slots of Memory KiB each": a running Hash holds exactly one
// slot, which a Verify must wait for.
func TestBlindSlotsHashHoldsOneSlot(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	probeLimit := blindSlotsLimit(t, s+8, 1)
	iters := blindSlotsIters(t, s, blindSlotsHolderTime(probeLimit))
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: iters, MaxConcurrent: 2})
	blocked := blindSlotsVerifyProbe(t, h, s+8)
	runs := blindSlotsVerifyProbe(t, h, 8)
	start := func() *blindSlotsHolder {
		return blindSlotsHold(t, func() error {
			encoded, err := h.Hash(context.Background(), "holder")
			if err == nil && !strings.HasPrefix(encoded, "$argon2id$") {
				return fmt.Errorf("Hash returned %q", encoded)
			}
			return err
		})
	}
	blindSlotsObserve(t, start, blocked, runs)
}

// "Hash and Verify share MaxConcurrent slots": with every slot held by Verify calls, a Hash waits
// and times out, returning no hash.
func TestBlindSlotsHashWaitsForAVerifySlot(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 1})
	limit := blindSlotsLimit(t, s, 1)
	blocked := &blindSlotsProbe{
		name: "Hash",
		try: func() (blindSlotsOutcome, error) {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			encoded, err := h.Hash(ctx, "probe")
			o := blindSlotsClassify(err)
			if o == blindSlotsBlocked && encoded != "" {
				return blindSlotsUnexpected, fmt.Errorf("Hash timed out but returned %q", encoded)
			}
			return o, err
		},
	}
	blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, s, blindSlotsHolderTime(limit)), blocked, nil)
}

// "one costlier than every slot together takes them all and runs alone": a stored hash of exactly
// every slot, of one KiB more, and of half as much again, each leaves no slot for a one-slot call
// while it runs, and is verified (ErrMismatch), never refused.
func TestBlindSlotsCostlierThanEverySlotTakesThemAll(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	cases := []struct {
		name   string
		memory uint32
	}{
		{"exactly every slot", 2 * s},
		{"one KiB over every slot", 2*s + 1},
		{"one and a half times every slot", 3 * s},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
			blocked := blindSlotsVerifyProbe(t, h, 8)
			d := blindSlotsHolderTime(blindSlotsLimit(t, 8, 1))
			blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, tc.memory, d), blocked, nil)
		})
	}
	// "runs alone": a second oversized Verify waits for the first.
	t.Run("a second oversized Verify waits", func(t *testing.T) {
		h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
		blocked := blindSlotsVerifyProbe(t, h, 2*s+8)
		d := blindSlotsHolderTime(blindSlotsLimit(t, 2*s+8, 1))
		blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, 2*s+8, d), blocked, nil)
	})
}

// "waiting for as many slots as it needs [...] takes them all and runs alone": with one slot of
// two held, a stored hash needing both, or costlier than both, waits, while a one-slot call runs.
func TestBlindSlotsCostlyVerifyWaitsForEverySlot(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	cases := []struct {
		name   string
		memory uint32
	}{
		{"needs every slot", s + 8},
		{"costlier than every slot", 2*s + 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
			blocked := blindSlotsVerifyProbe(t, h, tc.memory)
			runs := blindSlotsVerifyProbe(t, h, 8)
			d := blindSlotsHolderTime(blindSlotsLimit(t, tc.memory, 1))
			blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, s, d), blocked, runs)
		})
	}
}

// The doc's own example: "from 19 MiB to 16 MiB, a hash made with the defaults weighs two slots".
// On a hasher of 16 MiB and three slots, a stored default hash leaves one slot: a two-slot call
// waits and a one-slot call runs.
func TestBlindSlotsDefaultHashWeighsTwoSixteenMiBSlots(t *testing.T) {
	const slot, defaults = 16384, 19456
	h := blindSlotsNew(t, password.Config{Memory: slot, Iterations: 1, MaxConcurrent: 3})
	blocked := blindSlotsVerifyProbe(t, h, slot+8)
	runs := blindSlotsVerifyProbe(t, h, 8)
	d := blindSlotsHolderTime(blindSlotsLimit(t, slot+8, 1))
	blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, defaults, d), blocked, runs)
}

// "a hash made with older, higher settings still verifies [...] it is never refused" (and
// NeedsRehash never lowers it): real hashes made with more memory than one slot, than every slot,
// and with more iterations, verify on a smaller hasher, and NeedsRehash is false for each.
func TestBlindSlotsHigherSettingsStillVerify(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	small := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, cfg := range []password.Config{
		{Memory: s + 1, Iterations: 1},
		{Memory: 2 * s, Iterations: 2},
		{Memory: 3 * s, Iterations: 3},
		{Memory: 19456, Iterations: 2}, // the defaults
	} {
		t.Run(fmt.Sprintf("m=%d,t=%d", cfg.Memory, cfg.Iterations), func(t *testing.T) {
			big := blindSlotsNew(t, cfg)
			encoded, err := big.Hash(ctx, "correct horse")
			if err != nil {
				t.Fatalf("Hash = %v", err)
			}
			if err := small.Verify(ctx, "correct horse", encoded); err != nil {
				t.Errorf("Verify(right password) on a smaller hasher = %v, want nil", err)
			}
			if err := small.Verify(ctx, "wrong horse", encoded); !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify(wrong password) on a smaller hasher = %v, want ErrMismatch", err)
			}
			if small.NeedsRehash(encoded) {
				t.Error("NeedsRehash of a hash with higher settings = true, want false")
			}
		})
	}
}

// blindSlotsGroupProbe runs several costly Verify calls at once, each ending by end (a deadline
// or a cancellation), and reports blocked only when every one of them waited and gave up as want.
func blindSlotsGroupProbe(t *testing.T, h *password.Hasher, memories []uint32, cancelAfter bool) *blindSlotsProbe {
	limit := time.Duration(0)
	for _, m := range memories {
		limit = max(limit, blindSlotsLimit(t, m, 1))
	}
	return &blindSlotsProbe{
		name: fmt.Sprintf("%d concurrent costly Verify calls", len(memories)),
		try: func() (blindSlotsOutcome, error) {
			errs := make([]error, len(memories))
			var wg sync.WaitGroup
			for i, m := range memories {
				encoded := blindSlotsForged(m, 1)
				wg.Go(func() {
					var ctx context.Context
					var cancel context.CancelFunc
					if cancelAfter {
						ctx, cancel = context.WithCancel(context.Background())
						timer := time.AfterFunc(limit, cancel)
						defer timer.Stop()
					} else {
						ctx, cancel = context.WithTimeout(context.Background(), limit)
					}
					defer cancel()
					errs[i] = h.Verify(ctx, "waiter", encoded)
				})
			}
			wg.Wait()
			for _, err := range errs {
				switch {
				case err == nil || fault.Is(err, password.ErrMismatch):
					return blindSlotsRan, err
				case !cancelAfter && fault.Is(err, password.ErrTimeout) && errors.Is(err, context.DeadlineExceeded):
				case cancelAfter && fault.Is(err, password.ErrCanceled) && errors.Is(err, context.Canceled):
				default:
					return blindSlotsUnexpected, err
				}
			}
			return blindSlotsBlocked, nil
		},
	}
}

// "a context ending while waiting gives ErrTimeout and nothing hashed" and the slots a waiter may
// have taken come back: with one slot of three held, costly waiters (needing all three, or more)
// time out, and right after, still with the holder running, a call needing both free slots runs.
func TestBlindSlotsTimedOutWaitersGiveSlotsBack(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 3})
	group := []uint32{2*s + 8, 2*s + 8, 3*s + 8, 3*s + 8, 2*s + 8}
	blocked := blindSlotsGroupProbe(t, h, group, false)
	runs := blindSlotsVerifyProbe(t, h, s+8)
	d := blindSlotsHolderTime(blindSlotsLimit(t, 3*s+8, 1))
	blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, s, d), blocked, runs)
}

// "A context that [...] ends while Hash waits for or takes a slot, is ErrCanceled": canceled
// costly waiters give back what they took, as timed-out ones do.
func TestBlindSlotsCanceledWaitersGiveSlotsBack(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 3})
	group := []uint32{2*s + 8, 3*s + 8, 2*s + 8, 3*s + 8}
	blocked := blindSlotsGroupProbe(t, h, group, true)
	runs := blindSlotsVerifyProbe(t, h, s+8)
	d := blindSlotsHolderTime(blindSlotsLimit(t, 3*s+8, 1))
	blindSlotsObserve(t, blindSlotsVerifyHolder(t, h, s, d), blocked, runs)
}

// "A context that is over, or that ends while Hash waits for or takes a slot, is ErrCanceled or
// ErrTimeout and nothing was hashed", for Hash and for Verify ("The context [...] treated as in
// Hash"): with every slot held, a Verify of the right password times out or is canceled instead
// of answering nil, and Hash returns no hash; once the holder ends the same Verify is nil.
func TestBlindSlotsContextEndingWhileWaitingHashesNothing(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 1})
	maker := blindSlotsNew(t, password.Config{Memory: 8, Iterations: 1})
	real, err := maker.Hash(context.Background(), "right")
	if err != nil {
		t.Fatalf("Hash = %v", err)
	}
	limit := blindSlotsLimit(t, s, 1)
	held := blindSlotsVerifyProbe(t, h, 8)

	for attempt := 1; ; attempt++ {
		hd := blindSlotsVerifyHolder(t, h, s, blindSlotsHolderTime(limit))()
		ok, _ := blindSlotsUntilHeld(t, hd, held)
		if !ok {
			blindSlotsWait(t, hd)
			if attempt == 3 {
				t.Fatal("inconclusive: the holder never held its slot for two probes in a row")
			}
			continue
		}

		type result struct {
			name    string
			err     error
			encoded string
		}
		var results []result

		ctx, cancel := context.WithTimeout(context.Background(), limit)
		results = append(results, result{name: "Verify, deadline", err: h.Verify(ctx, "right", real)})
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), limit)
		enc, err := h.Hash(ctx, "right")
		results = append(results, result{name: "Hash, deadline", err: err, encoded: enc})
		cancel()
		ctx, cancel = context.WithCancel(context.Background())
		timer := time.AfterFunc(limit, cancel)
		results = append(results, result{name: "Verify, canceled", err: h.Verify(ctx, "right", real)})
		timer.Stop()
		cancel()
		ctx, cancel = context.WithCancel(context.Background())
		timer = time.AfterFunc(limit, cancel)
		enc, err = h.Hash(ctx, "right")
		results = append(results, result{name: "Hash, canceled", err: err, encoded: enc})
		timer.Stop()
		cancel()

		if !hd.alive() {
			blindSlotsWait(t, hd)
			if attempt == 3 {
				t.Fatal("inconclusive: the holder ended before every waiting call was tried")
			}
			continue
		}
		blindSlotsWait(t, hd)
		for _, r := range results {
			canceled := strings.HasSuffix(r.name, "canceled")
			switch {
			case canceled && !(fault.Is(r.err, password.ErrCanceled) && errors.Is(r.err, context.Canceled)):
				t.Errorf("%s while waiting = %v, want ErrCanceled wrapping context.Canceled", r.name, r.err)
			case !canceled && !(fault.Is(r.err, password.ErrTimeout) && errors.Is(r.err, context.DeadlineExceeded)):
				t.Errorf("%s while waiting = %v, want ErrTimeout wrapping context.DeadlineExceeded", r.name, r.err)
			}
			if r.encoded != "" {
				t.Errorf("%s while waiting returned a hash %q, want none", r.name, r.encoded)
			}
		}
		after, cancelAfter := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelAfter()
		if err := h.Verify(after, "right", real); err != nil {
			t.Errorf("Verify(right password) after the holder ended = %v, want nil", err)
		}
		return
	}
}

// "A context that is over [...] is ErrCanceled or ErrTimeout and nothing was hashed": with every
// slot free, a context already over still fails, even for the right password.
func TestBlindSlotsContextOverBeforeTheCall(t *testing.T) {
	h := blindSlotsNew(t, password.Config{Memory: 8, Iterations: 1, MaxConcurrent: 2})
	real, err := h.Hash(context.Background(), "right")
	if err != nil {
		t.Fatalf("Hash = %v", err)
	}
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()

	if enc, err := h.Hash(expired, "right"); enc != "" || !fault.Is(err, password.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Hash(expired) = %q, %v; want \"\", ErrTimeout wrapping DeadlineExceeded", enc, err)
	}
	if err := h.Verify(expired, "right", real); !fault.Is(err, password.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Verify(expired, right password) = %v, want ErrTimeout wrapping DeadlineExceeded", err)
	}
	if enc, err := h.Hash(canceled, "right"); enc != "" || !fault.Is(err, password.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Errorf("Hash(canceled) = %q, %v; want \"\", ErrCanceled wrapping Canceled", enc, err)
	}
	if err := h.Verify(canceled, "right", real); !fault.Is(err, password.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Errorf("Verify(canceled, right password) = %v, want ErrCanceled wrapping Canceled", err)
	}
	// None of those took a slot for good: both slots are free.
	ctx, cancel3 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel3()
	if err := h.Verify(ctx, "right", blindSlotsForged(16, 1)); !fault.Is(err, password.ErrMismatch) {
		t.Errorf("Verify needing both slots afterwards = %v, want ErrMismatch", err)
	}
}

// Slots come back after every kind of answer: mismatches, invalid hashes, too-long passwords and
// contexts already over, many times in a row and from two goroutines, then a call needing every
// slot still runs within its deadline.
func TestBlindSlotsEveryAnswerGivesSlotsBack(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
	all := s + 8 // two slots: every slot
	long := strings.Repeat("a", 1025)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	ctx, cancelAll := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelAll()

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for g := range 2 {
		wg.Go(func() {
			for i := range 10 {
				m := all
				if g == 1 {
					m = 8
				}
				if err := h.Verify(ctx, "wrong", blindSlotsForged(m, 1)); !fault.Is(err, password.ErrMismatch) {
					errs <- fmt.Errorf("goroutine %d, Verify %d = %v, want ErrMismatch", g, i, err)
					return
				}
				if err := h.Verify(ctx, "x", "$argon2id$v=19$m=8,t=1,p=1$bad"); !fault.Is(err, password.ErrInvalidHash) {
					errs <- fmt.Errorf("Verify(invalid hash) = %v, want ErrInvalidHash", err)
					return
				}
				if err := h.Verify(ctx, long, blindSlotsForged(all, 1)); !fault.Is(err, password.ErrPasswordTooLong) {
					errs <- fmt.Errorf("Verify(1025 bytes) = %v, want ErrPasswordTooLong", err)
					return
				}
				if _, err := h.Hash(ctx, long); !fault.Is(err, password.ErrPasswordTooLong) {
					errs <- fmt.Errorf("Hash(1025 bytes) = %v, want ErrPasswordTooLong", err)
					return
				}
				if err := h.Verify(expired, "x", blindSlotsForged(all, 1)); !fault.Is(err, password.ErrTimeout) {
					errs <- fmt.Errorf("Verify(expired) = %v, want ErrTimeout", err)
					return
				}
				if _, err := h.Hash(ctx, "fine"); err != nil {
					errs <- fmt.Errorf("Hash = %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	for range 2 {
		probe := blindSlotsVerifyProbe(t, h, all)
		if o, err := probe.try(); o != blindSlotsRan {
			t.Errorf("Verify needing every slot after the burst = %v, want it to run (a slot was not given back)", err)
		}
	}
}

// "A password over 1024 bytes is refused (ErrPasswordTooLong) before it waits for a slot": with
// every slot held, Hash and Verify of 1025 bytes answer at once, while 1024 bytes is accepted and
// so waits (and times out).
func TestBlindSlotsTooLongIsRefusedWithoutWaiting(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 1})
	stored := blindSlotsForged(8, 1)
	limit := blindSlotsLimit(t, s, 1)
	held := blindSlotsVerifyProbe(t, h, 8)
	over, exact := strings.Repeat("p", 1025), strings.Repeat("p", 1024)

	for attempt := 1; ; attempt++ {
		hd := blindSlotsVerifyHolder(t, h, s, blindSlotsHolderTime(limit))()
		ok, _ := blindSlotsUntilHeld(t, hd, held)
		if !ok {
			blindSlotsWait(t, hd)
			if attempt == 3 {
				t.Fatal("inconclusive: the holder never held its slot for two probes in a row")
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		_, hashOver := h.Hash(ctx, over)
		verifyOver := h.Verify(ctx, over, stored)
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), limit)
		_, hashExact := h.Hash(ctx, exact)
		cancel()
		ctx, cancel = context.WithTimeout(context.Background(), limit)
		verifyExact := h.Verify(ctx, exact, stored)
		cancel()
		alive := hd.alive()
		blindSlotsWait(t, hd)
		if !alive {
			if attempt == 3 {
				t.Fatal("inconclusive: the holder ended before every call was tried")
			}
			continue
		}
		if !fault.Is(hashOver, password.ErrPasswordTooLong) {
			t.Errorf("Hash(1025 bytes) with every slot held = %v, want ErrPasswordTooLong at once", hashOver)
		}
		if !fault.Is(verifyOver, password.ErrPasswordTooLong) {
			t.Errorf("Verify(1025 bytes) with every slot held = %v, want ErrPasswordTooLong at once", verifyOver)
		}
		for name, err := range map[string]error{"Hash(1024 bytes)": hashExact, "Verify(1024 bytes)": verifyExact} {
			if !fault.Is(err, password.ErrTimeout) {
				t.Errorf("%s with every slot held = %v, want ErrTimeout (accepted, so it waits)", name, err)
			}
		}
		return
	}
}

// Inference, not a doc sentence: the slots a Verify needs come from the parsed stored hash, so a
// hash that does not parse (ErrInvalidHash) cannot wait for a slot. With every slot held it
// answers within a short deadline instead of timing out.
func TestBlindSlotsInvalidHashIsRefusedWithoutWaiting(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 1})
	limit := blindSlotsLimit(t, s, 1)
	held := blindSlotsVerifyProbe(t, h, 8)
	invalid := []string{
		"not a hash",
		"$argon2id$v=19$m=4,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U", // m below the minimum
		"$argon2id$v=19$m=9999999999,t=1,p=1$c2FsdHNhbHRzYWx0c2FsdA$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
		"$argon2id$v=19$m=8,t=65,p=1$c2FsdHNhbHRzYWx0c2FsdA$a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2V5a2U",
	}
	for attempt := 1; ; attempt++ {
		hd := blindSlotsVerifyHolder(t, h, s, blindSlotsHolderTime(limit))()
		ok, _ := blindSlotsUntilHeld(t, hd, held)
		if !ok {
			blindSlotsWait(t, hd)
			if attempt == 3 {
				t.Fatal("inconclusive: the holder never held its slot for two probes in a row")
			}
			continue
		}
		errs := make([]error, len(invalid))
		for i, enc := range invalid {
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			errs[i] = h.Verify(ctx, "x", enc)
			cancel()
		}
		alive := hd.alive()
		blindSlotsWait(t, hd)
		if !alive {
			if attempt == 3 {
				t.Fatal("inconclusive: the holder ended before every call was tried")
			}
			continue
		}
		for i, err := range errs {
			if !fault.Is(err, password.ErrInvalidHash) {
				t.Errorf("Verify(invalid hash %d) with every slot held = %v, want ErrInvalidHash without waiting", i, err)
			}
		}
		return
	}
}

// No deadlock between costly calls: Verify calls of one slot, two, every slot and more than every
// slot, mixed with Hash calls, all released at once (some with tiny deadlines that end while they
// wait), all return within a watchdog, and afterwards a call needing every slot runs.
func TestBlindSlotsNoDeadlockAmongCostlyCalls(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	const slots = 3
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: slots})
	type call struct {
		memory uint32 // 0 is a Hash
		count  int
	}
	mix := []call{{8, 4}, {s + 8, 4}, {2*s + 8, 3}, {3*s + 8, 3}, {4 * s, 1}, {0, 4}}
	var work time.Duration
	for _, c := range mix {
		m := c.memory
		if m == 0 {
			m = s
		}
		work += time.Duration(c.count) * blindSlotsCost(t, m, 1)
	}
	watchdog := max(10*time.Second, 40*work)

	for round := range 5 {
		gate := make(chan struct{})
		type answer struct {
			memory uint32
			short  bool
			err    error
		}
		answers := make(chan answer, 64)
		var wg sync.WaitGroup
		i := 0
		for _, c := range mix {
			for range c.count {
				short := round >= 3 && i%2 == 0 // the last rounds give half of the calls tiny deadlines
				i++
				m, wait := c.memory, time.Duration(i%4+1)*time.Millisecond
				wg.Go(func() {
					ctx, cancel := context.Background(), context.CancelFunc(func() {})
					if short {
						ctx, cancel = context.WithTimeout(ctx, wait)
					}
					defer cancel()
					<-gate
					var err error
					if m == 0 {
						_, err = h.Hash(ctx, "mixed")
					} else {
						err = h.Verify(ctx, "mixed", blindSlotsForged(m, 1))
					}
					answers <- answer{memory: m, short: short, err: err}
				})
			}
		}
		finished := make(chan struct{})
		go func() { wg.Wait(); close(finished) }()
		close(gate)
		select {
		case <-finished:
		case <-time.After(watchdog):
			t.Fatalf("round %d: the calls did not all return within %v (deadlock?)", round, watchdog)
		}
		close(answers)
		for a := range answers {
			ok := a.err == nil || fault.Is(a.err, password.ErrMismatch)
			if a.short {
				ok = ok || (fault.Is(a.err, password.ErrTimeout) && errors.Is(a.err, context.DeadlineExceeded))
			}
			if !ok {
				t.Errorf("round %d: call with m=%d (0 is Hash), short deadline %v = %v", round, a.memory, a.short, a.err)
			}
		}
	}
	for _, m := range []uint32{2*s + 8, 3*s + 8} {
		if o, err := blindSlotsVerifyProbe(t, h, m).try(); o != blindSlotsRan {
			t.Errorf("Verify of m=%d after the rounds = %v, want it to run (slots not given back)", m, err)
		}
	}
}

// Several costlier-than-every-slot Verify calls released at once all finish, none refused, within a
// watchdog (liveness only; that they run alone is CostlierThanEverySlotTakesThemAll's last case).
func TestBlindSlotsSeveralOversizedVerifiesTakeTurns(t *testing.T) {
	_, s := blindSlotsCalibrate(t)
	h := blindSlotsNew(t, password.Config{Memory: s, Iterations: 1, MaxConcurrent: 2})
	const n = 6
	m := 3*s + 8
	iters := blindSlotsIters(t, m, 50*time.Millisecond)
	watchdog := max(15*time.Second, 20*n*blindSlotsCost(t, m, iters))
	errs := make(chan error, n)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for range n {
		encoded := blindSlotsForged(m, iters)
		wg.Go(func() {
			<-gate
			errs <- h.Verify(context.Background(), "x", encoded)
		})
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	close(gate)
	select {
	case <-finished:
	case <-time.After(watchdog):
		t.Fatalf("%d oversized Verify calls did not all return within %v (deadlock?)", n, watchdog)
	}
	close(errs)
	for err := range errs {
		if !fault.Is(err, password.ErrMismatch) {
			t.Errorf("oversized Verify = %v, want ErrMismatch (verified, never refused)", err)
		}
	}
}
