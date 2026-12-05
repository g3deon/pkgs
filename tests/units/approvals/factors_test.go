package approvals_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// DEVOPS-575: the extension point for a second factor. The package never sends a code or defines a
// proof: a statement can require factors (signed), a receipt can carry one proof per factor, and
// Verify cannot be satisfied by a caller that ignores the requirement.

// factorWorld is a world whose statement requires the one-time code.
func factorWorld(t testing.TB) *world {
	t.Helper()
	w := newWorld(t)
	w.stmt.Suite = approvals.SuiteWebAuthnES256Factors
	w.stmt.Factors = []string{approvals.FactorOTP}
	return w
}

// proof is a Doc of one factor proof.
func proofDoc(typ string, proof []byte) fixture.Doc {
	return fixture.Doc{"proof": b64(proof), "type": typ}
}

// factorReceipt is the world's statement signed by key under keyID, carrying one otp proof.
func (w *world) factorReceipt(t testing.TB, keyID string, key *ecdsa.PrivateKey, proof []byte) []byte {
	t.Helper()
	stmt, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return fixture.SignFactorReceipt(stmt, keyID, key, 1, proofDoc("otp", proof))
}

// otpKey is the test constant behind the reference Check below: no real secret.
var otpKey = []byte("test-only key of the system that checked the code")

// otpProof is what the reference system makes after it checked the code sent to the holder of
// keyID: an HMAC over the challenge, the factor's type and the key ID.
func otpProof(challenge []byte, typ, keyID string) []byte {
	m := hmac.New(sha256.New, otpKey)
	m.Write(challenge)
	m.Write([]byte{0})
	m.Write([]byte(typ))
	m.Write([]byte{0})
	m.Write([]byte(keyID))
	return m.Sum(nil)
}

// bindingCheck is a Check that accepts only a proof bound to the challenge, the type and the
// signer.
func bindingCheck(in approvals.FactorInput) error {
	if !hmac.Equal(in.Proof, otpProof(in.Challenge, in.Type, in.KeyID)) {
		return errors.New("proof does not match")
	}
	return nil
}

func otpWant(w *world, check func(approvals.FactorInput) error) approvals.Expected {
	want := w.want()
	want.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: check}}
	return want
}

func (w *world) challenge(t testing.TB) []byte {
	t.Helper()
	c, err := w.stmt.Challenge()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStatement_FactorsBytes(t *testing.T) {
	t.Parallel()
	s := sampleStatement(t)
	s.Suite = approvals.SuiteWebAuthnES256Factors
	s.Factors = []string{"otp"}
	got, err := s.Bytes()
	if err != nil {
		t.Fatalf("Bytes error = %v", err)
	}
	want := `{"argsHash":"` + b64(s.ArgsHash[:]) + `","capability":"crm.contacts.update","deployment":"mejia-prod",` +
		`"evidenceHash":"` + b64(s.EvidenceHash[:]) + `","expiresAt":1764700000,"factors":["otp"],"host":"host_01",` +
		`"issuedAt":1764699880,"jobVersion":"7","nonce":"` + b64(testNonce) + `","proposal":"p_123",` +
		`"suite":"webauthn-es256+factors","type":"g3deon.approvals.approval"}`
	if string(got) != want {
		t.Errorf("Bytes =\n%s\nwant\n%s", got, want)
	}
	canon, err := jcs.Canonicalize(got, 1<<16)
	if err != nil || string(canon) != string(got) {
		t.Errorf("Bytes is not canonical: %s (%v)", canon, err)
	}
	// The v1 statement's bytes do not change: no factors member, the plain suite.
	v1 := sampleStatement(t)
	b, err := v1.Bytes()
	if err != nil || strings.Contains(string(b), "factors") || !strings.Contains(string(b), `"suite":"webauthn-es256","type"`) {
		t.Errorf("a v1 statement's bytes changed: %s (%v)", b, err)
	}
	// The challenge is the same function of the bytes.
	sum := sha256.Sum256([]byte("g3deon.approvals.v1.approval\x00" + string(got)))
	if c, err := s.Challenge(); err != nil || string(c) != string(sum[:]) {
		t.Errorf("Challenge = %x (%v), want %x", c, err, sum)
	}
}

func TestStatement_FactorsRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		suite   string
		factors []string
	}{
		{"an unknown type", approvals.SuiteWebAuthnES256Factors, []string{"sms"}},
		{"a repeated type", approvals.SuiteWebAuthnES256Factors, []string{"otp", "otp"}},
		{"five types", approvals.SuiteWebAuthnES256Factors, []string{"otp", "otp", "otp", "otp", "otp"}},
		{"factors with the plain suite", approvals.SuiteWebAuthnES256, []string{"otp"}},
		{"the factor suite with nil", approvals.SuiteWebAuthnES256Factors, nil},
		{"the factor suite with an empty list", approvals.SuiteWebAuthnES256Factors, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := sampleStatement(t)
			s.Suite, s.Factors = tt.suite, tt.factors
			_, err := s.Bytes()
			wantCallBug(t, err, "Statement.Factors")
			_, err = s.Challenge()
			wantCallBug(t, err, "Statement.Factors")
		})
	}
	t.Run("an unknown suite is still unsupported", func(t *testing.T) {
		t.Parallel()
		s := sampleStatement(t)
		s.Suite = "webauthn-es256+totp"
		if _, err := s.Bytes(); !fault.Is(err, approvals.ErrUnsupportedSuite) {
			t.Errorf("error = %v, want ErrUnsupportedSuite", err)
		}
	})
}

func TestParseReceipt_Factors(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	good := w.factorReceipt(t, "k_p1", appr1, []byte("proof"))
	r, err := approvals.ParseReceipt(good)
	if err != nil {
		t.Fatalf("a factor receipt error = %v", err)
	}
	if !slices.Equal(r.Statement.Factors, []string{"otp"}) || len(r.Factors) != 1 ||
		r.Factors[0].Type != "otp" || string(r.Factors[0].Proof) != "proof" {
		t.Errorf("parsed %+v / %+v, want one otp proof \"proof\"", r.Statement.Factors, r.Factors)
	}
	// The statement round-trips with its factors.
	got, _ := r.Statement.Bytes()
	want, _ := w.stmt.Bytes()
	if string(got) != string(want) {
		t.Errorf("parsed statement Bytes = %s, want %s", got, want)
	}
	doc := func(t *testing.T) fixture.Doc {
		var d fixture.Doc
		if err := json.Unmarshal(good, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	stmtOf := func(d fixture.Doc) map[string]any { return d["statement"].(map[string]any) }
	proofs := func(d fixture.Doc) []any { return d["factors"].([]any) }
	tests := []struct {
		name       string
		mutate     func(d fixture.Doc)
		wantPart   string
		wantReason string
	}{
		{"statement factors empty", func(d fixture.Doc) { stmtOf(d)["factors"] = []any{} }, "statement", "Invalid factors"},
		{"statement factors a number", func(d fixture.Doc) { stmtOf(d)["factors"] = 1 }, "statement", "Invalid factors"},
		{"statement factors unknown type", func(d fixture.Doc) { stmtOf(d)["factors"] = []any{"sms"} }, "statement", "Invalid factors"},
		{"statement factors a number inside", func(d fixture.Doc) { stmtOf(d)["factors"] = []any{1} }, "statement", "Invalid factors"},
		{"statement factors repeated", func(d fixture.Doc) { stmtOf(d)["factors"] = []any{"otp", "otp"} }, "statement", "Invalid factors"},
		{"statement factors five", func(d fixture.Doc) { stmtOf(d)["factors"] = []any{"otp", "otp", "otp", "otp", "otp"} }, "statement", "Invalid factors"},
		{"factors with the plain suite", func(d fixture.Doc) { stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256 }, "statement", "Suite and factors disagree"},
		{"the factor suite without factors", func(d fixture.Doc) { delete(stmtOf(d), "factors") }, "statement", "Suite and factors disagree"},
		{"receipt factors empty", func(d fixture.Doc) { d["factors"] = []any{} }, "receipt", "Invalid factors"},
		{"receipt factors not an array", func(d fixture.Doc) { d["factors"] = "otp" }, "receipt", "Invalid factors"},
		{"a proof without proof", func(d fixture.Doc) { delete(proofs(d)[0].(map[string]any), "proof") }, "receipt", "Invalid factors"},
		{"a proof without type", func(d fixture.Doc) { delete(proofs(d)[0].(map[string]any), "type") }, "receipt", "Invalid factors"},
		{"a proof with an extra member", func(d fixture.Doc) { proofs(d)[0].(map[string]any)["extra"] = 1 }, "receipt", "Invalid factors"},
		{"an empty proof", func(d fixture.Doc) { proofs(d)[0].(map[string]any)["proof"] = "" }, "receipt", "Invalid factors"},
		{"a proof of 1025 bytes", func(d fixture.Doc) { proofs(d)[0].(map[string]any)["proof"] = b64(make([]byte, 1025)) }, "receipt", "Invalid factors"},
		{"a padded proof", func(d fixture.Doc) { proofs(d)[0].(map[string]any)["proof"] = "cHJvb2Y=" }, "receipt", "Invalid factors"},
		{"an unknown proof type", func(d fixture.Doc) { proofs(d)[0].(map[string]any)["type"] = "sms" }, "receipt", "Invalid factors"},
		{"proofs without statement factors", func(d fixture.Doc) {
			delete(stmtOf(d), "factors")
			stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256
		}, "receipt", "Factors disagree"},
		{"statement factors without proofs", func(d fixture.Doc) { delete(d, "factors") }, "receipt", "Factors disagree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := doc(t)
			tt.mutate(d)
			_, err := approvals.ParseReceipt(marshal(d))
			wantMalformed(t, err, tt.wantPart, tt.wantReason)
		})
	}
	// A proof of exactly 1024 bytes is accepted, and so is an unknown suite with factors (Verify's).
	t.Run("a proof of 1024 bytes", func(t *testing.T) {
		t.Parallel()
		d := doc(t)
		proofs(d)[0].(map[string]any)["proof"] = b64(make([]byte, 1024))
		if _, err := approvals.ParseReceipt(marshal(d)); err != nil {
			t.Errorf("error = %v, want accepted", err)
		}
	})
	t.Run("an unknown suite is left to Verify", func(t *testing.T) {
		t.Parallel()
		d := doc(t)
		stmtOf(d)["suite"] = "other"
		if _, err := approvals.ParseReceipt(marshal(d)); err != nil {
			t.Errorf("error = %v, want accepted (ErrUnsupportedSuite is Verify's)", err)
		}
	})
}

// The second row of the fail-closed table: the statement requires a factor and the caller ignores
// factors (code written before 575): it never verifies, with a correct signature.
func TestVerify_FactorRequiredAndIgnoredNeverVerifies(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	receipt := w.factorReceipt(t, "k_p1", appr1, otpProof(w.challenge(t), "otp", "k_p1"))
	_, err := w.v.Verify(receipt, w.want(), w.m, w.now)
	wantMismatch(t, err, "factors")
	// The comparison order: evidenceHash first, then factors, then the Atta binding.
	want := w.want()
	want.Evidence = []byte("other evidence")
	_, err = w.v.Verify(receipt, want, w.m, w.now)
	wantMismatch(t, err, "evidenceHash")
	want = w.want()
	attaBind(w, &want, []byte("fedcba9876543210"))
	_, err = w.v.Verify(receipt, want, w.m, w.now)
	wantMismatch(t, err, "factors")
	// Declared, it verifies.
	if _, err := w.v.Verify(receipt, otpWant(w, bindingCheck), w.m, w.now); err != nil {
		t.Errorf("declared factor: error = %v", err)
	}
}

// The third row: the caller's policy requires a factor and the issuer left it out: a downgrade.
func TestVerify_FactorRequiredByTheCallerOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	called := false
	_, err := w.v.Verify(w.receipt(t), otpWant(w, func(approvals.FactorInput) error { called = true; return nil }), w.m, w.now)
	wantMismatch(t, err, "factors")
	if called {
		t.Error("Check was called for a statement that requires no factor")
	}
}

func TestVerify_FactorCheckReceivesTheProofTheChallengeAndTheKey(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	challenge := w.challenge(t)
	proof := otpProof(challenge, "otp", "k_p1")
	var got approvals.FactorInput
	calls := 0
	want := otpWant(w, func(in approvals.FactorInput) error {
		calls++
		got = approvals.FactorInput{Type: in.Type, Proof: slices.Clone(in.Proof), Challenge: slices.Clone(in.Challenge), KeyID: in.KeyID}
		// Mutating what Check was given changes nothing Verify returns.
		in.Proof[0] ^= 0xff
		in.Challenge[0] ^= 0xff
		return nil
	})
	a, err := w.v.Verify(w.factorReceipt(t, "k_p1", appr1, proof), want, w.m, w.now)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if calls != 1 || got.Type != "otp" || got.KeyID != "k_p1" || !slices.Equal(got.Proof, proof) || !slices.Equal(got.Challenge, challenge) {
		t.Errorf("Check called %d times with %+v, want once with otp, k_p1, the proof %x and the challenge %x", calls, got, proof, challenge)
	}
	if c, err := a.Statement.Challenge(); err != nil || !slices.Equal(c, challenge) {
		t.Errorf("Approval.Statement challenge = %x (%v) after Check edited its input, want %x", c, err, challenge)
	}
	if !slices.Equal(a.Factors, []string{"otp"}) {
		t.Errorf("Approval.Factors = %v, want [otp]", a.Factors)
	}
	// Approval.Factors is a copy of the statement's.
	a.Factors[0] = "x"
	if a.Statement.Factors[0] != "otp" {
		t.Error("Approval.Factors shares an array with Statement.Factors")
	}
}

// A proof that names the signer: the proof made for k_p1 is refused when k_p2 signed.
func TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	proofForP1 := otpProof(w.challenge(t), "otp", "k_p1")
	if _, err := w.v.Verify(w.factorReceipt(t, "k_p1", appr1, proofForP1), otpWant(w, bindingCheck), w.m, w.now); err != nil {
		t.Fatalf("k_p1 with its own proof: error = %v", err)
	}
	_, err := w.v.Verify(w.factorReceipt(t, "k_p2", appr2, proofForP1), otpWant(w, bindingCheck), w.m, w.now)
	wantFactor(t, err)
}

// The factor proofs are outside the passkey's signature and Verify keeps no state, so one assertion
// can be submitted with any number of proofs. A Check that is bound to the challenge, the type and
// the signer and has no effect, and whose proof is guessable (here the six-digit code itself), is
// searched through Verify by the very actor the factor exists for: the holder of a stolen passkey.
// This pins the hazard FactorCheck's doc warns about (security review S2-1); it does not change.
func TestVerify_OneAssertionCanCarryManyProofs(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	const code = "731942" // what the calling system sent to the real approver's phone
	calls := 0
	check := func(in approvals.FactorInput) error {
		calls++
		// Bound to the challenge, the type and the signer, as the doc asks, and without effect.
		if in.Type != approvals.FactorOTP || in.KeyID != "k_p1" || !bytes.Equal(in.Challenge, w.challenge(t)) {
			return errors.New("another approval")
		}
		if string(in.Proof) != code {
			return errors.New("wrong code")
		}
		return nil
	}
	stmt, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// The thief signs once.
	var d fixture.Doc
	if err := json.Unmarshal(fixture.SignFactorReceipt(stmt, "k_p1", appr1, 1, proofDoc("otp", []byte("000000"))), &d); err != nil {
		t.Fatal(err)
	}
	assertion := fmt.Sprint(d["webauthn"])
	start := time.Now()
	guesses, found := 0, ""
	for i := 730000; i < 733000 && found == ""; i++ { // a slice of the 10^6 codes, to keep the test short
		guess := fmt.Sprintf("%06d", i)
		d["factors"] = []fixture.Doc{proofDoc("otp", []byte(guess))}
		if fmt.Sprint(d["webauthn"]) != assertion {
			t.Fatal("the assertion changed")
		}
		_, err := w.v.Verify(marshal(d), otpWant(w, check), w.m, w.now)
		guesses++
		switch {
		case err == nil:
			found = guess
		case !fault.Is(err, approvals.ErrFactor):
			t.Fatalf("guess %s: %v", guess, err)
		}
	}
	per := time.Since(start) / time.Duration(guesses)
	if found != code || calls != guesses {
		t.Fatalf("found %q after %d guesses and %d calls of Check", found, guesses, calls)
	}
	t.Logf("one signature, %d proofs tried, Check called %d times, code found; %v per guess, so all 10^6 codes take %v on one core (MaxTTL is 5 to 15 minutes)",
		guesses, calls, per, per*1_000_000)
}

func wantFactor(t *testing.T, err error) {
	t.Helper()
	if !fault.Is(err, approvals.ErrFactor) {
		t.Fatalf("error = %v, want ErrFactor type=otp", err)
	}
	if !strings.HasSuffix(err.Error(), " type=otp") {
		t.Errorf("error = %q, want it to end with the pair type=otp", err)
	}
}

func TestVerify_FactorCheckRefusal(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	secret := "code 482913 and the proof text"
	proof := otpProof(w.challenge(t), "otp", "k_p1")
	_, err := w.v.Verify(w.factorReceipt(t, "k_p1", appr1, proof), otpWant(w, func(approvals.FactorInput) error { return errors.New(secret) }), w.m, w.now)
	wantFactor(t, err)
	for _, text := range []string{err.Error(), strings.TrimSpace(strings.Join(metadataValues(err), " "))} {
		if strings.Contains(text, "482913") || strings.Contains(text, "proof text") {
			t.Errorf("the fault %q holds the Check's own error", text)
		}
	}
	if errors.Unwrap(err) != nil && strings.Contains(errors.Unwrap(err).Error(), "482913") {
		t.Error("the fault wraps the Check's error")
	}
}

func metadataValues(err error) []string {
	var out []string
	for k, v := range fault.MetadataOf(err) {
		out = append(out, k, v)
	}
	return out
}

// Check runs for an approval that is otherwise valid, and for nothing else: the caller's code never
// runs for a sender's junk.
func TestVerify_FactorCheckRunsLast(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	proof := otpProof(w.challenge(t), "otp", "k_p1")
	stmt, _ := w.stmt.Bytes()
	cases := []struct {
		name    string
		receipt []byte
		want    func() approvals.Expected
		now     time.Time
	}{
		{"unknown key", w.factorReceipt(t, "k_nobody", appr1, proof), nil, w.now},
		{"bad signature", fixture.SignFactorReceipt(stmt, "k_p1", hostCred, 1, proofDoc("otp", proof)), nil, w.now},
		{"a mismatch", w.factorReceipt(t, "k_p1", appr1, proof), func() approvals.Expected { e := w.want(); e.Host = "host_02"; return e }, w.now},
		{"an expired statement", w.factorReceipt(t, "k_p1", appr1, proof), nil, w.stmt.ExpiresAt},
	}
	for _, c := range cases {
		calls := 0
		want := otpWant(w, func(approvals.FactorInput) error { calls++; return nil })
		if c.want != nil {
			want.Host = c.want().Host
		}
		_, err := w.v.Verify(c.receipt, want, w.m, c.now)
		if err == nil {
			t.Errorf("%s: accepted", c.name)
		}
		if calls != 0 {
			t.Errorf("%s: Check was called %d times, want 0", c.name, calls)
		}
	}
}

func TestVerify_FactorCallBugs(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	ok := func(approvals.FactorInput) error { return nil }
	tests := []struct {
		name    string
		factors []approvals.FactorCheck
	}{
		{"a nil Check", []approvals.FactorCheck{{Type: approvals.FactorOTP}}},
		{"an unknown type", []approvals.FactorCheck{{Type: "sms", Check: ok}}},
		{"the same type twice", []approvals.FactorCheck{{Type: "otp", Check: ok}, {Type: "otp", Check: ok}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			want.Factors = tt.factors
			// Before the receipt is read: garbage gives the same call bug.
			_, err := w.v.Verify([]byte("garbage"), want, w.m, w.now)
			wantCallBug(t, err, "want.Factors")
		})
	}
}

// The proofs are outside the passkey's signature: changing one keeps the signature valid and
// reaches Check with the new bytes. It is the check that binds a proof.
func TestVerify_AProofIsNotSignedByThePasskey(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	var d fixture.Doc
	if err := json.Unmarshal(w.factorReceipt(t, "k_p1", appr1, []byte("first proof")), &d); err != nil {
		t.Fatal(err)
	}
	d["factors"].([]any)[0].(map[string]any)["proof"] = b64([]byte("second proof"))
	var seen string
	_, err := w.v.Verify(marshal(d), otpWant(w, func(in approvals.FactorInput) error { seen = string(in.Proof); return nil }), w.m, w.now)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if seen != "second proof" {
		t.Errorf("Check saw %q, want the changed proof", seen)
	}
}

func TestVerify_V1ReceiptsUnchanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if a.Factors != nil {
		t.Errorf("Approval.Factors = %v, want nil for a v1 statement", a.Factors)
	}
}

// R2-1: Verify judges want.Factors once, at step 1, and uses that snapshot for the rest of the
// call: a Check that edits the caller's slice, through the slice or through a second alias of its
// array, changes neither this result nor what Approval holds. (With one known type the Check is
// looked up before it runs, so this holds before and after the snapshot; it pins the rule for the
// second type.)
func TestVerify_UsesTheFactorDeclarationAsItWasWhenCalled(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	proof := otpProof(w.challenge(t), "otp", "k_p1")
	receipt := w.factorReceipt(t, "k_p1", appr1, proof)
	for name, verdict := range map[string]error{"accepting": nil, "refusing": errors.New("no")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			declared := make([]approvals.FactorCheck, 1, 4)
			alias := declared[:1:1]
			calls := 0
			declared[0] = approvals.FactorCheck{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error {
				calls++
				declared[0].Check = nil
				alias[0].Type = "sms"
				declared[0] = approvals.FactorCheck{Type: "sms"}
				return verdict
			}}
			want := w.want()
			want.Factors = declared
			a, err := w.v.Verify(receipt, want, w.m, w.now)
			if calls != 1 {
				t.Fatalf("Check ran %d times, want once", calls)
			}
			if verdict != nil {
				wantFactor(t, err)
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want accepted", err)
			}
			if !slices.Equal(a.Factors, []string{"otp"}) || !slices.Equal(a.Statement.Factors, []string{"otp"}) {
				t.Errorf("Approval.Factors = %v and Statement.Factors = %v, want [otp] for both", a.Factors, a.Statement.Factors)
			}
			// The caller's slice was really edited, so the declaration is now a call bug.
			_, err = w.v.Verify(receipt, want, w.m, w.now)
			wantCallBug(t, err, "want.Factors")
		})
	}
}

func TestParseReceipt_FactorsAreReadAfterWebAuthn(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	var d fixture.Doc
	if err := json.Unmarshal(w.factorReceipt(t, "k_p1", appr1, []byte("proof")), &d); err != nil {
		t.Fatal(err)
	}
	// Two decoded bytes: a signature of the wrong length. The receipt's own factors are invalid too.
	d["webauthn"].(map[string]any)["signature"] = "AA"
	d["factors"] = []any{}
	_, err := approvals.ParseReceipt(marshal(d))
	wantMalformed(t, err, "webauthn", "Wrong length")
}

// R2-4: the parse order, one first reason per position. Every row breaks two members, the one named
// first and one that comes later in the order: the earlier one is the reason given.
func TestParseReceipt_FirstReasonWins(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	good := w.factorReceipt(t, "k_p1", appr1, []byte("proof"))
	doc := func(t *testing.T) fixture.Doc {
		var d fixture.Doc
		if err := json.Unmarshal(good, &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	stmtOf := func(d fixture.Doc) map[string]any { return d["statement"].(map[string]any) }
	assertionOf := func(d fixture.Doc) map[string]any { return d["webauthn"].(map[string]any) }
	badFactors := func(d fixture.Doc) { stmtOf(d)["factors"] = []any{} }
	tests := []struct {
		name       string
		mutate     func(d fixture.Doc)
		wantPart   string
		wantReason string
	}{
		{"an unknown receipt member before the key ID", func(d fixture.Doc) {
			d["x"] = 1
			d["keyId"] = 1
		}, "receipt", "Unknown member"},
		{"a missing receipt member before the receipt's factors", func(d fixture.Doc) {
			delete(d, "keyId")
			d["factors"] = []any{}
		}, "receipt", "Missing member"},
		{"the key ID before the statement", func(d fixture.Doc) {
			d["keyId"] = 1
			badFactors(d)
		}, "receipt", "Not a string"},
		{"the statement's members before its factors", func(d fixture.Doc) {
			badFactors(d)
			delete(stmtOf(d), "host")
		}, "statement", "Missing member"},
		{"an unknown statement member before its factors", func(d fixture.Doc) {
			badFactors(d)
			stmtOf(d)["x"] = 1
		}, "statement", "Unknown member"},
		{"the statement's factors before its text members", func(d fixture.Doc) {
			badFactors(d)
			stmtOf(d)["capability"] = 1
		}, "statement", "Invalid factors"},
		{"the statement's factors before the suite agreement", func(d fixture.Doc) {
			stmtOf(d)["factors"] = []any{"sms"}
			stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256
		}, "statement", "Invalid factors"},
		{"the statement's factors before its type", func(d fixture.Doc) {
			badFactors(d)
			stmtOf(d)["type"] = "other"
		}, "statement", "Invalid factors"},
		{"the text members before the suite agreement", func(d fixture.Doc) {
			stmtOf(d)["host"] = 1
			stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256
		}, "statement", "Not a string"},
		{"the suite agreement before the statement's type", func(d fixture.Doc) {
			stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256
			stmtOf(d)["type"] = "other"
		}, "statement", "Suite and factors disagree"},
		{"the suite agreement before the hashes", func(d fixture.Doc) {
			delete(stmtOf(d), "factors")
			stmtOf(d)["argsHash"] = "AA"
		}, "statement", "Suite and factors disagree"},
		{"the statement's type before its hashes", func(d fixture.Doc) {
			stmtOf(d)["type"] = "other"
			stmtOf(d)["argsHash"] = "AA"
		}, "statement", "Wrong type"},
		{"the statement before the assertion", func(d fixture.Doc) {
			stmtOf(d)["type"] = "other"
			assertionOf(d)["signature"] = "AA"
		}, "statement", "Wrong type"},
		{"the statement's factors before the assertion", func(d fixture.Doc) {
			badFactors(d)
			assertionOf(d)["signature"] = "AA"
		}, "statement", "Invalid factors"},
		{"the assertion before the receipt's factors", func(d fixture.Doc) {
			assertionOf(d)["signature"] = "AA"
			d["factors"] = []any{}
		}, "webauthn", "Wrong length"},
		{"the receipt's factors before their agreement with the statement", func(d fixture.Doc) {
			d["factors"] = []any{proofDoc("otp", []byte("p")), proofDoc("sms", []byte("p"))}
		}, "receipt", "Invalid factors"},
		{"the receipt's factors before their agreement, when there is none to agree with", func(d fixture.Doc) {
			delete(stmtOf(d), "factors")
			stmtOf(d)["suite"] = approvals.SuiteWebAuthnES256
			d["factors"] = []any{}
		}, "receipt", "Invalid factors"},
		{"two proofs against one type", func(d fixture.Doc) {
			d["factors"] = []any{proofDoc("otp", []byte("p")), proofDoc("otp", []byte("p"))}
		}, "receipt", "Factors disagree"},
		// The orders inside a step, which the doc lists for the TypeScript twin (re-check R2F-1).
		{"an unknown receipt member before a missing one", func(d fixture.Doc) {
			d["x"] = 1
			delete(d, "keyId")
		}, "receipt", "Unknown member"},
		{"an invalid key ID before the statement", func(d fixture.Doc) {
			d["keyId"] = ""
			stmtOf(d)["type"] = "other"
		}, "receipt", "Invalid key ID"},
		{"capability before suite among the text members", func(d fixture.Doc) {
			stmtOf(d)["capability"] = 1
			stmtOf(d)["suite"] = ""
		}, "statement", "Not a string"},
		{"argsHash before evidenceHash", func(d fixture.Doc) {
			stmtOf(d)["argsHash"] = "AA"
			stmtOf(d)["evidenceHash"] = b64(make([]byte, 32))
		}, "statement", "Wrong length"},
		{"evidenceHash before nonce", func(d fixture.Doc) {
			stmtOf(d)["evidenceHash"] = "AA"
			stmtOf(d)["nonce"] = "!"
		}, "statement", "Wrong length"},
		{"nonce before issuedAt", func(d fixture.Doc) {
			stmtOf(d)["nonce"] = "AA"
			stmtOf(d)["issuedAt"] = "x"
		}, "statement", "Wrong length"},
		{"issuedAt before expiresAt", func(d fixture.Doc) {
			stmtOf(d)["issuedAt"] = -1
			stmtOf(d)["expiresAt"] = "x"
		}, "statement", "Time out of range"},
		{"authenticatorData before signature", func(d fixture.Doc) {
			assertionOf(d)["authenticatorData"] = "AA"
			assertionOf(d)["signature"] = "!"
		}, "webauthn", "Wrong length"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := doc(t)
			tt.mutate(d)
			_, err := approvals.ParseReceipt(marshal(d))
			wantMalformed(t, err, tt.wantPart, tt.wantReason)
		})
	}
}

// The blind tester's ambiguities (round 2), as the code settles them: the factor rules decide a
// proof's refusal before the general base64url rule.
func TestParseReceipt_ProofRulesTakePrecedence(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	var base fixture.Doc
	if err := json.Unmarshal(w.factorReceipt(t, "k_p1", appr1, []byte("proof")), &base); err != nil {
		t.Fatal(err)
	}
	for name, give := range map[string]fixture.Doc{
		"not canonical base64url (padded)":       {"proof": "cHJvb2Y=", "type": "otp"},
		"not canonical base64url (stray bits)":   {"proof": "cHJvb2Z", "type": "otp"},
		"not canonical base64url (std alphabet)": {"proof": "+/+/", "type": "otp"},
		"over 1024 bytes":                        proofDoc("otp", make([]byte, 1025)),
		"an unknown type":                        proofDoc("sms", []byte("proof")),
		"a type that is not text":                {"proof": b64([]byte("proof")), "type": 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := fixture.Doc{}
			for k, v := range base {
				d[k] = v
			}
			d["factors"] = []any{give}
			_, err := approvals.ParseReceipt(marshal(d))
			wantMalformed(t, err, "receipt", "Invalid factors")
		})
	}
}
