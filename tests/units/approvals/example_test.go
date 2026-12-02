package approvals_test

import (
	"fmt"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// installation is what Host has when it starts: its settings, with the digest of the genesis manifest
// pinned out of band, and the genesis manifest itself, signed by two administrators' passkeys.
func installation() (approvals.Config, []byte) {
	body := fixture.Canonical(fixture.BodyDoc("mejia-prod", 1, "", 2, genesisKeys()...))
	digest := fixture.BodyDigest(body)
	cfg := approvals.Config{
		Deployment:    "mejia-prod",
		RPID:          fixture.RPID,
		Origins:       []string{fixture.Origin},
		GenesisDigest: b64(digest[:]),
	}
	return cfg, fixture.Envelope(body, sign12...)
}

// personApproves stands for the app's passkey ceremony: the person's authenticator signs the
// challenge, and the app wraps the result in a receipt.
func personApproves(stmt approvals.Statement, challenge []byte) []byte {
	statement, _ := stmt.Bytes()
	assertion := authn.Standard(appr1, fixture.RPID, fixture.Origin, challenge, authn.UP|authn.UV, 1)
	return fixture.ReceiptJSON(statement, "k_p1", assertion)
}

func Example() {
	// Host starts with the settings of its deployment and opens the genesis manifest it pinned.
	cfg, genesis := installation()
	verifier, err := approvals.NewVerifier(cfg)
	if err != nil {
		fmt.Println(err)
		return
	}
	trust, err := verifier.OpenGenesis(genesis)
	if err != nil {
		fmt.Println(err)
		return
	}

	// Atta issues a statement for one exact action and its one-use challenge.
	args := []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`)
	evidence := []byte("the customer's request, as received")
	argsHash, err := approvals.ArgsHash(args)
	if err != nil {
		fmt.Println(err)
		return
	}
	issued := time.Unix(1764699880, 0)
	stmt := approvals.Statement{
		Suite:        approvals.SuiteWebAuthnES256,
		Deployment:   "mejia-prod",
		Host:         "host_01",
		Proposal:     "p_123",
		Capability:   "crm.contacts.update",
		ArgsHash:     argsHash,
		EvidenceHash: approvals.EvidenceHash(evidence),
		JobVersion:   "7",
		Nonce:        []byte("0123456789abcdef"), // 16 to 64 random bytes in practice
		IssuedAt:     issued,
		ExpiresAt:    issued.Add(2 * time.Minute),
	}
	challenge, err := stmt.Challenge()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("challenge bytes:", len(challenge))

	// The person approves with a passkey: the app runs the ceremony over the challenge.
	receipt := personApproves(stmt, challenge)

	// Host verifies the receipt against what it is about to execute, never against its own claims.
	approval, err := verifier.Verify(receipt, approvals.Expected{
		Host:         "host_01",
		Proposal:     "p_123",
		Capability:   "crm.contacts.update",
		Args:         args,
		EvidenceHash: approvals.EvidenceHash(evidence),
		JobVersion:   "7",
	}, trust, issued.Add(10*time.Second))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("approved by", approval.KeyID)

	// Before acting, Host records the nonce and the counter, atomically with the decision to act (a
	// map stands for the database transaction), and refuses a nonce it has already seen.
	used := map[string]time.Time{}
	record := func(a approvals.Approval) error {
		if _, seen := used[string(a.Nonce)]; seen {
			return fault.New(approvals.ErrReplay)
		}
		if err := approvals.CheckCounter(0, false, a.SignCount); err != nil {
			return err
		}
		used[string(a.Nonce)] = a.NonceRetention
		return nil
	}
	fmt.Println("first use:", record(approval))
	fmt.Println("second use:", record(approval))

	// A receipt for other arguments is refused.
	_, err = verifier.Verify(receipt, approvals.Expected{
		Host:         "host_01",
		Proposal:     "p_123",
		Capability:   "crm.contacts.update",
		Args:         []byte(`{"contactId":"c_42","patch":{"name":"Eve"}}`),
		EvidenceHash: approvals.EvidenceHash(evidence),
		JobVersion:   "7",
	}, trust, issued.Add(10*time.Second))
	fmt.Println(err)
	// Output:
	// challenge bytes: 32
	// approved by k_p1
	// first use: <nil>
	// second use: 91912 The approval was already used
	// 91903 The approval is for another action field=argsHash
}
