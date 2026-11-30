// Package postgres is the PostgreSQL engine of [database]: [Open] gives a *database.DB on one server,
// the same one the SQLite engine gives, so a repository written for one runs on the other.
//
// The driver is github.com/jackc/pgx/v5 v5.13.0 through database/sql, whose pool this engine uses. It
// is pure Go (no cgo), supports PostgreSQL 14 and later, and is tested on 18.7. The URL is a PostgreSQL
// URL or a key=value string, and pgx's own parameters in it reach pgx (sslmode, search_path,
// default_query_exec_mode, statement_cache_capacity); the engine fixes nothing else: no statement
// timeout (contexts are the timeout) and no connection lifetime. Pool caps the open and the idle
// connections at the same number, 10 when it is 0.
//
//	db, err := postgres.Open(ctx, postgres.Config{URL: cfg.URL, Pool: cfg.Pool}, logger)
//
// What PostgreSQL does differently from SQLite, which a repository that must run on both has to know:
//
// Isolation: InTx runs at PostgreSQL's default, READ COMMITTED, where SQLite's immediate transactions
// serialize writers. A read followed by a write that must not lose an update uses the versioned
// UpdateVersioned (a stale write is ErrConflict), or SELECT ... FOR UPDATE in a qb.Raw.
//
// A failed statement aborts the transaction: after any error inside InTx, PostgreSQL runs nothing more
// in it and the commit fails (ErrQuery), so an error a repository swallows inside a transaction is not
// committed with the rest as it is on SQLite. "Insert unless present" is INSERT ... ON CONFLICT DO
// NOTHING, not a caught ErrUniqueViolation.
//
// Time: declare time columns TIMESTAMPTZ. A time.Time in any zone, with microseconds, comes back Equal
// to it (in the process's local zone). TIMESTAMP drops the zone and is Equal only for UTC.
//
// Parameter types: a parameter PostgreSQL cannot type fails unless it is cast. A qb.Raw that writes
// ":x IS NULL OR id = :x" renders two placeholders for x, so write ":x::bigint" (qb.Raw leaves "::"
// alone).
//
// Upsert and RETURNING need nothing in qb: INSERT ... ON CONFLICT (...) DO UPDATE SET c = excluded.c
// ... RETURNING ... is the same text on SQLite and PostgreSQL, in a qb.Raw.
//
// Migrations: each file runs as one Exec with no arguments, which pgx sends over the simple protocol,
// so a file holds several statements and PL/pgSQL bodies (":=", "$$") as written. DDL is
// transactional, so a failing file leaves no half-created table. CREATE INDEX CONCURRENTLY cannot run
// inside the file's transaction and fails (ErrMigrate). Extensions go in the first migration. Two
// migrators at once: one may fail with ErrMigrate and nothing is applied twice, and neither waits for
// the other, because there is no migration lock. After a migration that changes a column's type, a
// statement the server cached on that table fails once (ErrQuery), and pgx prepares it again on the
// next call.
//
// The key of a unique violation is "table.column": the first column in the error's Detail, which
// reads Key (columns)=(values) already exists, or else, when the role cannot read the columns (Detail
// is empty) or the index is on an expression, the constraint's name by the convention
// <table>_<column>_key. A primary key without Detail gives no key. No password and no row value
// reaches an error or a log line.
package postgres
