//go:build integration

package redis_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/valkey-io/valkey-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

// eachServer runs fn once per configured server, in parallel with the others.
func eachServer(t *testing.T, fn func(t *testing.T, srv server)) {
	t.Helper()
	for _, srv := range servers() {
		t.Run(srv.name, func(t *testing.T) {
			skipUnset(t, srv)
			t.Parallel()
			fn(t, srv)
		})
	}
}

// rawClient is a second connection to the server, for commands the Store does not send. It is
// closed when the test ends.
func rawClient(t *testing.T, rawURL string) valkey.Client {
	t.Helper()
	opt, err := valkey.ParseURL(rawURL)
	if err != nil {
		t.Fatalf("ParseURL: %v", err)
	}
	opt.DisableCache = true
	c, err := valkey.NewClient(opt)
	if err != nil {
		t.Fatalf("raw client: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

// prefix is unique to a test, a server and a run, so tests that share a server never see each
// other's keys, and a repeated run (-count) never sees its own leftovers.
func prefix(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("kvtest:%d:%s:", time.Now().UnixNano(), strings.ReplaceAll(t.Name(), "/", ":"))
}

// jsonLog is what a service's logger writes for an error: the fault's own log group.
func jsonLog(err error) string {
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
	return buf.String()
}

func callCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	t.Cleanup(cancel)
	return ctx
}

func pttl(t *testing.T, c valkey.Client, key string) int64 {
	t.Helper()
	n, err := c.Do(callCtx(t), c.B().Pttl().Key(key).Build()).AsInt64()
	if err != nil {
		t.Fatalf("PTTL: %v", err)
	}
	return n
}

func TestIncrement_ForeignKeyWithoutTTL_GetsOne(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		store, raw, ctx, key := open(t, srv.url), rawClient(t, srv.url), callCtx(t), prefix(t)+"counter"
		if err := raw.Do(ctx, raw.B().Set().Key(key).Value("5").Build()).Error(); err != nil {
			t.Fatalf("raw SET: %v", err)
		}
		if got := pttl(t, raw, key); got != -1 {
			t.Fatalf("PTTL before = %d, want -1 (no expiry)", got)
		}

		n, err := store.Increment(ctx, key, time.Minute)

		if err != nil || n != 6 {
			t.Fatalf("Increment() = %d, %v, want 6, nil", n, err)
		}
		if got := pttl(t, raw, key); got <= 0 || got > 60_000 {
			t.Errorf("PTTL = %d ms, want in (0, 60000]: a counter is never left immortal", got)
		}
	})
}

func TestIncrement_NeverExtendsTTL(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		store, raw, ctx, key := open(t, srv.url), rawClient(t, srv.url), callCtx(t), prefix(t)+"counter"
		if _, err := store.Increment(ctx, key, 10*time.Second); err != nil {
			t.Fatalf("Increment() error = %v", err)
		}
		p1 := pttl(t, raw, key)
		time.Sleep(time.Second)

		if _, err := store.Increment(ctx, key, time.Hour); err != nil {
			t.Fatalf("second Increment() error = %v", err)
		}

		if p2 := pttl(t, raw, key); p2 > p1 || p2 <= 0 {
			t.Errorf("PTTL = %d ms after the second Increment, want in (0, %d]: the window is fixed by the first", p2, p1)
		}
	})
}

// Redis 5.0 to 6.2 can replicate a script verbatim (lua-replicate-commands no): PTTL is then a
// non-deterministic command and a write after it is refused, which would leave INCR done with no
// expiry. The setting does not exist on 7.0 or later, so the test skips where CONFIG SET refuses
// it.
func TestIncrement_VerbatimScriptReplication_StillGetsTTL(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		store, raw, ctx, key := open(t, srv.url), rawClient(t, srv.url), callCtx(t), prefix(t)+"counter"
		const setting = "lua-replicate-commands"
		old, err := raw.Do(ctx, raw.B().Arbitrary("CONFIG", "GET", setting).Build()).AsStrMap()
		if err != nil || old[setting] == "" {
			t.Skipf("skipped: the server has no %s setting (%v)", setting, err)
		}
		if err := raw.Do(ctx, raw.B().Arbitrary("CONFIG", "SET", setting, "no").Build()).Error(); err != nil {
			t.Skipf("skipped: the server refuses CONFIG SET %s no: %v", setting, err)
		}
		t.Cleanup(func() {
			if err := raw.Do(context.Background(), raw.B().Arbitrary("CONFIG", "SET", setting, old[setting]).Build()).Error(); err != nil {
				t.Errorf("restoring %s to %q: %v", setting, old[setting], err)
			}
		})

		n, err := store.Increment(ctx, key, time.Minute)

		if err != nil || n != 1 {
			t.Fatalf("Increment() = %d, %v, want 1, nil", n, err)
		}
		if got := pttl(t, raw, key); got <= 0 || got > 60_000 {
			t.Errorf("PTTL = %d ms, want in (0, 60000]: a counter is never left immortal", got)
		}
	})
}

func TestIncrement_AfterScriptFlush(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		store, raw, ctx, key := open(t, srv.url), rawClient(t, srv.url), callCtx(t), prefix(t)+"counter"
		if n, err := store.Increment(ctx, key, time.Minute); err != nil || n != 1 {
			t.Fatalf("first Increment() = %d, %v, want 1, nil", n, err)
		}
		// The store has the script's SHA cached now; the flush makes EVALSHA answer NOSCRIPT.
		if err := raw.Do(ctx, raw.B().ScriptFlush().Build()).Error(); err != nil {
			t.Fatalf("SCRIPT FLUSH: %v", err)
		}

		n, err := store.Increment(ctx, key, time.Minute)

		if err != nil || n != 2 {
			t.Errorf("Increment() after SCRIPT FLUSH = %d, %v, want 2, nil", n, err)
		}
	})
}

func TestWrongType_ErrCommand(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		raw, ctx := rawClient(t, srv.url), callCtx(t)
		key := prefix(t) + "alice@example.com"
		var logs bytes.Buffer
		store, err := redis.Open(ctx, redis.Config{URL: srv.url}, slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = store.Close() })
		logs.Reset() // drop kvstore.opened: what follows is what a failing call logs
		if err := raw.Do(ctx, raw.B().Rpush().Key(key).Element("x").Build()).Error(); err != nil {
			t.Fatalf("raw RPUSH: %v", err)
		}

		_, _, err = store.Get(ctx, key)

		if !fault.Is(err, kvstore.ErrCommand) {
			t.Fatalf("Get() error = %v, want ErrCommand", err)
		}
		const want = "91007 A key-value store command failed op=get reply=WRONGTYPE"
		if got := err.Error(); got != want {
			t.Errorf("Get() error text = %q, want %q", got, want)
		}
		if line := jsonLog(err); strings.Contains(err.Error(), "alice@example.com") || strings.Contains(line, "alice@example.com") {
			t.Errorf("the key reached the error text or its log line: %q", line)
		}
		if logs.Len() != 0 {
			t.Errorf("the store logged %q, want nothing", logs.String())
		}
	})
}

func TestOpen_WrongPassword_NoPassword(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		raw, ctx := rawClient(t, srv.url), callCtx(t)
		user := fmt.Sprintf("kvtest-%d", os.Getpid())
		const right, wrong = "right-S3CRET", "wrong-S3CRET"
		// The user is removed even when the test fails, so a later run never meets it. Registered
		// before SETUSER: DELUSER of a user that does not exist is not an error.
		t.Cleanup(func() {
			if err := raw.Do(context.Background(), raw.B().Arbitrary("ACL", "DELUSER").Args(user).Build()).Error(); err != nil {
				t.Errorf("ACL DELUSER %s: %v", user, err)
			}
		})
		setuser := raw.B().Arbitrary("ACL", "SETUSER").Args(user, "on", ">"+right, "~*", "+@all").Build()
		if err := raw.Do(ctx, setuser).Error(); err != nil {
			t.Fatalf("ACL SETUSER: %v", err)
		}
		u, err := url.Parse(srv.url)
		if err != nil {
			t.Fatalf("parse %q: %v", srv.url, err)
		}
		u.User = url.UserPassword(user, wrong)
		var logs bytes.Buffer

		store, err := redis.Open(ctx, redis.Config{URL: u.String()}, slog.New(slog.NewJSONHandler(&logs, nil)))

		if !fault.Is(err, kvstore.ErrUnavailable) {
			t.Fatalf("Open() error = %v, want ErrUnavailable", err)
		}
		if store != nil {
			t.Errorf("Open() store = %v, want nil", store)
		}
		if got := err.Error(); !strings.Contains(got, "op=open") || !strings.Contains(got, "reply=WRONGPASS") {
			t.Errorf("Open() error text = %q, want op=open and reply=WRONGPASS", got)
		}
		for _, text := range []string{err.Error(), jsonLog(err), logs.String()} {
			if strings.Contains(text, wrong) || strings.Contains(text, right) || strings.Contains(text, user) {
				t.Errorf("a password or the user name reached %q", text)
			}
		}
		if logs.Len() != 0 {
			t.Errorf("Open() logged %q, want nothing", logs.String())
		}
	})
}

// The URL's user and password never reach kvstore.opened, which logs the host and the database
// only.
func TestOpen_LogsNoCredentials(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		raw, ctx := rawClient(t, srv.url), callCtx(t)
		user := fmt.Sprintf("kvtest-opened-%d-%d", os.Getpid(), time.Now().UnixNano())
		const secret = "S3CRET-for-opened"
		t.Cleanup(func() {
			if err := raw.Do(context.Background(), raw.B().Arbitrary("ACL", "DELUSER").Args(user).Build()).Error(); err != nil {
				t.Errorf("ACL DELUSER %s: %v", user, err)
			}
		})
		setuser := raw.B().Arbitrary("ACL", "SETUSER").Args(user, "on", ">"+secret, "~*", "+@all").Build()
		if err := raw.Do(ctx, setuser).Error(); err != nil {
			t.Fatalf("ACL SETUSER: %v", err)
		}
		u, err := url.Parse(srv.url)
		if err != nil {
			t.Fatalf("parse %q: %v", srv.url, err)
		}
		u.User = url.UserPassword(user, secret)
		var logs bytes.Buffer

		store, err := redis.Open(ctx, redis.Config{URL: u.String()}, slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("Open() with the right password: %v", err)
		}
		t.Cleanup(func() { _ = store.Close() })

		if !strings.Contains(logs.String(), `"msg":"kvstore.opened"`) {
			t.Fatalf("Open() logged %q, want kvstore.opened", logs.String())
		}
		if strings.Contains(logs.String(), secret) || strings.Contains(logs.String(), user) {
			t.Errorf("the user or the password reached the log: %q", logs.String())
		}
	})
}

func TestOpen_LogsHostAndDatabase(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		var logs bytes.Buffer
		store, err := redis.Open(callCtx(t), redis.Config{URL: srv.url}, slog.New(slog.NewJSONHandler(&logs, nil)))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		t.Cleanup(func() { _ = store.Close() })
		u, err := url.Parse(srv.url)
		if err != nil {
			t.Fatalf("parse %q: %v", srv.url, err)
		}

		lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
		if len(lines) != 1 {
			t.Fatalf("Open() logged %d lines, want 1: %q", len(lines), logs.String())
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
			t.Fatalf("log line %q is not JSON: %v", lines[0], err)
		}
		// time, level and msg are the handler's; host and database are the only attributes of the store.
		want := map[string]any{"level": "INFO", "msg": "kvstore.opened", "host": u.Host, "database": "0"}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("log %s = %v, want %v", k, got[k], v)
			}
		}
		delete(got, "time")
		if len(got) != len(want) {
			t.Errorf("log line has attributes %v, want only %v", got, want)
		}
	})
}

// A server's reply is reported by its code, and ERR for any reply whose first word is text: a
// denied command inside the script comes back as "ERR ACL failure in script: ...", and the client
// hands the driver that text without the ERR, so a reply taken from its first word would be "ACL".
func TestIncrement_Denied_ReplyIsACodeNotAWord(t *testing.T) {
	tests := []struct {
		name      string
		giveRules []string
		wantText  string
	}{
		{"PEXPIRE denied inside the script", []string{"-pexpire"}, "91007 A key-value store command failed op=increment reply=ERR"},
		{"PTTL denied inside the script", []string{"-pttl"}, "91007 A key-value store command failed op=increment reply=ERR"},
		{"EVALSHA and EVAL denied", []string{"-evalsha", "-eval"}, "91007 A key-value store command failed op=increment reply=NOPERM"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eachServer(t, func(t *testing.T, srv server) {
				raw, ctx := rawClient(t, srv.url), callCtx(t)
				user := fmt.Sprintf("kvtest-%d-%d", os.Getpid(), time.Now().UnixNano())
				const secret = "S3CRET-for-acl"
				t.Cleanup(func() {
					if err := raw.Do(context.Background(), raw.B().Arbitrary("ACL", "DELUSER").Args(user).Build()).Error(); err != nil {
						t.Errorf("ACL DELUSER %s: %v", user, err)
					}
				})
				rules := append([]string{user, "on", ">" + secret, "~*", "+@all"}, tt.giveRules...)
				if err := raw.Do(ctx, raw.B().Arbitrary("ACL", "SETUSER").Args(rules...).Build()).Error(); err != nil {
					t.Fatalf("ACL SETUSER: %v", err)
				}
				u, err := url.Parse(srv.url)
				if err != nil {
					t.Fatalf("parse %q: %v", srv.url, err)
				}
				u.User = url.UserPassword(user, secret)
				store := open(t, u.String())
				key := prefix(t) + "alice@example.com"

				_, err = store.Increment(ctx, key, time.Minute)

				if !fault.Is(err, kvstore.ErrCommand) {
					t.Fatalf("Increment() error = %v, want ErrCommand", err)
				}
				if got := err.Error(); got != tt.wantText {
					t.Errorf("Increment() error text = %q, want %q", got, tt.wantText)
				}
				for _, text := range []string{err.Error(), jsonLog(err)} {
					if strings.Contains(text, "alice@example.com") || strings.Contains(text, secret) {
						t.Errorf("the key or the password reached %q", text)
					}
				}
			})
		})
	}
}
