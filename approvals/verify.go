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
	Host       string
	Proposal   string
	Capability string
	Args       []byte // the arguments about to be executed, as JSON; empty is ErrInvalidArgs
	JobVersion string
	// Evidence is the evidence the caller holds for this action, as bytes; Verify hashes it with
	// EvidenceHash and compares the result with the statement's evidenceHash. nil is ErrInvalidCall
	// (want.Evidence): the caller forgot it. An action with no evidence passes []byte{}. The evidence
	// is held in memory whole (Verify cannot hash a stream) and must come from the caller's own
	// records, never from Atta's message: evidence taken from the sender is the sender's word
	// compared with itself.
	Evidence []byte
	// Factors are the second factors the caller requires for this action, from its own policy for the
	// capability (never from the statement or from Atta), each with the function that checks its
	// proof. The statement must require exactly these types, no more and no fewer (ErrMismatch, field
	// "factors"), so a caller that declares none never accepts a statement that requires one, and a
	// statement that requires none is refused by a caller that declares one. Each type once, each a
	// known type, each with a Check (ErrInvalidCall, argument want.Factors). Verify judges and copies
	// the slice once, when called, and uses that copy to the end: a Check that edits the caller's
	// slice changes nothing in this call.
	Factors []FactorCheck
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

// FactorCheck is the caller's acknowledgement of one second factor and its check. Verify calls
// Check once, for an approval that passed every other check, with the receipt's proof for Type; nil
// accepts the factor. Any error refuses the approval as ErrFactor (pair "type"); the error itself
// is not kept, so it may hold what a fault must not. Check must verify that the proof is bound to
// FactorInput.Challenge, FactorInput.Type and the person who holds FactorInput.KeyID: the code was
// sent to that person's own channel, and the proof names that person or that key ID (for example a
// MAC or signature by the system that checked the code, over the challenge, the type and the key
// ID), so a proof made for one approval cannot serve another and a proof made for one signer cannot
// serve another. A proof that does not depend on the challenge makes the factor worthless, and a
// proof that does not name the signer lets the holder of any one passkey pass the factor with a
// code sent to someone else.
//
// The proofs are not signed and Verify keeps no state, so one assertion may arrive with any number
// of proofs, and Check runs for each of them: whoever holds one stolen passkey signature can try
// proofs through Verify for the approval's whole lifetime. So a proof must be unguessable: a MAC or
// a signature of at least 128 bits, made by the system that checked the code, over the challenge,
// the type and the key ID, and made only after that system verified the code under its own limit
// of attempts per challenge (a few tries, then the code is void). Never the code itself, and
// nothing derived from it without a secret (a hash of the code and the challenge falls to a
// search). Compare it in constant time (hmac.Equal). Check needs no effect when the proof is such
// a MAC; a Check that itself judges a guessable value must count the attempts per challenge and
// void the code. Replay of an approval is refused by the caller's nonce record, as for any
// approval. A panic in Check is not recovered: it is the caller's code.
type FactorCheck struct {
	Type  string
	Check func(FactorInput) error
}

// FactorInput is what Verify gives a FactorCheck: the factor's type, the receipt's proof for it (a
// copy), the statement's challenge (the WebAuthn challenge the passkey signed over, a copy) and the
// ID of the key that signed it.
type FactorInput struct {
	Type      string
	Proof     []byte
	Challenge []byte
	KeyID     string
}

// validFactorChecks says whether the caller's declaration is well-formed: known types, each once,
// each with a Check.
func validFactorChecks(fs []FactorCheck) bool {
	if len(fs) > maxFactors {
		return false
	}
	for i, f := range fs {
		if f.Type != FactorOTP || f.Check == nil {
			return false
		}
		for _, g := range fs[:i] {
			if g.Type == f.Type {
				return false
			}
		}
	}
	return true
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
	// Args is the canonical form of want.Args, the bytes ArgsHash hashed, in a slice of its own. The
	// executor decodes these with jcs.Decode and runs what it decoded: what was verified is what runs.
	Args []byte
	// Factors are the factor types whose checks passed: the statement's Factors, a copy; nil for a
	// statement that requires none.
	Factors []string
	// NonceRetention is ExpiresAt + ClockSkew: after it no receipt with this nonce can verify, so
	// the record may be dropped. That holds for the verifier's clock as it was: keep the record past
	// NonceRetention by a margin, or refuse every receipt while the clock is behind the highest time
	// it has seen, because a clock that steps back makes a dropped nonce verify again.
	NonceRetention time.Time
}

// Verify says yes only to a receipt signed, with user verification, by a passkey that trust lists
// as active for approvals, over a statement that names this deployment and exactly the action in
// want, within its short lifetime. It has no state and no effects: the caller must, atomically with
// each other and with the decision to act, record Approval.Nonce (refusing a repeat as ErrReplay)
// and run CheckCounter on Approval.SignCount. Replay is keyed on the nonce, never on the signature
// bytes, which ECDSA lets anyone rewrite. The counter update is a compare-and-set (two concurrent
// receipts with one count both pass a read-then-write), and now is the verifier's own clock, never
// a value taken from the request.
//
// The checks run in this order and the first failure is returned:
//
//  1. the call: v is not nil; trust is a Manifest this verifier opened (its deployment and its
//     genesis digest); now is not the zero time; want's Host, Proposal, Capability and JobVersion
//     are set and its Evidence is not nil; its Nonce, IssuedAt and ExpiresAt are all set or all
//     unset, never some (ErrInvalidCall, argument want.<field>, the first unset of the three in
//     that order); want.Factors names known factors, each once, each with a Check (ErrInvalidCall,
//     argument want.Factors);
//  2. the trust head's age: its issuedAt no later than now + ClockSkew and now before issuedAt +
//     MaxManifestAge (ErrManifestStale, pairs "reason" and "version"), before the receipt is read,
//     so a stale head refuses every receipt;
//  3. the arguments want.Args are acceptable JSON (ErrInvalidArgs);
//  4. the receipt parses (ErrMalformed);
//  5. its suite is "webauthn-es256" or "webauthn-es256+factors" (ErrUnsupportedSuite);
//  6. the key is listed in trust (ErrUnknownKey), active (ErrKeyRevoked) and has the use "approve"
//     (ErrKeyNotAllowed);
//  7. the WebAuthn assertion over the statement's challenge, user verification required
//     (ErrAssertion with "check", or ErrSignature);
//  8. the statement matches, field by field in this order: deployment, host, proposal, capability,
//     jobVersion, argsHash (recomputed from want.Args), evidenceHash (recomputed from
//     want.Evidence), factors (the types of want.Factors), then nonce, issuedAt and expiresAt, each
//     only when the caller set the binding in want (Atta; want.Nonce non-nil, want.IssuedAt and
//     want.ExpiresAt not the zero time, whole seconds) (ErrMismatch, pair "field");
//  9. the time: expiresAt after issuedAt (else ErrMalformed, "Lifetime not positive": step 7 builds
//     the challenge without this rule so that it is judged here), issuedAt no later than now +
//     ClockSkew (ErrNotYetValid), now before expiresAt (ErrExpired), a lifetime within MaxTTL
//     (ErrTTLTooLong);
//  10. each second factor the statement requires, in the statement's order: the matching
//     want.Factors Check, given the receipt's proof, the statement's challenge and the key ID,
//     returns nil (ErrFactor, pair "type"; the Check's own error is not kept);
//  11. the Approval.
//
// The signature is checked (7) before the statement is compared with want (8): a sender without an
// approver's passkey learns from a refusal only whether a key ID it names is listed, active and an
// approver (which the manifest says to whoever holds it), never which field of a guessed action is
// wrong, so the faults cannot be used to confirm the arguments or evidence of a pending action.
// Someone who holds an approver's passkey can still learn it by signing guesses: an approval is
// that person's word. A caller still answers its sender with one refusal and keeps the fault for
// its own logs.
func (v *Verifier) Verify(
	receipt []byte, want Expected, trust *Manifest, now time.Time,
) (Approval, error) {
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
	case want.Evidence == nil:
		// The caller forgot it; an action with no evidence passes []byte{}.
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.Evidence")
	}
	// Atta's binding is all or none: a nonce bound without the times is the call that let a lifetime
	// moved by 30 days through, so a partial want is a caller bug, like a zero EvidenceHash.
	if arg := partialBinding(want); arg != "" {
		return Approval{}, fault.New(ErrInvalidCall, "argument", arg)
	}
	// The caller's declaration is judged once and copied once: the Check that runs at step 10 is the
	// one judged here, whatever the caller does to its own slice meanwhile.
	factors := slices.Clone(want.Factors)
	if !validFactorChecks(factors) {
		return Approval{}, fault.New(ErrInvalidCall, "argument", "want.Factors")
	}
	// 2. Before anything of the receipt is read: a stale head refuses every receipt, malformed or not.
	if err := v.checkHeadAge(trust, now); err != nil {
		return Approval{}, err
	}
	// 3. The arguments and the evidence are hashed before the receipt is read, so that no work that
	// depends on want varies with the receipt before the signature is checked.
	canonArgs, argsHash, err := canonicalArgs(want.Args)
	if err != nil {
		return Approval{}, err
	}
	evidenceHash := EvidenceHash(want.Evidence)
	wantTypes := factorTypes(factors)
	// 4.
	r, err := ParseReceipt(receipt)
	if err != nil {
		return Approval{}, err
	}
	s := r.Statement
	// 5.
	if s.Suite != SuiteWebAuthnES256 && s.Suite != SuiteWebAuthnES256Factors {
		return Approval{}, fault.New(ErrUnsupportedSuite)
	}
	// 6.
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
	// 7. The signature comes before the statement is compared with want (M-1): a refusal of an
	// unsigned receipt never says which field of a guessed action is wrong. The challenge is built
	// without the lifetime rule so that step 9 still judges it.
	challenge, err := s.challenge()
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
	// 8. The pair names the field, never the value.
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
		{"evidenceHash", s.EvidenceHash == evidenceHash},
		{"factors", slices.Equal(s.Factors, wantTypes)},
		{"nonce", want.Nonce == nil || string(s.Nonce) == string(want.Nonce)},
		// The statement holds whole seconds, so those are what is compared.
		{"issuedAt", want.IssuedAt.IsZero() || s.IssuedAt.Unix() == want.IssuedAt.Unix()},
		{"expiresAt", want.ExpiresAt.IsZero() || s.ExpiresAt.Unix() == want.ExpiresAt.Unix()},
	} {
		if !c.ok {
			return Approval{}, fault.New(ErrMismatch, "field", c.field)
		}
	}
	// 9. The positivity check comes first so that a statement with expiresAt <= issuedAt is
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
	// 10. Last, so that the caller's code runs only for an approval that is otherwise valid (signed,
	// matching, in time), never for a sender's junk. The statement's types equal want's (step 8), and
	// ParseReceipt made the receipt's proofs the same types in the same order.
	for i, typ := range s.Factors {
		check := factorCheck(factors, typ)
		in := FactorInput{
			Type: typ, Proof: slices.Clone(r.Factors[i].Proof), KeyID: r.KeyID,
			Challenge: slices.Clone(challenge),
		}
		if err := check(in); err != nil {
			// The Check's own error may hold what a fault must not (a code, a proof): it is dropped.
			return Approval{}, fault.New(ErrFactor, "type", typ)
		}
	}
	// 11.
	return Approval{
		KeyID: r.KeyID,
		// Not the array of Statement.Nonce: the caller may edit either.
		Nonce:          slices.Clone(s.Nonce),
		SignCount:      res.SignCount,
		Flags:          res.Flags,
		Statement:      s,
		Args:           canonArgs,
		Factors:        slices.Clone(s.Factors),
		NonceRetention: s.ExpiresAt.Add(v.clockSkew),
	}, nil
}

// The "reason" values of ErrManifestStale, a closed list; the pair "version" is the head's.
const (
	staleTooOld = "Too old"
	staleFuture = "Issued in the future"
)

// checkHeadAge is step 2 of Verify and all of CheckFresh: the head is trusted while issuedAt -
// ClockSkew <= now < issuedAt + MaxManifestAge, the same shape as a statement's lifetime. No pair
// holds the setting or the age.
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
// trust.IssuedAt() - ClockSkew <= now < trust.IssuedAt() + MaxManifestAge; otherwise
// ErrManifestStale with "reason" ("Too old" or "Issued in the future") and "version". v nil, trust
// nil or opened under another deployment or genesis, and a zero now, are ErrInvalidCall (arguments
// "v", "trust", "now"), as in Verify, which runs the same check as its step 2.
//
// Host calls it at start, after each Next, and on a timer, to alert before approvals are refused:
// CheckFresh(trust, now.Add(lead)) fails lead before the head goes stale. lead is the smaller of 7
// days and a quarter of the effective setting, Verifier.MaxManifestAge (not Config.MaxManifestAge,
// which is 0 when left at the default): a week for the 30-day default, 6 hours for a 1-day setting.
// A lead as long as the setting would fail all the time.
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

// MaxManifestAge is the effective age limit of a trust head: the Config's setting, or 720 hours
// when the Config left it 0. It is the base for the CheckFresh alert lead, min(7 days,
// MaxManifestAge() / 4), which Config.MaxManifestAge cannot give a Host that kept the default (0 /
// 4 is no lead). A nil Verifier has no setting and returns 0.
func (v *Verifier) MaxManifestAge() time.Duration {
	if v == nil {
		return 0
	}
	return v.maxManifestAge
}

// factorTypes are the types of the caller's declared factors, sorted as a statement's are.
func factorTypes(fs []FactorCheck) []string {
	if len(fs) == 0 {
		return nil
	}
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Type
	}
	slices.Sort(out)
	return out
}

// factorCheck is the Check declared for typ; step 8 has already made the declared types equal the
// statement's, so one exists.
func factorCheck(fs []FactorCheck, typ string) func(FactorInput) error {
	for _, f := range fs {
		if f.Type == typ {
			return f.Check
		}
	}
	return func(FactorInput) error { return fault.New(ErrFactor, "type", typ) }
}
