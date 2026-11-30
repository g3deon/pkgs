package telemetry

import "go.g3deon.com/pkgs/fault"

// Module 907. None of these holds a setting's value in a pair or in its text: a header or the user
// info of an endpoint must never reach a log line.
var (
	ErrInvalidConfig = fault.Define(90701, fault.InvalidArgument, "Invalid telemetry setting")
	ErrFlushTimeout  = fault.Define(90702, fault.DeadlineExceeded, "Telemetry did not flush in time")
	ErrShutdown      = fault.Define(90703, fault.Internal, "Telemetry did not flush or stop cleanly")
)
