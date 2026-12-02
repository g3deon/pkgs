package currency

import "go.g3deon.com/pkgs/fault"

// Module 903. ErrUnknownCurrency comes from a client's code or number, so it is the caller's to fix
// and reaches the client as it is. The other two are the program's own mistakes (a zero value about
// to be written, a row the table does not know), so they are Internal and never answered as a
// client's 400.
var (
	ErrUnknownCurrency = fault.Define(90301, fault.InvalidArgument, "Unknown currency")
	ErrInvalidValue    = fault.Define(90302, fault.Internal, "The currency value is not a known currency")
	ErrInvalidStored   = fault.Define(90303, fault.Internal, "The stored currency is invalid")
)
