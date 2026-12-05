package approvals_test

import (
	"crypto/ecdsa"
	"encoding/json"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

const (
	deployment = "mejia-prod"
	hostID     = "host_01"
)

// Test keys, never use elsewhere (see internal/authn): the administrators, the approvers and the
// machine's own credential.
var (
	adm1     = authn.Key(0) // k_a1, admin
	adm2     = authn.Key(1) // k_a2, admin
	adm3     = authn.Key(2) // k_a3, admin
	appr1    = authn.Key(3) // k_p1, approve
	oldKey   = authn.Key(4) // k_old, approve, revoked
	appr2    = authn.Key(5) // k_p2, approve
	adm4     = authn.Key(6) // k_a4, admin
	hostCred = authn.Key(7) // Host's own key: never in a manifest
)

// world is a verifier, its trusted genesis manifest and a valid statement over fixed inputs.
type world struct {
	v        *approvals.Verifier
	cfg      approvals.Config
	m        *approvals.Manifest
	body     []byte
	stmt     approvals.Statement
	args     []byte
	evidence []byte
	now      time.Time
}

func genesisKeys() []fixture.Doc {
	return []fixture.Doc{
		fixture.KeyEntry("k_a1", adm1, "active", "admin"),
		fixture.KeyEntry("k_a2", adm2, "active", "admin"),
		fixture.KeyEntry("k_a3", adm3, "active", "admin"),
		fixture.KeyEntry("k_p1", appr1, "active", "approve"),
		fixture.KeyEntry("k_old", oldKey, "revoked", "approve"),
		fixture.KeyEntry("k_p2", appr2, "active", "approve"),
		fixture.KeyEntry("k_a4", adm4, "active", "admin"),
	}
}

func newWorld(t testing.TB, mods ...func(*approvals.Config)) *world {
	t.Helper()
	return newWorldIssued(t, fixture.ManifestIssuedAt, mods...)
}

// newWorldIssued is newWorld with a genesis whose issuedAt is the given Unix time.
func newWorldIssued(t testing.TB, issuedAt int64, mods ...func(*approvals.Config)) *world {
	t.Helper()
	gdoc := fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...)
	gdoc["issuedAt"] = issuedAt
	body := fixture.Canonical(gdoc)
	digest := fixture.BodyDigest(body)
	cfg := approvals.Config{
		Deployment:    deployment,
		RPID:          fixture.RPID,
		Origins:       []string{fixture.Origin},
		GenesisDigest: b64(digest[:]),
	}
	for _, mod := range mods {
		mod(&cfg)
	}
	v, err := approvals.NewVerifier(cfg)
	if err != nil {
		t.Fatalf("NewVerifier error = %v", err)
	}
	m, err := v.OpenGenesis(fixture.Envelope(body, fixture.Signer{ID: "k_a1", Key: adm1}, fixture.Signer{ID: "k_a2", Key: adm2}))
	if err != nil {
		t.Fatalf("OpenGenesis error = %v", err)
	}
	args := []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`)
	evidence := []byte("evidence")
	argsHash, err := approvals.ArgsHash(args)
	if err != nil {
		t.Fatal(err)
	}
	return &world{
		v: v, cfg: cfg, m: m, body: body, args: args, evidence: evidence,
		stmt: approvals.Statement{
			Suite:        approvals.SuiteWebAuthnES256,
			Deployment:   deployment,
			Host:         hostID,
			Proposal:     "p_123",
			Capability:   "crm.contacts.update",
			ArgsHash:     argsHash,
			EvidenceHash: approvals.EvidenceHash(evidence),
			JobVersion:   "7",
			Nonce:        []byte("0123456789abcdef"),
			IssuedAt:     testIssuedAt,
			ExpiresAt:    testIssuedAt.Add(2 * time.Minute),
		},
		now: testIssuedAt.Add(10 * time.Second),
	}
}

func (w *world) want() approvals.Expected {
	return approvals.Expected{
		Host: hostID, Proposal: "p_123", Capability: "crm.contacts.update",
		Args: w.args, EvidenceHash: approvals.EvidenceHash(w.evidence), JobVersion: "7",
	}
}

// stmtDoc is the statement's canonical document as a Doc, to change one member.
func (w *world) stmtDoc(t testing.TB) fixture.Doc {
	t.Helper()
	b, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	var d fixture.Doc
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// receiptFor signs a statement document with key and wraps it under keyID.
func receiptFor(doc fixture.Doc, keyID string, key *ecdsa.PrivateKey) []byte {
	return fixture.SignReceipt(fixture.Canonical(doc), keyID, key, 1)
}

// receipt is the valid receipt of the world's statement, signed by approver k_p1.
func (w *world) receipt(t testing.TB) []byte {
	t.Helper()
	return receiptFor(w.stmtDoc(t), "k_p1", appr1)
}
