package objectstoretest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

func (s *suite) stress(t *testing.T) {
	s.run(t, "ValidationBeforeContext", validationBeforeContext)
	s.run(t, "ContextBefore", contextBefore)
	s.run(t, "ContextDuringPut", contextDuringPut)
	s.run(t, "ContextWinsOverBodyError", contextWinsOverBodyError)
	s.run(t, "ContextDuringRead", contextDuringRead)
	s.run(t, "FailedPutKeepsOldObject", failedPutKeepsOldObject)
	s.run(t, "ReadersSeeWholeVersions", readersSeeWholeVersions)
	s.run(t, "DistinctKeys", distinctKeys)
}

// wantContextFault checks err is code (ErrCanceled or ErrTimeout), wraps the context's own error and
// has the pairs the contract names.
func wantContextFault(t *testing.T, err error, code fault.Code, ctxErr error, pairs string) {
	t.Helper()
	wantFault(t, err, code, pairs)
	if err != nil && !errors.Is(err, ctxErr) {
		t.Errorf("errors.Is(err, %v) = false for %v", ctxErr, err)
	}
}

// endedContexts are the two ways a context is over before a call starts, and the fault each one is.
var endedContexts = []struct {
	name     string
	giveCtx  func() (context.Context, context.CancelFunc)
	wantCode fault.Code
	wantErr  error
}{
	{"canceled", func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(bg)
		cancel()
		return ctx, cancel
	}, objectstore.ErrCanceled, context.Canceled},
	{"deadline passed", func() (context.Context, context.CancelFunc) {
		return context.WithDeadline(bg, time.Now().Add(-time.Second))
	}, objectstore.ErrTimeout, context.DeadlineExceeded},
}

// validationBeforeContext checks the order of checks the design fixes for every driver: arguments
// (the key or the prefix, then the content type), then the context. A library that looks at the
// context first would answer these with ErrCanceled or ErrTimeout.
func validationBeforeContext(t *testing.T, store objectstore.Store) {
	const (
		badKey    = "/a"
		goodKey   = "ctx/valid/order"
		keyPairs  = " argument=key reason=" + reasonLeadingSlash
		typePairs = " reason=Not a media type"
	)
	for _, tt := range endedContexts {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.giveCtx()
			defer cancel()

			_, err := store.Put(ctx, badKey, strings.NewReader("x"), objectstore.PutOptions{})
			wantFault(t, err, objectstore.ErrInvalidKey, keyPairs)

			// Both are wrong: the key is looked at first.
			_, err = store.Put(ctx, badKey, strings.NewReader("x"), objectstore.PutOptions{ContentType: "text"})
			wantFault(t, err, objectstore.ErrInvalidKey, keyPairs)

			_, err = store.Put(ctx, goodKey, strings.NewReader("x"), objectstore.PutOptions{ContentType: "text"})
			wantFault(t, err, objectstore.ErrInvalidContentType, typePairs)

			rc, _, err := store.Get(ctx, badKey)
			if rc != nil {
				rc.Close()
			}
			wantFault(t, err, objectstore.ErrInvalidKey, keyPairs)

			_, err = store.Stat(ctx, badKey)
			wantFault(t, err, objectstore.ErrInvalidKey, keyPairs)

			err = store.Delete(ctx, badKey)
			wantFault(t, err, objectstore.ErrInvalidKey, keyPairs)

			yields := 0
			for _, err := range store.List(ctx, badKey) {
				yields++
				wantFault(t, err, objectstore.ErrInvalidKey, " argument=prefix reason="+reasonLeadingSlash)
			}
			if yields != 1 {
				t.Errorf("List yielded %d times, want one error and nothing more", yields)
			}
		})
	}
}

func contextBefore(t *testing.T, store objectstore.Store) {
	for _, tt := range endedContexts {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.giveCtx()
			defer cancel()
			key := "ctx/before/" + strings.ReplaceAll(tt.name, " ", "-")
			kept := key + "-kept"
			put(t, store, kept, []byte("kept"), "")

			_, err := store.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{})
			wantContextFault(t, err, tt.wantCode, tt.wantErr, " op=Put key="+key)

			rc, info, err := store.Get(ctx, kept)
			if rc != nil {
				rc.Close()
				t.Error("Get returned a reader after the context ended, want nil")
			}
			if info != (objectstore.Info{}) {
				t.Errorf("Get returned %+v after the context ended, want the zero Info", info)
			}
			wantContextFault(t, err, tt.wantCode, tt.wantErr, " op=Get key="+kept)

			_, err = store.Stat(ctx, kept)
			wantContextFault(t, err, tt.wantCode, tt.wantErr, " op=Stat key="+kept)

			err = store.Delete(ctx, kept)
			wantContextFault(t, err, tt.wantCode, tt.wantErr, " op=Delete key="+kept)

			yields := 0
			for _, err := range store.List(ctx, "ctx/") {
				yields++
				wantContextFault(t, err, tt.wantCode, tt.wantErr, " op=List prefix=ctx/")
			}
			if yields != 1 {
				t.Errorf("List yielded %d times, want one error and nothing more", yields)
			}

			// The calls that ended early changed nothing.
			if _, err := store.Stat(bg, key); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("Stat of the key the dead Put named = %v, want ErrNotFound", err)
			}
			if got, _ := get(t, store, kept); string(got) != "kept" {
				t.Errorf("the object the dead Delete named reads %q, want %q", got, "kept")
			}
		})
	}
}

func contextDuringPut(t *testing.T, store objectstore.Store) {
	const key = "ctx/during-put"
	v1 := content(1, 1024)
	put(t, store, key, v1, "text/plain")

	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	// Cancels after 1 MiB and keeps producing, so only a store that watches the context stops.
	body := &scriptedBody{size: 4 << 20, after: 1 << 20, then: func() error { cancel(); return nil }}
	_, err := store.Put(ctx, key, body, objectstore.PutOptions{})
	wantContextFault(t, err, objectstore.ErrCanceled, context.Canceled, " op=Put key="+key)

	if got, info := get(t, store, key); !bytes.Equal(got, v1) || info.ContentType != "text/plain" {
		t.Errorf("after the canceled Put the key holds %d bytes of type %q, want the %d bytes of v1 and text/plain",
			len(got), info.ContentType, len(v1))
	}
}

func contextWinsOverBodyError(t *testing.T, store objectstore.Store) {
	t.Run("canceled", func(t *testing.T) {
		const key = "ctx/wins/canceled"
		v1 := content(1, 1024)
		put(t, store, key, v1, "")

		ctx, cancel := context.WithCancel(bg)
		defer cancel()
		// A body bound to the request's context: when the context ends, so does the body, with its error.
		body := &scriptedBody{size: 1 << 20, after: 1024, then: func() error { cancel(); return ctx.Err() }}
		_, err := store.Put(ctx, key, body, objectstore.PutOptions{})

		if fault.Is(err, objectstore.ErrBodyRead) {
			t.Errorf("got ErrBodyRead for a body that failed because the context ended: %v", err)
		}
		wantContextFault(t, err, objectstore.ErrCanceled, context.Canceled, " op=Put key="+key)
		if got, _ := get(t, store, key); !bytes.Equal(got, v1) {
			t.Errorf("after the canceled Put the key holds %d bytes, want the %d bytes of v1", len(got), len(v1))
		}
	})

	t.Run("timeout", func(t *testing.T) {
		const key = "ctx/wins/timeout"
		ctx, cancel := context.WithTimeout(bg, 50*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err := store.Put(ctx, key, &endlessBody{start: start}, objectstore.PutOptions{})
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("Put took %v to notice a 50 ms deadline, want under 2 s", took)
		}
		if fault.Is(err, objectstore.ErrBodyRead) {
			t.Errorf("got ErrBodyRead for a body that never ended under a deadline: %v", err)
		}
		wantContextFault(t, err, objectstore.ErrTimeout, context.DeadlineExceeded, " op=Put key="+key)
		if _, err := store.Stat(bg, key); !fault.Is(err, objectstore.ErrNotFound) {
			t.Errorf("Stat after the timed out Put = %v, want ErrNotFound", err)
		}
	})
}

func contextDuringRead(t *testing.T, store objectstore.Store) {
	const key = "ctx/during-read"
	// 1 MiB is more than a driver can have delivered before the first byte is read.
	put(t, store, key, content(2, 1<<20), "")

	ctx, cancel := context.WithCancel(bg)
	defer cancel()
	rc, _, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()
	if _, err := io.ReadFull(rc, make([]byte, 1)); err != nil {
		t.Fatalf("reading the first byte: %v", err)
	}
	cancel()

	_, err = io.ReadAll(rc)
	if err == nil {
		t.Fatal("reading to the end after the cancel succeeded, want ErrCanceled")
	}
	wantContextFault(t, err, objectstore.ErrCanceled, context.Canceled, " op=Read key="+key)
}

func failedPutKeepsOldObject(t *testing.T, store objectstore.Store) {
	const key = "failed/put"
	v1 := content(3, 100<<10)
	first := put(t, store, key, v1, "text/plain")

	_, err := store.Put(bg, key, failingReader(64<<10), objectstore.PutOptions{ContentType: "application/json"})
	wantFault(t, err, objectstore.ErrBodyRead, " key="+key)
	if !errors.Is(err, errBoom) {
		t.Errorf("errors.Is(err, the body's error) = false for %v", err)
	}

	got, info := get(t, store, key)
	if !bytes.Equal(got, v1) || info.ContentType != "text/plain" || info.ETag != first.ETag {
		t.Errorf("after the failed Put the key holds %d bytes of type %q, ETag %q; want the v1 bytes (%d), text/plain, ETag %q",
			len(got), info.ContentType, info.ETag, len(v1), first.ETag)
	}
}

func readersSeeWholeVersions(t *testing.T, store objectstore.Store) {
	const (
		key     = "versions/one"
		writers = 8
		puts    = 10
		readers = 4
		size    = 64 << 10
	)
	// Version 0 is the initial one; writer w's i-th Put is version 1 + w*puts + i.
	known := map[[sha256.Size]byte]bool{}
	for v := 0; v <= writers*puts; v++ {
		known[sha256.Sum256(content(v, size))] = true
	}
	put(t, store, key, content(0, size), "")

	var writing, reading sync.WaitGroup
	done := make(chan struct{})
	for w := range writers {
		writing.Go(func() {
			for i := range puts {
				version := 1 + w*puts + i
				if _, err := store.Put(bg, key, bytes.NewReader(content(version, size)), objectstore.PutOptions{}); err != nil {
					t.Errorf("writer %d, Put %d: %v", w, i, err)
					return
				}
			}
		})
	}
	for r := range readers {
		reading.Go(func() {
			// At least one read, then until the writers are done.
			for {
				rc, _, err := store.Get(bg, key)
				if err != nil {
					t.Errorf("reader %d, Get: %v", r, err)
					return
				}
				data, err := io.ReadAll(rc)
				rc.Close()
				if err != nil {
					t.Errorf("reader %d, reading: %v", r, err)
					return
				}
				if len(data) != size || !known[sha256.Sum256(data)] {
					t.Errorf("reader %d read %d bytes that are not one version written whole", r, len(data))
					return
				}
				select {
				case <-done:
					return
				default:
				}
			}
		})
	}
	writing.Wait()
	close(done)
	reading.Wait()
}

func distinctKeys(t *testing.T, store objectstore.Store) {
	const (
		workers    = 16
		rounds     = 20
		prefix     = "shared/"
		stable     = 4 // untouched keys on each side of prefix
		stableSize = 64
	)
	// Keys no goroutine touches, on both sides of the directory the workers' keys come and go in
	// ("r/" sorts before "shared/", "t/" after): a walk that skips or repeats a sibling while
	// "shared" appears and vanishes between them is caught by these.
	var wantStable []string
	for _, dir := range []string{"r/", "t/"} {
		for i := range stable {
			key := fmt.Sprintf("%s%d", dir, i)
			put(t, store, key, content(100+i, stableSize), "")
			wantStable = append(wantStable, key)
		}
	}

	var working, listing sync.WaitGroup
	done := make(chan struct{})

	// Lists everything while the keys appear and vanish. On every pass the keys come strictly
	// increasing (so none twice), every untouched key comes exactly once with its size, and nothing
	// comes but the workers' keys.
	listing.Go(func() {
		for pass := 1; ; pass++ {
			var last string
			var seenStable []string
			for info, err := range store.List(bg, "") {
				if err != nil {
					t.Errorf("List(\"\"), pass %d: %v", pass, err)
					return
				}
				if last != "" && info.Key <= last {
					t.Errorf("List(\"\"), pass %d yielded %q after %q: a key twice or out of order", pass, info.Key, last)
					return
				}
				last = info.Key
				switch {
				case slices.Contains(wantStable, info.Key):
					seenStable = append(seenStable, info.Key)
					if info.Size != stableSize {
						t.Errorf("List(\"\"), pass %d: %q has Size %d, want %d", pass, info.Key, info.Size, stableSize)
					}
				case !isWorkerKey(info.Key, prefix, workers):
					t.Errorf("List(\"\"), pass %d yielded %q, a key nobody stored", pass, info.Key)
					return
				}
			}
			if !slices.Equal(seenStable, wantStable) {
				t.Errorf("List(\"\"), pass %d yielded the untouched keys %q, want %q", pass, seenStable, wantStable)
				return
			}
			select {
			case <-done:
				return
			default:
			}
		}
	})
	for n := range workers {
		working.Go(func() {
			key := fmt.Sprintf("%s%d", prefix, n)
			for i := range rounds {
				data := content(n*rounds+i, 512)
				if _, err := store.Put(bg, key, bytes.NewReader(data), objectstore.PutOptions{}); err != nil {
					t.Errorf("worker %d, round %d, Put: %v", n, i, err)
					return
				}
				rc, _, err := store.Get(bg, key)
				if err != nil {
					t.Errorf("worker %d, round %d, Get: %v", n, i, err)
					return
				}
				got, err := io.ReadAll(rc)
				rc.Close()
				if err != nil || !bytes.Equal(got, data) {
					t.Errorf("worker %d, round %d: read %d bytes (error %v), want the %d it stored", n, i, len(got), err, len(data))
					return
				}
				if err := store.Delete(bg, key); err != nil {
					t.Errorf("worker %d, round %d, Delete: %v", n, i, err)
					return
				}
			}
		})
	}
	working.Wait()
	close(done)
	listing.Wait()

	if keys := listKeys(t, store, ""); !slices.Equal(keys, wantStable) {
		t.Errorf("the store holds %q after every worker deleted its key, want only the untouched %q", keys, wantStable)
	}
}

// isWorkerKey says whether key is prefix followed by a worker's number, 0 up to workers-1.
func isWorkerKey(key, prefix string, workers int) bool {
	rest, ok := strings.CutPrefix(key, prefix)
	n, err := strconv.Atoi(rest)
	return ok && err == nil && n >= 0 && n < workers && strconv.Itoa(n) == rest
}

// scriptedBody gives size bytes and then io.EOF. When it has given after bytes it runs then, once;
// an error from then is what that Read returns.
type scriptedBody struct {
	size, after int64
	then        func() error
	given       int64
	fired       bool
}

func (b *scriptedBody) Read(p []byte) (int, error) {
	if !b.fired && b.then != nil && b.given >= b.after {
		b.fired = true
		if err := b.then(); err != nil {
			return 0, err
		}
	}
	if b.given >= b.size {
		return 0, io.EOF
	}
	n := min(int64(len(p)), b.size-b.given)
	if !b.fired && b.then != nil {
		n = min(n, b.after-b.given) // stop at the point where then runs
	}
	for i := range p[:n] {
		p[i] = 'x'
	}
	b.given += n
	return int(n), nil
}

// endlessLimit is how long an endlessBody lasts: a store that ignores the context sees errBoom then,
// and the test reports it, instead of hanging.
const endlessLimit = 5 * time.Second

// endlessBody never ends by itself and is not bound to any context: 4 KiB a millisecond.
type endlessBody struct{ start time.Time }

func (b *endlessBody) Read(p []byte) (int, error) {
	if time.Since(b.start) > endlessLimit {
		return 0, errBoom
	}
	time.Sleep(time.Millisecond)
	n := min(len(p), 4<<10)
	for i := range p[:n] {
		p[i] = 'x'
	}
	return n, nil
}
