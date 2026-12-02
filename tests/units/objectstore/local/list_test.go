package local_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.g3deon.com/pkgs/objectstore"
)

// listKeys is the keys List yields for prefix, failing the test on any error.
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

func TestList_SkipsForeignEntries(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	mustPut(t, s, "a", "1", "")
	mustPut(t, s, "dir/b", "22", "")

	if err := os.Symlink(onDisk(root, "a"), filepath.Join(root, "zlink")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(onDisk(root, "dir"), filepath.Join(root, "zdir")); err != nil {
		t.Fatal(err)
	}
	// Well-formed object files under names no key escapes to ("%61" is not the canonical form of "a"): only the name rule can hide them.
	forgeObject(t, filepath.Join(root, ".dotfile"))
	forgeObject(t, filepath.Join(root, "BAD"))
	forgeObject(t, filepath.Join(root, "dir", "%zz"))
	forgeObject(t, filepath.Join(root, "dir", "%61"))
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	forgeObject(t, filepath.Join(root, ".tmp", "stale"))

	got := listKeys(t, s, "")
	if want := []string{"a", "dir/b"}; !slices.Equal(got, want) {
		t.Errorf("List(\"\") = %q, want only the stored keys %q", got, want)
	}
	// ".tmp/" is not a prefix of any key: List must not walk into the store's own directory.
	if got := listKeys(t, s, ".tmp/"); len(got) != 0 {
		t.Errorf("List(\".tmp/\") = %q, want nothing", got)
	}
}

func TestList_EmptyDirectoryYieldsNothing(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	if err := os.MkdirAll(filepath.Join(root, "empty", "deeper"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := listKeys(t, s, ""); len(got) != 0 {
		t.Errorf("List(\"\") = %q, want nothing", got)
	}
	if got := listKeys(t, s, "empty/"); len(got) != 0 {
		t.Errorf("List(\"empty/\") = %q, want nothing", got)
	}
}

func TestList_MissingPrefixDirectory(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	mustPut(t, s, "a/b", "1", "")
	mustPut(t, s, "plain", "1", "")

	// "plain/" is a file where the directory would be: also nothing, and no error.
	for _, prefix := range []string{"nope/", "nope/deeper/", "a/b/", "plain/", "plain/x"} {
		if got := listKeys(t, s, prefix); len(got) != 0 {
			t.Errorf("List(%q) = %q, want nothing", prefix, got)
		}
	}
}

// TestList_OrderIsByDecodedKey: the escaped names sort differently from the keys ("%41" is "A"), so
// the order is the keys' bytes, and a directory sorts as its name and a slash ("a-b" < "a.b" < "a/b").
func TestList_OrderIsByDecodedKey(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	keys := []string{"a/b", "a.b", "a-b", "a_b", "A", "B", "z", "é", "a b", "0", "a%b", "a0"}
	for _, k := range keys {
		mustPut(t, s, k, "x", "")
	}
	want := slices.Clone(keys)
	slices.Sort(want)
	if got := listKeys(t, s, ""); !slices.Equal(got, want) {
		t.Errorf("List(\"\") = %q, want %q", got, want)
	}
}

func TestList_PrefixMatchesBytesOfAPartialSegment(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	for _, k := range []string{"a/b", "a/bc", "a/bd/e", "a/c", "ab", "A/b", "a/B"} {
		mustPut(t, s, k, "x", "")
	}
	tests := []struct {
		givePrefix string
		want       []string
	}{
		{"a/b", []string{"a/b", "a/bc", "a/bd/e"}},
		{"a/bd/", []string{"a/bd/e"}},
		{"a/bd", []string{"a/bd/e"}},
		{"a/", []string{"a/B", "a/b", "a/bc", "a/bd/e", "a/c"}},
		{"a", []string{"a/B", "a/b", "a/bc", "a/bd/e", "a/c", "ab"}},
		{"A", []string{"A/b"}},
		{"a/B", []string{"a/B"}},
		{"", []string{"A/b", "a/B", "a/b", "a/bc", "a/bd/e", "a/c", "ab"}},
	}
	for _, tt := range tests {
		if got := listKeys(t, s, tt.givePrefix); !slices.Equal(got, tt.want) {
			t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.want)
		}
	}
}

func TestList_InfoHasSizeAndModifiedOnly(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	mustPut(t, s, "k", "12345", "text/plain")
	for info, err := range s.List(context.Background(), "") {
		if err != nil {
			t.Fatal(err)
		}
		if info.Key != "k" || info.Size != 5 || info.ContentType != "" || info.ETag != "" {
			t.Errorf("Info = %+v, want key k, size 5, no content type, no ETag", info)
		}
		if info.Modified.IsZero() || info.Modified.Location() != time.UTC || time.Since(info.Modified) > time.Minute {
			t.Errorf("Modified = %v, want a recent UTC time", info.Modified)
		}
	}
}

func TestList_SkipsAFileTooShortForAHeader(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	mustPut(t, s, "good", "x", "")
	if err := os.WriteFile(filepath.Join(root, "short"), []byte("tiny"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := listKeys(t, s, ""); !slices.Equal(got, []string{"good"}) {
		t.Errorf("List(\"\") = %q, want only good (a file under 512 bytes has no size to report)", got)
	}
}

func TestList_AfterCloseIsStorageFault(t *testing.T) {
	t.Parallel()
	s, _ := open(t)
	mustPut(t, s, "k", "x", "")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, err := range s.List(context.Background(), "") {
		n++
		if err == nil {
			t.Fatal("List after Close yielded an item")
		}
		wantFault(t, err, objectstore.ErrStorage, "op=List prefix= reason=Closed")
	}
	if n != 1 {
		t.Errorf("List after Close yielded %d results, want one error", n)
	}
}

func TestOpen_RemovesStaleTempFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tmp := filepath.Join(root, ".tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stale", "fresh"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(tmp, "stale"), old, old); err != nil {
		t.Fatal(err)
	}

	logs := new(bytes.Buffer)
	openAt(t, root, logs)

	if got := names(t, tmp); !slices.Equal(got, []string{"fresh"}) {
		t.Errorf(".tmp holds %q after Open, want only fresh", got)
	}
	var found bool
	for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
		var entry struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
			Count int    `json:"count"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		if entry.Msg == "objectstore.tempFiles.removed" {
			found = true
			if entry.Level != "DEBUG" || entry.Count != 1 {
				t.Errorf("log line = %+v, want a debug line with count 1", entry)
			}
		}
	}
	if !found {
		t.Errorf("no objectstore.tempFiles.removed line in\n%s", logs)
	}
}

// TestList_PrefixNeverFollowsALink: a listing by prefix is the part of the full listing that has the
// prefix, so a link in the prefix's directories hides what is behind it, as it does from List("").
func TestList_PrefixNeverFollowsALink(t *testing.T) {
	t.Parallel()
	s, root := open(t)
	mustPut(t, s, "real/x", "1", "")
	mustPut(t, s, "real/deep/y", "1", "")
	if err := os.Symlink("real", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("deep", filepath.Join(root, "real", "dlnk")); err != nil {
		t.Fatal(err)
	}

	if got, want := listKeys(t, s, ""), []string{"real/deep/y", "real/x"}; !slices.Equal(got, want) {
		t.Errorf("List(\"\") = %q, want %q", got, want)
	}
	for _, prefix := range []string{"lnk/", "lnk/x", "lnk", "lnk/deep/", "real/dlnk/", "real/dlnk/y"} {
		got := listKeys(t, s, prefix)
		if prefix == "lnk" {
			got = nil // a partial name that matches no key; only the link has it
		}
		if len(got) != 0 {
			t.Errorf("List(%q) = %q, want nothing: it goes through a link", prefix, got)
		}
	}
	if got, want := listKeys(t, s, "real/"), []string{"real/deep/y", "real/x"}; !slices.Equal(got, want) {
		t.Errorf("List(\"real/\") = %q, want %q", got, want)
	}
}

// openDescriptors is how many descriptors the process holds (the one the count opens included).
func openDescriptors(t *testing.T) int {
	t.Helper()
	dir, err := os.Open("/dev/fd")
	if err != nil {
		t.Skipf("cannot count descriptors: %v", err)
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1) // names only: ReadDir would lstat the descriptor it reads with
	if err != nil {
		t.Skipf("cannot count descriptors: %v", err)
	}
	return len(names)
}

// A listing holds a directory open only while it still has a subdirectory to open, so a deep chain of
// single-child directories costs one descriptor, not one per level (a key may have 500 levels, and a
// process may be allowed 256 descriptors). It is not parallel: the count is the whole process's, and
// a test without t.Parallel runs before the parallel ones resume.
func TestList_DeepChainHoldsOneDescriptor(t *testing.T) {
	s, _ := open(t)
	const levels = 200
	deep := strings.Repeat("d/", levels) + "leaf"
	mustPut(t, s, deep, "x", "")
	mustPut(t, s, "z", "y", "")
	baseline := openDescriptors(t)

	peak := 0
	var got []string
	for info, err := range s.List(context.Background(), "") {
		if err != nil {
			t.Fatalf("List(\"\"): %v", err)
		}
		peak = max(peak, openDescriptors(t))
		got = append(got, info.Key)
	}

	if want := []string{deep, "z"}; !slices.Equal(got, want) {
		t.Errorf("List(\"\") = %q, want %q", got, want)
	}
	if extra := peak - baseline; extra > 10 {
		t.Errorf("a listing of a %d-level chain held %d more descriptors, want a handful", levels, extra)
	}
}
