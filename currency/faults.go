package currency

import "go.g3deon.com/pkgs/fault"

// Module 903. 90301, 90304, 90305 and 90306 come from what a client sent (a code, a number, amounts
// in two currencies, minor units near 2^63, a decimal text), so they are the caller's to fix and reach
// the client as they are. 90302 and 90303 are the program's own mistakes (a zero value about to be
// written or used, a row the table does not know), so they are Internal and never answered as a
// client's 400. No pair holds text a caller gave: only codes from the table and fixed reasons.
var (
	ErrUnknownCurrency  = fault.Define(90301, fault.InvalidArgument, "Unknown currency")
	ErrInvalidValue     = fault.Define(90302, fault.Internal, "The currency value is not a known currency")
	ErrInvalidStored    = fault.Define(90303, fault.Internal, "The stored currency is invalid")
	ErrCurrencyMismatch = fault.Define(90304, fault.InvalidArgument, "The amounts are in different currencies")
	ErrOverflow         = fault.Define(90305, fault.InvalidArgument, "The amount is out of range")
	ErrInvalidAmount    = fault.Define(90306, fault.InvalidArgument, "Invalid amount")
)
