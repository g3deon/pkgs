package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

var _ objectstore.Store = (*Store)(nil)

// firstBuffer is how much of a Put's buffer is allocated before the body shows it needs more.
const firstBuffer = 32 << 10

// Store is an objectstore.Store over an S3-compatible bucket, safe for concurrent use. Open makes one.
type Store struct {
	c        client
	logger   *slog.Logger
	partSize int
}

// Open validates cfg, builds the client and checks that the bucket exists and is reachable with one
// HEAD request; it never creates the bucket. A nil logger panics. A bucket that is missing, a refused
// credential or a store that cannot be reached is ErrOpen wrapping the fault of the cause.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		panic("s3: Open needs a logger")
	}
	cfg, err := cfg.validated()
	if err != nil {
		return nil, err
	}
	host := hostOf(cfg)
	c, err := newMinioClient(cfg)
	if err != nil {
		return nil, fault.Wrap(err, objectstore.ErrOpen, "bucket", cfg.Bucket, "host", host)
	}
	exists, err := c.bucketExists(ctx)
	if err == nil && !exists {
		// A HEAD answer has no body, so only the status is known (see storeFault).
		err = fault.Wrap(errHeadAnswer, objectstore.ErrStorage, "op", "Open", "status", http.StatusNotFound)
	} else if err != nil {
		err = storeFault(ctx, err, "Open", "", "")
	}
	if err != nil {
		c.close()
		return nil, fault.Wrap(err, objectstore.ErrOpen, "bucket", cfg.Bucket, "host", host)
	}
	logger.Info("objectstore.opened", "driver", "s3", "bucket", cfg.Bucket, "host", host)
	return &Store{c: c, logger: logger, partSize: cfg.PartSizeMiB << 20}, nil
}

// hostOf is the server's host and port as the logs and ErrOpen name it; validated has made sure the
// endpoint holds nothing else.
func hostOf(cfg Config) string {
	if cfg.Endpoint == "" {
		return awsHost
	}
	u, _ := url.Parse(cfg.Endpoint)
	return u.Host
}

// Close drops the idle connections. The Store needs no other cleanup, and calls after it still work
// (they open new connections), so it never fails.
func (s *Store) Close() error {
	s.c.close()
	return nil
}

// Put implements objectstore.Store. A body that ends within one part (PartSizeMiB) is one PUT; a
// longer one is a multipart upload that never holds more than a few parts, and the library aborts
// the upload when the Put fails. A body of exactly one part cannot be told from a longer one until
// it is read, so it is sent as a multipart upload of one part.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, opts objectstore.PutOptions) (objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return objectstore.Info{}, err
	}
	if err := objectstore.ValidateContentType(opts.ContentType); err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "op", "Put", "key", key); err != nil {
		return objectstore.Info{}, err
	}
	contentType := opts.ContentType
	if contentType == "" {
		contentType = objectstore.DefaultContentType
	}

	src := &countingBody{ctx: ctx, r: body}
	buf, ended, err := s.fill(src)
	if err != nil {
		return objectstore.Info{}, putFault(ctx, src, key, err)
	}
	var etag string
	if ended {
		etag, err = s.c.putSmall(ctx, key, contentType, buf)
	} else {
		etag, err = s.c.putLarge(ctx, key, contentType, io.MultiReader(bytes.NewReader(buf), src))
	}
	if err != nil {
		return objectstore.Info{}, putFault(ctx, src, key, err)
	}
	return objectstore.Info{Key: key, Size: src.n, ContentType: contentType, ETag: trimETag(etag)}, nil
}

// putFault is the fault of a Put that failed with err. The context wins: a body bound to it fails
// when it ends, and the store's request fails with it. Then the body's own error, which is not the
// store's fault, then the store's.
func putFault(ctx context.Context, src *countingBody, key string, err error) error {
	if cerr := ctxFault(ctx, "op", "Put", "key", key); cerr != nil {
		return cerr
	}
	if src.err != nil {
		return fault.Wrap(src.err, objectstore.ErrBodyRead, "key", key)
	}
	return storeFault(ctx, err, "Put", "key", key)
}

// fill reads src until the buffer holds a whole part or src ends, and reports which. The buffer
// grows geometrically from firstBuffer but never past one part, so a small object costs about its
// own size and a large one one part (a plain bytes.Buffer doubles past the part: 54.6 MB allocated for
// a 32 MiB Put against 37.7 MB with the cap). The buffers are not pooled: kept across a collection, a part's buffer
// raised the peak of a 64 MiB Put from 16.4 to 24.1 MiB for a gain of milliseconds beside a network
// round trip, and a pooled buffer handed back while the HTTP transport still reads it is a race.
func (s *Store) fill(src io.Reader) (buf []byte, ended bool, err error) {
	buf = make([]byte, 0, min(firstBuffer, s.partSize))
	for {
		if len(buf) == cap(buf) {
			if cap(buf) >= s.partSize {
				return buf, false, nil
			}
			bigger := make([]byte, len(buf), min(2*cap(buf), s.partSize))
			copy(bigger, buf)
			buf = bigger
		}
		n, err := src.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if errors.Is(err, io.EOF) {
			return buf, true, nil
		}
		if err != nil {
			return buf, false, err
		}
	}
}

// countingBody is the body a Put reads: it looks at the context before each Read, counts the bytes
// and keeps the first error that is not the end, so the Put can tell the body's failure from the
// store's.
type countingBody struct {
	ctx context.Context
	r   io.Reader
	n   int64
	err error
}

func (b *countingBody) Read(p []byte) (int, error) {
	if err := b.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := b.r.Read(p)
	b.n += int64(n)
	if err != nil && !errors.Is(err, io.EOF) && b.err == nil {
		b.err = err
	}
	return n, err
}

// Get implements objectstore.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return nil, objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "op", "Get", "key", key); err != nil {
		return nil, objectstore.Info{}, err
	}
	rc, info, err := s.c.get(ctx, key)
	if err != nil {
		return nil, objectstore.Info{}, storeFault(ctx, err, "Get", "key", key)
	}
	return &reader{ctx: ctx, key: key, rc: rc}, info, nil
}

// Stat implements objectstore.Store.
func (s *Store) Stat(ctx context.Context, key string) (objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "op", "Stat", "key", key); err != nil {
		return objectstore.Info{}, err
	}
	info, err := s.c.stat(ctx, key)
	if err != nil {
		return objectstore.Info{}, storeFault(ctx, err, "Stat", "key", key)
	}
	return info, nil
}

// Delete implements objectstore.Store. S3 answers 204 for a key that is not there; a store that
// answers 404 is told the same.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := objectstore.ValidateKey(key); err != nil {
		return err
	}
	if err := ctxFault(ctx, "op", "Delete", "key", key); err != nil {
		return err
	}
	err := s.c.remove(ctx, key)
	if err != nil && ctx.Err() == nil && isNotFound(err) {
		return nil
	}
	if err != nil {
		return storeFault(ctx, err, "Delete", "key", key)
	}
	return nil
}

// List implements objectstore.Store.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error] {
	return func(yield func(objectstore.Info, error) bool) {
		if err := objectstore.ValidatePrefix(prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}
		if err := ctxFault(ctx, "op", "List", "prefix", prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}
		for info, err := range s.c.list(ctx, prefix) {
			if err != nil {
				yield(objectstore.Info{}, storeFault(ctx, err, "List", "prefix", prefix))
				return
			}
			// An object another writer put under a key objectstore.ValidateKey refuses (the console's "folder"
			// object "dir/") is left out, as local leaves out a name that is no key's escape: every key
			// List yields is one Get, Stat and Delete accept.
			if objectstore.ValidateKey(info.Key) != nil {
				continue
			}
			if !yield(info, nil) {
				return
			}
		}
	}
}

// reader is a Get's reader: it stays bound to the Get's context and reports a failed read as a fault.
type reader struct {
	ctx    context.Context
	key    string
	rc     io.ReadCloser
	closed atomic.Bool
}

func (r *reader) Read(p []byte) (int, error) {
	if err := ctxFault(r.ctx, "op", "Read", "key", r.key); err != nil {
		return 0, err
	}
	n, err := r.rc.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, storeFault(r.ctx, err, "Read", "key", r.key)
	}
	return n, err
}

// Close is safe to call twice: the body of the HTTP response it closes is harmless to close again, and
// the guard keeps it so whatever the library returns.
func (r *reader) Close() error {
	if r.closed.Swap(true) {
		return nil
	}
	return r.rc.Close()
}
