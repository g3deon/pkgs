package authn_test

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
)

// The test double must itself be right, or every test that trusts it proves nothing.
func TestAuthData(t *testing.T) {
	t.Parallel()
	ad := authn.AuthData("example.org", authn.UP|authn.UV, 0x01020304, 0xa0)
	rp := sha256.Sum256([]byte("example.org"))
	if len(ad) != 38 || !bytes.Equal(ad[:32], rp[:]) || ad[32] != 0x05 || !bytes.Equal(ad[33:37], []byte{1, 2, 3, 4}) || ad[37] != 0xa0 {
		t.Errorf("AuthData = %x", ad)
	}
}

func TestKeysAreDistinctAndStable(t *testing.T) {
	t.Parallel()
	seen := map[string]int{}
	for i := 0; i < 10; i++ {
		pub := string(authn.PublicKey(authn.Key(i)))
		if j, dup := seen[pub]; dup {
			t.Errorf("keys %d and %d are the same", i, j)
		}
		seen[pub] = i
		if string(authn.PublicKey(authn.Key(i))) != pub {
			t.Errorf("key %d changes between calls", i)
		}
	}
}

func TestClientDataIsBrowserSerialization(t *testing.T) {
	t.Parallel()
	got := string(authn.ClientData("webauthn.get", []byte{1, 2, 3}, "https://example.org", `,"x":1`))
	want := `{"type":"webauthn.get","challenge":"AQID","origin":"https://example.org","crossOrigin":false,"x":1}`
	if got != want {
		t.Errorf("ClientData = %s, want %s", got, want)
	}
}

func TestTwinIsAnotherEncodingOfTheSameSignature(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	a := authn.Standard(key, "example.org", "https://example.org", []byte("0123456789abcdef"), authn.UP|authn.UV, 1)
	twin := authn.Twin(a.Signature)
	if bytes.Equal(twin, a.Signature) {
		t.Error("Twin returned the same signature")
	}
	if !bytes.Equal(authn.Twin(twin), a.Signature) {
		t.Error("the Twin of the Twin is not the signature")
	}
}
