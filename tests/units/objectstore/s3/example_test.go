package s3_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

// It needs a server, so it is compiled and never run: there is no Output comment.
func Example_open() {
	ctx := context.Background()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	store, err := s3.Open(ctx, s3.Config{
		Endpoint:        "http://127.0.0.1:9000",
		Bucket:          "uploads",
		AccessKeyID:     "minioadmin",
		SecretAccessKey: s3.NewSecret("minioadmin"),
		PathStyle:       true,
	}, logger)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()

	info, err := store.Put(ctx, "reports/2026-12.csv", strings.NewReader("id,total\n1,10\n"), objectstore.PutOptions{ContentType: "text/csv"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(info.Key, info.Size)
}
