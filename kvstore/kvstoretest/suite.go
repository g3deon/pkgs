package kvstoretest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

// Harness opens a fresh store for one subtest and returns it with the function that lets time pass
// for it: a fake clock's Advance for memory, time.Sleep for a server. It registers its own cleanup.
type Harness func(t *testing.T) (store kvstore.Store, wait func(time.Duration))

// The margins are wide on purpose: a server runs on its own clock, so the suite never asserts an
// exact instant. "Gone" is a 500 ms TTL after a 1 s wait; "still there" is a 10 s TTL read at once.
const (
	long       = 10 * time.Second
	short      = 500 * time.Millisecond
	pastShort  = time.Second
	window     = time.Second
	halfWindow = 600 * time.Millisecond
	// callBudget bounds every call a case makes, so a store that hangs fails the case.
	callBudget = 30 * time.Second
)

var counter atomic.Int64

// Run runs the conformance suite: every rule of kvstore.Store, as parallel subtests.
func Run(t *testing.T, open Harness) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, wait := open(t)
			ctx, cancel := context.WithTimeout(context.Background(), callBudget)
			t.Cleanup(cancel)
			tt.run(t, &env{
				s:      s,
				wait:   wait,
				ctx:    ctx,
				prefix: fmt.Sprintf("kvstoretest:%d:%d:", time.Now().UnixNano(), counter.Add(1)),
			})
		})
	}
}

// env is what one case works with: its own store and its own keys.
type env struct {
	s      kvstore.Store
	wait   func(time.Duration)
	ctx    context.Context
	prefix string
}

func (e *env) key(name string) string { return e.prefix + name }

func (e *env) set(t *testing.T, key string, value []byte, ttl time.Duration) {
	t.Helper()
	if err := e.s.Set(e.ctx, key, value, ttl); err != nil {
		t.Fatalf("Set: %v", err)
	}
}

func (e *env) increment(t *testing.T, key string, ttl time.Duration) int64 {
	t.Helper()
	n, err := e.s.Increment(e.ctx, key, ttl)
	if err != nil {
		t.Fatalf("Increment: %v", err)
	}
	return n
}

// wantValue fails unless key holds exactly want.
func (e *env) wantValue(t *testing.T, key string, want []byte) {
	t.Helper()
	got, ok, err := e.s.Get(e.ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok || !bytes.Equal(got, want) || got == nil {
		t.Fatalf("Get = %q, %v; want %q, true", got, ok, want)
	}
}

// wantAbsent fails unless key holds nothing.
func (e *env) wantAbsent(t *testing.T, key string) {
	t.Helper()
	got, ok, err := e.s.Get(e.ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if ok || got != nil {
		t.Fatalf("Get = %q, %v; want nil, false", got, ok)
	}
}

// method is one of the five calls, with the arguments it takes; the others are ignored.
type method struct {
	op string
	do func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error
}

var methods = []method{
	{op: "get", do: func(ctx context.Context, s kvstore.Store, key string, _ []byte, _ time.Duration) error {
		_, _, err := s.Get(ctx, key)
		return err
	}},
	{op: "set", do: func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error {
		return s.Set(ctx, key, value, ttl)
	}},
	{op: "setIfAbsent", do: func(ctx context.Context, s kvstore.Store, key string, value []byte, ttl time.Duration) error {
		_, err := s.SetIfAbsent(ctx, key, value, ttl)
		return err
	}},
	{op: "increment", do: func(ctx context.Context, s kvstore.Store, key string, _ []byte, ttl time.Duration) error {
		_, err := s.Increment(ctx, key, ttl)
		return err
	}},
	{op: "delete", do: func(ctx context.Context, s kvstore.Store, key string, _ []byte, _ time.Duration) error {
		return s.Delete(ctx, key)
	}},
}

// takesValue are the methods the value rule applies to.
func takesValue(op string) bool { return op == "set" || op == "setIfAbsent" }

// takesTTL are the methods the TTL rule applies to.
func takesTTL(op string) bool { return op == "set" || op == "setIfAbsent" || op == "increment" }

// wantFault fails unless err is the fault code, and, when text is not empty, has exactly that text.
func wantFault(t *testing.T, err error, code fault.Code, text string) {
	t.Helper()
	if !fault.Is(err, code) {
		t.Fatalf("err = %v, want fault %d", err, code.Number())
	}
	if text != "" && err.Error() != text {
		t.Fatalf("err = %q, want %q", err, text)
	}
}

func invalidText(op, reason string) string {
	return fmt.Sprintf("91001 Invalid key-value store argument op=%s reason=%s", op, reason)
}

func padTo(prefix string, n int) string {
	return prefix + strings.Repeat("x", n-len(prefix))
}

var tests = []struct {
	name string
	run  func(t *testing.T, e *env)
}{
	// Basic reads and writes.
	{name: "getMissing", run: func(t *testing.T, e *env) { e.wantAbsent(t, e.key("missing")) }},
	{name: "setGet", run: setGet},
	{name: "emptyAndNilValue", run: emptyAndNilValue},
	{name: "binaryValue", run: binaryValue},
	{name: "binaryKeys", run: binaryKeys},
	{name: "keysDifferAfterNUL", run: keysDifferAfterNUL},
	{name: "limits", run: limits},
	{name: "ttlNotPositive", run: ttlNotPositive},
	{name: "ttlMax", run: ttlMax},
	{name: "checkOrder", run: checkOrder},

	// Expiry.
	{name: "expires", run: expires},
	{name: "setReplacesTTL", run: setReplacesTTL},
	{name: "setIfAbsent", run: setIfAbsent},

	// Counters.
	{name: "incrementFromAbsent", run: incrementFromAbsent},
	{name: "fixedWindow", run: fixedWindow},
	{name: "incrementKeepsSetTTL", run: incrementKeepsSetTTL},
	{name: "incrementNegative", run: incrementNegative},
	{name: "notCounter", run: notCounter},
	{name: "notCounterKeepsExpiry", run: notCounterKeepsExpiry},

	// Delete.
	{name: "delete", run: deleteCase},

	// Concurrency and contexts.
	{name: "concurrentIncrement", run: concurrentIncrement},
	{name: "concurrentSetIfAbsent", run: concurrentSetIfAbsent},
	{name: "canceledContext", run: func(t *testing.T, e *env) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		endedContext(t, e, ctx, kvstore.ErrCanceled, context.Canceled)
	}},
	{name: "expiredDeadline", run: func(t *testing.T, e *env) {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		defer cancel()
		endedContext(t, e, ctx, kvstore.ErrTimeout, context.DeadlineExceeded)
	}},

	// What never appears in errors.
	{name: "keyNeverInErrors", run: keyNeverInErrors},

	// Closing.
	{name: "closed", run: closed},
}

func setGet(t *testing.T, e *env) {
	key := e.key("k")
	in := []byte("hello")
	e.set(t, key, in, long)
	in[0] = 'J' // the store copied the value on the way in
	e.wantValue(t, key, []byte("hello"))

	got, _, _ := e.s.Get(e.ctx, key)
	got[0] = 'J' // and copies it on the way out
	e.wantValue(t, key, []byte("hello"))
}

func emptyAndNilValue(t *testing.T, e *env) {
	for name, value := range map[string][]byte{"nil": nil, "empty": {}} {
		key := e.key(name)
		e.set(t, key, value, long)
		e.wantValue(t, key, []byte{})
	}
}

func binaryValue(t *testing.T, e *env) {
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	key := e.key("k")
	e.set(t, key, all, long)
	e.wantValue(t, key, all)
}

func binaryKeys(t *testing.T, e *env) {
	keys := []string{
		e.key("a b"),
		e.key("a\nb"),
		e.key("a\x00b"),
		e.key("\xff\xfe"),
		e.key("ключ"),
		padTo(e.prefix, kvstore.MaxKeyBytes),
	}
	for i, key := range keys {
		e.set(t, key, []byte{byte(i)}, long)
	}
	for i, key := range keys {
		e.wantValue(t, key, []byte{byte(i)})
	}
}

// keysDifferAfterNUL catches a store that treats a key as a C string: each of these keys is a
// prefix of, or equal to, another one up to its first NUL byte, and each must still hold its own
// value.
func keysDifferAfterNUL(t *testing.T, e *env) {
	keys := []string{e.key("a"), e.key("a\x00b"), e.key("a\x00c"), e.key("a\x00")}
	for i, key := range keys {
		e.set(t, key, []byte{byte(i)}, long)
	}
	for i, key := range keys {
		e.wantValue(t, key, []byte{byte(i)})
	}
}

func limits(t *testing.T, e *env) {
	big := bytes.Repeat([]byte{'v'}, kvstore.MaxValueBytes)
	key := e.key("big")
	e.set(t, key, big, long)
	e.wantValue(t, key, big)

	tooBig := bytes.Repeat([]byte{'v'}, kvstore.MaxValueBytes+1)
	for _, m := range methods {
		if !takesValue(m.op) {
			continue
		}
		err := m.do(e.ctx, e.s, e.key("too-big"), tooBig, long)
		wantFault(t, err, kvstore.ErrInvalidArgument, invalidText(m.op, "Value too large"))
	}
	e.wantAbsent(t, e.key("too-big"))

	for _, m := range methods {
		err := m.do(e.ctx, e.s, padTo(e.prefix, kvstore.MaxKeyBytes+1), []byte("v"), long)
		wantFault(t, err, kvstore.ErrInvalidArgument, invalidText(m.op, "Key too long"))

		err = m.do(e.ctx, e.s, "", []byte("v"), long)
		wantFault(t, err, kvstore.ErrInvalidArgument, invalidText(m.op, "Empty key"))
	}
}

func ttlNotPositive(t *testing.T, e *env) {
	for _, m := range methods {
		if !takesTTL(m.op) {
			continue
		}
		for _, ttl := range []time.Duration{0, -time.Nanosecond, -time.Second} {
			key := e.key(fmt.Sprintf("%s:%d", m.op, ttl))
			err := m.do(e.ctx, e.s, key, []byte("v"), ttl)
			wantFault(t, err, kvstore.ErrInvalidArgument, invalidText(m.op, "TTL not positive"))
			e.wantAbsent(t, key)
		}
		// One nanosecond is positive: it is rounded up, not refused.
		if err := m.do(e.ctx, e.s, e.key(m.op+":1ns"), []byte("v"), time.Nanosecond); err != nil {
			t.Fatalf("%s with a TTL of 1ns: %v", m.op, err)
		}
	}
}

func ttlMax(t *testing.T, e *env) {
	forever := time.Duration(math.MaxInt64)
	for _, m := range methods {
		if !takesTTL(m.op) {
			continue
		}
		key := e.key(m.op)
		// Nothing else the suite writes outlives a few seconds, so these are deleted even when the
		// case fails: registered before the write, on a context of its own (the case's may be done).
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), callBudget)
			defer cancel()
			if err := e.s.Delete(ctx, key); err != nil {
				t.Logf("Delete of %s's longest-TTL key: %v", m.op, err)
			}
		})
		if err := m.do(e.ctx, e.s, key, []byte("1"), forever); err != nil {
			t.Fatalf("%s with the longest TTL: %v", m.op, err)
		}
		if _, ok, err := e.s.Get(e.ctx, key); err != nil || !ok {
			t.Fatalf("Get after %s with the longest TTL = %v, %v; want true, nil", m.op, ok, err)
		}
	}
}

func checkOrder(t *testing.T, e *env) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	held := e.key("held")
	e.set(t, held, []byte("5"), long)

	// Each case breaks every rule from its own down (a bad key beside a big value beside a bad TTL),
	// so the fault it gets shows which rule is checked first: key, then value, then TTL.
	tooBig := bytes.Repeat([]byte{'v'}, kvstore.MaxValueBytes+1)
	tests := []struct {
		name       string
		giveKey    string
		giveValue  []byte
		giveTTL    time.Duration
		applies    func(op string) bool
		wantReason string
	}{
		{name: "empty key first", giveKey: "", giveValue: tooBig, giveTTL: 0, applies: always, wantReason: "Empty key"},
		{name: "long key first", giveKey: padTo(e.prefix, kvstore.MaxKeyBytes+1), giveValue: tooBig, giveTTL: 0, applies: always, wantReason: "Key too long"},
		{name: "value before TTL", giveKey: held, giveValue: tooBig, giveTTL: 0, applies: takesValue, wantReason: "Value too large"},
		{name: "TTL last", giveKey: held, giveValue: []byte("v"), giveTTL: 0, applies: takesTTL, wantReason: "TTL not positive"},
	}
	// refusals runs them with the canceled context: the argument faults beat the context's.
	refusals := func(t *testing.T) {
		t.Helper()
		for _, tt := range tests {
			for _, m := range methods {
				if !tt.applies(m.op) {
					continue
				}
				err := m.do(canceled, e.s, tt.giveKey, tt.giveValue, tt.giveTTL)
				if !fault.Is(err, kvstore.ErrInvalidArgument) || err.Error() != invalidText(m.op, tt.wantReason) {
					t.Fatalf("%s, %s: err = %v, want %q", m.op, tt.name, err, invalidText(m.op, tt.wantReason))
				}
			}
		}
	}
	refusals(t)

	c, ok := e.s.(io.Closer)
	if !ok {
		return
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// A closed store still refuses bad arguments as such, and beats the context on good ones, on a
	// key that holds something and on one that does not.
	refusals(t)
	for _, m := range methods {
		for _, key := range []string{e.key("k"), held} {
			err := m.do(canceled, e.s, key, []byte("v"), long)
			wantFault(t, err, kvstore.ErrClosed, "91003 The key-value store is closed op="+m.op)
		}
	}
}

func always(string) bool { return true }

func expires(t *testing.T, e *env) {
	key := e.key("k")
	e.set(t, key, []byte("v"), short)
	e.wait(pastShort)
	e.wantAbsent(t, key)
}

func setReplacesTTL(t *testing.T, e *env) {
	extended, shortened := e.key("extended"), e.key("shortened")
	e.set(t, extended, []byte("v"), short)
	e.set(t, extended, []byte("w"), long)
	e.set(t, shortened, []byte("v"), long)
	e.set(t, shortened, []byte("w"), short)
	e.wait(pastShort)
	e.wantValue(t, extended, []byte("w"))
	e.wantAbsent(t, shortened)
}

func setIfAbsent(t *testing.T, e *env) {
	key := e.key("k")
	stored, err := e.s.SetIfAbsent(e.ctx, key, []byte("first"), long)
	if err != nil || !stored {
		t.Fatalf("SetIfAbsent on an absent key = %v, %v; want true, nil", stored, err)
	}
	stored, err = e.s.SetIfAbsent(e.ctx, key, []byte("second"), long)
	if err != nil || stored {
		t.Fatalf("SetIfAbsent on a taken key = %v, %v; want false, nil", stored, err)
	}
	e.wantValue(t, key, []byte("first"))

	// A refused SetIfAbsent keeps the old expiry, not the new TTL.
	expiring := e.key("expiring")
	e.set(t, expiring, []byte("v"), short)
	if stored, err := e.s.SetIfAbsent(e.ctx, expiring, []byte("w"), long); err != nil || stored {
		t.Fatalf("SetIfAbsent on a taken key = %v, %v; want false, nil", stored, err)
	}
	// A stored one gets its TTL: a driver that dropped it would leave an immortal marker.
	marker := e.key("marker")
	if stored, err := e.s.SetIfAbsent(e.ctx, marker, []byte("v"), short); err != nil || !stored {
		t.Fatalf("SetIfAbsent on an absent key = %v, %v; want true, nil", stored, err)
	}
	e.wait(pastShort)
	e.wantAbsent(t, expiring)
	e.wantAbsent(t, marker)
	if stored, err := e.s.SetIfAbsent(e.ctx, expiring, []byte("w"), long); err != nil || !stored {
		t.Fatalf("SetIfAbsent after the expiry = %v, %v; want true, nil", stored, err)
	}
}

func incrementFromAbsent(t *testing.T, e *env) {
	key := e.key("k")
	for want := int64(1); want <= 3; want++ {
		if got := e.increment(t, key, long); got != want {
			t.Fatalf("Increment = %d, want %d", got, want)
		}
	}
	e.wantValue(t, key, []byte("3"))
}

func fixedWindow(t *testing.T, e *env) {
	key := e.key("k")
	if got := e.increment(t, key, window); got != 1 {
		t.Fatalf("first Increment = %d, want 1", got)
	}
	e.wait(halfWindow)
	// This one must not extend the window: had it, the key would live to about 1.6 s.
	if got := e.increment(t, key, window); got != 2 {
		t.Fatalf("second Increment = %d, want 2", got)
	}
	e.wait(halfWindow)
	e.wantAbsent(t, key)
	if got := e.increment(t, key, window); got != 1 {
		t.Fatalf("Increment after the window = %d, want 1", got)
	}
}

func incrementKeepsSetTTL(t *testing.T, e *env) {
	key := e.key("k")
	e.set(t, key, []byte("41"), short)
	if got := e.increment(t, key, long); got != 42 {
		t.Fatalf("Increment = %d, want 42", got)
	}
	e.wait(pastShort)
	e.wantAbsent(t, key)
}

func incrementNegative(t *testing.T, e *env) {
	key := e.key("k")
	e.set(t, key, []byte("-5"), long)
	if got := e.increment(t, key, long); got != -4 {
		t.Fatalf("Increment of -5 = %d, want -4", got)
	}
}

func notCounter(t *testing.T, e *env) {
	tests := []struct {
		name       string
		giveValue  string
		wantReason string
	}{
		{name: "letters", giveValue: "abc", wantReason: "Not an integer"},
		{name: "leading zero", giveValue: "01", wantReason: "Not an integer"},
		{name: "plus sign", giveValue: "+5", wantReason: "Not an integer"},
		{name: "leading space", giveValue: " 5", wantReason: "Not an integer"},
		{name: "negative zero", giveValue: "-0", wantReason: "Not an integer"},
		{name: "decimal", giveValue: "1.0", wantReason: "Not an integer"},
		{name: "empty", giveValue: "", wantReason: "Not an integer"},
		// A decimal outside int64 is not an int64 at all, so it is not a counter; only the largest
		// int64 itself is one that cannot go up.
		{name: "above int64", giveValue: "9223372036854775808", wantReason: "Not an integer"},
		{name: "below int64", giveValue: "-9223372036854775809", wantReason: "Not an integer"},
		{name: "largest int64", giveValue: "9223372036854775807", wantReason: "Overflow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			key := e.key(tt.name)
			e.set(t, key, []byte(tt.giveValue), long)
			_, err := e.s.Increment(e.ctx, key, long)
			wantFault(t, err, kvstore.ErrNotCounter, "91002 The value is not a counter op=increment reason="+tt.wantReason)
			e.wantValue(t, key, []byte(tt.giveValue))
		})
	}
}

// A refused Increment changes nothing, the expiry included: a driver that set a TTL before checking
// the value, or a store that reset it, would keep the value alive past short.
func notCounterKeepsExpiry(t *testing.T, e *env) {
	key := e.key("k")
	e.set(t, key, []byte("abc"), short)
	_, err := e.s.Increment(e.ctx, key, long)
	wantFault(t, err, kvstore.ErrNotCounter, "91002 The value is not a counter op=increment reason=Not an integer")
	e.wait(pastShort)
	e.wantAbsent(t, key)
}

func deleteCase(t *testing.T, e *env) {
	key := e.key("k")
	if err := e.s.Delete(e.ctx, key); err != nil {
		t.Fatalf("Delete of an absent key: %v", err)
	}
	e.set(t, key, []byte("v"), long)
	if err := e.s.Delete(e.ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	e.wantAbsent(t, key)

	hits := e.key("counter")
	e.increment(t, hits, long)
	e.increment(t, hits, long)
	if err := e.s.Delete(e.ctx, hits); err != nil {
		t.Fatalf("Delete of a counter: %v", err)
	}
	if got := e.increment(t, hits, long); got != 1 {
		t.Fatalf("Increment after Delete = %d, want 1", got)
	}
}

func concurrentIncrement(t *testing.T, e *env) {
	const goroutines, each = 50, 20
	key := e.key("k")
	results := make([][]int64, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			for range each {
				n, err := e.s.Increment(e.ctx, key, long)
				if err != nil {
					t.Errorf("Increment: %v", err)
					return
				}
				results[g] = append(results[g], n)
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}

	var got []int64
	for _, r := range results {
		got = append(got, r...)
	}
	slices.Sort(got)
	for i, n := range got {
		if n != int64(i+1) {
			t.Fatalf("the counts are not exactly 1..%d: the %dth smallest is %d", goroutines*each, i+1, n)
		}
	}
	e.wantValue(t, key, []byte(fmt.Sprint(goroutines*each)))
}

func concurrentSetIfAbsent(t *testing.T, e *env) {
	const goroutines = 50
	key := e.key("k")
	var (
		wg      sync.WaitGroup
		winners atomic.Int64
		winner  atomic.Int64
	)
	for g := range goroutines {
		wg.Go(func() {
			stored, err := e.s.SetIfAbsent(e.ctx, key, []byte(fmt.Sprint(g)), long)
			if err != nil {
				t.Errorf("SetIfAbsent: %v", err)
				return
			}
			if stored {
				winners.Add(1)
				winner.Store(int64(g))
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	if n := winners.Load(); n != 1 {
		t.Fatalf("%d calls stored, want exactly 1", n)
	}
	e.wantValue(t, key, []byte(fmt.Sprint(winner.Load())))
}

// endedContext runs every method with a context that has already ended, on a key that holds
// nothing and on one that holds a counter: the fault is the code with its op pair and wraps the
// context's error, and nothing changes. What follows the head is the context's own text, which a
// driver may word differently, so only the head is compared.
func endedContext(t *testing.T, e *env, ended context.Context, code fault.Code, cause error) {
	t.Helper()
	absent, held := e.key("absent"), e.key("held")
	e.set(t, held, []byte("5"), long)
	for _, m := range methods {
		head := code.String() + " op=" + m.op
		for _, key := range []string{absent, held} {
			err := m.do(ended, e.s, key, []byte("v"), long)
			if !fault.Is(err, code) || !errors.Is(err, cause) {
				t.Fatalf("%s: err = %v, want fault %d wrapping %v", m.op, err, code.Number(), cause)
			}
			if text := err.Error(); text != head && !strings.HasPrefix(text, head+":") {
				t.Fatalf("%s: err = %q, want it to start with %q", m.op, text, head)
			}
		}
	}
	e.wantAbsent(t, absent)
	e.wantValue(t, held, []byte("5"))
}

func keyNeverInErrors(t *testing.T, e *env) {
	const secretValue = "S3CRET-VALUE"
	secretKey := e.key("alice@example.com")
	// The big ones start with the secret, so a refusal that echoed its argument would show it.
	longKey := padTo(secretKey, kvstore.MaxKeyBytes+1)
	bigValue := []byte(secretValue + strings.Repeat("v", kvstore.MaxValueBytes))

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	var errs []error
	for _, m := range methods {
		errs = append(errs,
			m.do(e.ctx, e.s, longKey, []byte(secretValue), long),
			m.do(e.ctx, e.s, "", []byte(secretValue), long),
			m.do(canceled, e.s, secretKey, []byte(secretValue), long),
			m.do(expired, e.s, secretKey, []byte(secretValue), long),
		)
		if takesTTL(m.op) {
			errs = append(errs, m.do(e.ctx, e.s, secretKey, []byte(secretValue), 0))
		}
		if takesValue(m.op) {
			errs = append(errs, m.do(e.ctx, e.s, secretKey, bigValue, long))
		}
	}
	e.set(t, secretKey, []byte(secretValue), long)
	_, err := e.s.Increment(e.ctx, secretKey, long)
	errs = append(errs, err)
	maxKey := e.key("alice@example.com:max")
	e.set(t, maxKey, []byte("9223372036854775807"), long)
	_, err = e.s.Increment(e.ctx, maxKey, long)
	errs = append(errs, err)

	for i, err := range errs {
		if err == nil {
			t.Fatalf("refusal %d returned no error", i)
		}
		var line bytes.Buffer
		slog.New(slog.NewJSONHandler(&line, nil)).Error("x", "error", err)
		for what, text := range map[string]string{"error text": err.Error(), "log line": line.String()} {
			for _, secret := range []string{"alice@example.com", secretValue, e.prefix} {
				if strings.Contains(text, secret) {
					t.Errorf("refusal %d: the %s holds %q: %s", i, what, secret, text)
				}
			}
		}
	}
}

func closed(t *testing.T, e *env) {
	c, ok := e.s.(io.Closer)
	if !ok {
		t.Skip("the store is not an io.Closer")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, m := range methods {
		err := m.do(e.ctx, e.s, e.key("k"), []byte("v"), long)
		wantFault(t, err, kvstore.ErrClosed, "91003 The key-value store is closed op="+m.op)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
