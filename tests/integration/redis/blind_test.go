//go:build integration

// Blind tests of go.g3deon.com/pkgs/kvstore/redis against real Redis and Valkey servers, written
// from the public headers (go doc -all of redis, kvstore, kvstoretest and fault), ERRORS.md and
// CONVENTIONS.md only, never from the code. A raw valkey-go client checks what reached the server.
package redis_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/kvstoretest"
	"go.g3deon.com/pkgs/kvstore/redis"
)

const blindBound = 10 * time.Second

// blindServers lists the servers the environment names; a test runs once on each.
var blindServers = []struct {
	name     string
	variable string
}{
	{name: "redis", variable: "REDIS_TEST_URL"},
	{name: "valkey", variable: "VALKEY_TEST_URL"},
}

var blindSeq atomic.Int64

func blindEnv(name string) string { return os.Getenv(name) }

func blindPassword(u *url.URL) string {
	if u.User == nil {
		return ""
	}
	p, _ := u.User.Password()
	return p
}

// blindPrefix is a key prefix no other test or run uses.
func blindPrefix() string {
	return fmt.Sprintf("blind:%d:%d:", time.Now().UnixNano(), blindSeq.Add(1))
}

// blindEach runs fn on each server whose variable is set, and skips when none is.
func blindEach(t *testing.T, fn func(t *testing.T, raw string)) {
	t.Helper()
	ran := false
	for _, srv := range blindServers {
		raw := blindEnv(srv.variable)
		if raw == "" {
			continue
		}
		ran = true
		t.Run(srv.name, func(t *testing.T) {
			t.Parallel()
			fn(t, raw)
		})
	}
	if !ran {
		t.Skip("neither REDIS_TEST_URL nor VALKEY_TEST_URL is set")
	}
}

// blindWithDB returns raw with its database number replaced.
func blindWithDB(t *testing.T, raw string, db int) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	u.Path = "/" + strconv.Itoa(db)
	return u.String()
}

// blindWithUser returns raw with its credentials replaced.
func blindWithUser(t *testing.T, raw, user, password string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	u.User = url.UserPassword(user, password)
	return u.String()
}

func blindHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	if u.Port() == "" {
		return net.JoinHostPort(u.Hostname(), "6379")
	}
	return u.Host
}

type blindLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *blindLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func blindLogger() (*slog.Logger, *blindLog) {
	l := &blindLog{}
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug})), l
}

// blindOpen opens a store on raw and closes it when the test ends.
func blindOpen(t *testing.T, raw string) (*redis.Store, *blindLog) {
	t.Helper()
	logger, logs := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	s, err := redis.Open(ctx, redis.Config{URL: raw}, logger)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, logs
}

// blindRaw is a plain client on raw's server and database, for checks behind the store's back.
func blindRaw(t *testing.T, raw string) valkey.Client {
	t.Helper()
	opt, err := valkey.ParseURL(raw)
	if err != nil {
		t.Fatalf("ParseURL: %v", err)
	}
	opt.ForceSingleClient = true
	opt.DisableCache = true
	c, err := valkey.NewClient(opt)
	if err != nil {
		t.Fatalf("raw client: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

func blindDo(t *testing.T, c valkey.Client, args ...string) valkey.ValkeyResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	return c.Do(ctx, c.B().Arbitrary(args...).Build())
}

func blindCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	t.Cleanup(cancel)
	return ctx
}

func blindPTTL(t *testing.T, c valkey.Client, key string) int64 {
	t.Helper()
	n, err := blindDo(t, c, "PTTL", key).AsInt64()
	if err != nil {
		t.Fatalf("PTTL: %v", err)
	}
	return n
}

func TestBlindConformance(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		kvstoretest.Run(t, func(t *testing.T) (kvstore.Store, func(time.Duration)) {
			s, _ := blindOpen(t, raw)
			return s, time.Sleep
		})
	})
}

func TestBlindOpenLogsOpened(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		_, logs := blindOpen(t, blindWithDB(t, raw, 3))
		out := strings.TrimSpace(logs.String())
		if strings.Contains(out, "\n") {
			t.Fatalf("Open logged more than one line:\n%s", out)
		}
		host := blindHost(t, raw)
		for _, want := range []string{`"level":"INFO"`, `"msg":"kvstore.opened"`, `"host":"` + host + `"`} {
			if !strings.Contains(out, want) {
				t.Errorf("log line %s lacks %s", out, want)
			}
		}
		if !strings.Contains(out, `"database":3`) && !strings.Contains(out, `"database":"3"`) {
			t.Errorf("log line %s lacks database 3", out)
		}
		if u, _ := url.Parse(raw); u.User != nil {
			if p, ok := u.User.Password(); ok && p != "" && strings.Contains(out, p) {
				t.Errorf("log line holds the password")
			}
		}
	})
}

func TestBlindCallsLogNothing(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, logs := blindOpen(t, raw)
		before := logs.String()
		ctx := blindCtx(t)
		p := blindPrefix()
		_ = s.Set(ctx, p+"a", []byte("x"), time.Second)
		_, _, _ = s.Get(ctx, p+"a")
		_, _ = s.Increment(ctx, p+"a", time.Second) // fails: not an integer
		_, _ = s.SetIfAbsent(ctx, p+"b", nil, time.Second)
		_ = s.Delete(ctx, p+"b")
		_ = s.Set(ctx, "", nil, time.Second) // refused
		if got := logs.String(); got != before {
			t.Errorf("calls logged: %s", strings.TrimPrefix(got, before))
		}
	})
}

func TestBlindDatabaseNumber(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s5, _ := blindOpen(t, blindWithDB(t, raw, 5))
		s6, _ := blindOpen(t, blindWithDB(t, raw, 6))
		raw5 := blindRaw(t, blindWithDB(t, raw, 5))
		key := blindPrefix() + "db"
		ctx := blindCtx(t)
		if err := s5.Set(ctx, key, []byte("five"), 10*time.Second); err != nil {
			t.Fatalf("Set: %v", err)
		}
		if _, found, err := s6.Get(ctx, key); err != nil || found {
			t.Errorf("database 6 sees database 5's key: found=%v err=%v", found, err)
		}
		got, err := blindDo(t, raw5, "GET", key).ToString()
		if err != nil || got != "five" {
			t.Errorf("raw GET in database 5 = %q, %v; want five", got, err)
		}
	})
}

func TestBlindAnyBytesReachTheServerAsThey(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		ctx := blindCtx(t)
		key := blindPrefix() + "\x00\n\xff\r\n é"
		value := []byte("\x00\r\n\xff$-1\r\n")
		if err := s.Set(ctx, key, value, 10*time.Second); err != nil {
			t.Fatalf("Set: %v", err)
		}
		got, err := blindDo(t, c, "GET", key).AsBytes()
		if err != nil || !bytes.Equal(got, value) {
			t.Errorf("raw GET = %q, %v; want %q", got, err, value)
		}
		big := bytes.Repeat([]byte{0xab}, kvstore.MaxValueBytes)
		if err := s.Set(ctx, key, big, 10*time.Second); err != nil {
			t.Fatalf("Set 1 MiB: %v", err)
		}
		back, found, err := s.Get(ctx, key)
		if err != nil || !found || !bytes.Equal(back, big) {
			t.Errorf("Get 1 MiB: found=%v len=%d err=%v", found, len(back), err)
		}
	})
}

func TestBlindSetSendsMilliseconds(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		ctx := blindCtx(t)
		p := blindPrefix()
		if err := s.Set(ctx, p+"set", []byte("v"), 10*time.Second); err != nil {
			t.Fatalf("Set: %v", err)
		}
		if ttl := blindPTTL(t, c, p+"set"); ttl <= 9000 || ttl > 10000 {
			t.Errorf("PTTL after Set(10s) = %d ms, want (9000, 10000]", ttl)
		}
		if ok, err := s.SetIfAbsent(ctx, p+"nx", []byte("v"), 20*time.Second); err != nil || !ok {
			t.Fatalf("SetIfAbsent: %v %v", ok, err)
		}
		if ttl := blindPTTL(t, c, p+"nx"); ttl <= 19000 || ttl > 20000 {
			t.Errorf("PTTL after SetIfAbsent(20s) = %d ms, want (19000, 20000]", ttl)
		}
		// The longest Duration is accepted: no maximum TTL.
		if err := s.Set(ctx, p+"max", []byte("v"), time.Duration(1<<63-1)); err != nil {
			t.Errorf("Set with the longest Duration: %v", err)
		}
		if ttl := blindPTTL(t, c, p+"max"); ttl < int64(200*365*24*time.Hour/time.Millisecond) {
			t.Errorf("PTTL after the longest Duration = %d ms", ttl)
		}
		_ = s.Delete(ctx, p+"max")
	})
}

func TestBlindIncrementGivesTTLToCounterWithoutOne(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		ctx := blindCtx(t)
		key := blindPrefix() + "noexp"
		if err := blindDo(t, c, "SET", key, "41").Error(); err != nil {
			t.Fatalf("raw SET: %v", err)
		}
		n, err := s.Increment(ctx, key, 10*time.Second)
		if err != nil || n != 42 {
			t.Fatalf("Increment = %d, %v; want 42", n, err)
		}
		if ttl := blindPTTL(t, c, key); ttl <= 9000 || ttl > 10000 {
			t.Errorf("PTTL after Increment on a counter with no expiry = %d, want (9000, 10000]", ttl)
		}
	})
}

func TestBlindIncrementNeverExtends(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		ctx := blindCtx(t)
		key := blindPrefix() + "win"
		if err := blindDo(t, c, "SET", key, "-5", "PX", "100000").Error(); err != nil {
			t.Fatalf("raw SET: %v", err)
		}
		n, err := s.Increment(ctx, key, time.Hour)
		if err != nil || n != -4 {
			t.Fatalf("Increment = %d, %v; want -4", n, err)
		}
		if ttl := blindPTTL(t, c, key); ttl > 100000 || ttl < 90000 {
			t.Errorf("PTTL = %d; Increment must keep the existing 100s expiry", ttl)
		}
		got, _ := blindDo(t, c, "GET", key).ToString()
		if got != "-4" {
			t.Errorf("stored count = %q, want canonical -4", got)
		}
	})
}

func TestBlindIncrementRefusals(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		tests := []struct {
			name       string
			giveValue  string
			wantReason string
		}{
			{name: "text", giveValue: "blind-value", wantReason: "Not an integer"},
			{name: "empty", giveValue: "", wantReason: "Not an integer"},
			{name: "leading zero", giveValue: "01", wantReason: "Not an integer"},
			{name: "plus", giveValue: "+5", wantReason: "Not an integer"},
			{name: "space", giveValue: " 5", wantReason: "Not an integer"},
			{name: "minus zero", giveValue: "-0", wantReason: "Not an integer"},
			{name: "too big", giveValue: "9223372036854775808", wantReason: "Not an integer"},
			{name: "largest int64", giveValue: "9223372036854775807", wantReason: "Overflow"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				ctx := blindCtx(t)
				key := blindPrefix() + "nc"
				if err := s.Set(ctx, key, []byte(tt.giveValue), 30*time.Second); err != nil {
					t.Fatalf("Set: %v", err)
				}
				before := blindPTTL(t, c, key)
				n, err := s.Increment(ctx, key, time.Hour)
				if n != 0 {
					t.Errorf("Increment returned %d with its error", n)
				}
				want := "91002 The value is not a counter op=increment reason=" + tt.wantReason
				if err == nil || err.Error() != want {
					t.Fatalf("error = %v, want %q", err, want)
				}
				if !fault.Is(err, kvstore.ErrNotCounter) || !fault.Expected(err) {
					t.Errorf("error is not an expected 91002")
				}
				if errors.Unwrap(err) != nil {
					t.Errorf("91002 keeps no server text as cause: %v", errors.Unwrap(err))
				}
				got, found, gerr := s.Get(ctx, key)
				if gerr != nil || !found || string(got) != tt.giveValue {
					t.Errorf("value after the refusal = %q found=%v err=%v; want it unchanged", got, found, gerr)
				}
				if after := blindPTTL(t, c, key); after > before || after < before-5000 {
					t.Errorf("expiry changed: PTTL %d before, %d after", before, after)
				}
			})
		}
	})
}

func TestBlindWrongTypeIsCommandFault(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		key := blindPrefix() + "list-blindsecret"
		if err := blindDo(t, c, "RPUSH", key, "blind-item").Error(); err != nil {
			t.Fatalf("raw RPUSH: %v", err)
		}
		if err := blindDo(t, c, "PEXPIRE", key, "30000").Error(); err != nil {
			t.Fatalf("raw PEXPIRE: %v", err)
		}
		ctx := blindCtx(t)
		tests := []struct {
			op   string
			call func() error
		}{
			{op: "get", call: func() error { _, _, err := s.Get(ctx, key); return err }},
			{op: "increment", call: func() error { _, err := s.Increment(ctx, key, time.Second); return err }},
		}
		for _, tt := range tests {
			err := tt.call()
			want := "91007 A key-value store command failed op=" + tt.op + " reply=WRONGTYPE"
			if err == nil || err.Error() != want {
				t.Errorf("%s on a list: error = %v, want %q", tt.op, err, want)
				continue
			}
			if !fault.Is(err, kvstore.ErrCommand) || fault.Expected(err) || errors.Unwrap(err) != nil {
				t.Errorf("%s: want an unexpected 91007 with no cause", tt.op)
			}
		}
		// Set replaces whatever the key held, and Delete removes it.
		if err := s.Set(ctx, key, []byte("v"), time.Second); err != nil {
			t.Errorf("Set over a list: %v", err)
		}
		if err := s.Delete(ctx, key); err != nil {
			t.Errorf("Delete: %v", err)
		}
	})
}

func TestBlindScriptFlushCostsOneEval(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		s, _ := blindOpen(t, raw)
		c := blindRaw(t, raw)
		ctx := blindCtx(t)
		key := blindPrefix() + "flush"
		for want := int64(1); want <= 3; want++ {
			if err := blindDo(t, c, "SCRIPT", "FLUSH").Error(); err != nil {
				t.Fatalf("SCRIPT FLUSH: %v", err)
			}
			n, err := s.Increment(ctx, key, 10*time.Second)
			if err != nil || n != want {
				t.Fatalf("Increment after SCRIPT FLUSH = %d, %v; want %d", n, err, want)
			}
		}
	})
}

// blindACLUser creates a user with the rules, removed when the test ends.
func blindACLUser(t *testing.T, c valkey.Client, password string, rules ...string) string {
	t.Helper()
	name := fmt.Sprintf("blind-%d-%d", time.Now().UnixNano(), blindSeq.Add(1))
	args := append([]string{"ACL", "SETUSER", name, "reset", "on", ">" + password, "~*"}, rules...)
	if err := blindDo(t, c, args...).Error(); err != nil {
		t.Fatalf("ACL SETUSER: %v", err)
	}
	t.Cleanup(func() { _ = blindDo(t, c, "ACL", "DELUSER", name).Error() })
	return name
}

func TestBlindWrongPassword(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		c := blindRaw(t, raw)
		name := blindACLUser(t, c, "blind-right-password", "+@all")
		const wrong = "blind-wrong-password-zq"
		logger, logs := blindLogger()
		target := blindWithUser(t, raw, name, wrong)
		s, err := redis.Open(blindCtx(t), redis.Config{URL: target}, logger)
		if s != nil {
			_ = s.Close()
			t.Errorf("Open returned a store with its error")
		}
		host := blindHost(t, raw)
		want := "91006 The key-value store is unavailable op=open host=" + host + " reply=WRONGPASS"
		if err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %q", err, want)
		}
		if errors.Unwrap(err) != nil {
			t.Errorf("a server reply is never kept as a cause: %v", errors.Unwrap(err))
		}
		for _, secret := range []string{wrong, name} {
			if strings.Contains(err.Error(), secret) || strings.Contains(logs.String(), secret) {
				t.Errorf("error or log holds %q", secret)
			}
		}
		if logs.String() != "" {
			t.Errorf("a failed Open logged: %s", logs)
		}
	})
}

func TestBlindNoPermIsCommandFault(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		c := blindRaw(t, raw)
		const password = "blind-np-password"
		name := blindACLUser(t, c, password, "+get", "+ping", "+hello", "+client", "+select", "+auth", "+del")
		s, _ := blindOpen(t, blindWithUser(t, raw, name, password))
		ctx := blindCtx(t)
		key := blindPrefix() + "np"
		if _, _, err := s.Get(ctx, key); err != nil {
			t.Fatalf("Get is allowed: %v", err)
		}
		tests := []struct {
			op   string
			call func() error
		}{
			{op: "set", call: func() error { return s.Set(ctx, key, []byte("v"), time.Second) }},
			{op: "setIfAbsent", call: func() error { _, err := s.SetIfAbsent(ctx, key, []byte("v"), time.Second); return err }},
			{op: "increment", call: func() error { _, err := s.Increment(ctx, key, time.Second); return err }},
		}
		for _, tt := range tests {
			err := tt.call()
			want := "91007 A key-value store command failed op=" + tt.op + " reply=NOPERM"
			if err == nil || err.Error() != want {
				t.Errorf("%s without permission: error = %v, want %q", tt.op, err, want)
				continue
			}
			if strings.Contains(err.Error(), name) || strings.Contains(err.Error(), key) {
				t.Errorf("%s: error holds the user name or the key", tt.op)
			}
		}
	})
}

// blindProxy forwards TCP to a server; down() cuts every connection and refuses new ones until
// up() is called, without closing the listener, so the address stays the same.
type blindProxy struct {
	addr   string
	target string

	mu    sync.Mutex
	down  bool
	conns []net.Conn
}

func blindStartProxy(t *testing.T, target string) *blindProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &blindProxy{addr: ln.Addr().String(), target: target}
	t.Cleanup(func() {
		_ = ln.Close()
		p.cut()
	})
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			isDown := p.down
			p.mu.Unlock()
			if isDown {
				_ = in.Close()
				continue
			}
			out, err := net.DialTimeout("tcp", target, blindBound)
			if err != nil {
				_ = in.Close()
				continue
			}
			p.mu.Lock()
			if p.down { // cut while this connection was being dialled
				p.mu.Unlock()
				_ = in.Close()
				_ = out.Close()
				continue
			}
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(out, in); _ = out.Close() }()
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
		}
	}()
	return p
}

func (p *blindProxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = true
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.conns = nil
}

func (p *blindProxy) up() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = false
}

func TestBlindServerDownAndBack(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		proxy := blindStartProxy(t, blindHost(t, raw))
		u, _ := url.Parse(raw)
		u.Host = proxy.addr
		s, logs := blindOpen(t, u.String())
		before := logs.String()
		key := blindPrefix() + "down"
		if err := s.Set(blindCtx(t), key, []byte("v"), 30*time.Second); err != nil {
			t.Fatalf("Set before the cut: %v", err)
		}

		proxy.cut()

		// A write whose connection is gone fails with 91006, a network cause and no secret.
		for _, op := range []string{"set", "setIfAbsent", "increment", "delete"} {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			start := time.Now()
			err := blindCallOp(ctx, s, op, key)
			elapsed := time.Since(start)
			cancel()
			if elapsed > 4*time.Second {
				t.Errorf("%s took %v on a 3s context", op, elapsed)
			}
			switch {
			case fault.Is(err, kvstore.ErrUnavailable):
				if want := "91006 The key-value store is unavailable op=" + op; !strings.HasPrefix(err.Error(), want) {
					t.Errorf("%s: error text = %q, want it to start %q", op, err, want)
				}
				if strings.Contains(err.Error(), "host=") {
					t.Errorf("%s: host is only for op open: %q", op, err)
				}
			case fault.Is(err, kvstore.ErrTimeout):
				t.Logf("%s ran out of its context while the server was down: %v", op, err)
			default:
				t.Errorf("%s while down: error = %v, want 91006 (or 91005 at the deadline)", op, err)
				continue
			}
			if p := blindPassword(u); p != "" && strings.Contains(err.Error(), p) {
				t.Errorf("%s: error holds the password", op)
			}
			if strings.Contains(err.Error(), key) {
				t.Errorf("%s: error holds the key", op)
			}
		}

		// A Get with a deadline returns by it.
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		start := time.Now()
		_, _, err := s.Get(ctx, key)
		elapsed := time.Since(start)
		cancel()
		if elapsed > 2500*time.Millisecond {
			t.Errorf("Get took %v on a 1.5s context", elapsed)
		}
		if !fault.Is(err, kvstore.ErrTimeout) && !fault.Is(err, kvstore.ErrUnavailable) {
			t.Errorf("Get while down: error = %v, want 91005 or 91006", err)
		} else {
			t.Logf("Get while down, after %v of a 1.5s context: %v", elapsed, err)
		}

		proxy.up()

		// The store works again with no action from the program.
		deadline := time.Now().Add(blindBound)
		var lastErr error
		for time.Now().Before(deadline) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			lastErr = s.Set(ctx, key, []byte("back"), 30*time.Second)
			cancel()
			if lastErr == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if lastErr != nil {
			t.Fatalf("the store did not work again within %v: %v", blindBound, lastErr)
		}
		got, found, err := s.Get(blindCtx(t), key)
		if err != nil || !found || string(got) != "back" {
			t.Errorf("Get after the server came back = %q %v %v", got, found, err)
		}
		if logs.String() != before {
			t.Errorf("failures were logged: %s", strings.TrimPrefix(logs.String(), before))
		}
	})
}

func blindCallOp(ctx context.Context, s kvstore.Store, op, key string) error {
	var err error
	switch op {
	case "get":
		_, _, err = s.Get(ctx, key)
	case "set":
		err = s.Set(ctx, key, []byte("v"), 30*time.Second)
	case "setIfAbsent":
		_, err = s.SetIfAbsent(ctx, key, []byte("v"), 30*time.Second)
	case "increment":
		_, err = s.Increment(ctx, key, 30*time.Second)
	case "delete":
		err = s.Delete(ctx, key)
	}
	return err
}

func TestBlindCloseThenCalls(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		logger, _ := blindLogger()
		s, err := redis.Open(blindCtx(t), redis.Config{URL: raw}, logger)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := s.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
		for _, op := range []string{"get", "set", "setIfAbsent", "increment", "delete"} {
			err := blindCallOp(blindCtx(t), s, op, "k")
			want := "91003 The key-value store is closed op=" + op
			if err == nil || err.Error() != want {
				t.Errorf("%s after Close: error = %v, want %q", op, err, want)
			}
		}
	})
}

func TestBlindConcurrentSetIfAbsentAndIncrement(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		a, _ := blindOpen(t, raw)
		b, _ := blindOpen(t, raw)
		stores := []kvstore.Store{a, b}
		p := blindPrefix()
		const workers = 40
		var wg sync.WaitGroup
		var stored atomic.Int64
		errs := make(chan error, 2*workers)
		for i := range workers {
			wg.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), blindBound)
				defer cancel()
				s := stores[i%2]
				ok, err := s.SetIfAbsent(ctx, p+"once", []byte{byte(i)}, 30*time.Second)
				if err != nil {
					errs <- err
					return
				}
				if ok {
					stored.Add(1)
				}
				if _, err := s.Increment(ctx, p+"count", 30*time.Second); err != nil {
					errs <- err
				}
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("concurrent call: %v", err)
		}
		if got := stored.Load(); got != 1 {
			t.Errorf("%d SetIfAbsent calls stored, want exactly one", got)
		}
		v, found, err := a.Get(blindCtx(t), p+"count")
		if err != nil || !found || string(v) != strconv.Itoa(workers) {
			t.Errorf("count = %q found=%v err=%v; want %d", v, found, err, workers)
		}
	})
}

func TestBlindGetWaitsForTheServer(t *testing.T) {
	blindEach(t, func(t *testing.T, raw string) {
		proxy := blindStartProxy(t, blindHost(t, raw))
		u, _ := url.Parse(raw)
		u.Host = proxy.addr
		s, _ := blindOpen(t, u.String())
		key := blindPrefix() + "wait"
		if err := s.Set(blindCtx(t), key, []byte("kept"), 60*time.Second); err != nil {
			t.Fatalf("Set: %v", err)
		}
		proxy.cut()
		time.AfterFunc(1500*time.Millisecond, proxy.up)
		// A read is retried after a lost connection for as long as the context allows; 8 s is
		// enough for the server to come back after 1.5 s with a back-off of up to a second.
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		v, found, err := s.Get(ctx, key)
		if err != nil || !found || string(v) != "kept" {
			t.Errorf("Get across a 1.5s outage with an 8s context = %q %v %v; want it to wait and read kept", v, found, err)
		}
	})
}
