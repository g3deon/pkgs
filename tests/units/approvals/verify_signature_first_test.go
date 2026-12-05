package approvals_test

import (
	"bytes"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// DEVOPS-564 (M-1): Verify checks the key and the signature before it compares the statement with
// want, so a sender without an approver's passkey never learns which field of a guessed action is
// wrong. (M-2): the evidence is bytes Verify hashes itself, and Approval.Args is what was verified.

// junkReceipt is the world's statement under keyID with an assertion that fails whatever the key:
// authenticator data that names another RP ID, client data that is not JSON.
func (w *world) junkReceipt(t testing.TB, keyID string) []byte {
	t.Helper()
	stmt, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return fixture.ReceiptJSON(stmt, keyID, assertWith(appr1, authn.AuthData("x", 0, 0), []byte("{}")))
}

// forgedReceipt is the world's statement under k_p1 with client data and authenticator data that
// are valid but a signature by Host's own key, which the manifest does not list.
func (w *world) forgedReceipt(t testing.TB) []byte {
	t.Helper()
	stmt, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	ad := authn.AuthData(fixture.RPID, authn.UP|authn.UV, 1)
	cd := authn.ClientData("webauthn.get", fixture.StatementChallenge(stmt), fixture.Origin, "")
	return fixture.ReceiptJSON(stmt, "k_p1", assertWith(hostCred, ad, cd))
}

// A receipt whose key cannot sign approvals is refused for the key whatever else is wrong with it.
func TestVerify_KeyBeforeTheStatementIsCompared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	t.Run("unknown key, another host", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Host = "host_02"
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_nobody", appr1), want, w.m, w.now)
		wantUnknownKey(t, err, "k_nobody")
	})
	t.Run("revoked key, other arguments", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Args = []byte(`{"contactId":"c_43"}`)
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_old", oldKey), want, w.m, w.now)
		wantKeyFault(t, err, approvals.ErrKeyRevoked, "k_old")
	})
	t.Run("administrator key, another proposal", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Proposal = "p_999"
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_a1", adm1), want, w.m, w.now)
		wantKeyFault(t, err, approvals.ErrKeyNotAllowed, "k_a1")
	})
}

// A listed approver whose assertion is not valid is refused for the assertion whatever the statement
// says: a junk assertion is ErrAssertion, a valid-looking one signed by another key is ErrSignature.
func TestVerify_SignatureBeforeTheStatementIsCompared(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	want := w.want()
	want.Args = []byte(`{"contactId":"c_43"}`) // would be ErrMismatch argsHash
	_, err := w.v.Verify(w.junkReceipt(t, "k_p1"), want, w.m, w.now)
	if !fault.Is(err, approvals.ErrAssertion) {
		t.Errorf("junk assertion: error = %v, want ErrAssertion", err)
	}
	_, err = w.v.Verify(w.forgedReceipt(t), want, w.m, w.now)
	wantKeyFault(t, err, approvals.ErrSignature, "k_p1")
}

// The property in one test: for a receipt whose assertion is not valid, the fault is the same
// whether each field of want equals the statement's or not, so a sender cannot use Verify to confirm
// the arguments or the evidence of a pending action.
func TestVerify_NoFieldOracleWithoutASignature(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	mutations := []struct {
		name   string
		mutate func(*approvals.Expected)
	}{
		{"host", func(e *approvals.Expected) { e.Host = "host_02" }},
		{"proposal", func(e *approvals.Expected) { e.Proposal = "p_124" }},
		{"capability", func(e *approvals.Expected) { e.Capability = "crm.contacts.delete" }},
		{"jobVersion", func(e *approvals.Expected) { e.JobVersion = "8" }},
		{"args", func(e *approvals.Expected) { e.Args = []byte(`{"contactId":"c_43"}`) }},
		{"evidence", func(e *approvals.Expected) { e.Evidence = []byte("other evidence") }},
		{"nonce", func(e *approvals.Expected) { attaBind(w, e, []byte("fedcba9876543210")) }},
		{"issuedAt", func(e *approvals.Expected) {
			attaBind(w, e, w.stmt.Nonce)
			e.IssuedAt = e.IssuedAt.Add(30 * 24 * time.Hour)
		}},
		{"expiresAt", func(e *approvals.Expected) {
			attaBind(w, e, w.stmt.Nonce)
			e.ExpiresAt = e.ExpiresAt.Add(time.Minute)
		}},
	}
	receipts := map[string][]byte{
		"junk assertion": w.junkReceipt(t, "k_p1"),
		"forged":         w.forgedReceipt(t),
	}
	for name, receipt := range receipts {
		for _, now := range []time.Time{w.now, w.stmt.ExpiresAt.Add(time.Hour)} {
			_, base := w.v.Verify(receipt, w.want(), w.m, now)
			if base == nil {
				t.Fatalf("%s: the baseline receipt verified", name)
			}
			for _, m := range mutations {
				want := w.want()
				m.mutate(&want)
				_, err := w.v.Verify(receipt, want, w.m, now)
				if err == nil || err.Error() != base.Error() {
					t.Errorf("%s, changing %s: error = %v, want the same as the baseline, %v", name, m.name, err, base)
				}
			}
		}
	}
}

func TestVerify_EvidenceIsHashedByVerify(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if _, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now); err != nil {
		t.Fatalf("the evidence the statement hashes: error = %v", err)
	}
	other := w.want()
	other.Evidence = []byte("other evidence")
	_, err := w.v.Verify(w.receipt(t), other, w.m, w.now)
	wantMismatch(t, err, "evidenceHash")
	// The hash copied out of the statement is not the evidence: the copy hazard is closed.
	copied := w.want()
	copied.Evidence = w.stmt.EvidenceHash[:]
	_, err = w.v.Verify(w.receipt(t), copied, w.m, w.now)
	wantMismatch(t, err, "evidenceHash")
}

func TestVerify_NilEvidenceIsACallBug(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	want := w.want()
	want.Evidence = nil
	for name, receipt := range map[string][]byte{"valid receipt": w.receipt(t), "garbage": []byte("garbage")} {
		_, err := w.v.Verify(receipt, want, w.m, w.now)
		wantCallBug(t, err, "want.Evidence")
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVerify_EmptyEvidenceIsEvidence(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.stmt.EvidenceHash = approvals.EvidenceHash(nil)
	want := w.want()
	want.Evidence = []byte{}
	if _, err := w.v.Verify(w.receipt(t), want, w.m, w.now); err != nil {
		t.Errorf("empty non-nil evidence against a statement over no evidence: error = %v", err)
	}
	want.Evidence = []byte("evidence")
	_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
	wantMismatch(t, err, "evidenceHash")
}

// Approval.Args is the canonical form of want.Args in a slice of its own, and what jcs.Decode reads
// from it is what it reads from want.Args.
func TestVerify_ApprovalArgsAreTheCanonicalArguments(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	args := []byte(" {\n \"b\": 1,\t\"a\": 2 } ")
	hash, err := approvals.ArgsHash(args)
	if err != nil {
		t.Fatal(err)
	}
	w.stmt.ArgsHash = hash
	want := w.want()
	want.Args = args
	a, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if got, wantArgs := string(a.Args), `{"a":2,"b":1}`; got != wantArgs {
		t.Fatalf("Approval.Args = %q, want %q", got, wantArgs)
	}
	type pair struct {
		A int `json:"a"`
		B int `json:"b"`
	}
	var fromApproval, fromWant pair
	if err := jcs.Decode(a.Args, 1<<10, &fromApproval); err != nil {
		t.Fatal(err)
	}
	if err := jcs.Decode(args, 1<<10, &fromWant); err != nil {
		t.Fatal(err)
	}
	if fromApproval != fromWant || fromApproval.A != 2 || fromApproval.B != 1 {
		t.Errorf("Decode(Approval.Args) = %+v, Decode(want.Args) = %+v", fromApproval, fromWant)
	}
	// A slice of its own: editing want.Args afterwards, or Approval.Args, changes neither.
	for i := range args {
		args[i] = 'x'
	}
	if string(a.Args) != `{"a":2,"b":1}` {
		t.Errorf("Approval.Args = %q after want.Args was overwritten", a.Args)
	}
	a2, err := w.v.Verify(w.receipt(t), w.want0(t, []byte(`{"b":1,"a":2}`)), w.m, w.now)
	if err != nil {
		t.Fatal(err)
	}
	a2.Args[0] ^= 0xff
	if bytes.Equal(a2.Args, a.Args) {
		t.Error("editing one Approval.Args changed another")
	}
}

// want0 is the world's want with other arguments.
func (w *world) want0(t testing.TB, args []byte) approvals.Expected {
	t.Helper()
	want := w.want()
	want.Args = args
	return want
}
