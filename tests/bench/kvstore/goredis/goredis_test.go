package goredis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.g3deon.com/pkgs/tests/bench/kvstore/benchkit"
)

var candidate = benchkit.Candidate{Name: "goredis", Open: open}

// adapter sends exactly the design's commands and adds no retry or timeout. SET goes through Do
// because go-redis's Set and SetNX pick EX over PX for a TTL of whole seconds, and the design sends
// PX always.
type adapter struct {
	c      *redis.Client
	script *redis.Script
}

func open(url string) (benchkit.Client, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, err
	}
	return &adapter{c: redis.NewClient(opt), script: redis.NewScript(benchkit.Script)}, nil
}

func (a *adapter) Get(ctx context.Context, key string) ([]byte, bool, error) {
	v, err := a.c.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (a *adapter) SetPX(ctx context.Context, key string, v []byte, ttl time.Duration) error {
	return a.c.Do(ctx, "set", key, v, "px", benchkit.Millis(ttl)).Err()
}

func (a *adapter) SetNXPX(ctx context.Context, key string, v []byte, ttl time.Duration) (bool, error) {
	err := a.c.Do(ctx, "set", key, v, "px", benchkit.Millis(ttl), "nx").Err()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return err == nil, err
}

func (a *adapter) IncrExpire(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	return a.script.Run(ctx, a.c, []string{key}, benchkit.Millis(ttl)).Int64()
}

func (a *adapter) PTTL(ctx context.Context, key string) (time.Duration, error) {
	return a.c.PTTL(ctx, key).Result()
}

func (a *adapter) ScriptFlush(ctx context.Context) error { return a.c.ScriptFlush(ctx).Err() }

func (a *adapter) Close() { _ = a.c.Close() }

func TestGates(t *testing.T) { benchkit.RunGates(t, candidate) }

func BenchmarkGet(b *testing.B)         { benchkit.Benchmarks(b, candidate, "Get", false) }
func BenchmarkSet(b *testing.B)         { benchkit.Benchmarks(b, candidate, "Set", false) }
func BenchmarkSetIfAbsent(b *testing.B) { benchkit.Benchmarks(b, candidate, "SetIfAbsent", false) }
func BenchmarkIncrement(b *testing.B)   { benchkit.Benchmarks(b, candidate, "Increment", false) }
func BenchmarkGetParallel(b *testing.B) { benchkit.Benchmarks(b, candidate, "Get", true) }
func BenchmarkSetParallel(b *testing.B) { benchkit.Benchmarks(b, candidate, "Set", true) }
func BenchmarkSetIfAbsentParallel(b *testing.B) {
	benchkit.Benchmarks(b, candidate, "SetIfAbsent", true)
}
func BenchmarkIncrementParallel(b *testing.B) { benchkit.Benchmarks(b, candidate, "Increment", true) }
