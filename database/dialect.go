package database

import "go.g3deon.com/pkgs/fault"

// Dialect is what an engine module tells [DB] about its SQL and its errors.
type Dialect interface {
	// Name is the engine's name: "sqlite", "postgres".
	Name() string

	// Placeholder is the n-th parameter's marker, counting from 1: "?" or "$1".
	Placeholder(n int) string

	// Classify gives an engine error's common code, and the violated key ("users.email") when the
	// engine says which; the zero Code when the error is not one it knows.
	Classify(err error) (code fault.Code, key string)
}
