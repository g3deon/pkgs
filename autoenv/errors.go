package autoenv

import "go.g3deon.com/pkgs/fault"

// The kinds say who fixes the failure: a setting is the operator's input (InvalidArgument), a bad
// target or field type is the program's bug (Internal). No pair ever holds a setting's value, since
// an error is logged and a value may be a secret.
var (
	ErrInvalidTarget   = fault.Define(91501, fault.Internal, "The target is not a pointer to a struct")
	ErrUnsupportedType = fault.Define(91502, fault.Internal, "A field's type cannot be loaded")
	ErrMissing         = fault.Define(91503, fault.InvalidArgument, "A required setting is missing")
	ErrInvalidValue    = fault.Define(91504, fault.InvalidArgument, "A setting's value does not parse as its type")
	ErrNotAnOption     = fault.Define(91505, fault.InvalidArgument, "A setting's value is not one of its options")
	ErrUnknownKey      = fault.Define(91506, fault.InvalidArgument, "A document key is not read by any field")
	ErrUnreadableFile  = fault.Define(91507, fault.Internal, "Cannot read the variables file")
	ErrInvalidFile     = fault.Define(91508, fault.InvalidArgument, "A line of the variables file is not a variable")
)
