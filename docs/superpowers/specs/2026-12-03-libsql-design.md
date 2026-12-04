# database/libsql: design

Status: built 2026-12-03 from the lead engineer's brief and a spike run the same day; the calls below
are the backend engineer's where the brief was silent, for the lead engineer and the founder to
overrule.

## Intent

`go.g3deon.com/pkgs/database/libsql` is the engine of `database` for a **remote** libSQL database:
Turso Cloud in production and `sqld` (libSQL's server) locally. `libsql.Open` gives the same
`*database.DB` as `sqlite.Open`, `turso.Open` and `postgres.Open`; a repository written for `database`
runs on it unchanged. Faults, transactions and migrations behave as on SQLite, and where the server or
the driver differs (below) the engine makes up for it.

**Goals:** the `database` contract on a remote libSQL (904 faults, `InTx`, `Migrate` with the foreign
key guard); a token that never sits in a URL; no statement, URL or token in any error or log line.
**Non-goals:** embedded replicas and sync (`turso` and `go-libsql` own local files); WebSocket
(`ws://`, `wss://`) and `file:` URLs; retries (the caller's); a new fault code; environment policy such
as requiring `https` in production (the caller's, per stage).

## The driver, checked (2026-12-03)

`github.com/tursodatabase/libsql-client-go` at `v0.0.0-20260528064733-9d5d30a29a60`, driver name
`libsql`. Upstream deprecated it and tags no versions; **the founder decided to pin it**. The exit is a
different driver: only this module changes, and `tests/integration/libsql` against the pinned sqld is the
safety net. Server for tests: `ghcr.io/tursodatabase/libsql-server` pinned by digest (sqld 0.24.33).

| Fact | Finding | The engine |
|---|---|---|
| `http://`, `https://` | Interactive transactions and multi-statement SQL work | The only schemes accepted |
| `ws://`, `wss://` | Refuse multi-statement SQL, so `database.Migrate` fails; their errors read `unable to execute <sql>: SQLite error: ...` | Refused at `Open` |
| `file:` | Delegates to another registered SQLite driver | Refused at `Open` |
| `libsql://` | The driver turns it into https (or http with an explicit port) | Refused: the caller names the scheme |
| Token | `?authToken=` in the URL, or `WithAuthToken` on a connector; the driver forbids the first with the second | `WithAuthToken`: an `Authorization: Bearer` header, never in a URL |
| `db.Ping()` | The driver's methods are `Ping()` and `PingContext()`; `database/sql` looks for `Ping(ctx)`, so **the ping is a no-op**: `Ping` is nil with the server down | The engine's connection implements `driver.Pinger` with `SELECT 1` |
| Errors | Plain strings, no codes. HTTP: `failed to execute SQL:\nSQLite error: UNIQUE constraint failed: p.e`; a parse error quotes the SQL; a transport error holds the URL; a non-200 holds the body | A connector wrapper keeps only SQLite's message (after the last `SQLite error: `) or a fixed text, see below |
| Foreign keys | A per-connection PRAGMA; sqld starts every connection with it on | `Open` reads `PRAGMA foreign_keys` and refuses anything but 1 |
| Migration guard | `PRAGMA foreign_keys=OFF`, `foreign_key_check` and `=ON` work, and the stream (one pooled connection) keeps the setting between statements | `MigrationGuard` as the SQLite engine's |
| `BEGIN` | A plain `BEGIN`; the write lock comes at the first write | Kept: no `BEGIN IMMEDIATE` |
| Concurrent writers | One that read before another committed fails at its write with `database is locked`; an autocommit write waits for a holder, 5 seconds at most | Classified `ErrUnavailable`; no retry in the engine |
| Held transaction | With another writer waiting, sqld ends a transaction held longer than 5 seconds and the `COMMIT` fails with `Transaction timed out`; without a waiter nothing happens | Classified `ErrTimeout` |
| Rollback | After a failed statement the server may already have ended the transaction: `ROLLBACK` fails with `cannot rollback - no transaction is active`, and `database.InTx` logs `database.rollback.failed` | The wrapper's `Rollback` reports it as done |

## The API

```go
package libsql

type Config struct {
	URL       string `env:"DATABASE_URL" required:"true"`           // secret: environment only
	AuthToken string `env:"DATABASE_AUTH_TOKEN"`                    // secret: environment only
	Pool      int    `env:"DATABASE_POOL" yaml:"pool" default:"10"` // open connections at most; 0 means 10
}

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error)
```

`Open` fails with `database.ErrOpen` and a `reason` that is always a fixed text, never the value:
`empty URL`, `invalid URL`, `URL scheme is not http or https`, `URL has no host`, `URL has credentials`,
`URL has a query`, `negative pool` (with `pool`), `foreign keys are off` (with `host`); a server that
cannot be reached or refuses the token is `ErrOpen` with `host` and the sanitized cause. The success
line is `database.opened` with `host`.

Files: `libsql.go` (`Config`, `Open`, URL rules), `connector.go` (the wrapper), `errors.go` (the
sanitizer), `dialect.go` (`Classify`), `guard.go` (`MigrationGuard`), `doc.go`.

### What the error filter keeps

The driver's text holds the statement, the URL or a proxy's page, and `database.Wrap` keeps the cause
"for the log". So the connector's wrapper replaces every error of the driver, in `ExecContext`,
`QueryContext`, `BeginTx`, `Commit`, `Rollback`, `Prepare*` and the rows' result sets:

- the context's errors and `driver.ErrBadConn` come back as themselves (`database/sql` and `Wrap` read them);
- a net error: `libsql: the server cannot be reached`, `ErrUnavailable`;
- the innermost error's text, from its last `SQLite error: ` on, as it is (`SQLite error: UNIQUE
  constraint failed: users.email`: the schema's names and a trigger's own message, never a row's value);
- `error code NNN:`: `libsql: the server answered HTTP NNN`, `ErrUnavailable` for 401, 403, 429 and 5xx;
- `Transaction timed out`: `ErrTimeout`;
- a parser error: its position, not its quote;
- anything else: `libsql: the request failed`.

### Classification (`Classify`)

By the phrase after `SQLite error: `, whatever precedes it (so the WebSocket form reads the same):

| Phrase | Code | Key |
|---|---|---|
| `UNIQUE constraint failed: t.c[, t.c2]` | `ErrUniqueViolation` | first `t.c`; none for an index on an expression (`index '...'`), as the SQLite engine |
| `FOREIGN KEY constraint failed` | `ErrForeignKeyViolation` | |
| `database is locked`, `database is busy`, `database table is locked` | `ErrUnavailable` | |
| anything else, `NOT NULL`, `CHECK` and a trigger's `RAISE` included | none, so `ErrQuery` | the SQLite engine maps none of them |

## Fault codes

None of its own: the engines share module 904 (`docs/ERRORS.md`). The brief said to register a module
number for libsql; no failure here is anything but `904xx`, so `918` is left free and the registry's
sentence about the engines names `database/libsql`.

## Tests

- `tests/units/libsql`: no server. A fake of sqld's Hrana-over-HTTP endpoint (`fake_test.go`) answers
  the driver, so the unit suite runs the real driver through the engine: the configuration tags, the
  URL refusals (no secret in an error or a log), the classification table with the HTTP and WebSocket
  forms, the sanitizer (no statement, URL, token or body in any text), the token as a header only, the
  ping, the pool cap, the rollback warning, the guard's statement order, and the examples.
- `tests/integration/libsql`, tag `integration`, `LIBSQL_TEST_URL`; each test skips when it is unset.
  The tests share one sqld and run one at a time: each starts by dropping everything in it. `just
  integration-libsql` starts the pinned container.

## Calls made by the backend engineer

1. No `go.work` and no `replace` in the module; the test modules `replace` the siblings, as the others do.
2. `Pool` (default 10) as PostgreSQL's: one connection is one stream on the server.
3. A URL with credentials or a query is refused, not passed to the driver.
4. The error filter (above) goes beyond the brief's "classify", because the driver's text holds SQL.
5. `libsql://` is refused with `ws` and `file`, since it is not http(s).
6. No `BEGIN IMMEDIATE`, no retry; the busy code is `ErrUnavailable`, as SQLite's and Turso's engines.
7. `Transaction timed out` is `ErrTimeout`.

## Left for the lead engineer

- `database.InTx` has no hook for a benign rollback error; the engine does it in the connector. A hook in
  `database` would let any engine say it from its dialect, but that is a change to `database`.
- `docs/progress.svg` and the README's test counts are not redrawn (`just progress` needs cgo and a
  Linux or macOS shell); the libSQL integration module needs a server, so it would be left out of the
  picture like PostgreSQL's.
- `CLAUDE.md`'s state paragraphs do not mention this module yet.
