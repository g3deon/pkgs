package encryption

import (
	"encoding/base64"
	"strings"
)

const keySize = 32

// Reasons are fixed texts: a fault must never echo the input, since a key may have been pasted in
// the wrong place.
const (
	reasonEmpty      = "empty"
	reasonNoID       = "no key ID"
	reasonBadID      = "invalid key ID"
	reasonRepeatedID = "repeated key ID"
	reasonNotBase64  = "not base64"
	reasonNotKey     = "not 32 bytes"
)

// parseKey decodes a standard padded base64 key (what `openssl rand -base64 32` prints). It returns
// the 32 bytes, or a fixed reason when the text is not a key.
func parseKey(text string) ([]byte, string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, reasonEmpty
	}
	// Like the sealed text, a key has one canonical text: the decoder skips \r and \n and, unless
	// strict, ignores the unused trailing bits.
	raw, err := base64.StdEncoding.Strict().DecodeString(text)
	if err != nil || strings.ContainsAny(text, "\r\n") {
		return nil, reasonNotBase64
	}
	if len(raw) != keySize {
		return nil, reasonNotKey
	}
	return raw, ""
}

// validKeyID reports whether id is 1 to 16 lowercase letters or digits. The alphabet keeps it free
// of ":" so the sealed text's header is unambiguous.
func validKeyID(id string) bool {
	if id == "" || len(id) > 16 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}
