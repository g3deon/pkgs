package encryption_test

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/encryption"
)

// These benchmarks measure the package's own public API on its hot paths, so a later change can be
// compared with them. A value is a national ID number (short) or 1 KiB, the two sizes a repository
// seals.
const (
	purpose    = "users.national_id"
	otherUse   = "users.phone"
	shortValue = "1712345678"
)

// Results go to package-level variables so the compiler cannot drop the calls.
var (
	sinkString string
	sinkBool   bool
	sinkRing   *encryption.Keyring
	sinkIndex  *encryption.Index
)

// newKey returns a fresh key as `openssl rand -base64 32` prints it.
func newKey(b *testing.B) string {
	b.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		b.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// newRing builds a Keyring from "id:key" entries, the first being the active one.
func newRing(b *testing.B, entries ...string) *encryption.Keyring {
	b.Helper()
	ring, err := encryption.NewKeyring(strings.Join(entries, ","))
	if err != nil {
		b.Fatal(err)
	}
	return ring
}

func newIndex(b *testing.B) *encryption.Index {
	b.Helper()
	index, err := encryption.NewIndex(newKey(b))
	if err != nil {
		b.Fatal(err)
	}
	return index
}

func BenchmarkNewKeyring_oneKey(b *testing.B) {
	keys := "k1:" + newKey(b)

	b.ReportAllocs()
	for b.Loop() {
		ring, err := encryption.NewKeyring(keys)
		if err != nil {
			b.Fatal(err)
		}
		sinkRing = ring
	}
}

func BenchmarkNewKeyring_threeKeys(b *testing.B) {
	keys := "k3:" + newKey(b) + ", k2:" + newKey(b) + ", k1:" + newKey(b)

	b.ReportAllocs()
	for b.Loop() {
		ring, err := encryption.NewKeyring(keys)
		if err != nil {
			b.Fatal(err)
		}
		sinkRing = ring
	}
}

func BenchmarkNewIndex(b *testing.B) {
	key := newKey(b)

	b.ReportAllocs()
	for b.Loop() {
		index, err := encryption.NewIndex(key)
		if err != nil {
			b.Fatal(err)
		}
		sinkIndex = index
	}
}

func BenchmarkSeal_short(b *testing.B) {
	ring := newRing(b, "k1:"+newKey(b))

	b.ReportAllocs()
	for b.Loop() {
		sinkString = ring.Seal(shortValue, purpose)
	}
}

func BenchmarkSeal_1KiB(b *testing.B) {
	ring := newRing(b, "k1:"+newKey(b))
	value := strings.Repeat("x", 1024)

	b.ReportAllocs()
	b.SetBytes(int64(len(value)))
	for b.Loop() {
		sinkString = ring.Seal(value, purpose)
	}
}

func BenchmarkOpen_short(b *testing.B) {
	ring := newRing(b, "k1:"+newKey(b))
	sealed := ring.Seal(shortValue, purpose)

	b.ReportAllocs()
	for b.Loop() {
		plain, err := ring.Open(sealed, purpose)
		if err != nil {
			b.Fatal(err)
		}
		sinkString = plain
	}
}

func BenchmarkOpen_1KiB(b *testing.B) {
	ring := newRing(b, "k1:"+newKey(b))
	value := strings.Repeat("x", 1024)
	sealed := ring.Seal(value, purpose)

	b.ReportAllocs()
	b.SetBytes(int64(len(value)))
	for b.Loop() {
		plain, err := ring.Open(sealed, purpose)
		if err != nil {
			b.Fatal(err)
		}
		sinkString = plain
	}
}

// BenchmarkOpen_afterRotation opens a value sealed with the old key, which is second in the ring
// now, as every row not yet resealed is during a rotation.
func BenchmarkOpen_afterRotation(b *testing.B) {
	oldEntry := "k1:" + newKey(b)
	sealed := newRing(b, oldEntry).Seal(shortValue, purpose)
	rotated := newRing(b, "k2:"+newKey(b), oldEntry)

	b.ReportAllocs()
	for b.Loop() {
		plain, err := rotated.Open(sealed, purpose)
		if err != nil {
			b.Fatal(err)
		}
		sinkString = plain
	}
}

// BenchmarkOpen_wrongPurpose is the failing path: the GCM check fails and an ErrOpen fault is made.
func BenchmarkOpen_wrongPurpose(b *testing.B) {
	ring := newRing(b, "k1:"+newKey(b))
	sealed := ring.Seal(shortValue, purpose)

	b.ReportAllocs()
	for b.Loop() {
		plain, err := ring.Open(sealed, otherUse)
		if err == nil {
			b.Fatal("Open accepted another purpose")
		}
		sinkString = plain
	}
}

func BenchmarkIndexOf(b *testing.B) {
	index := newIndex(b)

	b.ReportAllocs()
	for b.Loop() {
		sinkString = index.Of(shortValue, purpose)
	}
}

func BenchmarkIndexMatches(b *testing.B) {
	index := newIndex(b)
	stored := index.Of(shortValue, purpose)

	b.ReportAllocs()
	for b.Loop() {
		sinkBool = index.Matches(stored, shortValue, purpose)
	}
	if !sinkBool {
		b.Fatal("Matches rejected the index Of made")
	}
}
