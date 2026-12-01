//go:build integration

package redis_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore/redis"
)

// callTimeout bounds every call the harness makes, so a hung server fails a run instead of stalling it.
const callTimeout = 10 * time.Second

type server struct{ name, url string }

func TestMain(m *testing.M) {
	if os.Getenv("REDIS_TEST_URL") == "" && os.Getenv("VALKEY_TEST_URL") == "" {
		fmt.Fprintln(os.Stderr, "skipped: needs REDIS_TEST_URL or VALKEY_TEST_URL")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// servers are the ones whose URL is set; a server without one is left out, so its subtests do not exist.
func servers() []server {
	var out []server
	for _, s := range []server{
		{"redis", os.Getenv("REDIS_TEST_URL")},
		{"valkey", os.Getenv("VALKEY_TEST_URL")},
	} {
		if s.url != "" {
			out = append(out, s)
		}
	}
	return out
}

// open connects to url and closes the store when the test ends.
func open(t *testing.T, url string) *redis.Store {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	s, err := redis.Open(ctx, redis.Config{URL: url}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
