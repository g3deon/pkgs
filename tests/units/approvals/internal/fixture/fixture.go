// Package fixture builds receipts and manifests for the tests, as the apps and the tools that sign
// them would. It lives in the tests, never in the package under test, because approvals never signs
// and never builds a manifest.
package fixture

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
)

const (
	RPID   = "approvals.example"
	Origin = "https://approvals.example"
)

// Doc is a JSON object under construction, so a test can change one member of a valid document.
type Doc = map[string]any

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// KeyEntry is one key of a manifest body.
func KeyEntry(id string, key *ecdsa.PrivateKey, status string, uses ...string) Doc {
	return Doc{
		"alg":       "ES256",
		"id":        id,
		"publicKey": b64(authn.PublicKey(key)),
		"status":    status,
		"uses":      uses,
	}
}

// ManifestIssuedAt is the "issuedAt" of every body BodyDoc builds: the test statement's issuedAt
// (1764699880) minus 24 hours, so a test now up to an hour before the statement is not "in the future"
// and a test now days after it is not "too old". A test that needs another time sets the member on the
// Doc.
const ManifestIssuedAt int64 = 1764613480

// BodyDoc is a manifest body. previous is the base64url digest of the previous body, or "" for none.
func BodyDoc(deployment string, version int, previous string, threshold int, keys ...Doc) Doc {
	d := Doc{
		"deployment": deployment,
		"issuedAt":   ManifestIssuedAt,
		"keys":       keys,
		"threshold":  threshold,
		"type":       "g3deon.approvals.manifest",
		"version":    version,
	}
	if previous != "" {
		d["previous"] = previous
	}
	return d
}

// Canonical is doc as RFC 8785 bytes, the form a body must already have.
func Canonical(doc any) []byte {
	raw, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	out, err := jcs.Canonicalize(raw, 1<<20)
	if err != nil {
		panic(err)
	}
	return out
}

// BodyDigest is the digest the next manifest names as "previous" and the genesis pin holds,
// computed here from the documented tag.
func BodyDigest(body []byte) [32]byte {
	return sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest-body\x00"), body...))
}

// ManifestChallenge is what each administrator's passkey signs for a body.
func ManifestChallenge(body []byte) []byte {
	c := sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest\x00"), body...))
	return c[:]
}

// StatementChallenge is the challenge of a statement's canonical bytes.
func StatementChallenge(statement []byte) []byte {
	c := sha256.Sum256(append([]byte("g3deon.approvals.v1.approval\x00"), statement...))
	return c[:]
}

// Signer is a key that signs a manifest.
type Signer struct {
	ID  string
	Key *ecdsa.PrivateKey
}

// AssertionDoc is the "webauthn" object of a receipt or a manifest signature.
func AssertionDoc(a webauthn.Assertion) Doc {
	return Doc{
		"authenticatorData": b64(a.AuthenticatorData),
		"clientDataJSON":    b64(a.ClientDataJSON),
		"signature":         b64(a.Signature),
	}
}

// SignatureDoc is one entry of a manifest's "signatures".
func SignatureDoc(id string, a webauthn.Assertion) Doc {
	return Doc{"keyId": id, "webauthn": AssertionDoc(a)}
}

// Assert is a passkey's assertion for a challenge, as the app would return it: UP and UV set.
func Assert(key *ecdsa.PrivateKey, challenge []byte) webauthn.Assertion {
	return authn.Standard(key, RPID, Origin, challenge, authn.UP|authn.UV, 1)
}

// Envelope is a manifest as it is stored and sent: the body and the signatures of the signers.
func Envelope(body []byte, signers ...Signer) []byte {
	sigs := make([]Doc, 0, len(signers))
	for _, s := range signers {
		sigs = append(sigs, SignatureDoc(s.ID, Assert(s.Key, ManifestChallenge(body))))
	}
	return EnvelopeOf(body, sigs...)
}

// EnvelopeOf is an envelope with ready-made signature entries.
func EnvelopeOf(body []byte, sigs ...Doc) []byte {
	raw, err := json.Marshal(Doc{"body": b64(body), "signatures": sigs})
	if err != nil {
		panic(err)
	}
	return raw
}

// ReceiptJSON is a receipt around a statement's JSON bytes.
func ReceiptJSON(statement []byte, keyID string, a webauthn.Assertion) []byte {
	raw, err := json.Marshal(struct {
		Statement json.RawMessage `json:"statement"`
		KeyID     string          `json:"keyId"`
		WebAuthn  Doc             `json:"webauthn"`
	}{statement, keyID, AssertionDoc(a)})
	if err != nil {
		panic(err)
	}
	return raw
}

// SignReceipt is a valid receipt: the statement's challenge signed by key, UP and UV set, with the
// given counter.
func SignReceipt(statement []byte, keyID string, key *ecdsa.PrivateKey, counter uint32) []byte {
	a := authn.Standard(key, RPID, Origin, StatementChallenge(statement), authn.UP|authn.UV, counter)
	return ReceiptJSON(statement, keyID, a)
}

// SignFactorReceipt is SignReceipt for a statement that requires second factors: the receipt also
// carries the given proofs (Docs of "proof" and "type"), outside the passkey's signature.
func SignFactorReceipt(statement []byte, keyID string, key *ecdsa.PrivateKey, counter uint32, proofs ...Doc) []byte {
	var d Doc
	if err := json.Unmarshal(SignReceipt(statement, keyID, key, counter), &d); err != nil {
		panic(err)
	}
	d["factors"] = proofs
	raw, err := json.Marshal(d)
	if err != nil {
		panic(err)
	}
	return raw
}
