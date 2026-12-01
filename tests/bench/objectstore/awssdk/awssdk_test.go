package awssdk_test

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

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"go.g3deon.com/pkgs/tests/bench/objectstore/benchkit"
)

// client is the AWS SDK for Go v2 as the driver would use it: the S3 client for the small calls and
// transfermanager for every upload of unknown length.
type client struct {
	s3     *s3.Client
	upload *transfermanager.Client
	bucket string
}

// options builds the S3 client's settings. checksums is how request and response checksums are
// set; the candidate always asks for "when required", the probe tries the SDK's default too.
func options(endpoint *url.URL, secret string, rt http.RoundTripper, req aws.RequestChecksumCalculation, resp aws.ResponseChecksumValidation) (s3.Options, error) {
	if endpoint.User == nil {
		return s3.Options{}, errors.New("the endpoint has no credentials")
	}
	user := endpoint.User.Username()
	if secret == "" {
		secret, _ = endpoint.User.Password()
	}
	opts := s3.Options{
		Region:       "us-east-1",
		BaseEndpoint: aws.String(endpoint.Scheme + "://" + endpoint.Host),
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: user, SecretAccessKey: secret, Source: "bench"}, nil
		}),
		RequestChecksumCalculation: req,
		ResponseChecksumValidation: resp,
		Retryer: retry.NewStandard(func(o *retry.StandardOptions) {
			o.MaxAttempts = 3
			o.MaxBackoff = time.Second
		}),
	}
	if rt != nil {
		opts.HTTPClient = &http.Client{Transport: rt}
	}
	return opts, nil
}

func newWith(opts s3.Options, bucket string, req aws.RequestChecksumCalculation, tweak ...func(*transfermanager.Options)) *client {
	c := s3.New(opts)
	return &client{
		s3: c,
		upload: transfermanager.New(c, func(o *transfermanager.Options) {
			o.PartSizeBytes = 8 << 20
			o.Concurrency = 2
			o.RequestChecksumCalculation = req
			for _, f := range tweak {
				f(o)
			}
		}),
		bucket: bucket,
	}
}

func newVia(endpoint *url.URL, secret, bucket string, rt http.RoundTripper) (benchkit.Client, error) {
	const (
		req  = aws.RequestChecksumCalculationWhenRequired
		resp = aws.ResponseChecksumValidationWhenRequired
	)
	opts, err := options(endpoint, secret, rt, req, resp)
	if err != nil {
		return nil, err
	}
	return newWith(opts, bucket, req), nil
}

var candidate = benchkit.Candidate{
	Name: "awssdk",
	New: func(endpoint *url.URL, secret, bucket string) (benchkit.Client, error) {
		return newVia(endpoint, secret, bucket, nil)
	},
	NewVia: newVia,
}

func (c *client) MakeBucket(ctx context.Context) error {
	_, err := c.s3.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: &c.bucket})
	var owned *types.BucketAlreadyOwnedByYou
	if errors.As(err, &owned) {
		return nil
	}
	return err
}

func (c *client) PutUnknown(ctx context.Context, key string, body io.Reader, contentType string) error {
	in := &transfermanager.UploadObjectInput{Bucket: &c.bucket, Key: &key, Body: body}
	if contentType != "" {
		in.ContentType = &contentType
	}
	_, err := c.upload.UploadObject(ctx, in)
	return err
}

func (c *client) PutKnown(ctx context.Context, key string, body []byte) error {
	_, err := c.s3.PutObject(ctx, &s3.PutObjectInput{Bucket: &c.bucket, Key: &key, Body: bytes.NewReader(body)})
	return err
}

func (c *client) Get(ctx context.Context, key string, w io.Writer) (int64, error) {
	out, err := c.s3.GetObject(ctx, &s3.GetObjectInput{Bucket: &c.bucket, Key: &key})
	if err != nil {
		return 0, err
	}
	defer out.Body.Close()
	return io.Copy(w, out.Body)
}

func (c *client) Stat(ctx context.Context, key string) (int64, string, error) {
	out, err := c.s3.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &c.bucket, Key: &key})
	if err != nil {
		return 0, "", err
	}
	return aws.ToInt64(out.ContentLength), aws.ToString(out.ContentType), nil
}

func (c *client) List(ctx context.Context, prefix string) (int, error) {
	n := 0
	pages := s3.NewListObjectsV2Paginator(c.s3, &s3.ListObjectsV2Input{Bucket: &c.bucket, Prefix: &prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return n, err
		}
		n += len(page.Contents)
	}
	return n, nil
}

func (c *client) IsNotFound(err error) bool {
	var noKey *types.NoSuchKey
	var notFound *types.NotFound
	return errors.As(err, &noKey) || errors.As(err, &notFound)
}

func TestGates(t *testing.T) { benchkit.RunGates(t, candidate) }

func BenchmarkS3(b *testing.B) { benchkit.BenchmarkAll(b, candidate) }

// The probes of the plan's Task 8; each prints "probe awssdk <name>: <result>" and none fails.

func TestProbes(t *testing.T) {
	t.Run("EmptyAndTiny", func(t *testing.T) { benchkit.ProbeEmptyAndTiny(t, candidate) })
	t.Run("Requests", func(t *testing.T) { benchkit.ProbeRequests(t, candidate) })
	t.Run("Retries", func(t *testing.T) { benchkit.ProbeRetries(t, candidate) })
	t.Run("Defaults", func(t *testing.T) {
		fmt.Fprintf(t.Output(), "probe awssdk e_defaults: retry.DefaultMaxAttempts=%d retry.DefaultMaxBackoff=%s; policy set with retry.NewStandard MaxAttempts=3 MaxBackoff=1s\n",
			retry.DefaultMaxAttempts, retry.DefaultMaxBackoff)
	})
	t.Run("Checksums", probeChecksums)
	t.Run("ThresholdIsPartSize", probeThreshold)
}

// probeThreshold: transfermanager's MultipartUploadThreshold defaults to 16 MiB, so its first read
// holds up to 16 MiB and a body under it is one PUT. With the threshold set to the part size, how
// do the requests and the streaming peak change?
func probeThreshold(t *testing.T) {
	endpoint := benchkit.NeedMinIO(t)
	rt := &benchkit.CountingTransport{}
	opts, err := options(endpoint, "", rt, aws.RequestChecksumCalculationWhenRequired, aws.ResponseChecksumValidationWhenRequired)
	if err != nil {
		t.Fatal(err)
	}
	cl := newWith(opts, benchkit.BucketName(candidate), aws.RequestChecksumCalculationWhenRequired,
		func(o *transfermanager.Options) { o.MultipartUploadThreshold = o.PartSizeBytes })
	benchkit.ProbeVariant(t, candidate, "threshold8MiB", cl, rt)

	// The same, for the settings of the plan, to see whether the peak is stable from run to run.
	rt2 := &benchkit.CountingTransport{}
	opts, _ = options(endpoint, "", rt2, aws.RequestChecksumCalculationWhenRequired, aws.ResponseChecksumValidationWhenRequired)
	benchkit.ProbeVariant(t, candidate, "planDefaults", newWith(opts, benchkit.BucketName(candidate), aws.RequestChecksumCalculationWhenRequired), rt2)
}

// probeChecksums (b): does a Put (the upload manager's and PutObject's) and a Get work against
// MinIO with checksums "when required" and with the SDK's default ("when supported")?
func probeChecksums(t *testing.T) {
	endpoint := benchkit.NeedMinIO(t)
	benchkit.EnsureBucket(t, candidate)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, mode := range []struct {
		name string
		req  aws.RequestChecksumCalculation
		resp aws.ResponseChecksumValidation
	}{
		{"WhenRequired", aws.RequestChecksumCalculationWhenRequired, aws.ResponseChecksumValidationWhenRequired},
		{"SDKDefault", aws.RequestChecksumCalculationWhenSupported, aws.ResponseChecksumValidationWhenSupported},
	} {
		opts, err := options(endpoint, "", nil, mode.req, mode.resp)
		if err != nil {
			t.Fatal(err)
		}
		cl := newWith(opts, benchkit.BucketName(candidate), mode.req)
		for _, size := range []int{1 << 10, 20 << 20} {
			key := fmt.Sprintf("probe/checksums/%s/%d", mode.name, size)
			want := benchkit.Payload(size)
			perr := cl.PutUnknown(ctx, key, benchkit.OnlyReader(bytes.NewReader(want)), "")
			kerr := cl.PutKnown(ctx, key+"-known", want)
			var got bytes.Buffer
			_, gerr := cl.Get(ctx, key, &got)
			fmt.Fprintf(t.Output(), "probe awssdk b_checksums_%s_%dB: PutUnknown=%v PutKnown=%v Get=%v bytesEqual=%v\n",
				mode.name, size, perr, kerr, gerr, bytes.Equal(got.Bytes(), want))
		}
	}
}
