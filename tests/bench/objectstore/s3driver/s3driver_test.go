package s3driver_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
	"go.g3deon.com/pkgs/tests/bench/objectstore/benchkit"
)

// These benchmarks measure the Store API of objectstore/s3 with its defaults (8 MiB parts, two in
// flight) against the MinIO of the environment, on its hot paths, so a later change can be compared
// with them. MinIO runs in a container on the same machine: the times show the driver's own cost
// and a loopback network, not a real S3's latency.

// Results go to package-level variables so the compiler cannot drop the calls.
var (
	sinkInfo  objectstore.Info
	sinkCount int
)

// open makes a bucket of its own, with minio-go (the driver never makes one), and opens the driver
// on it. Both are gone when the benchmark ends. It skips b when there is no server.
func open(b *testing.B) *s3.Store {
	b.Helper()
	u := benchkit.NeedMinIO(b)
	secret, _ := u.User.Password()
	admin, err := minio.New(u.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(u.User.Username(), secret, ""),
		Secure:       u.Scheme == "https",
		Region:       "us-east-1",
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		b.Fatal(err)
	}
	// A name per benchmark and process: b.Name() has slashes, so the process id and a clock reading
	// make the name, which must be 3 to 63 lowercase letters, digits and dashes.
	bucket := fmt.Sprintf("bench-%d-%d", os.Getpid(), time.Now().UnixNano())
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := admin.MakeBucket(ctx, bucket, minio.MakeBucketOptions{Region: "us-east-1"}); err != nil {
		b.Fatalf("make bucket: %v", err)
	}
	store, err := s3.Open(ctx, s3.Config{
		Endpoint:        u.Scheme + "://" + u.Host,
		Bucket:          bucket,
		AccessKeyID:     u.User.Username(),
		SecretAccessKey: s3.NewSecret(secret),
		PathStyle:       true,
	}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		store.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for o := range admin.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
			if o.Err != nil {
				b.Errorf("listing to clean up: %v", o.Err)
				break
			}
			if err := admin.RemoveObject(ctx, bucket, o.Key, minio.RemoveObjectOptions{}); err != nil {
				b.Errorf("cleaning up: %v", err)
			}
		}
		if err := admin.RemoveBucket(ctx, bucket); err != nil {
			b.Errorf("removing the bucket: %v", err)
		}
	})
	return store
}

func put(b *testing.B, s *s3.Store, key string, payload []byte) {
	b.Helper()
	if _, err := s.Put(context.Background(), key, bytes.NewReader(payload), objectstore.PutOptions{}); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkS3Driver(b *testing.B) {
	b.Run("Put", func(b *testing.B) {
		for _, size := range benchkit.Sizes {
			b.Run(size.Name, func(b *testing.B) {
				s := open(b)
				ctx := context.Background()
				payload := benchkit.Payload(size.Bytes)

				b.SetBytes(int64(size.Bytes))
				b.ReportAllocs()
				for b.Loop() {
					info, err := s.Put(ctx, "o", benchkit.OnlyReader(bytes.NewReader(payload)), objectstore.PutOptions{})
					if err != nil {
						b.Fatal(err)
					}
					sinkInfo = info
				}
			})
		}
	})

	b.Run("Get", func(b *testing.B) {
		for _, size := range benchkit.Sizes {
			b.Run(size.Name, func(b *testing.B) {
				s := open(b)
				ctx := context.Background()
				put(b, s, "o", benchkit.Payload(size.Bytes))

				b.SetBytes(int64(size.Bytes))
				b.ReportAllocs()
				for b.Loop() {
					rc, info, err := s.Get(ctx, "o")
					if err != nil {
						b.Fatal(err)
					}
					n, err := io.Copy(io.Discard, rc)
					if err != nil {
						b.Fatal(err)
					}
					if err := rc.Close(); err != nil {
						b.Fatal(err)
					}
					if n != int64(size.Bytes) {
						b.Fatalf("read %d bytes, want %d", n, size.Bytes)
					}
					sinkInfo = info
				}
			})
		}
	})

	b.Run("Stat", func(b *testing.B) {
		s := open(b)
		ctx := context.Background()
		put(b, s, "o", benchkit.Payload(1<<10))

		b.ReportAllocs()
		for b.Loop() {
			info, err := s.Stat(ctx, "o")
			if err != nil {
				b.Fatal(err)
			}
			sinkInfo = info
		}
	})

	b.Run("List100", func(b *testing.B) {
		const keys = 100
		s := open(b)
		ctx := context.Background()
		payload := benchkit.Payload(1 << 10)
		for i := range keys {
			put(b, s, fmt.Sprintf("l/%03d", i), payload)
		}

		b.ReportAllocs()
		for b.Loop() {
			n := 0
			for _, err := range s.List(ctx, "l/") {
				if err != nil {
					b.Fatal(err)
				}
				n++
			}
			if n != keys {
				b.Fatalf("listed %d keys, want %d", n, keys)
			}
			sinkCount = n
		}
	})
}
