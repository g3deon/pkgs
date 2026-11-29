package encryption_test

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/encryption"
)

type key struct {
	raw  []byte
	text string
}

// testKey is deterministic so a failing vector can be reproduced by hand.
func testKey(seed byte) key {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	return key{raw: raw, text: base64.StdEncoding.EncodeToString(raw)}
}

var (
	A = testKey(0x00)
	B = testKey(0x40)
)

func ringOf(t *testing.T, s string) *encryption.Keyring {
	t.Helper()
	ring, err := encryption.NewKeyring(s)
	if err != nil {
		t.Fatalf("NewKeyring: %v", err)
	}
	return ring
}

// keyWithLineFeed is a valid key with a line break inside, which a lenient decoder skips.
var keyWithLineFeed = A.text[:10] + "\n" + A.text[10:]

// keyWithSiblingTail changes the last data character of A.text (its two unused bits) to another that
// a non-strict decoder reads as the same bytes, so two texts would name one key.
var keyWithSiblingTail = func() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	i := len(A.text) - 2 // before the "=" padding
	sibling := alphabet[strings.IndexByte(alphabet, A.text[i])^1]
	return A.text[:i] + string(sibling) + A.text[i+1:]
}()

func TestKeyText_SiblingTail_SameBytesWhenLoose(t *testing.T) {
	loose, err := base64.StdEncoding.DecodeString(keyWithSiblingTail)
	if err != nil || !bytes.Equal(loose, A.raw) || keyWithSiblingTail == A.text {
		t.Fatalf("test setup: the sibling must differ in text and decode to A's bytes (err %v)", err)
	}
}
