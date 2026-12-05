// Package codes defines the faults of module 919 once. The root package imports jcs and webauthn,
// so a code both of them and the root return cannot be defined in any of the three without an
// import cycle; each package exposes the codes it returns as variables of the same value, and
// fault.Is matches whichever name the caller uses.
package codes

import "go.g3deon.com/pkgs/fault"

// Module 919 (918 belongs to feat/permissions). ErrReplay is never returned by this package: the
// caller's record of consumed nonces returns it, and it is defined here so every program uses one
// code. No pair of any of them holds a signature, a public key, a challenge, a nonce, arguments,
// evidence or the value of a setting; a key ID may appear, because the manifest publishes it.
var (
	ErrMalformed        = fault.Define(91901, fault.InvalidArgument, "The approval receipt is malformed")
	ErrUnsupportedSuite = fault.Define(91902, fault.InvalidArgument, "The approval suite is not supported")
	ErrMismatch         = fault.Define(91903, fault.PermissionDenied, "The approval is for another action")
	ErrExpired          = fault.Define(91904, fault.PermissionDenied, "The approval has expired")
	ErrNotYetValid      = fault.Define(91905, fault.PermissionDenied, "The approval is not valid yet")
	ErrTTLTooLong       = fault.Define(91906, fault.PermissionDenied, "The approval's lifetime is too long")
	ErrUnknownKey       = fault.Define(91907, fault.PermissionDenied, "The approval key is not trusted")
	ErrKeyRevoked       = fault.Define(91908, fault.PermissionDenied, "The approval key is revoked")
	ErrKeyNotAllowed    = fault.Define(91909, fault.PermissionDenied, "The key may not sign this")
	ErrAssertion        = fault.Define(91910, fault.PermissionDenied, "The passkey assertion is invalid")
	ErrSignature        = fault.Define(91911, fault.PermissionDenied, "The approval signature is invalid")
	ErrReplay           = fault.Define(91912, fault.PermissionDenied, "The approval was already used")
	ErrCounter          = fault.Define(91913, fault.PermissionDenied, "The passkey's signature counter did not increase")
	ErrManifest         = fault.Define(91914, fault.PermissionDenied, "The key manifest is invalid")
	ErrInvalidConfig    = fault.Define(91915, fault.InvalidArgument, "Invalid approvals setting")
	ErrInvalidCall      = fault.Define(91916, fault.Internal, "Invalid call to approvals")
	ErrInvalidArgs      = fault.Define(91917, fault.InvalidArgument, "The action's arguments are not acceptable JSON")
	ErrManifestStale    = fault.Define(91918, fault.FailedPrecondition, "The trusted key manifest is too old or dated in the future")
	ErrFactor           = fault.Define(91919, fault.PermissionDenied, "A second factor of the approval is not proven")
)
