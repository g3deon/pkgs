// Package memory is an objectstore.Store that keeps every object in RAM, with no limit. It is the
// fake of a program's own tests (the program depends on the objectstore.Store port, a test hands it
// New()) and fits a single process whose objects may vanish at exit.
//
// It is the one driver that holds a whole object in memory: Put reads the body into a new byte slice.
// It refuses a key that is a parent or a child of another with objectstore.ErrKeyConflict, as local
// does, so a program tested here does not come to rely on the two coexisting.
//
// A reader that Get returned keeps the version it opened, whatever a later Put or Delete does, and
// stays bound to the Get's context: a Read after it ends is ErrCanceled or ErrTimeout (pair "op"
// Read). The ETag of an object is 16 random bytes in lowercase hex made at each Put. A List holds no
// lock while the caller's loop body runs, so the body may call Put or Delete. There is no Close and
// no limit on the size or the number of objects. The Info of each call, the order of checks and the
// faults are those of package objectstore.
package memory

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

var _ objectstore.Store = (*Store)(nil)

// Store is an in-memory objectstore.Store, safe for concurrent use. Make it with New.
type Store struct {
	mu      sync.RWMutex
	objects map[string]*object
	keys    []string // the keys of objects, sorted by bytes, so List needs no sort
}

// object is never changed once stored: a Put makes a new one and swaps it in, so a reader that
// opened the old one keeps its version without a copy.
type object struct {
	data        []byte
	contentType string
	etag        string
	modified    time.Time
}

func (o *object) info(key string) objectstore.Info {
	return objectstore.Info{
		Key:         key,
		Size:        int64(len(o.data)),
		ContentType: o.contentType,
		ETag:        o.etag,
		Modified:    o.modified,
	}
}

// New returns an empty store.
func New() *Store {
	return &Store{objects: make(map[string]*object)}
}

// Put implements objectstore.Store. The whole body is read before the lock is taken, so a slow
// body never stops readers.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, opts objectstore.PutOptions) (objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return objectstore.Info{}, err
	}
	if err := objectstore.ValidateContentType(opts.ContentType); err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Put", "key", key); err != nil {
		return objectstore.Info{}, err
	}

	data, err := io.ReadAll(&bodyReader{ctx: ctx, key: key, r: body})
	// The context wins over the body's error: a body bound to the caller's context fails with its
	// error when the context ends, and that is a canceled call, not a broken upload. Nothing is
	// stored either way, as in the drivers that stream.
	if cerr := ctxFault(ctx, "Put", "key", key); cerr != nil {
		return objectstore.Info{}, cerr
	}
	if err != nil {
		return objectstore.Info{}, fault.Wrap(err, objectstore.ErrBodyRead, "key", key)
	}

	contentType := opts.ContentType
	if contentType == "" {
		contentType = objectstore.DefaultContentType
	}
	obj := &object{data: data, contentType: contentType, etag: newETag()}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conflicts(key) {
		return objectstore.Info{}, fault.New(objectstore.ErrKeyConflict, "key", key)
	}
	obj.modified = time.Now().UTC()
	if _, found := s.objects[key]; !found {
		i, _ := slices.BinarySearch(s.keys, key)
		s.keys = slices.Insert(s.keys, i, key)
	}
	s.objects[key] = obj

	info := obj.info(key)
	info.Modified = time.Time{} // Put does not report it: S3 cannot without another request
	return info, nil
}

// conflicts reports whether key is the parent or a child of a stored key (never key itself). The
// caller holds the lock.
func (s *Store) conflicts(key string) bool {
	// A child: some proper ancestor of key is stored.
	for i := 0; i < len(key); i++ {
		if key[i] == '/' {
			if _, found := s.objects[key[:i]]; found {
				return true
			}
		}
	}
	// A parent: the first stored key at or after key+"/" starts with it, since every key under key
	// sorts together from there.
	dir := key + "/"
	i, _ := slices.BinarySearch(s.keys, dir)
	return i < len(s.keys) && strings.HasPrefix(s.keys[i], dir)
}

// Get implements objectstore.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return nil, objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Get", "key", key); err != nil {
		return nil, objectstore.Info{}, err
	}
	obj, found := s.lookup(key)
	if !found {
		return nil, objectstore.Info{}, fault.New(objectstore.ErrNotFound, "key", key)
	}
	return &reader{ctx: ctx, key: key, r: bytes.NewReader(obj.data)}, obj.info(key), nil
}

// Stat implements objectstore.Store.
func (s *Store) Stat(ctx context.Context, key string) (objectstore.Info, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Stat", "key", key); err != nil {
		return objectstore.Info{}, err
	}
	obj, found := s.lookup(key)
	if !found {
		return objectstore.Info{}, fault.New(objectstore.ErrNotFound, "key", key)
	}
	return obj.info(key), nil
}

func (s *Store) lookup(key string) (*object, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	obj, found := s.objects[key]
	return obj, found
}

// Delete implements objectstore.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	if err := objectstore.ValidateKey(key); err != nil {
		return err
	}
	if err := ctxFault(ctx, "Delete", "key", key); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := s.objects[key]; !found {
		return nil
	}
	delete(s.objects, key)
	i, _ := slices.BinarySearch(s.keys, key)
	s.keys = slices.Delete(s.keys, i, i+1)
	return nil
}

// List implements objectstore.Store. It holds the lock only while it picks the next key, never
// while the caller's loop body runs, so the body may call Put or Delete.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error] {
	return func(yield func(objectstore.Info, error) bool) {
		if err := objectstore.ValidatePrefix(prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}
		if err := ctxFault(ctx, "List", "prefix", prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}

		last, started := prefix, false
		for {
			info, ok := s.next(prefix, last, started)
			if !ok {
				return
			}
			if err := ctxFault(ctx, "List", "prefix", prefix); err != nil {
				yield(objectstore.Info{}, err)
				return
			}
			if !yield(info, nil) {
				return
			}
			last, started = info.Key, true
		}
	}
}

// next returns the first key with the prefix that sorts after last (at or after it when the listing
// has not started: the prefix itself may be a key), as List needs it. A key deleted since the last
// call is simply not found, and one added after last is.
func (s *Store) next(prefix, last string, started bool) (objectstore.Info, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, found := slices.BinarySearch(s.keys, last)
	if found && started {
		i++
	}
	if i >= len(s.keys) || !strings.HasPrefix(s.keys[i], prefix) {
		return objectstore.Info{}, false
	}
	key := s.keys[i]
	info := s.objects[key].info(key)
	info.ContentType, info.ETag = "", ""
	return info, true
}

// bodyReader is a Put's view of its body: it looks at the context before each Read, so a body that
// never ends cannot hold the Put past its deadline. A Read that blocks is the body's own problem.
type bodyReader struct {
	ctx context.Context
	key string
	r   io.Reader
}

func (b *bodyReader) Read(p []byte) (int, error) {
	if err := ctxFault(b.ctx, "Put", "key", b.key); err != nil {
		return 0, err
	}
	return b.r.Read(p)
}

// reader is a Get's reader: it keeps the version the Get found and stays bound to its context.
type reader struct {
	ctx context.Context
	key string
	r   *bytes.Reader
}

func (r *reader) Read(p []byte) (int, error) {
	if err := ctxFault(r.ctx, "Read", "key", r.key); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func (r *reader) Close() error { return nil }

// ctxFault is nil while ctx is live, and otherwise the fault for how it ended, wrapping the
// context's own error. The pair k=v names what the call was about (key or prefix).
func ctxFault(ctx context.Context, op, k, v string) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, objectstore.ErrTimeout, "op", op, k, v)
	default:
		return fault.Wrap(err, objectstore.ErrCanceled, "op", op, k, v)
	}
}

// newETag is 16 random bytes in lowercase hex: cheaper than hashing the object, and the ETag is
// opaque (it promises no content hash).
func newETag() string {
	var b [16]byte
	// crypto/rand.Read never fails since Go 1.24: it crashes the program instead.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
