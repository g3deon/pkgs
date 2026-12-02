package redis_test

import (
	"context"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

// A certificate the client does not trust is not a network error the client reports with its text:
// it is a reply the driver cannot classify, so 91006 with op and host and no cause.
func TestOpen_UntrustedCertificate_IsUnavailableWithoutCause(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "https://")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	store, err := redis.Open(ctx, redis.Config{URL: "rediss://" + addr}, discard())

	if store != nil {
		t.Fatalf("Open() store = %v, want nil", store)
	}
	want := "91006 The key-value store is unavailable op=open host=" + addr
	if !fault.Is(err, kvstore.ErrUnavailable) || err.Error() != want {
		t.Errorf("Open() error = %v, want %q", err, want)
	}
}

// The host pair is the address Open dials, so a URL without a port says 6379, rediss included.
func TestOpen_HostPair_HasTheDefaultPort(t *testing.T) {
	if c, err := net.DialTimeout("tcp", "127.0.0.1:6379", 200*time.Millisecond); err == nil {
		_ = c.Close()
		t.Skip("something listens on 127.0.0.1:6379")
	}
	tests := []struct {
		name     string
		giveURL  string
		wantHost string
	}{
		{"redis without a port", "redis://127.0.0.1", "127.0.0.1:6379"},
		{"rediss without a port", "rediss://127.0.0.1/2", "127.0.0.1:6379"},
		{"an IPv6 host without a port", "redis://[::1]", "[::1]:6379"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			_, err := redis.Open(ctx, redis.Config{URL: tt.giveURL}, discard())

			if err == nil || !strings.Contains(err.Error(), " op=open host="+tt.wantHost) {
				t.Errorf("Open() error = %v, want host=%s", err, tt.wantHost)
			}
		})
	}
}
