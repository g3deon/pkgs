package webauthn_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"

	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
)

// The fuzzed bytes are signed with a test key, so the accept path of VerifyAssertion is reachable
// and the invariants on what it accepts can be asserted; signatures are randomized, so the seeds are
// signed at run time (f.Add) and testdata/fuzz holds only the unsigned inputs. A flipped signature
// must never be accepted, whatever the bytes.

func FuzzClientData(f *testing.F) {
	key := authn.Key(2)
	challenge := []byte("0123456789abcdef0123456789abcdef")
	b64 := base64.RawURLEncoding.EncodeToString(challenge)
	ad := authn.AuthData(rpID, authn.UP|authn.UV, 1)
	for _, seed := range []string{
		string(authn.ClientData("webauthn.get", challenge, origin, "")),
		string(authn.ClientData("webauthn.get", challenge, origin, `,"extraData":"x","n":-3`)),
		"\xef\xbb\xbf" + string(authn.ClientData("webauthn.get", challenge, origin, "")),
		`{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":true}`,
		`{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","topOrigin":"https://example.com"}`,
		// Case variants of the two members the oracle below looks for: the unit test pins them,
		// these keep the fuzzer next to them. Unguided runs (no coverage) flip such letters at once.
		`{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","CrossOrigIn":true}`,
		`{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","TopOrigin":"https://example.com"}`,
		`{"type":"webauthn.get","type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `"}`,
		`{}`, ``, `[`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, cd []byte) {
		a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
		o := webauthn.Options{Challenge: challenge, RPID: rpID, Origins: []string{origin}, RequireUV: true}
		_, err := webauthn.VerifyAssertion(a, &key.PublicKey, o)

		bogus := a
		bogus.Signature = append([]byte{}, a.Signature...)
		bogus.Signature[len(bogus.Signature)-1] ^= 1
		if _, err := webauthn.VerifyAssertion(bogus, &key.PublicKey, o); err == nil {
			t.Fatalf("accepted a corrupted signature over client data %q", cd)
		}
		if err != nil {
			return
		}
		// Accepted: an independent reading by encoding/json agrees on what the client data says.
		body := bytes.TrimPrefix(cd, []byte{0xEF, 0xBB, 0xBF})
		var c struct {
			Type        string `json:"type"`
			Challenge   string `json:"challenge"`
			Origin      string `json:"origin"`
			CrossOrigin *bool  `json:"crossOrigin"`
			TopOrigin   *any   `json:"topOrigin"`
		}
		if err := json.Unmarshal(body, &c); err != nil {
			t.Fatalf("accepted client data %q that encoding/json cannot read: %v", cd, err)
		}
		if c.Type != "webauthn.get" || c.Challenge != b64 || c.Origin != origin {
			t.Fatalf("accepted client data %q that says %+v", cd, c)
		}
		if c.CrossOrigin != nil && *c.CrossOrigin {
			t.Fatalf("accepted crossOrigin true in %q", cd)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(body, &raw); err != nil {
			t.Fatalf("accepted client data %q is not an object: %v", cd, err)
		}
		if _, ok := raw["topOrigin"]; ok {
			t.Fatalf("accepted a topOrigin in %q", cd)
		}
	})
}

func FuzzAuthenticatorData(f *testing.F) {
	key := authn.Key(3)
	challenge := []byte("0123456789abcdef0123456789abcdef")
	cd := authn.ClientData("webauthn.get", challenge, origin, "")
	for _, seed := range [][]byte{
		authn.AuthData(rpID, authn.UP|authn.UV, 1),
		authn.AuthData(rpID, authn.UP|authn.UV|authn.BE|authn.BS, 0),
		authn.AuthData(rpID, authn.UP|authn.UV|authn.ED, 9, 0xa0),
		authn.AuthData(rpID, authn.UP|authn.UV|authn.AT, 9, make([]byte, 20)...),
		authn.AuthData(rpID, authn.UP, 1),
		authn.AuthData(rpID, authn.UP|authn.UV|authn.BS, 1),
		authn.AuthData("example.com", authn.UP|authn.UV, 1),
		authn.AuthData(rpID, authn.UP|authn.UV, 1)[:36],
		{},
	} {
		f.Add(seed)
	}
	rpHash := sha256.Sum256([]byte(rpID))
	f.Fuzz(func(t *testing.T, ad []byte) {
		a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
		o := webauthn.Options{Challenge: challenge, RPID: rpID, Origins: []string{origin}, RequireUV: true}
		res, err := webauthn.VerifyAssertion(a, &key.PublicKey, o)

		bogus := a
		bogus.Signature = append([]byte{}, a.Signature...)
		bogus.Signature[len(bogus.Signature)-1] ^= 1
		if _, err := webauthn.VerifyAssertion(bogus, &key.PublicKey, o); err == nil {
			t.Fatalf("accepted a corrupted signature over authenticator data %x", ad)
		}
		if err != nil {
			return
		}
		// Accepted: the bytes satisfy §6.1 and §7.2 as an independent reading says.
		if len(ad) < 37 || !bytes.Equal(ad[:32], rpHash[:]) {
			t.Fatalf("accepted authenticator data %x with a short length or another rpIdHash", ad)
		}
		flags := ad[32]
		if flags&0x01 == 0 || flags&0x04 == 0 || flags&0x40 != 0 || (flags&0x10 != 0 && flags&0x08 == 0) {
			t.Fatalf("accepted authenticator data %x with flags %08b", ad, flags)
		}
		if (flags&0x80 != 0) != (len(ad) > 37) {
			t.Fatalf("accepted authenticator data %x whose length disagrees with ED", ad)
		}
		if got := uint32(ad[33])<<24 | uint32(ad[34])<<16 | uint32(ad[35])<<8 | uint32(ad[36]); res.SignCount != got {
			t.Fatalf("SignCount = %d, want %d for %x", res.SignCount, got, ad)
		}
		if res.Flags.UP != (flags&1 != 0) || res.Flags.UV != (flags&4 != 0) || res.Flags.BE != (flags&8 != 0) ||
			res.Flags.BS != (flags&16 != 0) || res.Flags.ED != (flags&128 != 0) {
			t.Fatalf("Flags = %+v do not match %08b", res.Flags, flags)
		}
	})
}
