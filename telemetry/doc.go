// Package telemetry builds a program's OpenTelemetry providers (traces, metrics and logs) once, in the
// composition root, and hands them to the code that instruments itself. It is off by default: with
// Config.Enabled false, the providers are OpenTelemetry's no-ops, so code never checks whether
// telemetry is on, and turning it on is a setting, never a code change.
//
// No OpenTelemetry global is ever set or read: a program passes the providers where they are needed.
// The package reads no environment variable either; config fills Config from the environment and
// the stage's file.
package telemetry
