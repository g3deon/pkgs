package webauthn

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"

	"go.g3deon.com/pkgs/fault"
)

// Assertion is what the passkey ceremony returns: the authenticator data, the client data JSON and
// the signature, as raw bytes (the caller has decoded them from base64url).
type Assertion struct {
	AuthenticatorData []byte
	ClientDataJSON    []byte
	Signature         []byte
}

// Options is what the relying party expects of this assertion.
type Options struct {
	// Challenge is the raw challenge bytes the relying party issued; the client data carries their
	// base64url form.
	Challenge []byte
	// RPID is the relying party identifier, a lowercase DNS name.
	RPID string
	// Origins are the exact origin strings the relying party accepts. This package does not check
	// them against RPID: a caller using it directly must apply the rule approvals.NewVerifier
	// applies, that an https origin's host is the RP ID or a subdomain of it ("." + RPID suffix),
	// with Android origins exempt; otherwise an origin outside the RP ID's scope is accepted
	// whenever it is listed.
	Origins []string
	// RequireUV makes a missing user-verified flag a refusal.
	RequireUV bool
}

// Flags are the authenticator data's flag bits that a relying party reads.
type Flags struct{ UP, UV, BE, BS, ED bool }

// Result is what a verified assertion tells the caller.
type Result struct {
	Flags     Flags
	SignCount uint32
}

// The "check" values of ErrAssertion, a closed list.
const (
	checkClientDataFailed     = "clientData"
	checkType                 = "type"
	checkChallenge            = "challenge"
	checkOrigin               = "origin"
	checkTopOrigin            = "topOrigin"
	checkCrossOrigin          = "crossOrigin"
	checkAuthenticatorDataLen = "authenticatorData"
	checkRPIDHash             = "rpIdHash"
	checkUserPresent          = "userPresent"
	checkUserVerified         = "userVerified"
	checkAttestedData         = "attestedData"
	checkBackupState          = "backupState"
	checkExtensions           = "extensions"
)

// VerifyAssertion runs WebAuthn Level 3 §7.2 as doc.go lists it: the client data, then the
// authenticator data, then the signature, and returns the first failure: ErrAssertion with a "check"
// pair, or ErrSignature. A call that cannot be answered (no key, a key on another curve, no
// challenge, RP ID or origins) is ErrInvalidCall, not a refusal of the person's assertion.
func VerifyAssertion(a Assertion, pub *ecdsa.PublicKey, o Options) (Result, error) {
	switch {
	// A key with a nil coordinate would panic inside crypto/ecdsa; it is a call bug like a nil key.
	case pub == nil || pub.Curve != elliptic.P256() || pub.X == nil || pub.Y == nil:
		return Result{}, fault.New(ErrInvalidCall, "argument", "pub")
	case len(o.Challenge) == 0:
		return Result{}, fault.New(ErrInvalidCall, "argument", "Challenge")
	case o.RPID == "":
		return Result{}, fault.New(ErrInvalidCall, "argument", "RPID")
	case len(o.Origins) == 0:
		return Result{}, fault.New(ErrInvalidCall, "argument", "Origins")
	}

	if check := checkClientData(a.ClientDataJSON, o); check != "" {
		return Result{}, fault.New(ErrAssertion, "check", check)
	}
	flags, count, check := checkAuthenticatorData(a.AuthenticatorData, o)
	if check != "" {
		return Result{}, fault.New(ErrAssertion, "check", check)
	}

	// §7.2: "Let hash be the result of computing a hash over the cData using SHA-256" (cData as
	// received, a BOM included), and verify sig "over the binary concatenation of authData and
	// hash"; ES256 is ECDSA over SHA-256 of that concatenation, the signature an ASN.1 DER
	// Ecdsa-Sig-Value (§6.5.5). Malleability ((r, n-s) also verifies) is not a refusal: replay
	// protection is keyed on the nonce, never on the signature bytes.
	clientHash := sha256.Sum256(a.ClientDataJSON)
	signed := make([]byte, 0, len(a.AuthenticatorData)+len(clientHash))
	signed = append(signed, a.AuthenticatorData...)
	signed = append(signed, clientHash[:]...)
	digest := sha256.Sum256(signed)
	if !ecdsa.VerifyASN1(pub, digest[:], a.Signature) {
		return Result{}, fault.New(ErrSignature)
	}
	return Result{Flags: flags, SignCount: count}, nil
}
