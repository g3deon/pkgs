package messaging

import "go.g3deon.com/pkgs/fault"

// Module 908, shared by every implementation: messaging/rabbitmq defines no code of its own. None is
// meant for a client, since a use case wraps a failed Publish in its own error. ErrPanic,
// ErrHandlerTimeout and ErrDecode are never returned by a call: they are what a handler's failure is
// logged as, and their number is a dead letter's HeaderError. ErrInvalidConfig, ErrInvalidMessage and
// ErrInvalidSubscription are the program's bugs or a bad setting. No pair holds a URL, a credential,
// a body, a header value or the value of a setting.
var (
	ErrInvalidConfig       = fault.Define(90801, fault.InvalidArgument, "Invalid messaging setting")
	ErrInvalidMessage      = fault.Define(90802, fault.InvalidArgument, "The message is invalid")
	ErrInvalidSubscription = fault.Define(90803, fault.InvalidArgument, "The subscription is invalid")
	ErrClosed              = fault.Define(90804, fault.FailedPrecondition, "The broker is closed")
	ErrCanceled            = fault.Define(90805, fault.Canceled, "The messaging call was canceled")
	ErrTimeout             = fault.Define(90806, fault.DeadlineExceeded, "The messaging call timed out")
	ErrUnavailable         = fault.Define(90807, fault.Unavailable, "The message broker is unavailable")
	ErrPublish             = fault.Define(90808, fault.Internal, "The broker refused the message")
	ErrTopology            = fault.Define(90809, fault.Internal, "Cannot declare the broker topology")
	ErrPanic               = fault.Define(90810, fault.Internal, "A message handler panicked")
	ErrHandlerTimeout      = fault.Define(90811, fault.DeadlineExceeded, "A message handler ran out of time")
	ErrDecode              = fault.Define(90812, fault.InvalidArgument, "The message body cannot be decoded")
	ErrShutdownTimeout     = fault.Define(90813, fault.DeadlineExceeded, "Handlers did not finish before the shutdown deadline")
)
