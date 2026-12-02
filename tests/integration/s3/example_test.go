//go:build integration

package s3_test

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

// A program opens the store once, from its configuration, and keeps it for its whole life. The bucket
// is made by whoever runs the server; Open only checks that it is there.
//
// It has no Output comment: it needs a MinIO, and an example cannot skip when there is none.
func Example_minio() {
	ctx := context.Background()
	u, err := url.Parse(os.Getenv("OBJECTSTORE_S3_TEST_URL"))
	if err != nil {
		log.Fatal(err)
	}
	secret, _ := u.User.Password()

	store, err := s3.Open(ctx, s3.Config{
		Endpoint:        u.Scheme + "://" + u.Host,
		Bucket:          "uploads",
		AccessKeyID:     u.User.Username(),
		SecretAccessKey: s3.NewSecret(secret),
		PathStyle:       true,
	}, slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()

	info, err := store.Put(ctx, "reports/2026-12.csv", strings.NewReader("id,total\n1,10\n"), objectstore.PutOptions{ContentType: "text/csv"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(info.Key, info.Size)

	rc, _, err := store.Get(ctx, "reports/2026-12.csv")
	if err != nil {
		log.Fatal(err)
	}
	defer rc.Close()
	body, err := io.ReadAll(rc)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s", body)

	for info, err := range store.List(ctx, "reports/") {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(info.Key)
	}
}

// TestIntegration_Example runs the example's flow on a bucket of its own and checks what it prints.
func TestIntegration_Example(t *testing.T) {
	store := openStore(t, newBucket(t), s3.Config{})
	const key, csv = "reports/2026-12.csv", "id,total\n1,10\n"

	info, err := store.Put(bg, key, strings.NewReader(csv), objectstore.PutOptions{ContentType: "text/csv"})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if info.Key != key || info.Size != int64(len(csv)) || info.ContentType != "text/csv" || info.ETag == "" {
		t.Errorf("Put gave %+v", info)
	}

	rc, got, err := store.Get(bg, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if body := string(readAll(t, rc)); body != csv {
		t.Errorf("Get read %q, want %q", body, csv)
	}
	if got.Size != int64(len(csv)) || got.ContentType != "text/csv" || got.ETag != info.ETag {
		t.Errorf("Get gave %+v, Put gave %+v", got, info)
	}

	var keys []string
	for info, err := range store.List(bg, "reports/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		keys = append(keys, info.Key)
	}
	if !slices.Equal(keys, []string{key}) {
		t.Errorf("List gave %q", keys)
	}
}
