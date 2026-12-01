package encryption

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash"
	"io"

	"go.g3deon.com/pkgs/fault"
)

// Index makes blind indexes: an HMAC-SHA256 of a value under one key, equal for equal values and
// useless without the key, so a repository can store it next to a sealed column and find a row by
// equality. It is immutable after NewIndex, so it is safe for concurrent use.
//
// Make one with NewIndex; the zero value is not usable.
//
// The key lives only inside a closure. fmt cannot call Format on a value it reaches through an
// unexported field, so it walks the struct itself; a pointer is not enough, since for a verb it
// cannot apply to a pointer (%s, %q) fmt reprints what it points to. A func it prints as an address
// for every verb.
type Index struct {
	newMAC func() hash.Hash
}

// NewIndex takes one key in standard base64. Unlike a Keyring entry it has no ID: an index cannot
// be rotated in place, since every stored index would have to be recomputed. A bad key is an
// ErrInvalidKey with a fixed reason, never its text.
func NewIndex(key string) (*Index, error) {
	raw, reason := parseKey(key)
	if reason != "" {
		return nil, fault.New(ErrInvalidKey, "reason", reason)
	}
	return &Index{newMAC: func() hash.Hash { return hmac.New(sha256.New, raw) }}, nil
}

// Of returns the unpadded base64url index of value for a purpose (for example "users.phone"). The
// purpose is part of the input, so the same value in two columns gets two indexes and one column's
// indexes say nothing about another's. It is length-prefixed so ("ab", "c") and ("b", "ca") differ.
//
// The result is fixed for a key and the layout, so it is stored, and changing either means
// recomputing every stored index.
func (x *Index) Of(value, purpose string) string {
	m := x.newMAC()
	m.Write(binary.BigEndian.AppendUint32(nil, uint32(len(purpose))))
	m.Write([]byte(purpose))
	m.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Matches reports whether index is the one Of gives for value and purpose, comparing in constant
// time so a caller checking an index it received does not leak how much of it was right.
func (x *Index) Matches(index, value, purpose string) bool {
	return subtle.ConstantTimeCompare([]byte(x.Of(value, purpose)), []byte(index)) == 1
}

// Format prints the same text for every verb, so an Index never shows its key through %v, %+v,
// %#v, %x or a logger. It has a value receiver so both the value and the pointer are covered.
func (x Index) Format(f fmt.State, verb rune) {
	io.WriteString(f, "encryption.Index{}")
}
