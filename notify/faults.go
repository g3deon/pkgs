package notify

import "go.g3deon.com/pkgs/fault"

// Module 912, shared by both drivers as the database engines share 904. A fault never holds an
// address, a phone number, a name, a subject, a body, a parameter, a token, a password, a username,
// a remote reply or a response body: those are personal data or secrets, so a fault carries only
// numbers and the closed words of doc.go.
//
// Which reach a client: ErrInvalidMessage and ErrCanceled have expected kinds, so the HTTP edge
// sends them as they are. ErrInvalidConfig has one too but stops startup, so it never meets a
// request. Every provider outcome has an unexpected kind and reaches a client only as its kind
// (503, 500 or 504): an answer such as "that mailbox does not exist" would tell an anonymous caller
// of a sign-up or a password reset whether a person is registered. A program that wants a client to
// know translates ErrRecipientRefused into its own expected fault.
//
// Which are worth a retry later: ErrTimeout, ErrUnavailable and ErrRateLimited. ErrMaybeSent is
// not, unless sending twice is harmless (a second sign-in code, say). The rest need a person or a
// different message.
var (
	ErrInvalidMessage   = fault.Define(91201, fault.InvalidArgument, "The message is invalid")
	ErrInvalidConfig    = fault.Define(91202, fault.InvalidArgument, "Invalid notify setting")
	ErrCanceled         = fault.Define(91203, fault.Canceled, "Sending was canceled")
	ErrTimeout          = fault.Define(91204, fault.DeadlineExceeded, "Sending timed out")
	ErrUnavailable      = fault.Define(91205, fault.Unavailable, "The message service is unavailable")
	ErrRateLimited      = fault.Define(91206, fault.Unavailable, "The message service is limiting the rate")
	ErrUnauthorized     = fault.Define(91207, fault.Internal, "The message service refused the credentials")
	ErrRecipientRefused = fault.Define(91208, fault.Internal, "The message service refused a recipient")
	ErrRejected         = fault.Define(91209, fault.Internal, "The message service refused the message")
	ErrTLS              = fault.Define(91210, fault.Internal, "Cannot secure the connection to the message service")
	ErrProtocol         = fault.Define(91211, fault.Internal, "The message service answered unexpectedly")
	ErrMaybeSent        = fault.Define(91212, fault.Unavailable, "The message may have been sent")
)
