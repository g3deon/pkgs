//go:build integration

package redis_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"go.g3deon.com/pkgs/kvstore/redis"
)

func Example() {
	ctx := context.Background()
	// REDIS_URL is the setting a program reads through config; the test run takes a server's URL.
	url := os.Getenv("REDIS_TEST_URL")
	if url == "" {
		url = os.Getenv("VALKEY_TEST_URL")
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := redis.Open(ctx, redis.Config{URL: url}, logger)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer store.Close()
	id := fmt.Sprint(time.Now().UnixNano()) // a server keeps its keys between runs

	// A rate limit: the window starts at the first attempt and is not extended by the others.
	for range 3 {
		n, _ := store.Increment(ctx, "rate:login:"+id, time.Minute)
		fmt.Println(n)
	}

	// An idempotency marker: only the first caller with a key does the work.
	first, _ := store.SetIfAbsent(ctx, "idem:order-"+id, []byte{1}, 24*time.Hour)
	again, _ := store.SetIfAbsent(ctx, "idem:order-"+id, []byte{1}, 24*time.Hour)
	fmt.Println(first)
	fmt.Println(again)

	// A revocation lasts as long as the token would have.
	_ = store.Set(ctx, "revoked:"+id, []byte{1}, 15*time.Minute)
	_, revoked, _ := store.Get(ctx, "revoked:"+id)
	fmt.Println(revoked)
	// Output:
	// 1
	// 2
	// 3
	// true
	// false
	// true
}
