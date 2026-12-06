package s3_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

func TestOpen_BucketCheck(t *testing.T) {
	t.Parallel()
	bucketHead := func(r *http.Request) bool {
		return r.Method == http.MethodHead && strings.TrimSuffix(r.URL.Path, "/") == "/"+fakeBucket
	}
	tests := []struct {
		name         string
		giveStatus   int
		wantAlso     fault.Code // a fault the ErrOpen wraps; the zero Code for none
		wantRequests int
	}{
		{"bucket missing", http.StatusNotFound, fault.Code{}, 1},
		{"access denied", http.StatusForbidden, objectstore.ErrAccessDenied, 1},
		{"store failing", http.StatusServiceUnavailable, objectstore.ErrUnavailable, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeS3(t)
			f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
				if !bucketHead(r) {
					return false
				}
				w.WriteHeader(tt.giveStatus)
				return true
			}

			store, err := s3.Open(context.Background(), configFor(f), discardLogger())

			if !fault.Is(err, objectstore.ErrOpen) {
				t.Fatalf("Open() error = %v, want ErrOpen", err)
			}
			if store != nil {
				t.Errorf("Open() = %v, want nil with the error", store)
			}
			head, _, _ := strings.Cut(err.Error(), ": ")
			for _, pair := range []string{" bucket=" + fakeBucket, " host=" + f.Host()} {
				if !strings.Contains(head, pair) {
					t.Errorf("Open() error = %q, want the pair %q", head, strings.TrimSpace(pair))
				}
			}
			if tt.wantAlso != (fault.Code{}) && !fault.Is(err, tt.wantAlso) {
				t.Errorf("Open() error = %v, want it to wrap %v", err, tt.wantAlso)
			}
			if got := f.Count(http.MethodHead, nil); got != tt.wantRequests {
				t.Errorf("Open() made %d requests, want %d", got, tt.wantRequests)
			}
			for _, never := range []string{secretMark, accessKeyID} {
				if strings.Contains(err.Error(), never) {
					t.Errorf("Open() error shows %q", never)
				}
			}
		})
	}

	t.Run("refused port", func(t *testing.T) {
		t.Parallel()
		// Port 1 (tcpmux) is privileged and never handed out as an ephemeral port: a port freed by
		// closing a listener could be taken at once by a parallel test's fake server, which answers.
		const addr = "127.0.0.1:1"
		cfg := valid()
		cfg.Endpoint = "http://" + addr
		cfg.PathStyle = true

		_, err := s3.Open(context.Background(), cfg, discardLogger())

		if !fault.Is(err, objectstore.ErrOpen) || !fault.Is(err, objectstore.ErrUnavailable) {
			t.Fatalf("Open() error = %v, want ErrOpen wrapping ErrUnavailable", err)
		}
		if head, _, _ := strings.Cut(err.Error(), ": "); !strings.Contains(head, " host="+addr) {
			t.Errorf("Open() error = %q, want the pair host=%s", head, addr)
		}
	})

	t.Run("context already canceled", func(t *testing.T) {
		t.Parallel()
		f := newFakeS3(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := s3.Open(ctx, configFor(f), discardLogger())

		if !fault.Is(err, objectstore.ErrOpen) || !fault.Is(err, objectstore.ErrCanceled) {
			t.Errorf("Open() error = %v, want ErrOpen wrapping ErrCanceled", err)
		}
		if got := len(f.Requests()); got != 0 {
			t.Errorf("Open() with a canceled context sent %d requests, want none", got)
		}
	})
}

func TestOpen_Logs(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	var logs bytes.Buffer
	logger := newJSONLogger(&logs)

	store, err := s3.Open(context.Background(), configFor(f), logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()

	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("Open() logged %d lines, want 1: %q", len(lines), logs.String())
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatal(err)
	}
	delete(line, "time")
	want := map[string]any{"level": "INFO", "msg": "objectstore.opened", "driver": "s3", "bucket": fakeBucket, "host": f.Host()}
	if len(line) != len(want) {
		t.Errorf("Open() logged %v, want exactly %v", line, want)
	}
	for k, v := range want {
		if line[k] != v {
			t.Errorf("log %q = %v, want %v", k, line[k], v)
		}
	}
	if strings.Contains(logs.String(), secretMark) || strings.Contains(logs.String(), accessKeyID) {
		t.Errorf("Open() logged a credential: %s", logs.String())
	}
}

func TestOpen_NilLoggerPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("Open() with a nil logger did not panic")
		}
	}()
	_, _ = s3.Open(context.Background(), valid(), nil)
}

func TestContext_Deadline(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	// The store never answers a Stat: it waits for the client to give up.
	f.Intercept = func(w http.ResponseWriter, r *http.Request) bool {
		if !isObject(http.MethodHead)(recordOf(r)) {
			return false
		}
		<-r.Context().Done()
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := store.Stat(ctx, "k")

	if !fault.Is(err, objectstore.ErrTimeout) {
		t.Fatalf("Stat() error = %v, want ErrTimeout", err)
	}
	if head, _, _ := strings.Cut(err.Error(), ": "); !strings.Contains(head, " op=Stat") || !strings.Contains(head, " key=k") {
		t.Errorf("Stat() error = %q, want the pairs op=Stat and key=k", head)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("Stat() took %v after a 50ms deadline", took)
	}
}

func TestStore_ArgumentsBeforeContext(t *testing.T) {
	t.Parallel()
	f := newFakeS3(t)
	store := openFake(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := len(f.Requests())

	_, putErr := store.Put(ctx, "/bad", strings.NewReader("x"), objectstore.PutOptions{})
	_, typeErr := store.Put(ctx, "k", strings.NewReader("x"), objectstore.PutOptions{ContentType: "nonsense"})
	_, statErr := store.Stat(ctx, "a//b")
	_, canceledErr := store.Stat(ctx, "k")

	if !fault.Is(putErr, objectstore.ErrInvalidKey) || !fault.Is(statErr, objectstore.ErrInvalidKey) {
		t.Errorf("invalid keys with a canceled context: %v, %v, want ErrInvalidKey", putErr, statErr)
	}
	if !fault.Is(typeErr, objectstore.ErrInvalidContentType) {
		t.Errorf("invalid content type with a canceled context: %v, want ErrInvalidContentType", typeErr)
	}
	if !fault.Is(canceledErr, objectstore.ErrCanceled) {
		t.Errorf("valid key with a canceled context: %v, want ErrCanceled", canceledErr)
	}
	if got := len(f.Requests()) - before; got != 0 {
		t.Errorf("the calls sent %d requests, want none", got)
	}
}
