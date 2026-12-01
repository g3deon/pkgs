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
// anything else is ERR, whatever the server wrote. The client strips "ERR " from a reply, so the first
// word of what reaches the driver is free text there ("ACL failure in script", "invalid expire time").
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
// cost a round trip at every Open and could turn a URL that names a cluster node into a cluster client.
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
