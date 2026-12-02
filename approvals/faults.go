package approvals

import "go.g3deon.com/pkgs/approvals/internal/codes"

// The faults of module 919, the same values the jcs and webauthn packages expose for the codes they
// return, so fault.Is(err, approvals.ErrMalformed) matches a receipt refused anywhere below.
//
// Pairs: ErrMalformed has "part" (json, receipt, statement, webauthn) and "reason"; ErrMismatch has
// "field"; ErrUnknownKey and ErrKeyRevoked have "keyId"; ErrKeyNotAllowed has "keyId" and "use";
// ErrAssertion has "check"; ErrSignature has "keyId" when known; ErrManifest has "reason" and
// "version" when read; ErrInvalidConfig has "setting" and "reason"; ErrInvalidCall has "argument";
// ErrInvalidArgs has "reason". ErrTTLTooLong has no pair: the design table listed "maxTTL", but a
// setting's value is never in a fault.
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
)
