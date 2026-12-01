package local_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
)

// errBoom is what a failing body returns: a plain error, never a fault.
var errBoom = errors.New("boom")

// open opens a store over a new directory and closes it when the test ends. It returns the
// directory too, so a test can look at the files and plant others, as plain os calls (tests only).
func open(t *testing.T) (*local.Store, string) {
	t.Helper()
	s, root, _ := openLogged(t)
	return s, root
}

// openLogged is open with the store's JSON log lines collected in the returned buffer.
func openLogged(t *testing.T) (*local.Store, string, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	logs := new(bytes.Buffer)
	return openAt(t, root, logs), root, logs
}

// openAt opens a store over root, logging JSON at debug level into logs.
func openAt(t *testing.T, root string, logs *bytes.Buffer) *local.Store {
	t.Helper()
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s, err := local.Open(local.Config{Root: root}, logger)
	if err != nil {
		t.Fatalf("Open(%q): %v", root, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// mustPut stores content under key and fails the test when it cannot.
func mustPut(t *testing.T, s objectstore.Store, key, content, contentType string) objectstore.Info {
	t.Helper()
	info, err := s.Put(context.Background(), key, strings.NewReader(content), objectstore.PutOptions{ContentType: contentType})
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

// wantFault fails the test unless err is a fault of code whose text starts with the code and exactly
// pairs, in that order ("op=Get key=k"): what is after the first ": " is the cause and is not
// looked at.
func wantFault(t *testing.T, err error, code fault.Code, pairs string) {
	t.Helper()
	if !fault.Is(err, code) {
		t.Fatalf("err = %v, want code %v", err, code)
	}
	want := code.String()
	if pairs != "" {
		want += " " + pairs
	}
	got, _, _ := strings.Cut(err.Error(), ": ")
	if got != want {
		t.Errorf("err text = %q, want it to start with %q", got, want)
	}
}

// onDisk is the path of a stored key's file, for a key whose segments need no escape.
func onDisk(root, rel string) string {
	return filepath.Join(root, filepath.FromSlash(rel))
}

// exists reports whether something is at path, without following a link at its end.
func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return true
	case errors.Is(err, os.ErrNotExist):
		return false
	default:
		t.Fatalf("Lstat(%q): %v", path, err)
		return false
	}
}

// names lists the names in dir.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// mustGet opens key's reader and fails the test when it cannot.
func mustGet(t *testing.T, s objectstore.Store, key string) io.ReadCloser {
	t.Helper()
	rc, _, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	return rc
}

// isCode reports whether err is a fault of code.
func isCode(err error, code fault.Code) bool {
	return err != nil && fault.Is(err, code)
}

// forgeObject writes a well-formed object file at path: the header and bytes of a real Put, made by
// a throwaway store (so the file is at least 512 bytes and parses). A test that plants it where a
// misbehaving store would find it can tell a store that followed a link and served it from one that
// refused: a file too short or too strange fails either way and proves nothing.
func forgeObject(t *testing.T, path string) []byte {
	t.Helper()
	s, dir := open(t)
	mustPut(t, s, "forged", strings.Repeat("forged object ", 50), "text/plain")
	b, err := os.ReadFile(onDisk(dir, "forged"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

// within runs fn and fails the test when it has not returned after d: a call that blocks on a FIFO
// must fail the test, not hang it. After a timeout unblock is called every 10 ms until fn returns, so a
// stuck call ends and the test can report it.
func within(t *testing.T, d time.Duration, unblock func(), fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		for finished := false; !finished; {
			unblock()
			select {
			case <-done:
				finished = true
			case <-time.After(10 * time.Millisecond):
			}
		}
		t.Fatalf("the call was still blocked after %v", d)
	}
}
