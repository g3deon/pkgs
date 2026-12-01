// Package benchkit holds the gates and benchmarks every key-value client candidate is measured by.
// A candidate's package only adapts its library to Client; each one is its own test binary, so two
// clients never share a process or a package variable.
package benchkit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Script is the design's counter script, verbatim: the adapters hand it to their client's script
// helper, which sends EVALSHA and falls back to EVAL.
const Script = `if redis.replicate_commands then redis.replicate_commands() end
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n`

// Client is one library as the benchmark sees it: the five commands the driver sends, plus the two
// the gates need.
type Client interface {
	// Get returns the value and true, or nil and false for a missing key.
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// SetPX sends SET key value PX ms, ms being ttl rounded up to a millisecond.
	SetPX(ctx context.Context, key string, v []byte, ttl time.Duration) error
	// SetNXPX sends SET key value PX ms NX and says whether the server stored it.
	SetNXPX(ctx context.Context, key string, v []byte, ttl time.Duration) (bool, error)
	// IncrExpire runs Script with ms as its argument.
	IncrExpire(ctx context.Context, key string, ttl time.Duration) (int64, error)
	PTTL(ctx context.Context, key string) (time.Duration, error)
	ScriptFlush(ctx context.Context) error
	Close()
}

// Candidate is one client library: its name and how it connects to a server URL.
type Candidate struct {
	Name string
	Open func(url string) (Client, error)
}

// Server is one server the candidates run against.
type Server struct{ Name, URL string }

// Millis is ttl in whole milliseconds, rounded up as the design's rules say.
func Millis(ttl time.Duration) int64 {
	ms := int64(ttl / time.Millisecond)
	if ttl%time.Millisecond != 0 {
		ms++
	}
	return ms
}

func allServers() []Server {
	return []Server{
		{"redis", os.Getenv("REDIS_TEST_URL")},
		{"valkey", os.Getenv("VALKEY_TEST_URL")},
	}
}

// Servers returns the servers whose URL variable is set.
func Servers(tb testing.TB) []Server {
	tb.Helper()
	var set []Server
	for _, s := range allServers() {
		if s.URL != "" {
			set = append(set, s)
		}
	}
	return set
}

// counter makes a key unique within the process, so two calls never meet on one key.
var counter atomic.Int64

// prefix starts every key of one candidate in one process. The three candidate binaries run on the
// same servers and must never touch each other's keys.
func prefix(name string) string {
	return fmt.Sprintf("%s:%d:%d:", name, os.Getpid(), time.Now().UnixNano())
}

func (c Candidate) open(tb testing.TB, url string) Client {
	tb.Helper()
	cl, err := c.Open(url)
	if err != nil {
		tb.Fatalf("%s: open: %v", c.Name, err)
	}
	tb.Cleanup(cl.Close)
	return cl
}

const gateTTL = 60 * time.Second

// RunGates prints one line per gate and server, `gate <candidate> <server> <name>: pass` or
// `... FAIL <why>`. It never fails the test: the decision rule reads the lines.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	servers := Servers(t)
	if len(servers) == 0 {
		fmt.Fprintln(t.Output(), "gates skipped: needs REDIS_TEST_URL or VALKEY_TEST_URL")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, s := range servers {
		cl := c.open(t, s.URL)
		p := prefix(c.Name)
		gates := []struct {
			name string
			run  func() error
		}{
			{"getMiss", func() error { return gateGetMiss(ctx, cl, p+"miss") }},
			{"emptyValue", func() error { return gateEmptyValue(ctx, cl, p+"empty") }},
			{"binary", func() error { return gateBinary(ctx, cl, p+"binary") }},
			{"setNX", func() error { return gateSetNX(ctx, cl, p+"setnx") }},
			{"script", func() error { return gateScript(ctx, cl, p+"script") }},
			{"scriptFlush", func() error { return gateScriptFlush(ctx, cl, p+"flush") }},
		}
		for _, g := range gates {
			if err := g.run(); err != nil {
				fmt.Fprintf(t.Output(), "gate %s %s %s: FAIL %v\n", c.Name, s.Name, g.name, err)
				continue
			}
			fmt.Fprintf(t.Output(), "gate %s %s %s: pass\n", c.Name, s.Name, g.name)
		}
	}
}

func gateGetMiss(ctx context.Context, cl Client, key string) error {
	v, ok, err := cl.Get(ctx, key)
	switch {
	case err != nil:
		return err
	case ok || v != nil:
		return fmt.Errorf("got %q, %v for an absent key", v, ok)
	}
	return nil
}

func gateEmptyValue(ctx context.Context, cl Client, key string) error {
	if err := cl.SetPX(ctx, key, []byte{}, gateTTL); err != nil {
		return err
	}
	v, ok, err := cl.Get(ctx, key)
	switch {
	case err != nil:
		return err
	case !ok:
		return errors.New("an empty value reads as absent")
	case len(v) != 0:
		return fmt.Errorf("an empty value reads as %q", v)
	}
	return nil
}

func gateBinary(ctx context.Context, cl Client, key string) error {
	want := make([]byte, 256)
	for i := range want {
		want[i] = byte(i)
	}
	if err := cl.SetPX(ctx, key, want, gateTTL); err != nil {
		return err
	}
	got, ok, err := cl.Get(ctx, key)
	switch {
	case err != nil:
		return err
	case !ok:
		return errors.New("the value reads as absent")
	case !bytes.Equal(got, want):
		return errors.New("the bytes differ")
	}
	return nil
}

func gateSetNX(ctx context.Context, cl Client, key string) error {
	first, err := cl.SetNXPX(ctx, key, []byte("a"), gateTTL)
	if err != nil {
		return err
	}
	second, err := cl.SetNXPX(ctx, key, []byte("b"), gateTTL)
	if err != nil {
		return err
	}
	if !first || second {
		return fmt.Errorf("got %v then %v, want true then false", first, second)
	}
	return nil
}

func gateScript(ctx context.Context, cl Client, key string) error {
	for want := int64(1); want <= 2; want++ {
		n, err := cl.IncrExpire(ctx, key, gateTTL)
		if err != nil {
			return err
		}
		if n != want {
			return fmt.Errorf("got %d, want %d", n, want)
		}
	}
	d, err := cl.PTTL(ctx, key)
	if err != nil {
		return err
	}
	if d <= 0 || d > gateTTL {
		return fmt.Errorf("PTTL is %v, want in (0, %v]", d, gateTTL)
	}
	return nil
}

func gateScriptFlush(ctx context.Context, cl Client, key string) error {
	for want := int64(1); want <= 2; want++ {
		if n, err := cl.IncrExpire(ctx, key, gateTTL); err != nil || n != want {
			return fmt.Errorf("before the flush: got %d, %v, want %d", n, err, want)
		}
	}
	if err := cl.ScriptFlush(ctx); err != nil {
		return fmt.Errorf("SCRIPT FLUSH: %w", err)
	}
	n, err := cl.IncrExpire(ctx, key, gateTTL)
	if err != nil {
		return err
	}
	if n != 3 {
		return fmt.Errorf("after the flush: got %d, want 3", n)
	}
	return nil
}

// valueBytes and benchTTL are the design's workload: a 64-byte value and a 60 s TTL.
const (
	valueBytes = 64
	benchTTL   = 60 * time.Second
)

// Benchmarks runs one benchmark, op being Get, Set, SetIfAbsent or Increment, once per server,
// serial or under b.RunParallel. A server whose variable is unset is skipped. Keys expire by
// themselves.
func Benchmarks(b *testing.B, c Candidate, op string, parallel bool) {
	value := bytes.Repeat([]byte{'v'}, valueBytes)
	for _, s := range allServers() {
		b.Run(s.Name, func(b *testing.B) {
			if s.URL == "" {
				b.Skipf("needs %s_TEST_URL", map[string]string{"redis": "REDIS", "valkey": "VALKEY"}[s.Name])
			}
			cl := c.open(b, s.URL)
			ctx := context.Background()
			key := fmt.Sprintf("%s%d", prefix(c.Name), counter.Add(1))
			do, err := operation(ctx, cl, op, key, value)
			if err != nil {
				b.Fatal(err)
			}
			// A client that connects lazily (go-redis) would otherwise dial inside the timed loop.
			if _, _, err := cl.Get(ctx, key+":warm"); err != nil {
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

// operation returns the call one iteration makes, after any seeding the benchmark needs.
func operation(ctx context.Context, cl Client, op, key string, value []byte) (func() error, error) {
	switch op {
	case "Get":
		if err := cl.SetPX(ctx, key, value, benchTTL); err != nil {
			return nil, err
		}
		return func() error {
			_, ok, err := cl.Get(ctx, key)
			if err == nil && !ok {
				err = errors.New("seeded key is absent")
			}
			return err
		}, nil
	case "Set":
		return func() error { return cl.SetPX(ctx, key, value, benchTTL) }, nil
	case "SetIfAbsent":
		var n atomic.Int64
		return func() error {
			_, err := cl.SetNXPX(ctx, key+":"+strconv.FormatInt(n.Add(1), 10), value, benchTTL)
			return err
		}, nil
	case "Increment":
		return func() error {
			_, err := cl.IncrExpire(ctx, key, benchTTL)
			return err
		}, nil
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}
