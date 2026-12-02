// Package approvals verifies that a person approved an action: a WebAuthn assertion (ES256, a
// passkey) over the SHA-256 of a canonical statement that names this deployment, this Host, this
// proposal, this capability, these exact arguments, this evidence and this job version, within a
// short lifetime. It also verifies the signed, versioned manifest that says which keys are trusted.
// Atta, which issues the statement, and Host, which executes, both call it; it has no state, does no
// I/O and signs nothing: the person's passkey signs, in the app's WebAuthn ceremony.
//
// WARNING: this is hand-written cryptographic protocol code. It uses only the standard library's
// primitives (crypto/ecdsa, crypto/sha256, crypto/subtle), but the protocol around them, what is
// signed, how it is encoded, what is checked and in what order, is ours, and that is where such code
// fails. It must be reviewed by a security reviewer against the checklist in the design
// (docs/superpowers/specs/2026-12-02-approvals-design.md, "Security review") before it protects
// anything, and any change to it after that review needs the same review again.
//
// # Layout
//
// Three packages in one module: package jcs is the strict JSON reader, the RFC 8785 canonical form
// (integers only) and the strict decoder an executor uses; package webauthn verifies one assertion;
// this package has the statement, the receipt, Verify, CheckCounter and the manifest.
//
// # The statement
//
// Statement.Bytes is the statement's canonical JSON and Statement.Challenge is
// SHA-256("g3deon.approvals.v1.approval\x00" || Bytes): deterministic and effect-free, so Atta
// issues it and Host rebuilds it from what it is about to execute. ArgsHash and EvidenceHash have
// their own domain tags, as do the manifest's body digest and challenge, so no digest made for one
// purpose is valid for another. Text fields are 1 to 128 bytes of ASCII 0x21 to 0x7E except quote
// and backslash; byte fields are base64url without padding in its one canonical spelling; times are
// whole Unix seconds.
//
// # Verify and what the caller records
//
// Verify returns an Approval or the first failure of its nine checks (see Verify). Before acting, the
// caller must, atomically with each other and with the decision to act (one database transaction, or
// a set-if-absent on the nonce followed by the counter update): insert Approval.Nonce into its
// consumed-nonce set until Approval.NonceRetention, refusing as ErrReplay when it is already there,
// and run CheckCounter with its stored count for Approval.KeyID and store Approval.SignCount. Replay
// is keyed on the nonce, never on the signature bytes (ECDSA signatures are malleable). Atta and each
// Host keep their own set. The executor decodes the arguments it runs with jcs.Decode, from the
// bytes it gave Verify, so verifier and executor read the same values.
//
// # The manifest
//
// OpenGenesis trusts version 1, whose body digest Config.GenesisDigest pins (set out of band by
// whoever installs Host, never by Atta); Manifest.Next accepts each later version, signed by at
// least the previous manifest's threshold (at least 2) of its active admin keys, with a strictly
// greater version, "previous" naming the previous digest, no key removed, changed or reactivated.
// Host keeps every manifest it accepted and replays them from the genesis at start.
//
// A refusal is ErrManifest whose "reason" pair is one of: "Too long", "Malformed JSON", "Not an
// object", "Missing member", "Unknown member", "Invalid signatures", "Invalid signature encoding",
// "Duplicate signer", "Invalid body encoding", "Malformed body", "Body not canonical", "Wrong type",
// "Wrong deployment", "Invalid version", "Invalid threshold", "Threshold above admins", "Invalid
// keys", "Invalid key ID", "Duplicate key ID", "Invalid algorithm", "Invalid public key", "Duplicate
// public key", "Invalid status", "Invalid uses", "Invalid previous", "Not genesis", "Previous not
// allowed", "Genesis digest mismatch", "Version not greater", "Previous mismatch", "Key removed", "Key
// changed", "Key reactivated", "Signer not admin", "Invalid signature" and "Below threshold"; the
// "version" pair is added once the body's version has been read.
//
// # Faults
//
// Every failure is a fault of module 919, and none carries a signature, a public key, a challenge, a
// nonce, arguments, evidence or the value of a setting; a key ID is named, because the manifest
// publishes it. ErrMalformed has the pairs "part" (json, receipt, statement or webauthn) and
// "reason", one of: "Not an object", "Missing member", "Unknown member", "Not a string", "Not an
// integer", "Invalid text", "Invalid base64url", "Wrong length", "Wrong type", "Time out of range",
// "Lifetime not positive" and "Invalid key ID", or the strict reader's own for part json.
// NewVerifier's ErrInvalidConfig has the pairs "setting" and "reason" ("Required", "Invalid", "Not a
// lowercase DNS name", "Too many", "Invalid origin", "Negative" or "Above the maximum").//
// # Usage
//
// Host opens the manifest it pinned, Atta issues a statement and its challenge, the person's passkey
// signs the challenge in the app, and Host verifies the receipt against what it is about to execute
// and records the nonce before acting. installation stands for Host's settings and genesis manifest
// and personApproves for the app's WebAuthn ceremony; both are in
// tests/units/approvals/example_test.go, which holds this example as a test.
//
//	// Host starts with the settings of its deployment and opens the genesis manifest it pinned.
//	cfg, genesis := installation()
//	verifier, err := approvals.NewVerifier(cfg)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	trust, err := verifier.OpenGenesis(genesis)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//
//	// Atta issues a statement for one exact action and its one-use challenge.
//	args := []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`)
//	evidence := []byte("the customer's request, as received")
//	argsHash, err := approvals.ArgsHash(args)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	issued := time.Unix(1764699880, 0)
//	stmt := approvals.Statement{
//		Suite:        approvals.SuiteWebAuthnES256,
//		Deployment:   "mejia-prod",
//		Host:         "host_01",
//		Proposal:     "p_123",
//		Capability:   "crm.contacts.update",
//		ArgsHash:     argsHash,
//		EvidenceHash: approvals.EvidenceHash(evidence),
//		JobVersion:   "7",
//		Nonce:        []byte("0123456789abcdef"), // 16 to 64 random bytes in practice
//		IssuedAt:     issued,
//		ExpiresAt:    issued.Add(2 * time.Minute),
//	}
//	challenge, err := stmt.Challenge()
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println("challenge bytes:", len(challenge))
//
//	// The person approves with a passkey: the app runs the ceremony over the challenge.
//	receipt := personApproves(stmt, challenge)
//
//	// Host verifies the receipt against what it is about to execute, never against its own claims.
//	approval, err := verifier.Verify(receipt, approvals.Expected{
//		Host:         "host_01",
//		Proposal:     "p_123",
//		Capability:   "crm.contacts.update",
//		Args:         args,
//		EvidenceHash: approvals.EvidenceHash(evidence),
//		JobVersion:   "7",
//	}, trust, issued.Add(10*time.Second))
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println("approved by", approval.KeyID)
//
//	// Before acting, Host records the nonce and the counter, atomically with the decision to act (a
//	// map stands for the database transaction), and refuses a nonce it has already seen.
//	used := map[string]time.Time{}
//	record := func(a approvals.Approval) error {
//		if _, seen := used[string(a.Nonce)]; seen {
//			return fault.New(approvals.ErrReplay)
//		}
//		if err := approvals.CheckCounter(0, false, a.SignCount); err != nil {
//			return err
//		}
//		used[string(a.Nonce)] = a.NonceRetention
//		return nil
//	}
//	fmt.Println("first use:", record(approval))
//	fmt.Println("second use:", record(approval))
//
//	// A receipt for other arguments is refused.
//	_, err = verifier.Verify(receipt, approvals.Expected{
//		Host:         "host_01",
//		Proposal:     "p_123",
//		Capability:   "crm.contacts.update",
//		Args:         []byte(`{"contactId":"c_42","patch":{"name":"Eve"}}`),
//		EvidenceHash: approvals.EvidenceHash(evidence),
//		JobVersion:   "7",
//	}, trust, issued.Add(10*time.Second))
//	fmt.Println(err)
//	// Output:
//	// challenge bytes: 32
//	// approved by k_p1
//	// first use: <nil>
//	// second use: 91912 The approval was already used
//	// 91903 The approval is for another action field=argsHash
package approvals
