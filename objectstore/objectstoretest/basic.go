package objectstoretest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/objectstore"
)

func (s *suite) basic(t *testing.T) {
	s.run(t, "RoundTrip", roundTrip)
	s.run(t, "ContentType", contentTypeVerbatim)
	s.run(t, "Replace", replace)
	s.run(t, "StatMissing", statMissing)
	s.run(t, "GetMissing", getMissing)
	s.run(t, "Delete", deleteObject)
	s.run(t, "InvalidContentType", invalidContentType)
	s.run(t, "BodyFails", bodyFails)
	s.run(t, "CloseTwice", closeTwice)
}

func roundTrip(t *testing.T, store objectstore.Store) {
	for _, size := range []int{0, 1, 1025} {
		t.Run(fmt.Sprintf("%d bytes", size), func(t *testing.T) {
			key := fmt.Sprintf("round/trip-%d", size)
			data := content(size, size)

			before := time.Now()
			putInfo := put(t, store, key, data, "")
			after := time.Now()

			if putInfo.Key != key || putInfo.Size != int64(size) || putInfo.ContentType != objectstore.DefaultContentType {
				t.Errorf("Put info = %+v, want key %q, size %d, type %q", putInfo, key, size, objectstore.DefaultContentType)
			}
			if putInfo.ETag == "" || strings.Contains(putInfo.ETag, `"`) {
				t.Errorf("Put ETag = %q, want one that is not empty and has no quotes", putInfo.ETag)
			}
			if !putInfo.Modified.IsZero() {
				t.Errorf("Put Modified = %v, want zero", putInfo.Modified)
			}

			got, getInfo := get(t, store, key)
			if !bytes.Equal(got, data) {
				t.Errorf("Get returned %d bytes that differ from the %d stored", len(got), size)
			}
			statInfo, err := store.Stat(bg, key)
			if err != nil {
				t.Fatalf("Stat(%q): %v", key, err)
			}
			for what, info := range map[string]objectstore.Info{"Get": getInfo, "Stat": statInfo} {
				if info.Key != putInfo.Key || info.Size != putInfo.Size || info.ContentType != putInfo.ContentType || info.ETag != putInfo.ETag {
					t.Errorf("%s info = %+v, want Key, Size, ContentType and ETag of Put's %+v", what, info, putInfo)
				}
				wantModified(t, what, info.Modified, before, after)
			}
		})
	}
}

func contentTypeVerbatim(t *testing.T, store objectstore.Store) {
	const want = "text/plain; charset=utf-8"
	key := "types/a.txt"

	if info := put(t, store, key, []byte("hi"), want); info.ContentType != want {
		t.Errorf("Put ContentType = %q, want %q", info.ContentType, want)
	}
	info, err := store.Stat(bg, key)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.ContentType != want {
		t.Errorf("Stat ContentType = %q, want %q", info.ContentType, want)
	}
	if _, info := get(t, store, key); info.ContentType != want {
		t.Errorf("Get ContentType = %q, want %q", info.ContentType, want)
	}
}

func replace(t *testing.T, store objectstore.Store) {
	const key = "replace/me"
	first := put(t, store, key, []byte("first version"), "text/plain")
	second := put(t, store, key, []byte("2nd"), "application/json")

	if second.ETag == first.ETag {
		t.Errorf("ETag %q did not change with the content", second.ETag)
	}
	got, info := get(t, store, key)
	if string(got) != "2nd" || info.Size != 3 || info.ContentType != "application/json" || info.ETag != second.ETag {
		t.Errorf("after the second Put: %q, %+v; want 2nd, size 3, application/json, ETag %q", got, info, second.ETag)
	}
	if keys := listKeys(t, store, ""); len(keys) != 1 || keys[0] != key {
		t.Errorf("List = %q, want only %q", keys, key)
	}
}

// closeTwice: a caller with a deferred Close and an explicit, checked one sees no error from the
// second.
func closeTwice(t *testing.T, store objectstore.Store) {
	const key = "close/twice"
	put(t, store, key, []byte("body"), "")

	rc, _, err := store.Get(bg, key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("reading: %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Errorf("first Close: %v, want nil", err)
	}
	if err := rc.Close(); err != nil {
		t.Errorf("second Close: %v, want nil", err)
	}
}

func statMissing(t *testing.T, store objectstore.Store) {
	_, err := store.Stat(bg, "missing/one")
	wantFault(t, err, objectstore.ErrNotFound, " key=missing/one")
}

func getMissing(t *testing.T, store objectstore.Store) {
	rc, info, err := store.Get(bg, "missing/one")
	if rc != nil {
		rc.Close()
		t.Error("Get returned a reader for a missing key, want nil")
	}
	if info != (objectstore.Info{}) {
		t.Errorf("Get returned %+v for a missing key, want the zero Info", info)
	}
	wantFault(t, err, objectstore.ErrNotFound, " key=missing/one")
}

func deleteObject(t *testing.T, store objectstore.Store) {
	const key = "delete/me"
	put(t, store, key, []byte("x"), "")

	if err := store.Delete(bg, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err := store.Stat(bg, key)
	wantFault(t, err, objectstore.ErrNotFound, " key="+key)

	if err := store.Delete(bg, key); err != nil {
		t.Errorf("Delete of a deleted key = %v, want nil", err)
	}
	if err := store.Delete(bg, "never/stored"); err != nil {
		t.Errorf("Delete of a key never stored = %v, want nil", err)
	}
}

func invalidContentType(t *testing.T, store objectstore.Store) {
	const key = "types/bad"
	_, err := store.Put(bg, key, strings.NewReader("x"), objectstore.PutOptions{ContentType: "text"})
	wantFault(t, err, objectstore.ErrInvalidContentType, " reason=Not a media type")

	_, err = store.Stat(bg, key)
	wantFault(t, err, objectstore.ErrNotFound, " key="+key)
}

func bodyFails(t *testing.T, store objectstore.Store) {
	const key = "body/fails"
	_, err := store.Put(bg, key, failingReader(1000), objectstore.PutOptions{})
	wantFault(t, err, objectstore.ErrBodyRead, " key="+key)
	if !errors.Is(err, errBoom) {
		t.Errorf("errors.Is(err, the body's error) = false for %v", err)
	}
	_, err = store.Stat(bg, key)
	wantFault(t, err, objectstore.ErrNotFound, " key="+key)
}
