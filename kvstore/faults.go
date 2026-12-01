package kvstore

import "go.g3deon.com/pkgs/fault"

// Module 910. ErrInvalidArgument can come from a client's input (a key built from a header), so it
// may reach the client as it is; every other code is the program's: a closed store is a bug, a
// canceled or expired context is the caller's own deadline, and the rest say the server or the
// settings are wrong. All of them live here so fault.Is(err, kvstore.ErrUnavailable) holds whichever
// implementation runs.
var (
	ErrInvalidArgument = fault.Define(91001, fault.InvalidArgument, "Invalid key-value store argument")
	ErrNotCounter      = fault.Define(91002, fault.FailedPrecondition, "The value is not a counter")
	ErrClosed          = fault.Define(91003, fault.FailedPrecondition, "The key-value store is closed")
	ErrCanceled        = fault.Define(91004, fault.Canceled, "The key-value store call was canceled")
	ErrTimeout         = fault.Define(91005, fault.DeadlineExceeded, "The key-value store did not answer in time")
	ErrUnavailable     = fault.Define(91006, fault.Unavailable, "The key-value store is unavailable")
	ErrCommand         = fault.Define(91007, fault.Internal, "A key-value store command failed")
	ErrInvalidConfig   = fault.Define(91008, fault.InvalidArgument, "Invalid key-value store setting")
)
