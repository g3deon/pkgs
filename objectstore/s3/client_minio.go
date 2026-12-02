package s3

import (
	"bytes"
	"context"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"go.g3deon.com/pkgs/objectstore"
)

// client is what the driver needs of an S3 library; minioClient is the one implementation, so no
// other file imports minio-go and the library can be replaced without touching the Store. Every
// method returns the library's own error: errors.go turns it into a fault.
type client interface {
	bucketExists(ctx context.Context) (bool, error)
	// putSmall stores data, a whole object that fits in one part, with a single request.
	putSmall(ctx context.Context, key, contentType string, data []byte) (etag string, err error)
	// putLarge stores body, of unknown length, as a multipart upload. The library aborts the upload
	// when it fails, also when the context ended.
	putLarge(ctx context.Context, key, contentType string, body io.Reader) (etag string, err error)
	stat(ctx context.Context, key string) (objectstore.Info, error)
	// get makes the request before it returns, so a missing key shows here and not at the first Read.
	get(ctx context.Context, key string) (io.ReadCloser, objectstore.Info, error)
	remove(ctx context.Context, key string) error
	list(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error]
	close()
}

// awsHost is where an empty Endpoint points; minio-go signs for the region it is given.
const awsHost = "s3.amazonaws.com"

// maxAttempts is the retry policy: 3 attempts in all, each wait capped at one second. minio-go's
// MaxRetries counts attempts, not retries, and its own backoff cap (minio.DefaultRetryCap) is
// already one second.
const maxAttempts = 3

type minioClient struct {
	mc        *minio.Client
	transport *http.Transport
	bucket    string
	partSize  uint64
	threads   uint
}

// newMinioClient builds the client for a validated Config. It reaches no network.
func newMinioClient(cfg Config) (*minioClient, error) {
	host, secure := awsHost, true
	if cfg.Endpoint != "" {
		// validated has checked the endpoint: a scheme, a host and perhaps a port.
		u, err := url.Parse(cfg.Endpoint)
		if err != nil {
			return nil, err
		}
		host, secure = u.Host, u.Scheme == "https"
	}
	// Auto is minio-go's own choice: the bucket in the host name for AWS, Google and Aliyun (except a
	// bucket with dots over https, whose name no wildcard certificate covers), in the path anywhere else.
	lookup := minio.BucketLookupAuto
	if cfg.PathStyle {
		lookup = minio.BucketLookupPath
	}
	// Its own transport, so Close can drop the idle connections.
	transport, err := minio.DefaultTransport(secure)
	if err != nil {
		return nil, err
	}
	mc, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey.Reveal(), ""),
		Secure:       secure,
		Transport:    transport,
		Region:       cfg.Region,
		BucketLookup: lookup,
		MaxRetries:   maxAttempts,
	})
	if err != nil {
		return nil, err
	}
	return &minioClient{
		mc:        mc,
		transport: transport,
		bucket:    cfg.Bucket,
		partSize:  uint64(cfg.PartSizeMiB) << 20,
		threads:   uint(cfg.Concurrency),
	}, nil
}

func (c *minioClient) bucketExists(ctx context.Context) (bool, error) {
	return c.mc.BucketExists(ctx, c.bucket)
}

func (c *minioClient) putSmall(ctx context.Context, key, contentType string, data []byte) (string, error) {
	opts := c.putOptions(contentType)
	// One PUT whatever the size: the object fits in a part, and a seekable body is what lets the
	// library retry.
	opts.DisableMultipart = true
	info, err := c.mc.PutObject(ctx, c.bucket, key, bytes.NewReader(data), int64(len(data)), opts)
	return info.ETag, err
}

func (c *minioClient) putLarge(ctx context.Context, key, contentType string, body io.Reader) (string, error) {
	info, err := c.mc.PutObject(ctx, c.bucket, key, body, -1, c.putOptions(contentType))
	return info.ETag, err
}

func (c *minioClient) putOptions(contentType string) minio.PutObjectOptions {
	return minio.PutObjectOptions{
		ContentType: contentType,
		PartSize:    c.partSize,
		NumThreads:  c.threads,
		// Reads the body in this goroutine into Concurrency part buffers while the parts go out,
		// so memory stays at a few parts. Without it a part is sent before the next is read.
		ConcurrentStreamParts: true,
	}
}

func (c *minioClient) stat(ctx context.Context, key string) (objectstore.Info, error) {
	st, err := c.mc.StatObject(ctx, c.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return objectstore.Info{}, err
	}
	return infoOf(key, st), nil
}

// get is one GET whose answer holds both the bytes and the Info, so the Info and the bytes are of the
// same version and a missing key fails here. minio-go's Client.GetObject is lazy (a missing key shows
// only at the first Read) and its Object stats with a HEAD and then pins the GET to that ETag, which
// a Put that replaces the key in between turns into a failed Read.
func (c *minioClient) get(ctx context.Context, key string) (io.ReadCloser, objectstore.Info, error) {
	body, st, _, err := minio.Core{Client: c.mc}.GetObject(ctx, c.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, objectstore.Info{}, err
	}
	return body, infoOf(key, st), nil
}

func (c *minioClient) remove(ctx context.Context, key string) error {
	return c.mc.RemoveObject(ctx, c.bucket, key, minio.RemoveObjectOptions{})
}

func (c *minioClient) list(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error] {
	return func(yield func(objectstore.Info, error) bool) {
		opts := minio.ListObjectsOptions{Prefix: prefix, Recursive: true}
		cut := endsInDot(prefix)
		if cut {
			// MinIO refuses a prefix whose last segment is "." or ".." (objectstore.ValidatePrefix allows
			// it: "a/." lists "a/.hidden"), so the listing starts from the prefix cut at its last "/"
			// and the keys are filtered here by the whole prefix. (StartAfter would skip the keys that
			// sort before it, but MinIO refuses a StartAfter with a dot segment as well.)
			opts.Prefix = prefix[:strings.LastIndexByte(prefix, '/')+1]
		}
		// ListObjectsIter pages in the caller's goroutine, so breaking out of the loop stops it. Its
		// channel twin, ListObjects, pages in a goroutine that blocks for good when the loop stops reading.
		for obj := range c.mc.ListObjectsIter(ctx, c.bucket, opts) {
			if obj.Err != nil {
				yield(objectstore.Info{}, obj.Err)
				return
			}
			if cut && !strings.HasPrefix(obj.Key, prefix) {
				// The keys with the prefix are one run in byte order, which starts after the prefix
				// itself: a key past it without the prefix is past the run, and nothing else matches.
				if obj.Key > prefix {
					return
				}
				continue
			}
			// MinIO's listing carries milliseconds and Get and Stat give the whole second of Last-Modified:
			// cut here so the same object reports the same Modified in every call.
			info := objectstore.Info{Key: obj.Key, Size: obj.Size, Modified: obj.LastModified.UTC().Truncate(time.Second)}
			if !yield(info, nil) {
				return
			}
		}
		// The library ends the listing without an error when it finds the context done between two
		// pages, which would read as a complete listing.
		if err := ctx.Err(); err != nil {
			yield(objectstore.Info{}, err)
		}
	}
}

// endsInDot is whether the last segment of prefix is "." or "..", which MinIO refuses as a prefix.
func endsInDot(prefix string) bool {
	last := prefix[strings.LastIndexByte(prefix, '/')+1:]
	return last == "." || last == ".."
}

func (c *minioClient) close() { c.transport.CloseIdleConnections() }

// infoOf is an object's Info from its stat. An object that was not stored by this driver may have no
// content type, which the interface reports as the default.
func infoOf(key string, st minio.ObjectInfo) objectstore.Info {
	contentType := st.ContentType
	if contentType == "" {
		contentType = objectstore.DefaultContentType
	}
	return objectstore.Info{
		Key:         key,
		Size:        st.Size,
		ContentType: contentType,
		ETag:        trimETag(st.ETag),
		Modified:    st.LastModified.UTC(),
	}
}

// trimETag drops the quotes a store puts around an ETag.
func trimETag(etag string) string {
	return strings.Trim(etag, `"`)
}
