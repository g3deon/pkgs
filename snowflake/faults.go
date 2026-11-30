package snowflake

import "go.g3deon.com/pkgs/fault"

// Module 905. ErrInvalidID can come from a client's text, so it is the caller's to fix; ErrInvalidNode
// stops startup; ErrClock is the system's clock, not the caller's mistake.
var (
	ErrInvalidID   = fault.Define(90501, fault.InvalidArgument, "Invalid ID")
	ErrInvalidNode = fault.Define(90502, fault.InvalidArgument, "Invalid Snowflake node")
	ErrClock       = fault.Define(90503, fault.Internal, "The clock is outside the ID range")
)
