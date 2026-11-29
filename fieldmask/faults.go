package fieldmask

import "go.g3deon.com/pkgs/fault"

// fieldmask is module 916.
var (
	// ErrInvalidMask carries Fields keyed by path ("Malformed path", "Unknown field"). The client
	// wrote the mask, so it is the one that reads them.
	ErrInvalidMask = fault.Define(91601, fault.InvalidArgument, "The field mask is invalid")
	// ErrNotStruct and ErrUnsupportedType are bugs of the caller's program, never the client's doing.
	ErrNotStruct       = fault.Define(91602, fault.Internal, "The value is not a struct or a pointer to one")
	ErrUnsupportedType = fault.Define(91603, fault.Internal, "The struct type cannot be masked")
)
