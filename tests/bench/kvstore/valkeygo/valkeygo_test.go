package valkeygo_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"
	"go.g3deon.com/pkgs/tests/bench/kvstore/benchkit"
)

var candidate = benchkit.Candidate{Name: "valkeygo", Open: open}

// adapter sends exactly the design's commands and adds no retry or timeout.
type adapter struct {
	c      valkey.Client
	script *valkey.Lua
}

func open(url string) (benchkit.Client, error) {
	opt, err := valkey.ParseURL(url)
	if err != nil {
		return nil, err
	}
	opt.DisableCache = true
	c, err := valkey.NewClient(opt)
	if err != nil {
		return nil, err
	}
	return &adapter{c: c, script: valkey.NewLuaScript(benchkit.Script)}, nil
}

func (a *adapter) Get(ctx context.Context, key string) ([]byte, bool, error) {
	v, err := a.c.Do(ctx, a.c.B().Get().Key(key).Build()).AsBytes()
	if valkey.IsValkeyNil(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (a *adapter) SetPX(ctx context.Context, key string, v []byte, ttl time.Duration) error {
	return a.c.Do(ctx, a.c.B().Set().Key(key).Value(string(v)).PxMilliseconds(benchkit.Millis(ttl)).Build()).Error()
}

func (a *adapter) SetNXPX(ctx context.Context, key string, v []byte, ttl time.Duration) (bool, error) {
	err := a.c.Do(ctx, a.c.B().Set().Key(key).Value(string(v)).Nx().PxMilliseconds(benchkit.Millis(ttl)).Build()).Error()
	if valkey.IsValkeyNil(err) {
		return false, nil
	}
	return err == nil, err
}

func (a *adapter) IncrExpire(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	return a.script.Exec(ctx, a.c, []string{key}, []string{strconv.FormatInt(benchkit.Millis(ttl), 10)}).AsInt64()
}

func (a *adapter) PTTL(ctx context.Context, key string) (time.Duration, error) {
	ms, err := a.c.Do(ctx, a.c.B().Pttl().Key(key).Build()).AsInt64()
	return time.Duration(ms) * time.Millisecond, err
}

func (a *adapter) ScriptFlush(ctx context.Context) error {
	return a.c.Do(ctx, a.c.B().ScriptFlush().Build()).Error()
}

func (a *adapter) Close() { a.c.Close() }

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
