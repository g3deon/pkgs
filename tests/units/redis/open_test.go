package redis_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
	"go.g3deon.com/pkgs/kvstore/redis"
)

func jsonLogger() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

// logLine is what a service's logger writes for an error: the fault's own log group.
func logLine(err error) string {
	logger, buf := jsonLogger()
	logger.Error("x", "error", err)
	return buf.String()
}

func TestOpen_Refused(t *testing.T) {
	tests := []struct {
		name     string
		giveURL  string
		wantText string
	}{
		{"empty URL", "", "91008 Invalid key-value store setting setting=URL reason=Empty"},
		{
			"bad port",
			"redis://u:S3CRET@127.0.0.1:notaport/0",
			"91008 Invalid key-value store setting setting=URL reason=Invalid URL",
		},
		{
			"scheme http",
			"http://u:S3CRET@127.0.0.1:6379/0",
			"91008 Invalid key-value store setting setting=URL reason=Invalid URL",
		},
		{
			"bad escape",
			"redis://u:S3CRET@%zz",
			"91008 Invalid key-value store setting setting=URL reason=Invalid URL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logger, buf := jsonLogger()

			store, err := redis.Open(context.Background(), redis.Config{URL: tt.giveURL}, logger)

			if !fault.Is(err, kvstore.ErrInvalidConfig) {
				t.Fatalf("Open() error = %v, want ErrInvalidConfig", err)
			}
			if store != nil {
				t.Errorf("Open() store = %v, want nil", store)
			}
			if got := err.Error(); got != tt.wantText {
				t.Errorf("Open() error text = %q, want %q", got, tt.wantText)
			}
			if buf.Len() != 0 {
				t.Errorf("Open() logged %q, want nothing", buf.String())
			}
			if line := logLine(err); strings.Contains(err.Error(), "S3CRET") || strings.Contains(line, "S3CRET") {
				t.Errorf("the password reached the error text or its log line: %q", line)
			}
		})
	}
}

func TestOpen_Unreachable(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	logger, buf := jsonLogger()

	store, err := redis.Open(ctx, redis.Config{URL: "redis://u:S3CRET@127.0.0.1:1/0"}, logger)

	if !fault.Is(err, kvstore.ErrUnavailable) {
		t.Fatalf("Open() error = %v, want ErrUnavailable", err)
	}
	if store != nil {
		t.Errorf("Open() store = %v, want nil", store)
	}
	const wantPrefix = "91006 The key-value store is unavailable op=open host=127.0.0.1:1"
	if got := err.Error(); !strings.HasPrefix(got, wantPrefix) {
		t.Errorf("Open() error text = %q, want prefix %q", got, wantPrefix)
	}
	// Step 4 of the classification keeps the network error as the cause; step 6 would drop it.
	var ne net.Error
	if !errors.As(err, &ne) {
		t.Errorf("Open() error = %v, want the network error as its cause", err)
	}
	if buf.Len() != 0 {
		t.Errorf("Open() logged %q, want nothing", buf.String())
	}
	if line := logLine(err); strings.Contains(err.Error(), "S3CRET") || strings.Contains(line, "S3CRET") {
		t.Errorf("the password reached the error text or its log line: %q", line)
	}
}

func TestOpen_ContextEnded(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	tests := []struct {
		name      string
		giveCtx   context.Context
		wantCode  fault.Code
		wantCause error
		wantText  string
	}{
		{"canceled", canceled, kvstore.ErrCanceled, context.Canceled, "91004 The key-value store call was canceled op=open: context canceled"},
		{"past its deadline", expired, kvstore.ErrTimeout, context.DeadlineExceeded, "91005 The key-value store did not answer in time op=open: context deadline exceeded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			logger, buf := jsonLogger()

			store, err := redis.Open(tt.giveCtx, redis.Config{URL: "redis://u:S3CRET@127.0.0.1:1/0"}, logger)

			if !fault.Is(err, tt.wantCode) || !errors.Is(err, tt.wantCause) {
				t.Fatalf("Open() error = %v, want %v wrapping %v", err, tt.wantCode, tt.wantCause)
			}
			if store != nil {
				t.Errorf("Open() store = %v, want nil", store)
			}
			// The whole text: no host pair, which the context ending first leaves out.
			if got := err.Error(); got != tt.wantText {
				t.Errorf("Open() error text = %q, want %q", got, tt.wantText)
			}
			if buf.Len() != 0 {
				t.Errorf("Open() logged %q, want nothing", buf.String())
			}
			if line := logLine(err); strings.Contains(err.Error(), "S3CRET") || strings.Contains(line, "S3CRET") {
				t.Errorf("the password reached the error text or its log line: %q", line)
			}
		})
	}
}

func TestOpen_NilLogger_Panics(t *testing.T) {
	t.Parallel()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("Open() with a nil logger did not panic")
		}
		if !strings.Contains(strings.ToLower(toString(r)), "logger") {
			t.Errorf("panic = %v, want its text to name the logger", r)
		}
	}()

	_, _ = redis.Open(context.Background(), redis.Config{URL: "redis://127.0.0.1:1/0"}, nil)
}

func toString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case error:
		return v.Error()
	}
	return ""
}

func TestConfig_Tags(t *testing.T) {
	t.Parallel()
	f, ok := reflect.TypeFor[redis.Config]().FieldByName("URL")
	if !ok {
		t.Fatal("Config has no URL field")
	}
	if got := f.Tag.Get("env"); got != "REDIS_URL" {
		t.Errorf("URL env tag = %q, want REDIS_URL", got)
	}
	if got := f.Tag.Get("required"); got != "true" {
		t.Errorf("URL required tag = %q, want true", got)
	}
	// A secret is read from the environment only, never from a stage file.
	if got, ok := f.Tag.Lookup("yaml"); ok {
		t.Errorf("URL has a yaml tag %q, want none", got)
	}
}
