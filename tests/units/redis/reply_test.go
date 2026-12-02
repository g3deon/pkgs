package redis_test

import (
	"context"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// A server's reply becomes the pair reply only when its first word is a code the server defines;
// anything else is ERR, whatever the server wrote. The driver reads the raw reply, so the first
// word of an ERR reply is "ERR" itself and the text after it ("ACL failure in script", "invalid
// expire time") is never read as a code.
func TestGet_ServerReply_IsAKnownCodeOrERR(t *testing.T) {
	const key = "alice@example.com"
	tests := []struct {
		name     string
		giveWire string
		wantCode fault.Code
		wantText string
	}{
		{
			"ERR with free text",
			"-ERR ACL failure in script: the user has no permissions\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=ERR",
		},
		{
			"ERR and an argument",
			"-ERR invalid expire time in 'set' command for " + key + "\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=ERR",
		},
		{
			"a word that is not a code",
			"-" + key + " is not here\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=ERR",
		},
		{
			"a known code in lower case",
			"-wrongtype Operation against a key holding the wrong kind of value\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=ERR",
		},
		{
			"a code and nothing else",
			"-WRONGTYPE\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=WRONGTYPE",
		},
		{
			"WRONGTYPE",
			"-WRONGTYPE Operation against a key holding the wrong kind of value\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=WRONGTYPE",
		},
		{
			"NOPERM",
			"-NOPERM User u has no permissions to run the 'get' command\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=NOPERM",
		},
		{
			"NOSCRIPT",
			"-NOSCRIPT No matching script. Please use EVAL.\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=NOSCRIPT",
		},
		{
			"EXECABORT",
			"-EXECABORT Transaction discarded because of previous errors.\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=get reply=EXECABORT",
		},
		{
			"OOM is unavailable",
			"-OOM command not allowed when used memory > 'maxmemory'.\r\n",
			kvstore.ErrUnavailable,
			"91006 The key-value store is unavailable op=get reply=OOM",
		},
		{
			"READONLY is unavailable",
			"-READONLY You can't write against a read only replica.\r\n",
			kvstore.ErrUnavailable,
			"91006 The key-value store is unavailable op=get reply=READONLY",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := startFakeServer(t, tt.giveWire)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			store, err := redis.Open(ctx, redis.Config{URL: srv.url()}, discard())
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer store.Close()

			_, _, err = store.Get(ctx, key)

			if !fault.Is(err, tt.wantCode) {
				t.Fatalf("Get() error = %v, want %v", err, tt.wantCode)
			}
			if got := err.Error(); got != tt.wantText {
				t.Errorf("Get() error text = %q, want %q", got, tt.wantText)
			}
		})
	}
}

// Open does not look for a cluster: the design says one server, and a first CLUSTER command would
// cost a round trip at every Open and could turn a URL that names a cluster node into a cluster
// client.
func TestOpen_AsksNoClusterQuestions(t *testing.T) {
	t.Parallel()
	srv := startFakeServer(t, "$-1\r\n")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	store, err := redis.Open(ctx, redis.Config{URL: srv.url()}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	if got := srv.received(); slices.Contains(got, "CLUSTER") {
		t.Errorf("Open() sent %v, want no CLUSTER command", got)
	}
}

// An Open whose context has ended before it starts makes no connection at all.
func TestOpen_ContextAlreadyEnded_DoesNotDial(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	srv := startFakeServer(t, "$-1\r\n")

	_, err := redis.Open(canceled, redis.Config{URL: srv.url()}, discard())

	if !fault.Is(err, kvstore.ErrCanceled) {
		t.Fatalf("Open() error = %v, want ErrCanceled", err)
	}
	// A dial that was started anyway completes in well under this.
	time.Sleep(300 * time.Millisecond)
	if got := srv.connections(); got != 0 {
		t.Errorf("Open() made %d connections, want 0", got)
	}
}

// Every method checks the type of the answer it gets: a reply of another type is never read as
// success, so a SetIfAbsent that did not understand the server cannot say "you are first".
func TestStore_ReplyOfWrongType_IsUnavailable(t *testing.T) {
	const (
		integer = ":1\r\n"
		simple  = "+OK\r\n"
		null    = "$-1\r\n"
		boolean = "#t\r\n"
		float   = ",1.5\r\n"
		blob    = "$3\r\nabc\r\n"
	)
	tests := []struct {
		name     string
		op       string
		giveWire string
		call     func(ctx context.Context, s *redis.Store) error
	}{
		{"get an integer", "get", integer, func(ctx context.Context, s *redis.Store) error { _, _, err := s.Get(ctx, "k"); return err }},
		{"get a boolean", "get", boolean, func(ctx context.Context, s *redis.Store) error { _, _, err := s.Get(ctx, "k"); return err }},
		{"get a float", "get", float, func(ctx context.Context, s *redis.Store) error { _, _, err := s.Get(ctx, "k"); return err }},
		{"set a blob", "set", blob, func(ctx context.Context, s *redis.Store) error { return s.Set(ctx, "k", nil, time.Minute) }},
		{"set an integer", "set", integer, func(ctx context.Context, s *redis.Store) error { return s.Set(ctx, "k", nil, time.Minute) }},
		{"set a null", "set", null, func(ctx context.Context, s *redis.Store) error { return s.Set(ctx, "k", nil, time.Minute) }},
		{"setIfAbsent a blob", "setIfAbsent", blob, func(ctx context.Context, s *redis.Store) error {
			_, err := s.SetIfAbsent(ctx, "k", nil, time.Minute)
			return err
		}},
		{"setIfAbsent an integer", "setIfAbsent", integer, func(ctx context.Context, s *redis.Store) error {
			_, err := s.SetIfAbsent(ctx, "k", nil, time.Minute)
			return err
		}},
		{"increment a blob", "increment", blob, func(ctx context.Context, s *redis.Store) error {
			_, err := s.Increment(ctx, "k", time.Minute)
			return err
		}},
		{"increment a simple string", "increment", simple, func(ctx context.Context, s *redis.Store) error {
			_, err := s.Increment(ctx, "k", time.Minute)
			return err
		}},
		{"delete a simple string", "delete", simple, func(ctx context.Context, s *redis.Store) error { return s.Delete(ctx, "k") }},
		{"delete a null", "delete", null, func(ctx context.Context, s *redis.Store) error { return s.Delete(ctx, "k") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := startFakeServer(t, tt.giveWire)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			store, err := redis.Open(ctx, redis.Config{URL: srv.url()}, discard())
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer store.Close()

			err = tt.call(ctx, store)

			want := "91006 The key-value store is unavailable op=" + tt.op
			if !fault.Is(err, kvstore.ErrUnavailable) || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

// Redis 6.2 wraps the error of a command a script runs in an ERR reply that names the script; the
// code the script's command failed with is read from there, so Increment answers the same on every
// server. Only a word on the closed list is ever used, and only in that position.
func TestIncrement_ScriptWrapsTheCode_IsReadFromTheWrapper(t *testing.T) {
	const wrapper = "-ERR Error running script (call to f_0123456789abcdef0123456789abcdef01234567): @user_script:2: "
	tests := []struct {
		name     string
		giveWire string
		wantCode fault.Code
		wantText string
	}{
		{
			"WRONGTYPE",
			wrapper + "WRONGTYPE Operation against a key holding the wrong kind of value\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=increment reply=WRONGTYPE",
		},
		{
			"READONLY is unavailable",
			wrapper + "READONLY You can't write against a read only replica.\r\n",
			kvstore.ErrUnavailable,
			"91006 The key-value store is unavailable op=increment reply=READONLY",
		},
		{
			"a word that is not a code",
			wrapper + "alice@example.com is not here\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=increment reply=ERR",
		},
		{
			"a script error with no wrapper position",
			"-ERR @user_script:x: WRONGTYPE no\r\n",
			kvstore.ErrCommand,
			"91007 A key-value store command failed op=increment reply=ERR",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := startFakeServer(t, tt.giveWire)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			store, err := redis.Open(ctx, redis.Config{URL: srv.url()}, discard())
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			defer store.Close()

			_, err = store.Increment(ctx, "k", time.Minute)

			if !fault.Is(err, tt.wantCode) || err.Error() != tt.wantText {
				t.Errorf("Increment() error = %v, want %q", err, tt.wantText)
			}
		})
	}
}
