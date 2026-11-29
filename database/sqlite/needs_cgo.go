//go:build !cgo

package sqlite

// The driver's error type exists only with cgo, so without it the package would fail with a list of
// undefined sqlite3 names. This one undefined name, listed first, says why.
var _ = database_sqlite_needs_cgo_and_a_C_compiler
