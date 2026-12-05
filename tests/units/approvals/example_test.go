package approvals_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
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
		Host:       "host_01",
		Proposal:   "p_123",
		Capability: "crm.contacts.update",
		Args:       args,
		Evidence:   evidence,
		JobVersion: "7",
	}, trust, issued.Add(10*time.Second))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("approved by", approval.KeyID)

	// Before acting, Host records the nonce and the counter, atomically with the decision to act (two
	// maps stand for the database transaction), and refuses a nonce it has already seen and a count
	// that does not grow. The counter is compared with the count stored for the key, and the new
	// count is stored beside the nonce: with nothing stored, CheckCounter accepts every count.
	used := map[string]time.Time{}
	counts := map[string]uint32{}
	record := func(a approvals.Approval) error {
		if _, seen := used[string(a.Nonce)]; seen {
			return fault.New(approvals.ErrReplay)
		}
		stored, known := counts[a.KeyID]
		if err := approvals.CheckCounter(stored, known, a.SignCount); err != nil {
			return err
		}
		used[string(a.Nonce)] = a.NonceRetention
		counts[a.KeyID] = a.SignCount
		return nil
	}
	fmt.Println("first use:", record(approval))
	fmt.Println("second use:", record(approval))

	// A receipt for other arguments is refused.
	_, err = verifier.Verify(receipt, approvals.Expected{
		Host:       "host_01",
		Proposal:   "p_123",
		Capability: "crm.contacts.update",
		Args:       []byte(`{"contactId":"c_42","patch":{"name":"Eve"}}`),
		Evidence:   evidence,
		JobVersion: "7",
	}, trust, issued.Add(10*time.Second))
	fmt.Println(err)
	// Output:
	// challenge bytes: 32
	// approved by k_p1
	// first use: <nil>
	// second use: 91912 The approval was already used
	// 91903 The approval is for another action field=argsHash
}

// The example is what gets copied, so its counter check must be one: with nothing stored, CheckCounter
// accepts every count (known false), and an example that never stores the count never refuses a clone
// that counts backwards. Both the example here and the one in doc.go keep the count and compare with
// it (security review S2-6).
func TestExample_TheCounterCheckUsesAStoredCount(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"example_test.go", "../../../approvals/doc.go"} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(src)
		// In this file only the example itself counts: the needles below are in the test.
		if _, after, ok := strings.Cut(text, "func Example() {"); ok {
			text, _, _ = strings.Cut(after, "// Output:")
		}
		if strings.Contains(text, "CheckCounter(0, false,") {
			t.Errorf("%s calls CheckCounter(0, false, ...), which accepts every count", path)
		}
		for _, want := range []string{"counts := map[string]uint32{}", "stored, known := counts[a.KeyID]", "CheckCounter(stored, known, a.SignCount)", "counts[a.KeyID] = a.SignCount"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s does not contain %q", path, want)
			}
		}
	}
	// What the example's lines do: the count is stored beside the nonce, and a lower one is refused.
	counts := map[string]uint32{}
	check := func(count uint32) error {
		stored, known := counts["k_p1"]
		if err := approvals.CheckCounter(stored, known, count); err != nil {
			return err
		}
		counts["k_p1"] = count
		return nil
	}
	for _, count := range []uint32{41, 42} {
		if err := check(count); err != nil {
			t.Fatalf("count %d: %v", count, err)
		}
	}
	if err := check(40); !fault.Is(err, approvals.ErrCounter) {
		t.Fatalf("a count that goes back: error = %v, want ErrCounter", err)
	}
}
