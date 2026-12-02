package webauthn

import "go.g3deon.com/pkgs/approvals/internal/codes"

// The faults this package returns, the same values as approvals' own: ErrAssertion with a "check"
// pair, ErrSignature when the signature does not verify, ErrInvalidCall for a call bug (a nil key,
// a key on another curve).
var (
	ErrAssertion   = codes.ErrAssertion
	ErrSignature   = codes.ErrSignature
	ErrInvalidCall = codes.ErrInvalidCall
)
