package redis_test

import (
	"context"
	"runtime"
	"slices"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

// A call that is waiting for a server that never answers returns ErrClosed when the store is
// closed, not a hang until its deadline and not a client error, and the client leaves no goroutine
// behind.
func TestClose_CallInFlight(t *testing.T) {
	tests := []struct {
		name        string
		giveCommand string // what the server receives for the call
		give        func(ctx context.Context, s *redis.Store) error
	}{
		{"Get", "GET", func(ctx context.Context, s *redis.Store) error {
			_, _, err := s.Get(ctx, "k")
			return err
		}},
		{"Set", "SET", func(ctx context.Context, s *redis.Store) error {
			return s.Set(ctx, "k", []byte("v"), time.Minute)
		}},
		{"Increment", "EVALSHA", func(ctx context.Context, s *redis.Store) error {
			_, err := s.Increment(ctx, "k", time.Minute)
			return err
		}},
	}
	for _, tt := range tests {
		// Not parallel: the goroutine count below is the process's.
		t.Run(tt.name, func(t *testing.T) {
			srv := startFakeServer(t, "$-1\r\n")
			// Taken after the fake server's accept loop starts (it lives until cleanup) and before the
			// store opens: the server's connection goroutine, which ends with Close, is not in it, so the
			// count after Close can only reach it if the store leaves nothing behind.
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			store, err := redis.Open(ctx, redis.Config{URL: srv.url()}, discard())
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			t.Cleanup(func() { _ = store.Close() }) // so a failed run does not leave the fake server waiting
			srv.silence()
			done := make(chan error, 1)
			go func() { done <- tt.give(ctx, store) }()
			// Close only once the command is on the server, so the call is in flight and the check made
			// before sending is not what refuses it.
			waitFor(t, "the server to receive "+tt.giveCommand, func() bool {
				select {
				case err := <-done:
					t.Fatalf("%s() returned %v before the server received %s; got %v", tt.name, err, tt.giveCommand, srv.received())
				default:
				}
				return slices.Contains(srv.received(), tt.giveCommand)
			})

			if err := store.Close(); err != nil {
				t.Fatalf("Close() error = %v", err)
			}

			select {
			case err := <-done:
				// The design's answer is ErrClosed. A nil error would hand a revocation check "not revoked".
				if !fault.Is(err, kvstore.ErrClosed) {
					t.Errorf("%s() in flight at Close error = %v, want ErrClosed", tt.name, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s() still waiting 10s after Close", tt.name)
			}
			// The store opened one connection to the fake server, whose goroutine ends once Close shuts
			// it; the store's own must end with Close too, so the count is back to where it was.
			waitFor(t, "the store's goroutines to end", func() bool {
				return runtime.NumGoroutine() <= before
			})
		})
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
