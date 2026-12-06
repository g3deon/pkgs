package webauthn_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
)

const (
	rpID   = "example.org"
	origin = "https://example.org"
)

func mustHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex: %v", err)
	}
	return b
}

// vectorKey is the public key of a section 16 registration, built from x and y by hand.
func vectorKey(t testing.TB, x, y string) *ecdsa.PublicKey {
	t.Helper()
	point := append([]byte{0x04}, mustHex(t, x+y)...)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	if err != nil {
		t.Fatalf("vector key: %v", err)
	}
	return pub
}

func wantCheck(t *testing.T, err error, check string) {
	t.Helper()
	if !fault.Is(err, webauthn.ErrAssertion) {
		t.Fatalf("error = %v, want ErrAssertion check=%s", err, check)
	}
	if want := " check=" + check; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

func opts(challenge []byte) webauthn.Options {
	return webauthn.Options{Challenge: challenge, RPID: rpID, Origins: []string{origin}, RequireUV: true}
}

var testChallenge = []byte("0123456789abcdef0123456789abcdef")

// WebAuthn Level 3 section 16.2: ES256, no attestation. Its authentication verifies with the
// registration's key; flags 0x19 are UP, BE and BS, without UV.
func TestVerifyAssertion_Vector162(t *testing.T) {
	t.Parallel()
	pub := vectorKey(t, v162X, v162Y)
	a := webauthn.Assertion{
		AuthenticatorData: mustHex(t, v162AuthData),
		ClientDataJSON:    mustHex(t, v162ClientData),
		Signature:         mustHex(t, v162Signature),
	}
	o := webauthn.Options{Challenge: mustHex(t, v162Challenge), RPID: rpID, Origins: []string{origin}}
	res, err := webauthn.VerifyAssertion(a, pub, o)
	if err != nil {
		t.Fatalf("VerifyAssertion error = %v", err)
	}
	want := webauthn.Result{Flags: webauthn.Flags{UP: true, BE: true, BS: true}, SignCount: 0}
	if res != want {
		t.Errorf("Result = %+v, want %+v", res, want)
	}

	t.Run("RequireUV fails with userVerified", func(t *testing.T) {
		t.Parallel()
		o := o
		o.RequireUV = true
		_, err := webauthn.VerifyAssertion(a, pub, o)
		wantCheck(t, err, "userVerified")
	})
	t.Run("another RP ID", func(t *testing.T) {
		t.Parallel()
		o := o
		o.RPID = "example.com"
		_, err := webauthn.VerifyAssertion(a, pub, o)
		wantCheck(t, err, "rpIdHash")
	})
	t.Run("origin not listed", func(t *testing.T) {
		t.Parallel()
		o := o
		o.Origins = []string{"https://example.com"}
		_, err := webauthn.VerifyAssertion(a, pub, o)
		wantCheck(t, err, "origin")
	})
	t.Run("another challenge", func(t *testing.T) {
		t.Parallel()
		o := o
		o.Challenge = mustHex(t, v164Challenge)
		_, err := webauthn.VerifyAssertion(a, pub, o)
		wantCheck(t, err, "challenge")
	})
	t.Run("another key", func(t *testing.T) {
		t.Parallel()
		other := vectorKey(t, v164X, v164Y)
		_, err := webauthn.VerifyAssertion(a, other, o)
		if !fault.Is(err, webauthn.ErrSignature) {
			t.Errorf("error = %v, want ErrSignature", err)
		}
	})
	t.Run("a changed byte of the authenticator data", func(t *testing.T) {
		t.Parallel()
		b := a
		b.AuthenticatorData = append([]byte{}, a.AuthenticatorData...)
		b.AuthenticatorData[36] ^= 1 // the counter: not checked by anything but the signature
		_, err := webauthn.VerifyAssertion(b, pub, o)
		if !fault.Is(err, webauthn.ErrSignature) {
			t.Errorf("error = %v, want ErrSignature", err)
		}
	})
}

// Section 16.4: "crossOrigin": true. Everything else is right, so the refusal is the iframe rule.
func TestVerifyAssertion_Vector164_CrossOrigin(t *testing.T) {
	t.Parallel()
	pub := vectorKey(t, v164X, v164Y)
	a := webauthn.Assertion{
		AuthenticatorData: mustHex(t, v164AuthData),
		ClientDataJSON:    mustHex(t, v164ClientData),
		Signature:         mustHex(t, v164Signature),
	}
	o := webauthn.Options{Challenge: mustHex(t, v164Challenge), RPID: rpID, Origins: []string{origin}, RequireUV: true}
	_, err := webauthn.VerifyAssertion(a, pub, o)
	wantCheck(t, err, "crossOrigin")
}

// Section 16.5: "topOrigin" with crossOrigin true; topOrigin is reported first.
func TestVerifyAssertion_Vector165_TopOrigin(t *testing.T) {
	t.Parallel()
	pub := vectorKey(t, v165X, v165Y)
	a := webauthn.Assertion{
		AuthenticatorData: mustHex(t, v165AuthData),
		ClientDataJSON:    mustHex(t, v165ClientData),
		Signature:         mustHex(t, v165Signature),
	}
	o := webauthn.Options{Challenge: mustHex(t, v165Challenge), RPID: rpID, Origins: []string{origin}, RequireUV: true}
	_, err := webauthn.VerifyAssertion(a, pub, o)
	wantCheck(t, err, "topOrigin")
}

func TestVerifyAssertion_Valid(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	tests := []struct {
		name      string
		giveFlags byte
		giveCount uint32
		want      webauthn.Result
	}{
		{"UP and UV", authn.UP | authn.UV, 7, webauthn.Result{Flags: webauthn.Flags{UP: true, UV: true}, SignCount: 7}},
		{"synced passkey: BE and BS", authn.UP | authn.UV | authn.BE | authn.BS, 0, webauthn.Result{Flags: webauthn.Flags{UP: true, UV: true, BE: true, BS: true}}},
		{"BE alone", authn.UP | authn.UV | authn.BE, 1, webauthn.Result{Flags: webauthn.Flags{UP: true, UV: true, BE: true}, SignCount: 1}},
		{"counter is big-endian", authn.UP | authn.UV, 0x01020304, webauthn.Result{Flags: webauthn.Flags{UP: true, UV: true}, SignCount: 0x01020304}},
		{"counter maximum", authn.UP | authn.UV, 0xFFFFFFFF, webauthn.Result{Flags: webauthn.Flags{UP: true, UV: true}, SignCount: 0xFFFFFFFF}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := authn.Standard(key, rpID, origin, testChallenge, tt.giveFlags, tt.giveCount)
			got, err := webauthn.VerifyAssertion(a, &key.PublicKey, opts(testChallenge))
			if err != nil {
				t.Fatalf("VerifyAssertion error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Result = %+v, want %+v", got, tt.want)
			}
		})
	}
	t.Run("UV off is accepted when not required, and reported", func(t *testing.T) {
		t.Parallel()
		a := authn.Standard(key, rpID, origin, testChallenge, authn.UP, 0)
		o := opts(testChallenge)
		o.RequireUV = false
		got, err := webauthn.VerifyAssertion(a, &key.PublicKey, o)
		if err != nil || got.Flags.UV {
			t.Errorf("VerifyAssertion = %+v, %v, want accepted with UV false", got, err)
		}
	})
	t.Run("any of several origins", func(t *testing.T) {
		t.Parallel()
		a := authn.Standard(key, rpID, "https://login.example.org", testChallenge, authn.UP|authn.UV, 0)
		o := opts(testChallenge)
		o.Origins = []string{origin, "https://login.example.org"}
		if _, err := webauthn.VerifyAssertion(a, &key.PublicKey, o); err != nil {
			t.Errorf("VerifyAssertion error = %v", err)
		}
	})
	t.Run("extensions with ED set", func(t *testing.T) {
		t.Parallel()
		ad := authn.AuthData(rpID, authn.UP|authn.UV|authn.ED, 3, 0xa0) // an empty CBOR map
		cd := authn.ClientData("webauthn.get", testChallenge, origin, "")
		a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
		got, err := webauthn.VerifyAssertion(a, &key.PublicKey, opts(testChallenge))
		if err != nil || !got.Flags.ED || got.SignCount != 3 {
			t.Errorf("VerifyAssertion = %+v, %v, want accepted with ED and count 3", got, err)
		}
	})
}

func TestVerifyAssertion_AuthenticatorDataChecks(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	sign := func(ad []byte) webauthn.Assertion {
		cd := authn.ClientData("webauthn.get", testChallenge, origin, "")
		return webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
	}
	good := authn.UP | authn.UV
	tests := []struct {
		name      string
		giveAD    []byte
		wantCheck string
	}{
		{"empty", nil, "authenticatorData"},
		{"36 bytes", authn.AuthData(rpID, good, 0)[:36], "authenticatorData"},
		{"another RP ID", authn.AuthData("example.com", good, 0), "rpIdHash"},
		{"RP ID differing in case", authn.AuthData("EXAMPLE.ORG", good, 0), "rpIdHash"},
		{"UP off", authn.AuthData(rpID, authn.UV, 0), "userPresent"},
		{"no flags", authn.AuthData(rpID, 0, 0), "userPresent"},
		{"UV off", authn.AuthData(rpID, authn.UP, 0), "userVerified"},
		{"AT set", authn.AuthData(rpID, good|authn.AT, 0), "attestedData"},
		{"AT set with attested data bytes", authn.AuthData(rpID, good|authn.AT, 0, make([]byte, 40)...), "attestedData"},
		{"BS without BE", authn.AuthData(rpID, good|authn.BS, 0), "backupState"},
		{"trailing bytes without ED", authn.AuthData(rpID, good, 0, 0xa0), "extensions"},
		{"ED without bytes", authn.AuthData(rpID, good|authn.ED, 0), "extensions"},
		// The first failing check wins: UP before UV before AT before BS before the length rule.
		{"UP off and AT set", authn.AuthData(rpID, authn.AT, 0), "userPresent"},
		{"UV off and AT set", authn.AuthData(rpID, authn.UP|authn.AT, 0), "userVerified"},
		{"AT set and BS without BE", authn.AuthData(rpID, good|authn.AT|authn.BS, 0), "attestedData"},
		{"BS without BE and trailing bytes", authn.AuthData(rpID, good|authn.BS, 0, 1), "backupState"},
		{"rpIdHash before the flags", authn.AuthData("example.com", 0, 0), "rpIdHash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := webauthn.VerifyAssertion(sign(tt.giveAD), &key.PublicKey, opts(testChallenge))
			wantCheck(t, err, tt.wantCheck)
		})
	}
}

func TestVerifyAssertion_ClientDataChecks(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	ad := authn.AuthData(rpID, authn.UP|authn.UV, 0)
	b64 := base64.RawURLEncoding.EncodeToString(testChallenge)
	// bytes whose standard base64 has + and /, so the alphabet matters
	altChallenge := []byte{0xfb, 0xff, 0xfe, 0xfb, 0xef, 0xbe, 0xfb, 0xff}
	tests := []struct {
		name          string
		giveClient    string
		giveChallenge []byte // the expected challenge; testChallenge when nil
		wantCheck     string // "" accepted
	}{
		{"browser serialization", string(authn.ClientData("webauthn.get", testChallenge, origin, "")), nil, ""},
		{"unknown members are accepted", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"other":{"x":[1,"y"]},"extraData":"z"`)), nil, ""},
		{"members in another order", `{"origin":"` + origin + `","challenge":"` + b64 + `","type":"webauthn.get"}`, nil, ""},
		{"whitespace", ` { "type" : "webauthn.get" , "challenge" : "` + b64 + `" , "origin" : "` + origin + `" } `, nil, ""},
		{"crossOrigin false", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":false}`, nil, ""},
		{"BOM is stripped", "\xef\xbb\xbf" + string(authn.ClientData("webauthn.get", testChallenge, origin, "")), nil, ""},

		{"empty", "", nil, "clientData"},
		{"not JSON", "type=webauthn.get", nil, "clientData"},
		{"array", `[]`, nil, "clientData"},
		{"truncated", `{"type":"webauthn.get","challenge":"` + b64, nil, "clientData"},
		{"trailing text", string(authn.ClientData("webauthn.get", testChallenge, origin, "")) + "x", nil, "clientData"},
		{"two BOMs", "\xef\xbb\xbf\xef\xbb\xbf" + string(authn.ClientData("webauthn.get", testChallenge, origin, "")), nil, "clientData"},
		{"invalid UTF-8 in an unknown member", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"x":"`)) + "\xff\"}", nil, "clientData"},
		{"duplicate type", `{"type":"webauthn.get","type":"webauthn.create","challenge":"` + b64 + `","origin":"` + origin + `"}`, nil, "clientData"},
		{"duplicate unknown member", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"x":1,"x":2`)), nil, "clientData"},
		{"names differing by case", `{"type":"webauthn.get","Type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `"}`, nil, "clientData"},
		{"type missing", `{"challenge":"` + b64 + `","origin":"` + origin + `"}`, nil, "clientData"},
		{"challenge missing", `{"type":"webauthn.get","origin":"` + origin + `"}`, nil, "clientData"},
		{"origin missing", `{"type":"webauthn.get","challenge":"` + b64 + `"}`, nil, "clientData"},
		{"type is a number", `{"type":1,"challenge":"` + b64 + `","origin":"` + origin + `"}`, nil, "clientData"},
		{"challenge is an array", `{"type":"webauthn.get","challenge":["` + b64 + `"],"origin":"` + origin + `"}`, nil, "clientData"},
		{"origin is null", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":null}`, nil, "clientData"},
		{"crossOrigin is the string false", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":"false"}`, nil, "clientData"},
		{"crossOrigin is 0", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":0}`, nil, "clientData"},
		{"crossOrigin is null", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":null}`, nil, "clientData"},
		{"a fraction anywhere", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"x":1.5`)), nil, "clientData"},
		{"over 4096 bytes", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"x":"`+strings.Repeat("a", 4096)+`"`)), nil, "clientData"},

		{"type create", string(authn.ClientData("webauthn.create", testChallenge, origin, "")), nil, "type"},
		{"type in capitals", string(authn.ClientData("WEBAUTHN.GET", testChallenge, origin, "")), nil, "type"},
		{"type empty", string(authn.ClientData("", testChallenge, origin, "")), nil, "type"},

		{"another challenge", string(authn.ClientData("webauthn.get", []byte("another-challenge-another-challen"), origin, "")), nil, "challenge"},
		{"challenge with padding", `{"type":"webauthn.get","challenge":"` + base64.URLEncoding.EncodeToString(testChallenge[:31]) + `","origin":"` + origin + `"}`, testChallenge[:31], "challenge"},
		{"challenge in the standard alphabet", `{"type":"webauthn.get","challenge":"` + base64.RawStdEncoding.EncodeToString(altChallenge) + `","origin":"` + origin + `"}`, altChallenge, "challenge"},
		{"challenge empty", `{"type":"webauthn.get","challenge":"","origin":"` + origin + `"}`, nil, "challenge"},
		{"challenge with a trailing newline", `{"type":"webauthn.get","challenge":"` + b64 + `\n","origin":"` + origin + `"}`, nil, "challenge"},

		{"origin with a trailing slash", string(authn.ClientData("webauthn.get", testChallenge, origin+"/", "")), nil, "origin"},
		{"origin in capitals", string(authn.ClientData("webauthn.get", testChallenge, "https://EXAMPLE.ORG", "")), nil, "origin"},
		{"origin with a port", string(authn.ClientData("webauthn.get", testChallenge, origin+":443", "")), nil, "origin"},
		{"origin http", string(authn.ClientData("webauthn.get", testChallenge, "http://example.org", "")), nil, "origin"},
		{"origin a subdomain", string(authn.ClientData("webauthn.get", testChallenge, "https://evil.example.org", "")), nil, "origin"},
		{"origin with a prefix match", string(authn.ClientData("webauthn.get", testChallenge, origin+".evil.test", "")), nil, "origin"},
		{"origin empty", string(authn.ClientData("webauthn.get", testChallenge, "", "")), nil, "origin"},

		{"topOrigin present", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"topOrigin":"https://example.com"`)), nil, "topOrigin"},
		{"topOrigin the same as the origin", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"topOrigin":"`+origin+`"`)), nil, "topOrigin"},
		{"topOrigin null", string(authn.ClientData("webauthn.get", testChallenge, origin, `,"topOrigin":null`)), nil, "topOrigin"},
		{"topOrigin with crossOrigin true", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":true,"topOrigin":"https://example.com"}`, nil, "topOrigin"},
		{"crossOrigin true", `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `","crossOrigin":true}`, nil, "crossOrigin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cd := []byte(tt.giveClient)
			a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
			challenge := tt.giveChallenge
			if challenge == nil {
				challenge = testChallenge
			}
			_, err := webauthn.VerifyAssertion(a, &key.PublicKey, opts(challenge))
			if tt.wantCheck == "" {
				if err != nil {
					t.Fatalf("VerifyAssertion error = %v, want accepted", err)
				}
				return
			}
			wantCheck(t, err, tt.wantCheck)
		})
	}
}

// A member whose name equals one of the five the reader looks up under Unicode simple folding, but
// is not that name byte for byte, is refused: a reader that matches names without case (encoding/json
// into a struct) would read it as the member, while this package would see an unknown one (security
// review S2-2). The two exact names keep their own reasons.
func TestVerifyAssertion_ClientDataRefusesFoldedMemberNames(t *testing.T) {
	t.Parallel()
	key := authn.Key(2)
	ad := authn.AuthData(rpID, authn.UP|authn.UV, 1)
	b64 := base64.RawURLEncoding.EncodeToString(testChallenge)
	head := `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `",`
	tests := []struct {
		name      string
		giveTail  string
		wantCheck string // "" accepted
	}{
		{"crossOrigin true", `"crossOrigin":true}`, "crossOrigin"},
		{"topOrigin", `"topOrigin":"https://evil.example"}`, "topOrigin"},
		{"CrossOrigin", `"CrossOrigin":true}`, "clientData"},
		{"crossorigin", `"crossorigin":true}`, "clientData"},
		{"CrossOrigIn, the input the fuzzer wrote", `"CrossOrigIn":true}`, "clientData"},
		{"crossOrigin with U+017F for its s", `"croſsOrigin":true}`, "clientData"},
		{"TopOrigin", `"TopOrigin":"https://evil.example"}`, "clientData"},
		{"TOPORIGIN", `"TOPORIGIN":"https://evil.example"}`, "clientData"},
		{"crossOrigin false in another case", `"CROSSORIGIN":false}`, "clientData"},
		{"Type beside type", `"Type":"x"}`, "clientData"},
		{"Challenge beside challenge", `"Challenge":"x"}`, "clientData"},
		{"ORIGIN beside origin", `"ORIGIN":"x"}`, "clientData"},
		// encoding/json/v2 with MatchCaseInsensitiveNames, or a field tagged case:ignore, also skips
		// underscores and dashes, so these are refused too (S2-2 re-check).
		{"cross_origin", `"cross_origin":true}`, "clientData"},
		{"cross-origin", `"cross-origin":true}`, "clientData"},
		{"Top-Origin", `"Top-Origin":"https://evil.example"}`, "clientData"},
		{"_type_ beside type", `"_type_":"x"}`, "clientData"},
		// No reader folds a space or a dot, and a known name is not a prefix match.
		{"names that only look alike are unknown members", `"crossOrigin ":true,"cross.origin":true,"crossOrigins":true}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cd := []byte(head + tt.giveTail)
			a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
			_, err := webauthn.VerifyAssertion(a, &key.PublicKey, opts(testChallenge))
			if tt.wantCheck == "" {
				if err != nil {
					t.Fatalf("VerifyAssertion error = %v, want accepted", err)
				}
				return
			}
			wantCheck(t, err, tt.wantCheck)
		})
	}
}

func TestVerifyAssertion_SignatureChecks(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	good := authn.Standard(key, rpID, origin, testChallenge, authn.UP|authn.UV, 5)
	o := opts(testChallenge)

	wantSignature := func(t *testing.T, a webauthn.Assertion, pub *ecdsa.PublicKey) {
		t.Helper()
		_, err := webauthn.VerifyAssertion(a, pub, o)
		if !fault.Is(err, webauthn.ErrSignature) {
			t.Fatalf("error = %v, want ErrSignature", err)
		}
		if fault.Is(err, webauthn.ErrAssertion) {
			t.Errorf("error = %v, a bad signature is not an ErrAssertion", err)
		}
	}

	t.Run("signature over other client data", func(t *testing.T) {
		t.Parallel()
		a := good
		other := authn.ClientData("webauthn.get", testChallenge, origin, `,"x":1`)
		a.Signature = authn.Sign(key, a.AuthenticatorData, other)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("signature over other authenticator data", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = authn.Sign(key, authn.AuthData(rpID, authn.UP|authn.UV, 6), a.ClientDataJSON)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("signature from another key", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = authn.Sign(authn.Key(1), a.AuthenticatorData, a.ClientDataJSON)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("a bare signature over the challenge, no envelope", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = authn.Sign(key, testChallenge, nil)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("another public key", func(t *testing.T) {
		t.Parallel()
		wantSignature(t, good, &authn.Key(1).PublicKey)
	})
	t.Run("truncated DER", func(t *testing.T) {
		t.Parallel()
		for n := 0; n < len(good.Signature); n++ {
			a := good
			a.Signature = good.Signature[:n]
			wantSignature(t, a, &key.PublicKey)
		}
	})
	t.Run("trailing byte after the DER", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = append(append([]byte{}, good.Signature...), 0)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("empty and nil", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = nil
		wantSignature(t, a, &key.PublicKey)
		a.Signature = []byte{}
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("raw r||s instead of DER", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = make([]byte, 64)
		_, _ = rand.Read(a.Signature)
		wantSignature(t, a, &key.PublicKey)
	})
	t.Run("a flipped bit anywhere in the signature", func(t *testing.T) {
		t.Parallel()
		for i := range good.Signature {
			a := good
			a.Signature = append([]byte{}, good.Signature...)
			a.Signature[i] ^= 0x01
			if _, err := webauthn.VerifyAssertion(a, &key.PublicKey, o); err == nil {
				t.Errorf("flipping bit 0 of byte %d was accepted", i)
			}
		}
	})
	// ECDSA malleability: (r, n-s) verifies too. It is not a refusal here, because replay
	// protection is keyed on the nonce, never on the signature bytes.
	t.Run("the high-S twin is accepted", func(t *testing.T) {
		t.Parallel()
		a := good
		a.Signature = authn.Twin(good.Signature)
		if string(a.Signature) == string(good.Signature) {
			t.Fatal("twin equals the signature")
		}
		if _, err := webauthn.VerifyAssertion(a, &key.PublicKey, o); err != nil {
			t.Errorf("twin error = %v, want accepted", err)
		}
	})
}

func TestVerifyAssertion_InvalidCall(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	a := authn.Standard(key, rpID, origin, testChallenge, authn.UP|authn.UV, 0)
	p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		givePub *ecdsa.PublicKey
		giveOpt webauthn.Options
	}{
		{"nil key", nil, opts(testChallenge)},
		{"key on P-384", &p384.PublicKey, opts(testChallenge)},
		{"key with no curve", &ecdsa.PublicKey{X: big.NewInt(1), Y: big.NewInt(2)}, opts(testChallenge)},
		{"key with nil coordinates", &ecdsa.PublicKey{Curve: elliptic.P256()}, opts(testChallenge)},
		{"key with a nil Y", &ecdsa.PublicKey{Curve: elliptic.P256(), X: big.NewInt(1)}, opts(testChallenge)},
		{"no challenge", &key.PublicKey, webauthn.Options{RPID: rpID, Origins: []string{origin}}},
		{"no RP ID", &key.PublicKey, webauthn.Options{Challenge: testChallenge, Origins: []string{origin}}},
		{"no origins", &key.PublicKey, webauthn.Options{Challenge: testChallenge, RPID: rpID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := webauthn.VerifyAssertion(a, tt.givePub, tt.giveOpt)
			if !fault.Is(err, webauthn.ErrInvalidCall) {
				t.Errorf("error = %v, want ErrInvalidCall", err)
			}
		})
	}
}

func TestVerifyAssertion_ErrorsNeverHoldTheSecrets(t *testing.T) {
	t.Parallel()
	key := authn.Key(0)
	good := authn.Standard(key, rpID, origin, testChallenge, authn.UP|authn.UV, 5)
	b64 := base64.RawURLEncoding.EncodeToString(testChallenge)
	bad := []webauthn.Assertion{good, good, good}
	bad[0].Signature = authn.Sign(authn.Key(1), good.AuthenticatorData, good.ClientDataJSON)
	bad[1].ClientDataJSON = authn.ClientData("webauthn.get", testChallenge, "https://evil.test", "")
	bad[2].AuthenticatorData = authn.AuthData("other.example", authn.UP|authn.UV, 0)
	pub, _ := key.PublicKey.Bytes()
	for i, a := range bad {
		_, err := webauthn.VerifyAssertion(a, &key.PublicKey, opts(testChallenge))
		if err == nil {
			t.Fatalf("case %d accepted", i)
		}
		text := err.Error()
		for _, secret := range []string{b64, hex.EncodeToString(a.Signature), hex.EncodeToString(pub), base64.RawURLEncoding.EncodeToString(a.Signature), "evil.test", "other.example"} {
			if strings.Contains(text, secret) {
				t.Errorf("case %d: error %q holds %q", i, text, secret)
			}
		}
	}
}
