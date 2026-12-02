//go:build integration

package s3_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"time"

	miniogo "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go.g3deon.com/pkgs/objectstore/s3"
)

const envMinIO = "OBJECTSTORE_S3_TEST_URL"

// Every bucket name is unique within the run (a process id and a counter), so tests that run in
// parallel, and runs that follow each other on one server, never share objects.
var bucketCount atomic.Int64

// minio returns the URL of the MinIO to test against, its credentials in the user info, or skips the
// test when none is set. with-minio.sh starts a throwaway server and sets it.
func minio(t testing.TB) *url.URL {
	t.Helper()
	raw := os.Getenv(envMinIO)
	if raw == "" {
		t.Skip(envMinIO + " is not set: run .superpowers/objectstore/with-minio.sh")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		t.Fatalf("%s is not a URL with credentials", envMinIO)
	}
	return u
}

func secretOf(u *url.URL) string {
	secret, _ := u.User.Password()
	return secret
}

// admin is minio-go itself, used only to make and remove buckets: the driver never does either.
func admin(t testing.TB) *miniogo.Client {
	t.Helper()
	u := minio(t)
	c, err := miniogo.New(u.Host, &miniogo.Options{
		Creds:        credentials.NewStaticV4(u.User.Username(), secretOf(u), ""),
		Secure:       u.Scheme == "https",
		Region:       "us-east-1",
		BucketLookup: miniogo.BucketLookupPath,
	})
	if err != nil {
		t.Fatalf("connecting for bucket administration: %v", err)
	}
	return c
}

// bucketName is a new, unused bucket name.
func bucketName() string { return fmt.Sprintf("t-%d-%d", os.Getpid(), bucketCount.Add(1)) }

// newBucket makes a bucket of its own and removes it, and everything in it, when the test ends.
func newBucket(t testing.TB) string {
	t.Helper()
	c := admin(t)
	name := bucketName()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.MakeBucket(ctx, name, miniogo.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		t.Fatalf("making bucket %s: %v", name, err)
	}
	t.Cleanup(func() { removeBucket(t, c, name) })
	return name
}

// removeBucket deletes every object, and then the bucket, with minio-go itself and not the driver:
// the driver's List skips keys it refuses (a "dir/" marker), and what it does not list would keep the
// bucket from going. It uses a new context: the test's may have ended.
func removeBucket(t testing.TB, c *miniogo.Client, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for obj := range c.ListObjects(ctx, name, miniogo.ListObjectsOptions{Recursive: true}) {
		if obj.Err != nil {
			t.Errorf("listing bucket %s to clean it: %v", name, obj.Err)
			break
		}
		if err := c.RemoveObject(ctx, name, obj.Key, miniogo.RemoveObjectOptions{}); err != nil {
			t.Errorf("deleting object %q of bucket %s: %v", obj.Key, name, err)
		}
	}
	// A multipart upload a test left open would keep the bucket from going.
	for up := range c.ListIncompleteUploads(ctx, name, "", true) {
		if up.Err == nil {
			_ = c.RemoveIncompleteUpload(ctx, name, up.Key)
		}
	}
	if err := c.RemoveBucket(ctx, name); err != nil {
		t.Errorf("removing bucket %s: %v", name, err)
	}
}

// config is the connection settings of the MinIO under test for bucket; a field set in over replaces
// the one the server's URL gives, and PartSizeMiB and Concurrency stay zero (the driver's defaults)
// unless over sets them.
func config(t testing.TB, bucket string, over s3.Config) s3.Config {
	t.Helper()
	u := minio(t)
	cfg := s3.Config{
		Endpoint:        u.Scheme + "://" + u.Host,
		Bucket:          bucket,
		AccessKeyID:     u.User.Username(),
		SecretAccessKey: s3.NewSecret(secretOf(u)),
		PathStyle:       true,
		PartSizeMiB:     over.PartSizeMiB,
		Concurrency:     over.Concurrency,
	}
	if over.SecretAccessKey.Reveal() != "" {
		cfg.SecretAccessKey = over.SecretAccessKey
	}
	return cfg
}

// openStore opens bucket with the driver's defaults, except for the fields cfg sets (see config), and
// closes the store when the test ends.
func openStore(t testing.TB, bucket string, cfg s3.Config) *s3.Store {
	t.Helper()
	store, err := s3.Open(context.Background(), config(t, bucket, cfg), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return store
}

// readAll reads rc to the end and closes it.
func readAll(t testing.TB, rc io.ReadCloser) []byte {
	t.Helper()
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("reading an object: %v", err)
	}
	return b
}
