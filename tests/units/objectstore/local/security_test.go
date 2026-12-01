package local_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
)

const secretContent = "outside secret"

// jail is a store whose root is base/root, with base/outside beside it holding one file, secret. The
// test ends by checking that outside still holds exactly that file, unchanged.
type jail struct {
	store   *local.Store
	base    string
	root    string
	outside string
}

func newJail(t *testing.T) jail {
	t.Helper()
	// EvalSymlinks: t.TempDir may sit behind a link (/var on macOS), and a test of links should know
	// where it really is.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j := jail{base: base, root: filepath.Join(base, "root"), outside: filepath.Join(base, "outside")}
	for _, dir := range []string{j.root, j.outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(j.outside, "secret"), []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}
	j.store = openAt(t, j.root, new(bytes.Buffer))
	t.Cleanup(func() { j.wantOutsideUntouched(t) })
	return j
}

func (j jail) wantOutsideUntouched(t *testing.T) {
	t.Helper()
	if got := names(t, j.outside); !slices.Equal(got, []string{"secret"}) {
		t.Errorf("outside holds %q, want only secret", got)
	}
	b, err := os.ReadFile(filepath.Join(j.outside, "secret"))
	if err != nil || string(b) != secretContent {
		t.Errorf("outside/secret = %q (error %v), want it unchanged", b, err)
	}
}

func TestLocal_SymlinkPlantedAfterOpen_NothingOutsideTouched(t *testing.T) {
	t.Parallel()
	j := newJail(t)
	ctx := context.Background()

	if err := os.Symlink(j.outside, filepath.Join(j.root, "evil")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(j.root, "evilrel")); err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{"evil", "evilrel"} {
		_, err := j.store.Put(ctx, dir+"/x", strings.NewReader("planted"), objectstore.PutOptions{})
		if !isCode(err, objectstore.ErrStorage) {
			t.Errorf("Put(%s/x) = %v, want ErrStorage", dir, err)
		}
	}
	key := "evil/secret"
	if _, _, err := j.store.Get(ctx, key); !isCode(err, objectstore.ErrStorage) {
		t.Errorf("Get(%q) = %v, want ErrStorage", key, err)
	}
	if _, err := j.store.Stat(ctx, key); !isCode(err, objectstore.ErrStorage) {
		t.Errorf("Stat(%q) = %v, want ErrStorage", key, err)
	}
	if err := j.store.Delete(ctx, key); !isCode(err, objectstore.ErrStorage) {
		t.Errorf("Delete(%q) = %v, want ErrStorage", key, err)
	}

	for _, prefix := range []string{"", "evil/", "evilrel/"} {
		for info, err := range j.store.List(ctx, prefix) {
			if err == nil && strings.Contains(info.Key, "secret") {
				t.Errorf("List(%q) yielded %q, a file outside the root", prefix, info.Key)
			}
		}
	}
}

func TestLocal_SymlinkLastComponent(t *testing.T) {
	t.Parallel()
	j := newJail(t)
	ctx := context.Background()

	if err := os.Symlink(filepath.Join(j.outside, "secret"), filepath.Join(j.root, "k")); err != nil {
		t.Fatal(err)
	}

	_, _, err := j.store.Get(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Get key=k reason=Not an object file")
	_, err = j.store.Stat(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Stat key=k reason=Not an object file")
	err = j.store.Delete(ctx, "k")
	wantFault(t, err, objectstore.ErrStorage, "op=Delete key=k reason=Not an object file")

	// A Put replaces the link itself: the target is not written.
	mustPut(t, j.store, "k", "mine", "")
	if got := readAll(t, mustGet(t, j.store, "k")); got != "mine" {
		t.Errorf("Get(k) = %q, want mine", got)
	}
	if fi, err := os.Lstat(filepath.Join(j.root, "k")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("k after Put: %v (error %v), want a regular file", fi, err)
	}
}

func TestLocal_RootIsSymlink(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	target := filepath.Join(base, "target")
	link := filepath.Join(base, "link")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	s := openAt(t, link, new(bytes.Buffer))
	mustPut(t, s, "dir/k", "through the link", "")
	if got := readAll(t, mustGet(t, s, "dir/k")); got != "through the link" {
		t.Errorf("Get(dir/k) = %q", got)
	}
	if !exists(t, onDisk(target, "dir/k")) {
		t.Errorf("the object is not in the link's target %s", target)
	}
}

func TestLocal_DotDotNeverReachesDisk(t *testing.T) {
	t.Parallel()
	j := newJail(t)
	ctx := context.Background()

	for _, key := range []string{"../x", "a/../../x", "/etc/x", "..", "a/..", `..\x`} {
		_, err := j.store.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{})
		if !isCode(err, objectstore.ErrInvalidKey) {
			t.Errorf("Put(%q) = %v, want ErrInvalidKey", key, err)
		}
		if _, err := j.store.Stat(ctx, key); !isCode(err, objectstore.ErrInvalidKey) {
			t.Errorf("Stat(%q) = %v, want ErrInvalidKey", key, err)
		}
		if err := j.store.Delete(ctx, key); !isCode(err, objectstore.ErrInvalidKey) {
			t.Errorf("Delete(%q) = %v, want ErrInvalidKey", key, err)
		}
	}

	// A prefix is not checked for dots, so List must not let ".." climb either.
	for _, prefix := range []string{"..", "../", "../outside/", "a/../"} {
		for info, err := range j.store.List(ctx, prefix) {
			if err == nil {
				t.Errorf("List(%q) yielded %q, want nothing", prefix, info.Key)
			}
		}
	}

	var found []string
	err := filepath.WalkDir(j.base, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(j.base, path)
		found = append(found, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".", "outside", "outside/secret", "root", "root/.tmp"}
	if !slices.Equal(found, want) {
		t.Errorf("files under base = %q, want %q", found, want)
	}
}
