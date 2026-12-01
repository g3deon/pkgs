// Package memory is an in-memory kvstore.Store for tests and for programs that run as one process.
// Two replicas each with their own memory share nothing, so production uses the driver
// (kvstore/redis); the guide refuses in-process stores there.
//
// It follows every rule of the Store contract in the kvstore package documentation (keys, values,
// TTLs, counters, the order of checks) and returns the faults listed below. Its expiry is exact: a
// value set for ttl at instant t is readable before t+ttl and gone at t+ttl. Time comes from the
// function given to WithClock (time.Now by default), so a test makes time pass with a
// kvstoretest.Clock instead of sleeping. The context is the only thing that runs on the real clock.
//
// The store has one mutex and no goroutine, so none can leak and Close has nothing to stop. Expired
// entries are removed when Get finds one and by a sweep: every Set, every SetIfAbsent that stores
// and every Increment that is not refused counts (Get and Delete do not), and when the writes since
// the last sweep reach the larger of 1024 and the entries that sweep left, the write first removes
// every expired entry before it stores its own entry. While the store is small (the last sweep left
// at most 1024 entries, or there has been none since New) the 1024th counted write is the one that
// sweeps. The store therefore holds at most about twice its live entries plus 1024, at O(1)
// amortized cost per write. A Go map does not shrink, so its capacity stays at the high-water mark.
// Len reports the entries held, expired ones not yet swept included, so a test can check the bound;
// after Close it is 0.
//
// It passes the conformance suite, kvstoretest.Run, like every implementation.
//
// New panics when WithClock is given a nil clock.
//
// Close makes every later call return kvstore.ErrClosed and frees what the store holds; closing
// again returns nil.
//
// # Faults
//
// It returns only these faults of module 910, all defined in package kvstore, with the pairs and
// reasons the kvstore documentation lists, and none carries a key or a value:
//
//   - 91001 ErrInvalidArgument: pairs op and reason ("Empty key", "Key too long", "Value too large"
//     or "TTL not positive"); its text is, for example,
//     "91001 Invalid key-value store argument op=set reason=TTL not positive".
//   - 91002 ErrNotCounter: pairs op ("increment") and reason ("Not an integer" or "Overflow").
//   - 91003 ErrClosed: pair op.
//   - 91004 ErrCanceled: pair op; wraps context.Canceled.
//   - 91005 ErrTimeout: pair op; wraps context.DeadlineExceeded.
//
// # Usage
//
// A test builds a store with a clock it controls, so a window or a revocation ends without
// sleeping.
//
//	ctx := context.Background()
//	clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
//	store := memory.New(memory.WithClock(clk.Now))
//	defer store.Close()
//
//	// A revocation lasts as long as the token would have.
//	_ = store.Set(ctx, "revoked:3f2a9c", []byte{1}, 15*time.Minute)
//	_, revoked, _ := store.Get(ctx, "revoked:3f2a9c")
//	fmt.Println(revoked)
//	clk.Advance(15 * time.Minute)
//	_, revoked, _ = store.Get(ctx, "revoked:3f2a9c")
//	fmt.Println(revoked)
//	// Output:
//	// true
//	// false
//
// Runnable example: tests/units/kvstore/example_test.go (ExampleNew).
package memory
