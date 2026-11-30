// Package turso is the Turso engine of [database]: [Open] gives a *database.DB on one local database
// file run by Turso Database, the Rust rewrite of SQLite that reads and writes SQLite's file format.
//
// The driver is turso.tech/database/tursogo v0.8.4, which is pre-1.0: its README asks users to keep
// backups. It needs no cgo: it loads a Rust library embedded in the binary (16 to 21 MB) with purego,
// writing it to the user cache directory the first time a file is opened (set TURSO_GO_CACHE_DIR when
// the file system is read-only). The binary is still dynamically linked: at run time it needs a glibc
// loader and libgcc_s, so it runs on debian:bookworm-slim and distroless/cc but not on distroless/static
// or distroless/base. On Alpine, build with -tags musl and install the gcompat and libgcc packages.
//
// Only one process can use a file at a time: while one has it open, another's [Open] fails with
// [database.ErrOpen]. The pool always keeps a connection, so the lock lasts as long as the
// *database.DB, except when a ROLLBACK fails: that connection is discarded, and the lock is released
// until the pool opens another. A migration command (cmd/migrate) therefore runs while the service
// is stopped, and two replicas cannot share a volume.
//
// Every pooled connection runs in WAL mode with foreign keys on, a 5 second busy timeout and
// synchronous=NORMAL, and a transaction takes the write lock when it begins, so transactions that read
// and then write wait for their turn instead of failing with "database snapshot is stale". These are
// fixed, not settings; the driver's own defaults give none of them but WAL and the busy timeout.
//
// A Path with a '?' is refused with [database.ErrOpen]: the driver would read what follows as its own
// options and open another file, where the SQLite engine opens the file named.
//
// Declare time columns TIMESTAMP and write times in UTC, as with the SQLite engine. Turso refuses
// WITHOUT ROWID tables.
//
//	db, err := turso.Open(ctx, turso.Config{Path: "app.db"}, logger)
package turso
