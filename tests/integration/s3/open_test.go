//go:build integration

package s3_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

var bg = context.Background()

func TestIntegration_OpenMissingBucket(t *testing.T) {
	minio(t)
	// A name nobody made: newBucket would make it.
	cfg := config(t, bucketName(), s3.Config{})
	store, err := s3.Open(bg, cfg, slog.New(slog.DiscardHandler))
	if err == nil {
		store.Close()
		t.Fatal("Open of a bucket that does not exist succeeded")
	}
	if !fault.Is(err, objectstore.ErrOpen) {
		t.Errorf("Open = %v, want ErrOpen", err)
	}
}

func TestIntegration_OpenWorks_LogsOnlyTheBucketAndHost(t *testing.T) {
	bucket := newBucket(t)
	var logs bytes.Buffer
	store, err := s3.Open(bg, config(t, bucket, s3.Config{}), slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatalf("Open wrote %q, want one JSON log line: %v", logs.String(), err)
	}
	if record["msg"] != "objectstore.opened" || record["driver"] != "s3" || record["bucket"] != bucket {
		t.Errorf("log line %q: wrong msg, driver or bucket", logs.String())
	}
	if host, _ := record["host"].(string); host != minio(t).Host {
		t.Errorf("log line %q: host is not %q", logs.String(), minio(t).Host)
	}
	got := slices.Sorted(maps.Keys(record))
	want := []string{"bucket", "driver", "host", "level", "msg", "time"}
	if !slices.Equal(got, want) {
		t.Errorf("log line has the fields %q, want exactly %q", got, want)
	}
	if secret := secretOf(minio(t)); strings.Contains(logs.String(), secret) {
		t.Errorf("the log line holds the secret: %q", logs.String())
	}
}

func TestIntegration_WrongSecret_NotInError(t *testing.T) {
	bucket := newBucket(t)
	const wrong = "WRONGSECRET-0123456789abcdef"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))

	store, err := s3.Open(bg, config(t, bucket, s3.Config{SecretAccessKey: s3.NewSecret(wrong)}), logger)
	if err == nil {
		store.Close()
		t.Fatal("Open with a wrong secret succeeded")
	}
	if !fault.Is(err, objectstore.ErrOpen) || !fault.Is(err, objectstore.ErrAccessDenied) {
		t.Errorf("Open = %v, want ErrOpen wrapping ErrAccessDenied", err)
	}
	logger.Error("open failed", "err", err)

	cfg := config(t, bucket, s3.Config{})
	for what, text := range map[string]string{
		"Error()": err.Error(),
		"%+v":     fmt.Sprintf("%+v", err),
		"the log": logs.String(),
	} {
		for _, secret := range []string{wrong, cfg.SecretAccessKey.Reveal()} {
			if strings.Contains(text, secret) {
				t.Errorf("%s holds a secret: %q", what, text)
			}
		}
		if strings.Contains(text, cfg.AccessKeyID) {
			t.Errorf("%s holds the access key ID: %q", what, text)
		}
	}
}
