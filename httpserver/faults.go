package httpserver

import "go.g3deon.com/pkgs/fault"

// Module 901. 90101-90106 reach clients as they are; 90107-90109 reach them as the kind's code (10 or
// 12) unless Config.DebugErrors is on; 90110-90112 are startup and shutdown errors that never reach a
// client, and 90113 is a handler bug.
var (
	ErrRouteNotFound    = fault.Define(90101, fault.NotFound, "Route not found")
	ErrInvalidBody      = fault.Define(90102, fault.InvalidArgument, "The request body is invalid")
	ErrInvalidParameter = fault.Define(90103, fault.InvalidArgument, "A request parameter is invalid")
	ErrUnauthenticated  = fault.Define(90104, fault.Unauthenticated, "Authentication required")
	ErrPermissionDenied = fault.Define(90105, fault.PermissionDenied, "Permission denied")
	ErrCrossOrigin      = fault.Define(90106, fault.PermissionDenied, "Cross-origin request refused")
	ErrNotReady         = fault.Define(90107, fault.Unavailable, "The service is not ready")
	ErrPanic            = fault.Define(90108, fault.Internal, "A handler panicked")
	ErrEncoding         = fault.Define(90109, fault.Internal, "A value cannot be encoded or decoded as JSON")
	ErrInvalidConfig    = fault.Define(90110, fault.InvalidArgument, "Invalid HTTP server setting")
	ErrListen           = fault.Define(90111, fault.Internal, "Cannot listen on the address")
	ErrShutdownTimeout  = fault.Define(90112, fault.DeadlineExceeded, "The server did not stop in time")
	ErrAlreadyAnswered  = fault.Define(90113, fault.Internal, "The request is already answered")
	ErrBodyTooLarge     = fault.Define(90114, fault.InvalidArgument, "The request body is over the route's limit")
)
