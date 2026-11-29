package logger

import "go.g3deon.com/pkgs/fault"

// Module 902.
var (
	ErrUnknownLevel  = fault.Define(90201, fault.InvalidArgument, "Unknown log level")
	ErrUnknownFormat = fault.Define(90202, fault.InvalidArgument, "Unknown log format")
)
