package encryption

import "go.g3deon.com/pkgs/fault"

// Module 909. ErrInvalidKey comes from a constructor at startup, so it is the caller's to fix; the
// others can happen inside a request (a damaged row) and are failures of the system.
var (
	ErrInvalidKey = fault.Define(90901, fault.InvalidArgument, "Invalid encryption key")
	ErrMalformed  = fault.Define(90902, fault.Internal, "The sealed value is malformed")
	ErrUnknownKey = fault.Define(90903, fault.Internal, "The sealed value names an unknown key")
	ErrOpen       = fault.Define(90904, fault.Internal, "Cannot open the sealed value")
)
