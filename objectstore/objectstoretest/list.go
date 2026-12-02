package objectstoretest

import (
	"bytes"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/objectstore"
)

func (s *suite) list(t *testing.T) {
	s.run(t, "Order", listOrder)
	s.run(t, "Prefix", listPrefix)
	s.run(t, "Break", listBreak)
	s.run(t, "DeleteWhileListing", listDeleteWhileListing)
	if s.opts.ManyObjects > 0 {
		s.run(t, "Many", func(t *testing.T, store objectstore.Store) { listMany(t, store, s.opts.ManyObjects) })
	} else {
		t.Run("Many", func(t *testing.T) { t.Skip("Options.ManyObjects is 0") })
	}
}

func listOrder(t *testing.T, store objectstore.Store) {
	// None is a parent of another. Byte order: B, a-b, a.b, a/b, b, "c d", ~, é.
	keys := []string{"b", "a-b", "a.b", "a/b", "c d", "B", "~", "é"}
	want := []string{"B", "a-b", "a.b", "a/b", "b", "c d", "~", "é"}
	sizes := map[string]int64{}
	before := time.Now()
	for i, key := range keys {
		put(t, store, key, content(i, i+1), "text/plain")
		sizes[key] = int64(i + 1)
	}
	after := time.Now()

	infos, err := listAll(store, "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := make([]string, len(infos))
	for i, info := range infos {
		got[i] = info.Key
		if info.Size != sizes[info.Key] {
			t.Errorf("List Size of %q = %d, want %d", info.Key, info.Size, sizes[info.Key])
		}
		if info.ContentType != "" || info.ETag != "" {
			t.Errorf("List Info of %q has ContentType %q and ETag %q, want both empty", info.Key, info.ContentType, info.ETag)
		}
		wantModified(t, "List "+info.Key, info.Modified, before, after)
	}
	if !slices.Equal(got, want) {
		t.Errorf("List order = %q, want %q", got, want)
	}
}

func listPrefix(t *testing.T, store objectstore.Store) {
	all := []string{"p/a", "p/b/c", "pa", "q"}
	for i, key := range all {
		put(t, store, key, content(i, 3), "")
	}
	tests := []struct {
		name       string
		givePrefix string
		want       []string
	}{
		{"a directory", "p/", []string{"p/a", "p/b/c"}},
		{"a partial name", "p", []string{"p/a", "p/b/c", "pa"}},
		{"a deeper directory", "p/b/", []string{"p/b/c"}},
		{"a partial deeper name", "p/b", []string{"p/b/c"}},
		{"nothing there", "x/", nil},
		{"everything", "", all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := listKeys(t, store, tt.givePrefix); !slices.Equal(got, tt.want) {
				t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.want)
			}
		})
	}
}

func listBreak(t *testing.T, store objectstore.Store) {
	for i := range 5 {
		put(t, store, fmt.Sprintf("b/%d", i), content(i, 5), "")
	}
	var yielded int
	for _, err := range store.List(bg, "b/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		yielded++
		break
	}
	if yielded != 1 {
		t.Errorf("yielded %d before the break, want 1", yielded)
	}

	// A listing that kept a lock, a connection or a goroutine after the break would block a write, so
	// the write runs apart and a deadlock fails here instead of hanging until the test binary's timeout.
	written := make(chan error, 1)
	go func() {
		if _, err := store.Put(bg, "b/5", bytes.NewReader(content(5, 5)), objectstore.PutOptions{}); err != nil {
			written <- fmt.Errorf("Put after breaking out of a List: %w", err)
			return
		}
		if err := store.Delete(bg, "b/0"); err != nil {
			written <- fmt.Errorf("Delete after breaking out of a List: %w", err)
			return
		}
		written <- nil
	}()
	select {
	case err := <-written:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(breakDeadline):
		t.Fatalf("a write blocked for %v after breaking out of List: the listing kept what it held", breakDeadline)
	}
	if got, want := listKeys(t, store, "b/"), []string{"b/1", "b/2", "b/3", "b/4", "b/5"}; !slices.Equal(got, want) {
		t.Errorf("after the break, a Put of b/5 and a Delete of b/0, List = %q, want %q", got, want)
	}
}

// breakDeadline is how long a write after List/Break may take: far more than any store needs.
const breakDeadline = 10 * time.Second

// The keys sit under d/x/ so that, in a store of directories, they empty as the loop deletes.
func listDeleteWhileListing(t *testing.T, store objectstore.Store) {
	const n = 10
	for i := range n {
		put(t, store, fmt.Sprintf("d/x/%02d", i), content(i, 4), "")
	}
	seen := map[string]int{}
	for info, err := range store.List(bg, "d/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		seen[info.Key]++
		if err := store.Delete(bg, info.Key); err != nil {
			t.Fatalf("Delete(%q) while listing: %v", info.Key, err)
		}
	}
	if len(seen) != n {
		t.Errorf("List yielded %d distinct keys, want %d", len(seen), n)
	}
	for key, count := range seen {
		if count != 1 {
			t.Errorf("List yielded %q %d times, want once", key, count)
		}
	}
	if keys := listKeys(t, store, ""); len(keys) != 0 {
		t.Errorf("%d objects left after deleting every one: %.60q", len(keys), keys)
	}
}

// listMany stores n objects, enough to cross a page of the store's own listing, and lists them.
func listMany(t *testing.T, store objectstore.Store, n int) {
	const workers = 8
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for i := w; i < n; i += workers {
				key := fmt.Sprintf("m/%05d", i)
				if _, err := store.Put(bg, key, bytes.NewReader(content(i, 1)), objectstore.PutOptions{}); err != nil {
					t.Errorf("Put(%q): %v", key, err)
					return
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		t.FailNow()
	}

	want := make([]string, n)
	for i := range want {
		want[i] = fmt.Sprintf("m/%05d", i)
	}
	if got := listKeys(t, store, "m/"); !slices.Equal(got, want) {
		t.Errorf("List yielded %d keys, want the %d stored, once each and in order", len(got), n)
	}
}
