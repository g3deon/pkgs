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
// Importing this package registers the driver under the name "libsql" with database/sql, which is what
// lets a tool or a test open a plain *sql.DB with sql.Open("libsql", url) and give its errors to
// [database.DB.Wrap]: they get the codes the engine's own calls get. A program that goes through [Open]
// never needs it.
//
// # URL and token
//
// Config.URL must be http:// or https:// (https:// for Turso Cloud; whether a plain http:// is allowed
// is the caller's policy for its stage). A ws://, wss://, libsql:// or file: URL is refused with
// [database.ErrOpen]: WebSocket statements run alone, so [database.Migrate] fails on them, and a file is
// not a remote database. A URL with a user name, a password or a query is refused as well: the token
// belongs in Config.AuthToken, which the driver sends as an Authorization header and never in the URL,
// where a proxy or an error message could print it.
//
// How a URL is read: the scheme may be written in any case; a trailing slash is fine; a fragment is
// ignored; a path is passed to the driver as it is (sqld answers 404 on any, so [Open] fails with the
// server's answer); a space before or after the URL, and a port that is not a number or is 0, are
// "invalid URL". Open does not trim: a value read from a file or the environment is the caller's to clean.
//
// Neither the URL nor the token is ever logged or put in an error. A refusal of the URL names a fixed
// reason ([database.ErrOpen] with the pair "reason": "empty URL", "invalid URL", "URL scheme is not http
// or https", "URL has no host", "URL has credentials", "URL has a query"). A failure after the URL is
// accepted (the server cannot be reached, answers an HTTP error or enforces no foreign keys) names the
// server's host and port in the pair "host", as PostgreSQL's and the object store's do: the address of
// a server is not a secret, and the operator needs to see which one failed. The log line of a success,
// "database.opened", names it too.
//
// # Configuration
//
// Config.Pool is the most connections the pool opens, each one a stream on the server; 0 means 10, and a
// negative value is refused with [database.ErrOpen] (reason "negative pool"). A nil logger panics, as in
// every engine ([database.New]): it is a wiring mistake, found at start.
//
// The driver sends every request through [net/http.DefaultClient] and takes no client of its own, so
// the HTTP connections under the pool are [net/http.DefaultTransport]'s, which keeps 2 idle connections
// per host. With more than 2 queries at once the rest open a new TCP connection each: a TLS handshake
// per query and sockets left in TIME_WAIT (a benchmark ran a Mac out of ephemeral ports). The engine
// does not change a value the whole process shares; a program that runs queries in parallel raises it
// to its Pool once, at start, before any request:
//
//	if t, ok := http.DefaultTransport.(*http.Transport); ok {
//		t.MaxIdleConnsPerHost = 10 // the Pool
//	}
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
// # Migrations
//
// [database.Migrate] and [database.MigrationStatus] work as documented there: the file names
// (NNNN_<name>.up.sql), the checks, the transaction per file and the history table, schema_migrations,
// are the same on every engine. Write string literals with single quotes: Turso Cloud, unlike sqld,
// rejects a double-quoted literal as a column name that does not exist.
//
// Migrate works on Turso Cloud as on sqld (checked 2026-12-04 with a rebuild of a table that a child
// references with ON DELETE CASCADE, which loses its rows if foreign keys are on). Cloud closes a
// stream when a statement ends outside a transaction, and SQLite ignores PRAGMA foreign_keys inside
// one, so the engine sends the pragma and the BEGIN in one request, on one stream; Cloud then closes
// the stream at the COMMIT and the setting goes with it, and on sqld the engine turns it back on.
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
// A commit ends with the context the transaction began with: if it ends first, the call returns
// [database.ErrTimeout] or [database.ErrCanceled], and whether the server committed is unknown (the
// connection is discarded). A rollback runs even when that context is over, and gives up after 5
// seconds. The driver's own Commit and Rollback wait without a limit; the engine does not use them.
//
// # Errors
//
// The driver's error texts hold the statement, the failed request's URL or a proxy's page, so the engine
// keeps none of them: an error that carries SQLite's own message keeps that message and nothing before
// it ("SQLite error: UNIQUE constraint failed: users.email"), and any other becomes a fixed text. The
// message is classified by its fixed phrases, as the SQLite engine classifies by result codes: a unique
// violation (with the key "table.column", the first column of a composite index), a foreign key
// violation, and a locked or busy database. NOT NULL and CHECK are [database.ErrQuery], as on the SQLite
// engine, and so is a trigger's RAISE(ABORT, ...), with one limitation: the server's answer carries no
// extended result code (Hrana gives the primary SQLITE_CONSTRAINT for every constraint, and the driver
// drops even that), so a trigger whose message imitates SQLite's own ("UNIQUE constraint failed:
// users.email", "FOREIGN KEY constraint failed", "database is locked") is classified as SQLite's. Write
// a trigger's messages in your own words.
//
// A network failure, a refused or expired token (HTTP 401 or 403), a rate limit and any 5xx are
// [database.ErrUnavailable]. The server ending a transaction is [database.ErrTimeout], which says to run
// the transaction again: sqld's "Transaction timed out" (see Transactions), and a transaction left idle
// for more than about 10 seconds, which the server rolls back: sqld answers the next statement with a
// 400 that has no body, and Turso Cloud with its own message ("interactive transaction was rolled back
// because the stream was idle for too long") and then a stream that is gone. Cloud's words come from a
// measurement of 2026-12-04, not from a run that repeats. Any other 400 or 404 is [database.ErrQuery].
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
