package miniogo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go.g3deon.com/pkgs/tests/bench/objectstore/benchkit"
)

// client is minio-go as the driver would use it.
type client struct {
	mc     *minio.Client
	bucket string
	// sequential drops ConcurrentStreamParts: one part buffer, parts one after the other.
	sequential bool
}

func connect(endpoint *url.URL, secret string, rt http.RoundTripper, trailing bool) (*minio.Client, error) {
	if endpoint.User == nil {
		return nil, errors.New("the endpoint has no credentials")
	}
	if secret == "" {
		secret, _ = endpoint.User.Password()
	}
	return minio.New(endpoint.Host, &minio.Options{
		Creds:        credentials.NewStaticV4(endpoint.User.Username(), secret, ""),
		Secure:       endpoint.Scheme == "https",
		Transport:    rt,
		Region:       "us-east-1",
		BucketLookup: minio.BucketLookupPath,
		// minio-go counts attempts, not retries: its loop runs MaxRetries times (the default is 10).
		// The backoff cap, minio.DefaultRetryCap, is already 1 s.
		MaxRetries:      3,
		TrailingHeaders: trailing,
	})
}

func newVia(endpoint *url.URL, secret, bucket string, rt http.RoundTripper) (benchkit.Client, error) {
	mc, err := connect(endpoint, secret, rt, false)
	if err != nil {
		return nil, err
	}
	return &client{mc: mc, bucket: bucket}, nil
}

var candidate = benchkit.Candidate{
	Name: "miniogo",
	New: func(endpoint *url.URL, secret, bucket string) (benchkit.Client, error) {
		return newVia(endpoint, secret, bucket, nil)
	},
	NewVia: newVia,
}

// putOptions are the upload settings of the design: parts of 8 MiB, two in flight.
func (c *client) putOptions(contentType string) minio.PutObjectOptions {
	return minio.PutObjectOptions{ContentType: contentType, PartSize: 8 << 20, NumThreads: 2, ConcurrentStreamParts: !c.sequential}
}

func (c *client) MakeBucket(ctx context.Context) error {
	err := c.mc.MakeBucket(ctx, c.bucket, minio.MakeBucketOptions{Region: "us-east-1"})
	if minio.ToErrorResponse(err).Code == "BucketAlreadyOwnedByYou" {
		return nil
	}
	return err
}

// PutUnknown is the path the driver ships. The body is read into a growing buffer (never a whole
// part allocated up front) up to one part. If it ends within that part, one PutObject with the
// known size makes a single PUT; otherwise minio-go streams the buffered bytes and the rest as an
// unknown-length multipart upload. minio-go alone, with size -1, always makes three requests
// (initiate, one part, complete) and allocates about 17 MiB, even for one byte.
func (c *client) PutUnknown(ctx context.Context, key string, body io.Reader, contentType string) error {
	const partSize = 8 << 20
	var buf bytes.Buffer
	if _, err := io.CopyN(&buf, body, partSize); err != nil {
		if !errors.Is(err, io.EOF) {
			return err
		}
		// The body ended within one part: a single PUT, never multipart.
		opts := c.putOptions(contentType)
		opts.DisableMultipart = true
		_, err := c.mc.PutObject(ctx, c.bucket, key, bytes.NewReader(buf.Bytes()), int64(buf.Len()), opts)
		return err
	}
	_, err := c.mc.PutObject(ctx, c.bucket, key, io.MultiReader(&buf, body), -1, c.putOptions(contentType))
	return err
}

func (c *client) PutKnown(ctx context.Context, key string, body []byte) error {
	_, err := c.mc.PutObject(ctx, c.bucket, key, bytes.NewReader(body), int64(len(body)), c.putOptions(""))
	return err
}

// Get forces the request with Stat: GetObject is lazy, so a missing key would otherwise show only
// on the first Read.
func (c *client) Get(ctx context.Context, key string, w io.Writer) (int64, error) {
	obj, err := c.mc.GetObject(ctx, c.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return 0, err
	}
	defer obj.Close()
	if _, err := obj.Stat(); err != nil {
		return 0, err
	}
	return io.Copy(w, obj)
}

func (c *client) Stat(ctx context.Context, key string) (int64, string, error) {
	info, err := c.mc.StatObject(ctx, c.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, "", err
	}
	return info.Size, info.ContentType, nil
}

func (c *client) List(ctx context.Context, prefix string) (int, error) {
	// Cancelling stops the library's paging goroutine if we return early.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	n := 0
	for obj := range c.mc.ListObjects(ctx, c.bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if obj.Err != nil {
			return n, obj.Err
		}
		n++
	}
	return n, nil
}

func (c *client) IsNotFound(err error) bool {
	resp := minio.ToErrorResponse(err)
	return resp.Code == "NoSuchKey" || resp.StatusCode == http.StatusNotFound
}

func TestGates(t *testing.T) { benchkit.RunGates(t, candidate) }

func BenchmarkS3(b *testing.B) { benchkit.BenchmarkAll(b, candidate) }

// The probes of the plan's Task 8; each prints "probe miniogo <name>: <result>" and none fails.

func TestProbes(t *testing.T) {
	t.Run("EmptyAndTiny", func(t *testing.T) { benchkit.ProbeEmptyAndTiny(t, candidate) })
	t.Run("Requests", func(t *testing.T) { benchkit.ProbeRequests(t, candidate) })
	t.Run("Retries", func(t *testing.T) { benchkit.ProbeRetries(t, candidate) })
	t.Run("Defaults", func(t *testing.T) {
		fmt.Fprintf(t.Output(), "probe miniogo e_defaults: minio.MaxRetry=%d (attempts) DefaultRetryUnit=%s DefaultRetryCap=%s; policy set with Options.MaxRetries=3\n",
			minio.MaxRetry, minio.DefaultRetryUnit, minio.DefaultRetryCap)
	})
	t.Run("Checksums", probeChecksums)
	t.Run("Sequential", probeSequential)
}

// probeSequential: ConcurrentStreamParts takes NumThreads buffers of PartSize at once and always
// makes a multipart upload, even for one byte. Without it, how do the requests and the streaming
// peak change?
func probeSequential(t *testing.T) {
	endpoint := benchkit.NeedMinIO(t)
	for _, v := range []struct {
		name       string
		sequential bool
	}{{"sequential", true}, {"planDefaults", false}} {
		rt := &benchkit.CountingTransport{}
		mc, err := connect(endpoint, "", rt, false)
		if err != nil {
			t.Fatal(err)
		}
		cl := &client{mc: mc, bucket: benchkit.BucketName(candidate), sequential: v.sequential}
		benchkit.ProbeVariant(t, candidate, v.name, cl, rt)
	}
}

// probeChecksums (b), for minio-go: a Put and a Get with its defaults (no trailing checksum
// headers) and with Options.TrailingHeaders, its switch for them.
func probeChecksums(t *testing.T) {
	endpoint := benchkit.NeedMinIO(t)
	benchkit.EnsureBucket(t, candidate)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, mode := range []struct {
		name     string
		trailing bool
	}{{"Default", false}, {"TrailingHeaders", true}} {
		mc, err := connect(endpoint, "", nil, mode.trailing)
		if err != nil {
			t.Fatal(err)
		}
		cl := &client{mc: mc, bucket: benchkit.BucketName(candidate)}
		for _, size := range []int{1 << 10, 20 << 20} {
			key := fmt.Sprintf("probe/checksums/%s/%d", mode.name, size)
			want := benchkit.Payload(size)
			perr := cl.PutUnknown(ctx, key, benchkit.OnlyReader(bytes.NewReader(want)), "")
			kerr := cl.PutKnown(ctx, key+"-known", want)
			var got bytes.Buffer
			_, gerr := cl.Get(ctx, key, &got)
			fmt.Fprintf(t.Output(), "probe miniogo b_checksums_%s_%dB: PutUnknown=%v PutKnown=%v Get=%v bytesEqual=%v\n",
				mode.name, size, perr, kerr, gerr, bytes.Equal(got.Bytes(), want))
		}
	}
}
