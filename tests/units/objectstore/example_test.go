package objectstore_test

import (
	"context"
	"fmt"
	"io"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/memory"
)

func Example() {
	ctx := context.Background()
	store := memory.New()

	info, err := store.Put(ctx, "invoices/2127372066616274945.pdf", strings.NewReader("%PDF-1.7"), objectstore.PutOptions{ContentType: "application/pdf"})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(info.Size, info.ContentType)

	body, _, err := store.Get(ctx, "invoices/2127372066616274945.pdf")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer body.Close()
	text, err := io.ReadAll(body)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(text))

	_, err = store.Stat(ctx, "invoices/missing.pdf")
	fmt.Println(fault.Is(err, objectstore.ErrNotFound))

	for info, err := range store.List(ctx, "invoices/") {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Println(info.Key)
	}
	// Output:
	// 8 application/pdf
	// %PDF-1.7
	// true
	// invoices/2127372066616274945.pdf
}
