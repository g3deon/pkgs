package ids

import "go.g3deon.com/pkgs/fault"

// Module 917. Both faults come from a client's text, so both are the caller's to fix and reach the
// client as they are.
var (
	ErrInvalidList = fault.Define(91701, fault.InvalidArgument, "Invalid ID list")
	ErrTooManyIDs  = fault.Define(91702, fault.InvalidArgument, "Too many IDs")
)
