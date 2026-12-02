// Package kvstoretest is the conformance suite every kvstore.Store passes, and the fake clock that
// makes memory's expiry testable. A new implementation runs Run in its own tests; the same cases
// run on memory and on a server, so the package's rules (see package kvstore) hold whichever runs.
//
// # Running the suite
//
// Run takes a Harness, called once per case, so each case has its own store. It returns the store
// and wait, the function that lets time pass for it. For memory that is a Clock's Advance, so the
// suite takes no real time:
//
//	func TestConformance(t *testing.T) {
//		kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
//			clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
//			s := memory.New(memory.WithClock(clk.Now))
//			t.Cleanup(func() { _ = s.Close() })
//			return s, clk.Advance
//		})
//	}
//
// For a server, wait is time.Sleep and the harness opens a client on the server's address; it
// registers its own cleanup (t.Cleanup), because the suite never closes a store except in the cases
// that test closing. The cases are parallel subtests (t.Parallel), so run with -race, and a harness
// shares nothing between calls but the server. The example above is
// tests/units/kvstore/conformance_test.go.
//
// # What it checks
//
// Every rule in the kvstore documentation: reads and writes of any bytes, with copies on the way in
// and out, and keys that differ by one byte (even after a NUL) held apart; the key, value and TTL
// limits and the order the arguments (key, value, TTL), a closed store and the context are checked
// in; expiry (Set replacing the TTL, SetIfAbsent giving a stored key its TTL and leaving a taken
// one's alone, Increment keeping the window it started with); counters and what is not one (a
// decimal outside int64 is "Not an integer"); Delete; concurrent Increment and SetIfAbsent; a
// canceled or expired context on every method; and that no refusal, in its text or in a JSON slog
// line, holds a key or a value.
//
// A store that is also an io.Closer gets one more case: Close returns nil, every method then
// returns kvstore.ErrClosed with its op pair, and a second Close returns nil. The check-order case
// also uses Close, to see that a closed store beats a canceled context.
//
// # Time and keys
//
// The suite never asserts an exact instant, since a server keeps its own clock. "Gone" is a 500 ms
// TTL followed by wait(1s); "still there" is a 10 s TTL read at once; the fixed window is a 1 s TTL
// with two waits of 600 ms, so a second Increment that extended the window is caught by a margin
// of 400 ms either way. The exact instants (readable at t+ttl-1ns, gone at t+ttl, 1ns rounded to
// 1ms) are tested in memory's own unit tests.
//
// Each case writes only keys under its own prefix, "kvstoretest:<unix nanos>:<counter>:", so
// parallel cases and repeated runs (-count=5) never meet on one server. Nothing is flushed, and the
// values the suite leaves expire within seconds. Every call made by a case is bounded by a 30 s
// context.
package kvstoretest
