# database/turso: design

Status: approved by the founder, 2026-11-30, with the lead engineer's pick on every question (below).

## Intent

`go.g3deon.com/pkgs/database/turso` is the Turso engine of `database`: `turso.Open` gives the same
`*database.DB` as `sqlite.Open`, on a local database file run by Turso Database (the Rust rewrite of
SQLite, file-compatible with it), through `turso.tech/database/tursogo`. A repository written for
`database` runs on it unchanged. Faults, transactions and migrations behave as they do on SQLite;
where the driver differs (listed below), the engine makes up for it. Written from scratch
(`CLAUDE.md`). It is for G3deon services after Atta's first release.

**Goals:** the `database` contract on a Turso file, met the way `database/sqlite` meets it (foreign
keys on every connection, read-then-write transactions that wait their turn, migrations that can
rebuild a referenced table, the 904 codes); a build with no C compiler (`CGO_ENABLED=0`).
**Non-goals:** Turso Cloud sync (push/pull, embedded replicas) and remote-only access (Question 1);
Turso's experimental features (MVCC and `BEGIN CONCURRENT`, encryption at rest, `WITHOUT ROWID`,
`io_uring`); a benchmark (one candidate, named by the founder); fx and OpenTelemetry modules.
**Anti-goals:** a repository that imports the driver; a pool connection with foreign keys off; a
panic from the driver's library loader reaching the program; new 904 codes.

## The driver, checked (2026-11-30)

`go list -m -versions` and the module's source, plus probes on darwin/arm64 (Go 1.26.0) and in
linux/arm64 containers:

| Fact | Finding |
|---|---|
| Module | `turso.tech/database/tursogo` exists; latest **v0.8.4** (2026-11-20); `v0.9.0-pre.6` exists. Pre-1.0; its README asks users to keep backups |
| How it calls Turso | `github.com/ebitengine/purego` v0.9.1 into a Rust library from `github.com/tursodatabase/turso-go-platform-libs` v0.8.4, embedded for the build's platform (darwin amd64/arm64, linux amd64/arm64 glibc and `-tags musl`, windows amd64), written to `$TURSO_GO_CACHE_DIR` or the user cache dir (`~/.cache/turso-go/<hash>/`) at the first open |
| cgo | **Not needed.** Builds for linux amd64/arm64 with `CGO_ENABLED=0`, and runs; tests run with and without cgo, and under `-race` |
| Run time on Linux | The binary is dynamically linked even without cgo (purego): runs on `debian:bookworm-slim` and `gcr.io/distroless/cc-debian12`; fails on `distroless/static` (no loader) and `distroless/base` (no `libgcc_s.so.1`); Alpine needs `-tags musl` and the `gcompat` and `libgcc` packages. Checked on arm64 only |
| Size | The library adds 16–21 MB to the binary (15.8 MB darwin/arm64, 20.7 MB linux/amd64) |
| `database/sql` | Registers `"turso"`; exports `NewConnector(dsn, WithBusyTimeout(ms))`, a `driver.Connector`. DSN `<path>[?_busy_timeout=…&experimental=…]` |
| Local file | Yes, WAL journal; SQLite dialect (`sqlite_version()` is `3.50.4`); `?` placeholders; DDL is transactional; one `Exec` runs a multi-statement script |
| Remote | No remote-only (libSQL `libsql://`) mode. `NewTursoSyncDb` keeps a local file synced with Turso Cloud by `Push`/`Pull`, and returns its own `*sql.DB` (its connector is unexported) |
| Alternatives | `github.com/tursodatabase/libsql-client-go` is deprecated (its README); `github.com/tursodatabase/go-libsql` (untagged, last commit 2026-04-24) needs cgo and serves libSQL embedded replicas. Not needed for a local engine |

**Where Turso differs from SQLite** (what the engine handles, each tested):

| SQLite (`mattn`) | Turso (`tursogo` v0.8.4) | The engine |
|---|---|---|
| Errors carry extended result codes | Sentinels only: `ErrTursoConstraint`, `ErrTursoBusy`, …, text after them | Classifies by sentinel, then by the message's fixed text |
| Composite unique: `UNIQUE constraint failed: t.a, t.b` | `UNIQUE constraint failed: t.(a, b)` | Key is `t.a` |
| Expression index: named by the index | `UNIQUE constraint failed: t.lower (c)` | No key |
| DSN `_foreign_keys`, `_synchronous`, `_txlock` | Foreign keys **off** on each new connection; `synchronous` FULL; `BeginTx` always sends plain `BEGIN` | A connector sets foreign keys and `synchronous=NORMAL` on every connection and begins with `BEGIN IMMEDIATE` |
| Concurrent read-then-write with `BEGIN` waits (immediate) | With plain `BEGIN`, 8×25 transactions lose 27 of 200 to `database snapshot is stale` | `BEGIN IMMEDIATE`: 200 of 200 commit |
| The driver rolls back after a failed `COMMIT` | A failed `COMMIT` (a deferred foreign key) leaves the transaction open on the connection | Rolls back after a failed `COMMIT` |
| `PRAGMA foreign_key_check` lists orphans | Returns no rows, silently | The migration check queries each foreign key itself (`pragma_foreign_key_list`) |
| Many processes share a file (WAL) | **One process at a time**: while a process has a connection open, another's open fails, `Locking error: … File is locked by another process` | The pool always keeps a connection, so the lock lasts as long as the `*DB`; a second process gets `ErrOpen`; documented (Question 2) |
| Library linked at build time | Loaded at first open; a load failure **panics** inside a `sync.Once`, and every later open dereferences nil | The connector recovers it into an error: `ErrOpen` |

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| `tursogo`'s connector wrapped by the engine's own `driver.Connector`, which sets each connection up and owns `BEGIN IMMEDIATE`/`COMMIT`/`ROLLBACK`; `sql.OpenDB` of it into `database.New` | About 60 lines of driver plumbing; every SQLite guarantee kept; no change to `database` | **Recommended** |
| `sql.Open("turso", dsn)` as the driver ships | No plumbing; foreign keys off on every pool connection, and concurrent transactions fail with stale snapshots | Rejected: breaks the `database` contract |
| `go-libsql` (cgo) for local files and Turso Cloud replicas | Remote replicas now; cgo, untagged, not the named candidate | Rejected for v1; revisit only if Question 1 asks for Cloud and `tursogo` sync cannot serve it |

## The API

Module `go.g3deon.com/pkgs/database/turso`, package `turso`; standard library, `database`, `fault`
and `turso.tech/database/tursogo` v0.8.4.

```go
type Config struct {
	Path string `env:"DATABASE_PATH" yaml:"path" required:"true"` // the database file
}

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error)
```

The same surface as `database/sqlite`, so a program switches engines by its composition root alone.

- `Open` opens the file (created if missing; its directory must exist) through the engine's connector,
  keeps `max(2, GOMAXPROCS)` idle connections (as `sqlite`), pings, logs `database.opened` (info,
  `path`, as `sqlite`). An empty `Path`, and one containing `?` (the driver cuts the DSN there and reads the rest as options, so
  it would open another file), are `ErrOpen` without touching the disk; any other
  failure, including a file another process holds and a library that cannot load, is
  `fault.Wrap(err, database.ErrOpen, "path", cfg.Path)` with nothing left open.
- **Every connection** the pool opens runs `PRAGMA foreign_keys=ON` and `PRAGMA synchronous=NORMAL`,
  with a busy timeout of 5000 ms (`tursogo.WithBusyTimeout(5000)`); `journal_mode` is already `wal`.
  A setup failure closes that connection and is the error of whatever asked for it.
- **Transactions** begin with `BEGIN IMMEDIATE` (the write lock at the start, as `sqlite`), so
  read-then-write transactions wait their turn instead of failing. `driver.TxOptions` are ignored:
  `database` never passes any. A failed `COMMIT` is followed by `ROLLBACK` on the same connection, and
  the commit's error is returned, so a connection never goes back to the pool inside a transaction.
- **A panic** from the driver while connecting (its library loader) is recovered into
  `fault.New(database.ErrOpen, "panic", <the panic's text>)`, in `Open`'s ping and in `database/sql`'s
  background opener alike.
- The pool sets no idle time or lifetime, so it never drops to zero connections and the file's lock
  lasts as long as the `*DB` (with none open, another process could take it), except when a ROLLBACK
  fails: that connection is discarded and the lock is released until the pool opens another.
- **The dialect:** `Name` `"turso"`, `Placeholder` `"?"`, `Classify` below. It implements
  `database.MigrationGuard`: `PRAGMA foreign_keys=OFF` before, the check below in the transaction,
  `PRAGMA foreign_keys=ON` after (`database` discards the connection if that fails).
- **The migration check**, in place of `PRAGMA foreign_key_check`: it lists every foreign key of every
  table (`sqlite_schema` joined with `pragma_foreign_key_list`, grouped by table and key `id`, columns
  in `seq` order; a key whose `to` is empty text names the parent's primary key, from `pragma_table_info`
  where `pk > 0`, in `pk` order) and, per key, runs
  `SELECT 1 FROM "child" AS c WHERE c."c1" IS NOT NULL AND … AND NOT EXISTS (SELECT 1 FROM "parent" AS p WHERE p."p1" = c."c1" AND …) LIMIT 1`
  (identifiers quoted with `"`, a `"` inside doubled; both tables aliased, or a key that references its
  own table would compare each row with itself). A row, a missing parent table, or a parent
  without the columns to compare is `fault.New(database.ErrMigrate, "table", child)`: the child table
  only, never a row's values. A reference with any NULL column is not checked (SQLite's rule).
- `doc.go` says: the driver and its version; no cgo, but a glibc loader and `libgcc_s` at run time
  (the images above), `-tags musl` with `gcompat` on Alpine; the library is written to the cache dir
  at the first open (`TURSO_GO_CACHE_DIR` for a read-only file system); **one process per file**, so
  `cmd/migrate` runs while the service is stopped; time columns `TIMESTAMP` in UTC (as `sqlite`);
  `WITHOUT ROWID` tables are refused by Turso.

### Classification

`Classify(err)` (the `database.Dialect` method); the message is matched only after the sentinel:

| `errors.Is` | Message holds | Code | Key |
|---|---|---|---|
| `tursogo.ErrTursoConstraint` | `UNIQUE constraint failed: ` | `ErrUniqueViolation` | as below |
| `tursogo.ErrTursoConstraint` | `FOREIGN KEY constraint failed` | `ErrForeignKeyViolation` | none |
| `tursogo.ErrTursoBusy` | | `ErrUnavailable` | none |
| anything else (`NOT NULL`, `CHECK`, syntax…) | | zero: `Wrap` makes it `ErrQuery` | |

The key is read from the text after `UNIQUE constraint failed: `: `t.c` gives `t.c`; `t.(a, b)` gives
`t.a`; the first of a comma-separated list as `sqlite` does; and nothing unless both table and column
are plain identifiers (`[A-Za-z_][A-Za-z0-9_]*`), so an expression index (`t.lower (c)`) gives none.
Context errors, `sql.ErrNoRows` and lost connections are classified by `database.Wrap` before the
dialect is asked; `tursogo` returns `ctx.Err()` itself between steps.

## Fault codes

None new. The engine returns module 904's codes as `database` defines them (`docs/ERRORS.md`):
`ErrOpen` (90409) from `Open`, `ErrUniqueViolation`, `ErrForeignKeyViolation`, `ErrUnavailable` from
`Classify`, `ErrMigrate` (90412, pair `table`) from the migration check; the rest come from
`database` itself.

## Tests

- `tests/integration/turso/` (its own module, `//go:build integration`): the engine on `t.TempDir()`
  files. **No server and no Docker**: Turso runs in the process. Run by `just integration` (which finds
  every module under `tests/integration/`). Two tests re-run the test binary as a child process (a
  `TestMain` role chosen by an environment variable): one holds the file while the child opens it, one
  gives the child an unusable `TURSO_GO_CACHE_DIR`, since the library loads once per process.
- `just check` vets the engine and the integration module (with `-tags integration`) and tests the
  engine module (it has no tests of its own). **With `CGO_ENABLED=0` nothing is skipped**: nothing here
  needs cgo (checked: vet and test pass with `CGO_ENABLED=0`).
- The first run writes the library (about 16–21 MB) to the user cache dir.

## Files

```text
database/turso/go.mod            module go.g3deon.com/pkgs/database/turso; go 1.26.0; requires database, fault v0.0.0 (replace ../, ../../fault), tursogo v0.8.4
database/turso/doc.go            the package doc (what doc.go says, above)
database/turso/turso.go          Config, Open
database/turso/connector.go      the connector, connection and transaction wrappers
database/turso/dialect.go        the dialect: Name, Placeholder, Classify, the key parser
database/turso/guard.go          the MigrationGuard and its foreign-key check
tests/integration/turso/         go.mod, helpers_test.go (TestMain roles), open_test.go, tx_test.go,
                                 errors_test.go, migrate_test.go, example_test.go
```

## Shared changes

None required: no `database`/`qb` change (`database.New` takes the `*sql.DB` that `sql.OpenDB` gives),
no new code in `docs/ERRORS.md` (its 904 line already names `database/turso`), no `justfile` change
(no cgo skip; `integration` finds the new module). One documentation line:

1. `docs/superpowers/specs/2026-11-29-database-design.md`, after the paragraph that begins "The Turso
   column is unverified": add "Superseded by `2026-11-30-turso-design.md`: `tursogo` is a
   `database/sql` driver on a local file only; it has no extended codes, needs `BEGIN IMMEDIATE` and
   foreign keys set per connection by the engine, and has no network errors."

## Calls made by the lead engineer

- v1 is a local file only (Question 1 may add Cloud sync); same `Config` and `DATABASE_PATH` as
  `sqlite`, so engines swap by the composition root.
- The engine wraps the driver's connector rather than using `sql.Open`, to keep `sqlite`'s guarantees:
  foreign keys and `synchronous=NORMAL` per connection, `BEGIN IMMEDIATE`, rollback after a failed
  commit, a recovered loader panic. Busy timeout 5000 ms, written explicitly although it is the
  driver's default.
- Classification by sentinel and fixed message text (the driver has no codes); `NOT NULL` and `CHECK`
  stay `ErrQuery`, as on `sqlite`. Not mapped, for lack of a way to provoke them through the engine:
  `database snapshot is stale` (immediate transactions never produce it) and a lock lost mid-run;
  both fall to `ErrQuery`. `ErrTursoBusy` → `ErrUnavailable` is mapped but not tested: with a 5 s busy
  timeout and immediate transactions no test provokes it in reasonable time.
- The migration check is the engine's own query, because Turso's `foreign_key_check` returns nothing.
  It reads every table at every migration, as `foreign_key_check` does.
- No benchmark: one candidate. No fx or OpenTelemetry module.
- Integration test codes `30461`–`30469` (module `304`, apart from `sqlite`'s `30451`).

## Questions for the founder

1. **Turso Cloud in v1?** `tursogo` has no remote-only mode; its sync keeps a local file and
   pushes/pulls it, and hands back its own `*sql.DB`, so the engine could not set foreign keys or
   `BEGIN IMMEDIATE` on it without an upstream change. Without an answer, v1 is a local file only and
   sync is designed when a service needs it.
2. **One process per file: acceptable?** Turso locks the file for one process, so `cmd/migrate` (a
   release step before the server, by G3deon's guide) runs only after the old server stopped, and two
   replicas cannot share a volume. Without an answer it is
   accepted and documented; if not, the engine waits for a driver that lifts it.

## Concerns

The driver is pre-1.0 (its README asks for backups) and its Go source is generated by a model (the
`.mdx` prompts shipped in the module); the binary grows by 16–21 MB and needs glibc and `libgcc_s` at
run time despite no cgo; Linux was run on arm64 only.

## Founder decisions (2026-11-30)

1. v1 is a local file only; Turso Cloud sync is designed when a service needs it.
2. One process per file is accepted and documented.
