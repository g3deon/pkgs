package password

import "go.g3deon.com/pkgs/fault"

// Module 906. ErrPasswordTooLong and ErrMismatch can come from a client, so they may reach it as they
// are; the rest are the program's: a bad setting stops startup, a stored hash that does not parse is
// corrupt data, and a canceled or expired context is the caller's own deadline.
var (
	ErrInvalidConfig   = fault.Define(90601, fault.InvalidArgument, "Invalid password hashing setting")
	ErrPasswordTooLong = fault.Define(90602, fault.InvalidArgument, "The password is too long")
	ErrMismatch        = fault.Define(90603, fault.Unauthenticated, "The password does not match")
	ErrInvalidHash     = fault.Define(90604, fault.Internal, "The stored password hash is invalid")
	ErrCanceled        = fault.Define(90605, fault.Canceled, "Password hashing was canceled")
	ErrTimeout         = fault.Define(90606, fault.DeadlineExceeded, "Password hashing timed out")
)
