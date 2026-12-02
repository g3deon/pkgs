package objectstore

import "go.g3deon.com/pkgs/fault"

// Module 914. ErrInvalidKey, ErrInvalidContentType, ErrNotFound, ErrKeyConflict and ErrBodyRead can
// come from a client's input, so they may reach it as they are; ErrCanceled and ErrTimeout are the
// caller's own context; ErrInvalidConfig and ErrOpen stop startup and never reach a client;
// ErrUnavailable, ErrAccessDenied and ErrStorage are the program's (a store that is down, a refused
// credential, anything else the store failed at) and reach clients as Unavailable or Internal.
// ErrAccessDenied is Internal on purpose: refused credentials are the program's misconfiguration,
// never a client's 403.
var (
	ErrInvalidKey         = fault.Define(91401, fault.InvalidArgument, "Invalid object key")
	ErrInvalidContentType = fault.Define(91402, fault.InvalidArgument, "Invalid content type")
	ErrNotFound           = fault.Define(91403, fault.NotFound, "Object not found")
	ErrKeyConflict        = fault.Define(91404, fault.FailedPrecondition, "The key is a parent or a child of another key")
	ErrBodyRead           = fault.Define(91405, fault.InvalidArgument, "Cannot read the content to store")
	ErrCanceled           = fault.Define(91406, fault.Canceled, "The object store call was canceled")
	ErrTimeout            = fault.Define(91407, fault.DeadlineExceeded, "The object store call timed out")
	ErrUnavailable        = fault.Define(91408, fault.Unavailable, "The object store is unavailable")
	ErrAccessDenied       = fault.Define(91409, fault.Internal, "The object store refused access")
	ErrStorage            = fault.Define(91410, fault.Internal, "Object store failure")
	ErrInvalidConfig      = fault.Define(91411, fault.InvalidArgument, "Invalid object store setting")
	ErrOpen               = fault.Define(91412, fault.Internal, "Cannot open the object store")
)
