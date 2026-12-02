package objectstore

import (
	"context"
	"io"
	"iter"
	"time"
)

// DefaultContentType is stored when a Put names none.
const DefaultContentType = "application/octet-stream"

// The limits of a key and a content type, in bytes.
const (
	MaxKeyBytes         = 1024 // S3's limit
	MaxSegmentBytes     = 255  // MinIO's limit, and most file systems'
	MaxContentTypeBytes = 255
)

// Store is bytes under a key. Every implementation is safe for concurrent use.
//
// Order of checks, the same in every implementation: a call validates its arguments first, the key
// (ValidateKey) or prefix (ValidatePrefix) and then the content type (ValidateContentType), and only
// then checks the context. So an invalid key with a canceled context is ErrInvalidKey, and a valid one
// is ErrCanceled. A context that ends during a call returns ErrCanceled (wrapping context.Canceled) or
// ErrTimeout (wrapping context.DeadlineExceeded), whatever the implementation's library said.
// Pairs: ErrInvalidKey carries "argument" and "reason", and ErrInvalidContentType "reason", never the
// value; ErrNotFound, ErrKeyConflict and ErrBodyRead carry the pair "key"; ErrCanceled, ErrTimeout and
// the store's own failures carry "op" (Put, Get, Stat, Delete, List or Read) and "key" or "prefix".
type Store interface {
	// Put stores body under key, reading it to the end, and replaces what the key held. Readers see
	// the old object or the new one, never part of either, and on failure the key holds what it held.
	// An empty ContentType in opts stores DefaultContentType. The body may be of unknown length and is
	// never held whole in memory (except by the memory store). The context is checked before each
	// Read of body, and once it has ended the result is ErrCanceled or ErrTimeout even if body itself
	// failed too (a body bound to the context fails when it ends). Otherwise, when body itself fails,
	// Put returns ErrBodyRead wrapping the reader's error, so errors.As finds an
	// *http.MaxBytesError, and nothing is stored. The order is the context, then the body's error,
	// then the store's.
	//
	// The Info returned has Key, Size (the bytes read), ContentType and ETag; Modified is zero.
	Put(ctx context.Context, key string, body io.Reader, opts PutOptions) (Info, error)

	// Get returns the object's bytes and its Info (every field set). ErrNotFound comes from Get
	// itself, never from the first Read; on error the reader is nil and the Info is the zero Info. The
	// caller closes the reader; a second Close returns nil. A Read returns io.EOF unchanged at the end; any other failure is a
	// fault of module 914 with the pair "op" Read, and a Read after the context ends returns
	// ErrCanceled or ErrTimeout.
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)

	// Stat is Get without the bytes: the same Info, with every field set. A missing key is
	// ErrNotFound.
	Stat(ctx context.Context, key string) (Info, error)

	// Delete removes the object. Deleting a key that holds nothing is not an error, so it is
	// idempotent.
	Delete(ctx context.Context, key string) error

	// List yields every object whose key starts with prefix ("" is every object), in byte order of the
	// keys, at any depth; the prefix matches by bytes, so "a/b" matches "a/bc". Each Info has Key, Size
	// and Modified; ContentType and ETag are empty. An invalid prefix or a context already done yields
	// one error, and after any error List yields nothing more. Breaking out of the loop stops the
	// listing and frees what it held. The store may change while listing: a key deleted or added
	// during the loop may or may not be yielded, and every key that stays is yielded once. A driver
	// skips objects whose keys its rules refuse (a "folder" object "dir/" that another writer put in a
	// bucket, a file no key escapes to), so every key List yields is one Get, Stat and Delete accept.
	List(ctx context.Context, prefix string) iter.Seq2[Info, error]
}

// PutOptions are the optional parts of a Put.
type PutOptions struct {
	// ContentType is stored and returned as given. "" stores DefaultContentType. Anything else must
	// pass ValidateContentType.
	ContentType string
}

// Info describes an object. Which fields a call fills:
//
//	Call       Key  Size        ContentType  ETag  Modified
//	Put        yes  bytes read  yes          yes   zero
//	Get, Stat  yes  yes         yes          yes   yes
//	List       yes  yes         ""           ""    yes
type Info struct {
	Key         string
	Size        int64     // bytes
	ContentType string    // as given to Put, or DefaultContentType
	ETag        string    // opaque and without quotes; changes when the content changes
	Modified    time.Time // UTC; when the store finished the Put, to the second at least
}
