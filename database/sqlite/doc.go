// Package sqlite is the SQLite engine of [database]: [Open] gives a *database.DB on one database file.
//
// The driver is github.com/mattn/go-sqlite3 v1.14.53, which compiles SQLite 3.54.1 into the program
// with cgo: building needs a C compiler (CGO_ENABLED=1), and a program built without cgo fails when it
// opens. The benchmark that chose it over modernc.org/sqlite and ncruces/go-sqlite3 is in the design
// (docs/superpowers/specs/2026-11-29-database-design.md).
//
// Every pooled connection runs in WAL mode with foreign keys on, a 5 second busy timeout and
// synchronous=NORMAL, and a transaction takes the write lock when it begins, so transactions that read
// and then write wait for their turn instead of failing with "database is locked". These are fixed,
// not settings.
//
// Declare time columns TIMESTAMP: the driver scans a time.Time back, equal to the one written, only
// from a column declared so.
//
//	db, err := sqlite.Open(ctx, sqlite.Config{Path: "app.db"}, logger)
package sqlite
