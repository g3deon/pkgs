package redis_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/kvstore"
	kvredis "go.g3deon.com/pkgs/kvstore/redis"
)

// These benchmarks measure the driver's own API through kvstore.Store, once on Redis and once on
// Valkey, with the workload the candidate clients were measured on: a 64-byte value and a 60 s TTL.
// A server whose URL variable is unset is skipped. Keys expire by themselves, so nothing is
// deleted.
const (
	valueBytes = 64
	benchTTL   = 60 * time.Second
)

var servers = []struct{ name, env string }{
	{"redis", "REDIS_TEST_URL"},
	{"valkey", "VALKEY_TEST_URL"},
}

// counter makes a key unique within the process.
var counter atomic.Int64

// prefix starts every key of one benchmark, so runs on a server that is not fresh never meet.
func prefix() string {
	return fmt.Sprintf("kvbench:%d:%d:%d", os.Getpid(), time.Now().UnixNano(), counter.Add(1))
}

// open connects to the server and closes the store when the benchmark ends.
func open(b *testing.B, url string) kvstore.Store {
	b.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := kvredis.Open(ctx, kvredis.Config{URL: url}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := s.Close(); err != nil {
			b.Error(err)
		}
	})
	return s
}

// operation returns the call one iteration makes, after any seeding the benchmark needs.
func operation(ctx context.Context, s kvstore.Store, op, key string, value []byte) (func() error, error) {
	switch op {
	case "Get":
		if err := s.Set(ctx, key, value, benchTTL); err != nil {
			return nil, err
		}
		return func() error {
			_, ok, err := s.Get(ctx, key)
			if err == nil && !ok {
				err = errors.New("seeded key is absent")
			}
			return err
		}, nil
	case "Set":
		return func() error { return s.Set(ctx, key, value, benchTTL) }, nil
	case "SetIfAbsent":
		var n atomic.Int64
		return func() error {
			_, err := s.SetIfAbsent(ctx, key+":"+strconv.FormatInt(n.Add(1), 10), value, benchTTL)
			return err
		}, nil
	case "Increment":
		return func() error {
			_, err := s.Increment(ctx, key, benchTTL)
			return err
		}, nil
	}
	return nil, errors.New("unknown operation " + op)
}

func run(b *testing.B, op string, parallel bool) {
	value := bytes.Repeat([]byte{'v'}, valueBytes)
	for _, srv := range servers {
		b.Run(srv.name, func(b *testing.B) {
			url := os.Getenv(srv.env)
			if url == "" {
				b.Skipf("needs %s", srv.env)
			}
			ctx := context.Background()
			s := open(b, url)
			key := prefix()
			do, err := operation(ctx, s, op, key, value)
			if err != nil {
				b.Fatal(err)
			}
			// The first Increment loads the script on the server, so EVALSHA never falls back inside the
			// timed loop.
			if _, err := s.Increment(ctx, key+":warm", benchTTL); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			if !parallel {
				for range b.N {
					if err := do(); err != nil {
						b.Fatal(err)
					}
				}
				return
			}
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if err := do(); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

func BenchmarkGet(b *testing.B)                 { run(b, "Get", false) }
func BenchmarkSet(b *testing.B)                 { run(b, "Set", false) }
func BenchmarkSetIfAbsent(b *testing.B)         { run(b, "SetIfAbsent", false) }
func BenchmarkIncrement(b *testing.B)           { run(b, "Increment", false) }
func BenchmarkGetParallel(b *testing.B)         { run(b, "Get", true) }
func BenchmarkSetParallel(b *testing.B)         { run(b, "Set", true) }
func BenchmarkSetIfAbsentParallel(b *testing.B) { run(b, "SetIfAbsent", true) }
func BenchmarkIncrementParallel(b *testing.B)   { run(b, "Increment", true) }
