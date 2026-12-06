//go:build integration

package redis_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore/redis"
)

// callTimeout bounds every call the harness makes, so a hung server fails a run instead of stalling
// it.
const callTimeout = 10 * time.Second

type server struct{ name, url string }

func TestMain(m *testing.M) {
	if os.Getenv("REDIS_TEST_URL") == "" && os.Getenv("VALKEY_TEST_URL") == "" {
		// Not a skip: a silent skip would make a green run mean nothing. `just integration` leaves
		// this module out when neither is set; `just integration-redis` starts both servers.
		fmt.Fprintln(os.Stderr, "REDIS_TEST_URL and VALKEY_TEST_URL are not set: run just integration-redis")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// servers are both, set or not: a subtest for a server without a URL skips (see skipUnset), so a
// run with one URL shows which half did not run.
func servers() []server {
	return []server{
		{"redis", os.Getenv("REDIS_TEST_URL")},
		{"valkey", os.Getenv("VALKEY_TEST_URL")},
	}
}

// skipUnset skips the test of a server whose URL is not set.
func skipUnset(t *testing.T, srv server) {
	t.Helper()
	if srv.url == "" {
		t.Skipf("skipped: needs %s_TEST_URL", strings.ToUpper(srv.name))
	}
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
