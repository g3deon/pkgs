package encryption

import (
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"io"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Keyring seals with its active key and opens with any of its keys. It is immutable after
// NewKeyring, so it is safe for concurrent use.
//
// It keeps no raw key bytes: they live only inside the AEAD values (behind pointers), so fmt cannot
// print them even when it walks a struct that holds a Keyring in an unexported field.
type Keyring struct {
	active string
	ids    []string // in entry order, for Format
	aeads  map[string]cipher.AEAD
}

// NewKeyring parses "<id>:<base64 key>[,<id>:<base64 key>...]"; the first entry is the active key.
// Spaces around an entry are ignored. A bad entry is an ErrInvalidKey with its 1-based position and
// a fixed reason, never its text.
func NewKeyring(keys string) (*Keyring, error) {
	entries := strings.Split(keys, ",")
	ring := &Keyring{
		ids:   make([]string, 0, len(entries)),
		aeads: make(map[string]cipher.AEAD, len(entries)),
	}
	for i, entry := range entries {
		n := i + 1
		id, aead, reason := parseEntry(strings.TrimSpace(entry))
		if reason == "" {
			if _, seen := ring.aeads[id]; seen {
				reason = "repeated key ID"
			}
		}
		if reason != "" {
			return nil, fault.New(ErrInvalidKey, "entry", n, "reason", reason)
		}
		ring.ids = append(ring.ids, id)
		ring.aeads[id] = aead
	}
	ring.active = ring.ids[0]
	return ring, nil
}

// parseEntry checks an entry in a fixed order so the same input always gets the same reason.
func parseEntry(entry string) (id string, aead cipher.AEAD, reason string) {
	if entry == "" {
		return "", nil, reasonEmpty
	}
	id, text, found := strings.Cut(entry, ":")
	if !found {
		return "", nil, "no key ID"
	}
	if !validKeyID(id) {
		return "", nil, "invalid key ID"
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

// Format prints the same text for every verb, so a Keyring never shows a key through %v, %+v, %#v,
// %x or a logger. It has a value receiver so both the value and the pointer are covered.
func (r Keyring) Format(f fmt.State, verb rune) {
	io.WriteString(f, "encryption.Keyring{active: "+r.active+", keys: ["+strings.Join(r.ids, " ")+"]}")
}
