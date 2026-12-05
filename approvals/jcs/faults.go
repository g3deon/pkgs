package jcs

import "go.g3deon.com/pkgs/approvals/internal/codes"

// The faults this package returns, the same values as approvals' own. Parse and Canonicalize return
// ErrMalformed with part=json and a fixed reason; Decode returns ErrInvalidArgs, because what it
// reads is the caller's arguments.
var (
	ErrMalformed   = codes.ErrMalformed
	ErrInvalidArgs = codes.ErrInvalidArgs
)
