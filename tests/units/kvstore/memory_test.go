package kvstore_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/kvstoretest"
	"go.g3deon.com/pkgs/kvstore/memory"
)

func newMemory() (*memory.Store, *kvstoretest.Clock) {
	clk := kvstoretest.NewClock(t0)
	return memory.New(memory.WithClock(clk.Now)), clk
}

// writes are the three methods that take a TTL, by their op name.
var writes = map[string]func(s *memory.Store, key string, ttl time.Duration) error{
	"set": func(s *memory.Store, key string, ttl time.Duration) error {
		return s.Set(context.Background(), key, []byte("v"), ttl)
	},
	"setIfAbsent": func(s *memory.Store, key string, ttl time.Duration) error {
		_, err := s.SetIfAbsent(context.Background(), key, []byte("v"), ttl)
		return err
	},
	"increment": func(s *memory.Store, key string, ttl time.Duration) error {
		_, err := s.Increment(context.Background(), key, ttl)
		return err
	},
}

func TestMemory_ImplementsStore(t *testing.T) {
	t.Parallel()

	var _ kvstore.Store = memory.New()
}

func TestMemory_ExactExpiry(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	if err := s.Set(ctx, "k", []byte("v"), time.Second); err != nil {
		t.Fatal(err)
	}

	clk.Advance(time.Second - time.Nanosecond)
	got, ok, err := s.Get(ctx, "k")
	if err != nil || !ok || string(got) != "v" {
		t.Fatalf("1ns before expiry: Get = %q, %v, %v; want \"v\", true, nil", got, ok, err)
	}

	clk.Advance(time.Nanosecond)
	got, ok, err = s.Get(ctx, "k")
	if err != nil || ok || got != nil {
		t.Fatalf("at expiry: Get = %q, %v, %v; want nil, false, nil", got, ok, err)
	}
}

func TestMemory_TTLRoundedUpToMillisecond(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		giveTTL      time.Duration
		wantAliveFor time.Duration
	}{
		{"1ns", time.Nanosecond, time.Millisecond},
		{"1500us", 1500 * time.Microsecond, 2 * time.Millisecond},
		{"2ms", 2 * time.Millisecond, 2 * time.Millisecond},
	}
	for method, write := range writes {
		for _, tt := range tests {
			t.Run(method+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				s, clk := newMemory()
				if err := write(s, "k", tt.giveTTL); err != nil {
					t.Fatal(err)
				}
				clk.Advance(tt.wantAliveFor - time.Nanosecond)
				if _, ok, _ := s.Get(context.Background(), "k"); !ok {
					t.Fatal("absent 1ns before the rounded expiry")
				}
				clk.Advance(time.Nanosecond)
				if _, ok, _ := s.Get(context.Background(), "k"); ok {
					t.Fatal("present at the rounded expiry")
				}
			})
		}
	}
}

func TestMemory_MaxTTLDoesNotOverflow(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	if err := s.Set(ctx, "k", []byte("v"), time.Duration(1<<63-1)); err != nil {
		t.Fatal(err)
	}
	clk.Advance(1000 * 24 * time.Hour)
	if _, ok, _ := s.Get(ctx, "k"); !ok {
		t.Fatal("a value set for the longest duration expired")
	}
}

func TestMemory_FixedWindow(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	count := func(want int64) {
		t.Helper()
		got, err := s.Increment(ctx, "k", 10*time.Second)
		if err != nil || got != want {
			t.Fatalf("Increment = %d, %v; want %d, nil", got, err, want)
		}
	}

	count(1)
	clk.Advance(6 * time.Second)
	count(2)
	clk.Advance(4 * time.Second)
	if _, ok, _ := s.Get(ctx, "k"); ok {
		t.Fatal("the second Increment extended the window")
	}
	count(1)
}

func TestMemory_Increment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveValue  string
		wantReason string // empty when the increment works
		wantCount  int64
	}{
		{"negative", "-5", "", -4},
		{"zero", "0", "", 1},
		{"positive", "41", "", 42},
		{"leading zero", "01", "Not an integer", 0},
		{"plus sign", "+5", "Not an integer", 0},
		{"space", " 5", "Not an integer", 0},
		{"negative zero", "-0", "Not an integer", 0},
		{"text", "abc", "Not an integer", 0},
		{"empty", "", "Not an integer", 0},
		{"too big for int64", "9223372036854775808", "Not an integer", 0},
		{"max int64", "9223372036854775807", "Overflow", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, clk := newMemory()
			ctx := context.Background()
			if err := s.Set(ctx, "k", []byte(tt.giveValue), time.Minute); err != nil {
				t.Fatal(err)
			}
			clk.Advance(10 * time.Second)

			got, err := s.Increment(ctx, "k", time.Hour)
			if tt.wantReason == "" {
				if err != nil || got != tt.wantCount {
					t.Fatalf("Increment = %d, %v; want %d, nil", got, err, tt.wantCount)
				}
			} else {
				if !fault.Is(err, kvstore.ErrNotCounter) {
					t.Fatalf("err = %v, want ErrNotCounter", err)
				}
				want := "91002 The value is not a counter op=increment reason=" + tt.wantReason
				if err.Error() != want {
					t.Fatalf("err = %q, want %q", err, want)
				}
			}

			// The expiry stays the first one (50 s left) whether the increment worked or not.
			clk.Advance(50*time.Second - time.Nanosecond)
			if _, ok, _ := s.Get(ctx, "k"); !ok {
				t.Fatal("the value expired early")
			}
			clk.Advance(time.Nanosecond)
			if _, ok, _ := s.Get(ctx, "k"); ok {
				t.Fatal("the value outlived its first expiry")
			}
		})
	}
}

func TestMemory_RefusedIncrementKeepsValue(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	if err := s.Set(ctx, "k", []byte("abc"), time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Increment(ctx, "k", time.Minute); err == nil {
		t.Fatal("want an error")
	}
	got, ok, err := s.Get(ctx, "k")
	if err != nil || !ok || string(got) != "abc" {
		t.Fatalf("Get = %q, %v, %v; want \"abc\", true, nil", got, ok, err)
	}
}

func TestMemory_SetIfAbsent(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()

	if stored, err := s.SetIfAbsent(ctx, "k", []byte("first"), time.Minute); err != nil || !stored {
		t.Fatalf("first SetIfAbsent = %v, %v; want true, nil", stored, err)
	}
	clk.Advance(30 * time.Second)
	if stored, err := s.SetIfAbsent(ctx, "k", []byte("second"), time.Hour); err != nil || stored {
		t.Fatalf("second SetIfAbsent = %v, %v; want false, nil", stored, err)
	}
	if got, _, _ := s.Get(ctx, "k"); string(got) != "first" {
		t.Fatalf("Get = %q, want \"first\"", got)
	}
	// The refused call did not move the expiry.
	clk.Advance(30 * time.Second)
	if _, ok, _ := s.Get(ctx, "k"); ok {
		t.Fatal("a refused SetIfAbsent extended the expiry")
	}
	if stored, err := s.SetIfAbsent(ctx, "k", []byte("third"), time.Minute); err != nil || !stored {
		t.Fatalf("SetIfAbsent after expiry = %v, %v; want true, nil", stored, err)
	}
}

func TestMemory_SetReplacesValueAndExpiry(t *testing.T) {
	t.Parallel()

	s, clk := newMemory()
	ctx := context.Background()
	_ = s.Set(ctx, "k", []byte("a"), time.Second)
	clk.Advance(500 * time.Millisecond)
	_ = s.Set(ctx, "k", []byte("b"), time.Second)
	clk.Advance(900 * time.Millisecond)
	if got, ok, _ := s.Get(ctx, "k"); !ok || string(got) != "b" {
		t.Fatalf("Get = %q, %v; want \"b\", true", got, ok)
	}
}

func TestMemory_Delete(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	_ = s.Set(ctx, "k", []byte("v"), time.Minute)
	for range 2 {
		if err := s.Delete(ctx, "k"); err != nil {
			t.Fatalf("Delete = %v, want nil (also for a missing key)", err)
		}
	}
	if _, ok, _ := s.Get(ctx, "k"); ok {
		t.Fatal("the key survived Delete")
	}
}

func TestMemory_CopiesValues(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	in := []byte("abc")
	_ = s.Set(ctx, "k", in, time.Minute)
	in[0] = 'X'

	out, _, _ := s.Get(ctx, "k")
	if string(out) != "abc" {
		t.Fatalf("a change to the caller's slice reached the store: %q", out)
	}
	out[1] = 'Y'
	again, _, _ := s.Get(ctx, "k")
	if string(again) != "abc" {
		t.Fatalf("a change to a returned slice reached the store: %q", again)
	}
}

func TestMemory_NilValueIsEmpty(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	if err := s.Set(ctx, "k", nil, time.Minute); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get(ctx, "k")
	if err != nil || !ok || got == nil || len(got) != 0 {
		t.Fatalf("Get = %#v, %v, %v; want a non-nil empty slice, true, nil", got, ok, err)
	}
}

func TestMemory_AnyBytesInKeys(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	keys := []string{"a\x00b", "a\nb", "a b", "a\xffb", "a\x00", "a", strings.Repeat("k", kvstore.MaxKeyBytes)}
	for i, k := range keys {
		if err := s.Set(ctx, k, []byte{byte(i)}, time.Minute); err != nil {
			t.Fatalf("Set(%q): %v", k, err)
		}
	}
	for i, k := range keys {
		got, ok, err := s.Get(ctx, k)
		if err != nil || !ok || len(got) != 1 || got[0] != byte(i) {
			t.Fatalf("Get(%q) = %v, %v, %v; want [%d], true, nil", k, got, ok, err, i)
		}
	}
}

func TestMemory_InvalidArguments(t *testing.T) {
	t.Parallel()

	longKey := strings.Repeat("k", kvstore.MaxKeyBytes+1)
	bigValue := make([]byte, kvstore.MaxValueBytes+1)
	ctx := context.Background()

	// call runs one method with the given parts; each method uses only what it takes.
	type call func(s *memory.Store, key string, value []byte, ttl time.Duration) error
	methods := map[string]call{
		"get": func(s *memory.Store, key string, _ []byte, _ time.Duration) error {
			_, _, err := s.Get(ctx, key)
			return err
		},
		"set": func(s *memory.Store, key string, value []byte, ttl time.Duration) error {
			return s.Set(ctx, key, value, ttl)
		},
		"setIfAbsent": func(s *memory.Store, key string, value []byte, ttl time.Duration) error {
			_, err := s.SetIfAbsent(ctx, key, value, ttl)
			return err
		},
		"increment": func(s *memory.Store, key string, _ []byte, ttl time.Duration) error {
			_, err := s.Increment(ctx, key, ttl)
			return err
		},
		"delete": func(s *memory.Store, key string, _ []byte, _ time.Duration) error {
			return s.Delete(ctx, key)
		},
	}
	takesValue := map[string]bool{"set": true, "setIfAbsent": true}
	takesTTL := map[string]bool{"set": true, "setIfAbsent": true, "increment": true}

	tests := []struct {
		name       string
		giveKey    string
		giveValue  []byte
		giveTTL    time.Duration
		wantReason string
		// onlyWithValue and onlyWithTTL limit the case to the methods that take a value or a TTL.
		onlyWithValue bool
		onlyWithTTL   bool
	}{
		{name: "empty key", giveKey: "", giveValue: []byte("v"), giveTTL: time.Second, wantReason: "Empty key"},
		{name: "key too long", giveKey: longKey, giveValue: []byte("v"), giveTTL: time.Second, wantReason: "Key too long"},
		{name: "value too large", giveKey: "k", giveValue: bigValue, giveTTL: time.Second, wantReason: "Value too large", onlyWithValue: true},
		{name: "zero TTL", giveKey: "k", giveValue: []byte("v"), giveTTL: 0, wantReason: "TTL not positive", onlyWithTTL: true},
		{name: "negative TTL", giveKey: "k", giveValue: []byte("v"), giveTTL: -time.Nanosecond, wantReason: "TTL not positive", onlyWithTTL: true},
		// The key is checked before the value, and the value before the TTL.
		{name: "empty key and big value", giveKey: "", giveValue: bigValue, giveTTL: 0, wantReason: "Empty key"},
		{name: "big value and zero TTL", giveKey: "k", giveValue: bigValue, giveTTL: 0, wantReason: "Value too large", onlyWithValue: true, onlyWithTTL: true},
	}
	for op, run := range methods {
		for _, tt := range tests {
			if tt.onlyWithValue && !takesValue[op] || tt.onlyWithTTL && !takesTTL[op] {
				continue
			}
			t.Run(op+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				s, _ := newMemory()
				err := run(s, tt.giveKey, tt.giveValue, tt.giveTTL)
				if !fault.Is(err, kvstore.ErrInvalidArgument) {
					t.Fatalf("err = %v, want ErrInvalidArgument", err)
				}
				want := fmt.Sprintf("91001 Invalid key-value store argument op=%s reason=%s", op, tt.wantReason)
				if err.Error() != want {
					t.Fatalf("err = %q, want %q", err, want)
				}
				if n := s.Len(); n != 0 {
					t.Fatalf("Len() = %d after a refused call, want 0", n)
				}
			})
		}
	}
}

func TestMemory_LimitsAreAccepted(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	key := strings.Repeat("k", kvstore.MaxKeyBytes)
	value := make([]byte, kvstore.MaxValueBytes)
	if err := s.Set(ctx, key, value, time.Second); err != nil {
		t.Fatalf("Set at both limits: %v", err)
	}
	if stored, err := s.SetIfAbsent(ctx, key, value, time.Second); err != nil || stored {
		t.Fatalf("SetIfAbsent at both limits = %v, %v; want false, nil", stored, err)
	}
	got, ok, err := s.Get(ctx, key)
	if err != nil || !ok || len(got) != kvstore.MaxValueBytes {
		t.Fatalf("Get = %d bytes, %v, %v", len(got), ok, err)
	}
}

func TestMemory_CheckOrder(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	t.Run("closed store, canceled context", func(t *testing.T) {
		t.Parallel()

		s, _ := newMemory()
		_ = s.Close()

		_, _, err := s.Get(canceled, "")
		if !fault.Is(err, kvstore.ErrInvalidArgument) {
			t.Fatalf("empty key: err = %v, want ErrInvalidArgument", err)
		}
		_, _, err = s.Get(canceled, "k")
		if !fault.Is(err, kvstore.ErrClosed) {
			t.Fatalf("valid call: err = %v, want ErrClosed", err)
		}
		if want := "91003 The key-value store is closed op=get"; err.Error() != want {
			t.Fatalf("err = %q, want %q", err, want)
		}
	})

	t.Run("canceled", func(t *testing.T) {
		t.Parallel()

		for op, write := range ctxWrites(canceled) {
			s, _ := newMemory()
			err := write(s)
			if !fault.Is(err, kvstore.ErrCanceled) || !errors.Is(err, context.Canceled) {
				t.Errorf("%s: err = %v, want ErrCanceled wrapping context.Canceled", op, err)
			}
			if want := "91004 The key-value store call was canceled op=" + op + ": context canceled"; err != nil && err.Error() != want {
				t.Errorf("%s: err = %q, want %q", op, err, want)
			}
			if n := s.Len(); n != 0 {
				t.Errorf("%s: Len() = %d, want 0", op, n)
			}
		}
	})

	t.Run("expired", func(t *testing.T) {
		t.Parallel()

		// Contexts run on the real clock, not the store's fake one.
		expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		for op, write := range ctxWrites(expired) {
			s, _ := newMemory()
			err := write(s)
			if !fault.Is(err, kvstore.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s: err = %v, want ErrTimeout wrapping context.DeadlineExceeded", op, err)
			}
			if want := "91005 The key-value store did not answer in time op=" + op + ": context deadline exceeded"; err != nil && err.Error() != want {
				t.Errorf("%s: err = %q, want %q", op, err, want)
			}
			if n := s.Len(); n != 0 {
				t.Errorf("%s: Len() = %d, want 0", op, n)
			}
		}
	})
}

// ctxWrites runs every method with ctx and a valid key, by op name.
func ctxWrites(ctx context.Context) map[string]func(s *memory.Store) error {
	return map[string]func(s *memory.Store) error{
		"get": func(s *memory.Store) error {
			_, _, err := s.Get(ctx, "k")
			return err
		},
		"set": func(s *memory.Store) error { return s.Set(ctx, "k", []byte("v"), time.Second) },
		"setIfAbsent": func(s *memory.Store) error {
			_, err := s.SetIfAbsent(ctx, "k", []byte("v"), time.Second)
			return err
		},
		"increment": func(s *memory.Store) error {
			_, err := s.Increment(ctx, "k", time.Second)
			return err
		},
		"delete": func(s *memory.Store) error { return s.Delete(ctx, "k") },
	}
}

func TestMemory_Close(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	for range 2 {
		if err := s.Close(); err != nil {
			t.Fatalf("Close() = %v, want nil", err)
		}
	}
	for op, call := range ctxWrites(context.Background()) {
		err := call(s)
		if !fault.Is(err, kvstore.ErrClosed) {
			t.Errorf("%s after Close: err = %v, want ErrClosed", op, err)
			continue
		}
		if want := "91003 The key-value store is closed op=" + op; err.Error() != want {
			t.Errorf("%s: err = %q, want %q", op, err, want)
		}
	}
}

// TestMemory_NoGoroutine is not parallel on purpose. runtime.NumGoroutine counts the goroutines of
// the other top-level tests too; the parallel ones stay parked until the sequential tests have
// finished, so the count cannot change while this one runs, and any change is the store's.
func TestMemory_NoGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()
	s, _ := newMemory()
	ctx := context.Background()
	for i := range 1000 {
		if err := s.Set(ctx, fmt.Sprint("k", i), []byte("v"), time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if got := runtime.NumGoroutine(); got != before {
		t.Fatalf("goroutines after 1000 writes = %d, before New = %d", got, before)
	}
	_ = s.Close()
	if got := runtime.NumGoroutine(); got != before {
		t.Fatalf("goroutines after Close = %d, before New = %d", got, before)
	}
}

func TestMemory_WithClockNilPanics(t *testing.T) {
	t.Parallel()

	defer func() {
		const want = "memory: WithClock needs a clock"
		if got := recover(); got != want {
			t.Fatalf("recover() = %v, want %q", got, want)
		}
	}()
	memory.New(memory.WithClock(nil))
}

// TestMemory_ConcurrentReadsAndWrites is for the race detector: Get copies the stored slice after
// the lock is released, and Set and Increment must never change a slice already stored.
func TestMemory_ConcurrentReadsAndWrites(t *testing.T) {
	t.Parallel()

	s, _ := newMemory()
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			for range 200 {
				if _, _, err := s.Get(ctx, "k"); err != nil {
					t.Errorf("Get: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				if err := s.Set(ctx, "k", []byte("12345"), time.Hour); err != nil {
					t.Errorf("Set: %v", err)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				if _, err := s.Increment(ctx, "k", time.Hour); err != nil {
					t.Errorf("Increment: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}
