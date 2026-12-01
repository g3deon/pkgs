// Package kvstore holds the short-lived values a program's replicas share. It is a port: Store,
// with an in-memory implementation (package memory) for tests and single-process programs and a
// driver for Redis or Valkey (package redis). Every implementation passes the same conformance
// suite (package kvstoretest), so a use case tested on memory behaves the same in production.
//
// Three uses are what it is for:
//
//   - revocations: a token ID revoked until the token would have expired anyway (Set, then Get);
//   - counters: a rate limit's window (Increment);
//   - markers: an idempotency key or a "done once" flag (SetIfAbsent).
//
// Every value expires: no method stores without a TTL, so the store never fills with values nobody
// removes. It is not a Redis client: there are no lists, hashes, sets, scans or pipelines, no way
// to read a value's remaining TTL and no increment by more than 1. When the store is down, whether
// a program lets the request through or refuses it is the caller's choice; a revocation check
// should refuse.
//
// # Rules
//
// The same for every implementation, and checked by kvstoretest.
//
//   - A key is 1 to MaxKeyBytes (1024) bytes and a value 0 to MaxValueBytes (1 MiB). Keys and
//     values are any bytes: NUL, newlines and invalid UTF-8 are allowed, and keys that differ by
//     one byte are different keys.
//   - Checks run in this order: the arguments (the key, then the value, then the TTL), then a
//     closed store, then the context. A call refused by any of them changes nothing.
//   - A TTL of zero or less is refused. A TTL is rounded up to a whole millisecond (1ns becomes 1ms
//     and 1.5ms becomes 2ms), because a server keeps milliseconds. There is no maximum TTL: the
//     longest time.Duration, about 292 years, is accepted.
//   - A value is copied on the way in and on the way out. A nil value is stored as empty, and Get
//     returns a non-nil empty slice for it.
//   - Get returns nil, false and no error for a key that holds nothing: never set, deleted or
//     expired. Absence is not a fault.
//   - Set replaces the value and its expiry. SetIfAbsent stores only when the key holds nothing and
//     says whether it did; an existing value keeps its value and its expiry. Of several SetIfAbsent
//     calls on one key, exactly one stores.
//   - Increment adds 1 and returns the new count; no count is lost under concurrent calls. A key
//     that holds nothing becomes 1 and expires after the TTL. A key that already has an expiry
//     keeps it, so a window is fixed from its first increment, and a later Increment never extends
//     it. The count is stored as canonical decimal text, so Get reads "3". A value written by Set
//     can be incremented when it is a canonical decimal int64 ("-5", "0" and "41" are; "01", "+5",
//     " 5" and "-0" are not).
//   - Delete removes the value; a key that holds nothing is not an error.
//   - A value set for ttl at instant t is readable before t+ttl and gone from t+ttl on. In memory
//     the instant is exact; on a server it is the server's clock, within a few milliseconds as a
//     client sees it.
//   - Implementations are safe for concurrent use.
//
// # Faults
//
// Every failure is a fault of module 910, and all the codes are defined here, so
// fault.Is(err, kvstore.ErrUnavailable) holds whichever implementation runs. Package memory returns
// 91001 to 91005; the driver may return any of them. No fault, error text or log holds a key, a
// value, the URL, a user name or a password: a fault names the operation only, and a caller that
// wants the key in its own logs wraps the fault with its own pairs.
//
// The "op" pair is one of "get", "set", "setIfAbsent", "increment", "delete" or "open".
//
//	91001 ErrInvalidArgument  InvalidArgument      pairs op, reason: "Empty key", "Key too long",
//	                                               "Value too large", "TTL not positive"
//	91002 ErrNotCounter       FailedPrecondition   pairs op ("increment"), reason: "Not an integer",
//	                                               "Overflow" (the value is at the largest int64)
//	91003 ErrClosed           FailedPrecondition   pair op
//	91004 ErrCanceled         Canceled             pair op; wraps the context's error
//	91005 ErrTimeout          DeadlineExceeded     pair op; wraps the context's error
//	91006 ErrUnavailable      Unavailable          pair op; host (only with op "open"); either reply
//	                                               (a server error code from the closed list the
//	                                               driver documents, ERR for any other) or the
//	                                               client's network error as the cause
//	91007 ErrCommand          Internal             pairs op, reply (a server error code from that
//	                                               list, ERR for any other); no cause
//	91008 ErrInvalidConfig    InvalidArgument      pair setting ("URL"), reason: "Empty",
//	                                               "Invalid URL"; no cause
//
// 91001 can come from a client's input (an idempotency key built from a header) and reaches the
// client as it is; a caller that passes client text checks MaxKeyBytes first. Every other code is
// the program's. 91001 to 91004 and 91008 are expected faults (fault.Expected); 91005 to 91007 are
// not.
//
// A refused Increment (91002) leaves the value and its expiry unchanged. A decimal outside int64
// ("9223372036854775808") is "Not an integer", since it is no int64; only the largest int64 itself
// is "Overflow".
//
// A fault that wraps a cause (91004, 91005 and the network error of 91006) reads as the fault's
// text, then ": " and the cause's text, as in "91004 The key-value store call was canceled op=get:
// context canceled". A call that fails returns the zero values: nil and false from Get, false from
// SetIfAbsent, 0 from Increment.
//
// # Usage
//
// A program holds one Store, memory in tests and the driver in production, and uses it for the
// three things above. Time is the Clock's here, so the example needs no sleep.
//
//	ctx := context.Background()
//	clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
//	store := memory.New(memory.WithClock(clk.Now))
//	defer store.Close()
//
//	// A rate limit: the window starts at the first attempt and is not extended by the others.
//	for range 3 {
//		n, _ := store.Increment(ctx, "rate:login:203.0.113.7", time.Minute)
//		fmt.Println(n)
//	}
//
//	// An idempotency marker: only the first caller with a key does the work.
//	first, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
//	again, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
//	fmt.Println(first)
//	fmt.Println(again)
//
//	// A revocation lasts as long as the token would have.
//	_ = store.Set(ctx, "revoked:3f2a9c", []byte{1}, 15*time.Minute)
//	_, revoked, _ := store.Get(ctx, "revoked:3f2a9c")
//	fmt.Println(revoked)
//	clk.Advance(15 * time.Minute)
//	_, revoked, _ = store.Get(ctx, "revoked:3f2a9c")
//	fmt.Println(revoked)
//	// Output:
//	// 1
//	// 2
//	// 3
//	// true
//	// false
//	// true
//	// false
//
// Runnable examples: tests/units/kvstore/example_test.go.
package kvstore
