package approvals_test

import (
	"bytes"
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// receiptSeeds are valid receipts (signed at run time: Go 1.26 signatures are randomized), the twin
// of one signature, and a few broken ones, so the mutator starts at every rule.
func receiptSeeds(t testing.TB, w *world) [][]byte {
	t.Helper()
	valid := w.receipt(t)
	parsed, err := approvals.ParseReceipt(valid)
	if err != nil {
		t.Fatal(err)
	}
	twin := receiptDoc(t, w)
	twin["webauthn"].(map[string]any)["signature"] = b64(authn.Twin(parsed.WebAuthn.Signature))
	other := receiptFor(w.stmtDoc(t), "k_p2", appr2)
	factors := receiptDoc(t, w)
	factors["factors"] = []any{}
	return [][]byte{valid, marshal(twin), other, marshal(factors), []byte(`{}`), []byte(`{"statement":{}}`), nil}
}

func FuzzParseReceipt(f *testing.F) {
	w := newWorld(f)
	for _, s := range receiptSeeds(f, w) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := approvals.ParseReceipt(b)
		if err != nil {
			return
		}
		// Accepted: every field is within the receipt's limits.
		if n := len(r.WebAuthn.AuthenticatorData); n < 37 || n > 1024 {
			t.Fatalf("authenticator data of %d bytes accepted", n)
		}
		if n := len(r.WebAuthn.ClientDataJSON); n < 1 || n > 4096 {
			t.Fatalf("client data of %d bytes accepted", n)
		}
		if n := len(r.WebAuthn.Signature); n < 8 || n > 72 {
			t.Fatalf("signature of %d bytes accepted", n)
		}
		if n := len(r.Statement.Nonce); n < 16 || n > 64 {
			t.Fatalf("nonce of %d bytes accepted", n)
		}
		if r.KeyID == "" || len(r.KeyID) > 128 {
			t.Fatalf("key ID %q accepted", r.KeyID)
		}
		// Its statement either has canonical bytes (and those are canonical) or has a lifetime that
		// Verify will call malformed; the suite is unchecked here.
		if !r.Statement.ExpiresAt.After(r.Statement.IssuedAt) {
			return
		}
		s := r.Statement
		s.Suite = approvals.SuiteWebAuthnES256
		bytesOf, err := s.Bytes()
		if err != nil {
			t.Fatalf("an accepted statement has no Bytes: %v", err)
		}
		if canon, err := jcs.Canonicalize(bytesOf, 1<<16); err != nil || !bytes.Equal(canon, bytesOf) {
			t.Fatalf("Bytes is not canonical: %q vs %q (%v)", bytesOf, canon, err)
		}
	})
}

func FuzzVerify(f *testing.F) {
	w := newWorld(f)
	seeds := receiptSeeds(f, w)
	for _, s := range seeds {
		f.Add(s)
	}
	type identity struct{ statement, keyID, authData, clientData string }
	identify := func(b []byte) (identity, bool) {
		r, err := approvals.ParseReceipt(b)
		if err != nil {
			return identity{}, false
		}
		sb, err := r.Statement.Bytes()
		if err != nil {
			return identity{}, false
		}
		return identity{string(sb), r.KeyID, string(r.WebAuthn.AuthenticatorData), string(r.WebAuthn.ClientDataJSON)}, true
	}
	known := map[identity]bool{}
	for _, s := range seeds {
		if id, ok := identify(s); ok {
			// Only the seeds that verify count as approvals a mutation may legitimately reach.
			if _, err := w.v.Verify(s, w.want(), w.m, w.now); err == nil {
				known[id] = true
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		a, err := w.v.Verify(b, w.want(), w.m, w.now)
		if err != nil {
			return
		}
		// Canonical inputs have one encoding, so a mutated receipt that still verifies must carry the
		// statement, the key ID and the WebAuthn bytes of a seed (the signature may differ: ECDSA
		// signatures are malleable, and the nonce, not the signature, is what replay keys on).
		id, ok := identify(b)
		if !ok || !known[id] {
			t.Fatalf("a receipt that is none of the seeds verified: %q", b)
		}
		if a.KeyID != id.keyID || !bytes.Equal(a.Nonce, a.Statement.Nonce) {
			t.Fatalf("Approval %+v disagrees with the receipt", a)
		}
	})
}

func FuzzManifest(f *testing.F) {
	w := newWorld(f)
	genesis := fixture.Envelope(w.body, sign12...)
	body2 := nextBody(w.m, 2, 2, w.v2Keys()...)
	v2 := fixture.Envelope(body2, sign12...)
	twinSigs := []doc{
		fixture.SignatureDoc("k_a1", fixture.Assert(adm1, fixture.ManifestChallenge(body2))),
		fixture.SignatureDoc("k_a3", fixture.Assert(adm3, fixture.ManifestChallenge(body2))),
	}
	seeds := [][]byte{
		genesis, v2, fixture.EnvelopeOf(body2, twinSigs...),
		fixture.Envelope(body2, sign12[:1]...),
		fixture.Envelope(w.body, sign12[:1]...),
		fixture.Envelope([]byte(` {"version":1}`), sign12...),
		[]byte(`{}`), nil,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	genesisDigest, v2Digest := w.m.Digest(), fixture.BodyDigest(body2)
	f.Fuzz(func(t *testing.T, b []byte) {
		// A fresh verifier each time: the Manifest values are immutable, and Next must not depend on state.
		if m, err := w.v.OpenGenesis(b); err == nil {
			if m.Version() != 1 || m.Digest() != genesisDigest {
				t.Fatalf("OpenGenesis accepted another manifest: version %d digest %x", m.Version(), m.Digest())
			}
		}
		if m, err := w.m.Next(w.v, b); err == nil {
			if m.Version() != 2 || m.Digest() != v2Digest {
				t.Fatalf("Next accepted another manifest: version %d digest %x", m.Version(), m.Digest())
			}
		}
	})
}
