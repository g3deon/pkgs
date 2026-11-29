// Package logger builds the program's injected *slog.Logger: New takes a writer and a Config of two
// settings, a level and a format. The json format is for machines and the pretty format is for a
// person at a terminal.
//
// What a line says is the caller's: event names and keys follow G3deon's logging guide, and logger
// adds nothing to them.
package logger
