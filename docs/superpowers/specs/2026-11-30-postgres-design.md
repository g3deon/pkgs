# database/postgres: design

Status: approved by the founder, 2026-11-30, with the lead engineer's pick on every question (below).

## Intent

`database/postgres` is the PostgreSQL engine of `database`: `postgres.Open` gives the same
`*database.DB` that `sqlite.Open` gives, so a repository written for SQLite runs unchanged on
PostgreSQL. What changes is behind the `Dialect`: `$n` placeholders, PostgreSQL's errors classified
onto the existing `904` codes, and an engine doc that names what PostgreSQL does differently
(isolation, failed statements inside a transaction, time columns). It is for G3deon services in
general (agrotrack and prima-integrations run PostgreSQL), not for Atta's first release. Written from
scratch.

**Goals:** a repository never knows which engine runs; every PostgreSQL error a repository can meet
is a `904` code (unique with its key, foreign key, stale or serialization conflict, deadlock,
timeout, lost connection); no password and no row value in any error or log line; pure Go; tested
against a real server without making `just check` need Docker.
**Non-goals:** `pgxpool` or pgx-native APIs (`COPY`, batches, `LISTEN`); read replicas; PgBouncer
tuning beyond what the URL already passes to pgx; a migration lock (Question 1); fx and
OpenTelemetry modules.
**Anti-goals:** a change to the `database` API for PostgreSQL's sake; a new fault code; a
repository that needs PostgreSQL-only Go code.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| pgx v5 through `database/sql` (`github.com/jackc/pgx/v5/stdlib`), the pool being `database/sql`'s | Fits `database.New(*sql.DB, ...)`, `Query`'s `*sql.Rows` and `MigrationGuard`'s `*sql.Conn`/`*sql.Tx` as they are; loses pgx-native extras nobody here uses; `database/sql` costs some allocations per call | **Recommended** |
| pgx native (`pgxpool`) | Faster and richer, but `database` returns `*sql.Rows`/`sql.Result` and holds `*sql.DB`: the core and the SQLite engine would have to be rewritten behind new row and result types | Rejected: it changes the approved `database` API |
| `lib/pq` | `database/sql` native, but in maintenance mode, and CLAUDE.md names pgx | Rejected |

pgx is the one candidate CLAUDE.md names, and the API decides stdlib over `pgxpool`, so there is
**no benchmark** between libraries. Importing `stdlib` also pulls in `pgxpool`'s modules (`puddle`,
`x/sync`), so the choice does not shrink `go.sum`.

**Verified 2026-11-30** (`go list -m -versions`, the module's files, and probes against
`postgres:18.7-alpine`): `github.com/jackc/pgx/v5` **v5.13.0** (latest; needs Go 1.25+; supports
PostgreSQL 14 and later). Its modules: `jackc/pgpassfile` v1.0.0, `jackc/pgservicefile`
v0.0.0-20240606120523-5a60cdf6a761, `jackc/puddle/v2` v2.2.3, `golang.org/x/sync` v0.22.0,
`golang.org/x/text` v0.41.0. **No cgo:** a program importing `stdlib` builds with `CGO_ENABLED=0`
for `linux/arm64`.

## The API

Module `go.g3deon.com/pkgs/database/postgres`; standard library, `database`, `fault`, pgx.

```go
// Config is the engine's settings; its tags are those config reads.
type Config struct {
	URL  string `env:"DATABASE_URL" required:"true"`           // secret: environment only
	Pool int    `env:"DATABASE_POOL" yaml:"pool" default:"10"` // open connections at most; 0 means 10
}

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error)
```

- `Open` refuses an empty `URL` and a negative `Pool` (`ErrOpen`, `"reason"`), parses the URL with
  `pgx.ParseConfig` (a failure is `ErrOpen` with `"reason", "invalid URL"` and **no cause**: pgx's
  parse error redacts the password only on a best-effort basis), opens `stdlib.OpenDB(*config)`,
  sets `SetMaxOpenConns(pool)` and `SetMaxIdleConns(pool)`, pings, and logs `database.opened` (info,
  `host`, `database`). A ping failure is `ErrOpen` with `host`, `database` and pgx's error as cause
  (its text names user, database and address, never the password; checked). The database is closed
  on every failure. A nil logger panics naming it (`New`'s text) before anything is opened, so no connection leaks.
- The URL is a PostgreSQL URL or `key=value` string; pgx's own parameters in it reach pgx
  (`sslmode`, `search_path`, `default_query_exec_mode`, `statement_cache_capacity`). The engine fixes
  nothing else: no statement timeout (contexts are the timeout), no lifetime.
- Pool: `database/sql` keeps every connection it opens unless capped; `DATABASE_POOL` caps open and
  idle connections at the same number, the guide's default 10.

### The dialect (unexported)

`Name` `"postgres"`; `Placeholder(n)` `"$" + strconv.Itoa(n)`; no `MigrationGuard` (PostgreSQL
changes tables in place inside a transaction, so a migration needs nothing around it).

`Classify`, in this order (what `database.Wrap` has not already caught: no rows, the context's
errors, `driver.ErrBadConn`):

| Error in the chain | Code | Key |
|---|---|---|
| `*pgconn.ConnectError` (a new connection failed: refused, auth, DNS) | `ErrUnavailable` | |
| `*pgconn.PgError` `23505` unique_violation | `ErrUniqueViolation` | see below |
| `23503` foreign_key_violation | `ErrForeignKeyViolation` | |
| `40001` serialization_failure, `40P01` deadlock_detected | `ErrConflict` | |
| `57014` query_canceled (a statement timeout; a canceled context comes back as the context's error) | `ErrTimeout` | |
| class `08` connection_exception, `57P01`, `57P02`, `57P03` (shutdown, restart), `53300` too_many_connections, `55P03` lock_not_available | `ErrUnavailable` | |
| `pgconn.ErrConnClosed`, a `net.Error`, `io.ErrUnexpectedEOF` (the connection died mid-call) | `ErrUnavailable` | |
| anything else (`42P01`, `25P02`, `pgx.ErrTxCommitRollback`...) | zero: `Wrap` makes it `ErrQuery` | |

`ConnectError` is checked before `PgError` because a failed login wraps one (`28P01`).

**The unique key** (`"table.column"`, the first column for an index on several), from the
`PgError`'s fields, never its values:

1. `Detail` reads `Key (<columns>)=(<values>) already exists.` The text between the first `(` and
   the first `)=(` is the column list: the anchor is the parenthesis, not the word `Key`, which a
   server translates with `lc_messages`; columns come before values, so a value holding `)=(`
   cannot reach it. Its first item, if it matches `[a-z_][a-z0-9_]*` (qb's identifiers), gives
   `TableName + "." + column`. Nothing after `)=(` is read.
2. Otherwise (`Detail` is empty when the role cannot `SELECT` the columns or row-level security is
   on; an expression index lists `lower(email)`), the `ConstraintName` by G3deon's naming
   `<table>_<column>_key` gives `table.column`. `<table>_pkey` gives no key.
3. Otherwise no key: `ErrUniqueViolation` still, and `IsUniqueViolation` is false for every key.

Probed on PostgreSQL 18.7: `users_email_key` / `Key (email)=(a@x.com)` → `users.email`;
`users_pkey` / `Key (id)=(1)` → `users.id`; composite `members_org_id_key` / `Key (org_id,
user_id)` → `members.org_id`; partial index as a column; an expression index `profiles_email_key`
on `lower(email)` → `profiles.email` by its name; a role without `SELECT` gets an empty `Detail` →
`users.email` by its name. `PgError.Error()` is `ERROR: <message> (SQLSTATE <code>)` and never
holds `Detail`, so the cause logged by `fault` carries no row values.

### What PostgreSQL does differently (the package doc says it)

- **Isolation.** `InTx` runs at PostgreSQL's default, READ COMMITTED (SQLite's immediate
  transactions serialize writers). A read-then-write that must not lose an update uses the guide's
  versioned `UpdateVersioned` (a stale write is `ErrConflict`), or `SELECT ... FOR UPDATE` in a
  `qb.Raw`.
- **A failed statement aborts the transaction.** After any error inside `InTx`, PostgreSQL runs
  nothing more in it (`25P02`) and the commit fails (`pgx.ErrTxCommitRollback`, `ErrQuery`): an error
  a repository swallows inside a transaction is not "committed with the rest" as on SQLite. "Insert
  unless present" is `INSERT ... ON CONFLICT DO NOTHING`, not a caught `ErrUniqueViolation`.
- **Time.** Declare time columns `TIMESTAMPTZ`: a `time.Time` in any zone with microseconds comes
  back `Equal` (in the process's local zone). `TIMESTAMP` drops the zone and is `Equal` only for UTC.
- **Parameter types.** A parameter PostgreSQL cannot type (`:x IS NULL OR id = :x`, where `qb.Raw`
  renders the repeated name as two placeholders) fails with `42P18` unless cast: `:x::bigint`
  (`qb.Raw` already leaves `::` alone).
- **Upsert and RETURNING** need nothing in `qb`: `INSERT ... ON CONFLICT (...) DO UPDATE SET c =
  excluded.c ... RETURNING ...` is the same text on SQLite and PostgreSQL, in a `qb.Raw`.
- **Migrations.** Each file runs as one `Exec` with no arguments, which pgx sends over the simple
  protocol, so a file holds several statements and PL/pgSQL bodies (`:=`, `$$`) as written. DDL is
  transactional, so a failing file leaves no half-created table. `CREATE INDEX CONCURRENTLY` cannot
  run inside the file's transaction and fails (`ErrMigrate`). Extensions go in the first migration
  (the guide). Two migrators at once: one may fail with `ErrMigrate` and nothing is applied twice
  (needs Shared change 1); none waits for the other (Question 1).
- **After a migration** that changes a column's type, a server's cached statement on that table
  fails once (`0A000`, `ErrQuery`; probed); pgx drops it and the next call prepares it again.

**Probed with the real `database` core** (Shared change 1 applied, 20 rounds each): two `Migrate`
calls released together on a fresh schema end `nil` + `ErrMigrate` every time, and so on a schema
whose history exists; the history holds each version once and each file ran once. Thirty `InTx`
calls whose context expires mid-statement all return `ErrTimeout`, log no `database.rollback.failed`,
and leave the pool working. A role refused at login after `Open` gives a `ConnectError` wrapping
`28000` (so `ConnectError` must be checked before `PgError`).

## Fault codes

None of its own: module `904`, as `docs/ERRORS.md` says for the engines. The mapping is the table
above. No new code is needed: a deadlock and a serialization failure are retryable conflicts
(`ErrConflict`, `Aborted`), whose message ("The record changed since it was read") a client never
sees past its code.

## Tests and the server

- `tests/units/postgres/` (its own module, run by `just check`, no server): what `Open` refuses
  before or without a server (empty URL, negative pool, unparsable URL, a refused port), and that the
  password is in neither the error's text nor its JSON log line.
- `tests/integration/postgres/` (its own module, `//go:build integration`): every behaviour above
  against a real server. The server comes from `POSTGRES_TEST_URL` (a superuser URL: the tests create
  schemas and a role). `TestMain` exits with a message naming the variable when it is unset: a silent
  skip would make a green run mean nothing. Each test runs in a schema of its own
  (`search_path` in the URL), dropped at its end, so tests run in parallel on one database. A small
  TCP proxy in the tests (standard library) drops connections to test lost connections.
- `just integration-postgres [version]` starts `postgres:<version>` (default `18.7-alpine`) in Docker
  on a random local port, waits until it answers over TCP, runs the module with `POSTGRES_TEST_URL`
  set and removes the container. `just integration` skips the module with a printed line when the
  variable is unset. `just check` only vets the module (with the tag), as it does every integration
  module, so it stays green without Docker; pgx needs no cgo, so `CGO_ENABLED=0` changes nothing.

## Files

```text
database/postgres/go.mod        module go.g3deon.com/pkgs/database/postgres; requires database, fault, pgx v5.13.0
database/postgres/doc.go        the package doc: driver and version, what PostgreSQL does differently
database/postgres/postgres.go   Config, Open
database/postgres/dialect.go    the dialect, Classify, the unique key
tests/units/postgres/           its own module: open_test.go
tests/integration/postgres/     its own module, //go:build integration: main_test.go (TestMain,
                                helpers), proxy_test.go, open_test.go, errors_test.go, tx_test.go,
                                migrate_test.go, example_test.go
```

## Shared changes

To land on `main` before the branch is cut.

**1. `database/migrate.go`, `loadMigrations`: a failure to create the history table is
`ErrMigrate`.** Two first migrators on PostgreSQL both pass `CREATE TABLE IF NOT EXISTS` and the
second fails on the catalog's unique index (`23505` on `pg_type`, probed 30 times out of 30), which
`Wrap` makes `ErrUniqueViolation`: the core's promise that "the second fails with ErrMigrate" breaks.
Replace

```go
	if _, err := db.Exec(ctx, createHistory, nil); err != nil {
		return nil, nil, db.Wrap(err, "op", op)
	}
```

with

```go
	if _, err := db.Exec(ctx, createHistory, nil); err != nil {
		// Two first migrators on PostgreSQL both pass IF NOT EXISTS, and the second fails on the
		// catalog's unique index: that is a migrator that lost the race, not a duplicate record.
		return nil, nil, fault.Wrap(db.Wrap(err, "op", op), ErrMigrate, "reason", "history table")
	}
```

and add to `tests/units/database/migrate_guard_test.go`:

```go
// A history table that cannot be created is a failed migration, whatever the engine said, so the
// second of two first migrators fails as Migrate's doc promises; the engine's code stays in the chain.
func TestMigrate_HistoryCreationFails_IsMigrate(t *testing.T) {
	state := &fakeState{execErr: &engineError{kind: "unique", key: "pg_type.typname"}, execErrFor: "CREATE TABLE IF NOT EXISTS schema_migrations"}
	db, _ := newDB(t, &fakeConnector{state: state}, fakeDialect{})

	err := database.Migrate(context.Background(), db, oneFile)

	if got := fault.CodeOf(err); got != database.ErrMigrate {
		t.Errorf("CodeOf(Migrate()) = %v, want ErrMigrate", got)
	}
	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Errorf("Migrate() error = %v, want the engine's ErrUniqueViolation kept in the chain", err)
	}
	if _, err := database.MigrationStatus(context.Background(), db, oneFile); fault.CodeOf(err) != database.ErrMigrate {
		t.Errorf("CodeOf(MigrationStatus()) = %v, want ErrMigrate", fault.CodeOf(err))
	}
}
```

This changes every engine, not only PostgreSQL: on SQLite too, a failure to create the history
table (a timeout, a locked file) now has `ErrMigrate` outermost with its own code kept in the chain,
as a failing file already has. Checked in a copy of the repository: `tests/units/database` passes
with the change, and the new test fails without it.

**2. `database/tx.go`, `InTx`'s doc comment.** Replace

```go
// An InTx inside fn's context joins the outer transaction, with no savepoint: only the outermost
// commits, so an inner InTx whose error the outer fn swallows is committed with the rest. fn's error
```

with

```go
// An InTx inside fn's context joins the outer transaction, with no savepoint: only the outermost
// commits, so an inner InTx whose error the outer fn swallows is committed with the rest on SQLite.
// PostgreSQL runs nothing more in a transaction after a failed statement, and its commit fails
// (ErrQuery). fn's error
```

**3. `justfile`.** In the `integration` recipe, change its comment to `# Run every integration
module under tests/integration (SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL).`
and insert after `echo "== $mod"`:

```bash
        case "$mod" in
            tests/integration/postgres)
                if [ -z "${POSTGRES_TEST_URL:-}" ]; then
                    echo "   skipped: needs PostgreSQL (just integration-postgres starts one)"
                    continue
                fi ;;
        esac
```

and add the recipe (both checked in a copy of the repository: `just integration` prints the skip
line without the variable; `just integration-postgres` started the server, set the URL and removed
the container):

```just
# Run the PostgreSQL integration tests against a throwaway server in Docker (version: an image tag).
integration-postgres version="18.7-alpine":
    #!/usr/bin/env bash
    set -euo pipefail
    name="pkgs-postgres-test-$$"
    docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 "postgres:{{version}}" >/dev/null
    trap 'docker rm -f "$name" >/dev/null' EXIT
    # Over TCP: the image's first start runs a temporary server on the socket only, then restarts.
    for _ in $(seq 1 60); do
        docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
        sleep 1
    done
    docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
    port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
    export POSTGRES_TEST_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
    cd tests/integration/postgres && go test -race -count=1 -tags integration ./...
```

No change to `docs/ERRORS.md` (no new code) or to `just check` (it already only vets integration
modules, and pgx needs no cgo).

## Calls made by the lead engineer

- pgx through `stdlib` and `database/sql`'s pool, not `pgxpool` (the `database` API decides); no
  benchmark (one candidate). pgx v5.13.0.
- `Config` follows the guide's example: `DATABASE_URL` from the environment only (no `yaml` tag, so
  it cannot be sealed in a stage file), `DATABASE_POOL` default 10, `0` read as 10 so a `Config`
  built in code without `config` works.
- `Open` keeps no cause for an unparsable URL (best-effort redaction in pgx); keeps pgx's connect
  error as cause (no password in it, tested). Logs `host` and `database`, never the user or URL.
  pgx reads `PG*` variables and `~/.pgpass` for what the URL leaves out; the engine does not stop it.
- Unique key: `Detail`'s column list first, the constraint name by G3deon's naming second, none for
  a primary key without `Detail`. The approved database design named only the constraint name; it
  cannot give a primary key's column, and `Detail` names columns whatever the index is called.
- `40001` and `40P01` are `ErrConflict`; `57014` is `ErrTimeout`; `55P03` (`NOWAIT`, `lock_timeout`)
  is `ErrUnavailable`, as SQLite's busy is; a failed new connection and a connection lost mid-call
  are `ErrUnavailable`. `pgx.ErrTxCommitRollback` stays `ErrQuery`: it follows an error the
  repository swallowed, a bug.
- READ COMMITTED, not SERIALIZABLE: the guide's concurrency is versioned updates, which READ
  COMMITTED keeps correct, and SERIALIZABLE would make every transaction a possible `ErrConflict`.
- No `MigrationGuard`; no migration lock (Question 1); Shared change 1 makes the race's loser
  `ErrMigrate`.
- Integration tests: a schema per test on one server, `POSTGRES_TEST_URL` required (a loud failure,
  not a skip), PostgreSQL 18.7 only (pgx covers 14+; the recipe takes another tag).
- Server-free `Open` tests live in `tests/units/postgres`, so `just check` exercises the engine.

## Questions for the founder

1. **Should two migrators wait for each other instead of one failing?** Today (with Shared change 1)
   a second `cmd/migrate` started at the same moment fails with `ErrMigrate` and applies nothing
   twice; the guide runs migrate once, as a release step, so that is enough. If several replicas run
   it at start (an init container each), they would need a lock: an optional `MigrationLocker`
   interface on `Dialect` (`LockMigrations(ctx, *sql.Conn) (unlock func(), err error)`) that
   `Migrate` calls on a held connection before reading the history, and PostgreSQL's
   `pg_advisory_lock`. **Recommendation: no lock in v1.**

## Founder decisions (2026-11-30)

1. No migration lock in v1: the second of two simultaneous migrators fails with `ErrMigrate`.
