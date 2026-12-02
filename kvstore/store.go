package kvstore

import (
	"context"
	"time"
)

const (
	// MaxKeyBytes is the longest key; a key is 1 to MaxKeyBytes bytes, any bytes.
	MaxKeyBytes = 1024
	// MaxValueBytes is the longest value; a value is 0 to MaxValueBytes bytes. The limit keeps the
	// store for short values and keeps memory and a server alike.
	MaxValueBytes = 1 << 20
)

// Store holds short-lived values shared between a program's replicas. Every value expires: no
// method stores without a TTL, so the store never fills with values nobody removes.
//
// The rules are the same for every implementation and are listed in the package documentation.
type Store interface {
	// Get returns a copy of the value and true, or nil and false when the key holds nothing
	// (never set, deleted or expired).
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Set stores value under key for ttl, replacing any value and its expiry.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// SetIfAbsent stores value for ttl only when the key holds nothing, and says whether it did.
	// An existing value keeps its value and its expiry.
	SetIfAbsent(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	// Increment adds 1 to the counter under key and returns the new count. A key holding nothing
	// becomes 1 and expires after ttl. A key that already has an expiry keeps it, so a window
	// is fixed from its first increment.
	Increment(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Delete removes the key's value. A key holding nothing is not an error.
	Delete(ctx context.Context, key string) error
}
