package approvals

import "go.g3deon.com/pkgs/approvals/internal/codes"

// The faults of module 919, the same values the jcs and webauthn packages expose for the codes they
// return, so fault.Is(err, approvals.ErrMalformed) matches a receipt refused anywhere below.
//
// Pairs: ErrMalformed has "part" (json, receipt, statement, webauthn) and "reason"; ErrMismatch has
// "field"; ErrKeyRevoked has "keyId"; ErrKeyNotAllowed has "keyId" and "use"; ErrUnknownKey has
// none (the key ID is the sender's text, never one the manifest published); ErrAssertion has
// "check"; ErrSignature has "keyId" (Verify raises it only for a key the manifest lists);
// ErrManifest has "reason" and "version" when read; ErrInvalidConfig has "setting" and "reason";
// ErrInvalidCall has "argument" (among them "deployment" for ReviewGenesis, and "m" for a Manifest
// that no Verifier opened) and, from jcs.Decode, "reason" for a target it cannot read faithfully; ErrInvalidArgs has "reason"; ErrManifestStale has "reason" ("Too old", "Issued in
// the future") and "version" (the head's), never the setting or the age; ErrFactor has "type"
// (otp), never the caller's error, a proof or a code. ErrTTLTooLong has no pair: the design table
// listed "maxTTL", but a setting's value is never in a fault.
var (
	ErrMalformed        = codes.ErrMalformed
	ErrUnsupportedSuite = codes.ErrUnsupportedSuite
	ErrMismatch         = codes.ErrMismatch
	ErrExpired          = codes.ErrExpired
	ErrNotYetValid      = codes.ErrNotYetValid
	ErrTTLTooLong       = codes.ErrTTLTooLong
	ErrUnknownKey       = codes.ErrUnknownKey
	ErrKeyRevoked       = codes.ErrKeyRevoked
	ErrKeyNotAllowed    = codes.ErrKeyNotAllowed
	ErrAssertion        = codes.ErrAssertion
	ErrSignature        = codes.ErrSignature
	ErrReplay           = codes.ErrReplay
	ErrCounter          = codes.ErrCounter
	ErrManifest         = codes.ErrManifest
	ErrInvalidConfig    = codes.ErrInvalidConfig
	ErrInvalidCall      = codes.ErrInvalidCall
	ErrInvalidArgs      = codes.ErrInvalidArgs
	ErrManifestStale    = codes.ErrManifestStale
	ErrFactor           = codes.ErrFactor
)
