package config

import "go.g3deon.com/pkgs/fault"

// Module 911. The kinds say who fixes the failure: a bad call is the program's bug (Internal), a
// missing directory or file is the deployment's state (FailedPrecondition), and settings, keys and
// sealed values are the operator's input (InvalidArgument). ErrOpen is InvalidArgument although the
// encryption fault it wraps is Internal: at startup a seal that will not open means the wrong key
// or a value moved to another key.
//
// No pair ever holds a setting's value, a key or a plaintext, since an error is logged. A file path
// is not a value and is named.
var (
	ErrInvalidCall       = fault.Define(91101, fault.Internal, "Invalid service or section name")
	ErrStage             = fault.Define(91102, fault.InvalidArgument, "APP_ENV does not name a stage")
	ErrNoConfigDir       = fault.Define(91103, fault.FailedPrecondition, "No configuration directory for the service")
	ErrMissingFile       = fault.Define(91104, fault.FailedPrecondition, "The stage's settings file is missing")
	ErrUnreadableFile    = fault.Define(91105, fault.Internal, "Cannot read the stage's settings file")
	ErrInvalidFile       = fault.Define(91106, fault.InvalidArgument, "The stage's settings file is invalid")
	ErrInvalidKeys       = fault.Define(91107, fault.InvalidArgument, "The configuration keyring is invalid")
	ErrKeysInFile        = fault.Define(91108, fault.InvalidArgument, "The configuration keyring is in a file")
	ErrNoKeys            = fault.Define(91109, fault.InvalidArgument, "A sealed setting needs the configuration keyring")
	ErrOpen              = fault.Define(91110, fault.InvalidArgument, "Cannot open a sealed setting")
	ErrSealedOutsideFile = fault.Define(91111, fault.InvalidArgument, "A sealed value came from outside the stage's file")
)
