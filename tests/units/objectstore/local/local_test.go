package local_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
)

var lowerHex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestOpen_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveSetup func(t *testing.T) (root string)
		wantCode  fault.Code
		wantPairs func(root string) string
	}{
		{
			name:      "missing directory",
			giveSetup: func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope") },
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Does not exist" },
		},
		{
			name: "a file",
			giveSetup: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				return path
			},
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Not a directory" },
		},
		{
			name: "a directory that is not writable",
			giveSetup: func(t *testing.T) string {
				if os.Geteuid() == 0 {
					t.Skip("root can write to any directory")
				}
				dir := filepath.Join(t.TempDir(), "readonly")
				if err := os.Mkdir(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Not writable" },
		},
		{
			name: "a read-only directory that already holds .tmp",
			giveSetup: func(t *testing.T) string {
				if os.Geteuid() == 0 {
					t.Skip("root can write to any directory")
				}
				dir := filepath.Join(t.TempDir(), "readonly")
				if err := os.MkdirAll(filepath.Join(dir, ".tmp"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
				return dir
			},
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Not writable" },
		},
		{
			name: ".tmp is a file",
			giveSetup: func(t *testing.T) string {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, ".tmp"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Temporary directory is not a directory" },
		},
		{
			name: ".tmp is a link to a directory",
			giveSetup: func(t *testing.T) string {
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "users"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("users", filepath.Join(dir, ".tmp")); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			wantCode:  objectstore.ErrOpen,
			wantPairs: func(root string) string { return "root=" + root + " reason=Temporary directory is not a directory" },
		},
		{
			name:      "empty root",
			giveSetup: func(*testing.T) string { return "" },
			wantCode:  objectstore.ErrInvalidConfig,
			wantPairs: func(string) string { return "setting=Root reason=Empty" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tt.giveSetup(t)
			s, err := local.Open(local.Config{Root: root}, slog.New(slog.DiscardHandler))
			if err == nil {
				_ = s.Close()
				t.Fatal("Open succeeded, want a refusal")
			}
			if s != nil {
				t.Errorf("Open returned a store with its error: %v", s)
			}
			wantFault(t, err, tt.wantCode, tt.wantPairs(root))
		})
	}
}

func TestOpen_NilLoggerPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("Open with a nil logger did not panic")
		}
	}()
	_, _ = local.Open(local.Config{Root: t.TempDir()}, nil)
}

func TestOpen_LogsOpened(t *testing.T) {
	t.Parallel()
	_, root, logs := openLogged(t)

	var line struct {
		Level  string `json:"level"`
		Msg    string `json:"msg"`
		Driver string `json:"driver"`
		Root   string `json:"root"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &line); err != nil {
		t.Fatalf("the log is not one JSON line: %v\n%s", err, logs)
	}
	if line.Msg != "objectstore.opened" || line.Level != "INFO" || line.Driver != "local" {
		t.Errorf("log line = %+v, want info objectstore.opened with driver local", line)
	}
	if line.Root != root || !filepath.IsAbs(line.Root) {
		t.Errorf("log root = %q, want the absolute %q", line.Root, root)
	}
}

func TestPutGetStat_RoundTrip(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()

	putInfo := mustPut(t, s, "docs/a.txt", "hello", "text/plain; charset=utf-8")
	if putInfo.Key != "docs/a.txt" || putInfo.Size != 5 || putInfo.ContentType != "text/plain; charset=utf-8" {
		t.Errorf("Put info = %+v, want key docs/a.txt, size 5, type text/plain; charset=utf-8", putInfo)
	}
	if !lowerHex32.MatchString(putInfo.ETag) {
		t.Errorf("Put ETag = %q, want 32 lowercase hex digits", putInfo.ETag)
	}
	if !putInfo.Modified.IsZero() {
		t.Errorf("Put Modified = %v, want zero", putInfo.Modified)
	}

	statInfo, err := s.Stat(ctx, "docs/a.txt")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	rc, getInfo, err := s.Get(ctx, "docs/a.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "hello" {
		t.Errorf("Get bytes = %q, want hello", got)
	}
	if statInfo != getInfo {
		t.Errorf("Stat info %+v differs from Get info %+v", statInfo, getInfo)
	}
	want := putInfo
	want.Modified = statInfo.Modified
	if statInfo != want {
		t.Errorf("Stat info = %+v, want Put's info %+v with a Modified", statInfo, want)
	}
	if statInfo.Modified.Location() != time.UTC || time.Since(statInfo.Modified) > time.Minute {
		t.Errorf("Modified = %v, want a recent UTC time", statInfo.Modified)
	}
}

func TestPut_DefaultContentTypeAndReplace(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()

	first := mustPut(t, s, "k", "one", "")
	if first.ContentType != objectstore.DefaultContentType {
		t.Errorf("content type = %q, want the default", first.ContentType)
	}
	second := mustPut(t, s, "k", "second", "text/plain")
	if second.ETag == first.ETag {
		t.Errorf("the ETag %q did not change when the content did", second.ETag)
	}
	info, err := s.Stat(ctx, "k")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Size != 6 || info.ContentType != "text/plain" || info.ETag != second.ETag {
		t.Errorf("Stat after the replacement = %+v, want size 6, text/plain and Put's ETag", info)
	}
}

func TestPut_EmptyBody(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	info := mustPut(t, s, "empty", "", "")
	if info.Size != 0 {
		t.Errorf("Size = %d, want 0", info.Size)
	}
	rc, _, err := s.Get(context.Background(), "empty")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "" {
		t.Errorf("bytes = %q, want none", got)
	}
}

func TestMissing_IsNotFound(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// "file/child" has a file where a directory should be: still nothing there.
	for _, key := range []string{"nope", "dir/nope", "file/child"} {
		rc, info, err := s.Get(ctx, key)
		wantFault(t, err, objectstore.ErrNotFound, "key="+key)
		if rc != nil || info != (objectstore.Info{}) {
			t.Errorf("Get(%q) returned %v and %+v with an error, want nil and the zero Info", key, rc, info)
		}
		_, err = s.Stat(ctx, key)
		wantFault(t, err, objectstore.ErrNotFound, "key="+key)
		if err := s.Delete(ctx, key); err != nil {
			t.Errorf("Delete(%q) of a missing key = %v, want nil", key, err)
		}
	}
}

func TestNames_OnDisk(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveKey  string
		wantPath string
	}{
		{"readable keys stay", "users/123/avatar.png", "users/123/avatar.png"},
		{"uppercase", "A", "%41"},
		{"space", "a b", "a%20b"},
		{"leading dot", ".hidden", "%2ehidden"},
		{"leading dot in a directory", "x/.y", "x/%2ey"},
		{"non-ASCII, every byte", "é", "%c3%a9"},
		{"percent", "%", "%25"},
		{"inner dot", "a.b", "a.b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, root := open(t)
			mustPut(t, s, tt.giveKey, "content", "")

			info, err := os.Lstat(onDisk(root, tt.wantPath))
			if err != nil {
				t.Fatalf("no file at %q for the key %q: %v", tt.wantPath, tt.giveKey, err)
			}
			if !info.Mode().IsRegular() {
				t.Errorf("%q is %v, want a regular file", tt.wantPath, info.Mode())
			}
			rc, _, err := s.Get(context.Background(), tt.giveKey)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if got := readAll(t, rc); got != "content" {
				t.Errorf("Get bytes = %q, want content", got)
			}
		})
	}
}

func TestNames_SegmentTooLongForADirectory(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()

	accepted := []string{strings.Repeat("k", 255), strings.Repeat("K", 85)}
	for _, key := range accepted {
		mustPut(t, s, key, "x", "")
		if _, err := s.Stat(ctx, key); err != nil {
			t.Errorf("Stat of a key of %d segment bytes, escaped to at most 255: %v", len(key), err)
		}
	}

	// 86 capitals escape to 258 bytes, 255 to 765: valid keys, but not ones a directory can name.
	const pairs = "argument=key reason=Segment too long for a directory"
	for _, refused := range []string{strings.Repeat("K", 86), strings.Repeat("K", 255)} {
		refuseEverywhere(t, s, refused, pairs)
	}
}

func refuseEverywhere(t *testing.T, s *local.Store, refused, pairs string) {
	t.Helper()
	ctx := context.Background()
	calls := map[string]func() error{
		"Put": func() error {
			_, err := s.Put(ctx, refused, strings.NewReader("x"), objectstore.PutOptions{})
			return err
		},
		"Get": func() error {
			rc, _, err := s.Get(ctx, refused)
			if rc != nil {
				rc.Close()
			}
			return err
		},
		"Stat":   func() error { _, err := s.Stat(ctx, refused); return err },
		"Delete": func() error { return s.Delete(ctx, refused) },
	}
	for name, call := range calls {
		err := call()
		wantFault(t, err, objectstore.ErrInvalidKey, pairs)
		if strings.Contains(err.Error(), refused) {
			t.Errorf("%s: the error text holds the refused key: %v", name, err)
		}
	}
}

func TestHeader_Format(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	info := mustPut(t, s, "k", "hello", "text/plain")

	file, err := os.ReadFile(filepath.Join(root, "k"))
	if err != nil {
		t.Fatal(err)
	}
	if len(file) != 512+len("hello") {
		t.Fatalf("file is %d bytes, want 512 + 5", len(file))
	}
	wantHead := "objectstore/local 1\n" + info.ETag + "\ntext/plain\n"
	if !strings.HasPrefix(string(file), wantHead) {
		t.Errorf("file starts with %q, want %q", file[:len(wantHead)], wantHead)
	}
	if padding := file[len(wantHead):512]; strings.Trim(string(padding), "\n") != "" {
		t.Errorf("the header's padding holds more than newlines: %q", padding)
	}
	if got := string(file[512:]); got != "hello" {
		t.Errorf("bytes after the header = %q, want hello", got)
	}
}

func TestHeader_Corrupt(t *testing.T) {
	t.Parallel()
	etag := strings.Repeat("a", 32)
	pad := func(head string) string { return head + strings.Repeat("\n", 512-len(head)) }
	tests := []struct {
		name     string
		giveFile string
	}{
		{"under 512 bytes", strings.Repeat("x", 100)},
		{"empty", ""},
		{"wrong first line", pad("objectstore/local 2\n"+etag+"\ntext/plain\n") + "bytes"},
		{"ETag not hex", pad("objectstore/local 1\n"+strings.Repeat("z", 32)+"\ntext/plain\n") + "bytes"},
		{"ETag in capitals", pad("objectstore/local 1\n"+strings.Repeat("A", 32)+"\ntext/plain\n") + "bytes"},
		{"ETag too short", pad("objectstore/local 1\n"+strings.Repeat("a", 31)+"\ntext/plain\n") + "bytes"},
		{"no content type", pad("objectstore/local 1\n"+etag+"\n") + "bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, root := open(t)
			if err := os.WriteFile(filepath.Join(root, "k"), []byte(tt.giveFile), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()

			_, err := s.Stat(ctx, "k")
			wantFault(t, err, objectstore.ErrStorage, "op=Stat key=k reason=Corrupt object file")
			rc, _, err := s.Get(ctx, "k")
			wantFault(t, err, objectstore.ErrStorage, "op=Get key=k reason=Corrupt object file")
			if rc != nil {
				t.Errorf("Get returned a reader with an error")
			}
		})
	}
}

func TestPut_Permissions(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	mustPut(t, s, "a/b/c", "x", "")

	file, err := os.Lstat(onDisk(root, "a/b/c"))
	if err != nil {
		t.Fatal(err)
	}
	if extra := file.Mode().Perm() &^ 0o600; extra != 0 {
		t.Errorf("file mode %v grants %v beyond 0600", file.Mode().Perm(), extra)
	}
	for _, dir := range []string{"a", "a/b", ".tmp"} {
		info, err := os.Lstat(onDisk(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		if extra := info.Mode().Perm() &^ 0o700; extra != 0 {
			t.Errorf("directory %q mode %v grants %v beyond 0700", dir, info.Mode().Perm(), extra)
		}
	}
}

func TestPut_NoTempLeftBehind(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	tmp := filepath.Join(root, ".tmp")

	mustPut(t, s, "ok", "fine", "")
	if left := names(t, tmp); len(left) != 0 {
		t.Errorf(".tmp after a successful Put holds %v", left)
	}

	body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errBoom))
	if _, err := s.Put(context.Background(), "failed", body, objectstore.PutOptions{}); err == nil {
		t.Fatal("Put with a failing body succeeded")
	}
	if left := names(t, tmp); len(left) != 0 {
		t.Errorf(".tmp after a failed Put holds %v", left)
	}

	canceled, cancel := context.WithCancel(context.Background())
	reads := 0
	endsMidCopy := readerFunc(func(p []byte) (int, error) {
		reads++
		if reads == 2 {
			cancel()
		}
		p[0] = 'x'
		return 1, nil
	})
	if _, err := s.Put(canceled, "canceled", endsMidCopy, objectstore.PutOptions{}); !fault.Is(err, objectstore.ErrCanceled) {
		t.Fatalf("Put canceled during the copy: err = %v, want ErrCanceled", err)
	}
	if left := names(t, tmp); len(left) != 0 {
		t.Errorf(".tmp after a canceled Put holds %v", left)
	}
	for _, key := range []string{"failed", "canceled"} {
		if _, err := s.Stat(context.Background(), key); !fault.Is(err, objectstore.ErrNotFound) {
			t.Errorf("Stat(%q) after the failed Put = %v, want ErrNotFound", key, err)
		}
	}
}

type readerFunc func(p []byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestPut_FailureKeepsTheOldObject(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()
	mustPut(t, s, "k", "old", "text/plain")

	body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errBoom))
	_, err := s.Put(ctx, "k", body, objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrBodyRead, "key=k")
	if !errors.Is(err, errBoom) {
		t.Errorf("err = %v, want it to wrap the body's error", err)
	}

	rc, info, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "old" || info.ContentType != "text/plain" {
		t.Errorf("after a failed Put the key holds %q (%s), want old (text/plain)", got, info.ContentType)
	}
}

func TestPut_KeyConflict(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	const conflict = "The key is a parent or a child of another key"

	t.Run("a file is where a directory must be", func(t *testing.T) {
		t.Parallel()
		s, _ := open(t)
		mustPut(t, s, "a", "file", "")
		_, err := s.Put(ctx, "a/b", strings.NewReader("x"), objectstore.PutOptions{})
		wantFault(t, err, objectstore.ErrKeyConflict, "key=a/b")
		if !strings.Contains(err.Error(), conflict) {
			t.Errorf("err = %v", err)
		}
		rc, _, err := s.Get(ctx, "a")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := readAll(t, rc); got != "file" {
			t.Errorf("a holds %q after the refused Put, want file", got)
		}
	})
	t.Run("a directory is where the file must be", func(t *testing.T) {
		t.Parallel()
		s, root := open(t)
		mustPut(t, s, "a/b", "child", "")
		_, err := s.Put(ctx, "a", strings.NewReader("x"), objectstore.PutOptions{})
		wantFault(t, err, objectstore.ErrKeyConflict, "key=a")
		rc, _, err := s.Get(ctx, "a/b")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := readAll(t, rc); got != "child" {
			t.Errorf("a/b holds %q after the refused Put, want child", got)
		}
		if left := names(t, filepath.Join(root, ".tmp")); len(left) != 0 {
			t.Errorf(".tmp after the refused Put holds %v", left)
		}
	})
	t.Run("a directory holding only empty directories is a conflict", func(t *testing.T) {
		t.Parallel()
		s, root := open(t)
		if err := os.MkdirAll(filepath.Join(root, "e", "f"), 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := s.Put(ctx, "e", strings.NewReader("x"), objectstore.PutOptions{})
		wantFault(t, err, objectstore.ErrKeyConflict, "key=e")
		if !exists(t, onDisk(root, "e/f")) {
			t.Error("the refused Put removed e/f")
		}
		if left := names(t, filepath.Join(root, ".tmp")); len(left) != 0 {
			t.Errorf(".tmp after the refused Put holds %v", left)
		}
	})
	t.Run("an empty directory is not a key", func(t *testing.T) {
		t.Parallel()
		if err := os.Mkdir(filepath.Join(root, "e"), 0o700); err != nil {
			t.Fatal(err)
		}
		mustPut(t, s, "e", "now a file", "")
		rc, _, err := s.Get(ctx, "e")
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got := readAll(t, rc); got != "now a file" {
			t.Errorf("e holds %q, want now a file", got)
		}
	})
}

func TestDelete_RemovesEmptyParents(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	mustPut(t, s, "a/b/c", "1", "")
	mustPut(t, s, "a/d", "2", "")

	if err := s.Delete(ctx, "a/b/c"); err != nil {
		t.Fatalf("Delete a/b/c: %v", err)
	}
	if exists(t, onDisk(root, "a/b")) {
		t.Error("the empty directory a/b is still there")
	}
	if !exists(t, onDisk(root, "a/d")) {
		t.Error("a/d is gone, and a still holds it")
	}

	if err := s.Delete(ctx, "a/d"); err != nil {
		t.Fatalf("Delete a/d: %v", err)
	}
	if exists(t, onDisk(root, "a")) {
		t.Error("the empty directory a is still there")
	}
	for _, keep := range []string{"", ".tmp"} {
		if !exists(t, onDisk(root, keep)) {
			t.Errorf("%q was removed with the empty parents", keep)
		}
	}
	if err := s.Delete(ctx, "a/d"); err != nil {
		t.Errorf("Delete of a deleted key = %v, want nil", err)
	}
}

func TestDelete_DirectoryIsNotAnObject(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	mustPut(t, s, "a/b", "x", "")

	if err := s.Delete(ctx, "a"); err != nil {
		t.Errorf("Delete of a directory = %v, want nil", err)
	}
	if !exists(t, onDisk(root, "a/b")) {
		t.Error("deleting the directory a removed a/b")
	}
	_, _, err := s.Get(ctx, "a")
	wantFault(t, err, objectstore.ErrNotFound, "key=a")
	_, err = s.Stat(ctx, "a")
	wantFault(t, err, objectstore.ErrNotFound, "key=a")
}

func TestClose_ThenCallsFail(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()
	mustPut(t, s, "k", "x", "")
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err := s.Stat(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Stat key=k reason=Closed")
	_, _, err = s.Get(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Get key=k reason=Closed")
	_, err = s.Put(ctx, "k", strings.NewReader("y"), objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrStorage, "op=Put key=k reason=Closed")
	err = s.Delete(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Delete key=k reason=Closed")
}

func TestPut_DeepKey(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	key := strings.Repeat("abc/", 255) + "abcd"
	if len(key) != objectstore.MaxKeyBytes {
		t.Fatalf("test key is %d bytes, want %d", len(key), objectstore.MaxKeyBytes)
	}

	mustPut(t, s, key, "deep", "")
	rc, _, err := s.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "deep" {
		t.Errorf("bytes = %q, want deep", got)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if left := names(t, root); len(left) != 1 || left[0] != ".tmp" {
		t.Errorf("after the Delete the root holds %v, want only .tmp (every empty parent removed)", left)
	}
}

func TestCalls_ValidateBeforeTheContext(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	body := func() io.Reader { return strings.NewReader("x") }

	_, err := s.Put(canceled, "/bad", body(), objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrInvalidKey, "argument=key reason=Leading slash")
	_, err = s.Put(canceled, "k", body(), objectstore.PutOptions{ContentType: "nonsense"})
	wantFault(t, err, objectstore.ErrInvalidContentType, "reason=Not a media type")
	_, err = s.Put(canceled, strings.Repeat("K", 86), body(), objectstore.PutOptions{ContentType: "nonsense"})
	wantFault(t, err, objectstore.ErrInvalidKey, "argument=key reason=Segment too long for a directory")
	_, _, err = s.Get(canceled, "/bad")
	wantFault(t, err, objectstore.ErrInvalidKey, "argument=key reason=Leading slash")
	_, err = s.Stat(canceled, "/bad")
	wantFault(t, err, objectstore.ErrInvalidKey, "argument=key reason=Leading slash")
	err = s.Delete(canceled, "/bad")
	wantFault(t, err, objectstore.ErrInvalidKey, "argument=key reason=Leading slash")

	_, err = s.Put(canceled, "k", body(), objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrCanceled, "op=Put key=k")
	_, _, err = s.Get(canceled, "k")
	wantFault(t, err, objectstore.ErrCanceled, "op=Get key=k")
	_, err = s.Stat(canceled, "k")
	wantFault(t, err, objectstore.ErrCanceled, "op=Stat key=k")
	err = s.Delete(canceled, "k")
	wantFault(t, err, objectstore.ErrCanceled, "op=Delete key=k")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
}

func TestPut_ContextWinsOverTheBodyError(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx, cancel := context.WithCancel(context.Background())
	mustPut(t, s, "k", "old", "")

	// A body bound to the caller's context fails with its own error when the context ends.
	body := readerFunc(func(p []byte) (int, error) {
		cancel()
		return 0, errBoom
	})
	_, err := s.Put(ctx, "k", body, objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrCanceled, "op=Put key=k")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}

	expired, cancelExpired := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelExpired()
	_, err = s.Put(expired, "k", readerFunc(func(p []byte) (int, error) {
		<-expired.Done()
		return 0, errBoom
	}), objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrTimeout, "op=Put key=k")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap context.DeadlineExceeded", err)
	}

	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got := readAll(t, rc); got != "old" {
		t.Errorf("k holds %q, want old", got)
	}
	if left := names(t, filepath.Join(root, ".tmp")); len(left) != 0 {
		t.Errorf(".tmp holds %v", left)
	}
}

func TestPut_EndlessBodyHitsTheDeadline(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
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
		wantFault(t, err, objectstore.ErrTimeout, "op=Put key=k")
	case <-time.After(10 * time.Second):
		t.Fatal("a body that never ends held the Put past its deadline")
	}
	if _, err := s.Stat(context.Background(), "k"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat after the timed out Put = %v, want ErrNotFound", err)
	}
}

func TestGet_ReaderStaysBoundToTheContext(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	mustPut(t, s, "k", strings.Repeat("x", 100), "")

	ctx, cancel := context.WithCancel(context.Background())
	rc, _, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()
	buf := make([]byte, 10)
	if _, err := rc.Read(buf); err != nil {
		t.Fatalf("Read before cancel: %v", err)
	}
	cancel()
	_, err = rc.Read(buf)
	wantFault(t, err, objectstore.ErrCanceled, "op=Read key=k")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want it to wrap context.Canceled", err)
	}
}

func TestGet_ReaderReturnsEOFUnchanged(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	mustPut(t, s, "k", "abc", "")
	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	defer rc.Close()
	if err := iotest.TestReader(rc, []byte("abc")); err != nil {
		t.Errorf("the reader misbehaves: %v", err)
	}
	if _, err := rc.Read(make([]byte, 1)); err != io.EOF { //nolint:errorlint // io.EOF must come back unchanged, not wrapped
		t.Errorf("Read at the end = %v, want io.EOF itself", err)
	}
}

// TestPut_ConcurrentWithDelete drives the retry of MkdirAll and Rename: a Delete removes the
// directory a Put just made, and the Put must still land.
func TestPut_ConcurrentWithDelete(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()
	const rounds = 60

	var wg sync.WaitGroup
	errs := make(chan error, 8*rounds)
	for range 4 {
		wg.Go(func() {
			for range rounds {
				if _, err := s.Put(ctx, "a/b/c", strings.NewReader("x"), objectstore.PutOptions{}); err != nil {
					errs <- err
				}
			}
		})
		wg.Go(func() {
			for range rounds {
				if err := s.Delete(ctx, "a/b/c"); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a call failed while Put and Delete raced: %v", err)
	}
}

func TestErrors_NeverHoldBodyBytes(t *testing.T) {
	t.Parallel()
	s, _, logs := openLogged(t)
	const secret = "TOP-SECRET-BYTES"
	body := io.MultiReader(strings.NewReader(secret), iotest.ErrReader(errBoom))
	_, err := s.Put(context.Background(), "k", body, objectstore.PutOptions{})
	if err == nil {
		t.Fatal("Put with a failing body succeeded")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
		t.Errorf("object bytes leaked into the error or the log: %v / %s", err, logs)
	}
}

func TestCalls_LogNothingPerCall(t *testing.T) {
	t.Parallel()
	s, _, logs := openLogged(t)
	ctx := context.Background()
	opened := logs.String()

	// A directory Sync or a cleanup that failed is only logged, so a green run must leave no line.
	mustPut(t, s, "a/b/c", "x", "")
	mustPut(t, s, "a/b/c", "y", "")
	if _, err := s.Stat(ctx, "a/b/c"); err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if err := s.Delete(ctx, "a/b/c"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := logs.String(); got != opened {
		t.Errorf("calls that succeeded logged %q, want nothing beyond the opened line", strings.TrimPrefix(got, opened))
	}
}

// TestOpen_TempLinkIsNotFollowed: a .tmp that links to a key directory must neither be cleaned (the
// stale files in it are objects) nor become where Puts write.
func TestOpen_TempLinkIsNotFollowed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	users := filepath.Join(dir, "users")
	if err := os.Mkdir(users, 0o700); err != nil {
		t.Fatal(err)
	}
	avatar := filepath.Join(users, "avatar")
	forgeObject(t, avatar)
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(avatar, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("users", filepath.Join(dir, ".tmp")); err != nil {
		t.Fatal(err)
	}

	s, err := local.Open(local.Config{Root: dir}, slog.New(slog.DiscardHandler))
	if err == nil {
		_ = s.Close()
		t.Fatal("Open succeeded over a .tmp that is a link")
	}
	if !exists(t, avatar) {
		t.Error("Open deleted an old object through the .tmp link")
	}
}

// TestPut_ParentRacesDeleteOfChild: Put(a) meets the directory a that Delete(a/b) is about to remove.
// The only error a Put may return is the conflict, and a Put that succeeded left its object: Delete's
// cleanup of the parent never removes a file.
func TestPut_ParentRacesDeleteOfChild(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()
	const rounds = 300

	for round := range rounds {
		parent := fmt.Sprintf("r%d/a", round)
		mustPut(t, s, parent+"/b", "x", "")
		mustPut(t, s, parent+"/c", "x", "")

		var wg sync.WaitGroup
		errs := make(chan error, 8)
		wg.Go(func() {
			for _, child := range []string{"/b", "/c"} {
				if err := s.Delete(ctx, parent+child); err != nil {
					errs <- err
				}
			}
		})
		wg.Go(func() {
			if err := s.Delete(ctx, parent+"/c"); err != nil {
				errs <- err
			}
		})
		wg.Go(func() {
			for {
				_, err := s.Put(ctx, parent, strings.NewReader("parent"), objectstore.PutOptions{})
				if err == nil {
					return
				}
				if !isCode(err, objectstore.ErrKeyConflict) {
					errs <- err
					return
				}
				runtime.Gosched()
			}
		})
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d: a call failed that may only conflict: %v", round, err)
		}
		info, err := s.Stat(ctx, parent)
		if err != nil {
			t.Fatalf("round %d: Put(%s) succeeded and Stat then says %v: a Delete removed its object", round, parent, err)
		}
		if info.Size != int64(len("parent")) {
			t.Fatalf("round %d: Stat(%s).Size = %d", round, parent, info.Size)
		}
	}
}

// TestGet_LinkInsideTheRootIsNotAnObject: a link is never an object, even one that stays inside the
// root and leads to a valid object.
func TestGet_LinkInsideTheRootIsNotAnObject(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	mustPut(t, s, "real", "content", "")
	if err := os.Symlink("real", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}

	rc, _, err := s.Get(ctx, "lnk")
	if rc != nil {
		_ = rc.Close()
	}
	wantFault(t, err, objectstore.ErrStorage, "op=Get key=lnk reason=Not an object file")
	_, err = s.Stat(ctx, "lnk")
	wantFault(t, err, objectstore.ErrStorage, "op=Stat key=lnk reason=Not an object file")
}

// TestFIFO_NeverBlocks: a FIFO planted in the root is no object and no directory, and no call may
// wait for a writer to open it.
func TestFIFO_NeverBlocks(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	fifo := filepath.Join(root, "f")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// A reader's open of a FIFO ends when a writer opens it: this frees a call that blocked.
	unblock := func() {
		if f, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
			_ = f.Close()
		}
	}

	within(t, 3*time.Second, unblock, func() {
		rc, _, err := s.Get(ctx, "f")
		if rc != nil {
			_ = rc.Close()
		}
		wantFault(t, err, objectstore.ErrStorage, "op=Get key=f reason=Not an object file")
		_, err = s.Stat(ctx, "f")
		wantFault(t, err, objectstore.ErrStorage, "op=Stat key=f reason=Not an object file")
		for _, prefix := range []string{"f/", "f/x", "f"} {
			for info, err := range s.List(ctx, prefix) {
				t.Errorf("List(%q) yielded (%q, %v), want nothing", prefix, info.Key, err)
			}
		}
	})
}

// TestLinkToDirectory_IsNotADirectory: a link inside the root to a directory inside the root is
// refused where a directory is expected (the one that holds the key's file): the object behind it is
// neither served nor removed through it, and a listing skips it.
func TestLinkToDirectory_IsNotADirectory(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	mustPut(t, s, "real/x", "content", "")
	if err := os.Symlink("real", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}

	rc, _, err := s.Get(ctx, "lnk/x")
	if rc != nil {
		_ = rc.Close()
	}
	wantFault(t, err, objectstore.ErrStorage, "op=Get key=lnk/x reason=Not an object file")
	_, err = s.Stat(ctx, "lnk/x")
	wantFault(t, err, objectstore.ErrStorage, "op=Stat key=lnk/x reason=Not an object file")
	if err := s.Delete(ctx, "lnk/x"); !isCode(err, objectstore.ErrStorage) {
		t.Errorf("Delete(lnk/x) = %v, want ErrStorage", err)
	}
	if !exists(t, onDisk(root, "real/x")) {
		t.Error("Delete(lnk/x) removed real/x through the link")
	}
	for _, prefix := range []string{"", "lnk/", "lnk/x"} {
		for info, err := range s.List(ctx, prefix) {
			if err != nil || !strings.HasPrefix(info.Key, "real/") {
				t.Errorf("List(%q) yielded (%q, %v), want only real/x", prefix, info.Key, err)
			}
		}
	}
}

// TestPut_LinkInPath_Refused: a link anywhere in the directories of a key (the one that holds the
// file, or one further up) is refused by Put, as Get, Stat and Delete refuse it: nothing is written
// through it, not even a directory made on the other side, and no temporary file is left.
func TestPut_LinkInPath_Refused(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	ctx := context.Background()
	mustPut(t, s, "real/x", "content", "")
	if err := os.Symlink("real", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}
	mustPut(t, s, "deep/ok", "content", "")
	if err := os.Symlink("../real", filepath.Join(root, "deep", "lnk2")); err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{
		"lnk/new",     // the link holds the file
		"lnk/x",       // ... over an object that is there
		"lnk/sub/new", // the link is a middle component, the rest does not exist behind it
		"lnk/a/b/c/d", // ... and a deeper path
		"deep/lnk2/y", // the link is below a real directory
		"deep/lnk2/s/y",
	} {
		_, err := s.Put(ctx, key, strings.NewReader("through the link"), objectstore.PutOptions{})
		wantFault(t, err, objectstore.ErrStorage, "op=Put key="+key+" reason=Not an object file")
	}

	if got := names(t, filepath.Join(root, "real")); !slices.Equal(got, []string{"x"}) {
		t.Errorf("real holds %q after the refused Puts, want only x", got)
	}
	if got := readAll(t, mustGet(t, s, "real/x")); got != "content" {
		t.Errorf("real/x = %q after the refused Puts, want content", got)
	}
	if got := names(t, filepath.Join(root, "deep")); !slices.Equal(got, []string{"lnk2", "ok"}) {
		t.Errorf("deep holds %q after the refused Puts, want lnk2 and ok", got)
	}
	if left := names(t, filepath.Join(root, ".tmp")); len(left) != 0 {
		t.Errorf(".tmp after the refused Puts holds %v", left)
	}
}

// TestDelete_RacesPutOfChild: Delete(a) while another Delete removes the file and a Put of a/b makes
// a a directory. The key is absent whichever happens first, so Delete is nil, never an ErrStorage
// for the directory that took the file's place.
func TestDelete_RacesPutOfChild(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	ctx := context.Background()
	const rounds = 400

	for round := range rounds {
		key := fmt.Sprintf("r%d/a", round)
		mustPut(t, s, key, "x", "")

		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for range 2 {
			wg.Go(func() {
				if err := s.Delete(ctx, key); err != nil {
					errs <- err
				}
			})
		}
		wg.Go(func() {
			for {
				_, err := s.Put(ctx, key+"/b", strings.NewReader("child"), objectstore.PutOptions{})
				if err == nil {
					return
				}
				if !isCode(err, objectstore.ErrKeyConflict) {
					errs <- err
					return
				}
				runtime.Gosched()
			}
		})
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d: a Delete of an absent or replaced key failed: %v", round, err)
		}
	}
}

// TestUnixSocket_IsNotAnObject: a socket in the root cannot be opened, and a call that names it
// says so in the documented way instead of a bare storage error.
func TestUnixSocket_IsNotAnObject(t *testing.T) {
	t.Parallel()
	// A socket's path is limited to about a hundred bytes (104 on macOS): t.TempDir is too long.
	root, err := os.MkdirTemp("/tmp", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	s := openAt(t, root, new(bytes.Buffer))
	ln, err := net.Listen("unix", filepath.Join(root, "sock"))
	if err != nil {
		t.Skipf("no unix socket here: %v", err)
	}
	defer ln.Close()
	ctx := context.Background()

	rc, _, err := s.Get(ctx, "sock")
	if rc != nil {
		_ = rc.Close()
	}
	wantFault(t, err, objectstore.ErrStorage, "op=Get key=sock reason=Not an object file")
	_, err = s.Stat(ctx, "sock")
	wantFault(t, err, objectstore.ErrStorage, "op=Stat key=sock reason=Not an object file")
	err = s.Delete(ctx, "sock")
	wantFault(t, err, objectstore.ErrStorage, "op=Delete key=sock reason=Not an object file")
	for info, err := range s.List(ctx, "") {
		t.Errorf("List yielded (%q, %v), want nothing", info.Key, err)
	}
}

// TestOpen_RemovesLeftoverProbes: a crash between the writability probe's rename and its removal
// leaves .probe-<hex> in the root; Open removes the old ones, and only regular files: a recent one
// (another process may be inside its Open), a link and what it leads to stay.
func TestOpen_RemovesLeftoverProbes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := time.Now().Add(-2 * time.Hour)
	plant := func(name string, aged bool) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("probe"), 0o600); err != nil {
			t.Fatal(err)
		}
		if aged {
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	stale := plant(".probe-0123", true)
	recent := plant(".probe-4567", false)
	other := plant(".other", true) // not a probe: not ours to remove
	victim := plant("victim", true)
	link := filepath.Join(dir, ".probe-link")
	if err := os.Symlink("victim", link); err != nil {
		t.Fatal(err)
	}

	logs := new(bytes.Buffer)
	openAt(t, dir, logs)

	if exists(t, stale) {
		t.Error("an old .probe-* file is still there after Open")
	}
	for name, p := range map[string]string{"a recent probe": recent, "a file that is no probe": other, "the link's target": victim, "the link": link} {
		if !exists(t, p) {
			t.Errorf("Open removed %s", name)
		}
	}
	if !strings.Contains(logs.String(), `"objectstore.tempFiles.removed"`) {
		t.Errorf("no objectstore.tempFiles.removed line in\n%s", logs)
	}
}
