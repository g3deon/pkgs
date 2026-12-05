package approvals

import (
	"slices"
	"time"

	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

// Expected is what the caller is about to execute, built from its own records, never from the
// receipt: the verifier compares the receipt's statement with it field by field.
type Expected struct {
	Host         string
	Proposal     string
	Capability   string
	Args         []byte   // the arguments about to be executed, as JSON; empty is ErrInvalidArgs
	EvidenceHash [32]byte // EvidenceHash of the evidence the caller holds; the zero value is ErrInvalidCall (want.EvidenceHash)
	JobVersion   string
	// Nonce, IssuedAt and ExpiresAt are Atta's binding, all set or all unset: Atta sets the nonce and
	// the times it issued, so a statement with the right action but another nonce or other times (a
	// lifetime moved or stretched) is refused as ErrMismatch; Host leaves the three unset (a nil
	// Nonce and zero times). Any partial combination is ErrInvalidCall, argument want.Nonce,
	// want.IssuedAt or want.ExpiresAt, the first unset one in that order, because a nonce bound
	// without the times accepts a statement whose lifetime was moved. The times are compared in whole
	// seconds, as the statement holds them, and the zero time.Time means unset.
	Nonce     []byte
	IssuedAt  time.Time
	ExpiresAt time.Time
}

// partialBinding returns the first of want.Nonce, want.IssuedAt and want.ExpiresAt that is unset
// when another of them is set, or "" when the three are all set or all unset.
func partialBinding(want Expected) string {
	set := [...]bool{want.Nonce != nil, !want.IssuedAt.IsZero(), !want.ExpiresAt.IsZero()}
	names := [...]string{"want.Nonce", "want.IssuedAt", "want.ExpiresAt"}
	if set[0] == set[1] && set[1] == set[2] {
		return ""
	}
	for i, ok := range set {
		if !ok {
			return names[i]
		}
	}
	return ""
}

// Approval is what a verified receipt tells the caller to record before it acts.
type Approval struct {
	KeyID string
	// Nonce must be recorded as used, refusing (ErrReplay) when it already was, until NonceRetention.
	// It is a copy: it does not share its array with Statement.Nonce.
	Nonce []byte
	// SignCount is the new counter, to store for KeyID after CheckCounter accepts it.
	SignCount uint32
	Flags     webauthn.Flags
	Statement Statement
	// NonceRetention is ExpiresAt + ClockSkew: after it no receipt with this nonce can verify, so
	// the record may be dropped. That holds for the verifier's clock as it was: keep the record past
	// NonceRetention by a margin, or refuse every receipt while the clock is behind the highest time
	// it has seen, because a clock that steps back makes a dropped nonce verify again.
	NonceRetention time.Time
}

// Verify says yes only to a receipt signed, with user verification, by a passkey that trust lists as
// active for approvals, over a statement that names this deployment and exactly the action in want,
// within its short lifetime. It has no state and no effects: the caller must, atomically with each
// other and with the decision to act, record Approval.Nonce (refusing a repeat as ErrReplay) and run
// CheckCounter on Approval.SignCount. Replay is keyed on the nonce, never on the signature bytes,
// which ECDSA lets anyone rewrite. The counter update is a compare-and-set (two concurrent receipts
// with one count both pass a read-then-write), and now is the verifier's own clock, never a value
// taken from the request.
//
// The checks run in this order and the first failure is returned:
//
//  1. trust is a Manifest this verifier opened (its deployment and its genesis digest) and want is
//     complete: its Host, Proposal, Capability and JobVersion are set, its EvidenceHash is not the
//     zero value, and its Nonce, IssuedAt and ExpiresAt are all set or all unset, never some
//     (ErrInvalidCall, argument want.<field>, the first unset of the three in that order);
//  2. the trust head's age: its issuedAt no later than now + ClockSkew and now before issuedAt +
//     MaxManifestAge (ErrManifestStale, pairs "reason" and "version"), before the receipt is read, so a
//     stale head refuses every receipt;
//  3. the arguments want.Args are acceptable JSON (ErrInvalidArgs);
//  4. the receipt parses (ErrMalformed);
//  5. its suite is "webauthn-es256" (ErrUnsupportedSuite);
//  6. its statement matches, field by field in this order: deployment, host, proposal, capability,
//     jobVersion, argsHash (recomputed from want.Args), evidenceHash, then nonce, issuedAt and
//     expiresAt, each only when the caller set the binding in want (Atta; want.Nonce non-nil,
//     want.IssuedAt and want.ExpiresAt not the zero time, whole seconds) (ErrMismatch, pair "field");
//  7. the time: expiresAt after issuedAt (else ErrMalformed), issuedAt no later than now + ClockSkew
//     (ErrNotYetValid), now before expiresAt (ErrExpired), a lifetime within MaxTTL (ErrTTLTooLong);
//  8. the key is listed (ErrUnknownKey), active (ErrKeyRevoked) and has the use "approve"
//     (ErrKeyNotAllowed);
//  9. the WebAuthn assertion over the statement's challenge, user verification required
//     (ErrAssertion with "check", or ErrSignature);
//
// 10. the Approval.
func (v *Verifier) Verify(receipt []byte, want Expected, trust *Manifest, now time.Time) (Approval, error) {
	// 1.
	switch {
	case v == nil:
		return Approval{}, fault.New(ErrInvalidCall, "argument", "v")
	case trust == nil || trust.deployment != v.deployment || trust.genesis != v.genesis:
		return Approval{}, fault.New(ErrInvalidCall, "argument", "trust")
	case now.IsZero():
		return Approval{}, fault.New(ErrInvalidCall, "argument", "now")
	case want.Host == "":
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.Host")
	case want.Proposal == "":
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.Proposal")
	case want.Capability == "":
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.Capability")
	case want.JobVersion == "":
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.JobVersion")
	case want.EvidenceHash == [32]byte{}:
		// Not the hash of any evidence: the caller forgot to hash it, and no honest statement carries it.
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.EvidenceHash")
	}
	// Atta's binding is all or none: a nonce bound without the times is the call that let a lifetime
	// moved by 30 days through, so a partial want is a caller bug, like a zero EvidenceHash.
	if arg := partialBinding(want); arg != "" {
		return Approval{}, fault.New(ErrInvalidCall, "argument", arg)
	}
	// 2. Before anything of the receipt is read: a stale head refuses every receipt, malformed or not.
	if err := v.checkHeadAge(trust, now); err != nil {
		return Approval{}, err
	}
	// 3.
	argsHash, err := ArgsHash(want.Args)
	if err != nil {
		return Approval{}, err
	}
	// 4.
	r, err := ParseReceipt(receipt)
	if err != nil {
		return Approval{}, err
	}
	s := r.Statement
	// 5.
	if s.Suite != SuiteWebAuthnES256 {
		return Approval{}, fault.New(ErrUnsupportedSuite)
	}
	// 6. The pair names the field, never the value.
	for _, c := range [...]struct {
		field string
		ok    bool
	}{
		{"deployment", s.Deployment == v.deployment},
		{"host", s.Host == want.Host},
		{"proposal", s.Proposal == want.Proposal},
		{"capability", s.Capability == want.Capability},
		{"jobVersion", s.JobVersion == want.JobVersion},
		{"argsHash", s.ArgsHash == argsHash},
		{"evidenceHash", s.EvidenceHash == want.EvidenceHash},
		{"nonce", want.Nonce == nil || string(s.Nonce) == string(want.Nonce)},
		// The statement holds whole seconds, so those are what is compared.
		{"issuedAt", want.IssuedAt.IsZero() || s.IssuedAt.Unix() == want.IssuedAt.Unix()},
		{"expiresAt", want.ExpiresAt.IsZero() || s.ExpiresAt.Unix() == want.ExpiresAt.Unix()},
	} {
		if !c.ok {
			return Approval{}, fault.New(ErrMismatch, "field", c.field)
		}
	}
	// 7. The positivity check comes first so that a statement with expiresAt <= issuedAt is
	// malformed whatever the clock says.
	if !s.ExpiresAt.After(s.IssuedAt) {
		return Approval{}, malformed(partStatement, reasonLifetime)
	}
	switch {
	case s.IssuedAt.After(now.Add(v.clockSkew)):
		return Approval{}, fault.New(ErrNotYetValid)
	case !now.Before(s.ExpiresAt):
		return Approval{}, fault.New(ErrExpired)
	case s.ExpiresAt.Sub(s.IssuedAt) > v.maxTTL:
		// The maximum is a setting: its value stays out of the fault.
		return Approval{}, fault.New(ErrTTLTooLong)
	}
	// 8.
	k, ok := trust.key(r.KeyID)
	switch {
	case !ok:
		// The receipt's key ID is the sender's text, not one the manifest published: it stays out.
		return Approval{}, fault.New(ErrUnknownKey)
	case k.revoked:
		return Approval{}, fault.New(ErrKeyRevoked, "keyId", r.KeyID)
	case !k.approve:
		return Approval{}, fault.New(ErrKeyNotAllowed, "keyId", r.KeyID, "use", useApprove)
	}
	// 9.
	challenge, err := s.Challenge()
	if err != nil {
		// Unreachable for a parsed statement; refuse rather than sign-check a challenge not built.
		return Approval{}, malformed(partStatement, reasonWrongType)
	}
	res, err := webauthn.VerifyAssertion(r.WebAuthn, k.pub, webauthn.Options{
		Challenge: challenge,
		RPID:      v.rpID,
		Origins:   v.origins,
		RequireUV: true,
	})
	if err != nil {
		if fault.Is(err, ErrSignature) {
			return Approval{}, fault.New(ErrSignature, "keyId", r.KeyID)
		}
		return Approval{}, err
	}
	// 10.
	return Approval{
		KeyID:          r.KeyID,
		Nonce:          slices.Clone(s.Nonce), // not the array of Statement.Nonce: the caller may edit either
		SignCount:      res.SignCount,
		Flags:          res.Flags,
		Statement:      s,
		NonceRetention: s.ExpiresAt.Add(v.clockSkew),
	}, nil
}

// The "reason" values of ErrManifestStale, a closed list; the pair "version" is the head's.
const (
	staleTooOld = "Too old"
	staleFuture = "Issued in the future"
)

// checkHeadAge is step 2 of Verify and all of CheckFresh: the head is trusted while
// issuedAt - ClockSkew <= now < issuedAt + MaxManifestAge, the same shape as a statement's lifetime.
// No pair holds the setting or the age.
func (v *Verifier) checkHeadAge(trust *Manifest, now time.Time) error {
	switch {
	case trust.issuedAt.After(now.Add(v.clockSkew)):
		return fault.New(ErrManifestStale, "reason", staleFuture, "version", trust.version)
	case !now.Before(trust.issuedAt.Add(v.maxManifestAge)):
		return fault.New(ErrManifestStale, "reason", staleTooOld, "version", trust.version)
	}
	return nil
}

// CheckFresh reports whether Verify would accept trust as the head at now: nil while
// trust.IssuedAt() - ClockSkew <= now < trust.IssuedAt() + MaxManifestAge; otherwise ErrManifestStale
// with "reason" ("Too old" or "Issued in the future") and "version". v nil, trust nil or opened under
// another deployment or genesis, and a zero now, are ErrInvalidCall (arguments "v", "trust", "now"),
// as in Verify, which runs the same check as its step 2.
//
// Host calls it at start, after each Next, and on a timer, to alert before approvals are refused:
// CheckFresh(trust, now.Add(lead)) fails lead before the head goes stale. lead is the smaller of 7 days
// and a quarter of MaxManifestAge (a week for the 30-day default, 6 hours for a 1-day setting): a lead
// as long as the setting would fail all the time.
func (v *Verifier) CheckFresh(trust *Manifest, now time.Time) error {
	switch {
	case v == nil:
		return fault.New(ErrInvalidCall, "argument", "v")
	case trust == nil || trust.deployment != v.deployment || trust.genesis != v.genesis:
		return fault.New(ErrInvalidCall, "argument", "trust")
	case now.IsZero():
		return fault.New(ErrInvalidCall, "argument", "now")
	}
	return v.checkHeadAge(trust, now)
}
