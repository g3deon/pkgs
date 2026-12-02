//go:build integration

package s3_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	miniogo "github.com/minio/minio-go/v7"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/objectstoretest"
	"go.g3deon.com/pkgs/objectstore/s3"
)

// Not parallel: Run measures the heap while it streams, alone. Each store has a bucket of its own and
// the driver's defaults (8 MiB parts, two in flight). MaxBuffered is the 25 MiB of the design: the
// peak the shipped path was measured at (16.4 MiB) rounded up to a MiB, plus the suite's 8 MiB.
//
// Keys/Accepted is also the check that MinIO takes every key the package's rules accept.
func TestIntegration_Conformance(t *testing.T) {
	minio(t)
	objectstoretest.Run(t, func(t *testing.T) objectstore.Store {
		return openStore(t, newBucket(t), s3.Config{})
	}, objectstoretest.Options{
		ManyObjects: 1005,
		MaxBuffered: 25 << 20,
	})
}

// The design tells programs not to rely on parent and child keys. This records what MinIO does with
// them, so a change of server behaviour is seen in the log, and asserts only that both writes work.
func TestIntegration_ParentAndChildKeys(t *testing.T) {
	store := openStore(t, newBucket(t), s3.Config{})
	// MinIO's listing hides a/b while a exists (the design probed it), so the bucket's cleanup, which
	// deletes what it lists, would leave it behind and the bucket could not be removed.
	t.Cleanup(func() {
		if err := store.Delete(context.Background(), "a/b"); err != nil {
			t.Errorf("Delete(a/b): %v", err)
		}
	})
	for _, key := range []string{"a", "a/b"} {
		if _, err := store.Put(bg, key, strings.NewReader(key), objectstore.PutOptions{}); err != nil {
			t.Fatalf("Put(%q): %v", key, err)
		}
	}
	var listed []string
	for info, err := range store.List(bg, "") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		listed = append(listed, info.Key)
	}
	t.Logf("MinIO accepts a and a/b together; List yields %q", listed)

	rc, _, err := store.Get(bg, "a")
	if err != nil {
		t.Logf("Get(a) after a/b: %v", err)
		return
	}
	t.Logf("Get(a) after a/b gives %q", bytes.TrimSpace(readAll(t, rc)))
}

// Another writer may put keys the package refuses: the AWS console's "Create folder" writes a
// zero-byte "dir/", which MinIO takes as well. List skips them, in order, and every key it yields is
// one Delete accepts (the unit test through the fake covers "//" and the rest, which MinIO refuses).
func TestIntegration_ListSkipsFolderMarker(t *testing.T) {
	bucket := newBucket(t)
	store := openStore(t, bucket, s3.Config{})
	ctx := context.Background()
	for _, key := range []string{"dir/a", "dir/b", "z"} {
		if _, err := store.Put(ctx, key, strings.NewReader(key), objectstore.PutOptions{}); err != nil {
			t.Fatalf("Put(%q): %v", key, err)
		}
	}
	// minio-go, not the driver, which would refuse the key.
	if _, err := admin(t).PutObject(ctx, bucket, "dir/", bytes.NewReader(nil), 0, miniogo.PutObjectOptions{}); err != nil {
		t.Fatalf("putting the folder marker: %v", err)
	}

	var got []string
	for info, err := range store.List(ctx, "") {
		if err != nil {
			t.Fatalf("List() error = %v", err)
		}
		got = append(got, info.Key)
	}

	if want := []string{"dir/a", "dir/b", "z"}; !slices.Equal(got, want) {
		t.Errorf("List() = %q, want the folder marker left out: %q", got, want)
	}
	for _, key := range got {
		if err := store.Delete(ctx, key); err != nil {
			t.Errorf("Delete(%q) of a listed key error = %v", key, err)
		}
	}
}

// MinIO refuses a list prefix whose last segment is "." or "..", which ValidatePrefix allows. The
// driver lists from the prefix cut at its last "/" and keeps the keys that have the whole prefix.
func TestIntegration_ListPrefixEndingInDot(t *testing.T) {
	store := openStore(t, newBucket(t), s3.Config{})
	ctx := context.Background()
	keys := []string{"..y", ".env", "a/-x", "a/..x", "a/.hidden", "a/.z", "a/0", "a/d/.k", "b"}
	for _, key := range keys {
		if _, err := store.Put(ctx, key, strings.NewReader(key), objectstore.PutOptions{}); err != nil {
			t.Fatalf("Put(%q): %v", key, err)
		}
	}
	tests := []struct {
		givePrefix string
		wantKeys   []string
	}{
		{givePrefix: "a/.", wantKeys: []string{"a/..x", "a/.hidden", "a/.z"}},
		{givePrefix: "a/..", wantKeys: []string{"a/..x"}},
		{givePrefix: "a/d/.", wantKeys: []string{"a/d/.k"}},
		{givePrefix: ".", wantKeys: []string{"..y", ".env"}},
		{givePrefix: "..", wantKeys: []string{"..y"}},
		{givePrefix: "c/.", wantKeys: nil},
	}
	for _, tt := range tests {
		t.Run(tt.givePrefix, func(t *testing.T) {
			var got []string
			for info, err := range store.List(ctx, tt.givePrefix) {
				if err != nil {
					t.Fatalf("List(%q) error = %v", tt.givePrefix, err)
				}
				got = append(got, info.Key)
			}
			if !slices.Equal(got, tt.wantKeys) {
				t.Errorf("List(%q) = %q, want %q", tt.givePrefix, got, tt.wantKeys)
			}
		})
	}
}
