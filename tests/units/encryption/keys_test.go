package encryption_test

import (
	"encoding/base64"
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
