package local_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/local"
)

func Example() {
	ctx := context.Background()

	dir, err := os.MkdirTemp("", "objectstore-local-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)

	store, err := local.Open(local.Config{Root: dir}, slog.New(slog.DiscardHandler))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()

	_, err = store.Put(ctx, "reports/2026-12.csv", strings.NewReader("id,total\n1,10\n"), objectstore.PutOptions{ContentType: "text/csv"})
	if err != nil {
		fmt.Println(err)
		return
	}

	info, err := store.Stat(ctx, "reports/2026-12.csv")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(info.Size, info.ContentType)

	for info, err := range store.List(ctx, "reports/") {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(info.Key)
	}
	// Output:
	// 14 text/csv
	// reports/2026-12.csv
}
