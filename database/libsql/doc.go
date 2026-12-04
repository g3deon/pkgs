// Package libsql is the libSQL engine of [database]: [Open] gives a *database.DB on a remote libSQL
// database, Turso Cloud in production and sqld (libSQL's server) on a developer's machine.
//
// # The driver
//
// The driver is github.com/tursodatabase/libsql-client-go, pinned at v0.0.0-20260528064733-9d5d30a29a60.
// Upstream has deprecated it (its README says so) and tags no versions, so the pin is a decision of the
// founder, not an oversight: the exit is another driver, and replacing it changes only this module, whose
// integration suite (tests/integration/libsql, run by `just integration-libsql` against sqld 0.24.33
// pinned by digest) is the safety net. No other module imports the driver.
//
// # URL and token
//
// Config.URL must be http:// or https:// (https:// for Turso Cloud; whether a plain http:// is allowed
// is the caller's policy for its stage). A ws://, wss://, libsql:// or file: URL is refused with
// [database.ErrOpen]: WebSocket statements run alone, so [database.Migrate] fails on them, and a file is
// not a remote database. A URL with a user name, a password or a query is refused as well: the token
// belongs in Config.AuthToken, which the driver sends as an Authorization header and never in the URL,
// where a proxy or an error message could print it. Neither the URL nor the token is ever logged or put
// in an error: the log line names the host, and an error names a fixed reason.
//
// # What the engine guarantees
//
// Open asks the server for PRAGMA foreign_keys and refuses a server that answers anything but 1, because
// SQLite's setting belongs to the connection and the engine does not set it on each (that would be a
// request per connection); sqld starts every connection with it on. Migrations that rebuild a table
// other tables reference are safe: each file runs with foreign keys off and the references are checked
// before it commits (see [database.MigrationGuard]), on the one connection Migrate keeps for the file.
//
// Declare time columns TIMESTAMP and write times in UTC, as with the SQLite engine.
//
// # Transactions
//
// A transaction is a stream on the server and holds one pooled connection; a call made with another
// context uses a different connection, and waits when the pool is full. It begins with a plain BEGIN: the write lock is taken at the first
// write, and a transaction that read before another one committed fails at its write with "database is
// locked", which is [database.ErrUnavailable], as the SQLite engine reports a busy database. The engine
// retries nothing: the caller decides whether to run the transaction again. sqld ends a transaction that
// holds the write lock for more than 5 seconds while another writer waits, and the engine reports the
// commit that finds it so as [database.ErrTimeout]; keep transactions short.
//
// After a statement fails the server may already have ended the transaction, and the rollback that
// follows is answered "no transaction is active": the engine treats that answer as a rollback done, so
// [database.DB.InTx] does not log a warning for it.
//
// # Errors
//
// The driver's error texts hold the statement, the failed request's URL or a proxy's page, so the engine
// keeps none of them: an error that carries SQLite's own message keeps that message and nothing before
// it ("SQLite error: UNIQUE constraint failed: users.email"), and any other becomes a fixed text. The
// message is classified by its fixed phrases, as the SQLite engine classifies by result codes: a unique
// violation (with the key "table.column", the first column of a composite index), a foreign key
// violation, and a locked or busy database. NOT NULL, CHECK and a trigger's RAISE(ABORT, ...) are
// [database.ErrQuery], as on the SQLite engine. A network failure, a refused or expired token (HTTP 401
// or 403), a rate limit and any 5xx are [database.ErrUnavailable].
//
// # Limits
//
// The driver gives [database.DB.Ping] nothing to call (its own ping is one database/sql never uses), so
// the engine's connection answers a ping with SELECT 1. The driver sets no timeout of its own on a
// request: bound every call, Open included, with a context.
//
// A usage block, from tests/units/libsql/example_test.go:
//
//	db, err := libsql.Open(ctx, libsql.Config{
//		URL:       os.Getenv("DATABASE_URL"),        // https://<database>-<org>.turso.io
//		AuthToken: os.Getenv("DATABASE_AUTH_TOKEN"), // sent as a header, never in the URL
//	}, logger)
package libsql
