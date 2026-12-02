package objectstore_test

import (
	"context"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/memory"
)

var lowerHex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

// mustPut stores content under key and fails the test when it cannot.
func mustPut(t *testing.T, s objectstore.Store, key, content string) objectstore.Info {
	t.Helper()
	info, err := s.Put(context.Background(), key, strings.NewReader(content), objectstore.PutOptions{})
	if err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
	return info
}

// readAll reads rc to the end and closes it.
func readAll(t *testing.T, rc io.ReadCloser) string {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	return string(b)
}

// listKeys collects the keys List yields and fails the test on an error.
func listKeys(t *testing.T, s objectstore.Store, prefix string) []string {
	t.Helper()
	var keys []string
	for info, err := range s.List(context.Background(), prefix) {
		if err != nil {
			t.Fatalf("List(%q): %v", prefix, err)
		}
		keys = append(keys, info.Key)
	}
	return keys
}

func TestMemory_PutGetStat(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()

	putInfo, err := s.Put(ctx, "docs/a.txt", strings.NewReader("hello"), objectstore.PutOptions{ContentType: "text/plain"})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if putInfo.Key != "docs/a.txt" || putInfo.Size != 5 || putInfo.ContentType != "text/plain" {
		t.Errorf("Put info = %+v, want key docs/a.txt, size 5, type text/plain", putInfo)
	}
	if !lowerHex32.MatchString(putInfo.ETag) {
		t.Errorf("Put ETag = %q, want 32 lowercase hex digits", putInfo.ETag)
	}
	if !putInfo.Modified.IsZero() {
		t.Errorf("Put Modified = %v, want zero", putInfo.Modified)
	}

	before := time.Now()
	if _, err := s.Put(ctx, "docs/a.txt", strings.NewReader("hello"), objectstore.PutOptions{ContentType: "text/plain"}); err != nil {
		t.Fatalf("second Put: %v", err)
	}
	after := time.Now()

	rc, getInfo, err := s.Get(ctx, "docs/a.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "hello" {
		t.Errorf("Get content = %q, want hello", got)
	}
	if getInfo.Key != "docs/a.txt" || getInfo.Size != 5 || getInfo.ContentType != "text/plain" || !lowerHex32.MatchString(getInfo.ETag) {
		t.Errorf("Get info = %+v", getInfo)
	}
	if getInfo.Modified.Location() != time.UTC {
		t.Errorf("Modified location = %v, want UTC", getInfo.Modified.Location())
	}
	if getInfo.Modified.Before(before) || getInfo.Modified.After(after) {
		t.Errorf("Modified = %v, want within [%v, %v]", getInfo.Modified, before, after)
	}

	statInfo, err := s.Stat(ctx, "docs/a.txt")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if statInfo != getInfo {
		t.Errorf("Stat = %+v, want Get's %+v", statInfo, getInfo)
	}
}

func TestMemory_DefaultContentType(t *testing.T) {
	t.Parallel()
	s := memory.New()
	info := mustPut(t, s, "a", "x")
	if info.ContentType != objectstore.DefaultContentType {
		t.Errorf("ContentType = %q, want %q", info.ContentType, objectstore.DefaultContentType)
	}
}

func TestMemory_Missing(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()

	rc, info, err := s.Get(ctx, "nope")
	if !fault.Is(err, objectstore.ErrNotFound) {
		t.Fatalf("Get err = %v, want ErrNotFound", err)
	}
	if rc != nil || info != (objectstore.Info{}) {
		t.Errorf("Get returned %v and %+v with an error, want nil and the zero Info", rc, info)
	}
	if _, err := s.Stat(ctx, "nope"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat err = %v, want ErrNotFound", err)
	}
	if err := s.Delete(ctx, "nope"); err != nil {
		t.Errorf("Delete of a missing key = %v, want nil", err)
	}
}

func TestMemory_ReaderKeepsItsVersion(t *testing.T) {
	t.Parallel()
	s := memory.New()
	mustPut(t, s, "k", "version one")

	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	mustPut(t, s, "k", "version two, longer")

	if got := readAll(t, rc); got != "version one" {
		t.Errorf("first reader = %q, want version one", got)
	}
}

func TestMemory_ReplaceChangesETag(t *testing.T) {
	t.Parallel()
	s := memory.New()
	first := mustPut(t, s, "k", "one")
	second := mustPut(t, s, "k", "two")
	if first.ETag == second.ETag {
		t.Errorf("ETag stayed %q after the content changed", first.ETag)
	}
}

func TestMemory_KeyConflict(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		giveStored   string
		giveNew      string
		wantConflict bool
	}{
		{"child of a key", "a", "a/b", true},
		{"parent of a key", "a/b", "a", true},
		{"parent of a deep key", "a/b/c", "a", true},
		{"deep child of a key", "a", "a/b/c", true},
		{"middle of a deep key", "a/b/c", "a/b", true},
		{"same prefix, no slash", "a", "ab", false},
		{"dash after the prefix", "a", "a-b", false},
		{"dot after the prefix", "a", "a.b", false},
		{"siblings", "a/b", "a/c", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			mustPut(t, s, tt.giveStored, "x")

			_, err := s.Put(context.Background(), tt.giveNew, strings.NewReader("y"), objectstore.PutOptions{})
			if !tt.wantConflict {
				if err != nil {
					t.Fatalf("Put(%q) = %v, want nil", tt.giveNew, err)
				}
				return
			}
			if !fault.Is(err, objectstore.ErrKeyConflict) {
				t.Fatalf("Put(%q) = %v, want ErrKeyConflict", tt.giveNew, err)
			}
			// ErrKeyConflict has no cause, so its text ends with the pair: a suffix check tells the
			// refused key from the stored one that "key=a" is a prefix of ("key=a/b").
			if want := " key=" + tt.giveNew; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error %q does not end with the pair %q", err, want)
			}
			if _, err := s.Stat(context.Background(), tt.giveNew); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("a refused Put stored %q: Stat = %v", tt.giveNew, err)
			}
		})
	}
}

func TestMemory_KeyConflictClearsAfterDelete(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	mustPut(t, s, "a/b", "x")
	if err := s.Delete(ctx, "a/b"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Put(ctx, "a", strings.NewReader("y"), objectstore.PutOptions{}); err != nil {
		t.Errorf("Put(a) after deleting a/b = %v, want nil", err)
	}
}

func TestMemory_ReplaceSameKeyIsNotAConflict(t *testing.T) {
	t.Parallel()
	s := memory.New()
	mustPut(t, s, "a/b", "x")
	mustPut(t, s, "a/b", "y")
}

func TestMemory_ListOrder(t *testing.T) {
	t.Parallel()
	s := memory.New()
	for _, key := range []string{"b", "a-b", "a.b", "c/d", "A", "é"} {
		mustPut(t, s, key, "x")
	}

	tests := []struct {
		name       string
		givePrefix string
		wantKeys   []string
	}{
		{"all, in byte order", "", []string{"A", "a-b", "a.b", "b", "c/d", "é"}},
		{"under a directory", "c/", []string{"c/d"}},
		{"by bytes, not by segment", "a", []string{"a-b", "a.b"}},
		{"nothing matches", "zzz", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := listKeys(t, s, tt.givePrefix); !slices.Equal(got, tt.wantKeys) {
				t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.wantKeys)
			}
		})
	}
}

func TestMemory_ListInfo(t *testing.T) {
	t.Parallel()
	s := memory.New()
	mustPut(t, s, "k", "12345")

	n := 0
	for info, err := range s.List(context.Background(), "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		n++
		if info.Key != "k" || info.Size != 5 || info.Modified.IsZero() {
			t.Errorf("info = %+v, want key k, size 5 and a Modified", info)
		}
		if info.ContentType != "" || info.ETag != "" {
			t.Errorf("info = %+v, want empty ContentType and ETag", info)
		}
	}
	if n != 1 {
		t.Errorf("List yielded %d objects, want 1", n)
	}
}

func TestMemory_ListBreak(t *testing.T) {
	t.Parallel()
	s := memory.New()
	for _, key := range []string{"a", "b", "c"} {
		mustPut(t, s, key, "x")
	}
	n := 0
	for _, err := range s.List(context.Background(), "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		n++
		break
	}
	if n != 1 {
		t.Errorf("yielded %d before the break, want 1", n)
	}
	// Breaking out must not leave the store locked.
	mustPut(t, s, "d", "x")
}

func TestMemory_DeleteWhileListing(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	for _, key := range []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7", "k8", "k9"} {
		mustPut(t, s, key, "x")
	}

	seen := map[string]int{}
	for info, err := range s.List(ctx, "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		seen[info.Key]++
		if err := s.Delete(ctx, info.Key); err != nil {
			t.Fatalf("Delete(%q): %v", info.Key, err)
		}
	}
	if len(seen) != 10 {
		t.Errorf("yielded %d distinct keys, want 10", len(seen))
	}
	for key, n := range seen {
		if n != 1 {
			t.Errorf("%q yielded %d times, want once", key, n)
		}
	}
	if got := listKeys(t, s, ""); len(got) != 0 {
		t.Errorf("store still holds %q", got)
	}
}

func TestMemory_PutWhileListing(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	mustPut(t, s, "a", "x")
	mustPut(t, s, "c", "x")

	var got []string
	for info, err := range s.List(ctx, "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		got = append(got, info.Key)
		if info.Key == "a" {
			mustPut(t, s, "b", "x")
		}
	}
	// "b" sorts after the key being yielded, so it is found; every key that stayed is yielded once.
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("yielded %q, want %q", got, want)
	}
}

func TestMemory_BodyReadFails(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	mustPut(t, s, "k", "old")
	errBody := errors.New("body broke")

	body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errBody))
	_, err := s.Put(ctx, "k", body, objectstore.PutOptions{})
	if !fault.Is(err, objectstore.ErrBodyRead) {
		t.Fatalf("Put err = %v, want ErrBodyRead", err)
	}
	if !errors.Is(err, errBody) {
		t.Errorf("Put err = %v, want it to wrap the body's error", err)
	}

	rc, _, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "old" {
		t.Errorf("after a failed Put the key holds %q, want old", got)
	}
}

func TestMemory_EmptyBody(t *testing.T) {
	t.Parallel()
	s := memory.New()
	info := mustPut(t, s, "empty", "")
	if info.Size != 0 {
		t.Errorf("Size = %d, want 0", info.Size)
	}
	rc, _, err := s.Get(context.Background(), "empty")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "" {
		t.Errorf("content = %q, want empty", got)
	}
}

func TestMemory_CanceledContext(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithTimeout(context.Background(), -time.Second)
	defer cancelExpired()

	tests := []struct {
		name        string
		giveCtx     context.Context
		wantCode    fault.Code
		wantContext error
	}{
		{"canceled", canceled, objectstore.ErrCanceled, context.Canceled},
		{"deadline exceeded", expired, objectstore.ErrTimeout, context.DeadlineExceeded},
	}
	calls := []struct {
		name string
		call func(ctx context.Context, s *memory.Store) error
	}{
		{"Put", func(ctx context.Context, s *memory.Store) error {
			_, err := s.Put(ctx, "k", strings.NewReader("x"), objectstore.PutOptions{})
			return err
		}},
		{"Get", func(ctx context.Context, s *memory.Store) error {
			_, _, err := s.Get(ctx, "k")
			return err
		}},
		{"Stat", func(ctx context.Context, s *memory.Store) error {
			_, err := s.Stat(ctx, "k")
			return err
		}},
		{"Delete", func(ctx context.Context, s *memory.Store) error {
			return s.Delete(ctx, "k")
		}},
		{"List", func(ctx context.Context, s *memory.Store) error {
			for _, err := range s.List(ctx, "") {
				return err
			}
			return nil
		}},
	}
	for _, tt := range tests {
		for _, c := range calls {
			t.Run(tt.name+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				s := memory.New()
				mustPut(t, s, "k", "stored")

				err := c.call(tt.giveCtx, s)
				if !fault.Is(err, tt.wantCode) {
					t.Fatalf("err = %v, want code %v", err, tt.wantCode)
				}
				if !errors.Is(err, tt.wantContext) {
					t.Errorf("err = %v, want it to wrap %v", err, tt.wantContext)
				}
				if want := "op=" + c.name; !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want the pair %q", err, want)
				}
				// A refused call changes nothing: not even a Delete or a Put over a stored key.
				rc, _, err := s.Get(context.Background(), "k")
				if err != nil {
					t.Fatalf("Get after the refused call: %v", err)
				}
				if got := readAll(t, rc); got != "stored" {
					t.Errorf("key holds %q after the refused call, want stored", got)
				}
			})
		}
	}
}

func TestMemory_CanceledPutStoresNothing(t *testing.T) {
	t.Parallel()
	s := memory.New()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := s.Put(canceled, "k", strings.NewReader("x"), objectstore.PutOptions{}); err == nil {
		t.Fatal("Put with a canceled context succeeded")
	}
	if _, err := s.Stat(context.Background(), "k"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat after a canceled Put = %v, want ErrNotFound", err)
	}
}

func TestMemory_ContextEndsDuringPut(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The body ends the context while it is being read: the Put is canceled and keeps the old object.
	mustPut(t, s, "k", "old")
	body := io.MultiReader(strings.NewReader("new"), readerFunc(func([]byte) (int, error) {
		cancel()
		return 0, io.EOF
	}))
	_, err := s.Put(ctx, "k", body, objectstore.PutOptions{})
	if !fault.Is(err, objectstore.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Put err = %v, want ErrCanceled wrapping context.Canceled", err)
	}
	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "old" {
		t.Errorf("key holds %q, want old", got)
	}
}

// A body that never ends must not hold a Put past its deadline: the context is checked before each
// Read of the body.
func TestMemory_EndlessBodyHitsTheDeadline(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	endless := readerFunc(func(p []byte) (int, error) { return len(p), nil })

	done := make(chan error, 1)
	go func() {
		_, err := s.Put(ctx, "k", endless, objectstore.PutOptions{})
		done <- err
	}()
	select {
	case err := <-done:
		if !fault.Is(err, objectstore.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Put err = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Put of an endless body was still running 2 s after its 50 ms deadline")
	}
	if _, err := s.Stat(context.Background(), "k"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat after the timed out Put = %v, want ErrNotFound", err)
	}
}

// The context wins over the body's error: a body bound to the request's context fails with
// ctx.Err() when the client goes away, and that is a canceled call, not a broken upload.
func TestMemory_ContextWinsOverBodyError(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mustPut(t, s, "k", "old")
	body := io.MultiReader(strings.NewReader("new"), readerFunc(func([]byte) (int, error) {
		cancel()
		return 0, ctx.Err()
	}))
	_, err := s.Put(ctx, "k", body, objectstore.PutOptions{})
	if !fault.Is(err, objectstore.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Put err = %v, want ErrCanceled wrapping context.Canceled", err)
	}
	if fault.Is(err, objectstore.ErrBodyRead) {
		t.Errorf("Put err = %v, want it not to be ErrBodyRead", err)
	}
	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "old" {
		t.Errorf("key holds %q, want old", got)
	}
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestMemory_ReadAfterContextEnds(t *testing.T) {
	t.Parallel()
	s := memory.New()
	mustPut(t, s, "k", "some bytes")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rc, _, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()

	buf := make([]byte, 4)
	if _, err := rc.Read(buf); err != nil {
		t.Fatalf("Read before cancel: %v", err)
	}
	cancel()
	_, err = rc.Read(buf)
	if !fault.Is(err, objectstore.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Read after cancel = %v, want ErrCanceled wrapping context.Canceled", err)
	}
	if want := "op=Read"; !strings.Contains(err.Error(), want) {
		t.Errorf("err = %q, want the pair %q", err, want)
	}
}

func TestMemory_ReaderReturnsEOFUnchanged(t *testing.T) {
	t.Parallel()
	s := memory.New()
	mustPut(t, s, "k", "ab")
	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()

	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if _, err := rc.Read(make([]byte, 1)); err != io.EOF {
		t.Errorf("Read at the end = %v, want io.EOF itself", err)
	}
}

// Arguments are validated before the context is looked at, in every method.
func TestMemory_ValidationComesBeforeContext(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name     string
		call     func(s *memory.Store) error
		wantCode fault.Code
	}{
		{"Put invalid key", func(s *memory.Store) error {
			_, err := s.Put(canceled, "/bad", strings.NewReader("x"), objectstore.PutOptions{})
			return err
		}, objectstore.ErrInvalidKey},
		{"Put invalid content type", func(s *memory.Store) error {
			_, err := s.Put(canceled, "k", strings.NewReader("x"), objectstore.PutOptions{ContentType: "text"})
			return err
		}, objectstore.ErrInvalidContentType},
		{"Put invalid key and content type", func(s *memory.Store) error {
			_, err := s.Put(canceled, "/bad", strings.NewReader("x"), objectstore.PutOptions{ContentType: "text"})
			return err
		}, objectstore.ErrInvalidKey},
		{"Get invalid key", func(s *memory.Store) error {
			_, _, err := s.Get(canceled, "a//b")
			return err
		}, objectstore.ErrInvalidKey},
		{"Stat invalid key", func(s *memory.Store) error {
			_, err := s.Stat(canceled, "")
			return err
		}, objectstore.ErrInvalidKey},
		{"Delete invalid key", func(s *memory.Store) error {
			return s.Delete(canceled, "a/../b")
		}, objectstore.ErrInvalidKey},
		{"List invalid prefix", func(s *memory.Store) error {
			for _, err := range s.List(canceled, "/a") {
				return err
			}
			return nil
		}, objectstore.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.call(memory.New()); !fault.Is(err, tt.wantCode) {
				t.Errorf("err = %v, want code %v", err, tt.wantCode)
			}
		})
	}
}

func TestMemory_InvalidArgumentsReachNoStorage(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()

	if _, err := s.Put(ctx, "", strings.NewReader("x"), objectstore.PutOptions{}); !fault.Is(err, objectstore.ErrInvalidKey) {
		t.Errorf("Put err = %v, want ErrInvalidKey", err)
	}
	if _, err := s.Put(ctx, "k", strings.NewReader("x"), objectstore.PutOptions{ContentType: "text/plain\n"}); !fault.Is(err, objectstore.ErrInvalidContentType) {
		t.Errorf("Put err = %v, want ErrInvalidContentType", err)
	}
	if got := listKeys(t, s, ""); len(got) != 0 {
		t.Errorf("a refused Put stored %q", got)
	}
	yields := 0
	for _, err := range s.List(ctx, "a//") {
		yields++
		if !fault.Is(err, objectstore.ErrInvalidKey) {
			t.Errorf("List err = %v, want ErrInvalidKey", err)
		}
	}
	if yields != 1 {
		t.Errorf("List with an invalid prefix yielded %d times, want exactly one error", yields)
	}
}
