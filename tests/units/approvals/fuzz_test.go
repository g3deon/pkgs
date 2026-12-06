package approvals_test

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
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
	// A valid factor receipt (the proofs are outside the signature), and one for each way its members
	// can be wrong (DEVOPS-575).
	fw := factorWorld(t)
	factorReceipt := fw.factorReceipt(t, "k_p1", appr1, fixedProof)
	proofless := receiptDoc(t, fw)
	proofless["factors"] = []any{map[string]any{"type": "otp"}}
	disagree := receiptDoc(t, fw)
	disagree["suite"] = approvals.SuiteWebAuthnES256
	var disagreeDoc fixture.Doc
	if err := json.Unmarshal(factorReceipt, &disagreeDoc); err != nil {
		t.Fatal(err)
	}
	disagreeDoc["statement"].(map[string]any)["suite"] = approvals.SuiteWebAuthnES256
	return [][]byte{
		valid, marshal(twin), other, marshal(factors), factorReceipt, marshal(proofless), marshal(disagreeDoc),
		[]byte(`{}`), []byte(`{"statement":{}}`), nil,
	}
}

// fixedProof is the one proof the factor seeds carry and FuzzVerify's Check accepts.
var fixedProof = []byte("fixed proof")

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
		if len(s.Factors) > 0 {
			s.Suite = approvals.SuiteWebAuthnES256Factors // the suite is tied to the member
		}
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
	// A caller that requires the one-time code, whose Check accepts one fixed proof: a mutation of a
	// factor receipt that still verifies must keep that proof as well as the statement and the key.
	factorWant := w.want()
	factorWant.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(in approvals.FactorInput) error {
		if !bytes.Equal(in.Proof, fixedProof) {
			return errors.New("not the proof")
		}
		return nil
	}}}
	known, knownFactor := map[identity]bool{}, map[identity]bool{}
	for _, s := range seeds {
		if id, ok := identify(s); ok {
			// Only the seeds that verify count as approvals a mutation may legitimately reach.
			if _, err := w.v.Verify(s, w.want(), w.m, w.now); err == nil {
				known[id] = true
			}
			if _, err := w.v.Verify(s, factorWant, w.m, w.now); err == nil {
				knownFactor[id] = true
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if a, err := w.v.Verify(b, factorWant, w.m, w.now); err == nil {
			id, ok := identify(b)
			r, perr := approvals.ParseReceipt(b)
			if !ok || perr != nil || !knownFactor[id] || len(r.Factors) != 1 || !bytes.Equal(r.Factors[0].Proof, fixedProof) {
				t.Fatalf("a receipt that is none of the factor seeds, or carries another proof, verified: %q", b)
			}
			if !slices.Equal(a.Factors, []string{approvals.FactorOTP}) {
				t.Fatalf("Approval.Factors = %v for a factor receipt", a.Factors)
			}
		}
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
	// A key holding both uses, active and revoked, in a genesis and in a successor (DEVOPS-561).
	for _, status := range []string{"active", "revoked"} {
		dual := fixture.KeyEntry("k_both", newKey, status, "approve", "admin")
		seeds = append(seeds,
			fixture.Envelope(genesisBodyWith(2, with(genesisKeys(), dual)...), sign12...),
			fixture.Envelope(nextBody(w.m, 2, 2, with(genesisKeys(), dual)...), sign12...))
	}
	// issuedAt: absent, negative, a string, and the largest safe integer (DEVOPS-562).
	issuedSeeds := []func(doc) doc{
		withoutIssuedAt,
		func(d doc) doc { d["issuedAt"] = -1; return d },
		func(d doc) doc { d["issuedAt"] = "1764613480"; return d },
		func(d doc) doc { d["issuedAt"] = int64(1)<<53 - 1; return d },
	}
	for _, mut := range issuedSeeds {
		gd := fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...)
		seeds = append(seeds, fixture.Envelope(fixture.Canonical(mut(gd)), sign12...))
	}
	for _, s := range seeds {
		f.Add(s)
	}
	genesisDigest, v2Digest := w.m.Digest(), fixture.BodyDigest(body2)
	f.Fuzz(func(t *testing.T, b []byte) {
		// A fresh verifier each time: the Manifest values are immutable, and Next must not depend on
		// state.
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

// FuzzManifestReview compares Review with Next on one mutated body. The test authenticator signs
// every input with the head's own administrators (the fuzzer cannot sign), so the signatures are
// always valid and the only thing that can refuse the manifest is its body: Review and Next must
// then agree on every body, the same acceptance and, for a refusal, the same fault with the same
// pairs, and an accepted body's Change must name the version Next gives and the challenge the
// signatures are over. Seeds are f.Add at run time, from the same builders as the unit tests.
func FuzzManifestReview(f *testing.F) {
	w := newWorld(f)
	g := genesisKeys()
	p := w.m.Digest()
	prev := b64(p[:])
	seeds := [][]byte{
		nextBody(w.m, 2, 2, w.v2Keys()...),
		nextBody(w.m, 5, 3, changeKeys()...),
		nextBody(w.m, 1001, 2, g...),
		nextBody(w.m, 1002, 2, g...),
		w.body,
		nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(doc) doc { return nil })...),
		nextBody(w.m, 2, 2, mapKeys(g, "k_old", func(d doc) doc { d["status"] = "active"; return d })...),
		nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(d doc) doc { d["publicKey"] = b64(authn.PublicKey(hostCred)); return d })...),
		nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_new", oldKey, "active", "approve"))...),
		nextBody(w.m, 2, 5, g...),
		nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(d doc) doc { d["uses"] = []string{"approve", "admin"}; return d })...),
		nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(d doc) doc { d["uses"] = []string{"admin"}; return d })...),
		// A no-change refresh, a successor dated earlier, and one dated at the largest safe integer.
		nextBodyAt(w.m, 2, fixture.ManifestIssuedAt+20*86400, g...),
		nextBodyAt(w.m, 2, fixture.ManifestIssuedAt-86400, g...),
		nextBodyAt(w.m, 2, int64(1)<<53-1, g...),
		fixture.Canonical(fixture.BodyDoc(deployment, 2, b64(make([]byte, 32)), 2, g...)),
		fixture.Canonical(fixture.BodyDoc(deployment, 2, "", 2, g...)),
		fixture.Canonical(fixture.BodyDoc("mejia-test", 2, prev, 2, g...)),
		[]byte(strings.Replace(string(nextBody(w.m, 2, 2, g...)), `"deployment":`, ` "deployment" : `, 1)),
		[]byte(`{"a":1,"a":2}`), []byte(`{}`), []byte(`null`), nil,
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		// A body the envelope could not carry within its limit is outside the comparison.
		if len(b) > 64<<10 {
			t.Skip()
		}
		c, errR := w.m.Review(b)
		next, errN := w.m.Next(w.v, fixture.Envelope(b, sign12...))
		switch {
		case (errR == nil) != (errN == nil):
			t.Fatalf("Review error = %v, Next error = %v, for body %q", errR, errN, b)
		case errR != nil:
			if errR.Error() != errN.Error() {
				t.Fatalf("Review: %q, Next: %q, for body %q", errR, errN, b)
			}
			if !reflect.DeepEqual(c, approvals.Change{}) || next != nil {
				t.Fatalf("a refusal returned a value: %+v, %v", c, next)
			}
		default:
			if c.FromVersion != w.m.Version() || c.ToVersion != next.Version() {
				t.Fatalf("Change versions %d -> %d, Next gives %d -> %d", c.FromVersion, c.ToVersion, w.m.Version(), next.Version())
			}
			if want := fixture.ManifestChallenge(b); !bytes.Equal(c.Challenge[:], want) {
				t.Fatalf("Change.Challenge = %x, want %x", c.Challenge, want)
			}
			if !c.ToIssuedAt.Equal(next.IssuedAt()) || !c.FromIssuedAt.Equal(w.m.IssuedAt()) {
				t.Fatalf("Change issue times %v -> %v, Next gives %v -> %v", c.FromIssuedAt, c.ToIssuedAt, w.m.IssuedAt(), next.IssuedAt())
			}
		}
	})
}

// verifyFieldNames are the fields FuzzVerifyFields can change, in selector order.
var verifyFieldNames = [...]string{
	"deployment", "host", "proposal", "capability", "jobVersion", "argsHash", "evidenceHash",
	"nonce", "issuedAt", "expiresAt", "suite", "factors",
}

// FuzzVerifyFields is the target that can see a dropped check (audit S9): the others only test
// self-consistency, because a fuzzer cannot sign. Here the test authenticator signs every input
// with the right key, so the receipt is genuine whatever the fuzzer chose, and the only thing that
// can refuse it is the comparison with Expected. One field is replaced, in the statement or in
// want; the verifier must refuse exactly when the field then differs from the other side, and
// accept when it does not. Nonce, issuedAt and expiresAt are bound in want, as Atta binds them.
func FuzzVerifyFields(f *testing.F) {
	w := newWorld(f)
	orig := struct {
		text                  [5]string
		args, evidence, nonce []byte
		issued, expires       int64
	}{
		text:     [5]string{deployment, hostID, "p_123", "crm.contacts.update", "7"},
		args:     []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`),
		evidence: w.stmt.EvidenceHash[:],
		nonce:    w.stmt.Nonce,
		issued:   w.stmt.IssuedAt.Unix(),
		expires:  w.stmt.ExpiresAt.Unix(),
	}
	// Seeds: every field equal to the original (accepted) and different (refused), on both sides.
	for sel := range verifyFieldNames {
		for _, onWant := range []bool{false, true} {
			s := ""
			var i int64
			var b []byte
			switch sel {
			case 5:
				b = orig.args
			case 6:
				b = orig.evidence
				if onWant {
					b = w.evidence // the bytes: the hash is what the statement side holds
				}
			case 7:
				b = orig.nonce
			case 8:
				i = orig.issued
			case 9:
				i = orig.expires
			case 10:
				s = approvals.SuiteWebAuthnES256
			case 11:
				s = approvals.FactorOTP
			default:
				s = orig.text[sel]
			}
			f.Add(uint8(sel), onWant, s, i, b)
			f.Add(uint8(sel), onWant, s+"x", i+1, append(slices.Clone(b), 'x'))
		}
	}
	// Hashes need their length to be another value rather than a malformed one.
	for _, sel := range []uint8{5, 6} {
		for _, onWant := range []bool{false, true} {
			f.Add(sel, onWant, "", int64(0), bytes.Repeat([]byte{0xa5}, 32))
		}
	}
	// The evidence bytes themselves on the want side, so the fuzzer reaches acceptance there (a seed
	// of the hash, or of nothing, never would).
	f.Add(uint8(6), true, "", int64(0), slices.Clone(w.evidence))
	f.Add(uint8(8), false, "", int64(orig.issued)+30*24*3600, []byte(nil)) // the audit's shifted lifetime
	f.Add(uint8(9), false, "", int64(orig.issued)+5*60, []byte(nil))       // 2 minutes stretched to 5
	// time.Unix(-62135596800, 0) is the zero time.Time, unset to Verify: want's binding is then
	// partial.
	const zeroTimeUnix = -62135596800
	f.Add(uint8(8), true, "", int64(zeroTimeUnix), []byte(nil))
	f.Add(uint8(9), true, "", int64(zeroTimeUnix), []byte(nil))
	f.Fuzz(func(t *testing.T, sel uint8, onWant bool, s string, i int64, b []byte) {
		if !utf8.ValidString(s) {
			t.Skip("encoding/json would rewrite the string")
		}
		field := verifyFieldNames[int(sel)%len(verifyFieldNames)]
		idx := int(sel) % len(verifyFieldNames)
		if idx == 0 || idx == 10 {
			onWant = false // the deployment is the verifier's and the suite is fixed: neither is in Expected
		}
		want := w.want()
		want.Nonce = slices.Clone(orig.nonce)
		want.IssuedAt = w.stmt.IssuedAt
		want.ExpiresAt = w.stmt.ExpiresAt
		doc := w.stmtDoc(t)
		// differs says whether the replacement is another value than the other side holds; invalid is
		// set when want itself is then not a call Verify accepts.
		var differs, invalid bool
		var proofs []fixture.Doc // the receipt's factor proofs, for a factor statement
		switch {
		case idx <= 4 && !onWant:
			doc[field] = s
			differs = s != orig.text[idx]
		case idx <= 4:
			differs = s != orig.text[idx]
			invalid = s == ""
			switch idx {
			case 1:
				want.Host = s
			case 2:
				want.Proposal = s
			case 3:
				want.Capability = s
			case 4:
				want.JobVersion = s
			}
		case idx == 5 && !onWant, idx == 6 && !onWant, idx == 7 && !onWant:
			doc[field] = b64(b)
			differs = !bytes.Equal(b, map[int][]byte{5: w.stmt.ArgsHash[:], 6: orig.evidence, 7: orig.nonce}[idx])
		case idx == 5:
			canon, err := jcs.Canonicalize(b, 1<<16)
			if err != nil {
				t.Skip("not arguments Verify accepts: ErrInvalidArgs is tested elsewhere")
			}
			want.Args = b
			differs = string(canon) != `{"contactId":"c_42","patch":{"name":"Ana"}}`
		case idx == 6:
			// Verify hashes the evidence bytes itself (DEVOPS-564): want carries the bytes, and they
			// differ when their hash is not the statement's.
			want.Evidence = b
			differs = approvals.EvidenceHash(b) != w.stmt.EvidenceHash
			invalid = b == nil
		case idx == 7:
			if len(b) == 0 {
				t.Skip("an empty nonce in want is unset or ErrMismatch: pinned by TestVerify_Mismatch")
			}
			want.Nonce = b
			differs = !bytes.Equal(b, orig.nonce)
		case idx == 8 && !onWant:
			doc[field] = i
			differs = i != orig.issued
		case idx == 8:
			want.IssuedAt = time.Unix(i, 0)
			differs = i != orig.issued
			// The zero time.Time is unset to Verify, and then the binding is partial.
			invalid = want.IssuedAt.IsZero()
		case idx == 9 && !onWant:
			doc[field] = i
			differs = i != orig.expires
		case idx == 9:
			want.ExpiresAt = time.Unix(i, 0)
			differs = i != orig.expires
			invalid = want.ExpiresAt.IsZero()
		case idx == 10:
			doc[field] = s
			differs = s != approvals.SuiteWebAuthnES256
		case idx == 11 && !onWant:
			// The statement requires the fuzzer's type, the caller declares none: refused when the
			// statement is well-formed (a type that is not known is a receipt that does not parse).
			doc["suite"], doc["factors"] = approvals.SuiteWebAuthnES256Factors, []any{s}
			proofs = []fixture.Doc{proofDoc(s, []byte("proof"))}
			differs = true
		case idx == 11:
			// The statement requires the one-time code and the caller declares the fuzzer's type: they
			// agree only for "otp"; any other type is a call Verify refuses before reading the receipt.
			doc["suite"], doc["factors"] = approvals.SuiteWebAuthnES256Factors, []any{approvals.FactorOTP}
			proofs = []fixture.Doc{proofDoc(approvals.FactorOTP, []byte("proof"))}
			want.Factors = []approvals.FactorCheck{{Type: s, Check: func(approvals.FactorInput) error { return nil }}}
			differs = s != approvals.FactorOTP
			invalid = differs
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Skip()
		}
		statement, err := jcs.Canonicalize(raw, 1<<16)
		if err != nil {
			t.Skip("a statement the canonical form refuses")
		}
		receipt := fixture.SignReceipt(statement, "k_p1", appr1, 1)
		if proofs != nil {
			receipt = fixture.SignFactorReceipt(statement, "k_p1", appr1, 1, proofs...)
		}
		_, parseErr := approvals.ParseReceipt(receipt)
		_, err = w.v.Verify(receipt, want, w.m, w.now)
		switch {
		case !differs && parseErr == nil && err != nil:
			t.Fatalf("%s equal on both sides, but refused: %v", field, err)
		case !differs && parseErr == nil:
			return
		case differs && err == nil:
			t.Fatalf("%s differs between the statement and want (onWant=%v), but the receipt verified", field, onWant)
		case !differs:
			t.Fatalf("%s equal on both sides, but the receipt does not parse: %v", field, parseErr)
		}
		// Refused, as it must be. When nothing else is wrong the refusal is the named one.
		switch {
		case invalid:
			if !fault.Is(err, approvals.ErrInvalidCall) {
				t.Fatalf("%s: error = %v, want ErrInvalidCall", field, err)
			}
		case parseErr != nil && !onWant:
			if !fault.Is(err, approvals.ErrMalformed) {
				t.Fatalf("%s: a receipt that does not parse gave %v, want ErrMalformed", field, err)
			}
		case field == "suite":
			if !fault.Is(err, approvals.ErrUnsupportedSuite) {
				t.Fatalf("suite: error = %v, want ErrUnsupportedSuite", err)
			}
		default:
			if !fault.Is(err, approvals.ErrMismatch) || !strings.HasSuffix(err.Error(), " field="+field) {
				t.Fatalf("%s: error = %v, want ErrMismatch field=%s", field, err, field)
			}
		}
	})
}

// FuzzVerifyUnsigned states the M-1 property itself (DEVOPS-564): for a receipt whose assertion is
// not valid, Verify returns the identical fault, code and pairs, for the fuzzer's want and for the
// world's, at two values of now, and never a fault that needs the signature to have passed: a
// comparison (ErrMismatch), a time (ErrExpired, ErrNotYetValid, ErrTTLTooLong, ErrMalformed with
// "Lifetime not positive") or, from 575, ErrFactor. A fuzzer cannot sign, so nearly every input is
// unsigned; an independent oracle, webauthn.VerifyAssertion under the key the manifest lists, says
// which are not, and the seeds that do verify only start the mutator.
func FuzzVerifyUnsigned(f *testing.F) {
	w := newWorld(f)
	keys := map[string]*ecdsa.PublicKey{
		"k_p1": &appr1.PublicKey, "k_p2": &appr2.PublicKey, "k_a1": &adm1.PublicKey, "k_old": &oldKey.PublicKey,
	}
	stmt, err := w.stmt.Bytes()
	if err != nil {
		f.Fatal(err)
	}
	// A listed approver's assertion is junk, or valid in form and signed by a key the manifest does
	// not list (ErrAssertion and ErrSignature: neither is "fixed junk" that never gets past the
	// first).
	flat := w.stmtDoc(f)
	flat["expiresAt"] = flat["issuedAt"] // a lifetime Verify calls malformed once the signature passed
	// A validly signed statement with a non-positive lifetime (R2-5): Verify builds its challenge
	// without the lifetime rule, so the oracle below must count this receipt as signed and skip it.
	back := w.stmtDoc(f)
	back["expiresAt"] = w.stmt.IssuedAt.Unix() - 60
	seeds := append(receiptSeeds(f, w),
		w.junkReceipt(f, "k_p1"), w.junkReceipt(f, "k_a1"), w.junkReceipt(f, "k_old"), w.junkReceipt(f, "k_nobody"),
		w.forgedReceipt(f),
		fixture.SignReceipt(fixture.Canonical(flat), "k_p1", hostCred, 1),
		fixture.SignReceipt(fixture.Canonical(flat), "k_p1", appr1, 1),
		fixture.SignReceipt(fixture.Canonical(back), "k_p1", appr1, 1),
		fixture.ReceiptJSON(stmt, "k_p1", assertWith(hostCred, authn.AuthData(fixture.RPID, authn.UP|authn.UV, 1), authn.ClientData("webauthn.get", []byte("not the challenge"), fixture.Origin, ""))))
	for _, s := range seeds {
		f.Add(s, "host_02", []byte(`{"a":1}`), []byte("other evidence"), false, []byte(nil), int64(0))
		f.Add(s, hostID, slices.Clone(w.args), slices.Clone(w.evidence), true, slices.Clone(w.stmt.Nonce), w.stmt.IssuedAt.Unix())
	}
	unsignedFaults := []fault.Code{
		approvals.ErrMismatch, approvals.ErrExpired, approvals.ErrNotYetValid, approvals.ErrTTLTooLong, approvals.ErrFactor,
	}
	f.Fuzz(func(t *testing.T, receipt []byte, host string, args, evidence []byte, bind bool, nonce []byte, issued int64) {
		if r, err := approvals.ParseReceipt(receipt); err == nil {
			if pub, ok := keys[r.KeyID]; ok {
				// The oracle's challenge is rebuilt from the receipt's own statement object, with no
				// lifetime rule, as Verify builds it at step 7: SHA-256 of the tag and the statement's
				// canonical bytes. Statement.Challenge would refuse expiresAt <= issuedAt and count a
				// validly signed receipt as unsigned.
				var env struct {
					Statement json.RawMessage `json:"statement"`
				}
				if err := json.Unmarshal(receipt, &env); err != nil {
					t.Fatalf("a receipt that parsed does not unmarshal: %v", err)
				}
				canon, err := jcs.Canonicalize(env.Statement, 1<<20)
				if err != nil {
					t.Fatalf("a statement that parsed does not canonicalize: %v", err)
				}
				_, err = webauthn.VerifyAssertion(r.WebAuthn, pub, webauthn.Options{
					Challenge: fixture.StatementChallenge(canon), RPID: fixture.RPID, Origins: []string{fixture.Origin}, RequireUV: true,
				})
				if err == nil {
					t.Skip("the assertion is valid: the property is about the unsigned")
				}
			}
		}
		want := w.want()
		want.Host, want.Args, want.Evidence = host, args, evidence
		if bind {
			if issued < 0 || issued > 1<<40 {
				t.Skip()
			}
			want.Nonce = nonce
			want.IssuedAt = time.Unix(issued, 0)
			want.ExpiresAt = want.IssuedAt.Add(time.Minute)
		}
		for _, now := range []time.Time{w.now, w.stmt.ExpiresAt.Add(time.Hour)} {
			_, errFuzz := w.v.Verify(receipt, want, w.m, now)
			if fault.Is(errFuzz, approvals.ErrInvalidCall) || fault.Is(errFuzz, approvals.ErrInvalidArgs) {
				t.Skip("the call itself is judged before the receipt is read")
			}
			_, errWorld := w.v.Verify(receipt, w.want(), w.m, now)
			if errFuzz == nil || errWorld == nil || errFuzz.Error() != errWorld.Error() {
				t.Fatalf("now %v: the fuzzer's want gave %v, the world's gave %v, for the unsigned receipt %q", now, errFuzz, errWorld, receipt)
			}
			for _, code := range unsignedFaults {
				if fault.Is(errFuzz, code) {
					t.Fatalf("an unsigned receipt reached %v: %q", errFuzz, receipt)
				}
			}
			if fault.Is(errFuzz, approvals.ErrMalformed) && strings.HasSuffix(errFuzz.Error(), "Lifetime not positive") {
				t.Fatalf("an unsigned receipt reached the lifetime check: %q", receipt)
			}
		}
	})
}
