// Package sqlite is the SQLite engine of [database]: [Open] gives a *database.DB on one database file.
//
// The driver is github.com/mattn/go-sqlite3 v1.14.53, which compiles SQLite 3.54.1 into the program
// with cgo: building needs a C compiler (CGO_ENABLED=1), and this package does not compile without
// cgo (the build error says so). The benchmark that chose it over modernc.org/sqlite and
// ncruces/go-sqlite3 is in the design (docs/superpowers/specs/2026-11-29-database-design.md).
//
// Every pooled connection runs in WAL mode with foreign keys on, a 5 second busy timeout and
// synchronous=NORMAL, and a transaction takes the write lock when it begins, so transactions that read
// and then write wait for their turn instead of failing with "database is locked". These are fixed,
// not settings. The pool keeps as many idle connections as GOMAXPROCS, because every new connection
// pays this setup.
//
// Migrations that rebuild a table other tables reference are safe: the engine runs each migration file
// with foreign keys off and checks the references before it commits (see [database.MigrationGuard]).
//
// Declare time columns TIMESTAMP, the type this engine is tested with: a time.Time written to one is
// scanned back equal to it. Write times in UTC: the driver stores the offset as text, and ORDER BY
// compares text, so times written in different zones do not sort by the instant.
//
//	db, err := sqlite.Open(ctx, sqlite.Config{Path: "app.db"}, logger)
package sqlite
