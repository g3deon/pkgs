//go:build integration

package s3_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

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
