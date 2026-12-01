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
