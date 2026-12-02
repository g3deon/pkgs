package local_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
)

// blindStoreContract: "Store is an objectstore.Store over a directory".
var blindStoreContract objectstore.Store = (*local.Store)(nil)

var blindErrReader = fault.Define(39901, fault.Internal, "Blind reader failure")

const blindHeaderBytes = 512

// blindLogs is a slog sink safe for concurrent writes.
type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *blindLogs) records(t *testing.T) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		out = append(out, rec)
	}
	return out
}

func blindLogger(l *blindLogs) *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// blindOpen opens a store on a fresh directory and returns it with its resolved root.
func blindOpen(t *testing.T) (*local.Store, string) {
	t.Helper()
	dir := blindResolved(t, t.TempDir())
	store, err := local.Open(local.Config{Root: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, dir
}

func blindResolved(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return resolved
}

func blindPut(t *testing.T, store objectstore.Store, key, content string) objectstore.Info {
	t.Helper()
	info, err := store.Put(context.Background(), key, strings.NewReader(content), objectstore.PutOptions{})
	if err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
	return info
}

func blindRead(t *testing.T, store objectstore.Store, key string) string {
	t.Helper()
	body, _, err := store.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("ReadAll(%q): %v", key, err)
	}
	return string(data)
}

// blindCollect drains a listing, failing the test if it takes longer than a few seconds (a FIFO
// that is opened would block it forever).
func blindCollect(t *testing.T, seq iter.Seq2[objectstore.Info, error]) ([]objectstore.Info, []error) {
	t.Helper()
	type result struct {
		infos []objectstore.Info
		errs  []error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		for info, err := range seq {
			if err != nil {
				r.errs = append(r.errs, err)
				continue
			}
			r.infos = append(r.infos, info)
		}
		done <- r
	}()
	select {
	case r := <-done:
		return r.infos, r.errs
	case <-time.After(10 * time.Second):
		t.Fatal("List did not finish within 10s")
		return nil, nil
	}
}

func blindKeys(infos []objectstore.Info) []string {
	keys := make([]string, 0, len(infos))
	for _, info := range infos {
		keys = append(keys, info.Key)
	}
	return keys
}

var blindPairStart = regexp.MustCompile(`^ [A-Za-z0-9_!]+=`)

// blindHasPair reports whether a fault's text holds the pair key=value exactly, as fault writes it
// ("<number> <message> k=v k2=v2: cause"), so "reason=Segment too long" does not match
// "reason=Segment too long for a directory".
func blindHasPair(text, key, value string) bool {
	needle := " " + key + "=" + value
	for from := 0; ; {
		i := strings.Index(text[from:], needle)
		if i < 0 {
			return false
		}
		rest := text[from+i+len(needle):]
		if rest == "" || strings.HasPrefix(rest, ":") || blindPairStart.MatchString(rest) {
			return true
		}
		from += i + 1
	}
}

func blindHasKey(text, key string) bool {
	return strings.Contains(text, " "+key+"=")
}

func blindWantFault(t *testing.T, err error, code fault.Code, pairs ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %v", code)
	}
	if !fault.Is(err, code) {
		t.Fatalf("err = %v, want %v", err, code)
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		if !blindHasPair(err.Error(), pairs[i], pairs[i+1]) {
			t.Errorf("err = %q, want the pair %s=%s", err.Error(), pairs[i], pairs[i+1])
		}
	}
}

func blindTmpEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, ".tmp"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("ReadDir .tmp: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func blindSkipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
}

// blindHasForeignCause reports whether err wraps an error that is not itself the fault code
// (the os error a fault is said to wrap).
func blindHasForeignCause(err error, code fault.Code) bool {
	for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
		if !fault.Is(e, code) {
			return true
		}
	}
	return false
}

type blindMethod struct {
	name string
	call func(ctx context.Context, store objectstore.Store, key string) error
}

var blindKeyMethods = []blindMethod{
	{"Put", func(ctx context.Context, s objectstore.Store, key string) error {
		_, err := s.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{})
		return err
	}},
	{"Get", func(ctx context.Context, s objectstore.Store, key string) error {
		body, _, err := s.Get(ctx, key)
		if body != nil {
			_ = body.Close()
		}
		return err
	}},
	{"Stat", func(ctx context.Context, s objectstore.Store, key string) error {
		_, err := s.Stat(ctx, key)
		return err
	}},
	{"Delete", func(ctx context.Context, s objectstore.Store, key string) error {
		return s.Delete(ctx, key)
	}},
}

// "an empty Root is objectstore.ErrInvalidConfig (setting "Root", reason "Empty"), and a directory
// that is missing, is a file or cannot be written is objectstore.ErrOpen (pairs "root" and "reason":
// "Does not exist", "Not a directory", "Not writable"" ... "A .tmp that is a file or a link is
// refused with the reason "Temporary directory is not a directory"".
func TestBlindOpenRefusesBadRoots(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		givePrep   func(t *testing.T, base string) string
		wantCode   fault.Code
		wantReason string
	}{
		{
			name:       "empty root",
			givePrep:   func(*testing.T, string) string { return "" },
			wantCode:   objectstore.ErrInvalidConfig,
			wantReason: "Empty",
		},
		{
			name:       "missing directory",
			givePrep:   func(_ *testing.T, base string) string { return filepath.Join(base, "missing") },
			wantCode:   objectstore.ErrOpen,
			wantReason: "Does not exist",
		},
		{
			name: "a file",
			givePrep: func(t *testing.T, base string) string {
				path := filepath.Join(base, "file")
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				return path
			},
			wantCode:   objectstore.ErrOpen,
			wantReason: "Not a directory",
		},
		{
			name: ".tmp is a file",
			givePrep: func(t *testing.T, base string) string {
				if err := os.WriteFile(filepath.Join(base, ".tmp"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				return base
			},
			wantCode:   objectstore.ErrOpen,
			wantReason: "Temporary directory is not a directory",
		},
		{
			name: ".tmp is a link to a directory",
			givePrep: func(t *testing.T, base string) string {
				root := filepath.Join(base, "root")
				target := filepath.Join(base, "elsewhere")
				for _, d := range []string{root, target} {
					if err := os.Mkdir(d, 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, filepath.Join(root, ".tmp")); err != nil {
					t.Fatal(err)
				}
				return root
			},
			wantCode:   objectstore.ErrOpen,
			wantReason: "Temporary directory is not a directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tt.givePrep(t, blindResolved(t, t.TempDir()))
			store, err := local.Open(local.Config{Root: root}, slog.New(slog.DiscardHandler))
			if store != nil {
				_ = store.Close()
			}
			blindWantFault(t, err, tt.wantCode, "reason", tt.wantReason)
			if tt.wantCode == objectstore.ErrInvalidConfig {
				blindWantFault(t, err, tt.wantCode, "setting", "Root")
			} else if !blindHasKey(err.Error(), "root") {
				t.Errorf("err = %q, want a root pair", err.Error())
			}
		})
	}
}

// "Not writable" only when the system says permission denied ... "so a read-only directory is
// refused even when it already holds .tmp".
func TestBlindOpenRefusesReadOnlyRoot(t *testing.T) {
	t.Parallel()
	blindSkipIfRoot(t)
	tests := []struct {
		name        string
		giveWithTmp bool
	}{
		{name: "without .tmp", giveWithTmp: false},
		{name: "with a writable .tmp", giveWithTmp: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := blindResolved(t, t.TempDir())
			if tt.giveWithTmp {
				if err := os.Mkdir(filepath.Join(root, ".tmp"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(root, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
			store, err := local.Open(local.Config{Root: root}, slog.New(slog.DiscardHandler))
			if store != nil {
				_ = store.Close()
			}
			blindWantFault(t, err, objectstore.ErrOpen, "reason", "Not writable")
		})
	}
}

// "Open takes a Config ... and a logger; a nil logger panics."
func TestBlindOpenNilLoggerPanics(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	defer func() {
		if recover() == nil {
			t.Error("Open with a nil logger did not panic")
		}
	}()
	store, _ := local.Open(local.Config{Root: root}, nil)
	if store != nil {
		_ = store.Close()
	}
}

// "Open logs "objectstore.opened" at info level (driver "local", root as an absolute path)." and
// "The root itself may be a symlink: it is resolved once, at Open." and "The store logs nothing per
// call".
func TestBlindOpenThroughSymlinkResolvesOnce(t *testing.T) {
	t.Parallel()
	base := blindResolved(t, t.TempDir())
	first := filepath.Join(base, "first")
	second := filepath.Join(base, "second")
	link := filepath.Join(base, "link")
	for _, d := range []string{first, second} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(first, link); err != nil {
		t.Fatal(err)
	}
	logs := &blindLogs{}
	store, err := local.Open(local.Config{Root: link}, blindLogger(logs))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	records := logs.records(t)
	var opened map[string]any
	for _, rec := range records {
		if rec["msg"] == "objectstore.opened" {
			opened = rec
		}
	}
	if opened == nil {
		t.Fatalf("no objectstore.opened record in %v", records)
	}
	loggedRoot, _ := opened["root"].(string)
	if opened["level"] != "INFO" || opened["driver"] != "local" || !filepath.IsAbs(loggedRoot) {
		t.Errorf("opened record = %v, want level INFO, driver local, an absolute root", opened)
	}
	before := len(records)

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	blindPut(t, store, "k", "v")
	if _, err := os.Stat(filepath.Join(first, "k")); err != nil {
		t.Errorf("object not in the directory resolved at Open: %v", err)
	}
	if _, err := os.Stat(filepath.Join(second, "k")); err == nil {
		t.Error("object written through the re-pointed link")
	}

	_ = blindRead(t, store, "k")
	if _, err := store.Stat(context.Background(), "k"); err != nil {
		t.Fatal(err)
	}
	_, _ = blindCollect(t, store.List(context.Background(), ""))
	if err := store.Delete(context.Background(), "k"); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Stat(context.Background(), "missing")
	if after := logs.records(t); len(after) != before {
		t.Errorf("calls logged %d records, want none: %v", len(after)-before, after[before:])
	}
}

// "a relative path is made absolute when the store opens".
func TestBlindOpenRelativeRoot(t *testing.T) {
	base := blindResolved(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(base, "rel"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(base)
	logs := &blindLogs{}
	store, err := local.Open(local.Config{Root: "rel"}, blindLogger(logs))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	var root any
	for _, rec := range logs.records(t) {
		if rec["msg"] == "objectstore.opened" {
			root = rec["root"]
		}
	}
	if want := filepath.Join(base, "rel"); root != want {
		t.Errorf("logged root = %v, want %q", root, want)
	}
	blindPut(t, store, "x", "v")
	if _, err := os.Stat(filepath.Join(base, "rel", "x")); err != nil {
		t.Errorf("object not under the relative root: %v", err)
	}
}

// "Open removes files in .tmp more than an hour old (a crashed Put's), and ".probe-*" files in the
// root more than an hour old ..., and logs "objectstore.tempFiles.removed" at debug level" and, for
// a .tmp that is a link, "it is never followed, and nothing in it is cleaned".
func TestBlindOpenCleansOldTemporaryFiles(t *testing.T) {
	t.Parallel()
	root := blindResolved(t, t.TempDir())
	if err := os.Mkdir(filepath.Join(root, ".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	files := map[string]bool{ // path -> wants removed
		filepath.Join(root, ".tmp", "crashed-old"): true,
		filepath.Join(root, ".tmp", "running-new"): false,
		filepath.Join(root, ".probe-old"):          true,
		filepath.Join(root, ".probe-new"):          false,
	}
	for path, isOld := range files {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if isOld {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	logs := &blindLogs{}
	store, err := local.Open(local.Config{Root: root}, blindLogger(logs))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()
	for path, wantRemoved := range files {
		_, err := os.Lstat(path)
		if removed := errors.Is(err, os.ErrNotExist); removed != wantRemoved {
			t.Errorf("%s removed = %v, want %v", filepath.Base(path), removed, wantRemoved)
		}
	}
	found := false
	for _, rec := range logs.records(t) {
		if rec["msg"] == "objectstore.tempFiles.removed" {
			found = true
			if rec["level"] != "DEBUG" {
				t.Errorf("tempFiles.removed level = %v, want DEBUG", rec["level"])
			}
		}
	}
	if !found {
		t.Error("no objectstore.tempFiles.removed record")
	}

	// A .tmp that is a link is never followed: what is behind it survives.
	linked := blindResolved(t, t.TempDir())
	target := blindResolved(t, t.TempDir())
	behind := filepath.Join(target, "crashed-old")
	if err := os.WriteFile(behind, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(behind, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(linked, ".tmp")); err != nil {
		t.Fatal(err)
	}
	if s, err := local.Open(local.Config{Root: linked}, slog.New(slog.DiscardHandler)); err == nil {
		_ = s.Close()
		t.Error("Open accepted a .tmp that is a link")
	}
	if _, err := os.Stat(behind); err != nil {
		t.Errorf("file behind the .tmp link was touched: %v", err)
	}
}

// "Put returns the Key, the Size (the bytes read), the ContentType and the ETag; Modified is zero.
// Get and Stat fill every field." "The ETag is opaque: it is not empty, has no quotes, and changes
// when the content changes". "Modified is UTC". "A Put without a content type stores
// DefaultContentType". "It is stored and returned as given, parameters included".
func TestBlindPutGetStatInfo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		giveKey         string
		giveContentType string
		giveBody        string
		wantContentType string
	}{
		{"default content type", "docs/a.bin", "", "hello", objectstore.DefaultContentType},
		{"parameters kept", "docs/b.txt", "text/plain; charset=utf-8", "héllo", "text/plain; charset=utf-8"},
		{"empty body", "docs/empty", "application/json", "", "application/json"},
		{"allowed characters", "Mixed Case/ %#?~ é ñ/x", "image/png", "png", "image/png"},
	}
	store, _ := blindOpen(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			start := time.Now().Add(-2 * time.Second)
			put, err := store.Put(ctx, tt.giveKey, strings.NewReader(tt.giveBody), objectstore.PutOptions{ContentType: tt.giveContentType})
			if err != nil {
				t.Fatalf("Put: %v", err)
			}
			end := time.Now().Add(time.Second)
			if put.Key != tt.giveKey || put.Size != int64(len(tt.giveBody)) || put.ContentType != tt.wantContentType {
				t.Errorf("Put info = %+v", put)
			}
			if put.ETag == "" || strings.ContainsAny(put.ETag, `"`) {
				t.Errorf("Put ETag = %q, want not empty, no quotes", put.ETag)
			}
			if !put.Modified.IsZero() {
				t.Errorf("Put Modified = %v, want zero", put.Modified)
			}

			body, got, err := store.Get(ctx, tt.giveKey)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			data, err := io.ReadAll(body)
			_ = body.Close()
			if err != nil || string(data) != tt.giveBody {
				t.Errorf("Get bytes = %q, %v, want %q", data, err, tt.giveBody)
			}
			stat, err := store.Stat(ctx, tt.giveKey)
			if err != nil {
				t.Fatalf("Stat: %v", err)
			}
			for _, info := range []objectstore.Info{got, stat} {
				if info.Key != tt.giveKey || info.Size != put.Size || info.ContentType != tt.wantContentType || info.ETag != put.ETag {
					t.Errorf("info = %+v, want the Put's fields (%+v)", info, put)
				}
				if info.Modified.Location() != time.UTC {
					t.Errorf("Modified location = %v, want UTC", info.Modified.Location())
				}
				if info.Modified.Before(start) || info.Modified.After(end) {
					t.Errorf("Modified = %v, want between %v and %v", info.Modified, start, end)
				}
			}
		})
	}
}

// "The ETag ... changes when the content changes" and Put "replaces what the key held".
func TestBlindPutReplacesAndETagChanges(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	first := blindPut(t, store, "doc", "first version")
	second := blindPut(t, store, "doc", "second, longer version")
	if first.ETag == second.ETag {
		t.Errorf("ETag unchanged (%q) after the content changed", first.ETag)
	}
	if got := blindRead(t, store, "doc"); got != "second, longer version" {
		t.Errorf("Get = %q, want the second version", got)
	}
}

// "An object is one file: a header of 512 bytes, then the object's bytes. The header is the line
// "objectstore/local 1", the ETag (32 lowercase hex digits), the content type, then newlines up to
// 512 bytes." and "Files are created 0600 and directories 0700 (the process's umask may narrow them
// further)." and "The key users/123/avatar.png is the file users/123/avatar.png".
func TestBlindOnDiskLayout(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	ctx := context.Background()
	content := "\x89PNG pretend"
	info, err := store.Put(ctx, "users/123/avatar.png", strings.NewReader(content), objectstore.PutOptions{ContentType: "image/png"})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	path := filepath.Join(root, "users", "123", "avatar.png")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("object file: %v", err)
	}
	if len(raw) != blindHeaderBytes+len(content) {
		t.Fatalf("file size = %d, want %d", len(raw), blindHeaderBytes+len(content))
	}
	if string(raw[blindHeaderBytes:]) != content {
		t.Errorf("bytes after the header = %q, want %q", raw[blindHeaderBytes:], content)
	}
	header := string(raw[:blindHeaderBytes])
	lines := strings.SplitN(header, "\n", 4)
	if len(lines) != 4 {
		t.Fatalf("header = %q", header)
	}
	if lines[0] != "objectstore/local 1" {
		t.Errorf("header line 1 = %q", lines[0])
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(lines[1]) {
		t.Errorf("header ETag = %q, want 32 lowercase hex digits", lines[1])
	}
	if lines[1] != info.ETag {
		t.Errorf("header ETag = %q, Put's ETag = %q", lines[1], info.ETag)
	}
	if lines[2] != "image/png" {
		t.Errorf("header content type = %q", lines[2])
	}
	if strings.Trim(lines[3], "\n") != "" {
		t.Errorf("header padding = %q, want only newlines", lines[3])
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm&^0o600 != 0 {
		t.Errorf("file mode = %v, want at most 0600", perm)
	}
	for _, dir := range []string{filepath.Join(root, "users"), filepath.Join(root, "users", "123")} {
		st, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := st.Mode().Perm(); perm&^0o700 != 0 {
			t.Errorf("%s mode = %v, want at most 0700", dir, perm)
		}
	}
	if left := blindTmpEntries(t, root); len(left) != 0 {
		t.Errorf(".tmp holds %v after a Put", left)
	}
}

// "the bytes a-z, 0-9, "-" and "_" stay; "." stays except as the first byte; every other byte
// (uppercase, a space, "%", each byte of a non-ASCII character) becomes "%" and two lowercase hex
// digits." and "Keys are compared as bytes, so "A" and "a" are two keys, and so are "é" written in
// NFC and in NFD."
func TestBlindNamesOnDisk(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveKey  string
		wantPath string
	}{
		{"lowercase stays", "abc-09_z", "abc-09_z"},
		{"capital", "A", "%41"},
		{"lowercase a", "a", "a"},
		{"inner dot stays", "a.b", "a.b"},
		{"leading dot escaped", "d/.hidden", "d/%2ehidden"},
		{"space and percent", "x y%", "x%20y%25"},
		{"tilde lowercase hex", "t~", "t%7e"},
		{"nfc", "café", "caf%c3%a9"},
		{"nfd", "café", "cafe%cc%81"},
		{"segments escaped one by one", "Dir/File.TXT", "%44ir/%46ile.%54%58%54"},
	}
	store, root := blindOpen(t)
	for _, tt := range tests {
		blindPut(t, store, tt.giveKey, "value of "+tt.giveKey)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(root, filepath.FromSlash(tt.wantPath))
			st, err := os.Lstat(path)
			if err != nil {
				t.Fatalf("no file %s for key %q: %v", tt.wantPath, tt.giveKey, err)
			}
			if !st.Mode().IsRegular() {
				t.Errorf("%s mode = %v, want a regular file", tt.wantPath, st.Mode())
			}
			if got := blindRead(t, store, tt.giveKey); got != "value of "+tt.giveKey {
				t.Errorf("Get(%q) = %q", tt.giveKey, got)
			}
		})
	}
}

// "A key is refused with ErrInvalidKey, whose "argument" pair is "key" and whose "reason" pair is
// the first rule broken" ... "A key that fails validation never appears." and "every call validates
// its arguments first ... and only then checks the context, so an invalid key with a canceled context
// is ErrInvalidKey." and, for local, "Segment too long for a directory", from every method.
func TestBlindInvalidKeyEveryMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveKey    string
		wantReason string
	}{
		{"empty", "", "Empty"},
		{"too long", "blindmark" + strings.Repeat("k/", 508), "Too long"},
		{"invalid utf-8", "blindmark\xff", "Invalid UTF-8"},
		{"control character", "blindmark\x01x", "Control character"},
		{"c1 control", "blindmark\u0085x", "Control character"},
		{"delete character", "blindmark\x7f", "Control character"},
		{"backslash", "blindmark\\x", "Backslash"},
		{"leading slash", "/blindmark", "Leading slash"},
		{"trailing slash", "blindmark/", "Trailing slash"},
		{"empty segment", "blindmark//x", "Empty segment"},
		{"dot segment", "blindmark/./x", "Dot segment"},
		{"dot dot segment", "blindmark/../x", "Dot segment"},
		{"dot dot alone", "..", "Dot segment"},
		{"segment too long", "blindmark/" + strings.Repeat("s", 256), "Segment too long"},
		{"first rule wins", "/blindmark\\", "Backslash"},
		{"capitals too long for a directory", "blindmark/" + strings.Repeat("Q", 86), "Segment too long for a directory"},
		{"255 capitals", "blindmark/" + strings.Repeat("Q", 255), "Segment too long for a directory"},
		{"non-ascii too long for a directory", "blindmark/" + strings.Repeat("é", 50), "Segment too long for a directory"},
	}
	store, root := blindOpen(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range tests {
		for _, m := range blindKeyMethods {
			t.Run(tt.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				err := m.call(canceled, store, tt.giveKey)
				blindWantFault(t, err, objectstore.ErrInvalidKey, "argument", "key", "reason", tt.wantReason)
				if tt.giveKey != "" && strings.Contains(err.Error(), tt.giveKey) {
					t.Errorf("err = %q holds the refused key", err.Error())
				}
				if strings.Contains(err.Error(), "blindmark") {
					t.Errorf("err = %q holds part of the refused key", err.Error())
				}
				if blindHasKey(err.Error(), "key") {
					t.Errorf("err = %q has a key pair", err.Error())
				}
			})
		}
	}
	t.Cleanup(func() {
		entries, _ := os.ReadDir(root)
		for _, e := range entries {
			if e.Name() != ".tmp" {
				t.Errorf("an invalid key left %q in the root", e.Name())
			}
		}
	})
}

// "a segment of 255 lowercase ASCII letters fits, but one of 255 capitals (three bytes each) does
// not, nor does one of 86 capitals."
func TestBlindSegmentLimitThatFits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveKey string
	}{
		{"255 lowercase letters", "d/" + strings.Repeat("a", 255)},
		{"85 capitals", "e/" + strings.Repeat("Q", 85)},
	}
	store, _ := blindOpen(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			blindPut(t, store, tt.giveKey, "fits")
			if got := blindRead(t, store, tt.giveKey); got != "fits" {
				t.Errorf("Get = %q", got)
			}
		})
	}
}

// "ValidatePrefix applies the same rules to a List prefix ... with "argument" "prefix"" and "An
// invalid prefix or a context already done yields one error, and after any error List yields
// nothing more" and arguments are validated before the context.
func TestBlindListInvalidPrefix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		givePrefix string
		wantReason string
	}{
		{"leading slash", "/blindmark", "Leading slash"},
		{"backslash", "blindmark\\", "Backslash"},
		{"empty segment", "blindmark//", "Empty segment"},
		{"dot segment not last", "blindmark/../x", "Dot segment"},
		{"control character", "blindmark\x00", "Control character"},
		{"too long", "blindmark" + strings.Repeat("p/", 508), "Too long"},
	}
	store, _ := blindOpen(t)
	blindPut(t, store, "blindmark/x", "v")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, ctx := range []context.Context{context.Background(), canceled} {
				infos, errs := blindCollect(t, store.List(ctx, tt.givePrefix))
				if len(infos) != 0 || len(errs) != 1 {
					t.Fatalf("List yielded %d infos and %d errors, want one error", len(infos), len(errs))
				}
				blindWantFault(t, errs[0], objectstore.ErrInvalidKey, "argument", "prefix", "reason", tt.wantReason)
				if strings.Contains(errs[0].Error(), "blindmark") {
					t.Errorf("err = %q holds the refused prefix", errs[0].Error())
				}
			}
		})
	}
}

// "Any other must be at most MaxContentTypeBytes (255) bytes of printable ASCII (0x20 to 0x7E), not
// starting or ending with a space, that mime.ParseMediaType reads as type/subtype." ... "A refusal
// is ErrInvalidContentType with the "reason" pair ..., never the value." and the key is checked
// before the content type, the content type before the context.
func TestBlindPutInvalidContentType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveType   string
		wantReason string
	}{
		{"too long", "text/blindmark" + strings.Repeat("x", 250), "Too long"},
		{"not ascii", "text/blindmarké", "Not printable ASCII"},
		{"control", "text/blindmark\n", "Not printable ASCII"},
		{"leading space", " text/blindmark", "Not a media type"},
		{"trailing space", "text/blindmark ", "Not a media type"},
		{"no subtype", "blindmark", "Not a media type"},
		{"empty subtype", "blindmark/", "Not a media type"},
	}
	store, _ := blindOpen(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key := "ct/" + strings.ReplaceAll(tt.name, " ", "-")
			_, err := store.Put(canceled, key, strings.NewReader("x"), objectstore.PutOptions{ContentType: tt.giveType})
			if tt.name == "leading space" || tt.name == "trailing space" {
				// The doc lists the space rule beside printable ASCII without naming its reason, so
				// only the code is asserted for these two.
				blindWantFault(t, err, objectstore.ErrInvalidContentType)
			} else {
				blindWantFault(t, err, objectstore.ErrInvalidContentType, "reason", tt.wantReason)
			}
			if strings.Contains(err.Error(), "blindmark") {
				t.Errorf("err = %q holds the refused content type", err.Error())
			}
			if _, err := store.Stat(context.Background(), key); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("Stat after a refused Put = %v, want ErrNotFound", err)
			}

			_, err = store.Put(canceled, "/bad", strings.NewReader("x"), objectstore.PutOptions{ContentType: tt.giveType})
			blindWantFault(t, err, objectstore.ErrInvalidKey, "reason", "Leading slash")
		})
	}
}

// "an invalid key with a canceled context is ErrInvalidKey, and a valid one is ErrCanceled. A
// context that ends during a call returns ErrCanceled (wrapping context.Canceled) or ErrTimeout
// (wrapping context.DeadlineExceeded)" with pairs "op" and "key" or "prefix".
func TestBlindDoneContextEveryMethod(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	blindPut(t, store, "ctx/present", "v")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	tests := []struct {
		name      string
		giveCtx   context.Context
		wantCode  fault.Code
		wantCause error
	}{
		{"canceled", canceled, objectstore.ErrCanceled, context.Canceled},
		{"deadline", expired, objectstore.ErrTimeout, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		for _, m := range blindKeyMethods {
			t.Run(tt.name+"/"+m.name, func(t *testing.T) {
				t.Parallel()
				err := m.call(tt.giveCtx, store, "ctx/present")
				blindWantFault(t, err, tt.wantCode, "op", m.name, "key", "ctx/present")
				if !errors.Is(err, tt.wantCause) {
					t.Errorf("err = %v, want it to wrap %v", err, tt.wantCause)
				}
			})
		}
		t.Run(tt.name+"/List", func(t *testing.T) {
			t.Parallel()
			infos, errs := blindCollect(t, store.List(tt.giveCtx, "ctx/"))
			if len(infos) != 0 || len(errs) != 1 {
				t.Fatalf("List yielded %d infos and %d errors, want one error", len(infos), len(errs))
			}
			blindWantFault(t, errs[0], tt.wantCode, "op", "List", "prefix", "ctx/")
			if !errors.Is(errs[0], tt.wantCause) {
				t.Errorf("err = %v, want it to wrap %v", errs[0], tt.wantCause)
			}
		})
	}
	if got := blindRead(t, store, "ctx/present"); got != "v" {
		t.Errorf("object after canceled calls = %q, want it untouched", got)
	}
}

type blindFailingReader struct {
	data []byte
	err  error
	sent bool
}

func (r *blindFailingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.data), nil
	}
	return 0, r.err
}

// "When the body of a Put fails, Put returns ErrBodyRead wrapping the reader's error and stores
// nothing." "so errors.As finds an *http.MaxBytesError" ... "on failure the key holds what it held"
// and "A failed Put removes its temporary file".
func TestBlindPutBodyFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveBody func() io.Reader
		wantErr  func(error) bool
	}{
		{
			name: "fault from the reader",
			giveBody: func() io.Reader {
				return &blindFailingReader{data: bytes.Repeat([]byte("n"), 40_000), err: fault.New(blindErrReader)}
			},
			wantErr: func(err error) bool { return fault.Is(err, blindErrReader) },
		},
		{
			name: "body too large",
			giveBody: func() io.Reader {
				return http.MaxBytesReader(nil, io.NopCloser(strings.NewReader(strings.Repeat("n", 100_000))), 50_000)
			},
			wantErr: func(err error) bool {
				var tooLarge *http.MaxBytesError
				return errors.As(err, &tooLarge)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, root := blindOpen(t)
			blindPut(t, store, "body/doc", "old")
			blindPut(t, store, "body/other", "x")
			_, err := store.Put(context.Background(), "body/doc", tt.giveBody(), objectstore.PutOptions{})
			blindWantFault(t, err, objectstore.ErrBodyRead, "key", "body/doc")
			if !tt.wantErr(err) {
				t.Errorf("err = %v, does not wrap the reader's error", err)
			}
			if got := blindRead(t, store, "body/doc"); got != "old" {
				t.Errorf("object after a failed Put = %q, want the old one", got)
			}
			_, err = store.Put(context.Background(), "body/new", tt.giveBody(), objectstore.PutOptions{})
			blindWantFault(t, err, objectstore.ErrBodyRead, "key", "body/new")
			if _, err := store.Stat(context.Background(), "body/new"); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("Stat of a key whose Put failed = %v, want ErrNotFound", err)
			}
			if left := blindTmpEntries(t, root); len(left) != 0 {
				t.Errorf(".tmp holds %v after failed Puts", left)
			}
		})
	}
}

type blindCancelingReader struct {
	cancel context.CancelFunc
	fail   error
	reads  int
}

func (r *blindCancelingReader) Read(p []byte) (int, error) {
	r.reads++
	r.cancel()
	if r.fail != nil {
		return 0, r.fail
	}
	return copy(p, "chunk"), nil
}

// "The context is checked before each Read of body, and once it has ended the result is ErrCanceled
// or ErrTimeout even if body itself failed too" ... "The order is the context, then the body's
// error, then the store's."
func TestBlindPutContextEndsDuringBody(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveFail  error
		wantReads int
	}{
		{"body keeps giving bytes", nil, 1},
		{"body fails as well", fault.New(blindErrReader), 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, root := blindOpen(t)
			blindPut(t, store, "c/doc", "old")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := &blindCancelingReader{cancel: cancel, fail: tt.giveFail}
			_, err := store.Put(ctx, "c/doc", body, objectstore.PutOptions{})
			blindWantFault(t, err, objectstore.ErrCanceled, "op", "Put", "key", "c/doc")
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want it to wrap context.Canceled", err)
			}
			if fault.Is(err, objectstore.ErrBodyRead) {
				t.Errorf("err = %v, the context must win over the body", err)
			}
			if body.reads != tt.wantReads {
				t.Errorf("body read %d times after the context ended, want %d", body.reads, tt.wantReads)
			}
			if got := blindRead(t, store, "c/doc"); got != "old" {
				t.Errorf("object = %q, want the old one", got)
			}
			if left := blindTmpEntries(t, root); len(left) != 0 {
				t.Errorf(".tmp holds %v", left)
			}
		})
	}
}

// "ErrNotFound comes from Get itself, never from the first Read; on error the reader is nil and the
// Info is the zero Info." and "An absent file, a file where a directory should be, and a directory
// where the file should be are objectstore.ErrNotFound (Delete: nil)."
func TestBlindNotFoundShapes(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "file", "v")
	blindPut(t, store, "dir/child", "v")
	if err := os.Mkdir(filepath.Join(root, "emptydir"), 0o700); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		giveKey string
	}{
		{"absent", "absent"},
		{"file where a directory should be", "file/below"},
		{"directory where the file should be", "dir"},
		{"empty directory", "emptydir"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			body, info, err := store.Get(ctx, tt.giveKey)
			blindWantFault(t, err, objectstore.ErrNotFound, "key", tt.giveKey)
			if body != nil {
				t.Error("Get returned a reader with ErrNotFound")
			}
			if info != (objectstore.Info{}) {
				t.Errorf("Get info = %+v, want the zero Info", info)
			}
			_, err = store.Stat(ctx, tt.giveKey)
			blindWantFault(t, err, objectstore.ErrNotFound, "key", tt.giveKey)
			if err := store.Delete(ctx, tt.giveKey); err != nil {
				t.Errorf("Delete = %v, want nil", err)
			}
		})
	}
	if got := blindRead(t, store, "dir/child"); got != "v" {
		t.Errorf("Delete of a directory name removed its child: %q", got)
	}
}

// "A key that is the parent or the child of another ("a" and "a/b") is refused with
// objectstore.ErrKeyConflict" ... "Only an empty directory at the key ... is not a key, and a Put
// over it replaces it; a directory holding anything, even only empty directories, is a conflict."
func TestBlindKeyConflicts(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "parent", "p")
	blindPut(t, store, "kids/child", "c")
	if err := os.MkdirAll(filepath.Join(root, "nested", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "hollow"), 0o700); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		giveKey  string
		wantCode fault.Code
	}{
		{"child of an object", "parent/child", objectstore.ErrKeyConflict},
		{"grandchild of an object", "parent/a/b", objectstore.ErrKeyConflict},
		{"parent of an object", "kids", objectstore.ErrKeyConflict},
		{"directory of empty directories", "nested", objectstore.ErrKeyConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := store.Put(context.Background(), tt.giveKey, strings.NewReader("x"), objectstore.PutOptions{})
			blindWantFault(t, err, tt.wantCode, "key", tt.giveKey)
		})
	}
	t.Run("empty directory is replaced", func(t *testing.T) {
		t.Parallel()
		blindPut(t, store, "hollow", "now an object")
		if got := blindRead(t, store, "hollow"); got != "now an object" {
			t.Errorf("Get = %q", got)
		}
	})
	t.Cleanup(func() {
		if got := blindRead(t, store, "parent"); got != "p" {
			t.Errorf("parent = %q after conflicts", got)
		}
		if got := blindRead(t, store, "kids/child"); got != "c" {
			t.Errorf("kids/child = %q after conflicts", got)
		}
	})
}

// "Delete removes the file and then every directory above it that became empty, up to the root,
// with rmdir only ...; it never removes the root or .tmp" and "Deleting a key that holds nothing is
// not an error, so it is idempotent."
func TestBlindDeletePrunesEmptyDirectories(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	ctx := context.Background()
	blindPut(t, store, "a/b/c/one", "1")
	blindPut(t, store, "a/keep", "k")
	if err := store.Delete(ctx, "a/b/c/one"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a", "b")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a/b still exists after its only object was deleted: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "a", "keep")); err != nil {
		t.Errorf("a/keep removed: %v", err)
	}
	if err := store.Delete(ctx, "a/keep"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "a/keep"); err != nil {
		t.Errorf("second Delete = %v, want nil", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("root removed: %v", err)
	}
	for _, e := range entries {
		if e.Name() != ".tmp" {
			t.Errorf("root holds %q after every object was deleted", e.Name())
		}
	}
	if st, err := os.Stat(filepath.Join(root, ".tmp")); err != nil || !st.IsDir() {
		t.Errorf(".tmp removed by Delete: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("root removed by Delete: %v", err)
	}
	blindPut(t, store, "a/b/again", "works")
}

// blindOutsideObject makes a real object file in another store and returns its path, so a link
// to it points at a file whose header parses.
func blindOutsideObject(t *testing.T, key, content string) (dir, path string) {
	t.Helper()
	other, dir := blindOpen(t)
	blindPut(t, other, key, content)
	return dir, filepath.Join(dir, filepath.FromSlash(key))
}

// "A symlink is never an object: Get, Stat and Delete of a key whose file is a link fail with
// objectstore.ErrStorage (reason "Not an object file")" ... "the store opens both on their holder's
// descriptor with O_NOFOLLOW".
func TestBlindLinkAsTheKeyFile(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "inside", "inside content")
	_, outside := blindOutsideObject(t, "secret", "outside content")
	tests := []struct {
		name       string
		giveTarget string
	}{
		{"link out of the root", outside},
		{"link to an object inside", filepath.Join(root, "inside")},
		{"relative link inside", "inside"},
	}
	for i, tt := range tests {
		key := fmt.Sprintf("lnk%d", i)
		if err := os.Symlink(tt.giveTarget, filepath.Join(root, key)); err != nil {
			t.Fatal(err)
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			body, _, err := store.Get(ctx, key)
			if body != nil {
				data, _ := io.ReadAll(body)
				_ = body.Close()
				t.Errorf("Get read %q through a link", data)
			}
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Get", "key", key, "reason", "Not an object file")
			_, err = store.Stat(ctx, key)
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Stat", "key", key, "reason", "Not an object file")
			err = store.Delete(ctx, key)
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Delete", "key", key, "reason", "Not an object file")
		})
	}
	t.Cleanup(func() {
		if data, err := os.ReadFile(outside); err != nil || !strings.HasSuffix(string(data), "outside content") {
			t.Errorf("target out of the root touched: %v", err)
		}
		if got := blindRead(t, store, "inside"); got != "inside content" {
			t.Errorf("inside object = %q", got)
		}
	})
}

// "A link is never followed at the end of a path, nor as the directory that holds the last name"
// ... "(a key's file that is a link is "Not an object file", and so is a link as the directory that
// holds it for Get and Stat, ErrStorage for Delete".
func TestBlindLinkAsTheHoldingDirectory(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "real/x", "inside x")
	outsideDir, outside := blindOutsideObject(t, "x", "outside x")
	tests := []struct {
		name       string
		giveLink   string
		giveTarget string
	}{
		{"holder links out", "out", outsideDir},
		{"holder links inside", "in", "real"},
	}
	for _, tt := range tests {
		if err := os.Symlink(tt.giveTarget, filepath.Join(root, tt.giveLink)); err != nil {
			t.Fatal(err)
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			key := tt.giveLink + "/x"
			body, _, err := store.Get(ctx, key)
			if body != nil {
				_ = body.Close()
			}
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Get", "key", key, "reason", "Not an object file")
			_, err = store.Stat(ctx, key)
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Stat", "key", key, "reason", "Not an object file")
			err = store.Delete(ctx, key)
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Delete", "key", key)
		})
	}
	t.Cleanup(func() {
		if _, err := os.Stat(outside); err != nil {
			t.Errorf("Delete through a link removed the file out of the root: %v", err)
		}
		if got := blindRead(t, store, "real/x"); got != "inside x" {
			t.Errorf("Delete through a link removed real/x: %q", got)
		}
	})
}

// "Only the directories further up are checked by os.Root, which follows a link there while it stays
// inside the root." and "A link in the middle of a path is followed only while it stays inside the
// root; one that leads out fails with ErrStorage wrapping the os error."
func TestBlindLinkFurtherUp(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "real/mid/x", "inside")
	outsideDir, _ := blindOutsideObject(t, "mid/x", "outside")
	if err := os.Symlink("real", filepath.Join(root, "up")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(root, "away")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if got := blindRead(t, store, "up/mid/x"); got != "inside" {
		t.Errorf("Get through an in-root link further up = %q, want %q", got, "inside")
	}
	if _, err := store.Stat(ctx, "up/mid/x"); err != nil {
		t.Errorf("Stat through an in-root link further up = %v", err)
	}

	body, _, err := store.Get(ctx, "away/mid/x")
	if body != nil {
		data, _ := io.ReadAll(body)
		_ = body.Close()
		t.Errorf("Get read %q out of the root", data)
	}
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Get", "key", "away/mid/x")
	if !blindHasForeignCause(err, objectstore.ErrStorage) {
		t.Errorf("err = %v, want it to wrap the os error", err)
	}
	_, err = store.Stat(ctx, "away/mid/x")
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Stat", "key", "away/mid/x")
	err = store.Delete(ctx, "away/mid/x")
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Delete", "key", "away/mid/x")
	if _, err := os.Stat(filepath.Join(outsideDir, "mid", "x")); err != nil {
		t.Errorf("file out of the root removed: %v", err)
	}
}

// "Put follows no link at all ... so a link anywhere in a key's directories, one that stays inside
// the root or one that leads out, is refused with ErrStorage (reason "Not an object file"), nothing
// is written through it (not even a directory on its far side) and the temporary file is removed."
func TestBlindPutThroughLinkedDirectories(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveKey string
		inside  bool
	}{
		{"holder links inside", "in/new", true},
		{"upper links inside", "in/deep/new", true},
		{"holder links out", "out/new", false},
		{"upper links out", "out/deep/new", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, root := blindOpen(t)
			blindPut(t, store, "real/keep", "k")
			outsideDir := blindResolved(t, t.TempDir())
			if err := os.Symlink("real", filepath.Join(root, "in")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outsideDir, filepath.Join(root, "out")); err != nil {
				t.Fatal(err)
			}
			_, err := store.Put(context.Background(), tt.giveKey, strings.NewReader("through"), objectstore.PutOptions{})
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Put", "key", tt.giveKey, "reason", "Not an object file")
			far := outsideDir
			if tt.inside {
				far = filepath.Join(root, "real")
			}
			entries, _ := os.ReadDir(far)
			for _, e := range entries {
				if e.Name() != "keep" {
					t.Errorf("Put wrote %q on the far side of a link", e.Name())
				}
			}
			if left := blindTmpEntries(t, root); len(left) != 0 {
				t.Errorf(".tmp holds %v after a refused Put", left)
			}
		})
	}
}

// "A Put over a key whose file is a link replaces the link and leaves its target alone."
func TestBlindPutReplacesALink(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	_, outside := blindOutsideObject(t, "target", "outside content")
	before, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "k")); err != nil {
		t.Fatal(err)
	}
	blindPut(t, store, "k", "new content")
	st, err := os.Lstat(filepath.Join(root, "k"))
	if err != nil {
		t.Fatal(err)
	}
	if !st.Mode().IsRegular() {
		t.Errorf("key's file mode = %v, want a regular file in place of the link", st.Mode())
	}
	after, err := os.ReadFile(outside)
	if err != nil || !bytes.Equal(before, after) {
		t.Errorf("link target changed: %v", err)
	}
	if got := blindRead(t, store, "k"); got != "new content" {
		t.Errorf("Get = %q", got)
	}
}

// "The kind of the entry is taken from the file that was opened, so a FIFO is never waited on,
// and a socket or a device is never opened: all are "Not an object file"."
func TestBlindFIFOIsNotAnObject(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	if err := syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan [2]error, 1)
	go func() {
		ctx := context.Background()
		body, _, getErr := store.Get(ctx, "pipe")
		if body != nil {
			_ = body.Close()
		}
		_, statErr := store.Stat(ctx, "pipe")
		done <- [2]error{getErr, statErr}
	}()
	select {
	case errs := <-done:
		blindWantFault(t, errs[0], objectstore.ErrStorage, "op", "Get", "reason", "Not an object file")
		blindWantFault(t, errs[1], objectstore.ErrStorage, "op", "Stat", "reason", "Not an object file")
	case <-time.After(5 * time.Second):
		t.Fatal("Get or Stat waited on a FIFO")
	}
}

// "A file under 512 bytes, or whose header does not parse, is objectstore.ErrStorage with the reason
// "Corrupt object file"."
func TestBlindCorruptObjectFiles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveFile []byte
	}{
		{"empty file", nil},
		{"shorter than the header", []byte("objectstore/local 1\n")},
		{"511 bytes", bytes.Repeat([]byte("\n"), 511)},
		{"garbage header", bytes.Repeat([]byte("z"), 600)},
		{"wrong version", []byte("objectstore/local 9\n0123456789abcdef0123456789abcdef\ntext/plain\n" + strings.Repeat("\n", 460))},
	}
	store, root := blindOpen(t)
	for i, tt := range tests {
		key := fmt.Sprintf("corrupt%d", i)
		if err := os.WriteFile(filepath.Join(root, key), tt.giveFile, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body, _, err := store.Get(context.Background(), key)
			if body != nil {
				_ = body.Close()
			}
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Get", "key", key, "reason", "Corrupt object file")
			_, err = store.Stat(context.Background(), key)
			blindWantFault(t, err, objectstore.ErrStorage, "op", "Stat", "key", key, "reason", "Corrupt object file")
		})
	}
}

// "It skips what the store did not make: symlinks, FIFOs and other special files, names that are
// not an escape of a valid key segment, ".tmp", and a file shorter than the header" and "A listing
// by prefix never goes through a link either: List("lnk/") yields nothing, as List("") skips lnk,
// and a FIFO is never opened".
func TestBlindListSkipsWhatTheStoreDidNotMake(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "good/one", "1")
	blindPut(t, store, "good/two", "22")
	valid, err := os.ReadFile(filepath.Join(root, "good", "one"))
	if err != nil {
		t.Fatal(err)
	}
	foreign := map[string][]byte{
		"ABC":              valid, // uppercase is always escaped
		"good/%2e":         valid, // decodes to "."
		"good/%2e%2e":      valid, // decodes to ".."
		"good/%2f":         valid, // decodes to "/"
		"good/%00":         valid, // decodes to a control character
		"good/%5c":         valid, // decodes to a backslash
		"good/%ff":         valid, // decodes to invalid UTF-8
		"good/%zz":         valid, // not an escape
		"good/trail%":      valid, // a cut escape
		"good/short":       []byte("tiny"),
		".tmp/pending":     valid,
		".probe-leftover":  valid,
		"good/sub/Upper":   valid,
		"good/space here":  valid,
		"%2fslash/escaped": valid,
	}
	for rel, data := range foreign {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".hidden"), valid, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "good"), filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "good", "one"), filepath.Join(root, "good", "lnkfile")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "good", "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	infos, errs := blindCollect(t, store.List(context.Background(), ""))
	if len(errs) != 0 {
		t.Fatalf("List errors: %v", errs)
	}
	if got, want := blindKeys(infos), []string{"good/one", "good/two"}; !slices.Equal(got, want) {
		t.Errorf("List(\"\") = %q, want %q", got, want)
	}
	for _, prefix := range []string{"lnk/", "lnk", "good/lnk", "good/fifo"} {
		infos, errs := blindCollect(t, store.List(context.Background(), prefix))
		if len(infos) != 0 || len(errs) != 0 {
			t.Errorf("List(%q) = %q, %v, want nothing", prefix, blindKeys(infos), errs)
		}
	}
	infos, errs = blindCollect(t, store.List(context.Background(), "good/"))
	if got, want := blindKeys(infos), []string{"good/one", "good/two"}; !slices.Equal(got, want) || len(errs) != 0 {
		t.Errorf("List(\"good/\") = %q, %v, want %q", got, errs, want)
	}
}

// "names that are not an escape of a valid key segment" are skipped, "so every key List yields is
// one Get, Stat and Delete accept": a name that decodes to a key whose own escape is a different
// name ("%61" for "a", "%2E" for ".") is not an escape the store makes.
func TestBlindListSkipsNonCanonicalNames(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "n/real", "r")
	valid, err := os.ReadFile(filepath.Join(root, "n", "real"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"%61", "%2Ex", "%4A", "x%2D", "%2e%2e"} {
		if err := os.WriteFile(filepath.Join(root, "n", name), valid, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	infos, errs := blindCollect(t, store.List(context.Background(), ""))
	if len(errs) != 0 {
		t.Fatalf("List errors: %v", errs)
	}
	for _, info := range infos {
		if _, err := store.Stat(context.Background(), info.Key); err != nil {
			t.Errorf("List yielded %q, which Stat refuses: %v", info.Key, err)
		}
	}
	if got, want := blindKeys(infos), []string{"n/real"}; !slices.Equal(got, want) {
		t.Errorf("List = %q, want %q", got, want)
	}
}

// "List yields in byte order of the keys, at any depth" and "List walks the directories in the order
// of the keys (not of the escaped names...)" and "the prefix matches by bytes, so "a/b" matches
// "a/bc"" and "Each Info has Key, Size and Modified; ContentType and ETag are empty."
func TestBlindListOrderAndPrefix(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	keys := []string{"a/b", "a/bc", "a-c", "a0", "a.b", "~", "z", "é", "A", "Z", "_", "a/.hidden", "deep/1/2/3/x", "deep/1/2/3/y", "deep/1/2a"}
	for _, key := range keys {
		blindPut(t, store, key, "content of "+key)
	}
	sorted := slices.Clone(keys)
	slices.Sort(sorted)
	tests := []struct {
		name       string
		givePrefix string
		want       []string
	}{
		{"everything", "", sorted},
		{"partial segment", "a", []string{"a-c", "a.b", "a/.hidden", "a/b", "a/bc", "a0"}},
		{"directory", "a/", []string{"a/.hidden", "a/b", "a/bc"}},
		{"bytes not segments", "a/b", []string{"a/b", "a/bc"}},
		{"partial dot segment", "a/.", []string{"a/.hidden"}},
		{"deep", "deep/1/2", []string{"deep/1/2/3/x", "deep/1/2/3/y", "deep/1/2a"}},
		{"nothing", "nothing/", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now().Add(-time.Minute)
			infos, errs := blindCollect(t, store.List(context.Background(), tt.givePrefix))
			if len(errs) != 0 {
				t.Fatalf("List errors: %v", errs)
			}
			if got := blindKeys(infos); !slices.Equal(got, tt.want) {
				t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.want)
			}
			for _, info := range infos {
				if info.Size != int64(len("content of "+info.Key)) {
					t.Errorf("%q Size = %d", info.Key, info.Size)
				}
				if info.ContentType != "" || info.ETag != "" {
					t.Errorf("%q ContentType = %q, ETag = %q, want both empty", info.Key, info.ContentType, info.ETag)
				}
				if info.Modified.Before(start) || info.Modified.Location() != time.UTC {
					t.Errorf("%q Modified = %v, want a recent UTC time", info.Key, info.Modified)
				}
			}
		})
	}
}

// "A context that ends during a call returns ErrCanceled" and "after any error List yields nothing
// more" and "Breaking out of the loop stops the listing".
func TestBlindListContextEndsDuringTheLoop(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	for d := range 10 {
		for f := range 5 {
			blindPut(t, store, fmt.Sprintf("l/%02d/%d", d, f), "v")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var infos []objectstore.Info
	var errs []error
	for info, err := range store.List(ctx, "l/") {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		infos = append(infos, info)
		cancel()
	}
	if len(errs) != 1 {
		t.Fatalf("List yielded %d errors after the context ended (and %d infos), want one", len(errs), len(infos))
	}
	blindWantFault(t, errs[0], objectstore.ErrCanceled, "op", "List", "prefix", "l/")
	if len(infos) == 50 {
		t.Error("List yielded every object after the context ended")
	}

	count := 0
	for range store.List(context.Background(), "l/") {
		count++
		if count == 3 {
			break
		}
	}
	if count != 3 {
		t.Errorf("loop ran %d times after break", count)
	}
}

// "a store that changes while it is listed yields every key that stays exactly once".
func TestBlindListWhileTheStoreChanges(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	var stable []string
	for i := range 60 {
		key := fmt.Sprintf("s/%02d/%02d", i/6, i%6)
		blindPut(t, store, key, "v")
		stable = append(stable, key)
	}
	for i := range 30 {
		blindPut(t, store, fmt.Sprintf("s/%02d/churn%02d", i/3, i), "v")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		ctx := context.Background()
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			i := n % 30
			key := fmt.Sprintf("s/%02d/churn%02d", i/3, i)
			if n%60 < 30 {
				_ = store.Delete(ctx, key)
			} else {
				_, _ = store.Put(ctx, key, strings.NewReader("v"), objectstore.PutOptions{})
			}
			_, _ = store.Put(ctx, fmt.Sprintf("s/%02d/new%04d", n%10, n), strings.NewReader("v"), objectstore.PutOptions{})
		}
	})
	for range 5 {
		infos, errs := blindCollect(t, store.List(context.Background(), "s/"))
		if len(errs) != 0 {
			t.Errorf("List errors while the store changes: %v", errs)
		}
		seen := map[string]int{}
		keys := blindKeys(infos)
		for _, k := range keys {
			seen[k]++
		}
		for _, k := range stable {
			if seen[k] != 1 {
				t.Errorf("stable key %q yielded %d times", k, seen[k])
			}
		}
		if !slices.IsSorted(keys) {
			t.Error("listing out of order while the store changes")
		}
	}
	close(stop)
	wg.Wait()
}

// "A Read returns io.EOF unchanged at the end; any other failure is a fault of module 914 with the
// pair "op" Read, and a Read after the context ends returns ErrCanceled or ErrTimeout." and "a second
// Close returns nil".
func TestBlindGetReaderBehaviour(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	content := strings.Repeat("0123456789", 20_000)
	blindPut(t, store, "r/big", content)

	t.Run("io.EOF unchanged and double Close", func(t *testing.T) {
		t.Parallel()
		body, _, err := store.Get(context.Background(), "r/big")
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		if err != nil || string(data) != content {
			t.Fatalf("ReadAll = %d bytes, %v", len(data), err)
		}
		if n, err := body.Read(make([]byte, 8)); n != 0 || err != io.EOF {
			t.Errorf("Read at the end = %d, %v, want 0, io.EOF itself", n, err)
		}
		if err := body.Close(); err != nil {
			t.Errorf("Close = %v", err)
		}
		if err := body.Close(); err != nil {
			t.Errorf("second Close = %v, want nil", err)
		}
	})
	tests := []struct {
		name      string
		giveEnd   func() (context.Context, context.CancelFunc)
		wantCode  fault.Code
		wantCause error
	}{
		{"canceled", func() (context.Context, context.CancelFunc) {
			return context.WithCancel(context.Background())
		}, objectstore.ErrCanceled, context.Canceled},
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 2*time.Second)
		}, objectstore.ErrTimeout, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run("read after the context "+tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := tt.giveEnd()
			defer cancel()
			body, _, err := store.Get(ctx, "r/big")
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			if _, err := io.ReadFull(body, make([]byte, 10)); err != nil {
				t.Fatal(err)
			}
			if tt.wantCode == objectstore.ErrCanceled {
				cancel()
			} else {
				<-ctx.Done()
			}
			_, err = body.Read(make([]byte, 10))
			blindWantFault(t, err, tt.wantCode, "op", "Read", "key", "r/big")
			if !errors.Is(err, tt.wantCause) {
				t.Errorf("err = %v, want it to wrap %v", err, tt.wantCause)
			}
		})
	}
}

// "Close releases the directory. Calls after it fail with ErrStorage (reason "Closed"); a reader Get
// returned before keeps working, since it holds its own file."
func TestBlindCallsAfterClose(t *testing.T) {
	t.Parallel()
	root := blindResolved(t, t.TempDir())
	store, err := local.Open(local.Config{Root: root}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	content := strings.Repeat("x", 100_000)
	blindPut(t, store, "c/k", content)
	body, _, err := store.Get(context.Background(), "c/k")
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	if err := store.Close(); err != nil {
		t.Fatalf("Close = %v", err)
	}
	for _, m := range blindKeyMethods {
		err := m.call(context.Background(), store, "c/k")
		blindWantFault(t, err, objectstore.ErrStorage, "op", m.name, "key", "c/k", "reason", "Closed")
	}
	_, errs := blindCollect(t, store.List(context.Background(), "c/"))
	if len(errs) != 1 {
		t.Fatalf("List after Close yielded %d errors, want one", len(errs))
	}
	blindWantFault(t, errs[0], objectstore.ErrStorage, "op", "List", "prefix", "c/", "reason", "Closed")
	data, err := io.ReadAll(body)
	if err != nil || string(data) != content {
		t.Errorf("reader opened before Close read %d bytes, %v", len(data), err)
	}
}

// "A refused permission is objectstore.ErrAccessDenied".
func TestBlindPermissionRefused(t *testing.T) {
	t.Parallel()
	blindSkipIfRoot(t)
	store, root := blindOpen(t)
	blindPut(t, store, "locked/x", "v")
	locked := filepath.Join(root, "locked")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	ctx := context.Background()
	body, _, err := store.Get(ctx, "locked/x")
	if body != nil {
		_ = body.Close()
	}
	blindWantFault(t, err, objectstore.ErrAccessDenied, "op", "Get", "key", "locked/x")
	_, err = store.Stat(ctx, "locked/x")
	blindWantFault(t, err, objectstore.ErrAccessDenied, "op", "Stat", "key", "locked/x")
	_, err = store.Put(ctx, "locked/y", strings.NewReader("v"), objectstore.PutOptions{})
	blindWantFault(t, err, objectstore.ErrAccessDenied, "op", "Put", "key", "locked/y")
	if left := blindTmpEntries(t, root); len(left) != 0 {
		t.Errorf(".tmp holds %v after a refused Put", left)
	}
}

// "Put replaces what a key held atomically: readers see the old object or the new one, never part
// of either" and "a reader that opened the old file keeps reading it whole" and "Every
// implementation is safe for concurrent use."
func TestBlindConcurrentPutsAreAtomic(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	const size = 200_000
	versions := []string{strings.Repeat("a", size), strings.Repeat("b", size/2), strings.Repeat("c", size*2)}
	blindPut(t, store, "atomic/k", versions[0])

	body, _, err := store.Get(context.Background(), "atomic/k")
	if err != nil {
		t.Fatal(err)
	}
	first := make([]byte, 1)
	if _, err := io.ReadFull(body, first); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for w := range 3 {
		wg.Go(func() {
			for i := range 8 {
				v := versions[(w+i)%len(versions)]
				if _, err := store.Put(context.Background(), "atomic/k", strings.NewReader(v), objectstore.PutOptions{}); err != nil {
					t.Errorf("Put: %v", err)
				}
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 15 {
				r, info, err := store.Get(context.Background(), "atomic/k")
				if err != nil {
					t.Errorf("Get: %v", err)
					return
				}
				data, err := io.ReadAll(r)
				_ = r.Close()
				if err != nil {
					t.Errorf("Read: %v", err)
					return
				}
				if !slices.Contains(versions, string(data)) {
					t.Errorf("Get read %d bytes that are no whole version", len(data))
				}
				if info.Size != int64(len(data)) {
					t.Errorf("Info.Size = %d, read %d bytes", info.Size, len(data))
				}
			}
		})
	}
	wg.Wait()

	rest, err := io.ReadAll(body)
	_ = body.Close()
	if err != nil || string(first)+string(rest) != versions[0] {
		t.Errorf("reader opened before the Puts read %d bytes, %v, want the old object whole", 1+len(rest), err)
	}
	if left := blindTmpEntries(t, root); len(left) != 0 {
		t.Errorf(".tmp holds %v after the Puts", left)
	}
}

type blindChunkReader struct {
	remaining int
}

func (r *blindChunkReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.remaining, 7_001)
	for i := range n {
		p[i] = byte('a' + (r.remaining-i)%26)
	}
	r.remaining -= n
	return n, nil
}

// "a Put reads a body of unknown length" and "Size (the bytes read)".
func TestBlindPutUnknownLengthBody(t *testing.T) {
	t.Parallel()
	store, _ := blindOpen(t)
	const size = 1_000_003
	info, err := store.Put(context.Background(), "big/stream", &blindChunkReader{remaining: size}, objectstore.PutOptions{})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if info.Size != size {
		t.Errorf("Put Size = %d, want %d", info.Size, size)
	}
	want, _ := io.ReadAll(&blindChunkReader{remaining: size})
	if got := blindRead(t, store, "big/stream"); got != string(want) {
		t.Errorf("Get returned %d bytes that differ from the %d written", len(got), size)
	}
}

// "Only the directories further up are checked by os.Root, which follows a link there while it stays
// inside the root." and "A link in the middle of a path is followed only while it stays inside the
// root": a link written with an absolute path to a directory inside the (resolved) root stays inside
// it.
//
// Edited by the fixer (2026-12-01): os.Root refuses an absolute link even when it points inside the
// root ("path escapes from parent"), and the store keeps os.Root, so the corrected doc says a link
// further up is followed only when it is relative and stays inside the root. The test now expects the
// refusal, ErrStorage, as for a link that leads out.
func TestBlindAbsoluteLinkFurtherUpInsideTheRoot(t *testing.T) {
	t.Parallel()
	store, root := blindOpen(t)
	blindPut(t, store, "real/mid/x", "inside")
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "up")); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(root, "up", "mid", "x")); err != nil || !strings.HasSuffix(string(got), "inside") {
		t.Fatalf("the link does not lead to real/: %v", err)
	}
	body, _, err := store.Get(context.Background(), "up/mid/x")
	if body != nil {
		_ = body.Close()
		t.Errorf("Get through an absolute link further up returned a reader, want a refusal")
	}
	if !fault.Is(err, objectstore.ErrStorage) {
		t.Errorf("Get through an absolute in-root link further up = %v, want ErrStorage", err)
	}
}
