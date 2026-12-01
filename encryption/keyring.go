package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"fmt"
	"io"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Keyring seals with its active key and opens with any of its keys. It is immutable after
// NewKeyring, so it is safe for concurrent use.
//
// Make one with NewKeyring; the zero value is not usable.
//
// Its keys live only inside a closure, so fmt cannot print them even when it walks a struct that
// holds a Keyring in an unexported field: a pointer is not enough, since for a verb it cannot apply
// to a pointer (%s, %q) fmt reprints what it points to, while a func it prints as an address for
// every verb.
type Keyring struct {
	active string
	ids    []string // in entry order, for Format
	aead   func(id string) (cipher.AEAD, bool)
}

// NewKeyring parses "<id>:<base64 key>[,<id>:<base64 key>...]"; the first entry is the active key.
// Spaces around an entry are ignored. A bad entry is an ErrInvalidKey with its 1-based position and
// a fixed reason, never its text.
func NewKeyring(keys string) (*Keyring, error) {
	entries := strings.Split(keys, ",")
	ids := make([]string, 0, len(entries))
	aeads := make(map[string]cipher.AEAD, len(entries))
	for i, entry := range entries {
		n := i + 1
		id, aead, reason := parseEntry(strings.TrimSpace(entry))
		if reason == "" {
			if _, seen := aeads[id]; seen {
				reason = reasonRepeatedID
			}
		}
		if reason != "" {
			return nil, fault.New(ErrInvalidKey, "entry", n, "reason", reason)
		}
		ids = append(ids, id)
		aeads[id] = aead
	}
	lookup := func(id string) (cipher.AEAD, bool) {
		aead, known := aeads[id]
		return aead, known
	}
	return &Keyring{active: ids[0], ids: ids, aead: lookup}, nil
}

// parseEntry checks an entry in a fixed order so the same input always gets the same reason.
func parseEntry(entry string) (id string, aead cipher.AEAD, reason string) {
	if entry == "" {
		return "", nil, reasonEmpty
	}
	id, text, found := strings.Cut(entry, ":")
	if !found {
		return "", nil, reasonNoID
	}
	if !validKeyID(id) {
		return "", nil, reasonBadID
	}
	raw, reason := parseKey(text)
	if reason != "" {
		return "", nil, reason
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return "", nil, reasonNotKey
	}
	aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return "", nil, reasonNotKey
	}
	return id, aead, ""
}

// A sealed value is "enc:v1:<key ID>:<base64url, unpadded, of nonce || ciphertext || tag>". The
// header is also the AEAD's associated data, together with the purpose, so a value cannot be moved to
// another key ID, version or column and still open.
const (
	sealedPrefix  = "enc:"
	headerV1      = sealedPrefix + "v1:"
	minPayloadLen = 12 + 16 // GCM nonce and tag around an empty text
)

// Reasons of an ErrMalformed from Open: fixed texts, never a piece of the input.
const (
	reasonNotSealed      = "not sealed"
	reasonUnknownVersion = "unknown version"
	reasonTooShort       = "too short"
)

// Seal encrypts plaintext with the active key. The purpose (for example "users.national_id") is
// authenticated but not stored: Open must be given the same one. Each call uses a fresh random
// nonce, so sealing the same value twice gives different texts; to look a row up by a value, use an
// Index instead.
func (r *Keyring) Seal(plaintext, purpose string) string {
	header := headerV1 + r.active + ":"
	aead, _ := r.aead(r.active)
	sealed := aead.Seal(nil, nil, []byte(plaintext), []byte(header+purpose))
	return header + base64.RawURLEncoding.EncodeToString(sealed)
}

// Open returns the plaintext of a value made by Seal with the same purpose, using the key its
// header names. The checks run in a fixed order so the same input always gets the same fault: an
// ErrMalformed for a text that is not a v1 seal, an ErrUnknownKey when the ring lacks the key, an
// ErrOpen when the key, the purpose or the bytes are not the ones sealed. The faults carry the
// purpose and key ID, never the sealed text.
func (r *Keyring) Open(sealed, purpose string) (string, error) {
	if !IsSealed(sealed) {
		return "", malformed(purpose, reasonNotSealed)
	}
	rest, isV1 := strings.CutPrefix(sealed, headerV1)
	if !isV1 {
		return "", malformed(purpose, reasonUnknownVersion)
	}
	keyID, payload, found := strings.Cut(rest, ":")
	if !found || !validKeyID(keyID) {
		return "", malformed(purpose, reasonBadID)
	}
	// The decoder skips \r and \n and, unless strict, ignores the unused trailing bits, so several
	// texts would open to the same value. Only the text Seal wrote is accepted.
	raw, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	if err != nil || strings.ContainsAny(payload, "\r\n") {
		return "", malformed(purpose, reasonNotBase64)
	}
	if len(raw) < minPayloadLen {
		return "", malformed(purpose, reasonTooShort)
	}
	aead, known := r.aead(keyID)
	if !known {
		return "", fault.New(ErrUnknownKey, "keyID", keyID, "purpose", purpose)
	}
	header := sealed[:len(headerV1)+len(keyID)+1]
	plaintext, err := aead.Open(nil, nil, raw, []byte(header+purpose))
	if err != nil {
		return "", fault.New(ErrOpen, "keyID", keyID, "purpose", purpose)
	}
	return string(plaintext), nil
}

// IsSealed reports whether s looks like a value made by Seal, by its "enc:" prefix alone, so a
// repository can tell sealed rows from plain ones during a migration. It does not validate the rest.
func IsSealed(s string) bool {
	return strings.HasPrefix(s, sealedPrefix)
}

func malformed(purpose, reason string) error {
	return fault.New(ErrMalformed, "purpose", purpose, "reason", reason)
}

// Format prints the same text for every verb, so a Keyring never shows a key through %v, %+v, %#v,
// %x or a logger. It has a value receiver so both the value and the pointer are covered.
func (r Keyring) Format(f fmt.State, verb rune) {
	io.WriteString(f, "encryption.Keyring{active: "+r.active+", keys: ["+strings.Join(r.ids, " ")+"]}")
}
