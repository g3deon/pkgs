package password_test

import (
	"context"
	"sync/atomic"
	"testing"

	"go.g3deon.com/pkgs/password"
)

// These benchmarks measure the package's own public API on its hot paths, so a later change can be
// compared with them. Argon2id is slow on purpose: a Hash or Verify takes tens of milliseconds and
// allocates the profile's memory, so b.Loop settles on few iterations.
const (
	secret = "correct horse battery staple"
	wrong  = "Tr0ub4dor&3"
)

// Results go to package-level variables so the compiler cannot drop the calls. The parallel
// benchmarks add to sinkBytes, since goroutines must not write one plain variable.
var (
	sinkString string
	sinkError  error
	sinkBool   bool
	sinkBytes  atomic.Int64
)

// newHasher makes a Hasher with the given settings, the zero fields taking the defaults (OWASP's
// minimum profile, 19 MiB, 2 iterations, 1 thread, at most 4 hashes at once).
func newHasher(b *testing.B, cfg password.Config) *password.Hasher {
	b.Helper()
	h, err := password.New(cfg)
	if err != nil {
		b.Fatal(err)
	}
	return h
}

// hashOf returns a stored hash of secret made by h.
func hashOf(b *testing.B, h *password.Hasher) string {
	b.Helper()
	encoded, err := h.Hash(context.Background(), secret)
	if err != nil {
		b.Fatal(err)
	}
	return encoded
}

func BenchmarkHash(b *testing.B) {
	h := newHasher(b, password.Config{})
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		encoded, err := h.Hash(ctx, secret)
		if err != nil {
			b.Fatal(err)
		}
		sinkString = encoded
	}
}

// BenchmarkHash_rfc9106LowMemory is RFC 9106's second recommended profile (64 MiB, 3 iterations,
// 4 threads), what a program gets by configuration when it wants more than OWASP's minimum.
func BenchmarkHash_rfc9106LowMemory(b *testing.B) {
	h := newHasher(b, password.Config{Memory: 64 * 1024, Iterations: 3, Threads: 4})
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		encoded, err := h.Hash(ctx, secret)
		if err != nil {
			b.Fatal(err)
		}
		sinkString = encoded
	}
}

func BenchmarkVerify(b *testing.B) {
	h := newHasher(b, password.Config{})
	encoded := hashOf(b, h)
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		if err := h.Verify(ctx, secret, encoded); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkVerify_wrongPassword is the failing login: the whole Argon2id runs, then ErrMismatch is
// made.
func BenchmarkVerify_wrongPassword(b *testing.B) {
	h := newHasher(b, password.Config{})
	encoded := hashOf(b, h)
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		err := h.Verify(ctx, wrong, encoded)
		if err == nil {
			b.Fatal("Verify accepted a wrong password")
		}
		sinkError = err
	}
}

// BenchmarkVerify_invalidHash is a stored text that does not parse: no slot is taken and nothing is
// hashed, so it is the cost of the parser and the fault.
func BenchmarkVerify_invalidHash(b *testing.B) {
	h := newHasher(b, password.Config{})
	ctx := context.Background()

	b.ReportAllocs()
	for b.Loop() {
		err := h.Verify(ctx, secret, "$argon2id$v=19$m=19456,t=2,p=1$not-base64$nor-this")
		if err == nil {
			b.Fatal("Verify accepted a malformed hash")
		}
		sinkError = err
	}
}

// BenchmarkNeedsRehash_current is a hash made with the Hasher's own settings: parsed, compared, no
// rehash. A program asks it after every successful login.
func BenchmarkNeedsRehash_current(b *testing.B) {
	h := newHasher(b, password.Config{})
	encoded := hashOf(b, h)

	b.ReportAllocs()
	for b.Loop() {
		sinkBool = h.NeedsRehash(encoded)
	}
	if sinkBool {
		b.Fatal("NeedsRehash asked to redo a hash made with the current settings")
	}
}

// BenchmarkNeedsRehash_weaker is a hash made before the settings were raised.
func BenchmarkNeedsRehash_weaker(b *testing.B) {
	encoded := hashOf(b, newHasher(b, password.Config{Memory: 8 * 1024, Iterations: 1}))
	h := newHasher(b, password.Config{})

	b.ReportAllocs()
	for b.Loop() {
		sinkBool = h.NeedsRehash(encoded)
	}
	if !sinkBool {
		b.Fatal("NeedsRehash kept a weaker hash")
	}
}

// hashParallel runs Hash on every goroutine RunParallel starts (GOMAXPROCS) against one Hasher
// capped at maxConcurrent, so ns/op falls with the cap until the CPU runs out and the cap is
// visible: at 1 it is the time of one hash, at 4 about a quarter of it on four cores.
func hashParallel(b *testing.B, maxConcurrent int) {
	h := newHasher(b, password.Config{MaxConcurrent: maxConcurrent})
	ctx := context.Background()

	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var n int64
		for pb.Next() {
			encoded, err := h.Hash(ctx, secret)
			if err != nil {
				// b.Fatal must not be called from a goroutine the benchmark did not start.
				b.Error(err)
				return
			}
			n += int64(len(encoded))
		}
		sinkBytes.Add(n)
	})
}

func BenchmarkHash_parallelCap1(b *testing.B) { hashParallel(b, 1) }

// BenchmarkHash_parallelCap4 is the default cap.
func BenchmarkHash_parallelCap4(b *testing.B) { hashParallel(b, 4) }

func BenchmarkHash_parallelCap16(b *testing.B) { hashParallel(b, 16) }
