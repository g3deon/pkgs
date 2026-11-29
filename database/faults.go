package database

import "go.g3deon.com/pkgs/fault"

// Module 904, shared by database and its engines: an engine that needs a code adds it here, so two
// modules never define one number.
var (
	ErrNotFound            = fault.Define(90401, fault.NotFound, "Record not found")
	ErrUniqueViolation     = fault.Define(90402, fault.AlreadyExists, "Record already exists")
	ErrForeignKeyViolation = fault.Define(90403, fault.FailedPrecondition, "A related record is missing or still in use")
	ErrConflict            = fault.Define(90404, fault.Aborted, "The record changed since it was read")
	ErrTimeout             = fault.Define(90405, fault.DeadlineExceeded, "The database did not answer in time")
	ErrCanceled            = fault.Define(90406, fault.Canceled, "The database call was canceled")
	ErrUnavailable         = fault.Define(90407, fault.Unavailable, "The database is unavailable")
	ErrQuery               = fault.Define(90408, fault.Internal, "Database query failed")
	ErrOpen                = fault.Define(90409, fault.Internal, "Cannot open the database")
	ErrMigrationFiles      = fault.Define(90410, fault.InvalidArgument, "The migration files are invalid")
	ErrMigrationChanged    = fault.Define(90411, fault.FailedPrecondition, "An applied migration was changed or removed")
	ErrMigrate             = fault.Define(90412, fault.Internal, "A migration failed")
)
