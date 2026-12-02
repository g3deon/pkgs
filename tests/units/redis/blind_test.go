// Blind tests of go.g3deon.com/pkgs/kvstore/redis, written from its public header (go doc -all),
// kvstore's and fault's headers, ERRORS.md and CONVENTIONS.md only, never from the code. They need
// no server: Open's refusals, the settings' tags, the nil logger, what errors and logs never hold,
// and, against a small fake RESP server, how replies are classified.
package redis_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

// blindUser and blindSecret go into URLs so every error and log line can be searched for them.
const (
	blindUser   = "blinduserzq"
	blindSecret = "blindsecretxk"
)

// blindBound bounds every wait in this file.
const blindBound = 5 * time.Second

// blindLog is a JSON logger whose output a test reads back.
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

// blindClosedPort returns an address on which nothing listens.
func blindClosedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// blindNoSecrets fails when s holds the URL's user name or password.
func blindNoSecrets(t *testing.T, what, s string) {
	t.Helper()
	for _, secret := range []string{blindUser, blindSecret} {
		if strings.Contains(s, secret) {
			t.Errorf("%s holds %q: %s", what, secret, s)
		}
	}
}

func TestBlindOpenPanicsOnNilLogger(t *testing.T) {
	t.Parallel()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Open with a nil logger did not panic")
		}
		if !strings.Contains(strings.ToLower(fmt.Sprint(r)), "logger") {
			t.Errorf("panic %q does not name the logger", fmt.Sprint(r))
		}
	}()
	_, _ = redis.Open(context.Background(), redis.Config{URL: "redis://" + blindClosedPort(t)}, nil)
}

func TestBlindConfigTags(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(redis.Config{})
	if typ.NumField() != 1 {
		t.Fatalf("Config has %d fields, the header says one", typ.NumField())
	}
	f := typ.Field(0)
	if f.Name != "URL" || f.Type.Kind() != reflect.String {
		t.Fatalf("Config's field is %s %s, want URL string", f.Name, f.Type)
	}
	if got := f.Tag.Get("env"); got != "REDIS_URL" {
		t.Errorf("env tag = %q, want REDIS_URL", got)
	}
	if got := f.Tag.Get("required"); got != "true" {
		t.Errorf("required tag = %q, want true", got)
	}
	if _, ok := f.Tag.Lookup("yaml"); ok {
		t.Errorf("URL has a yaml tag (%q); it is a secret read from the environment only", f.Tag.Get("yaml"))
	}
}

func TestBlindOpenRefusesInvalidURL(t *testing.T) {
	t.Parallel()
	const invalid = "91008 Invalid key-value store setting setting=URL reason=Invalid URL"
	tests := []struct {
		name string
		give string
		want string
	}{
		{name: "empty", give: "", want: "91008 Invalid key-value store setting setting=URL reason=Empty"},
		{name: "does not parse", give: "redis://" + blindUser + ":" + blindSecret + "@127.0.0.1:6379/0%zz", want: invalid},
		{name: "bad port", give: "redis://" + blindUser + ":" + blindSecret + "@127.0.0.1:port/0", want: invalid},
		{name: "control character", give: "redis://" + blindUser + ":" + blindSecret + "@127.0.0.1\x7f:6379", want: invalid},
		{name: "http scheme", give: "http://" + blindUser + ":" + blindSecret + "@127.0.0.1:6379", want: invalid},
		{name: "valkey scheme", give: "valkey://" + blindUser + ":" + blindSecret + "@127.0.0.1:6379", want: invalid},
		{name: "unix scheme", give: "unix:///tmp/" + blindSecret + ".sock", want: invalid},
		{name: "no scheme", give: blindUser + ":" + blindSecret + "@127.0.0.1:6379", want: invalid},
		{name: "tcp scheme", give: "tcp://127.0.0.1:6379", want: invalid},
		{name: "database not a number", give: "redis://" + blindUser + ":" + blindSecret + "@127.0.0.1:6379/" + blindSecret, want: invalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logger, logs := blindLogger()
			ctx, cancel := context.WithTimeout(context.Background(), blindBound)
			defer cancel()
			store, err := redis.Open(ctx, redis.Config{URL: tt.give}, logger)
			if store != nil {
				_ = store.Close()
				t.Errorf("Open returned a store with its error")
			}
			if err == nil {
				t.Fatalf("Open(%q) = nil error, want %s", tt.give, tt.want)
			}
			if !fault.Is(err, kvstore.ErrInvalidConfig) {
				t.Errorf("error %q is not 91008", err)
			}
			if got := err.Error(); got != tt.want {
				t.Errorf("error text = %q, want %q", got, tt.want)
			}
			if !fault.Expected(err) {
				t.Errorf("91008 is an expected fault (kind InvalidArgument)")
			}
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Errorf("kind = %v, want InvalidArgument", fault.CodeOf(err).Kind())
			}
			if cause := errors.Unwrap(err); cause != nil {
				t.Errorf("91008 has no cause, got %v", cause)
			}
			blindNoSecrets(t, "error", err.Error())
			if logs.String() != "" {
				t.Errorf("a failed Open logged: %s", logs)
			}
		})
	}
}

func TestBlindOpenEndedContextMakesNoConnection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveCtx  func() context.Context
		wantCode fault.Code
		wantText string
		wantErr  error
	}{
		{
			name: "canceled",
			giveCtx: func() context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
			wantCode: kvstore.ErrCanceled,
			wantText: "91004 The key-value store call was canceled op=open",
			wantErr:  context.Canceled,
		},
		{
			name: "deadline passed",
			giveCtx: func() context.Context {
				ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				_ = cancel
				return ctx
			},
			wantCode: kvstore.ErrTimeout,
			wantText: "91005 The key-value store did not answer in time op=open",
			wantErr:  context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatalf("listen: %v", err)
			}
			defer ln.Close()
			accepted := make(chan struct{}, 1)
			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				accepted <- struct{}{}
				_ = c.Close()
			}()
			logger, logs := blindLogger()
			url := "redis://" + blindUser + ":" + blindSecret + "@" + ln.Addr().String() + "/2"
			start := time.Now()
			store, err := redis.Open(tt.giveCtx(), redis.Config{URL: url}, logger)
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("Open on an ended context took %v; it returns at once", elapsed)
			}
			if store != nil {
				_ = store.Close()
				t.Errorf("Open returned a store with its error")
			}
			if !fault.Is(err, tt.wantCode) {
				t.Fatalf("error = %v, want %v", err, tt.wantCode)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("error %q does not wrap %v", err, tt.wantErr)
			}
			if !strings.HasPrefix(err.Error(), tt.wantText) {
				t.Errorf("error text = %q, want it to start %q", err, tt.wantText)
			}
			if strings.Contains(err.Error(), "host=") {
				t.Errorf("an ended context gives op only, no host: %q", err)
			}
			blindNoSecrets(t, "error", err.Error())
			select {
			case <-accepted:
				t.Errorf("Open on an ended context made a connection")
			case <-time.After(300 * time.Millisecond):
			}
			if logs.String() != "" {
				t.Errorf("a failed Open logged: %s", logs)
			}
		})
	}
}

// blindSilent accepts connections, reads whatever comes and never answers. Each accepted
// connection's end (EOF or error) is sent on closed.
func blindSilent(t *testing.T) (addr string, closed <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ch := make(chan struct{}, 16)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
				ch <- struct{}{}
			}()
		}
	}()
	return ln.Addr().String(), ch
}

func TestBlindOpenSilentServerEndsWithContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveCtx  func() (context.Context, context.CancelFunc)
		wantCode fault.Code
		wantText string
		wantErr  error
	}{
		{
			name: "deadline",
			giveCtx: func() (context.Context, context.CancelFunc) {
				return context.WithTimeout(context.Background(), 300*time.Millisecond)
			},
			wantCode: kvstore.ErrTimeout,
			wantText: "91005 The key-value store did not answer in time op=open",
			wantErr:  context.DeadlineExceeded,
		},
		{
			name: "cancel",
			giveCtx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				time.AfterFunc(300*time.Millisecond, cancel)
				return ctx, cancel
			},
			wantCode: kvstore.ErrCanceled,
			wantText: "91004 The key-value store call was canceled op=open",
			wantErr:  context.Canceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			addr, closed := blindSilent(t)
			logger, logs := blindLogger()
			ctx, cancel := tt.giveCtx()
			defer cancel()
			url := "redis://" + blindUser + ":" + blindSecret + "@" + addr
			start := time.Now()
			store, err := redis.Open(ctx, redis.Config{URL: url}, logger)
			elapsed := time.Since(start)
			if store != nil {
				_ = store.Close()
				t.Errorf("Open returned a store with its error")
			}
			if elapsed > 300*time.Millisecond+time.Second {
				t.Errorf("Open took %v after a 300ms context; it returns by the context's end", elapsed)
			}
			if !fault.Is(err, tt.wantCode) {
				t.Fatalf("error = %v, want %v", err, tt.wantCode)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("error %q does not wrap %v", err, tt.wantErr)
			}
			if !strings.HasPrefix(err.Error(), tt.wantText) {
				t.Errorf("error text = %q, want it to start %q", err, tt.wantText)
			}
			if strings.Contains(err.Error(), "host=") {
				t.Errorf("a context that ends first gives op only, no host: %q", err)
			}
			blindNoSecrets(t, "error", err.Error())
			select {
			case <-closed:
			case <-time.After(blindBound):
				t.Errorf("a failed Open did not close its connection within %v", blindBound)
			}
			if logs.String() != "" {
				t.Errorf("a failed Open logged: %s", logs)
			}
		})
	}
}

func TestBlindOpenUnreachableServer(t *testing.T) {
	t.Parallel()
	addr := blindClosedPort(t)
	logger, logs := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	url := "redis://" + blindUser + ":" + blindSecret + "@" + addr + "/3"
	store, err := redis.Open(ctx, redis.Config{URL: url}, logger)
	if store != nil {
		_ = store.Close()
		t.Errorf("Open returned a store with its error")
	}
	if !fault.Is(err, kvstore.ErrUnavailable) {
		t.Fatalf("error = %v, want 91006", err)
	}
	want := "91006 The key-value store is unavailable op=open host=" + addr + ": "
	if !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error text = %q, want it to start %q", err, want)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("error text %q does not carry the network error", err)
	}
	var netErr *net.OpError
	if !errors.As(err, &netErr) {
		t.Errorf("error %q does not have the network error as its cause", err)
	}
	if strings.Contains(err.Error(), "reply=") {
		t.Errorf("a network error has no reply pair: %q", err)
	}
	if fault.Expected(err) {
		t.Errorf("91006 is not an expected fault")
	}
	blindNoSecrets(t, "error", err.Error())
	if logs.String() != "" {
		t.Errorf("a failed Open logged: %s", logs)
	}
}

func TestBlindOpenDefaultPort(t *testing.T) {
	t.Parallel()
	if c, err := net.DialTimeout("tcp", "127.0.0.1:6379", 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Skip("something listens on 127.0.0.1:6379")
	}
	logger, _ := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	store, err := redis.Open(ctx, redis.Config{URL: "redis://" + blindUser + ":" + blindSecret + "@127.0.0.1"}, logger)
	if store != nil {
		_ = store.Close()
	}
	if !fault.Is(err, kvstore.ErrUnavailable) {
		t.Fatalf("error = %v, want 91006", err)
	}
	if want := "op=open host=127.0.0.1:6379: "; !strings.Contains(err.Error(), want) {
		t.Errorf("error text = %q, want the default port in %q", err, want)
	}
	blindNoSecrets(t, "error", err.Error())
}

func TestBlindOpenRedissUnreachable(t *testing.T) {
	t.Parallel()
	addr := blindClosedPort(t)
	logger, _ := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	store, err := redis.Open(ctx, redis.Config{URL: "rediss://" + blindUser + ":" + blindSecret + "@" + addr}, logger)
	if store != nil {
		_ = store.Close()
	}
	if fault.Is(err, kvstore.ErrInvalidConfig) {
		t.Fatalf("rediss is an accepted scheme, got %v", err)
	}
	if !fault.Is(err, kvstore.ErrUnavailable) {
		t.Fatalf("error = %v, want 91006", err)
	}
	if want := "op=open host=" + addr; !strings.Contains(err.Error(), want) {
		t.Errorf("error text = %q, want %q", err, want)
	}
	blindNoSecrets(t, "error", err.Error())
}

// ---------------------------------------------------------------------------------------------
// A fake RESP server. It answers the handshake (HELLO, PING, CLIENT, SELECT, AUTH) as a server
// would and every other command with what the test scripts, so the classification of replies can
// be checked without a real server.

// blindReply is what the fake answers a command with: raw RESP bytes, or nothing (hang) when
// empty and hang is set.
type blindReply func(args []string) string

type blindFake struct {
	addr string
	// gate, when not nil, holds the fake from reading anything after the PING until it is closed.
	gate chan struct{}

	mu       sync.Mutex
	commands [][]string
}

// blindRecorded returns the commands the fake received that are not part of the handshake.
func (f *blindFake) recorded() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.commands...)
}

func blindHandshake(name string) bool {
	switch name {
	case "HELLO", "PING", "CLIENT", "SELECT", "AUTH", "READONLY", "COMMAND", "INFO":
		return true
	}
	return false
}

func blindStartFake(t *testing.T, reply blindReply) *blindFake {
	t.Helper()
	return blindStartGatedFake(t, reply, nil)
}

func blindStartGatedFake(t *testing.T, reply blindReply, gate chan struct{}) *blindFake {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	f := &blindFake{addr: ln.Addr().String(), gate: gate}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c, reply)
		}
	}()
	return f
}

func (f *blindFake) serve(c net.Conn, reply blindReply) {
	defer c.Close()
	r := bufio.NewReader(c)
	pinged := false
	for {
		if pinged && f.gate != nil {
			<-f.gate
		}
		args, err := blindReadCommand(r)
		if err != nil {
			return
		}
		name := strings.ToUpper(args[0])
		pinged = pinged || name == "PING"
		var out string
		switch {
		case name == "HELLO":
			out = "%7\r\n+server\r\n+redis\r\n+version\r\n+7.4.0\r\n+proto\r\n:3\r\n+id\r\n:1\r\n" +
				"+mode\r\n+standalone\r\n+role\r\n+master\r\n+modules\r\n*0\r\n"
		case name == "PING":
			out = "+PONG\r\n"
		case blindHandshake(name):
			out = "+OK\r\n"
		default:
			f.mu.Lock()
			f.commands = append(f.commands, args)
			f.mu.Unlock()
			out = reply(args)
		}
		if out == "" {
			continue // hang: never answer this command
		}
		if _, err := io.WriteString(c, out); err != nil {
			return
		}
	}
}

// blindReadCommand reads one RESP array of bulk strings, or an inline command.
func blindReadCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for range n {
		head, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimRight(head, "\r\n")[1:])
		if err != nil {
			return nil, err
		}
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:size]))
	}
	return args, nil
}

// blindOpenFake opens a store on a fake server and closes it when the test ends.
func blindOpenFake(t *testing.T, reply blindReply) (*redis.Store, *blindFake, *blindLog) {
	t.Helper()
	f := blindStartFake(t, reply)
	logger, logs := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	store, err := redis.Open(ctx, redis.Config{URL: "redis://" + blindUser + ":" + blindSecret + "@" + f.addr + "/4"}, logger)
	if err != nil {
		t.Fatalf("Open on the fake server: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, f, logs
}

// blindCall runs one of the five methods by its op name.
func blindCall(ctx context.Context, s kvstore.Store, op, key string) error {
	var err error
	switch op {
	case "get":
		_, _, err = s.Get(ctx, key)
	case "set":
		err = s.Set(ctx, key, []byte("blind-value-"+blindSecret), time.Minute)
	case "setIfAbsent":
		_, err = s.SetIfAbsent(ctx, key, []byte("blind-value-"+blindSecret), time.Minute)
	case "increment":
		_, err = s.Increment(ctx, key, time.Minute)
	case "delete":
		err = s.Delete(ctx, key)
	default:
		panic("unknown op " + op)
	}
	return err
}

var blindOps = []string{"get", "set", "setIfAbsent", "increment", "delete"}

func TestBlindFakeOpenLogsOneLine(t *testing.T) {
	t.Parallel()
	_, f, logs := blindOpenFake(t, func([]string) string { return "+OK\r\n" })
	out := strings.TrimSpace(logs.String())
	if strings.Count(out, "\n") != 0 {
		t.Fatalf("Open logged more than one line:\n%s", out)
	}
	for _, want := range []string{`"level":"INFO"`, `"msg":"kvstore.opened"`, `"host":"` + f.addr + `"`} {
		if !strings.Contains(out, want) {
			t.Errorf("log line %s lacks %s", out, want)
		}
	}
	if !strings.Contains(out, `"database":4`) && !strings.Contains(out, `"database":"4"`) {
		t.Errorf("log line %s lacks database 4", out)
	}
	blindNoSecrets(t, "log line", out)
}

func TestBlindFakeReplyClassification(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveReply string
		wantCode  fault.Code
		wantReply string
	}{
		{name: "OOM", giveReply: "-OOM command not allowed when used memory > 'maxmemory'.\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "OOM"},
		{name: "LOADING", giveReply: "-LOADING Redis is loading the dataset in memory\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "LOADING"},
		{name: "BUSY", giveReply: "-BUSY Redis is busy running a script.\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "BUSY"},
		{name: "MASTERDOWN", giveReply: "-MASTERDOWN Link with MASTER is down\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "MASTERDOWN"},
		{name: "READONLY", giveReply: "-READONLY You can't write against a read only replica.\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "READONLY"},
		{name: "TRYAGAIN", giveReply: "-TRYAGAIN Multiple keys request during rehashing of slot\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "TRYAGAIN"},
		{name: "CLUSTERDOWN", giveReply: "-CLUSTERDOWN The cluster is down\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "CLUSTERDOWN"},
		{name: "NOAUTH", giveReply: "-NOAUTH Authentication required.\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "NOAUTH"},
		{name: "WRONGPASS", giveReply: "-WRONGPASS invalid username-password pair or user is disabled.\r\n", wantCode: kvstore.ErrUnavailable, wantReply: "WRONGPASS"},
		{name: "WRONGTYPE", giveReply: "-WRONGTYPE Operation against a key holding the wrong kind of value\r\n", wantCode: kvstore.ErrCommand, wantReply: "WRONGTYPE"},
		{name: "NOPERM", giveReply: "-NOPERM User " + blindUser + " has no permissions to run the command\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOPERM"},
		{name: "EXECABORT", giveReply: "-EXECABORT Transaction discarded\r\n", wantCode: kvstore.ErrCommand, wantReply: "EXECABORT"},
		{name: "BUSYKEY", giveReply: "-BUSYKEY Target key name already exists.\r\n", wantCode: kvstore.ErrCommand, wantReply: "BUSYKEY"},
		{name: "MISCONF", giveReply: "-MISCONF Errors writing to disk\r\n", wantCode: kvstore.ErrCommand, wantReply: "MISCONF"},
		{name: "NOREPLICAS", giveReply: "-NOREPLICAS Not enough good replicas to write.\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOREPLICAS"},
		{name: "NOTBUSY", giveReply: "-NOTBUSY No scripts in execution right now.\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOTBUSY"},
		{name: "UNBLOCKED", giveReply: "-UNBLOCKED client unblocked\r\n", wantCode: kvstore.ErrCommand, wantReply: "UNBLOCKED"},
		{name: "UNKILLABLE", giveReply: "-UNKILLABLE Sorry\r\n", wantCode: kvstore.ErrCommand, wantReply: "UNKILLABLE"},
		{name: "NOGROUP", giveReply: "-NOGROUP No such key\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOGROUP"},
		{name: "BUSYGROUP", giveReply: "-BUSYGROUP Consumer Group name already exists\r\n", wantCode: kvstore.ErrCommand, wantReply: "BUSYGROUP"},
		{name: "NOPROTO", giveReply: "-NOPROTO unsupported protocol version\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOPROTO"},
		{name: "CROSSSLOT", giveReply: "-CROSSSLOT Keys in request don't hash to the same slot\r\n", wantCode: kvstore.ErrCommand, wantReply: "CROSSSLOT"},
		{name: "MOVED", giveReply: "-MOVED 3999 127.0.0.1:1\r\n", wantCode: kvstore.ErrCommand, wantReply: "MOVED"},
		{name: "ASK", giveReply: "-ASK 3999 127.0.0.1:1\r\n", wantCode: kvstore.ErrCommand, wantReply: "ASK"},
		{name: "NOSCRIPT outside Increment", giveReply: "-NOSCRIPT No matching script.\r\n", wantCode: kvstore.ErrCommand, wantReply: "NOSCRIPT"},
		{name: "ERR", giveReply: "-ERR syntax error near blind-key-" + blindSecret + "\r\n", wantCode: kvstore.ErrCommand, wantReply: "ERR"},
		{name: "ERR whose text starts like a code", giveReply: "-ERR WRONGPASS blind-key-" + blindSecret + "\r\n", wantCode: kvstore.ErrCommand, wantReply: "ERR"},
		{name: "code not on the list", giveReply: "-BLINDCODE blind-key-" + blindSecret + "\r\n", wantCode: kvstore.ErrCommand, wantReply: "ERR"},
		{name: "lower-case code not on the list", giveReply: "-oom blind-key-" + blindSecret + "\r\n", wantCode: kvstore.ErrCommand, wantReply: "ERR"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, _, logs := blindOpenFake(t, func([]string) string { return tt.giveReply })
			before := logs.String()
			for _, op := range blindOps {
				ctx, cancel := context.WithTimeout(context.Background(), blindBound)
				err := blindCall(ctx, store, op, "blind-key-"+blindSecret)
				cancel()
				if !fault.Is(err, tt.wantCode) {
					t.Errorf("%s: error = %v, want %v", op, err, tt.wantCode)
					continue
				}
				want := fmt.Sprintf("%s op=%s reply=%s", tt.wantCode, op, tt.wantReply)
				if got := err.Error(); got != want {
					t.Errorf("%s: error text = %q, want %q (no cause, no server text)", op, got, want)
				}
				if errors.Unwrap(err) != nil {
					t.Errorf("%s: a server reply is never kept as a cause, got %v", op, errors.Unwrap(err))
				}
				blindNoSecrets(t, "error", err.Error())
				if strings.Contains(err.Error(), "blind-key") || strings.Contains(err.Error(), "blind-value") {
					t.Errorf("%s: error holds the key or the value: %q", op, err)
				}
			}
			if logs.String() != before {
				t.Errorf("a failed call logged: %s", strings.TrimPrefix(logs.String(), before))
			}
		})
	}
}

func TestBlindFakeIncrementFallsBackToEval(t *testing.T) {
	t.Parallel()
	store, f, _ := blindOpenFake(t, func(args []string) string {
		switch strings.ToUpper(args[0]) {
		case "EVALSHA":
			return "-NOSCRIPT No matching script. Please use EVAL.\r\n"
		case "EVAL":
			return ":7\r\n"
		}
		return "-ERR unexpected\r\n"
	})
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	n, err := store.Increment(ctx, "blind-counter", 1500*time.Microsecond)
	if err != nil {
		t.Fatalf("Increment after NOSCRIPT: %v; a flushed script cache costs one EVAL, not an error", err)
	}
	if n != 7 {
		t.Errorf("Increment = %d, want the EVAL's 7", n)
	}
	var names []string
	var eval []string
	for _, c := range f.recorded() {
		names = append(names, strings.ToUpper(c[0]))
		if strings.ToUpper(c[0]) == "EVAL" {
			eval = c
		}
	}
	if len(names) != 2 || names[0] != "EVALSHA" || names[1] != "EVAL" {
		t.Fatalf("commands = %v, want EVALSHA then EVAL", names)
	}
	// EVAL script numkeys key ttl-ms: the TTL rounded up to whole milliseconds (1.5ms → 2).
	if len(eval) != 5 {
		t.Fatalf("EVAL = %q, want script, 1, key, ttl", eval)
	}
	script := eval[1]
	for _, want := range []string{"redis.replicate_commands", "INCR", "PTTL", "PEXPIRE"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %s:\n%s", want, script)
		}
	}
	if eval[2] != "1" || eval[3] != "blind-counter" || eval[4] != "2" {
		t.Errorf("EVAL arguments = %q, want 1 blind-counter 2", eval[2:])
	}
}

func TestBlindFakeCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		give    func(context.Context, kvstore.Store) error
		reply   string
		wantCmd []string
	}{
		{
			name:    "get",
			give:    func(ctx context.Context, s kvstore.Store) error { _, _, err := s.Get(ctx, "k\x00\n"); return err },
			reply:   "$1\r\nv\r\n",
			wantCmd: []string{"GET", "k\x00\n"},
		},
		{
			name:    "set rounds 1ns up to 1ms",
			give:    func(ctx context.Context, s kvstore.Store) error { return s.Set(ctx, "k", []byte("v"), time.Nanosecond) },
			reply:   "+OK\r\n",
			wantCmd: []string{"SET", "k", "v", "PX", "1"},
		},
		{
			name: "set rounds 1.5ms up to 2ms",
			give: func(ctx context.Context, s kvstore.Store) error {
				return s.Set(ctx, "k", []byte("v"), 1500*time.Microsecond)
			},
			reply:   "+OK\r\n",
			wantCmd: []string{"SET", "k", "v", "PX", "2"},
		},
		{
			name: "setIfAbsent",
			give: func(ctx context.Context, s kvstore.Store) error {
				_, err := s.SetIfAbsent(ctx, "k", nil, 2*time.Second)
				return err
			},
			reply:   "+OK\r\n",
			wantCmd: []string{"SET", "k", "", "NX", "PX", "2000"},
		},
		{
			name:    "delete",
			give:    func(ctx context.Context, s kvstore.Store) error { return s.Delete(ctx, "k") },
			reply:   ":0\r\n",
			wantCmd: []string{"DEL", "k"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, f, _ := blindOpenFake(t, func([]string) string { return tt.reply })
			ctx, cancel := context.WithTimeout(context.Background(), blindBound)
			defer cancel()
			if err := tt.give(ctx, store); err != nil {
				t.Fatalf("call: %v", err)
			}
			got := f.recorded()
			if len(got) != 1 {
				t.Fatalf("commands = %q, want one", got)
			}
			got[0][0] = strings.ToUpper(got[0][0])
			for i := range got[0] {
				if i > 0 && i < len(tt.wantCmd) && strings.EqualFold(tt.wantCmd[i], got[0][i]) && (tt.wantCmd[i] == "PX" || tt.wantCmd[i] == "NX") {
					got[0][i] = tt.wantCmd[i]
				}
			}
			if !reflect.DeepEqual(got[0], tt.wantCmd) {
				t.Errorf("command = %q, want %q", got[0], tt.wantCmd)
			}
		})
	}
}

func TestBlindFakeSetCopiesTheValue(t *testing.T) {
	t.Parallel()
	// "A value sent to the server is copied first, so a caller may reuse its buffer as soon as a
	// call returns, even one that failed." The fake stops reading after the PING, so 1 MiB values
	// stay queued in the client; each Set fails on a short context, its buffer is overwritten at
	// once, and only then does the fake read. Every value that reaches it must be the one sent.
	gate := make(chan struct{})
	f := blindStartGatedFake(t, func([]string) string { return "+OK\r\n" }, gate)
	logger, _ := blindLogger()
	octx, ocancel := context.WithTimeout(context.Background(), blindBound)
	defer ocancel()
	store, err := redis.Open(octx, redis.Config{URL: "redis://" + f.addr}, logger)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	const sets = 4
	var wg sync.WaitGroup
	for i := range sets {
		wg.Go(func() {
			buf := bytes.Repeat([]byte{byte('a' + i)}, kvstore.MaxValueBytes)
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			_ = store.Set(ctx, fmt.Sprintf("k%d", i), buf, time.Minute)
			for j := range buf {
				buf[j] = 'X'
			}
		})
	}
	wg.Wait()
	close(gate)
	time.Sleep(500 * time.Millisecond) // let the fake read what the client still sends
	for _, c := range f.recorded() {
		if strings.ToUpper(c[0]) != "SET" || len(c) < 3 {
			continue
		}
		v := c[2]
		if v == "" || strings.Count(v, v[:1]) != len(v) || v[0] == 'X' {
			t.Errorf("the server received a value changed after Set returned (key %s, first bytes %q)", c[1], v[:min(len(v), 16)])
		}
	}
	t.Logf("%d of %d values reached the fake after their Set returned", len(f.recorded()), sets)
}

func TestBlindFakeGetAbsentAndEmpty(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveReply string
		wantFound bool
	}{
		{name: "RESP3 null", giveReply: "_\r\n", wantFound: false},
		{name: "RESP2 null bulk", giveReply: "$-1\r\n", wantFound: false},
		{name: "empty value", giveReply: "$0\r\n\r\n", wantFound: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, _, _ := blindOpenFake(t, func([]string) string { return tt.giveReply })
			ctx, cancel := context.WithTimeout(context.Background(), blindBound)
			defer cancel()
			v, found, err := store.Get(ctx, "k")
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if found != tt.wantFound {
				t.Fatalf("found = %v, want %v", found, tt.wantFound)
			}
			if tt.wantFound && (v == nil || len(v) != 0) {
				t.Errorf("an empty value is a non-nil empty slice, got %#v", v)
			}
			if !tt.wantFound && v != nil {
				t.Errorf("an absent key gives nil, got %#v", v)
			}
		})
	}
}

func TestBlindFakeSetIfAbsentAnswers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveReply string
		want      bool
	}{
		{name: "stored", giveReply: "+OK\r\n", want: true},
		{name: "taken RESP3", giveReply: "_\r\n", want: false},
		{name: "taken RESP2", giveReply: "$-1\r\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store, _, _ := blindOpenFake(t, func([]string) string { return tt.giveReply })
			ctx, cancel := context.WithTimeout(context.Background(), blindBound)
			defer cancel()
			got, err := store.SetIfAbsent(ctx, "k", []byte("v"), time.Second)
			if err != nil {
				t.Fatalf("SetIfAbsent: %v", err)
			}
			if got != tt.want {
				t.Errorf("SetIfAbsent = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBlindFakeUnparsableReply(t *testing.T) {
	t.Parallel()
	// A reply of the wrong type for the command: the client cannot read it as the answer.
	store, _, _ := blindOpenFake(t, func(args []string) string {
		return "*2\r\n$" + strconv.Itoa(len(blindSecret)) + "\r\n" + blindSecret + "\r\n:1\r\n"
	})
	for _, op := range blindOps {
		ctx, cancel := context.WithTimeout(context.Background(), blindBound)
		var err error
		if op == "setIfAbsent" {
			var stored bool
			stored, err = store.SetIfAbsent(ctx, "blind-key", []byte("v"), time.Minute)
			if err == nil {
				t.Logf("setIfAbsent read an array reply as stored=%v", stored)
			}
		} else {
			err = blindCall(ctx, store, op, "blind-key")
		}
		cancel()
		if op == "delete" || op == "set" {
			// What Set and Delete do with an answer they ignore is not specified.
			continue
		}
		if !fault.Is(err, kvstore.ErrUnavailable) {
			t.Errorf("%s: error = %v, want 91006", op, err)
			continue
		}
		if want := "91006 The key-value store is unavailable op=" + op; err.Error() != want {
			t.Errorf("%s: error text = %q, want %q (op only, no cause)", op, err, want)
		}
	}
}

func TestBlindFakeCheckOrder(t *testing.T) {
	t.Parallel()
	store, f, _ := blindOpenFake(t, func([]string) string { return "+OK\r\n" })
	long := strings.Repeat("k", kvstore.MaxKeyBytes+1)
	big := make([]byte, kvstore.MaxValueBytes+1)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	ok := context.Background()

	type call struct {
		name string
		op   string
		run  func(context.Context) error
	}
	argCalls := []struct {
		call
		wantReason string
	}{
		{call{"get empty key", "get", func(ctx context.Context) error { _, _, err := store.Get(ctx, ""); return err }}, "Empty key"},
		{call{"get long key", "get", func(ctx context.Context) error { _, _, err := store.Get(ctx, long); return err }}, "Key too long"},
		{call{"set key before value", "set", func(ctx context.Context) error { return store.Set(ctx, "", big, 0) }}, "Empty key"},
		{call{"set value before ttl", "set", func(ctx context.Context) error { return store.Set(ctx, "k", big, 0) }}, "Value too large"},
		{call{"set ttl", "set", func(ctx context.Context) error { return store.Set(ctx, "k", nil, -time.Second) }}, "TTL not positive"},
		{call{"setIfAbsent ttl", "setIfAbsent", func(ctx context.Context) error {
			_, err := store.SetIfAbsent(ctx, "k", []byte("v"), 0)
			return err
		}}, "TTL not positive"},
		{call{"setIfAbsent value", "setIfAbsent", func(ctx context.Context) error {
			_, err := store.SetIfAbsent(ctx, "k", big, 0)
			return err
		}}, "Value too large"},
		{call{"increment ttl", "increment", func(ctx context.Context) error { _, err := store.Increment(ctx, "k", 0); return err }}, "TTL not positive"},
		{call{"increment key", "increment", func(ctx context.Context) error { _, err := store.Increment(ctx, long, 0); return err }}, "Key too long"},
		{call{"delete key", "delete", func(ctx context.Context) error { return store.Delete(ctx, "") }}, "Empty key"},
	}
	for _, tt := range argCalls {
		for _, ctx := range []context.Context{ok, canceled} {
			err := tt.run(ctx)
			want := fmt.Sprintf("91001 Invalid key-value store argument op=%s reason=%s", tt.op, tt.wantReason)
			if err == nil || err.Error() != want {
				t.Errorf("%s: error = %v, want %q", tt.name, err, want)
			}
			if !fault.Expected(err) {
				t.Errorf("%s: 91001 is expected", tt.name)
			}
		}
	}
	for _, op := range blindOps {
		err := blindCall(canceled, store, op, "k")
		want := "91004 The key-value store call was canceled op=" + op
		if !fault.Is(err, kvstore.ErrCanceled) || !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s on a canceled context: error = %v, want %q wrapping context.Canceled", op, err, want)
		}
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("refused calls reached the server: %q", got)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Errorf("second Close: %v; closing twice is not an error", err)
	}
	for _, tt := range argCalls {
		err := tt.run(canceled)
		if !fault.Is(err, kvstore.ErrInvalidArgument) {
			t.Errorf("%s on a closed store: error = %v, want the arguments checked first (91001)", tt.name, err)
		}
	}
	for _, op := range blindOps {
		for _, ctx := range []context.Context{ok, canceled} {
			err := blindCall(ctx, store, op, "k")
			want := "91003 The key-value store is closed op=" + op
			if err == nil || err.Error() != want {
				t.Errorf("%s on a closed store: error = %v, want %q", op, err, want)
			}
			if !fault.Expected(err) {
				t.Errorf("%s: 91003 is expected", op)
			}
		}
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("refused calls reached the server: %q", got)
	}
}

func TestBlindFakeCallTimesOut(t *testing.T) {
	t.Parallel()
	store, _, logs := blindOpenFake(t, func([]string) string { return "" })
	before := logs.String()
	for _, op := range blindOps {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		start := time.Now()
		err := blindCall(ctx, store, op, "blind-key-"+blindSecret)
		elapsed := time.Since(start)
		cancel()
		if elapsed > 200*time.Millisecond+time.Second {
			t.Errorf("%s took %v on a 200ms context", op, elapsed)
		}
		if !fault.Is(err, kvstore.ErrTimeout) {
			t.Errorf("%s: error = %v, want 91005", op, err)
			continue
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: error %q does not wrap context.DeadlineExceeded", op, err)
		}
		if want := "91005 The key-value store did not answer in time op=" + op; !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: error text = %q, want it to start %q", op, err, want)
		}
		if fault.Expected(err) {
			t.Errorf("%s: 91005 is not expected", op)
		}
		blindNoSecrets(t, "error", err.Error())
	}
	if logs.String() != before {
		t.Errorf("a failed call logged: %s", strings.TrimPrefix(logs.String(), before))
	}
}

func TestBlindFakeCallCanceledInFlight(t *testing.T) {
	t.Parallel()
	store, _, _ := blindOpenFake(t, func([]string) string { return "" })
	for _, op := range blindOps {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(150*time.Millisecond, cancel)
		start := time.Now()
		err := blindCall(ctx, store, op, "k")
		elapsed := time.Since(start)
		cancel()
		if elapsed > 150*time.Millisecond+time.Second {
			t.Errorf("%s took %v after a cancel at 150ms", op, elapsed)
		}
		if !fault.Is(err, kvstore.ErrCanceled) || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: error = %v, want 91004 wrapping context.Canceled", op, err)
		}
	}
}

func TestBlindFakeOpenRefusedPing(t *testing.T) {
	t.Parallel()
	// A fake whose handshake refuses with WRONGPASS: Open fails with 91006, host and reply.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					if _, err := blindReadCommand(r); err != nil {
						return
					}
					if _, err := io.WriteString(c, "-WRONGPASS invalid username-password pair or user is disabled.\r\n"); err != nil {
						return
					}
				}
			}()
		}
	}()
	logger, logs := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	addr := ln.Addr().String()
	store, err := redis.Open(ctx, redis.Config{URL: "redis://" + blindUser + ":" + blindSecret + "@" + addr}, logger)
	if store != nil {
		_ = store.Close()
		t.Errorf("Open returned a store with its error")
	}
	want := "91006 The key-value store is unavailable op=open host=" + addr + " reply=WRONGPASS"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
	if err != nil {
		blindNoSecrets(t, "error", err.Error())
	}
	if logs.String() != "" {
		t.Errorf("a failed Open logged: %s", logs)
	}
}

func TestBlindFakeOpenCommandReply(t *testing.T) {
	t.Parallel()
	// A PING refused with a code of 91007 (NOPERM): Open fails with 91007, host and reply.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					args, err := blindReadCommand(r)
					if err != nil {
						return
					}
					out := "+OK\r\n"
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						out = "%7\r\n+server\r\n+redis\r\n+version\r\n+7.4.0\r\n+proto\r\n:3\r\n+id\r\n:1\r\n" +
							"+mode\r\n+standalone\r\n+role\r\n+master\r\n+modules\r\n*0\r\n"
					case "PING":
						out = "-NOPERM User " + blindUser + " has no permissions to run the 'ping' command\r\n"
					}
					if _, err := io.WriteString(c, out); err != nil {
						return
					}
				}
			}()
		}
	}()
	logger, _ := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), blindBound)
	defer cancel()
	addr := ln.Addr().String()
	store, err := redis.Open(ctx, redis.Config{URL: "redis://" + blindUser + ":" + blindSecret + "@" + addr}, logger)
	if store != nil {
		_ = store.Close()
		t.Errorf("Open returned a store with its error")
	}
	want := "91007 A key-value store command failed op=open host=" + addr + " reply=NOPERM"
	if err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}
