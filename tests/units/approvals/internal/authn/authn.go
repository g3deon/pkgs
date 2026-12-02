// Package authn is a test double for a passkey: it builds authenticator data and client data and
// signs them as an authenticator would. It lives in the tests, never in the package under test,
// because approvals never signs.
package authn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"math/big"
	"strconv"

	"go.g3deon.com/pkgs/approvals/webauthn"
)

// The flag bits of the authenticator data (WebAuthn Level 3, section 6.1).
const (
	UP byte = 1 << 0
	UV byte = 1 << 2
	BE byte = 1 << 3
	BS byte = 1 << 4
	AT byte = 1 << 6
	ED byte = 1 << 7
)

// Test keys, never use elsewhere: constant scalars so every run, vector and fuzz seed is stable.
// None protects anything; they exist only in these tests.
const (
	testKey0 = "1111111111111111111111111111111111111111111111111111111111111111"
	testKey1 = "2222222222222222222222222222222222222222222222222222222222222222"
	testKey2 = "3333333333333333333333333333333333333333333333333333333333333333"
	testKey3 = "4444444444444444444444444444444444444444444444444444444444444444"
	testKey4 = "5555555555555555555555555555555555555555555555555555555555555555"
	testKey5 = "6666666666666666666666666666666666666666666666666666666666666666"
	testKey6 = "7777777777777777777777777777777777777777777777777777777777777777"
	testKey7 = "8888888888888888888888888888888888888888888888888888888888888888"
	testKey8 = "9999999999999999999999999999999999999999999999999999999999999999"
	testKey9 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

var testKeys = [...]string{testKey0, testKey1, testKey2, testKey3, testKey4, testKey5, testKey6, testKey7, testKey8, testKey9}

// Key returns test key i (0 to 9), the same key every time.
func Key(i int) *ecdsa.PrivateKey {
	raw, err := hex.DecodeString(testKeys[i])
	if err != nil {
		panic(err)
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		panic(err)
	}
	return key
}

// PublicKey is the 65-byte uncompressed point of key, as a manifest lists it.
func PublicKey(key *ecdsa.PrivateKey) []byte {
	b, err := key.PublicKey.Bytes()
	if err != nil {
		panic(err)
	}
	return b
}

// AuthData builds authenticator data: the SHA-256 of rpID, the flags byte, the big-endian counter
// and any bytes after them (extensions when ED is set).
func AuthData(rpID string, flags byte, counter uint32, extra ...byte) []byte {
	h := sha256.Sum256([]byte(rpID))
	out := make([]byte, 0, 37+len(extra))
	out = append(out, h[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, counter)
	return append(out, extra...)
}

// ClientData builds a client data JSON as a browser serializes it (WebAuthn Level 3, section
// 5.8.1.1): type, challenge, origin, crossOrigin, then rest, which is raw JSON members each
// starting with a comma, or "".
func ClientData(typ string, challenge []byte, origin string, rest string) []byte {
	return []byte(`{"type":` + strconv.Quote(typ) +
		`,"challenge":"` + base64.RawURLEncoding.EncodeToString(challenge) +
		`","origin":` + strconv.Quote(origin) +
		`,"crossOrigin":false` + rest + `}`)
}

// Sign signs authData || SHA-256(clientData) as an ES256 authenticator does and returns the ASN.1
// DER signature. Signatures are randomized, so two calls differ.
func Sign(key *ecdsa.PrivateKey, authData, clientData []byte) []byte {
	ch := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte{}, authData...), ch[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		panic(err)
	}
	return sig
}

// Standard builds the assertion a passkey registered for rpID gives at origin for a challenge:
// authenticator data with the flags and counter given, ordinary client data, a valid signature.
func Standard(key *ecdsa.PrivateKey, rpID, origin string, challenge []byte, flags byte, counter uint32) webauthn.Assertion {
	ad := AuthData(rpID, flags, counter)
	cd := ClientData("webauthn.get", challenge, origin, "")
	return webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: Sign(key, ad, cd)}
}

// Twin returns the signature (r, n-s) of sig: another valid encoding of the same signature, which
// ECDSA's malleability allows.
func Twin(sig []byte) []byte {
	var rs struct{ R, S *big.Int }
	if rest, err := asn1.Unmarshal(sig, &rs); err != nil || len(rest) != 0 {
		panic("authn: not a DER signature")
	}
	rs.S = new(big.Int).Sub(elliptic.P256().Params().N, rs.S)
	out, err := asn1.Marshal(rs)
	if err != nil {
		panic(err)
	}
	return out
}
