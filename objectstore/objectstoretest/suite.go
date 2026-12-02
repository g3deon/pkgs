// Package objectstoretest is the conformance suite every objectstore.Store driver passes: one call,
// Run, in the driver's own tests. It ships in the objectstore module so a driver in another module,
// or a program's own Store, can run it too.
package objectstoretest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// Options says what a driver documents it cannot do. A driver marks the exception; the bar is never
// lowered for all.
type Options struct {
	// KeyConflicts is true when the store refuses a key that is a parent or a child of another with
	// objectstore.ErrKeyConflict (memory, local). False skips Keys/Conflict.
	KeyConflicts bool
	// BuffersPuts is true when Put holds the whole object (memory). It skips the Put half of the
	// streaming check.
	BuffersPuts bool
	// MaxBuffered is the most a Put or a Get may add to the live heap while streaming; 0 means 8 MiB.
	MaxBuffered int64
	// LargeObject is the size of the streaming object; 0 means 64 MiB. It must be larger than
	// MaxBuffered (Run stops otherwise): a store that held the whole object would add LargeObject
	// bytes to the heap, and the heap is looked at every 8 MiB and once at the end, so a smaller
	// object than MaxBuffered could never show a buffer.
	LargeObject int64
	// ManyObjects is how many objects List/Many stores to cross a listing's page (s3: 1005, past a
	// 1000-key page); 0 skips that test.
	ManyObjects int
}

// Run runs every conformance test; each subtest gets a new, empty store from newStore. Run must not
// be called from a parallel test: the streaming check measures the heap and runs first, alone.
//
// What a driver author needs to know to pass:
//
//   - newStore is called from parallel subtests at the same time, so it must be safe for concurrent
//     use (an s3 driver: a bucket of its own each time), and it registers its own cleanup with
//     t.Cleanup on the t it is given: the suite closes nothing.
//   - An error is checked by its text up to the first ": ", which must be the fault's code followed
//     by exactly the pairs the design documents, in that order, with none added: ErrNotFound is
//     "... key=<key>", never with "errorCode" or "status" besides, and "op" comes before "key". The text
//     after ": " is the driver's cause and is not looked at.
//   - A call validates its arguments first (the key or the prefix, then the content type) and only
//     then looks at the context: an invalid key with a canceled context is ErrInvalidKey
//     (Stress/ValidationBeforeContext).
//   - Modified must be set, in UTC and within ten minutes of this machine's clock: S3 keeps seconds
//     and a Docker VM's clock drifts after the host sleeps, but a zone's offset is never that small.
//   - Streaming needs LargeObject bytes of RAM when the driver keeps its objects in memory (64 MiB
//     by default), and LargeObject larger than MaxBuffered.
//
// The subtests, by group:
//
//	Basic/RoundTrip                      sizes 0, 1 and 1025: bytes, Info of Put, Stat and Get
//	Basic/ContentType                    "text/plain; charset=utf-8" comes back verbatim
//	Basic/Replace                        a second Put replaces bytes and content type, the ETag changes
//	Basic/StatMissing, Basic/GetMissing  ErrNotFound with the pair key; Get gives no reader
//	Basic/Delete                         idempotent, also for a key never stored
//	Basic/InvalidContentType             ErrInvalidContentType, nothing stored
//	Basic/BodyFails                      ErrBodyRead wrapping the body's error, nothing stored
//	Keys/Accepted                        every accepted key form round-trips and is listed
//	Keys/CaseAndNormalizationAreDistinct A and a, NFC and NFD é are four keys
//	Keys/Refused                         every refused key and prefix: ErrInvalidKey, its reason, never the key
//	Keys/Conflict                        parent and child keys (only with Options.KeyConflicts)
//	List/Order, List/Prefix, List/DeleteWhileListing
//	List/Break                           breaking out of the loop stops it, and a write right after does not block
//	List/Many                            Options.ManyObjects objects listed once, in order
//
//	Streaming/Put                        a LargeObject body of unknown length adds at most MaxBuffered to the
//	                                     live heap (skipped with Options.BuffersPuts)
//	Streaming/Get                        the same object read back hashes alike and adds at most MaxBuffered
//	Stress/ValidationBeforeContext       an invalid key, prefix or content type with a canceled or expired
//	                                     context is ErrInvalidKey or ErrInvalidContentType, not a context fault
//	Stress/ContextBefore                 a canceled or expired context: ErrCanceled or ErrTimeout from every
//	                                     call, nothing stored or deleted
//	Stress/ContextDuringPut              a context canceled mid-body: ErrCanceled, the old object stays
//	Stress/ContextWinsOverBodyError      a body that fails because the context ended is ErrCanceled, not
//	                                     ErrBodyRead; a body that never ends under a deadline is ErrTimeout
//	Stress/ContextDuringRead             a context canceled during a Read: ErrCanceled, not io.EOF
//	Stress/FailedPutKeepsOldObject       a Put whose body fails leaves the old object whole
//	Stress/ReadersSeeWholeVersions       readers racing replacing Puts only ever read one whole version
//	Stress/DistinctKeys                  concurrent Put, Get and Delete on distinct keys while listing: every
//	                                     key that stays is listed once, in order, on every pass
func Run(t *testing.T, newStore func(t *testing.T) objectstore.Store, opts Options) {
	t.Helper()
	s := &suite{newStore: newStore, opts: opts}
	// First and alone: its subtests are not parallel, and the groups after it wait for their
	// parallel subtests before the next starts, so nothing else touches the heap while it measures.
	t.Run("Streaming", s.streaming)
	t.Run("Basic", s.basic)
	t.Run("Keys", s.keys)
	t.Run("List", s.list)
	t.Run("Stress", s.stress)
}

type suite struct {
	newStore func(t *testing.T) objectstore.Store
	opts     Options
}

// run is a parallel subtest with a store of its own.
func (s *suite) run(t *testing.T, name string, f func(t *testing.T, store objectstore.Store)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t.Parallel()
		f(t, s.newStore(t))
	})
}

// errBoom is what a failing body returns. It is a plain error, never a fault: this package ships to
// consumers and defines no fault code.
var errBoom = errors.New("boom")

// secretMark stands for a key that may hold personal data: it must never reach an error or a log.
const secretMark = "SECRETMARK"

// clockSlack is how far Modified may be from this machine's clock: S3 keeps seconds, and a Docker
// VM's clock can drift by minutes after the host sleeps, until its time sync catches up. It stays
// under S3's 15 minutes of tolerated skew (past it no request works anyway) and under the 30
// minutes of the smallest non-zero UTC offset, so a local time labelled UTC is still caught. The
// check is that Modified is set, UTC and plausible.
const clockSlack = 10 * time.Minute

var bg = context.Background()

// content is n deterministic bytes that differ per seed.
func content(seed, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + seed*13 + i/251)
	}
	return b
}

// failingReader gives n bytes of content and then errBoom.
func failingReader(n int) io.Reader {
	return io.MultiReader(bytes.NewReader(content(1, n)), errReader{})
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errBoom }

// put stores data under key and fails the test when it cannot.
func put(t *testing.T, store objectstore.Store, key string, data []byte, contentType string) objectstore.Info {
	t.Helper()
	info, err := store.Put(bg, key, bytes.NewReader(data), objectstore.PutOptions{ContentType: contentType})
	if err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
	return info
}

// read reads rc to the end and closes it.
func read(t *testing.T, rc io.ReadCloser) []byte {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("reading an object: %v", err)
	}
	return b
}

// get returns an object's bytes and Info and fails the test when it cannot.
func get(t *testing.T, store objectstore.Store, key string) ([]byte, objectstore.Info) {
	t.Helper()
	rc, info, err := store.Get(bg, key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	return read(t, rc), info
}

// listAll collects what List yields, errors included, and stops at the first error as the contract
// says a loop may.
func listAll(store objectstore.Store, prefix string) ([]objectstore.Info, error) {
	var infos []objectstore.Info
	for info, err := range store.List(bg, prefix) {
		if err != nil {
			return infos, err
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// listKeys is the keys List yields; any error fails the test.
func listKeys(t *testing.T, store objectstore.Store, prefix string) []string {
	t.Helper()
	infos, err := listAll(store, prefix)
	if err != nil {
		t.Fatalf("List(%q): %v", prefix, err)
	}
	keys := make([]string, len(infos))
	for i, info := range infos {
		keys[i] = info.Key
	}
	return keys
}

// wantFault checks err is code and its kind, and that its pairs are exactly pairs (written as the
// error text prints them, each with a leading space; "" for none). What follows ": " is the cause a
// driver may add, and is not looked at.
func wantFault(t *testing.T, err error, code fault.Code, pairs string) {
	t.Helper()
	if err == nil {
		t.Errorf("got nil, want %v", code)
		return
	}
	if !fault.Is(err, code) {
		t.Errorf("fault.Is(err, %d) = false for %v", code.Number(), err)
	}
	if !fault.Is(err, code.Kind()) {
		t.Errorf("fault.Is(err, kind %v) = false for %v", code.Kind(), err)
	}
	head, _, _ := strings.Cut(err.Error(), ": ")
	if want := code.String() + pairs; head != want {
		t.Errorf("error text %q, want it to start with %q", err.Error(), want)
	}
}

// wantNoLeak checks the marked text is in neither the error's text nor its JSON log line.
func wantNoLeak(t *testing.T, err error) {
	t.Helper()
	var line bytes.Buffer
	slog.New(slog.NewJSONHandler(&line, nil)).Error("refused", "err", err)
	if strings.Contains(err.Error(), secretMark) || strings.Contains(line.String(), secretMark) {
		t.Errorf("the refused text reached the error %q or the log line %q", err.Error(), line.String())
	}
}

// wantModified checks a Modified is set, UTC and within clockSlack of [before, after].
func wantModified(t *testing.T, what string, got, before, after time.Time) {
	t.Helper()
	switch {
	case got.IsZero():
		t.Errorf("%s Modified is zero", what)
	case got.Location() != time.UTC:
		t.Errorf("%s Modified = %v, want UTC", what, got)
	case got.Before(before.Add(-clockSlack)) || got.After(after.Add(clockSlack)):
		t.Errorf("%s Modified = %v, want within %v of [%v, %v]", what, got, clockSlack, before, after)
	}
}
