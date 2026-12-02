package memory

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

const minSweepWrites = 1024

// Option changes how New builds a Store.
type Option func(*options)

type options struct {
	now func() time.Time
}

// WithClock makes the store read time from now instead of time.Now, so a test controls expiry. A
// nil now makes New panic: a store with no clock could not tell what has expired.
func WithClock(now func() time.Time) Option {
	return func(o *options) { o.now = now }
}

// Store is an in-memory kvstore.Store.
type Store struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]entry
	closed  bool
	// writes counts the writes that changed the store since the last sweep and heldAfterSweep the
	// entries that sweep left; together they bound the map without a goroutine. A refused write
	// (a taken SetIfAbsent, a refused Increment) is not counted.
	writes         int
	heldAfterSweep int
}

type entry struct {
	value   []byte
	expires time.Time
	// forever is for a TTL too long to add to an instant as a time.Duration: about 292 years of
	// milliseconds fit in a Duration, and the longest TTL rounds up past that by less than a
	// millisecond. Such an entry outlives any time.Time a program can reach.
	forever bool
}

func (e entry) alive(now time.Time) bool {
	return e.forever || now.Before(e.expires)
}

var _ kvstore.Store = (*Store)(nil)

// New returns an empty store. It panics when WithClock was given a nil clock.
func New(opts ...Option) *Store {
	o := options{now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	if o.now == nil {
		panic("memory: WithClock needs a clock")
	}
	return &Store{now: o.now, entries: make(map[string]entry)}
}

// Get implements kvstore.Store.
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	const op = "get"
	if err := checkKey(op, key); err != nil {
		return nil, false, err
	}
	value, ok, err := s.read(ctx, op, key)
	if err != nil || !ok {
		return nil, false, err
	}
	// Stored slices are never changed after they are inserted (Set, SetIfAbsent and Increment put
	// in a new one), so the copy of up to 1 MiB is safe outside the lock.
	return clone(value), true, nil
}

// read returns the stored slice under key, not a copy, so Get can copy it after s.mu is released.
func (s *Store) read(ctx context.Context, op, key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx, op); err != nil {
		return nil, false, err
	}
	e, ok := s.live(key, s.now())
	return e.value, ok, nil
}

// Set implements kvstore.Store.
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	const op = "set"
	if err := checkWrite(op, key, value, ttl); err != nil {
		return err
	}
	// The copy is made before locking so a large value does not hold other callers up.
	value = clone(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx, op); err != nil {
		return err
	}
	now := s.now()
	s.countWrite(now)
	s.entries[key] = newEntry(value, now, ttl)
	return nil
}

// SetIfAbsent implements kvstore.Store.
func (s *Store) SetIfAbsent(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	const op = "setIfAbsent"
	if err := checkWrite(op, key, value, ttl); err != nil {
		return false, err
	}
	value = clone(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx, op); err != nil {
		return false, err
	}
	now := s.now()
	if _, ok := s.live(key, now); ok {
		return false, nil
	}
	s.countWrite(now)
	s.entries[key] = newEntry(value, now, ttl)
	return true, nil
}

// Increment implements kvstore.Store.
func (s *Store) Increment(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	const op = "increment"
	if err := checkKey(op, key); err != nil {
		return 0, err
	}
	if err := checkTTL(op, ttl); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx, op); err != nil {
		return 0, err
	}
	now := s.now()
	e, ok := s.live(key, now)
	if !ok {
		s.countWrite(now)
		s.entries[key] = newEntry([]byte("1"), now, ttl)
		return 1, nil
	}
	n, err := parseCounter(op, e.value)
	if err != nil {
		return 0, err
	}
	s.countWrite(now)
	n++
	// The entry keeps its expiry: a window is fixed from its first increment.
	e.value = strconv.AppendInt(nil, n, 10)
	s.entries[key] = e
	return n, nil
}

// Delete implements kvstore.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	const op = "delete"
	if err := checkKey(op, key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ready(ctx, op); err != nil {
		return err
	}
	delete(s.entries, key)
	return nil
}

// Close makes every later call fail with kvstore.ErrClosed and frees what the store holds. Closing
// twice is not an error.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.entries = nil
	return nil
}

// Len is the number of entries held, expired ones not yet swept included.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// ready is nil when the store is open and the context has not ended, checked in that order. The
// caller holds s.mu.
func (s *Store) ready(ctx context.Context, op string) error {
	if s.closed {
		return fault.New(kvstore.ErrClosed, "op", op)
	}
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, kvstore.ErrTimeout, "op", op)
	default:
		return fault.Wrap(err, kvstore.ErrCanceled, "op", op)
	}
}

// live returns the entry under key if it has not expired, and removes it if it has. The caller
// holds s.mu.
func (s *Store) live(key string, now time.Time) (entry, bool) {
	e, ok := s.entries[key]
	if !ok {
		return entry{}, false
	}
	if !e.alive(now) {
		delete(s.entries, key)
		return entry{}, false
	}
	return e, true
}

// countWrite sweeps the expired entries once the writes since the last sweep reach the larger of
// minSweepWrites and what the last sweep left. The store then holds at most about twice its live
// entries plus minSweepWrites, at O(1) amortized cost per write. The caller holds s.mu.
func (s *Store) countWrite(now time.Time) {
	s.writes++
	if s.writes < max(minSweepWrites, s.heldAfterSweep) {
		return
	}
	for k, e := range s.entries {
		if !e.alive(now) {
			delete(s.entries, k)
		}
	}
	s.writes = 0
	s.heldAfterSweep = len(s.entries)
}

func newEntry(value []byte, now time.Time, ttl time.Duration) entry {
	// Divide first and add on a remainder: rounding up with ttl+ms-1 would overflow near MaxInt64.
	// A server keeps whole milliseconds and refuses PX 0, so the driver sends the same count.
	ms := int64(ttl / time.Millisecond)
	if ttl%time.Millisecond != 0 {
		ms++
	}
	if ms > math.MaxInt64/int64(time.Millisecond) {
		return entry{value: value, forever: true}
	}
	return entry{value: value, expires: now.Add(time.Duration(ms) * time.Millisecond)}
}

func parseCounter(op string, value []byte) (int64, error) {
	n, err := strconv.ParseInt(string(value), 10, 64)
	// ParseInt takes "+5" and "01"; the servers do not, and neither does the store. The buffer
	// holds the longest int64 ("-9223372036854775808"), so the comparison does not allocate.
	var canonical [20]byte
	if err != nil || !bytes.Equal(strconv.AppendInt(canonical[:0], n, 10), value) {
		return 0, fault.New(kvstore.ErrNotCounter, "op", op, "reason", "Not an integer")
	}
	if n == math.MaxInt64 {
		return 0, fault.New(kvstore.ErrNotCounter, "op", op, "reason", "Overflow")
	}
	return n, nil
}

func checkWrite(op, key string, value []byte, ttl time.Duration) error {
	if err := checkKey(op, key); err != nil {
		return err
	}
	if len(value) > kvstore.MaxValueBytes {
		return invalid(op, "Value too large")
	}
	return checkTTL(op, ttl)
}

func checkKey(op, key string) error {
	switch {
	case len(key) == 0:
		return invalid(op, "Empty key")
	case len(key) > kvstore.MaxKeyBytes:
		return invalid(op, "Key too long")
	}
	return nil
}

func checkTTL(op string, ttl time.Duration) error {
	if ttl <= 0 {
		return invalid(op, "TTL not positive")
	}
	return nil
}

func invalid(op, reason string) error {
	return fault.New(kvstore.ErrInvalidArgument, "op", op, "reason", reason)
}

func clone(b []byte) []byte {
	// A nil value is stored as empty, so Get can tell it from a missing key by the bool alone and
	// always returns a non-nil slice for a present key.
	return append([]byte{}, b...)
}
