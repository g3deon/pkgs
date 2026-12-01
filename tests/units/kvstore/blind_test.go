// Blind tests of kvstore, kvstore/memory and kvstore/kvstoretest, written from the public header
// only (their `go doc -all`, fault's, docs/ERRORS.md and docs/CONVENTIONS.md), never from the code
// or the other tests. Each test checks a sentence of those headers; where a header is silent the
// test asserts nothing about it.
package kvstore_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/kvstoretest"
	"go.g3deon.com/pkgs/kvstore/memory"
)

var blindStart = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

const blindBrokenEnv = "BLIND_KVSTORE_BROKEN"

func blindStore(t *testing.T) (*memory.Store, *kvstoretest.Clock) {
	t.Helper()
	clk := kvstoretest.NewClock(blindStart)
	s := memory.New(memory.WithClock(clk.Now))
	t.Cleanup(func() { _ = s.Close() })
	return s, clk
}

func blindCanceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func blindExpired() context.Context {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	cancel() // the deadline already passed, so Err stays DeadlineExceeded
	return ctx
}

// blindOp is one Store method with the name its "op" pair carries.
type blindOp struct {
	name      string
	usesValue bool
	usesTTL   bool
	call      func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error
}

var blindOps = []blindOp{
	{name: "get", call: func(ctx context.Context, s kvstore.Store, key string, _ []byte, _ time.Duration) error {
		_, _, err := s.Get(ctx, key)
		return err
	}},
	{name: "set", usesValue: true, usesTTL: true, call: func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error {
		return s.Set(ctx, key, value, ttl)
	}},
	{name: "setIfAbsent", usesValue: true, usesTTL: true, call: func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error {
		_, err := s.SetIfAbsent(ctx, key, value, ttl)
		return err
	}},
	{name: "increment", usesTTL: true, call: func(ctx context.Context, s kvstore.Store, key string, _ []byte, ttl time.Duration) error {
		_, err := s.Increment(ctx, key, ttl)
		return err
	}},
	{name: "delete", call: func(ctx context.Context, s kvstore.Store, key string, _ []byte, _ time.Duration) error {
		return s.Delete(ctx, key)
	}},
}

// blindWriters are the three methods that store with a TTL, each storing into an absent key.
var blindWriters = []struct {
	name  string
	write func(ctx context.Context, s kvstore.Store, key string, ttl time.Duration) error
}{
	{"Set", func(ctx context.Context, s kvstore.Store, key string, ttl time.Duration) error {
		return s.Set(ctx, key, []byte("v"), ttl)
	}},
	{"SetIfAbsent", func(ctx context.Context, s kvstore.Store, key string, ttl time.Duration) error {
		ok, err := s.SetIfAbsent(ctx, key, []byte("v"), ttl)
		if err == nil && !ok {
			return errors.New("SetIfAbsent on an absent key did not store")
		}
		return err
	}},
	{"Increment", func(ctx context.Context, s kvstore.Store, key string, ttl time.Duration) error {
		n, err := s.Increment(ctx, key, ttl)
		if err == nil && n != 1 {
			return fmt.Errorf("Increment on an absent key = %d, want 1", n)
		}
		return err
	}},
}

func blindSet(t *testing.T, s kvstore.Store, key, value string, ttl time.Duration) {
	t.Helper()
	if err := s.Set(context.Background(), key, []byte(value), ttl); err != nil {
		t.Fatalf("Set(%q) = %v", key, err)
	}
}

func blindPresent(t *testing.T, s kvstore.Store, key, want string) {
	t.Helper()
	got, ok, err := s.Get(context.Background(), key)
	if err != nil || !ok || string(got) != want {
		t.Fatalf("Get(%q) = %q, %v, %v; want %q, true, nil", key, got, ok, err, want)
	}
}

func blindAbsent(t *testing.T, s kvstore.Store, key string) {
	t.Helper()
	got, ok, err := s.Get(context.Background(), key)
	if err != nil || ok || got != nil {
		t.Fatalf("Get(%q) = %q (nil %v), %v, %v; want nil, false, nil", key, got, got == nil, ok, err)
	}
}

// blindIsCode checks err is a fault with exactly code as its outermost code.
func blindIsCode(t *testing.T, err error, code fault.Code) {
	t.Helper()
	if !fault.Is(err, code) || fault.CodeOf(err) != code {
		t.Fatalf("err = %v (code %v), want a %v fault", err, fault.CodeOf(err), code)
	}
}

// blindParallel runs fn in n goroutines started together and waits at most 30 s for them.
func blindParallel(t *testing.T, n int, fn func(i int) error) {
	t.Helper()
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := range n {
		go func() {
			<-start
			errs <- fn(i)
		}()
	}
	close(start)
	deadline := time.After(30 * time.Second)
	for range n {
		select {
		case err := <-errs:
			if err != nil {
				t.Error(err)
			}
		case <-deadline:
			t.Fatal("goroutines did not finish within 30s")
		}
	}
}

// TestBlindFaultCodes: kvstore's VARIABLES block and the Faults table (codes, kinds, messages),
// and "91001 to 91004 and 91008 are expected faults (fault.Expected); 91005 to 91007 are not".
func TestBlindFaultCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		give         fault.Code
		wantNumber   int
		wantKind     fault.Code
		wantMessage  string
		wantExpected bool
	}{
		{"ErrInvalidArgument", kvstore.ErrInvalidArgument, 91001, fault.InvalidArgument, "Invalid key-value store argument", true},
		{"ErrNotCounter", kvstore.ErrNotCounter, 91002, fault.FailedPrecondition, "The value is not a counter", true},
		{"ErrClosed", kvstore.ErrClosed, 91003, fault.FailedPrecondition, "The key-value store is closed", true},
		{"ErrCanceled", kvstore.ErrCanceled, 91004, fault.Canceled, "The key-value store call was canceled", true},
		{"ErrTimeout", kvstore.ErrTimeout, 91005, fault.DeadlineExceeded, "The key-value store did not answer in time", false},
		{"ErrUnavailable", kvstore.ErrUnavailable, 91006, fault.Unavailable, "The key-value store is unavailable", false},
		{"ErrCommand", kvstore.ErrCommand, 91007, fault.Internal, "A key-value store command failed", false},
		{"ErrInvalidConfig", kvstore.ErrInvalidConfig, 91008, fault.InvalidArgument, "Invalid key-value store setting", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Number() / 100; got != 910 {
				t.Errorf("module = %d, want 910", got)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
			if got, want := tt.give.String(), fmt.Sprintf("%d %s", tt.wantNumber, tt.wantMessage); got != want {
				t.Errorf("String() = %q, want %q", got, want)
			}
		})
	}
}

// TestBlindLimits: "MaxKeyBytes (1024)" and "MaxValueBytes (1 MiB)".
func TestBlindLimits(t *testing.T) {
	t.Parallel()
	if kvstore.MaxKeyBytes != 1024 {
		t.Errorf("MaxKeyBytes = %d, want 1024", kvstore.MaxKeyBytes)
	}
	if kvstore.MaxValueBytes != 1<<20 {
		t.Errorf("MaxValueBytes = %d, want %d", kvstore.MaxValueBytes, 1<<20)
	}
}

// TestBlindInvalidArguments: "A key is 1 to MaxKeyBytes (1024) bytes and a value 0 to
// MaxValueBytes", "A TTL of zero or less is refused", 91001's pairs and reasons, and memory's
// example text "91001 Invalid key-value store argument op=set reason=TTL not positive".
func TestBlindInvalidArguments(t *testing.T) {
	t.Parallel()
	type tcase struct {
		name       string
		giveKey    string
		giveValue  []byte
		giveTTL    time.Duration
		wantReason string
	}
	for _, op := range blindOps {
		tests := []tcase{
			{"empty key", "", []byte("v"), time.Second, "Empty key"},
			{"key of 1025 bytes", strings.Repeat("k", 1025), []byte("v"), time.Second, "Key too long"},
			{"key of 513 runes, 1026 bytes", strings.Repeat("é", 513), []byte("v"), time.Second, "Key too long"},
		}
		if op.usesValue {
			tests = append(tests, tcase{"value of MaxValueBytes+1", "blind:k", make([]byte, kvstore.MaxValueBytes+1), time.Second, "Value too large"})
		}
		if op.usesTTL {
			tests = append(tests,
				tcase{"ttl zero", "blind:k", []byte("v"), 0, "TTL not positive"},
				tcase{"ttl -1ns", "blind:k", []byte("v"), -1, "TTL not positive"},
				tcase{"ttl min duration", "blind:k", []byte("v"), math.MinInt64, "TTL not positive"},
			)
		}
		for _, tt := range tests {
			t.Run(op.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				s, _ := blindStore(t)
				err := op.call(context.Background(), s, tt.giveKey, tt.giveValue, tt.giveTTL)
				blindIsCode(t, err, kvstore.ErrInvalidArgument)
				want := "91001 Invalid key-value store argument op=" + op.name + " reason=" + tt.wantReason
				if err.Error() != want {
					t.Errorf("Error() = %q, want %q", err.Error(), want)
				}
				if !fault.Expected(err) {
					t.Error("fault.Expected = false, want true")
				}
			})
		}
	}
}

// TestBlindLimitsAccepted: the bounds themselves are allowed: a key of exactly 1024 bytes, a value
// of exactly 1 MiB, an empty value, a one-byte key.
func TestBlindLimitsAccepted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	keys := map[string]string{
		"1024 ascii bytes":     strings.Repeat("k", kvstore.MaxKeyBytes),
		"512 two-byte runes":   strings.Repeat("é", kvstore.MaxKeyBytes/2),
		"one byte":             "k",
		"1024 NUL bytes":       strings.Repeat("\x00", kvstore.MaxKeyBytes),
		"one byte invalid utf": "\xff",
	}
	for name, key := range keys {
		for _, op := range blindOps {
			t.Run(name+"/"+op.name, func(t *testing.T) {
				t.Parallel()
				s, _ := blindStore(t)
				if err := op.call(ctx, s, key, []byte("1"), time.Second); err != nil {
					t.Fatalf("%s with a %d-byte key = %v, want nil", op.name, len(key), err)
				}
			})
		}
	}
	t.Run("value of MaxValueBytes", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		big := bytes.Repeat([]byte{0xAB}, kvstore.MaxValueBytes)
		if err := s.Set(ctx, "a", big, time.Second); err != nil {
			t.Fatalf("Set = %v", err)
		}
		if ok, err := s.SetIfAbsent(ctx, "b", big, time.Second); err != nil || !ok {
			t.Fatalf("SetIfAbsent = %v, %v", ok, err)
		}
		for _, k := range []string{"a", "b"} {
			got, ok, err := s.Get(ctx, k)
			if err != nil || !ok || !bytes.Equal(got, big) {
				t.Fatalf("Get(%q): len %d, %v, %v; want the 1 MiB value", k, len(got), ok, err)
			}
		}
	})
}

// TestBlindCheckOrder: "Checks run in this order: the arguments (the key, then the value, then the
// TTL), then a closed store, then the context."
func TestBlindCheckOrder(t *testing.T) {
	t.Parallel()
	big := make([]byte, kvstore.MaxValueBytes+1)
	long := strings.Repeat("k", kvstore.MaxKeyBytes+1)
	type tcase struct {
		name     string
		key      string
		value    []byte
		ttl      time.Duration
		closed   bool
		ctx      func() context.Context
		wantCode fault.Code
		wantText string // the whole text for 91001 and 91003
	}
	bg := context.Background
	for _, op := range blindOps {
		invalid := func(reason string) string {
			return "91001 Invalid key-value store argument op=" + op.name + " reason=" + reason
		}
		closedText := "91003 The key-value store is closed op=" + op.name
		tests := []tcase{
			{"empty key beats closed and canceled", "", big, 0, true, blindCanceled, kvstore.ErrInvalidArgument, invalid("Empty key")},
			{"long key beats closed and expired", long, big, 0, true, blindExpired, kvstore.ErrInvalidArgument, invalid("Key too long")},
			{"invalid key beats canceled", "", nil, time.Second, false, blindCanceled, kvstore.ErrInvalidArgument, invalid("Empty key")},
			{"closed beats canceled", "k", nil, time.Second, true, blindCanceled, kvstore.ErrClosed, closedText},
			{"closed beats expired", "k", nil, time.Second, true, blindExpired, kvstore.ErrClosed, closedText},
		}
		if op.usesValue {
			tests = append(tests,
				tcase{"empty key beats large value and bad ttl", "", big, 0, false, bg, kvstore.ErrInvalidArgument, invalid("Empty key")},
				tcase{"long key beats large value and bad ttl", long, big, -1, false, bg, kvstore.ErrInvalidArgument, invalid("Key too long")},
				tcase{"large value beats bad ttl", "k", big, 0, false, bg, kvstore.ErrInvalidArgument, invalid("Value too large")},
				tcase{"large value beats closed and canceled", "k", big, time.Second, true, blindCanceled, kvstore.ErrInvalidArgument, invalid("Value too large")},
			)
		}
		if op.usesTTL {
			tests = append(tests,
				tcase{"empty key beats bad ttl", "", nil, 0, false, bg, kvstore.ErrInvalidArgument, invalid("Empty key")},
				tcase{"long key beats bad ttl", long, nil, 0, false, bg, kvstore.ErrInvalidArgument, invalid("Key too long")},
				tcase{"bad ttl beats closed and canceled", "k", nil, 0, true, blindCanceled, kvstore.ErrInvalidArgument, invalid("TTL not positive")},
				tcase{"bad ttl beats expired", "k", nil, -time.Second, false, blindExpired, kvstore.ErrInvalidArgument, invalid("TTL not positive")},
			)
		}
		for _, tt := range tests {
			t.Run(op.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				s, _ := blindStore(t)
				if tt.closed {
					if err := s.Close(); err != nil {
						t.Fatalf("Close = %v", err)
					}
				}
				err := op.call(tt.ctx(), s, tt.key, tt.value, tt.ttl)
				blindIsCode(t, err, tt.wantCode)
				if err.Error() != tt.wantText {
					t.Errorf("Error() = %q, want %q", err.Error(), tt.wantText)
				}
			})
		}
	}
}

// TestBlindRefusedCallsChangeNothing: "A call refused by any of them changes nothing", and "A
// refused Increment (91002) leaves the value and its expiry unchanged."
func TestBlindRefusedCallsChangeNothing(t *testing.T) {
	t.Parallel()
	s, clk := blindStore(t)
	bg := context.Background()
	big := make([]byte, kvstore.MaxValueBytes+1)

	blindSet(t, s, "word", "orig", 10*time.Second)
	blindSet(t, s, "count", "5", 10*time.Second)
	blindSet(t, s, "text", "abc", 10*time.Second)

	refusals := []struct {
		name string
		err  error
	}{
		{"set large value", s.Set(bg, "word", big, time.Hour)},
		{"set ttl zero", s.Set(bg, "word", []byte("new"), 0)},
		{"set canceled", s.Set(blindCanceled(), "word", []byte("new"), time.Hour)},
		{"set expired ctx", s.Set(blindExpired(), "word", []byte("new"), time.Hour)},
		{"delete canceled", s.Delete(blindCanceled(), "word")},
		{"delete expired ctx", s.Delete(blindExpired(), "count")},
		{"set absent large value", s.Set(bg, "absent", big, time.Hour)},
		{"set absent canceled", s.Set(blindCanceled(), "absent", []byte("x"), time.Hour)},
	}
	inc := func(ctx context.Context, key string, ttl time.Duration) error {
		_, err := s.Increment(ctx, key, ttl)
		return err
	}
	sia := func(ctx context.Context, key string, value []byte, ttl time.Duration) error {
		_, err := s.SetIfAbsent(ctx, key, value, ttl)
		return err
	}
	refusals = append(refusals, []struct {
		name string
		err  error
	}{
		{"increment ttl zero on a counter", inc(bg, "count", 0)},
		{"increment negative ttl on a counter", inc(bg, "count", -time.Hour)},
		{"increment canceled on a counter", inc(blindCanceled(), "count", time.Hour)},
		{"increment expired ctx on a counter", inc(blindExpired(), "count", time.Hour)},
		{"increment not a counter", inc(bg, "text", time.Hour)},
		{"increment canceled on absent", inc(blindCanceled(), "absent", time.Hour)},
		{"increment ttl zero on absent", inc(bg, "absent", 0)},
		{"setIfAbsent large value on absent", sia(bg, "absent", big, time.Hour)},
		{"setIfAbsent ttl zero on absent", sia(bg, "absent", []byte("x"), 0)},
		{"setIfAbsent canceled on absent", sia(blindCanceled(), "absent", []byte("x"), time.Hour)},
		{"setIfAbsent expired ctx on absent", sia(blindExpired(), "absent", []byte("x"), time.Hour)},
	}...)
	for _, r := range refusals {
		if r.err == nil {
			t.Errorf("%s: err = nil, want a refusal", r.name)
		}
	}

	blindPresent(t, s, "word", "orig")
	blindPresent(t, s, "count", "5")
	blindPresent(t, s, "text", "abc")
	blindAbsent(t, s, "absent")
	clk.Advance(10*time.Second - time.Nanosecond)
	blindPresent(t, s, "word", "orig")
	blindPresent(t, s, "count", "5")
	blindPresent(t, s, "text", "abc")
	clk.Advance(time.Nanosecond)
	blindAbsent(t, s, "word")
	blindAbsent(t, s, "count")
	blindAbsent(t, s, "text")
	if ok, err := s.SetIfAbsent(bg, "absent", []byte("x"), time.Second); err != nil || !ok {
		t.Fatalf("SetIfAbsent on the key refused calls left alone = %v, %v; want true, nil", ok, err)
	}
}

// TestBlindTTLRounding: "A TTL is rounded up to a whole millisecond (1ns becomes 1ms and 1.5ms
// becomes 2ms)" and memory's exact expiry: "readable before t+ttl and gone at t+ttl".
func TestBlindTTLRounding(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give time.Duration
		want time.Duration
	}{
		{time.Nanosecond, time.Millisecond},
		{time.Millisecond - time.Nanosecond, time.Millisecond},
		{time.Millisecond, time.Millisecond},
		{time.Millisecond + time.Nanosecond, 2 * time.Millisecond},
		{1500 * time.Microsecond, 2 * time.Millisecond},
		{time.Second, time.Second},
		{15 * time.Minute, 15 * time.Minute},
	}
	for _, w := range blindWriters {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/%v", w.name, tt.give), func(t *testing.T) {
				t.Parallel()
				s, clk := blindStore(t)
				if err := w.write(context.Background(), s, "k", tt.give); err != nil {
					t.Fatalf("write = %v", err)
				}
				clk.Advance(tt.want - time.Nanosecond)
				if _, ok, err := s.Get(context.Background(), "k"); err != nil || !ok {
					t.Fatalf("at t+%v-1ns: ok = %v, err = %v; want readable", tt.want, ok, err)
				}
				clk.Advance(time.Nanosecond)
				blindAbsent(t, s, "k")
			})
		}
	}
}

// TestBlindMaxTTL: "There is no maximum TTL: the longest time.Duration, about 292 years, is
// accepted." Rounding it up must not wrap it into a short or negative TTL.
func TestBlindMaxTTL(t *testing.T) {
	t.Parallel()
	for _, w := range blindWriters {
		for _, ttl := range []time.Duration{math.MaxInt64, math.MaxInt64 - 1, 200 * 365 * 24 * time.Hour} {
			t.Run(fmt.Sprintf("%s/%d", w.name, int64(ttl)), func(t *testing.T) {
				t.Parallel()
				s, clk := blindStore(t)
				if err := w.write(context.Background(), s, "k", ttl); err != nil {
					t.Fatalf("write with ttl %d = %v, want accepted", int64(ttl), err)
				}
				if _, ok, err := s.Get(context.Background(), "k"); err != nil || !ok {
					t.Fatalf("Get at once = %v, %v; want readable", ok, err)
				}
				clk.Advance(ttl - 1)
				if _, ok, err := s.Get(context.Background(), "k"); err != nil || !ok {
					t.Fatalf("Get at t+ttl-1ns = %v, %v; want readable", ok, err)
				}
			})
		}
	}
}

// TestBlindCopies: "A value is copied on the way in and on the way out."
func TestBlindCopies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("Set copies in", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		v := []byte("abc")
		if err := s.Set(ctx, "k", v, time.Hour); err != nil {
			t.Fatal(err)
		}
		v[0] = 'X'
		blindPresent(t, s, "k", "abc")
	})
	t.Run("SetIfAbsent copies in", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		v := []byte("abc")
		if ok, err := s.SetIfAbsent(ctx, "k", v, time.Hour); err != nil || !ok {
			t.Fatal(ok, err)
		}
		v[0] = 'X'
		blindPresent(t, s, "k", "abc")
	})
	t.Run("spare capacity of the input is not shared", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		buf := make([]byte, 3, 16)
		copy(buf, "abc")
		if err := s.Set(ctx, "k", buf, time.Hour); err != nil {
			t.Fatal(err)
		}
		_ = append(buf, 'Z')
		got, _, _ := s.Get(ctx, "k")
		got = append(got, 'Y')
		_ = got
		blindPresent(t, s, "k", "abc")
	})
	t.Run("Get copies out", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		blindSet(t, s, "k", "abc", time.Hour)
		a, _, _ := s.Get(ctx, "k")
		b, _, _ := s.Get(ctx, "k")
		a[0] = 'X'
		if string(b) != "abc" {
			t.Errorf("a second Get's slice = %q, want it untouched by a change to the first", b)
		}
		blindPresent(t, s, "k", "abc")
	})
	t.Run("Get of a counter copies out", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		if _, err := s.Increment(ctx, "c", time.Hour); err != nil {
			t.Fatal(err)
		}
		a, _, _ := s.Get(ctx, "c")
		a[0] = '7'
		blindPresent(t, s, "c", "1")
		if n, err := s.Increment(ctx, "c", time.Hour); err != nil || n != 2 {
			t.Fatalf("Increment = %d, %v; want 2", n, err)
		}
	})
}

// TestBlindNilAndEmptyValues: "A nil value is stored as empty, and Get returns a non-nil empty
// slice for it."
func TestBlindNilAndEmptyValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tests := []struct {
		name  string
		store func(s kvstore.Store) error
	}{
		{"Set nil", func(s kvstore.Store) error { return s.Set(ctx, "k", nil, time.Hour) }},
		{"Set empty", func(s kvstore.Store) error { return s.Set(ctx, "k", []byte{}, time.Hour) }},
		{"SetIfAbsent nil", func(s kvstore.Store) error {
			ok, err := s.SetIfAbsent(ctx, "k", nil, time.Hour)
			if err == nil && !ok {
				return errors.New("not stored")
			}
			return err
		}},
		{"SetIfAbsent empty", func(s kvstore.Store) error {
			_, err := s.SetIfAbsent(ctx, "k", []byte{}, time.Hour)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, _ := blindStore(t)
			if err := tt.store(s); err != nil {
				t.Fatal(err)
			}
			got, ok, err := s.Get(ctx, "k")
			if err != nil || !ok || got == nil || len(got) != 0 {
				t.Fatalf("Get = %v (nil %v), %v, %v; want a non-nil empty slice, true, nil", got, got == nil, ok, err)
			}
			if ok, err := s.SetIfAbsent(ctx, "k", []byte("x"), time.Hour); err != nil || ok {
				t.Fatalf("SetIfAbsent over an empty value = %v, %v; want false: an empty value is a value", ok, err)
			}
		})
	}
}

// TestBlindGetAbsent: "Get returns nil, false and no error for a key that holds nothing: never
// set, deleted or expired. Absence is not a fault."
func TestBlindGetAbsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tests := []struct {
		name    string
		prepare func(s kvstore.Store, clk *kvstoretest.Clock) error
	}{
		{"never set", func(kvstore.Store, *kvstoretest.Clock) error { return nil }},
		{"deleted", func(s kvstore.Store, _ *kvstoretest.Clock) error {
			if err := s.Set(ctx, "k", []byte("v"), time.Hour); err != nil {
				return err
			}
			return s.Delete(ctx, "k")
		}},
		{"expired after Set", func(s kvstore.Store, clk *kvstoretest.Clock) error {
			err := s.Set(ctx, "k", []byte("v"), time.Minute)
			clk.Advance(time.Minute)
			return err
		}},
		{"expired after SetIfAbsent", func(s kvstore.Store, clk *kvstoretest.Clock) error {
			_, err := s.SetIfAbsent(ctx, "k", []byte("v"), time.Minute)
			clk.Advance(2 * time.Minute)
			return err
		}},
		{"expired after Increment", func(s kvstore.Store, clk *kvstoretest.Clock) error {
			_, err := s.Increment(ctx, "k", time.Minute)
			clk.Advance(time.Minute)
			return err
		}},
		{"deleted counter", func(s kvstore.Store, _ *kvstoretest.Clock) error {
			if _, err := s.Increment(ctx, "k", time.Minute); err != nil {
				return err
			}
			return s.Delete(ctx, "k")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, clk := blindStore(t)
			if err := tt.prepare(s, clk); err != nil {
				t.Fatal(err)
			}
			blindAbsent(t, s, "k")
			blindAbsent(t, s, "k") // a second read is the same
		})
	}
}

// TestBlindAnyBytes: "Keys and values are any bytes: NUL, newlines and invalid UTF-8 are allowed,
// and keys that differ by one byte are different keys."
func TestBlindAnyBytes(t *testing.T) {
	t.Parallel()
	s, _ := blindStore(t)
	ctx := context.Background()
	keys := []string{
		"key", "key\x00", "key\x01", "kez", "Key", "key ", " key", "a\x00b", "a\x00c", "a\nb", "a\r\nb",
		"\xff\xfe", "\xff\xff", "\x00", "\x00\x00", "\n", "é", "é", strings.Repeat("x", 1023) + "a",
		strings.Repeat("x", 1023) + "b",
	}
	for i, k := range keys {
		value := []byte{byte(i), 0, '\n', 0xff, 0xfe, byte(i)}
		if err := s.Set(ctx, k, value, time.Hour); err != nil {
			t.Fatalf("Set(%q) = %v", k, err)
		}
	}
	for i, k := range keys {
		want := []byte{byte(i), 0, '\n', 0xff, 0xfe, byte(i)}
		got, ok, err := s.Get(ctx, k)
		if err != nil || !ok || !bytes.Equal(got, want) {
			t.Errorf("Get(%q) = %v, %v, %v; want %v", k, got, ok, err, want)
		}
	}
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	if err := s.Set(ctx, "all", all, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := s.Get(ctx, "all"); !bytes.Equal(got, all) {
		t.Errorf("every byte value did not round-trip: %v", got)
	}
	if err := s.Delete(ctx, "a\x00b"); err != nil {
		t.Fatal(err)
	}
	blindAbsent(t, s, "a\x00b")
	if got, ok, _ := s.Get(ctx, "a\x00c"); !ok || len(got) == 0 {
		t.Error("deleting \"a\\x00b\" removed \"a\\x00c\"")
	}
	if n, err := s.Increment(ctx, "cnt\x00a", time.Hour); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := s.Increment(ctx, "cnt\x00b", time.Hour); err != nil || n != 1 {
		t.Fatalf("Increment of a key one byte apart = %d, %v; want 1", n, err)
	}
}

// TestBlindSetReplaces: "Set replaces the value and its expiry."
func TestBlindSetReplaces(t *testing.T) {
	t.Parallel()
	t.Run("longer expiry", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		blindSet(t, s, "k", "v1", 10*time.Second)
		clk.Advance(5 * time.Second)
		blindSet(t, s, "k", "v2", 10*time.Second)
		blindPresent(t, s, "k", "v2")
		clk.Advance(10*time.Second - time.Nanosecond)
		blindPresent(t, s, "k", "v2")
		clk.Advance(time.Nanosecond)
		blindAbsent(t, s, "k")
	})
	t.Run("shorter expiry", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		blindSet(t, s, "k", "v1", time.Hour)
		blindSet(t, s, "k", "v2", time.Second)
		clk.Advance(time.Second)
		blindAbsent(t, s, "k")
	})
	t.Run("over a counter", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		ctx := context.Background()
		for range 3 {
			if _, err := s.Increment(ctx, "k", time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		blindSet(t, s, "k", "x", time.Second)
		blindPresent(t, s, "k", "x")
		_, err := s.Increment(ctx, "k", time.Hour)
		blindIsCode(t, err, kvstore.ErrNotCounter)
		clk.Advance(time.Second)
		blindAbsent(t, s, "k")
	})
}

// TestBlindSetIfAbsent: "SetIfAbsent stores only when the key holds nothing and says whether it
// did; an existing value keeps its value and its expiry."
func TestBlindSetIfAbsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("absent stores, taken keeps value and expiry", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		if ok, err := s.SetIfAbsent(ctx, "k", []byte("first"), time.Minute); err != nil || !ok {
			t.Fatalf("first = %v, %v; want true", ok, err)
		}
		clk.Advance(30 * time.Second)
		for _, ttl := range []time.Duration{time.Hour, time.Nanosecond} {
			if ok, err := s.SetIfAbsent(ctx, "k", []byte("second"), ttl); err != nil || ok {
				t.Fatalf("on a taken key = %v, %v; want false", ok, err)
			}
		}
		blindPresent(t, s, "k", "first")
		clk.Advance(30*time.Second - time.Nanosecond)
		blindPresent(t, s, "k", "first")
		clk.Advance(time.Nanosecond)
		blindAbsent(t, s, "k")
		if ok, err := s.SetIfAbsent(ctx, "k", []byte("third"), time.Minute); err != nil || !ok {
			t.Fatalf("after expiry = %v, %v; want true", ok, err)
		}
		blindPresent(t, s, "k", "third")
	})
	t.Run("after Delete stores again", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		blindSet(t, s, "k", "v", time.Hour)
		if err := s.Delete(ctx, "k"); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.SetIfAbsent(ctx, "k", []byte("w"), time.Hour); err != nil || !ok {
			t.Fatalf("= %v, %v; want true", ok, err)
		}
		blindPresent(t, s, "k", "w")
	})
	t.Run("a counter is taken", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		if _, err := s.Increment(ctx, "k", time.Hour); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.SetIfAbsent(ctx, "k", []byte("w"), time.Hour); err != nil || ok {
			t.Fatalf("= %v, %v; want false", ok, err)
		}
		blindPresent(t, s, "k", "1")
	})
}

// TestBlindSetIfAbsentConcurrent: "Of several SetIfAbsent calls on one key, exactly one stores."
func TestBlindSetIfAbsentConcurrent(t *testing.T) {
	t.Parallel()
	s, _ := blindStore(t)
	const keys, callers = 20, 32
	for k := range keys {
		key := "marker:" + strconv.Itoa(k)
		var mu sync.Mutex
		var winners []int
		blindParallel(t, callers, func(i int) error {
			ok, err := s.SetIfAbsent(context.Background(), key, []byte(strconv.Itoa(i)), time.Hour)
			if err != nil {
				return err
			}
			if ok {
				mu.Lock()
				winners = append(winners, i)
				mu.Unlock()
			}
			return nil
		})
		if len(winners) != 1 {
			t.Fatalf("%s: %d callers stored (%v), want exactly 1", key, len(winners), winners)
		}
		blindPresent(t, s, key, strconv.Itoa(winners[0]))
	}
}

// TestBlindIncrementValues: "The count is stored as canonical decimal text, so Get reads "3". A
// value written by Set can be incremented when it is a canonical decimal int64 ("-5", "0" and
// "41" are ...)."
func TestBlindIncrementValues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("from nothing", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		for want := int64(1); want <= 3; want++ {
			n, err := s.Increment(ctx, "k", time.Minute)
			if err != nil || n != want {
				t.Fatalf("Increment = %d, %v; want %d", n, err, want)
			}
		}
		blindPresent(t, s, "k", "3")
	})
	tests := []struct {
		give     string
		want     int64
		wantText string
	}{
		{"41", 42, "42"},
		{"-5", -4, "-4"},
		{"0", 1, "1"},
		{"-1", 0, "0"},
		{"9", 10, "10"},
		{"-10", -9, "-9"},
		{"9223372036854775806", math.MaxInt64, "9223372036854775807"},
		{"-9223372036854775808", math.MinInt64 + 1, "-9223372036854775807"},
	}
	for _, tt := range tests {
		t.Run("from "+tt.give, func(t *testing.T) {
			t.Parallel()
			s, _ := blindStore(t)
			blindSet(t, s, "k", tt.give, time.Hour)
			n, err := s.Increment(ctx, "k", time.Minute)
			if err != nil || n != tt.want {
				t.Fatalf("Increment = %d, %v; want %d", n, err, tt.want)
			}
			blindPresent(t, s, "k", tt.wantText)
		})
	}
}

// TestBlindIncrementNotCounter: "("01", "+5", " 5" and "-0" are not)" canonical decimals, 91002's
// pairs op ("increment") and reason "Not an integer", and "A refused Increment (91002) leaves the
// value and its expiry unchanged."
func TestBlindIncrementNotCounter(t *testing.T) {
	t.Parallel()
	for _, give := range []string{
		"01", "+5", " 5", "-0", "5 ", "", "abc", "1.0", "0x10", "1e3", "1_000", "\x00", "１", "--1", "-", "5\n", "00",
	} {
		t.Run(strconv.Quote(give), func(t *testing.T) {
			t.Parallel()
			s, clk := blindStore(t)
			blindSet(t, s, "k", give, 10*time.Second)
			n, err := s.Increment(context.Background(), "k", time.Hour)
			blindIsCode(t, err, kvstore.ErrNotCounter)
			if n != 0 {
				t.Errorf("count = %d alongside a fault, want 0", n)
			}
			if want := "91002 The value is not a counter op=increment reason=Not an integer"; err.Error() != want {
				t.Errorf("Error() = %q, want %q", err.Error(), want)
			}
			if !fault.Expected(err) {
				t.Error("fault.Expected = false, want true")
			}
			blindPresent(t, s, "k", give)
			clk.Advance(10*time.Second - time.Nanosecond)
			blindPresent(t, s, "k", give)
			clk.Advance(time.Nanosecond)
			blindAbsent(t, s, "k")
		})
	}
	// Beyond int64 is not "a canonical decimal int64"; the header does not say which reason it gets.
	for _, give := range []string{"9223372036854775808", "-9223372036854775809", "99999999999999999999"} {
		t.Run(give, func(t *testing.T) {
			t.Parallel()
			s, _ := blindStore(t)
			blindSet(t, s, "k", give, time.Hour)
			_, err := s.Increment(context.Background(), "k", time.Hour)
			blindIsCode(t, err, kvstore.ErrNotCounter)
			blindPresent(t, s, "k", give)
		})
	}
}

// TestBlindIncrementOverflow: 91002 reason "Overflow" ("the value is at the largest int64"), and
// the refused Increment leaves the value and its expiry unchanged.
func TestBlindIncrementOverflow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("set at the largest int64", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		blindSet(t, s, "k", "9223372036854775807", 10*time.Second)
		_, err := s.Increment(ctx, "k", time.Hour)
		blindIsCode(t, err, kvstore.ErrNotCounter)
		if want := "91002 The value is not a counter op=increment reason=Overflow"; err.Error() != want {
			t.Errorf("Error() = %q, want %q", err.Error(), want)
		}
		blindPresent(t, s, "k", "9223372036854775807")
		clk.Advance(10*time.Second - time.Nanosecond)
		blindPresent(t, s, "k", "9223372036854775807")
		clk.Advance(time.Nanosecond)
		blindAbsent(t, s, "k")
	})
	t.Run("incremented up to the largest int64", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		blindSet(t, s, "k", "9223372036854775806", time.Hour)
		if n, err := s.Increment(ctx, "k", time.Hour); err != nil || n != math.MaxInt64 {
			t.Fatalf("= %d, %v", n, err)
		}
		_, err := s.Increment(ctx, "k", time.Hour)
		blindIsCode(t, err, kvstore.ErrNotCounter)
		if !strings.HasSuffix(err.Error(), "reason=Overflow") {
			t.Errorf("Error() = %q, want reason=Overflow", err.Error())
		}
		blindPresent(t, s, "k", "9223372036854775807")
	})
}

// TestBlindIncrementWindow: "A key that holds nothing becomes 1 and expires after the TTL. A key
// that already has an expiry keeps it, so a window is fixed from its first increment, and a later
// Increment never extends it."
func TestBlindIncrementWindow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, laterTTL := range []time.Duration{time.Hour, time.Minute, time.Nanosecond} {
		t.Run("later ttl "+laterTTL.String(), func(t *testing.T) {
			t.Parallel()
			s, clk := blindStore(t)
			if n, err := s.Increment(ctx, "k", time.Minute); err != nil || n != 1 {
				t.Fatalf("first = %d, %v", n, err)
			}
			clk.Advance(30 * time.Second)
			if n, err := s.Increment(ctx, "k", laterTTL); err != nil || n != 2 {
				t.Fatalf("second = %d, %v", n, err)
			}
			clk.Advance(30*time.Second - time.Nanosecond)
			blindPresent(t, s, "k", "2")
			if n, err := s.Increment(ctx, "k", laterTTL); err != nil || n != 3 {
				t.Fatalf("third = %d, %v", n, err)
			}
			clk.Advance(time.Nanosecond)
			blindAbsent(t, s, "k")
			if n, err := s.Increment(ctx, "k", time.Minute); err != nil || n != 1 {
				t.Fatalf("after the window = %d, %v; want a new count of 1", n, err)
			}
			clk.Advance(time.Minute - time.Nanosecond)
			blindPresent(t, s, "k", "1")
			clk.Advance(time.Nanosecond)
			blindAbsent(t, s, "k")
		})
	}
	t.Run("a value written by Set keeps Set's expiry", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		blindSet(t, s, "k", "41", 10*time.Second)
		clk.Advance(5 * time.Second)
		if n, err := s.Increment(ctx, "k", time.Hour); err != nil || n != 42 {
			t.Fatalf("= %d, %v", n, err)
		}
		clk.Advance(5*time.Second - time.Nanosecond)
		blindPresent(t, s, "k", "42")
		clk.Advance(time.Nanosecond)
		blindAbsent(t, s, "k")
	})
	t.Run("a SetIfAbsent value keeps its expiry", func(t *testing.T) {
		t.Parallel()
		s, clk := blindStore(t)
		if ok, err := s.SetIfAbsent(ctx, "k", []byte("7"), 10*time.Second); err != nil || !ok {
			t.Fatal(ok, err)
		}
		if n, err := s.Increment(ctx, "k", time.Hour); err != nil || n != 8 {
			t.Fatalf("= %d, %v", n, err)
		}
		clk.Advance(10 * time.Second)
		blindAbsent(t, s, "k")
	})
}

// TestBlindIncrementConcurrent: "no count is lost under concurrent calls."
func TestBlindIncrementConcurrent(t *testing.T) {
	t.Parallel()
	s, _ := blindStore(t)
	const callers, each = 16, 200
	results := make(chan int64, callers*each)
	blindParallel(t, callers, func(int) error {
		for range each {
			n, err := s.Increment(context.Background(), "rate", time.Hour)
			if err != nil {
				return err
			}
			results <- n
		}
		return nil
	})
	close(results)
	seen := make(map[int64]bool, callers*each)
	for n := range results {
		if seen[n] {
			t.Fatalf("count %d returned twice", n)
		}
		seen[n] = true
	}
	for n := int64(1); n <= callers*each; n++ {
		if !seen[n] {
			t.Fatalf("count %d never returned", n)
		}
	}
	blindPresent(t, s, "rate", strconv.Itoa(callers*each))
}

// TestBlindDelete: "Delete removes the value; a key that holds nothing is not an error."
func TestBlindDelete(t *testing.T) {
	t.Parallel()
	s, clk := blindStore(t)
	ctx := context.Background()
	blindSet(t, s, "k", "v", time.Hour)
	blindSet(t, s, "other", "o", time.Hour)
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}
	blindAbsent(t, s, "k")
	blindPresent(t, s, "other", "o")
	for _, key := range []string{"k", "never", "expired"} {
		if key == "expired" {
			blindSet(t, s, key, "v", time.Second)
			clk.Advance(time.Second)
		}
		if err := s.Delete(ctx, key); err != nil {
			t.Errorf("Delete(%q) of nothing = %v, want nil", key, err)
		}
	}
	if _, err := s.Increment(ctx, "c", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Increment(ctx, "c", time.Hour); err != nil || n != 1 {
		t.Fatalf("Increment after Delete = %d, %v; want 1", n, err)
	}
}

// TestBlindClose: "Close makes every later call return kvstore.ErrClosed and frees what the store
// holds; closing again returns nil", 91003's pair op. Len() == 0 after Close is an inference from
// "frees what the store holds" and "Len is the number of entries held".
func TestBlindClose(t *testing.T) {
	t.Parallel()
	s, _ := blindStore(t)
	for i := range 10 {
		blindSet(t, s, "k"+strconv.Itoa(i), "v", time.Hour)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close = %v, want nil", err)
	}
	for _, op := range blindOps {
		for _, ctx := range []context.Context{context.Background(), blindCanceled(), blindExpired()} {
			err := op.call(ctx, s, "k0", []byte("v"), time.Hour)
			blindIsCode(t, err, kvstore.ErrClosed)
			if want := "91003 The key-value store is closed op=" + op.name; err.Error() != want {
				t.Errorf("Error() = %q, want %q", err.Error(), want)
			}
			if !fault.Expected(err) {
				t.Errorf("%s: fault.Expected = false, want true", op.name)
			}
		}
	}
	if v, ok, _ := s.Get(context.Background(), "k0"); v != nil || ok {
		t.Errorf("Get on a closed store = %q, %v; want nil, false", v, ok)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	if n := s.Len(); n != 0 {
		t.Errorf("Len after Close = %d, want 0 (Close frees what the store holds)", n)
	}
}

// TestBlindCloseConcurrent: "Implementations are safe for concurrent use": calls racing Close
// either succeed or return ErrClosed.
func TestBlindCloseConcurrent(t *testing.T) {
	t.Parallel()
	s, _ := blindStore(t)
	var closed sync.Once
	blindParallel(t, 16, func(i int) error {
		ctx := context.Background()
		for j := range 200 {
			if i == 0 && j == 100 {
				closed.Do(func() { _ = s.Close() })
			}
			key := "k" + strconv.Itoa(i)
			var err error
			switch j % 5 {
			case 0:
				err = s.Set(ctx, key, []byte("v"), time.Hour)
			case 1:
				_, _, err = s.Get(ctx, key)
			case 2:
				_, err = s.Increment(ctx, "c", time.Hour)
			case 3:
				_, err = s.SetIfAbsent(ctx, key+"m", []byte("v"), time.Hour)
			case 4:
				err = s.Delete(ctx, key)
			}
			if err != nil && !fault.Is(err, kvstore.ErrClosed) {
				return fmt.Errorf("call during Close = %v, want nil or ErrClosed", err)
			}
		}
		return nil
	})
	if err := s.Close(); err != nil {
		t.Errorf("Close after a concurrent Close = %v, want nil", err)
	}
}

// TestBlindContext: 91004 "pair op; wraps context.Canceled", 91005 "pair op; wraps
// context.DeadlineExceeded", 91004 expected and 91005 not.
func TestBlindContext(t *testing.T) {
	t.Parallel()
	causeCtx := func() context.Context {
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(errors.New("blind cause"))
		return ctx
	}
	tests := []struct {
		name         string
		ctx          func() context.Context
		wantCode     fault.Code
		wantPrefix   string
		wantCause    error
		wantExpected bool
	}{
		{"canceled", blindCanceled, kvstore.ErrCanceled, "91004 The key-value store call was canceled op=", context.Canceled, true},
		{"canceled with a cause", causeCtx, kvstore.ErrCanceled, "91004 The key-value store call was canceled op=", context.Canceled, true},
		{"deadline passed", blindExpired, kvstore.ErrTimeout, "91005 The key-value store did not answer in time op=", context.DeadlineExceeded, false},
	}
	for _, tt := range tests {
		for _, op := range blindOps {
			t.Run(tt.name+"/"+op.name, func(t *testing.T) {
				t.Parallel()
				s, _ := blindStore(t)
				blindSet(t, s, "k", "1", time.Hour)
				err := op.call(tt.ctx(), s, "k", []byte("v"), time.Hour)
				blindIsCode(t, err, tt.wantCode)
				if !errors.Is(err, tt.wantCause) {
					t.Errorf("errors.Is(err, %v) = false; err = %v", tt.wantCause, err)
				}
				prefix := tt.wantPrefix + op.name
				// How the wrapped cause is rendered is not documented; only the head is checked, and
				// that op= ends there ("set" must not be read as the start of "setIfAbsent").
				text := err.Error()
				rest, found := strings.CutPrefix(text, prefix)
				if !found || (rest != "" && (rest[0] >= 'a' && rest[0] <= 'z' || rest[0] >= 'A' && rest[0] <= 'Z')) {
					t.Errorf("Error() = %q, want it to start with %q", text, prefix)
				}
				if got := fault.Expected(err); got != tt.wantExpected {
					t.Errorf("fault.Expected = %v, want %v", got, tt.wantExpected)
				}
				blindPresent(t, s, "k", "1")
			})
		}
	}
	t.Run("a deadline in the future runs", func(t *testing.T) {
		t.Parallel()
		s, _ := blindStore(t)
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		if err := s.Set(ctx, "k", []byte("v"), time.Second); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("the context runs on the real clock, not the store's", func(t *testing.T) {
		t.Parallel()
		// The fake clock is frozen in 2026; a real deadline that passed must still be ErrTimeout.
		s, _ := blindStore(t)
		ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		<-ctx.Done()
		_, _, err := s.Get(ctx, "k")
		blindIsCode(t, err, kvstore.ErrTimeout)
	})
}

// TestBlindNoKeyOrValueInRefusals: "No fault, error text or log holds a key, a value ...: a fault
// names the operation only."
func TestBlindNoKeyOrValueInRefusals(t *testing.T) {
	t.Parallel()
	const keyMark = "blindKEYmarkQ7"
	const valMark = "blindVALmarkZ9"
	const maxText = "9223372036854775807"
	ctx := context.Background()
	s, _ := blindStore(t)
	blindSet(t, s, keyMark, valMark, time.Hour)
	blindSet(t, s, keyMark+"max", maxText, time.Hour)
	closed := memory.New()
	_ = closed.Close()
	longKey := strings.Repeat(keyMark, 100)
	bigValue := bytes.Repeat([]byte(valMark), kvstore.MaxValueBytes/len(valMark)+1)
	inc := func(st kvstore.Store, c context.Context, key string, ttl time.Duration) error {
		_, err := st.Increment(c, key, ttl)
		return err
	}
	sia := func(st kvstore.Store, c context.Context, key string, v []byte, ttl time.Duration) error {
		_, err := st.SetIfAbsent(c, key, v, ttl)
		return err
	}
	get := func(st kvstore.Store, c context.Context, key string) error {
		_, _, err := st.Get(c, key)
		return err
	}
	refusals := map[string]error{
		"get key too long":            get(s, ctx, longKey),
		"delete key too long":         s.Delete(ctx, longKey),
		"set key too long":            s.Set(ctx, longKey, []byte(valMark), time.Hour),
		"set value too large":         s.Set(ctx, keyMark, bigValue, time.Hour),
		"setIfAbsent value too large": sia(s, ctx, keyMark+"n", bigValue, time.Hour),
		"set ttl not positive":        s.Set(ctx, keyMark, []byte(valMark), 0),
		"setIfAbsent ttl":             sia(s, ctx, keyMark+"n", []byte(valMark), -1),
		"increment ttl":               inc(s, ctx, keyMark, 0),
		"increment not an integer":    inc(s, ctx, keyMark, time.Hour),
		"increment overflow":          inc(s, ctx, keyMark+"max", time.Hour),
		"get canceled":                get(s, blindCanceled(), keyMark),
		"set canceled":                s.Set(blindCanceled(), keyMark, []byte(valMark), time.Hour),
		"setIfAbsent canceled":        sia(s, blindCanceled(), keyMark, []byte(valMark), time.Hour),
		"increment canceled":          inc(s, blindCanceled(), keyMark, time.Hour),
		"delete canceled":             s.Delete(blindCanceled(), keyMark),
		"get timeout":                 get(s, blindExpired(), keyMark),
		"set timeout":                 s.Set(blindExpired(), keyMark, []byte(valMark), time.Hour),
		"setIfAbsent timeout":         sia(s, blindExpired(), keyMark, []byte(valMark), time.Hour),
		"increment timeout":           inc(s, blindExpired(), keyMark, time.Hour),
		"delete timeout":              s.Delete(blindExpired(), keyMark),
		"get closed":                  get(closed, ctx, keyMark),
		"set closed":                  closed.Set(ctx, keyMark, []byte(valMark), time.Hour),
		"setIfAbsent closed":          sia(closed, ctx, keyMark, []byte(valMark), time.Hour),
		"increment closed":            inc(closed, ctx, keyMark, time.Hour),
		"delete closed":               closed.Delete(ctx, keyMark),
	}
	for name, err := range refusals {
		if err == nil {
			t.Errorf("%s: err = nil, want a refusal", name)
			continue
		}
		var line bytes.Buffer
		slog.New(slog.NewJSONHandler(&line, nil)).Error("refused", "err", err)
		for _, text := range []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), line.String()} {
			for _, mark := range []string{keyMark, valMark, maxText} {
				if strings.Contains(text, mark) {
					t.Errorf("%s: %q holds %q", name, text, mark)
				}
			}
		}
	}
}

// TestBlindNewNilClockPanics: "New panics when WithClock is given a nil clock."
func TestBlindNewNilClockPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("New(WithClock(nil)) did not panic")
		}
	}()
	_ = memory.New(memory.WithClock(nil))
}

// TestBlindDefaultClockIsRealTime: "Time comes from the function given to WithClock (time.Now by
// default)."
func TestBlindDefaultClockIsRealTime(t *testing.T) {
	t.Parallel()
	s := memory.New()
	t.Cleanup(func() { _ = s.Close() })
	ctx := context.Background()
	blindSet(t, s, "long", "v", time.Hour)
	blindSet(t, s, "short", "v", 30*time.Millisecond)
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, ok, err := s.Get(ctx, "short")
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a 30ms value is still readable after 5s of real time")
		}
		time.Sleep(5 * time.Millisecond)
	}
	blindPresent(t, s, "long", "v")
}

// TestBlindClock: "NewClock returns a clock that reads start until it is advanced", "Advance
// moves the clock forward by d".
func TestBlindClock(t *testing.T) {
	t.Parallel()
	c := kvstoretest.NewClock(blindStart)
	if got := c.Now(); !got.Equal(blindStart) {
		t.Fatalf("Now = %v, want %v", got, blindStart)
	}
	if got := c.Now(); !got.Equal(blindStart) {
		t.Fatalf("a second Now = %v, want it unchanged", got)
	}
	c.Advance(0)
	if got := c.Now(); !got.Equal(blindStart) {
		t.Fatalf("after Advance(0) = %v", got)
	}
	c.Advance(time.Nanosecond)
	c.Advance(90 * time.Minute)
	if got, want := c.Now(), blindStart.Add(90*time.Minute+time.Nanosecond); !got.Equal(want) {
		t.Fatalf("Now = %v, want %v", got, want)
	}
}

// TestBlindClockConcurrent: "Clock is a fake clock safe for concurrent use".
func TestBlindClockConcurrent(t *testing.T) {
	t.Parallel()
	c := kvstoretest.NewClock(blindStart)
	const advancers, steps, readers = 8, 500, 4
	blindParallel(t, advancers+readers, func(i int) error {
		if i < advancers {
			for range steps {
				c.Advance(time.Millisecond)
			}
			return nil
		}
		last := c.Now()
		for range steps {
			now := c.Now()
			if now.Before(last) {
				return fmt.Errorf("Now went back from %v to %v", last, now)
			}
			last = now
		}
		return nil
	})
	if got, want := c.Now(), blindStart.Add(advancers*steps*time.Millisecond); !got.Equal(want) {
		t.Fatalf("Now = %v, want %v: an Advance was lost", got, want)
	}
}

// TestBlindLenCountsExpired: "Len reports the entries held, expired ones not yet swept included"
// and "Expired entries are removed when Get finds one".
func TestBlindLenCountsExpired(t *testing.T) {
	t.Parallel()
	s, clk := blindStore(t)
	ctx := context.Background()
	if n := s.Len(); n != 0 {
		t.Fatalf("Len of a new store = %d, want 0", n)
	}
	for i := range 10 {
		blindSet(t, s, "e"+strconv.Itoa(i), "v", time.Second)
	}
	blindSet(t, s, "live", "v", time.Hour)
	blindSet(t, s, "live", "w", time.Hour)
	if n := s.Len(); n != 11 {
		t.Fatalf("Len = %d, want 11 (a replaced key is one entry)", n)
	}
	clk.Advance(time.Second)
	if n := s.Len(); n != 11 {
		t.Fatalf("Len after expiry = %d, want 11: expired entries count until swept", n)
	}
	blindAbsent(t, s, "e0")
	if n := s.Len(); n != 10 {
		t.Fatalf("Len after Get found an expired entry = %d, want 10", n)
	}
	blindAbsent(t, s, "never")
	if n := s.Len(); n != 10 {
		t.Fatalf("Len after Get of an absent key = %d, want 10: Get removes only what it finds", n)
	}
	if err := s.Delete(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if n := s.Len(); n != 9 {
		t.Fatalf("Len after Delete = %d, want 9", n)
	}
}

// blindSweepSetup holds 2 live entries ("taken", "word" = "x") and 1000 expired ones after 1002
// writes, fewer than the first sweep's 1024, so none of them has been swept.
func blindSweepSetup(t *testing.T) *memory.Store {
	t.Helper()
	s, clk := blindStore(t)
	blindSet(t, s, "taken", "v", 100*time.Hour)
	blindSet(t, s, "word", "x", 100*time.Hour)
	for i := range 1000 {
		blindSet(t, s, "exp:"+strconv.Itoa(i), "v", time.Second)
	}
	clk.Advance(2 * time.Second)
	if n := s.Len(); n != 1002 {
		t.Fatalf("Len = %d, want 1002 before any sweep", n)
	}
	return s
}

// TestBlindSweepCounting: "every Set, every SetIfAbsent that stores and every Increment that is not
// refused counts (Get and Delete do not), and when the writes since the last sweep reach the larger
// of 1024 and the entries that sweep left, the write first removes every expired entry." The exact
// write that sweeps (the 1024th or the 1025th) is not stated, so each side keeps a margin.
func TestBlindSweepCounting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	big := make([]byte, kvstore.MaxValueBytes+1)
	notCounting := map[string]func(s *memory.Store, i int){
		"Get of absent keys":             func(s *memory.Store, i int) { _, _, _ = s.Get(ctx, "absent:"+strconv.Itoa(i)) },
		"Get of a live key":              func(s *memory.Store, _ int) { _, _, _ = s.Get(ctx, "taken") },
		"Delete of absent keys":          func(s *memory.Store, i int) { _ = s.Delete(ctx, "absent:"+strconv.Itoa(i)) },
		"SetIfAbsent on a taken key":     func(s *memory.Store, _ int) { _, _ = s.SetIfAbsent(ctx, "taken", []byte("w"), time.Hour) },
		"Increment refused, not counter": func(s *memory.Store, _ int) { _, _ = s.Increment(ctx, "word", time.Hour) },
		"Increment refused, ttl":         func(s *memory.Store, i int) { _, _ = s.Increment(ctx, "new:"+strconv.Itoa(i), 0) },
		"Increment refused, canceled":    func(s *memory.Store, i int) { _, _ = s.Increment(blindCanceled(), "new:"+strconv.Itoa(i), time.Hour) },
		"Set refused, ttl":               func(s *memory.Store, i int) { _ = s.Set(ctx, "new:"+strconv.Itoa(i), nil, 0) },
		"Set refused, value":             func(s *memory.Store, i int) { _ = s.Set(ctx, "new:"+strconv.Itoa(i), big, time.Hour) },
		"Set refused, canceled":          func(s *memory.Store, i int) { _ = s.Set(blindCanceled(), "new:"+strconv.Itoa(i), nil, time.Hour) },
		"SetIfAbsent refused, ttl":       func(s *memory.Store, i int) { _, _ = s.SetIfAbsent(ctx, "new:"+strconv.Itoa(i), nil, -1) },
	}
	for name, call := range notCounting {
		t.Run("not counting/"+name, func(t *testing.T) {
			t.Parallel()
			s := blindSweepSetup(t)
			for i := range 3000 {
				call(s, i)
			}
			if n := s.Len(); n != 1002 {
				t.Fatalf("Len = %d, want 1002: these calls must neither count nor sweep", n)
			}
			for i := range 30 {
				blindSet(t, s, "live:"+strconv.Itoa(i), "v", time.Hour)
			}
			if n := s.Len(); n != 32 {
				t.Fatalf("Len after 30 more Sets = %d, want 32 (the sweep at the 1024th write)", n)
			}
		})
	}
	counting := []struct {
		name    string
		write   func(s *memory.Store, i int) error
		wantLen int
	}{
		{"Set of new keys", func(s *memory.Store, i int) error { return s.Set(ctx, "live:"+strconv.Itoa(i), nil, time.Hour) }, 32},
		{"Set over one key", func(s *memory.Store, _ int) error { return s.Set(ctx, "live", nil, time.Hour) }, 3},
		{"SetIfAbsent that stores", func(s *memory.Store, i int) error {
			ok, err := s.SetIfAbsent(ctx, "live:"+strconv.Itoa(i), nil, time.Hour)
			if err == nil && !ok {
				return errors.New("did not store")
			}
			return err
		}, 32},
		{"Increment of new keys", func(s *memory.Store, i int) error {
			_, err := s.Increment(ctx, "live:"+strconv.Itoa(i), time.Hour)
			return err
		}, 32},
		{"Increment of one key", func(s *memory.Store, _ int) error {
			_, err := s.Increment(ctx, "live", time.Hour)
			return err
		}, 3},
	}
	for _, tt := range counting {
		t.Run("counting/"+tt.name, func(t *testing.T) {
			t.Parallel()
			s := blindSweepSetup(t)
			for i := range 15 {
				if err := tt.write(s, i); err != nil {
					t.Fatal(err)
				}
			}
			// 1017 writes: no sweep may have run yet.
			if n := s.Len(); n < 1002 {
				t.Fatalf("Len after 1017 writes = %d: a sweep ran before 1024 writes", n)
			}
			for i := 15; i < 30; i++ {
				if err := tt.write(s, i); err != nil {
					t.Fatal(err)
				}
			}
			if n := s.Len(); n != tt.wantLen {
				t.Fatalf("Len after 1032 writes = %d, want %d: these writes must count toward the sweep", n, tt.wantLen)
			}
		})
	}
}

// TestBlindSweepBound: "The store therefore holds at most about twice its live entries plus
// 1024." Checked where live entries never drop below the last sweep's, after every write.
func TestBlindSweepBound(t *testing.T) {
	t.Parallel()
	s, clk := blindStore(t)
	const permanent, rounds, perRound = 3000, 20, 700
	for i := range permanent {
		blindSet(t, s, "perm:"+strconv.Itoa(i), "v", 1000*time.Hour)
	}
	for r := range rounds {
		for j := range perRound {
			blindSet(t, s, fmt.Sprintf("r%d:%d", r, j), "v", time.Second)
			live := permanent + j + 1
			if n := s.Len(); n > 2*live+1024+1 {
				t.Fatalf("round %d write %d: Len = %d with %d live, over 2×live+1024", r, j, n, live)
			}
		}
		clk.Advance(2 * time.Second)
	}
	if n := s.Len(); n > 2*permanent+1024+1 {
		t.Fatalf("Len = %d after %d churned writes, want at most %d", n, rounds*perRound, 2*permanent+1024)
	}
}

// TestBlindConcurrentMixedUse: "Implementations are safe for concurrent use" (run with -race).
func TestBlindConcurrentMixedUse(t *testing.T) {
	t.Parallel()
	s, clk := blindStore(t)
	blindParallel(t, 12, func(i int) error {
		ctx := context.Background()
		for j := range 300 {
			key := "k" + strconv.Itoa(j%7)
			var err error
			switch (i + j) % 7 {
			case 0:
				err = s.Set(ctx, key, []byte(strconv.Itoa(j)), time.Second)
			case 1:
				_, _, err = s.Get(ctx, key)
			case 2:
				_, err = s.SetIfAbsent(ctx, key, []byte("1"), time.Second)
			case 3:
				_, err = s.Increment(ctx, "count"+strconv.Itoa(j%3), time.Second)
			case 4:
				err = s.Delete(ctx, key)
			case 5:
				clk.Advance(time.Millisecond)
			case 6:
				_ = s.Len()
			}
			if err != nil && !fault.Is(err, kvstore.ErrNotCounter) {
				return err
			}
		}
		return nil
	})
}

// TestBlindPackageUsage: kvstore's Usage block, with its printed output.
func TestBlindPackageUsage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := memory.New(memory.WithClock(clk.Now))
	defer store.Close()
	var got []string
	for range 3 {
		n, err := store.Increment(ctx, "rate:login:203.0.113.7", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, strconv.FormatInt(n, 10))
	}
	first, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
	again, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
	got = append(got, strconv.FormatBool(first), strconv.FormatBool(again))
	_ = store.Set(ctx, "revoked:3f2a9c", []byte{1}, 15*time.Minute)
	_, revoked, _ := store.Get(ctx, "revoked:3f2a9c")
	got = append(got, strconv.FormatBool(revoked))
	clk.Advance(15 * time.Minute)
	_, revoked, _ = store.Get(ctx, "revoked:3f2a9c")
	got = append(got, strconv.FormatBool(revoked))
	if want := "1 2 3 true false true false"; strings.Join(got, " ") != want {
		t.Fatalf("output = %q, want %q", strings.Join(got, " "), want)
	}
}

// TestBlindSuiteFakeClock: kvstoretest's "Running the suite" example; memory "passes the
// conformance suite, kvstoretest.Run, like every implementation".
func TestBlindSuiteFakeClock(t *testing.T) {
	t.Parallel()
	kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
		clk := kvstoretest.NewClock(blindStart)
		s := memory.New(memory.WithClock(clk.Now))
		t.Cleanup(func() { _ = s.Close() })
		return s, clk.Advance
	})
}

// TestBlindSuiteRealClock: memory on time.Now with wait = time.Sleep, as a server runs the suite
// ("Gone is a 500 ms TTL followed by wait(1s)").
func TestBlindSuiteRealClock(t *testing.T) {
	t.Parallel()
	kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
		s := memory.New()
		t.Cleanup(func() { _ = s.Close() })
		return s, time.Sleep
	})
}

// blindNoCloser hides memory's Close: "A store that is also an io.Closer gets one more case",
// so a store without one must pass without it.
type blindNoCloser struct{ kvstore.Store }

// TestBlindSuiteWithoutCloser: the suite runs on a Store that is not an io.Closer.
func TestBlindSuiteWithoutCloser(t *testing.T) {
	t.Parallel()
	kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
		clk := kvstoretest.NewClock(blindStart)
		s := memory.New(memory.WithClock(clk.Now))
		t.Cleanup(func() { _ = s.Close() })
		return blindNoCloser{s}, clk.Advance
	})
}

// blindBroken is memory with one rule broken on purpose, to see the suite catch it.
type blindBroken struct {
	mode  string
	inner *memory.Store
	mu    sync.Mutex
	cache map[string][]byte
}

// blindTruncated counts the keys nulTruncates cut, so the child's log says whether the suite sent
// any key with a NUL at all.
var blindTruncated atomic.Int64

func (b *blindBroken) key(k string) string {
	if b.mode == "nulTruncates" {
		if i := strings.IndexByte(k, 0); i > 0 {
			blindTruncated.Add(1)
			return k[:i]
		}
	}
	return k
}

func (b *blindBroken) ttl(d time.Duration) time.Duration {
	if b.mode == "acceptsZeroTTL" && d <= 0 {
		return time.Hour
	}
	return d
}

func (b *blindBroken) early(ctx context.Context, op string) error {
	if b.mode != "contextFirst" || ctx.Err() == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fault.Wrap(ctx.Err(), kvstore.ErrTimeout, "op", op)
	}
	return fault.Wrap(ctx.Err(), kvstore.ErrCanceled, "op", op)
}

func (b *blindBroken) leak(err error, key string) error {
	if b.mode == "leakKey" && err != nil {
		return fmt.Errorf("%w (key %s)", err, key)
	}
	return err
}

func (b *blindBroken) stored(k string, value []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mode == "noCopyIn" {
		b.cache[k] = value
		return
	}
	delete(b.cache, k)
}

func (b *blindBroken) forget(k string) {
	b.mu.Lock()
	delete(b.cache, k)
	b.mu.Unlock()
}

func (b *blindBroken) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := b.early(ctx, "get"); err != nil {
		return nil, false, err
	}
	k := b.key(key)
	v, ok, err := b.inner.Get(ctx, k)
	if err != nil || !ok {
		return v, ok, b.leak(err, key)
	}
	switch b.mode {
	case "nilEmpty":
		if len(v) == 0 {
			v = nil
		}
	case "noCopyIn", "noCopyOut":
		b.mu.Lock()
		if c, hit := b.cache[k]; hit {
			v = c
		} else if b.mode == "noCopyOut" {
			b.cache[k] = v
		}
		b.mu.Unlock()
	}
	return v, ok, nil
}

func (b *blindBroken) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := b.early(ctx, "set"); err != nil {
		return err
	}
	k := b.key(key)
	err := b.inner.Set(ctx, k, value, b.ttl(ttl))
	if err == nil {
		b.stored(k, value)
	}
	return b.leak(err, key)
}

func (b *blindBroken) SetIfAbsent(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	if err := b.early(ctx, "setIfAbsent"); err != nil {
		return false, err
	}
	k := b.key(key)
	ok, err := b.inner.SetIfAbsent(ctx, k, value, b.ttl(ttl))
	if err != nil {
		return false, b.leak(err, key)
	}
	if ok {
		b.stored(k, value)
	} else if b.mode == "overwriteTaken" {
		if err := b.inner.Set(ctx, k, value, ttl); err != nil {
			return false, b.leak(err, key)
		}
		b.forget(k)
	}
	return ok, nil
}

func (b *blindBroken) Increment(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	if err := b.early(ctx, "increment"); err != nil {
		return 0, err
	}
	k := b.key(key)
	n, err := b.inner.Increment(ctx, k, b.ttl(ttl))
	if err != nil {
		return 0, b.leak(err, key)
	}
	b.forget(k)
	if b.mode == "extendWindow" {
		if err := b.inner.Set(ctx, k, []byte(strconv.FormatInt(n, 10)), ttl); err != nil {
			return 0, b.leak(err, key)
		}
	}
	return n, nil
}

func (b *blindBroken) Delete(ctx context.Context, key string) error {
	if err := b.early(ctx, "delete"); err != nil {
		return err
	}
	k := b.key(key)
	err := b.inner.Delete(ctx, k)
	b.forget(k)
	return b.leak(err, key)
}

func (b *blindBroken) Close() error { return b.inner.Close() }

// TestBlindBrokenStoreHelper runs the suite on a broken store; only
// TestBlindSuiteCatchesBrokenStores runs it, in a child process, so its failures are the child's.
func TestBlindBrokenStoreHelper(t *testing.T) {
	mode := os.Getenv(blindBrokenEnv)
	if mode == "" {
		return // run by TestBlindSuiteCatchesBrokenStores only, in a child process
	}
	t.Cleanup(func() { t.Logf("blind: keys cut at a NUL: %d", blindTruncated.Load()) })
	kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
		clk := kvstoretest.NewClock(blindStart)
		b := &blindBroken{mode: mode, inner: memory.New(memory.WithClock(clk.Now)), cache: map[string][]byte{}}
		t.Cleanup(func() { _ = b.Close() })
		return b, clk.Advance
	})
}

// TestBlindSuiteCatchesBrokenStores: kvstoretest's "What it checks": a store that breaks one of
// those rules fails the suite, and the same wrapper with nothing broken passes it.
func TestBlindSuiteCatchesBrokenStores(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give     string
		wantFail bool
		rule     string
	}{
		{"none", false, "the wrapper itself breaks nothing"},
		{"leakKey", true, "no refusal, in its text or in a JSON slog line, holds a key or a value"},
		{"extendWindow", true, "Increment keeping the window it started with"},
		{"nilEmpty", true, "reads and writes of any bytes (Get returns a non-nil empty slice for nil)"},
		{"contextFirst", true, "the order the arguments, a closed store and the context are checked in"},
		{"overwriteTaken", true, "SetIfAbsent ... leaving a taken one's alone"},
		{"noCopyIn", true, "copies on the way in"},
		{"noCopyOut", true, "copies on the way out"},
		{"nulTruncates", true, "reads and writes of any bytes (keys that differ by one byte)"},
		{"acceptsZeroTTL", true, "the key, value and TTL limits"},
	}
	for _, tt := range tests {
		t.Run(tt.give, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBlindBrokenStoreHelper$", "-test.count=1", "-test.v")
			cmd.Env = append(os.Environ(), blindBrokenEnv+"="+tt.give)
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("the child did not finish within 3 minutes")
			}
			text := string(out)
			tail := text
			if len(tail) > 3000 {
				tail = "..." + tail[len(tail)-3000:]
			}
			if tt.wantFail {
				if err == nil || !strings.Contains(text, "--- FAIL: TestBlindBrokenStoreHelper/") {
					t.Errorf("the suite passed a store breaking %q (exit %v); output:\n%s", tt.rule, err, tail)
				}
				return
			}
			if err != nil || !strings.Contains(text, "--- PASS: TestBlindBrokenStoreHelper/") {
				t.Errorf("the unbroken wrapper failed the suite (exit %v); output:\n%s", err, tail)
			}
		})
	}
}
