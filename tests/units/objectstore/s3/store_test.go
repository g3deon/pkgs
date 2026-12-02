package s3_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

const accessKeyID = "AKIA-ID"

var errBoom = errors.New("boom")

// configFor is a Config that reaches the fake.
func configFor(f *fakeS3) s3.Config {
	cfg := valid()
	cfg.Endpoint = f.URL
	cfg.PathStyle = true
	cfg.Bucket = fakeBucket
	cfg.AccessKeyID = accessKeyID
	return cfg
}

// openFake opens a store on the fake, closed when the test ends.
func openFake(t *testing.T, f *fakeS3, mutate ...func(*s3.Config)) *s3.Store {
	t.Helper()
	cfg := configFor(f)
	for _, m := range mutate {
		m(&cfg)
	}
	store, err := s3.Open(context.Background(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return store
}

func TestFakeS3_RoundTrip(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx := context.Background()
	const key = "a b/é%"

	put, err := store.Put(ctx, key, strings.NewReader("hello"), objectstore.PutOptions{ContentType: "text/plain; charset=utf-8"})
	if err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	if put.Key != key || put.Size != 5 || put.ContentType != "text/plain; charset=utf-8" || put.ETag == "" || strings.Contains(put.ETag, `"`) || !put.Modified.IsZero() {
		t.Errorf("Put() = %+v, want key, size 5, the content type, an ETag without quotes and no Modified", put)
	}
	if o := f.Stored(key); o == nil || string(o.data) != "hello" {
		t.Fatalf("the fake holds %+v under the decoded key, want hello", o)
	}

	stat, err := store.Stat(ctx, key)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if stat.Key != key || stat.Size != 5 || stat.ContentType != "text/plain; charset=utf-8" || stat.ETag != put.ETag || stat.Modified.IsZero() || stat.Modified.Location() != time.UTC {
		t.Errorf("Stat() = %+v, want every field set and Modified in UTC (Put gave ETag %q)", stat, put.ETag)
	}

	rc, got, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	data, err := io.ReadAll(rc)
	if cerr := rc.Close(); err != nil || cerr != nil {
		t.Fatalf("reading: %v, closing: %v", err, cerr)
	}
	if string(data) != "hello" || got != stat {
		t.Errorf("Get() = %q %+v, want hello %+v", data, got, stat)
	}

	wantKeys := []string{"k/1", "k/2", "k/3", "k/4", "k/5"}
	for _, k := range wantKeys {
		if _, err := store.Put(ctx, k, strings.NewReader(k), objectstore.PutOptions{}); err != nil {
			t.Fatalf("Put(%q) error = %v", k, err)
		}
	}
	listRequests := func() int {
		return f.Count(http.MethodGet, func(r request) bool { return r.Query.Get("list-type") == "2" })
	}
	before := listRequests()
	var listed []string
	for info, err := range store.List(ctx, "k/") {
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if info.Size != 3 || info.Modified.IsZero() || info.ContentType != "" || info.ETag != "" {
			t.Errorf("List() item = %+v, want Key, Size and Modified only", info)
		}
		listed = append(listed, info.Key)
	}
	if strings.Join(listed, ",") != strings.Join(wantKeys, ",") {
		t.Errorf("List() = %v, want %v", listed, wantKeys)
	}
	if got := listRequests() - before; got != 3 {
		t.Errorf("List() made %d requests for 5 keys at 2 a page, want 3", got)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Errorf("Delete() of a missing key error = %v, want nil", err)
	}
	if _, err := store.Stat(ctx, key); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat() after Delete error = %v, want ErrNotFound", err)
	}
}

// A Get is one GET: its answer holds the Info and the bytes of the same version, so a Put that
// replaces the key meanwhile cannot fail the read (minio-go's own Object would HEAD first and then
// pin the GET to that ETag).
func TestStore_GetIsOneRequest(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	if _, err := store.Put(context.Background(), "k", strings.NewReader("data"), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	before := len(f.Requests())

	rc, info, err := store.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()

	if err != nil || string(data) != "data" || info.Size != 4 {
		t.Fatalf("Get() = %q %+v, read error %v", data, info, err)
	}
	reqs := f.Requests()[before:]
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet {
		t.Errorf("Get() made %d requests (%v), want one GET", len(reqs), reqs)
	}
}

// Another writer may put keys in the bucket that ValidateKey refuses (the S3 console's "Create
// folder" writes "dir/"). Like local skips names that are not a key's escape, List yields only keys
// every other method accepts, so a loop that deletes what it lists cannot fail on a foreign object.
func TestStore_ListSkipsKeysItsRulesRefuse(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx := context.Background()
	for _, k := range []string{"a/1", "a//2", "b/", "c", "d", `x\y`, "z", "/lead", "dir/"} {
		f.store(k, "text/plain", []byte(k))
	}
	want := []string{"a/1", "c", "d", "z"}
	listRequests := func() int {
		return f.Count(http.MethodGet, func(r request) bool { return r.Query.Get("list-type") == "2" })
	}
	before := listRequests()

	var got []string
	for info, err := range store.List(ctx, "") {
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		if err := objectstore.ValidateKey(info.Key); err != nil {
			t.Errorf("List() yielded %q, which ValidateKey refuses: %v", info.Key, err)
		}
		got = append(got, info.Key)
	}

	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("List() = %q, want %q", got, want)
	}
	// Nine objects at two a page: the skipped keys still count for the paging.
	if n := listRequests() - before; n != 5 {
		t.Errorf("List() made %d requests for 9 keys at 2 a page, want 5", n)
	}
	for _, k := range got {
		if err := store.Delete(ctx, k); err != nil {
			t.Errorf("Delete(%q) of a listed key error = %v", k, err)
		}
	}
}

// minio-go's ListObjects pages in a goroutine that blocks on a send when the loop stops reading;
// List must not leave one behind each time a caller breaks out early.
func TestStore_ListBreakLeavesNoGoroutine(t *testing.T) {
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx := context.Background()
	for _, k := range []string{"k/1", "k/2", "k/3", "k/4", "k/5", "k/6", "k/7", "k/8", "k/9"} {
		if _, err := store.Put(ctx, k, strings.NewReader(k), objectstore.PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	listFirstThree := func() {
		n := 0
		for _, err := range store.List(ctx, "k/") {
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if n++; n == 3 {
				break
			}
		}
	}
	listFirstThree() // the first call starts the HTTP transport's own goroutines
	start := runtime.NumGoroutine()

	for range 50 {
		listFirstThree()
	}

	// Allow the connections' goroutines a moment to settle; a leaked one never does.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > start+5 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > start+5 {
		t.Errorf("goroutines = %d after 50 early breaks of List, started at %d: List leaks one per break", got, start)
	}
}

// The library ends a listing silently when it finds the context done between two pages; List must
// say so instead of ending as if the listing were complete.
func TestStore_ListEndedAtAPageBoundary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		// end runs after the second item, the end of the first page, with the cancel of the context.
		end       func(cancel context.CancelFunc)
		giveCtx   func() (context.Context, context.CancelFunc)
		wantFault fault.Code
	}{
		{
			name:      "canceled",
			giveCtx:   func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) },
			end:       func(cancel context.CancelFunc) { cancel() },
			wantFault: objectstore.ErrCanceled,
		},
		{
			name: "deadline",
			giveCtx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 200*time.Millisecond)
			},
			end:       func(context.CancelFunc) { time.Sleep(300 * time.Millisecond) },
			wantFault: objectstore.ErrTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeS3(t)
			store := openFake(t, f)
			for _, k := range []string{"k/1", "k/2", "k/3", "k/4", "k/5"} {
				if _, err := store.Put(context.Background(), k, strings.NewReader(k), objectstore.PutOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := tt.giveCtx()
			defer cancel()

			var keys []string
			var errs []error
			for info, err := range store.List(ctx, "k/") {
				if err != nil {
					errs = append(errs, err)
					continue
				}
				keys = append(keys, info.Key)
				if len(keys) == 2 {
					tt.end(cancel)
				}
			}

			if len(errs) != 1 || !fault.Is(errs[0], tt.wantFault) {
				t.Fatalf("List() ended with errors %v after %v, want exactly one %v", errs, keys, tt.wantFault)
			}
			if len(keys) != 2 {
				t.Errorf("List() gave %v, want the first page only", keys)
			}
		})
	}
}

func TestFakeS3_SecretNeverSent(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx := context.Background()

	if _, err := store.Put(ctx, "k", strings.NewReader("data"), objectstore.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	rc, _, err := store.Get(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, rc)
	_ = rc.Close()
	for range store.List(ctx, "") {
	}
	if err := store.Delete(ctx, "k"); err != nil {
		t.Fatal(err)
	}

	reqs := f.Requests()
	if len(reqs) < 5 {
		t.Fatalf("the fake saw %d requests, want a whole round trip", len(reqs))
	}
	for _, r := range reqs {
		seen := r.Method + " " + r.Path + " " + r.Query.Encode() + " " + string(r.Body)
		for name, values := range r.Header {
			seen += " " + name + "=" + strings.Join(values, ",")
		}
		if strings.Contains(seen, secretMark) {
			t.Errorf("%s %s sent the secret", r.Method, r.Path)
		}
	}
}

func TestStore_SmallBodiesAreOneRequest(t *testing.T) {
	t.Parallel()
	const part = 5 << 20
	tests := []struct {
		name     string
		giveSize int
	}{
		{"empty", 0},
		{"one byte", 1},
		{"one KiB", 1 << 10},
		{"just under a part", part - 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeS3(t)
			store := openFake(t, f, func(c *s3.Config) { c.PartSizeMiB = 5 })
			want := bytes.Repeat([]byte{'x'}, tt.giveSize)

			info, err := store.Put(context.Background(), "k", onlyReader(bytes.NewReader(want)), objectstore.PutOptions{})

			if err != nil {
				t.Fatalf("Put() error = %v", err)
			}
			if info.Size != int64(tt.giveSize) {
				t.Errorf("Put() Size = %d, want %d", info.Size, tt.giveSize)
			}
			if puts, posts := f.Count(http.MethodPut, nil), f.Count(http.MethodPost, nil); puts != 1 || posts != 0 {
				t.Errorf("Put() made %d PUT and %d POST requests, want one PUT", puts, posts)
			}
			if o := f.Stored("k"); o == nil || !bytes.Equal(o.data, want) {
				t.Errorf("the fake holds the wrong bytes")
			}
		})
	}
}

func TestStore_LargeBodyIsMultipart(t *testing.T) {
	t.Parallel()
	const part = 5 << 20
	tests := []struct {
		name      string
		giveSize  int
		wantParts int
	}{
		// A body of exactly one part cannot be told from a longer one until the buffer is full.
		{"exactly one part", part, 1},
		{"one part and a byte", part + 1, 2},
		{"two and a half parts", 2*part + part/2, 3},
	}
	for _, tt := range tests {
		for _, concurrency := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/concurrency %d", tt.name, concurrency), func(t *testing.T) {
				t.Parallel()
				f := newFakeS3(t)
				store := openFake(t, f, func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, concurrency })
				want := make([]byte, tt.giveSize)
				for i := range want {
					want[i] = byte(i * 31 / 7)
				}

				info, err := store.Put(context.Background(), "big", onlyReader(bytes.NewReader(want)), objectstore.PutOptions{ContentType: "application/x-big"})

				if err != nil {
					t.Fatalf("Put() error = %v", err)
				}
				if info.Size != int64(tt.giveSize) || info.ETag == "" || strings.Contains(info.ETag, `"`) {
					t.Errorf("Put() = %+v, want Size %d and an ETag without quotes", info, tt.giveSize)
				}
				o := f.Stored("big")
				if o == nil || !bytes.Equal(o.data, want) || o.contentType != "application/x-big" {
					t.Fatalf("the fake holds the wrong object")
				}
				parts := f.Count(http.MethodPut, func(r request) bool { return r.Query.Has("partNumber") })
				if parts != tt.wantParts {
					t.Errorf("Put() sent %d parts, want %d", parts, tt.wantParts)
				}
				if starts := f.Count(http.MethodPost, func(r request) bool { return r.Query.Has("uploads") }); starts != 1 {
					t.Errorf("Put() started %d uploads, want 1", starts)
				}
				if f.OpenUploads() != 0 {
					t.Errorf("an upload was left open")
				}
			})
		}
	}
}

func TestStore_FailedPut(t *testing.T) {
	t.Parallel()
	const part = 5 << 20
	tests := []struct {
		name       string
		giveBody   func(cancel context.CancelFunc) io.Reader
		wantFault  fault.Code
		wantBoom   bool
		wantAbort  int
		wantUpload bool // the multipart upload was started
	}{
		{
			name:      "body fails while buffering",
			giveBody:  func(context.CancelFunc) io.Reader { return failAfter(1<<10, errBoom, nil) },
			wantFault: objectstore.ErrBodyRead, wantBoom: true,
		},
		{
			name:      "body fails after the first part",
			giveBody:  func(context.CancelFunc) io.Reader { return failAfter(part+part/2, errBoom, nil) },
			wantFault: objectstore.ErrBodyRead, wantBoom: true, wantAbort: 1, wantUpload: true,
		},
		{
			name:      "context ends while buffering and the body fails with it",
			giveBody:  func(cancel context.CancelFunc) io.Reader { return failAfter(1<<10, context.Canceled, cancel) },
			wantFault: objectstore.ErrCanceled,
		},
		{
			name:      "context ends after the first part and the body fails with it",
			giveBody:  func(cancel context.CancelFunc) io.Reader { return failAfter(part+part/2, context.Canceled, cancel) },
			wantFault: objectstore.ErrCanceled, wantAbort: 1, wantUpload: true,
		},
	}
	for _, tt := range tests {
		for _, concurrency := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/concurrency %d", tt.name, concurrency), func(t *testing.T) {
				t.Parallel()
				f := newFakeS3(t)
				store := openFake(t, f, func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, concurrency })
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()

				info, err := store.Put(ctx, "k", tt.giveBody(cancel), objectstore.PutOptions{})

				if !fault.Is(err, tt.wantFault) {
					t.Fatalf("Put() error = %v, want %v", err, tt.wantFault)
				}
				if info != (objectstore.Info{}) {
					t.Errorf("Put() Info = %+v, want the zero Info", info)
				}
				if tt.wantFault == objectstore.ErrBodyRead && !strings.Contains(err.Error(), "key=k") {
					t.Errorf("Put() error = %q, want the pair key=k", err)
				}
				if got := errors.Is(err, errBoom); got != tt.wantBoom {
					t.Errorf("errors.Is(err, boom) = %v, want %v", got, tt.wantBoom)
				}
				if f.Stored("k") != nil {
					t.Errorf("a failed Put stored an object")
				}
				if got := f.Aborted(); got != tt.wantAbort {
					t.Errorf("aborted uploads = %d, want %d", got, tt.wantAbort)
				}
				if f.OpenUploads() != 0 {
					t.Errorf("an upload was left open")
				}
				if started := f.Count(http.MethodPost, func(r request) bool { return r.Query.Has("uploads") }) > 0; started != tt.wantUpload {
					t.Errorf("multipart started = %v, want %v", started, tt.wantUpload)
				}
			})
		}
	}
}

// onlyReader hides every method of r but Read, so the driver cannot see its size or seek it.
func onlyReader(r io.Reader) io.Reader { return struct{ io.Reader }{r} }

// failAfter gives n bytes and then err; onFail, when set, runs just before err is returned.
func failAfter(n int, err error, onFail func()) io.Reader {
	return &failingBody{left: n, err: err, onFail: onFail}
}

type failingBody struct {
	left   int
	err    error
	onFail func()
}

func (b *failingBody) Read(p []byte) (int, error) {
	if b.left == 0 {
		if b.onFail != nil {
			b.onFail()
		}
		return 0, b.err
	}
	n := min(len(p), b.left)
	clear(p[:n])
	b.left -= n
	return n, nil
}

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newJSONLogger(w io.Writer) *slog.Logger { return slog.New(slog.NewJSONHandler(w, nil)) }

// MinIO refuses a list prefix whose last segment is "." or "..", which ValidatePrefix allows ("a/."
// lists "a/.hidden"). The driver lists from the prefix cut at its last "/" and keeps the keys that have
// the whole prefix, in order, so the store's refusal never shows.
func TestStore_ListPrefixEndingInDot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		givePrefix string
		wantKeys   []string
		wantSent   string // the prefix the server was asked for
	}{
		{name: "dot", givePrefix: "a/.", wantKeys: []string{"a/..x", "a/.hidden", "a/.z"}, wantSent: "a/"},
		{name: "dot dot", givePrefix: "a/..", wantKeys: []string{"a/..x"}, wantSent: "a/"},
		{name: "deeper", givePrefix: "a/d/.", wantKeys: []string{"a/d/.k"}, wantSent: "a/d/"},
		{name: "root dot", givePrefix: ".", wantKeys: []string{"..y", ".env"}, wantSent: ""},
		{name: "root dot dot", givePrefix: "..", wantKeys: []string{"..y"}, wantSent: ""},
		{name: "nothing matches", givePrefix: "q/.", wantKeys: nil, wantSent: "q/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeS3(t)
			f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
				p := r.URL.Query().Get("prefix")
				if r.Method != http.MethodGet || r.URL.Query().Get("list-type") != "2" || p == "" {
					return false
				}
				if last := p[strings.LastIndexByte(p, '/')+1:]; last == "." || last == ".." {
					writeError(w, http.StatusBadRequest, "XMinioInvalidObjectName", "Object name contains unsupported characters.")
					return true
				}
				return false
			}
			store := openFake(t, f)
			for _, k := range []string{"..y", ".env", "a/-x", "a/..x", "a/.hidden", "a/.z", "a/0", "a/d/.k", "a/d/x", "b", "q/a"} {
				f.store(k, "text/plain", []byte(k))
			}

			var got []string
			for info, err := range store.List(context.Background(), tt.givePrefix) {
				if err != nil {
					t.Fatalf("List(%q) error = %v", tt.givePrefix, err)
				}
				got = append(got, info.Key)
			}

			if strings.Join(got, ",") != strings.Join(tt.wantKeys, ",") {
				t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.wantKeys)
			}
			sent := ""
			for _, r := range f.Requests() {
				if r.Query.Get("list-type") == "2" {
					sent = r.Query.Get("prefix")
				}
			}
			if sent != tt.wantSent {
				t.Errorf("List(%q) asked the server for prefix %q, want %q", tt.givePrefix, sent, tt.wantSent)
			}
		})
	}
}

// S3 keeps seconds and a listing carries milliseconds (the fake's does, as MinIO's), so List cuts its
// Modified to the second, the same as Stat and Get give: comparing a listing with a Stat must not show
// a change that did not happen.
func TestStore_ListModifiedIsUTCToTheSecond(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx := context.Background()
	if _, err := store.Put(ctx, "m/1", strings.NewReader("x"), objectstore.PutOptions{}); err != nil {
		t.Fatalf("Put() error = %v", err)
	}
	stat, err := store.Stat(ctx, "m/1")
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	n := 0
	for info, err := range store.List(ctx, "m/") {
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		n++
		if info.Modified.Location() != time.UTC || info.Modified.Nanosecond() != 0 {
			t.Errorf("List() Modified = %v, want UTC to the second", info.Modified)
		}
		if !info.Modified.Equal(stat.Modified) {
			t.Errorf("List() Modified = %v, Stat() gave %v, want the same", info.Modified, stat.Modified)
		}
	}
	if n != 1 {
		t.Errorf("List() yielded %d objects, want 1", n)
	}
}

// A HEAD answer has no body, so a Stat's 404 wraps the fixed text, not the message minio-go makes up
// for a bodiless 404 ("The specified key does not exist.").
func TestStore_StatNotFoundCauseIsFixed(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)

	_, err := store.Stat(context.Background(), "absent/key")

	if !fault.Is(err, objectstore.ErrNotFound) {
		t.Fatalf("Stat() error = %v, want ErrNotFound", err)
	}
	if text := err.Error(); strings.Contains(text, "The specified key does not exist") || !strings.Contains(text, "the answer to a HEAD request has a status and no body") {
		t.Errorf("Stat() error = %q, want the fixed HEAD cause and no library message", text)
	}
}
