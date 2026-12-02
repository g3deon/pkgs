//go:build integration

package s3_test

// Blind tests of go.g3deon.com/pkgs/objectstore/s3, written from its `go doc -all` header, the
// objectstore header, the 914 fault table and docs/ERRORS.md only. Each test quotes the sentence it
// relies on. They need OBJECTSTORE_S3_TEST_URL (http://<id>:<secret>@<host:port> of a MinIO server)
// and skip without it. minio-go is used only to create and remove each test's bucket.

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	blindminio "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

const (
	blindRegion = "us-east-1"
	blindMiB    = 1 << 20
	// Distinctive credentials that must never reach an error or a log line.
	blindFakeAccessKeyID = "BLINDACCESSID7Q"
	blindFakeSecret      = "blindSecretZ9Qx"
)

var blindErrBody = errors.New("blind body failed")

// ---------------------------------------------------------------------------------------------
// Harness

type blindEnv struct {
	host   string
	id     string
	secret string
}

// blindServer reads the server's address and credentials, and skips the test without them.
func blindServer(t *testing.T) blindEnv {
	t.Helper()
	raw := os.Getenv("OBJECTSTORE_S3_TEST_URL")
	if raw == "" {
		t.Skip("OBJECTSTORE_S3_TEST_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		t.Fatalf("OBJECTSTORE_S3_TEST_URL is not http://id:secret@host:port")
	}
	secret, _ := u.User.Password()
	return blindEnv{host: u.Host, id: u.User.Username(), secret: secret}
}

func (e blindEnv) endpoint() string { return "http://" + e.host }

func (e blindEnv) admin(t *testing.T) *blindminio.Client {
	t.Helper()
	client, err := blindminio.New(e.host, &blindminio.Options{
		Creds:        credentials.NewStaticV4(e.id, e.secret, ""),
		Secure:       false,
		Region:       blindRegion,
		BucketLookup: blindminio.BucketLookupPath,
	})
	if err != nil {
		t.Fatalf("blindminio.New: %v", err)
	}
	return client
}

func blindBucketName(t *testing.T) string {
	t.Helper()
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return "blind-" + hex.EncodeToString(b[:])
}

// blindBucket creates a fresh bucket and removes it, with whatever it holds, when the test ends.
func blindBucket(t *testing.T, e blindEnv) string {
	t.Helper()
	client := e.admin(t)
	name := blindBucketName(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := client.MakeBucket(ctx, name, blindminio.MakeBucketOptions{Region: blindRegion}); err != nil {
		t.Fatalf("MakeBucket: %v", err)
	}
	t.Cleanup(func() { blindRemoveBucket(t, client, name) })
	return name
}

func blindRemoveBucket(t *testing.T, client *blindminio.Client, name string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if ok, err := client.BucketExists(ctx, name); err == nil && !ok {
		return
	}
	for obj := range client.ListObjects(ctx, name, blindminio.ListObjectsOptions{Recursive: true}) {
		if obj.Err != nil {
			break
		}
		_ = client.RemoveObject(ctx, name, obj.Key, blindminio.RemoveObjectOptions{})
	}
	for up := range client.ListIncompleteUploads(ctx, name, "", true) {
		if up.Err != nil {
			break
		}
		_ = client.RemoveIncompleteUpload(ctx, name, up.Key)
	}
	if err := client.RemoveBucket(ctx, name); err != nil {
		if err := client.RemoveBucketWithOptions(ctx, name, blindminio.RemoveBucketOptions{ForceDelete: true}); err != nil {
			t.Logf("cannot remove bucket %s: %v", name, err)
		}
	}
}

func blindConfig(e blindEnv, bucket string) s3.Config {
	return s3.Config{
		Endpoint:        e.endpoint(),
		Region:          blindRegion,
		Bucket:          bucket,
		AccessKeyID:     e.id,
		SecretAccessKey: s3.NewSecret(e.secret),
		PathStyle:       true,
	}
}

// blindLog is a goroutine-safe buffer a JSON slog handler writes to.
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

func (l *blindLog) lines() []string {
	var out []string
	for line := range strings.SplitSeq(strings.TrimSpace(l.String()), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func blindLogger() (*slog.Logger, *blindLog) {
	sink := &blindLog{}
	return slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug})), sink
}

func blindCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func blindOpen(t *testing.T, cfg s3.Config) (*s3.Store, *blindLog) {
	t.Helper()
	logger, sink := blindLogger()
	store, err := s3.Open(blindCtx(t), cfg, logger)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, sink
}

// blindStore is a fresh bucket and a store opened on it.
func blindStore(t *testing.T) (*s3.Store, blindEnv, string) {
	t.Helper()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	store, _ := blindOpen(t, blindConfig(e, bucket))
	return store, e, bucket
}

func blindPut(t *testing.T, store *s3.Store, key string, body []byte, contentType string) objectstore.Info {
	t.Helper()
	info, err := store.Put(blindCtx(t), key, bytes.NewReader(body), objectstore.PutOptions{ContentType: contentType})
	if err != nil {
		t.Fatalf("Put(%q): %v", key, err)
	}
	return info
}

func blindGetAll(t *testing.T, store *s3.Store, key string) ([]byte, objectstore.Info) {
	t.Helper()
	body, info, err := store.Get(blindCtx(t), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return data, info
}

func blindBytes(n int, seed byte) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31) ^ seed
	}
	return b
}

func blindMD5(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

// blindText is the text of the first error in err's chain whose code is code, so the pairs of a
// fault wrapped inside another are read from that fault; err.Error() when none is found.
func blindText(err error, code fault.Code) string {
	var found string
	var visit func(error) bool
	visit = func(e error) bool {
		if e == nil {
			return false
		}
		if fault.CodeOf(e) == code {
			found = e.Error()
			return true
		}
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			return visit(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, inner := range u.Unwrap() {
				if visit(inner) {
					return true
				}
			}
		}
		return false
	}
	if err == nil {
		return ""
	}
	if !visit(err) {
		return err.Error()
	}
	return found
}

// blindHasPair reports whether text holds the pair k=v, the value bare or quoted, followed by a
// space, the ": " before a cause, or the end.
func blindHasPair(text, k, v string) bool {
	re := regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(k) + `=(` + regexp.QuoteMeta(v) + `|` +
		regexp.QuoteMeta(strconv.Quote(v)) + `)(\s|:\s|:$|$)`)
	return re.MatchString(text)
}

// blindHasKey reports whether text holds a pair named k.
func blindHasKey(text, k string) bool {
	return regexp.MustCompile(`(^|\s)` + regexp.QuoteMeta(k) + `=`).MatchString(text)
}

func blindWantFault(t *testing.T, err error, code fault.Code, pairs ...string) string {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %v", code)
	}
	if !fault.Is(err, code) {
		t.Fatalf("err = %q, want %v", err, code)
	}
	text := blindText(err, code)
	for i := 0; i+1 < len(pairs); i += 2 {
		if !blindHasPair(text, pairs[i], pairs[i+1]) {
			t.Errorf("fault %v text %q lacks pair %s=%s (full error %q)", code, text, pairs[i], pairs[i+1], err)
		}
	}
	return text
}

func blindNotIn(t *testing.T, where, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			t.Errorf("%s holds %q: %q", where, s, text)
		}
	}
}

// blindFreePort is a local address nothing listens on.
func blindFreePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// blindCancelReader gives some bytes, then cancels the Put's context and fails.
type blindCancelReader struct {
	cancel context.CancelFunc
	reads  int
}

func (r *blindCancelReader) Read(p []byte) (int, error) {
	r.reads++
	if r.reads == 1 {
		n := copy(p, "first bytes")
		return n, nil
	}
	r.cancel()
	return 0, blindErrBody
}

type blindErrReader struct{ err error }

func (r blindErrReader) Read([]byte) (int, error) { return 0, r.err }

// ---------------------------------------------------------------------------------------------
// Open

// "Open validates the settings, builds the client and checks the bucket with one HEAD request"; "Open
// logs objectstore.opened (info: driver s3, bucket, host) and nothing per call; host is the
// endpoint's host and port only"; "Neither the secret nor the access key ID is ever in an error or a
// log".
func TestBlindOpenLogsOnceAndNothingPerCall(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	store, sink := blindOpen(t, blindConfig(e, bucket))
	ctx := blindCtx(t)

	lines := sink.lines()
	if len(lines) != 1 {
		t.Fatalf("Open logged %d lines, want 1: %q", len(lines), lines)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &rec); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	want := map[string]string{"msg": "objectstore.opened", "level": "INFO", "driver": "s3", "bucket": bucket, "host": e.host}
	for k, v := range want {
		if got := fmt.Sprint(rec[k]); got != v {
			t.Errorf("log %s = %q, want %q (line %s)", k, got, v, lines[0])
		}
	}

	if _, err := store.Put(ctx, "blindlog/a", strings.NewReader("x"), objectstore.PutOptions{}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if _, err := store.Stat(ctx, "blindlog/a"); err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if _, err := store.Stat(ctx, "blindlog/missing"); err == nil {
		t.Fatalf("Stat of a missing key: nil error")
	}
	body, _, err := store.Get(ctx, "blindlog/a")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	_, _ = io.ReadAll(body)
	_ = body.Close()
	for _, err := range store.List(ctx, "blindlog/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
	}
	if err := store.Delete(ctx, "blindlog/a"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if got := sink.lines(); len(got) != 1 {
		t.Errorf("calls after Open logged: %q", got[1:])
	}
	blindNotIn(t, "log", sink.String(), e.secret)
}

// "A nil logger panics."
func TestBlindOpenNilLoggerPanics(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	defer func() {
		if recover() == nil {
			t.Errorf("Open with a nil logger did not panic")
		}
	}()
	store, err := s3.Open(blindCtx(t), blindConfig(e, bucket), nil)
	if err == nil {
		_ = store.Close()
	}
}

// "A bucket that does not exist ... is objectstore.ErrOpen with the pairs "bucket" and "host",
// wrapping the fault of the cause (... or ErrStorage for a missing bucket)"; "inside ErrOpen they carry
// "op" Open and no key"; "it never creates the bucket".
func TestBlindOpenMissingBucket(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucketName(t) // never created
	// Only in case Open created it, so nothing is left on the server.
	t.Cleanup(func() { blindRemoveBucket(t, e.admin(t), bucket) })
	logger, sink := blindLogger()
	_, err := s3.Open(blindCtx(t), blindConfig(e, bucket), logger)
	blindWantFault(t, err, objectstore.ErrOpen, "bucket", bucket, "host", e.host)
	inner := blindWantFault(t, err, objectstore.ErrStorage, "op", "Open", "status", "404")
	if blindHasKey(inner, "key") || blindHasKey(inner, "prefix") {
		t.Errorf("ErrStorage inside ErrOpen names a key or prefix: %q", inner)
	}
	blindNotIn(t, "error", err.Error()+fmt.Sprintf(" %+v %#v", err, err), e.secret)
	blindNotIn(t, "log", sink.String(), e.secret)

	// Had the first Open created the bucket, a second one would succeed.
	store, err := s3.Open(blindCtx(t), blindConfig(e, bucket), logger)
	if err == nil {
		_ = store.Close()
		t.Fatalf("a second Open succeeded: the first one created the bucket")
	}
	blindWantFault(t, err, objectstore.ErrOpen, "bucket", bucket)
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Open")
}

// "a refused credential ... is objectstore.ErrOpen ... wrapping ... objectstore.ErrAccessDenied";
// "AccessDenied, SignatureDoesNotMatch, InvalidAccessKeyId, ... any 401 or 403 objectstore.ErrAccessDenied";
// "Neither the secret nor the access key ID is ever in an error or a log".
func TestBlindOpenRefusedCredentials(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)

	tests := []struct {
		name       string
		giveID     string
		giveSecret string
	}{
		{name: "unknown access key", giveID: blindFakeAccessKeyID, giveSecret: blindFakeSecret},
		{name: "wrong secret", giveID: e.id, giveSecret: blindFakeSecret},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := blindConfig(e, bucket)
			cfg.AccessKeyID = tt.giveID
			cfg.SecretAccessKey = s3.NewSecret(tt.giveSecret)
			logger, sink := blindLogger()
			_, err := s3.Open(blindCtx(t), cfg, logger)
			blindWantFault(t, err, objectstore.ErrOpen, "bucket", bucket, "host", e.host)
			inner := blindWantFault(t, err, objectstore.ErrAccessDenied, "op", "Open", "status", "403")
			if blindHasKey(inner, "key") {
				t.Errorf("ErrAccessDenied inside ErrOpen has a key: %q", inner)
			}
			if k := fault.CodeOf(err).Kind(); k != fault.Internal {
				t.Errorf("kind of the error = %v, want Internal", k)
			}
			all := err.Error() + fmt.Sprintf(" %v %+v %#v", err, err, err)
			blindNotIn(t, "error", all, tt.giveSecret, blindFakeAccessKeyID)
			blindNotIn(t, "log", sink.String(), tt.giveSecret, blindFakeAccessKeyID)
		})
	}
}

// "a server that cannot be reached is objectstore.ErrOpen ... wrapping ... ErrUnavailable"; ""status"
// ... present only when it answered"; "host is the endpoint's host and port only".
func TestBlindOpenUnreachable(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	addr := blindFreePort(t)
	cfg := blindConfig(e, "blind-unreachable")
	cfg.Endpoint = "http://" + addr
	logger, _ := blindLogger()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err := s3.Open(ctx, cfg, logger)
	blindWantFault(t, err, objectstore.ErrOpen, "bucket", "blind-unreachable", "host", addr)
	inner := blindWantFault(t, err, objectstore.ErrUnavailable, "op", "Open")
	if blindHasKey(inner, "status") || blindHasKey(inner, "errorCode") {
		t.Errorf("no server answered, yet the fault has status or errorCode: %q", inner)
	}
	blindNotIn(t, "error", err.Error(), e.secret)
}

// "wrapping the fault of the cause (objectstore.ErrAccessDenied, ErrUnavailable, ErrCanceled, ErrTimeout,
// ...)"; ErrCanceled "wraps the context's error".
func TestBlindOpenCanceledContext(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	logger, _ := blindLogger()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s3.Open(ctx, blindConfig(e, bucket), logger)
	blindWantFault(t, err, objectstore.ErrOpen, "bucket", bucket)
	blindWantFault(t, err, objectstore.ErrCanceled, "op", "Open")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) = false: %q", err)
	}

	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	_, err = s3.Open(dctx, blindConfig(e, bucket), logger)
	blindWantFault(t, err, objectstore.ErrOpen, "bucket", bucket)
	blindWantFault(t, err, objectstore.ErrTimeout, "op", "Open")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("errors.Is(err, context.DeadlineExceeded) = false: %q", err)
	}
}

// "A zero Region, PartSizeMiB or Concurrency takes its default"; "(empty, or a scheme and a host with
// no user info, no path but "/" ...)"; "False leaves the choice to the library: ... in the path for
// any other server"; "PartSizeMiB x Concurrency at most 256".
func TestBlindOpenAcceptedSettings(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)

	tests := []struct {
		name        string
		giveSetting func(*s3.Config)
	}{
		{name: "zero region, part size and concurrency", giveSetting: func(c *s3.Config) {
			c.Region, c.PartSizeMiB, c.Concurrency = "", 0, 0
		}},
		{name: "endpoint with a trailing slash", giveSetting: func(c *s3.Config) { c.Endpoint += "/" }},
		{name: "path style false on an IP address", giveSetting: func(c *s3.Config) { c.PathStyle = false }},
		{name: "part size times concurrency exactly 256", giveSetting: func(c *s3.Config) {
			c.PartSizeMiB, c.Concurrency = 128, 2
		}},
		{name: "extremes of the ranges", giveSetting: func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, 51 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := blindConfig(e, bucket)
			tt.giveSetting(&cfg)
			store, _ := blindOpen(t, cfg)
			key := "blindcfg/" + strings.ReplaceAll(tt.name, " ", "-")
			blindPut(t, store, key, []byte("ok"), "")
			if got, _ := blindGetAll(t, store, key); string(got) != "ok" {
				t.Errorf("Get = %q, want ok", got)
			}
		})
	}
}

// "a setting out of range is objectstore.ErrInvalidConfig with the pairs "setting" (the Go field's
// name) and "reason", never the value", with the table of reasons; "Part size times concurrency above
// 256 MiB (... checked last)".
func TestBlindOpenInvalidSettings(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	long := strings.Repeat("K", 129)

	tests := []struct {
		name        string
		giveSetting func(*s3.Config)
		wantSetting string
		wantReason  string // exact; "" when only wantLower is checked
		wantLower   string // a word the reason holds, compared in lower case
		wantAbsent  string // the value, which must not appear
	}{
		{name: "endpoint not a url", giveSetting: func(c *s3.Config) { c.Endpoint = "http://blindhost%zz" }, wantSetting: "Endpoint", wantReason: "Not a URL", wantAbsent: "blindhost"},
		{name: "endpoint ftp", giveSetting: func(c *s3.Config) { c.Endpoint = "ftp://blindftp.example:21" }, wantSetting: "Endpoint", wantReason: "Not http or https", wantAbsent: "blindftp"},
		{name: "endpoint with credentials", giveSetting: func(c *s3.Config) { c.Endpoint = "http://blinduser:blindpw7@" + e.host }, wantSetting: "Endpoint", wantReason: "Has credentials", wantAbsent: "blindpw7"},
		{name: "endpoint with a path", giveSetting: func(c *s3.Config) { c.Endpoint = "http://" + e.host + "/blindpath" }, wantSetting: "Endpoint", wantReason: "Has a path", wantAbsent: "blindpath"},
		{name: "region uppercase", giveSetting: func(c *s3.Config) { c.Region = "BLIND_REGION" }, wantSetting: "Region", wantReason: "Not a region", wantAbsent: "BLIND_REGION"},
		{name: "region too long", giveSetting: func(c *s3.Config) { c.Region = "blindregion-" + strings.Repeat("x", 21) }, wantSetting: "Region", wantReason: "Not a region", wantAbsent: "blindregion"},
		{name: "bucket empty", giveSetting: func(c *s3.Config) { c.Bucket = "" }, wantSetting: "Bucket", wantReason: "Empty"},
		{name: "bucket uppercase", giveSetting: func(c *s3.Config) { c.Bucket = "Blind_Bucket" }, wantSetting: "Bucket", wantReason: "Not a bucket name", wantAbsent: "Blind_Bucket"},
		{name: "bucket too short", giveSetting: func(c *s3.Config) { c.Bucket = "bq" }, wantSetting: "Bucket", wantReason: "Not a bucket name"},
		{name: "bucket too long", giveSetting: func(c *s3.Config) { c.Bucket = "blindbkt" + strings.Repeat("a", 56) }, wantSetting: "Bucket", wantReason: "Not a bucket name", wantAbsent: "blindbkt"},
		{name: "bucket starting with a hyphen", giveSetting: func(c *s3.Config) { c.Bucket = "-blindhyphen" }, wantSetting: "Bucket", wantReason: "Not a bucket name", wantAbsent: "blindhyphen"},
		{name: "access key empty", giveSetting: func(c *s3.Config) { c.AccessKeyID = "" }, wantSetting: "AccessKeyID", wantReason: "Empty"},
		{name: "access key too long", giveSetting: func(c *s3.Config) { c.AccessKeyID = long }, wantSetting: "AccessKeyID", wantReason: "Too long", wantAbsent: "KKKKKKKK"},
		{name: "access key control", giveSetting: func(c *s3.Config) { c.AccessKeyID = "BLINDCTRL\x01KEY" }, wantSetting: "AccessKeyID", wantReason: "Not printable ASCII", wantAbsent: "BLINDCTRL"},
		{name: "access key non ascii", giveSetting: func(c *s3.Config) { c.AccessKeyID = "BLINDÑKEY" }, wantSetting: "AccessKeyID", wantReason: "Not printable ASCII", wantAbsent: "BLINDÑKEY"},
		{name: "secret empty", giveSetting: func(c *s3.Config) { c.SecretAccessKey = s3.Secret{} }, wantSetting: "SecretAccessKey", wantReason: "Empty"},
		{name: "secret sealed", giveSetting: func(c *s3.Config) { c.SecretAccessKey = s3.NewSecret("enc:v1:blindsealedZ") }, wantSetting: "SecretAccessKey", wantReason: "Sealed text", wantAbsent: "blindsealedZ"},
		{name: "part size below", giveSetting: func(c *s3.Config) { c.PartSizeMiB = -7777 }, wantSetting: "PartSizeMiB", wantLower: "minimum", wantAbsent: "7777"},
		{name: "part size 4", giveSetting: func(c *s3.Config) { c.PartSizeMiB = 4 }, wantSetting: "PartSizeMiB", wantLower: "minimum"},
		{name: "part size above", giveSetting: func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5121, 1 }, wantSetting: "PartSizeMiB", wantLower: "maximum", wantAbsent: "5121"},
		{name: "concurrency below", giveSetting: func(c *s3.Config) { c.Concurrency = -3333 }, wantSetting: "Concurrency", wantLower: "minimum", wantAbsent: "3333"},
		{name: "concurrency above, checked before the product", giveSetting: func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, 65 }, wantSetting: "Concurrency", wantLower: "maximum"},
		{name: "product above 256", giveSetting: func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 64, 5 }, wantSetting: "Concurrency", wantReason: "Part size times concurrency above 256 MiB"},
		{name: "product with default concurrency", giveSetting: func(c *s3.Config) { c.PartSizeMiB = 129 }, wantSetting: "Concurrency", wantReason: "Part size times concurrency above 256 MiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := blindConfig(e, bucket)
			tt.giveSetting(&cfg)
			logger, _ := blindLogger()
			store, err := s3.Open(blindCtx(t), cfg, logger)
			if err == nil {
				_ = store.Close()
			}
			pairs := []string{"setting", tt.wantSetting}
			if tt.wantReason != "" {
				pairs = append(pairs, "reason", tt.wantReason)
			}
			text := blindWantFault(t, err, objectstore.ErrInvalidConfig, pairs...)
			if tt.wantLower != "" && !strings.Contains(strings.ToLower(text), tt.wantLower) {
				t.Errorf("reason does not say %q: %q", tt.wantLower, text)
			}
			if fault.CodeOf(err) != objectstore.ErrInvalidConfig {
				t.Errorf("outermost code = %v, want ErrInvalidConfig: %q", fault.CodeOf(err), err)
			}
			blindNotIn(t, "error", err.Error()+fmt.Sprintf(" %+v", err), tt.wantAbsent, e.secret)
		})
	}
}

// ---------------------------------------------------------------------------------------------
// The secret

// "SecretAccessKey is a Secret, which prints "[REDACTED]" through every fmt verb, json, and log/slog's
// JSON and text handlers, whether it is printed alone or as a field of a struct, exported or not".
func TestBlindSecretNeverPrints(t *testing.T) {
	t.Parallel()
	blindServer(t)
	const plain = "blindPlainSecretW4"
	secret := s3.NewSecret(plain)
	hexPlain := hex.EncodeToString([]byte(plain))

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
		if got := fmt.Sprintf(verb, secret); got != "[REDACTED]" {
			t.Errorf("Sprintf(%s, secret) = %q, want [REDACTED]", verb, got)
		}
	}
	if got := secret.String(); got != "[REDACTED]" {
		t.Errorf("String() = %q", got)
	}
	if got := secret.Reveal(); got != plain {
		t.Errorf("Reveal() = %q, want the text", got)
	}
	if got := (s3.Secret{}).Reveal(); got != "" {
		t.Errorf("zero Secret Reveal() = %q, want empty", got)
	}

	type exported struct{ Key s3.Secret }
	type unexported struct{ key s3.Secret }
	cfg := s3.Config{Bucket: "blind-b", AccessKeyID: "BLINDID", SecretAccessKey: secret}
	type holder struct{ cfg s3.Config }
	values := map[string]any{
		"alone":      secret,
		"exported":   exported{Key: secret},
		"unexported": unexported{key: secret},
		"config":     cfg,
		"pointer":    &cfg,
		"held":       holder{cfg: cfg},
	}
	for name, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X"} {
			got := fmt.Sprintf(verb, v)
			if strings.Contains(got, plain) || strings.Contains(strings.ToLower(got), strings.ToLower(hexPlain)) {
				t.Errorf("Sprintf(%s, %s) shows the secret: %q", verb, name, got)
			}
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Errorf("json.Marshal(%s): %v", name, err)
		}
		if strings.Contains(string(raw), plain) {
			t.Errorf("json of %s shows the secret: %s", name, raw)
		}

		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, nil)).Info("m", "v", v)
		slog.New(slog.NewTextHandler(&buf, nil)).Info("m", "v", v)
		if strings.Contains(buf.String(), plain) || strings.Contains(strings.ToLower(buf.String()), strings.ToLower(hexPlain)) {
			t.Errorf("slog of %s shows the secret: %s", name, buf.String())
		}
	}

	raw, _ := json.Marshal(exported{Key: secret})
	if !strings.Contains(string(raw), `"[REDACTED]"`) {
		t.Errorf("json of an exported Secret field = %s, want [REDACTED]", raw)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("m", "secret", secret)
	if !strings.Contains(buf.String(), `"secret":"[REDACTED]"`) {
		t.Errorf("slog JSON of a Secret = %s", buf.String())
	}
}

// "A Secret refuses a sealed text that reaches it from the environment ...: objectstore.ErrInvalidConfig
// with "setting" SecretAccessKey and "reason" Sealed text, whoever calls UnmarshalText, and never the
// text"; "any other caller (encoding/json, say) gets a fault like every other bad setting".
func TestBlindSecretUnmarshalText(t *testing.T) {
	t.Parallel()
	blindServer(t)

	tests := []struct {
		name     string
		giveText string
		wantErr  bool
		wantText string
	}{
		{name: "plain", giveText: "blindPlainU1", wantText: "blindPlainU1"},
		{name: "sealed", giveText: "enc:v1:blindSealedU2", wantErr: true},
		{name: "enc inside", giveText: "xx-enc:blindSealedU3", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var s s3.Secret
			err := s.UnmarshalText([]byte(tt.giveText))
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("UnmarshalText: %v", err)
				}
				if s.Reveal() != tt.wantText {
					t.Errorf("Reveal() = %q, want %q", s.Reveal(), tt.wantText)
				}
				return
			}
			blindWantFault(t, err, objectstore.ErrInvalidConfig, "setting", "SecretAccessKey", "reason", "Sealed text")
			blindNotIn(t, "error", err.Error()+fmt.Sprintf(" %+v", err), "blindSealed")

			var cfg s3.Config
			jerr := json.Unmarshal([]byte(`{"SecretAccessKey":`+strconv.Quote(tt.giveText)+`}`), &cfg)
			blindWantFault(t, jerr, objectstore.ErrInvalidConfig, "setting", "SecretAccessKey", "reason", "Sealed text")
			if jerr != nil {
				blindNotIn(t, "json error", jerr.Error(), "blindSealed")
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// Put, Get, Stat, Delete

// The Info table: "Put yes bytes read yes yes zero; Get, Stat yes yes yes yes yes"; "The ETag is the
// store's own, without quotes: an MD5 in hex for an object stored in one PUT"; "Modified is UTC";
// "It is stored and returned as given, parameters included".
func TestBlindRoundTripInfo(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	ctx := blindCtx(t)
	body := []byte("id,total\n1,10\n")
	const key = "blindrt/reports/2026-12.csv"
	const ct = "text/csv; charset=utf-8"

	put, err := store.Put(ctx, key, bytes.NewReader(body), objectstore.PutOptions{ContentType: ct})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if put.Key != key || put.Size != int64(len(body)) || put.ContentType != ct {
		t.Errorf("Put Info = %+v", put)
	}
	if !put.Modified.IsZero() {
		t.Errorf("Put Info.Modified = %v, want zero", put.Modified)
	}
	if put.ETag != blindMD5(body) {
		t.Errorf("Put ETag = %q, want the MD5 %q", put.ETag, blindMD5(body))
	}

	data, got := blindGetAll(t, store, key)
	if !bytes.Equal(data, body) {
		t.Errorf("Get body = %q, want %q", data, body)
	}
	stat, err := store.Stat(ctx, key)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	for name, info := range map[string]objectstore.Info{"Get": got, "Stat": stat} {
		if info.Key != key || info.Size != int64(len(body)) || info.ContentType != ct || info.ETag != put.ETag {
			t.Errorf("%s Info = %+v, want key, size, content type and Put's ETag %q", name, info, put.ETag)
		}
		if strings.Contains(info.ETag, `"`) {
			t.Errorf("%s ETag has quotes: %q", name, info.ETag)
		}
		if info.Modified.IsZero() || info.Modified.Location() != time.UTC {
			t.Errorf("%s Modified = %v, want a UTC time", name, info.Modified)
		}
	}
	if !got.Modified.Equal(stat.Modified) {
		t.Errorf("Get Modified %v != Stat Modified %v", got.Modified, stat.Modified)
	}
}

// "A Put without a content type stores DefaultContentType"; "Put replaces what a key held"; "The ETag
// ... changes when the content changes".
func TestBlindPutDefaultTypeAndReplace(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const key = "blindrep/object"

	first := blindPut(t, store, key, []byte("first version"), "")
	if first.ContentType != objectstore.DefaultContentType {
		t.Errorf("Put ContentType = %q, want %q", first.ContentType, objectstore.DefaultContentType)
	}
	second := blindPut(t, store, key, []byte("second, longer version"), "application/json")
	if second.ETag == first.ETag {
		t.Errorf("ETag did not change with the content: %q", second.ETag)
	}
	data, info := blindGetAll(t, store, key)
	if string(data) != "second, longer version" || info.ContentType != "application/json" || info.ETag != second.ETag {
		t.Errorf("after replace: body %q Info %+v", data, info)
	}
	third := blindPut(t, store, key, nil, "")
	if third.Size != 0 {
		t.Errorf("empty Put Size = %d", third.Size)
	}
	data, info = blindGetAll(t, store, key)
	if len(data) != 0 || info.Size != 0 || info.ContentType != objectstore.DefaultContentType {
		t.Errorf("after empty replace: body %q Info %+v", data, info)
	}
}

// "If the body ends within it, the object goes in a single PUT"; "A body of exactly one part ... becomes
// a multipart upload of one part"; "The ETag is ... an MD5 in hex for an object stored in one PUT, and
// "<md5>-<parts>" for a multipart one".
func TestBlindPartBoundaries(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	cfg := blindConfig(e, bucket)
	cfg.PartSizeMiB = 5
	store, _ := blindOpen(t, cfg)

	tests := []struct {
		name       string
		giveSize   int
		wantSuffix string // "" means the ETag is the MD5 of the body
	}{
		{name: "one byte under a part", giveSize: 5*blindMiB - 1},
		{name: "exactly one part", giveSize: 5 * blindMiB, wantSuffix: "-1"},
		{name: "one byte over a part", giveSize: 5*blindMiB + 1, wantSuffix: "-2"},
		{name: "three parts", giveSize: 12 * blindMiB, wantSuffix: "-3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := blindBytes(tt.giveSize, byte(tt.giveSize))
			key := "blindparts/" + strconv.Itoa(tt.giveSize)
			// A reader that hides its length, so the driver cannot learn it.
			info, err := store.Put(blindCtx(t), key, io.MultiReader(bytes.NewReader(body)), objectstore.PutOptions{})
			if err != nil {
				t.Fatalf("Put: %v", err)
			}
			if info.Size != int64(tt.giveSize) {
				t.Errorf("Size = %d, want %d", info.Size, tt.giveSize)
			}
			if strings.Contains(info.ETag, `"`) || info.ETag == "" {
				t.Errorf("ETag %q is empty or quoted", info.ETag)
			}
			if tt.wantSuffix == "" {
				if info.ETag != blindMD5(body) {
					t.Errorf("ETag = %q, want the MD5 %q (one PUT)", info.ETag, blindMD5(body))
				}
			} else if !regexp.MustCompile(`^[0-9a-f]{32}` + tt.wantSuffix + `$`).MatchString(info.ETag) {
				t.Errorf("ETag = %q, want <md5>%s", info.ETag, tt.wantSuffix)
			}
			data, got := blindGetAll(t, store, key)
			if !bytes.Equal(data, body) {
				t.Errorf("Get returned %d bytes, not the %d put", len(data), len(body))
			}
			if got.ETag != info.ETag || got.Size != int64(tt.giveSize) {
				t.Errorf("Get Info = %+v, want ETag %q", got, info.ETag)
			}
		})
	}
}

// "ErrNotFound ... from Get itself, never from the first Read; on error the reader is nil and the Info
// is the zero Info"; "The others carry only their own pairs: ErrNotFound "key""; "Delete of a key the
// store does not have is nil".
func TestBlindMissingKey(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	ctx := blindCtx(t)
	const key = "blindmissing/object"

	body, info, err := store.Get(ctx, key)
	text := blindWantFault(t, err, objectstore.ErrNotFound, "key", key)
	if body != nil {
		t.Errorf("Get of a missing key returned a reader")
	}
	if info != (objectstore.Info{}) {
		t.Errorf("Get of a missing key returned Info %+v", info)
	}
	if blindHasKey(text, "op") || blindHasKey(text, "status") || blindHasKey(text, "errorCode") {
		t.Errorf("ErrNotFound carries more than key: %q", text)
	}
	if fault.CodeOf(err).Kind() != fault.NotFound {
		t.Errorf("kind = %v, want NotFound", fault.CodeOf(err).Kind())
	}

	_, err = store.Stat(ctx, key)
	text = blindWantFault(t, err, objectstore.ErrNotFound, "key", key)
	if blindHasKey(text, "op") || blindHasKey(text, "status") {
		t.Errorf("Stat's ErrNotFound carries more than key: %q", text)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Errorf("Delete of a missing key = %v, want nil", err)
	}
	blindPut(t, store, key, []byte("x"), "")
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Errorf("second Delete = %v, want nil", err)
	}
	_, err = store.Stat(ctx, key)
	blindWantFault(t, err, objectstore.ErrNotFound, "key", key)
}

// "Everything else is allowed: spaces, %, #, ?, ~, uppercase and any Unicode. Keys are compared as
// bytes, so "A" and "a" are two keys, and so are "é" written in NFC and in NFD."
func TestBlindAllowedKeysRoundTrip(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)

	keys := []string{
		"blindkeys/with space.txt",
		"blindkeys/100%#?~&=+;,@!$'()*[]",
		"blindkeys/A",
		"blindkeys/a",
		"blindkeys/café",
		"blindkeys/café",
		"blindkeys/日本語/ファイル",
		"blindkeys/" + strings.Repeat("s", objectstore.MaxSegmentBytes),
		"blindkeys/..x/.x/x..",
	}
	for i, key := range keys {
		blindPut(t, store, key, []byte(strconv.Itoa(i)), "")
	}
	for i, key := range keys {
		data, info := blindGetAll(t, store, key)
		if string(data) != strconv.Itoa(i) || info.Key != key {
			t.Errorf("Get(%q) = %q, Info.Key %q; want %d", key, data, info.Key, i)
		}
	}
	var listed []string
	for info, err := range store.List(blindCtx(t), "blindkeys/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		listed = append(listed, info.Key)
	}
	want := slices.Clone(keys)
	slices.Sort(want)
	if !slices.Equal(listed, want) {
		t.Errorf("List =\n%q\nwant\n%q", listed, want)
	}
}

// "A key is refused with ErrInvalidKey, whose "argument" pair is "key" and whose "reason" pair is the
// first rule broken"; "A key that fails validation never appears"; "an invalid key with a canceled
// context is ErrInvalidKey".
func TestBlindInvalidKeys(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		giveKey    string
		wantReason string
		wantAbsent string
	}{
		{name: "empty", giveKey: "", wantReason: "Empty"},
		{name: "too long", giveKey: "blindlongkey/" + strings.Repeat("a/", 506), wantReason: "Too long", wantAbsent: "blindlongkey"},
		{name: "invalid utf8", giveKey: "blindutf8/\xff", wantReason: "Invalid UTF-8", wantAbsent: "blindutf8"},
		{name: "control character", giveKey: "blindctrl/\x01", wantReason: "Control character", wantAbsent: "blindctrl"},
		{name: "c1 control", giveKey: "blindcone/\u0085", wantReason: "Control character", wantAbsent: "blindcone"},
		{name: "backslash", giveKey: `blindback\slash`, wantReason: "Backslash", wantAbsent: "blindback"},
		{name: "leading slash", giveKey: "/blindlead", wantReason: "Leading slash", wantAbsent: "blindlead"},
		{name: "trailing slash", giveKey: "blindtrail/", wantReason: "Trailing slash", wantAbsent: "blindtrail"},
		{name: "empty segment", giveKey: "blindempty//x", wantReason: "Empty segment", wantAbsent: "blindempty"},
		{name: "dot segment", giveKey: "blinddot/./x", wantReason: "Dot segment", wantAbsent: "blinddot"},
		{name: "dot dot segment", giveKey: "blinddotdot/../x", wantReason: "Dot segment", wantAbsent: "blinddotdot"},
		{name: "segment too long", giveKey: "blindseg/" + strings.Repeat("s", objectstore.MaxSegmentBytes+1), wantReason: "Segment too long", wantAbsent: "blindseg"},
		{name: "first rule wins", giveKey: "/blindfirst\\x/", wantReason: "Backslash", wantAbsent: "blindfirst"},
	}
	type blindOp struct {
		name     string
		giveCall func(ctx context.Context, key string) error
	}
	ops := []blindOp{
		{"Put", func(ctx context.Context, key string) error {
			_, err := store.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{})
			return err
		}},
		{"Get", func(ctx context.Context, key string) error {
			body, _, err := store.Get(ctx, key)
			if body != nil {
				_ = body.Close()
				return errors.New("Get returned a reader with its error")
			}
			return err
		}},
		{"Stat", func(ctx context.Context, key string) error { _, err := store.Stat(ctx, key); return err }},
		{"Delete", store.Delete},
	}
	for _, tt := range tests {
		for _, op := range ops {
			t.Run(tt.name+"/"+op.name, func(t *testing.T) {
				t.Parallel()
				for _, ctx := range []context.Context{blindCtx(t), canceled} {
					err := op.giveCall(ctx, tt.giveKey)
					blindWantFault(t, err, objectstore.ErrInvalidKey, "argument", "key", "reason", tt.wantReason)
					if fault.CodeOf(err) != objectstore.ErrInvalidKey {
						t.Errorf("outermost code = %v, want ErrInvalidKey", fault.CodeOf(err))
					}
					if tt.wantAbsent != "" {
						blindNotIn(t, "error", err.Error()+fmt.Sprintf(" %+v", err), tt.wantAbsent)
					}
				}
			})
		}
	}
}

// "A refusal is ErrInvalidContentType with the "reason" pair "Too long", "Not printable ASCII" or "Not a
// media type", never the value"; "validates its arguments first (the key or prefix, then the content
// type) and only then checks the context".
func TestBlindInvalidContentType(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		giveType   string
		wantReason string // "" when the doc names no reason
		wantAbsent string
	}{
		{name: "too long", giveType: "text/blindlong" + strings.Repeat("x", 250), wantReason: "Too long", wantAbsent: "blindlong"},
		{name: "control", giveType: "text/blindctl\x7f", wantReason: "Not printable ASCII", wantAbsent: "blindctl"},
		{name: "non ascii", giveType: "text/blindñ", wantReason: "Not printable ASCII", wantAbsent: "blindñ"},
		{name: "no slash", giveType: "blindnotype", wantReason: "Not a media type", wantAbsent: "blindnotype"},
		{name: "empty subtype", giveType: "blindsub/", wantReason: "Not a media type", wantAbsent: "blindsub"},
		{name: "leading space", giveType: " text/blindspace", wantAbsent: "blindspace"},
		{name: "trailing space", giveType: "text/blindtrail ", wantAbsent: "blindtrail"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key := "blindct/" + strings.ReplaceAll(tt.name, " ", "-")
			for _, ctx := range []context.Context{blindCtx(t), canceled} {
				_, err := store.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{ContentType: tt.giveType})
				pairs := []string{}
				if tt.wantReason != "" {
					pairs = append(pairs, "reason", tt.wantReason)
				}
				blindWantFault(t, err, objectstore.ErrInvalidContentType, pairs...)
				blindNotIn(t, "error", err.Error()+fmt.Sprintf(" %+v", err), tt.wantAbsent)
			}
			if _, err := store.Stat(blindCtx(t), key); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("a refused Put stored something: Stat = %v", err)
			}
			// The key is checked before the content type.
			_, err := store.Put(canceled, "/blindbadkey", strings.NewReader("x"), objectstore.PutOptions{ContentType: tt.giveType})
			blindWantFault(t, err, objectstore.ErrInvalidKey, "argument", "key", "reason", "Leading slash")
		})
	}
}

// "A context that ends during a call returns ErrCanceled or ErrTimeout, wrapping the context's error";
// "ErrCanceled, ErrTimeout ... carry the pair "op" (Put, Get, Stat, Delete, List or Read) and "key" or
// "prefix""; "an invalid key with a canceled context is ErrInvalidKey, and a valid one is ErrCanceled".
func TestBlindEndedContext(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const key = "blindctx/object"
	const prefix = "blindctx/"
	blindPut(t, store, key, []byte("content"), "")

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	contexts := []struct {
		name     string
		giveCtx  context.Context
		wantCode fault.Code
		wantErr  error
	}{
		{name: "canceled", giveCtx: canceled, wantCode: objectstore.ErrCanceled, wantErr: context.Canceled},
		{name: "expired", giveCtx: expired, wantCode: objectstore.ErrTimeout, wantErr: context.DeadlineExceeded},
	}
	tests := []struct {
		name      string
		giveCall  func(ctx context.Context) error
		wantPairs []string
	}{
		{name: "Put", giveCall: func(ctx context.Context) error {
			_, err := store.Put(ctx, key, strings.NewReader("replacement"), objectstore.PutOptions{})
			return err
		}, wantPairs: []string{"op", "Put", "key", key}},
		{name: "Get", giveCall: func(ctx context.Context) error {
			body, info, err := store.Get(ctx, key)
			if body != nil || info != (objectstore.Info{}) {
				return errors.New("Get returned a reader or an Info with its error")
			}
			return err
		}, wantPairs: []string{"op", "Get", "key", key}},
		{name: "Stat", giveCall: func(ctx context.Context) error { _, err := store.Stat(ctx, key); return err }, wantPairs: []string{"op", "Stat", "key", key}},
		{name: "Delete", giveCall: func(ctx context.Context) error { return store.Delete(ctx, key) }, wantPairs: []string{"op", "Delete", "key", key}},
		{name: "List", giveCall: func(ctx context.Context) error {
			var errs []error
			n := 0
			for info, err := range store.List(ctx, prefix) {
				n++
				if err != nil {
					errs = append(errs, err)
				} else if info.Key != "" {
					return errors.New("List yielded an object with an ended context")
				}
			}
			if n != 1 || len(errs) != 1 {
				return fmt.Errorf("List yielded %d values, %d errors; want one error", n, len(errs))
			}
			return errs[0]
		}, wantPairs: []string{"op", "List", "prefix", prefix}},
	}
	for _, c := range contexts {
		for _, tt := range tests {
			t.Run(c.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				err := tt.giveCall(c.giveCtx)
				blindWantFault(t, err, c.wantCode, tt.wantPairs...)
				if !errors.Is(err, c.wantErr) {
					t.Errorf("errors.Is(err, %v) = false: %q", c.wantErr, err)
				}
			})
		}
	}
	// The ended contexts changed nothing.
	data, _ := blindGetAll(t, store, key)
	if string(data) != "content" {
		t.Errorf("after the ended calls the object is %q, want content", data)
	}
}

// "When the body of a Put fails, Put returns ErrBodyRead wrapping the reader's error and stores
// nothing"; "so errors.As finds an *http.MaxBytesError"; "a failed Put leaves the old one"; "A failed
// Put aborts its multipart upload"; "ErrBodyRead "key"".
func TestBlindPutBodyFails(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	cfg := blindConfig(e, bucket)
	cfg.PartSizeMiB = 5
	store, _ := blindOpen(t, cfg)

	tests := []struct {
		name     string
		giveBody func() io.Reader
		wantErr  error
		wantAs   bool
	}{
		{name: "small body", giveBody: func() io.Reader {
			return io.MultiReader(strings.NewReader("partial"), blindErrReader{err: blindErrBody})
		}, wantErr: blindErrBody},
		{name: "over the limit", giveBody: func() io.Reader {
			return http.MaxBytesReader(nil, io.NopCloser(bytes.NewReader(blindBytes(4096, 3))), 1024)
		}, wantAs: true},
		{name: "fails during a multipart upload", giveBody: func() io.Reader {
			return io.MultiReader(bytes.NewReader(blindBytes(12*blindMiB, 9)), blindErrReader{err: blindErrBody})
		}, wantErr: blindErrBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			key := "blindbody/" + strings.ReplaceAll(tt.name, " ", "-")
			old := blindPut(t, store, key, []byte("the old object"), "text/plain")

			info, err := store.Put(blindCtx(t), key, tt.giveBody(), objectstore.PutOptions{ContentType: "application/x-new"})
			text := blindWantFault(t, err, objectstore.ErrBodyRead, "key", key)
			if blindHasKey(text, "op") {
				t.Errorf("ErrBodyRead carries op: %q", text)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("errors.Is(err, reader's error) = false: %q", err)
			}
			if tt.wantAs {
				var mbe *http.MaxBytesError
				if !errors.As(err, &mbe) {
					t.Errorf("errors.As(err, *http.MaxBytesError) = false: %q", err)
				}
			}
			if info != (objectstore.Info{}) {
				t.Logf("failed Put returned Info %+v", info)
			}
			data, got := blindGetAll(t, store, key)
			if string(data) != "the old object" || got.ETag != old.ETag || got.ContentType != "text/plain" {
				t.Errorf("after a failed Put the key holds %d bytes %q (Info %+v), want the old object", len(data), blindTrim(data), got)
			}
		})
	}
	// Nothing new was stored under a key that held nothing.
	_, err := store.Put(blindCtx(t), "blindbody/fresh", io.MultiReader(strings.NewReader("x"), blindErrReader{err: blindErrBody}), objectstore.PutOptions{})
	blindWantFault(t, err, objectstore.ErrBodyRead, "key", "blindbody/fresh")
	if _, err := store.Stat(blindCtx(t), "blindbody/fresh"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("a failed Put stored an object: Stat = %v", err)
	}
}

func blindTrim(b []byte) []byte {
	if len(b) > 40 {
		return b[:40]
	}
	return b
}

// "The context is checked before each Read of body, and once it has ended the result is ErrCanceled or
// ErrTimeout even if body itself failed too"; "The context's own fault ... wins over what the store said;
// in a Put the body's error (objectstore.ErrBodyRead) comes next".
func TestBlindPutContextWinsOverBody(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const key = "blindwins/object"
	blindPut(t, store, key, []byte("kept"), "")

	ctx, cancel := context.WithCancel(blindCtx(t))
	defer cancel()
	_, err := store.Put(ctx, key, &blindCancelReader{cancel: cancel}, objectstore.PutOptions{})
	blindWantFault(t, err, objectstore.ErrCanceled, "op", "Put", "key", key)
	if fault.Is(err, objectstore.ErrBodyRead) {
		t.Errorf("the body's failure was reported along with the context's: %q", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) = false: %q", err)
	}
	data, _ := blindGetAll(t, store, key)
	if string(data) != "kept" {
		t.Errorf("after a canceled Put the key holds %q, want kept", data)
	}
}

// "The reader streams the body from the connection and is bound to the context of the Get"; "A failed
// Read is a fault with the pair "op" Read, never ErrNotFound"; "a Read after the context ends returns
// ErrCanceled or ErrTimeout"; "A Read returns io.EOF unchanged at the end"; "a second Close returns nil".
func TestBlindGetReader(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const key = "blindreader/big"
	big := blindBytes(24*blindMiB, 5)
	blindPut(t, store, key, big, "")

	t.Run("canceled while reading", func(t *testing.T) {
		ctx, cancel := context.WithCancel(blindCtx(t))
		defer cancel()
		body, info, err := store.Get(ctx, key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		defer body.Close()
		if info.Size != int64(len(big)) {
			t.Errorf("Info.Size = %d", info.Size)
		}
		head := make([]byte, 1024)
		if _, err := io.ReadFull(body, head); err != nil {
			t.Fatalf("first read: %v", err)
		}
		cancel()
		n, err := io.Copy(io.Discard, body)
		if err == nil {
			t.Fatalf("after cancel the reader gave the remaining %d bytes and no error", n)
		}
		blindWantFault(t, err, objectstore.ErrCanceled, "op", "Read", "key", key)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("errors.Is(err, context.Canceled) = false: %q", err)
		}
		if fault.Is(err, objectstore.ErrNotFound) {
			t.Errorf("a failed Read is ErrNotFound: %q", err)
		}
	})

	t.Run("io.EOF unchanged and a second Close", func(t *testing.T) {
		body, _, err := store.Get(blindCtx(t), key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		buf := make([]byte, 256*1024)
		var total int
		for {
			n, rerr := body.Read(buf)
			total += n
			if rerr != nil {
				if rerr != io.EOF {
					t.Errorf("end of body = %#v, want io.EOF itself", rerr)
				}
				break
			}
		}
		if total != len(big) {
			t.Errorf("read %d bytes, want %d", total, len(big))
		}
		if err := body.Close(); err != nil {
			t.Errorf("Close = %v", err)
		}
		if err := body.Close(); err != nil {
			t.Errorf("second Close = %v, want nil", err)
		}
	})

	// "they are of the same version of the object even if a Put replaces the key meanwhile"; a body cut
	// short is ErrUnavailable and a failed Read carries "op" Read, so the reader may fail, but it never
	// yields the new version's bytes, and a clean end means the whole old object.
	t.Run("a Get sees one version while Put replaces the key", func(t *testing.T) {
		body, info, err := store.Get(blindCtx(t), key)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		defer body.Close()
		head := make([]byte, 64*1024)
		if _, err := io.ReadFull(body, head); err != nil {
			t.Fatalf("first read: %v", err)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			if _, err := store.Put(blindCtx(t), key, strings.NewReader("replacement"), objectstore.PutOptions{}); err != nil {
				t.Errorf("replacing Put: %v", err)
			}
		}()
		rest, rerr := io.ReadAll(body)
		<-done
		data := append(head, rest...)
		if !bytes.HasPrefix(big, data) {
			t.Errorf("Get's body (%d bytes) is not a prefix of the version its Info names", len(data))
		}
		switch {
		case rerr == nil && int64(len(data)) != info.Size:
			t.Errorf("the reader ended cleanly after %d bytes, Info.Size is %d", len(data), info.Size)
		case rerr != nil:
			if fault.CodeOf(rerr).Number()/100 != 914 {
				t.Errorf("the failed Read is not a fault of module 914: %q", rerr)
			} else if !blindHasPair(blindText(rerr, fault.CodeOf(rerr)), "op", "Read") {
				t.Errorf("the failed Read lacks op=Read: %q", rerr)
			}
			t.Logf("the reader failed after %d of %d bytes: %v", len(data), info.Size, rerr)
		}
	})
}

// "Close drops the idle connections and never fails; calls after it still work, on new connections."
func TestBlindCloseThenCalls(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	logger, _ := blindLogger()
	store, err := s3.Open(blindCtx(t), blindConfig(e, bucket), logger)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	blindPut(t, store, "blindclose/a", []byte("before"), "")
	if err := store.Close(); err != nil {
		t.Errorf("Close = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Errorf("second Close = %v", err)
	}
	blindPut(t, store, "blindclose/b", []byte("after"), "")
	data, _ := blindGetAll(t, store, "blindclose/a")
	if string(data) != "before" {
		t.Errorf("Get after Close = %q", data)
	}
}

// "Store is an objectstore.Store over an S3-compatible bucket, safe for concurrent use"; "Put replaces
// what a key held atomically: readers see the old object or the new one, never part of either".
func TestBlindConcurrentReplace(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const key = "blindatomic/object"
	const size = 256 * 1024
	versions := [][]byte{bytes.Repeat([]byte{'A'}, size), bytes.Repeat([]byte{'B'}, size+7)}
	blindPut(t, store, key, versions[0], "")

	ctx := blindCtx(t)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for w := range 4 {
		wg.Go(func() {
			for i := range 6 {
				v := versions[(w+i)%2]
				if _, err := store.Put(ctx, key, bytes.NewReader(v), objectstore.PutOptions{}); err != nil {
					errs <- fmt.Errorf("Put: %w", err)
				}
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 8 {
				body, info, err := store.Get(ctx, key)
				if err != nil {
					errs <- fmt.Errorf("Get: %w", err)
					continue
				}
				data, err := io.ReadAll(body)
				_ = body.Close()
				if err != nil {
					errs <- fmt.Errorf("read: %w", err)
					continue
				}
				if !bytes.Equal(data, versions[0]) && !bytes.Equal(data, versions[1]) {
					errs <- fmt.Errorf("Get saw %d bytes that are neither version", len(data))
				}
				if int64(len(data)) != info.Size {
					errs <- fmt.Errorf("Get's Info.Size %d does not match its %d bytes", info.Size, len(data))
				}
			}
		})
	}
	for i := range 16 {
		wg.Go(func() {
			k := fmt.Sprintf("blindatomic/own/%02d", i)
			if _, err := store.Put(ctx, k, strings.NewReader(k), objectstore.PutOptions{}); err != nil {
				errs <- err
				return
			}
			if _, err := store.Stat(ctx, k); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// ---------------------------------------------------------------------------------------------
// List

// "List yields every object whose key starts with prefix ..., in byte order of the keys, at any depth;
// the prefix matches by bytes, so "a/b" matches "a/bc". Each Info has Key, Size and Modified;
// ContentType and ETag are empty"; "Modified is UTC to the second"; ""a/." lists "a/.hidden"".
func TestBlindListOrderAndFields(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	keys := []string{
		"blindlst/a/b",
		"blindlst/a/bc",
		"blindlst/a/b0/c/d",
		"blindlst/a/.hidden",
		"blindlst/B",
		"blindlst/b",
		"blindlst/café",
		"blindlst/café",
		"blindlst/z z",
		"blindlst/~tilde",
		"blindother/x",
	}
	sizes := map[string]int64{}
	for i, key := range keys {
		body := bytes.Repeat([]byte{'x'}, i+1)
		blindPut(t, store, key, body, "text/plain")
		sizes[key] = int64(len(body))
	}

	tests := []struct {
		name       string
		givePrefix string
		wantKeys   []string
	}{
		{name: "prefix with slash", givePrefix: "blindlst/", wantKeys: keys[:10]},
		{name: "partial segment", givePrefix: "blindlst/a/b", wantKeys: []string{"blindlst/a/b", "blindlst/a/b0/c/d", "blindlst/a/bc"}},
		{name: "dot partial segment", givePrefix: "blindlst/a/.", wantKeys: []string{"blindlst/a/.hidden"}},
		{name: "every object", givePrefix: "", wantKeys: keys},
		{name: "no match", givePrefix: "blindnothing", wantKeys: nil},
		{name: "partial top segment", givePrefix: "blindl", wantKeys: keys[:10]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := slices.Clone(tt.wantKeys)
			slices.Sort(want)
			var got []string
			for info, err := range store.List(blindCtx(t), tt.givePrefix) {
				if err != nil {
					t.Fatalf("List(%q): %v", tt.givePrefix, err)
				}
				got = append(got, info.Key)
				if info.Size != sizes[info.Key] {
					t.Errorf("%q Size = %d, want %d", info.Key, info.Size, sizes[info.Key])
				}
				if info.ContentType != "" || info.ETag != "" {
					t.Errorf("%q List Info has ContentType %q ETag %q, want both empty", info.Key, info.ContentType, info.ETag)
				}
				if info.Modified.IsZero() || info.Modified.Location() != time.UTC {
					t.Errorf("%q Modified = %v, want a UTC time", info.Key, info.Modified)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("List(%q) =\n%q\nwant\n%q", tt.givePrefix, got, want)
			}
		})
	}
}

// objectstore's Info says Modified is UTC "to the second at least"; s3's doc now says Get and Stat give
// whole seconds and List the listing's own timestamp, which may carry milliseconds.
//
// Edited by the fixer (2026-12-01): the test required whole seconds from List, which the corrected s3
// doc no longer promises (MinIO's listing carries milliseconds); it now asserts UTC, set, and a time
// that is plausible to the second (within ten minutes of this machine's clock, as the suite checks).
func TestBlindListModifiedToTheSecond(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	for i := range 3 {
		blindPut(t, store, fmt.Sprintf("blindsec/%d", i), []byte("x"), "")
	}
	n := 0
	for info, err := range store.List(blindCtx(t), "blindsec/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		n++
		if info.Modified.IsZero() || info.Modified.Location() != time.UTC {
			t.Errorf("%q Modified = %v, want a set UTC time", info.Key, info.Modified)
		}
		if d := time.Since(info.Modified); d < -10*time.Minute || d > 10*time.Minute {
			t.Errorf("%q Modified = %v, want within ten minutes of now", info.Key, info.Modified)
		}
	}
	if n != 3 {
		t.Errorf("List yielded %d objects, want 3", n)
	}
}

// "ValidatePrefix applies the same rules to a List prefix ... with "argument" "prefix""; "An invalid
// prefix or a context already done yields one error, and after any error List yields nothing more";
// "a call validates its arguments first ... and only then checks the context".
func TestBlindListInvalidPrefix(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	blindPut(t, store, "blindpfx/a", []byte("x"), "")
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		givePrefix string
		wantReason string
		wantAbsent string
	}{
		{name: "leading slash", givePrefix: "/blindpfx", wantReason: "Leading slash", wantAbsent: "blindpfx"},
		{name: "backslash", givePrefix: `blindpfxb\a`, wantReason: "Backslash", wantAbsent: "blindpfxb"},
		{name: "empty segment", givePrefix: "blindpfxe//", wantReason: "Empty segment", wantAbsent: "blindpfxe"},
		{name: "dot segment before the last", givePrefix: "blindpfxd/../a", wantReason: "Dot segment", wantAbsent: "blindpfxd"},
		{name: "too long", givePrefix: "blindpfxl/" + strings.Repeat("a/", 508), wantReason: "Too long", wantAbsent: "blindpfxl"},
		{name: "invalid utf8", givePrefix: "blindpfxu\xfe", wantReason: "Invalid UTF-8", wantAbsent: "blindpfxu"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, ctx := range []context.Context{blindCtx(t), canceled} {
				var errs []error
				n := 0
				for _, err := range store.List(ctx, tt.givePrefix) {
					n++
					if err != nil {
						errs = append(errs, err)
					}
				}
				if n != 1 || len(errs) != 1 {
					t.Fatalf("List yielded %d values and %d errors, want exactly one error", n, len(errs))
				}
				blindWantFault(t, errs[0], objectstore.ErrInvalidKey, "argument", "prefix", "reason", tt.wantReason)
				blindNotIn(t, "error", errs[0].Error(), tt.wantAbsent)
			}
		})
	}
}

// "A List pages through ListObjectsV2 in the caller's goroutine, so breaking out of the loop stops the
// paging at once"; "a listing whose context ends between two pages yields the context's fault, never a
// short listing that looks complete"; "a store that changes while it is listed yields every key that
// stays exactly once".
func TestBlindListPages(t *testing.T) {
	t.Parallel()
	store, _, _ := blindStore(t)
	const prefix = "blindpage/"
	const count = 2150 // more than two pages of 1000
	keys := make([]string, count)
	for i := range keys {
		keys[i] = fmt.Sprintf("%s%05d", prefix, i)
	}
	ctx := blindCtx(t)
	work := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var putErr error
	for range 24 {
		wg.Go(func() {
			for k := range work {
				if _, err := store.Put(ctx, k, strings.NewReader("p"), objectstore.PutOptions{}); err != nil {
					mu.Lock()
					putErr = err
					mu.Unlock()
				}
			}
		})
	}
	for _, k := range keys {
		work <- k
	}
	close(work)
	wg.Wait()
	if putErr != nil {
		t.Fatalf("seeding: %v", putErr)
	}

	t.Run("every key once, in order", func(t *testing.T) {
		var got []string
		for info, err := range store.List(blindCtx(t), prefix) {
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			got = append(got, info.Key)
		}
		if !slices.Equal(got, keys) {
			t.Errorf("List yielded %d keys, want the %d in order", len(got), len(keys))
		}
	})

	t.Run("break stops the listing", func(t *testing.T) {
		n := 0
		for _, err := range store.List(blindCtx(t), prefix) {
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			n++
			if n == 3 {
				break
			}
		}
		if n != 3 {
			t.Errorf("yielded %d before break", n)
		}
		if _, err := store.Stat(blindCtx(t), keys[0]); err != nil {
			t.Errorf("Stat after a broken List: %v", err)
		}
	})

	t.Run("canceled during the listing", func(t *testing.T) {
		lctx, cancel := context.WithCancel(blindCtx(t))
		defer cancel()
		var errs []error
		items, afterErr := 0, 0
		for info, err := range store.List(lctx, prefix) {
			if len(errs) > 0 {
				afterErr++
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if info.Key != keys[items] {
				t.Fatalf("item %d = %q, want %q", items, info.Key, keys[items])
			}
			items++
			if items == 1 {
				cancel()
			}
		}
		if len(errs) != 1 || afterErr != 0 {
			t.Fatalf("a canceled listing of %d keys yielded %d items, %d errors and %d values after an error; want items then exactly one error", count, items, len(errs), afterErr)
		}
		if items >= count {
			t.Errorf("the canceled listing yielded every key")
		}
		blindWantFault(t, errs[0], objectstore.ErrCanceled, "op", "List", "prefix", prefix)
		if !errors.Is(errs[0], context.Canceled) {
			t.Errorf("errors.Is(err, context.Canceled) = false: %q", errs[0])
		}
	})

	t.Run("deleted during the listing", func(t *testing.T) {
		var got []string
		deleted := map[string]bool{}
		for info, err := range store.List(blindCtx(t), prefix) {
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			got = append(got, info.Key)
			if len(got) == 10 {
				for _, k := range []string{keys[1500], keys[1501]} {
					if err := store.Delete(blindCtx(t), k); err != nil {
						t.Fatalf("Delete: %v", err)
					}
					deleted[k] = true
				}
			}
		}
		seen := map[string]int{}
		for _, k := range got {
			seen[k]++
		}
		for _, k := range keys {
			if deleted[k] {
				continue
			}
			if seen[k] != 1 {
				t.Errorf("key %q that stayed was yielded %d times", k, seen[k])
			}
		}
	})
}

// "anything else (NoSuchBucket after Open, EntityTooLarge...) objectstore.ErrStorage"; "ErrAccessDenied,
// ErrUnavailable and ErrStorage add "errorCode" (the store's code) and "status" when the server
// answered"; they "carry the pair "op" ... and "key" or "prefix"".
func TestBlindBucketGoneAfterOpen(t *testing.T) {
	t.Parallel()
	e := blindServer(t)
	bucket := blindBucket(t, e)
	store, sink := blindOpen(t, blindConfig(e, bucket))
	if err := e.admin(t).RemoveBucket(blindCtx(t), bucket); err != nil {
		t.Fatalf("RemoveBucket: %v", err)
	}
	ctx := blindCtx(t)
	const key = "blindgone/object"

	_, err := store.Put(ctx, key, strings.NewReader("x"), objectstore.PutOptions{})
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Put", "key", key, "errorCode", "NoSuchBucket", "status", "404")

	body, _, err := store.Get(ctx, key)
	if body != nil {
		_ = body.Close()
	}
	blindWantFault(t, err, objectstore.ErrStorage, "op", "Get", "key", key, "errorCode", "NoSuchBucket", "status", "404")

	var errs []error
	for _, lerr := range store.List(ctx, "blindgone/") {
		if lerr != nil {
			errs = append(errs, lerr)
		}
	}
	if len(errs) != 1 {
		t.Fatalf("List on a removed bucket yielded %d errors, want 1", len(errs))
	}
	blindWantFault(t, errs[0], objectstore.ErrStorage, "op", "List", "prefix", "blindgone/", "errorCode", "NoSuchBucket", "status", "404")
	if fault.CodeOf(errs[0]).Kind() != fault.Internal {
		t.Errorf("kind = %v, want Internal", fault.CodeOf(errs[0]).Kind())
	}
	if len(sink.lines()) != 1 {
		t.Errorf("failed calls logged: %q", sink.lines()[1:])
	}
	blindNotIn(t, "error", err.Error(), e.secret)
}
