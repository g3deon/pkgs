package kvstore_test

import (
	"context"
	"fmt"
	"time"

	"go.g3deon.com/pkgs/kvstore/kvstoretest"
	"go.g3deon.com/pkgs/kvstore/memory"
)

func Example() {
	ctx := context.Background()
	clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := memory.New(memory.WithClock(clk.Now))
	defer store.Close()

	// A rate limit: the window starts at the first attempt and is not extended by the others.
	for range 3 {
		n, _ := store.Increment(ctx, "rate:login:203.0.113.7", time.Minute)
		fmt.Println(n)
	}

	// An idempotency marker: only the first caller with a key does the work.
	first, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
	again, _ := store.SetIfAbsent(ctx, "idem:order-4417", []byte{1}, 24*time.Hour)
	fmt.Println(first)
	fmt.Println(again)

	// A revocation lasts as long as the token would have.
	_ = store.Set(ctx, "revoked:3f2a9c", []byte{1}, 15*time.Minute)
	_, revoked, _ := store.Get(ctx, "revoked:3f2a9c")
	fmt.Println(revoked)
	clk.Advance(15 * time.Minute)
	_, revoked, _ = store.Get(ctx, "revoked:3f2a9c")
	fmt.Println(revoked)
	// Output:
	// 1
	// 2
	// 3
	// true
	// false
	// true
	// false
}

func ExampleNew() {
	ctx := context.Background()
	clk := kvstoretest.NewClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	store := memory.New(memory.WithClock(clk.Now))
	defer store.Close()

	// A revocation lasts as long as the token would have.
	_ = store.Set(ctx, "revoked:3f2a9c", []byte{1}, 15*time.Minute)
	_, revoked, _ := store.Get(ctx, "revoked:3f2a9c")
	fmt.Println(revoked)
	clk.Advance(15 * time.Minute)
	_, revoked, _ = store.Get(ctx, "revoked:3f2a9c")
	fmt.Println(revoked)
	// Output:
	// true
	// false
}
