# database, database/qb and database/sqlite: design

Status: approved by the founder, 2026-11-29. cgo is accepted: the fastest SQLite driver in the benchmark wins, `mattn/go-sqlite3` included (founder).

## Intent

A G3deon repository stores and reads its aggregate through one engine-independent handle,
`*database.DB`, with statements built once from a table by `database/qb`; the program's
composition root opens that handle with an engine module (`database/sqlite` now, PostgreSQL and
Turso later). Every error the database gives becomes a `fault` with a common code, so a repository
turns into domain codes only what its domain names and nothing about the engine leaks past it.
Migrations are embedded SQL files applied in order by a program's `cmd/migrate`, never on startup.
The contract comes from G3deon's persistence guide (`g3deon-architecture`,
`references/persistence.md`), whose names this design keeps; it fixes what the guide leaves open.
Written from scratch (`CLAUDE.md`). Atta's server, the first consumer, needs SQLite.

**Goals:** a repository never imports a driver, `database/sql`'s pool or an engine package; one
statement, written once, runs on every engine; a stale write, a duplicate and a missing row are
codes a repository can test for; a SQLite file that serves concurrent requests without
`database is locked`; the SQLite driver chosen by a benchmark kept in the repository.
**Non-goals:** an ORM or struct mapping (repositories `Scan` in the table's column order); joins,
aggregates and pagination in `qb` (a hand-written `qb.Raw` statement covers them until a second
project needs one built); down migrations; schema generation; read replicas; the PostgreSQL and
Turso engines (later, but the `Dialect` below is checked against them); fx and OpenTelemetry
modules (Atta uses neither: `database/fxdatabase` and `database/oteldatabase` are not built).
**Anti-goals:** SQL string literals in a repository; driver text, SQL or a DSN reaching a client;
a program that migrates on startup; `go get go.g3deon.com/pkgs/database` pulling in a SQLite
driver.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| A thin `*DB` over `database/sql`, a `Dialect` per engine, `qb` building statements once with named parameters bound from a `qb.M` | Small; every engine with a `database/sql` driver fits; statements are values tested without a database | **Recommended** (the guide's API) |
| Expose `*sql.DB` and let repositories write SQL with each engine's placeholders | Nothing to build; but a repository is tied to one engine and errors are classified in every repository | Rejected: the guide forbids both |
| An existing builder or ORM (squirrel, goqu, sqlc, GORM) behind the API | Less code; a dependency whose shape leaks (sqlc generates per engine, GORM owns the struct) and that is not the one library this module wraps | Rejected: `database`'s core is standard library only |

## The API

### `database/qb`: statements built once

Package `go.g3deon.com/pkgs/database/qb`, standard library only. A `Statement` holds SQL with its
parameters in order and the parameter names; it knows no engine. Identifiers are quoted with `"`
(standard SQL, accepted by SQLite, PostgreSQL and Turso), so quoting is not the dialect's.

```go
type M map[string]any

type Index struct {
	Name    string   // the name the guide uses: its first column ("user_id")
	Columns []string
}

type TableMetadata struct {
	Name       string
	Columns    []string // in the order a repository scans them
	PrimaryKey []string
	Indexes    []Index
}

type Table struct{ /* unexported */ }

func NewTable(md *TableMetadata) *Table

func (t *Table) Insert() *Statement                              // every column
func (t *Table) Get() *Statement                                 // every column, by primary key
func (t *Table) UpdateVersioned(versionColumn string) *Statement // every non-key column, at the version read; version + 1
func (t *Table) Delete() *Statement                              // by primary key
func (t *Table) SelectByIndexAll(index string) *Statement        // every column, by an index's columns, newest first

func Raw(sql string) *Statement // hand-written; parameters as :name

type Statement struct{ /* unexported, immutable */ }

func (s *Statement) SQL(placeholder func(n int) string) string // n from 1, in order of appearance
func (s *Statement) Names() []string                           // one per placeholder, in order; shared, never modify
```

For `orders` (`id`, `user_id`, `status`, `version`; key `id`; index `user_id`), rendered with `?`:

| Builder | SQL | Names |
|---|---|---|
| `Insert()` | `INSERT INTO "orders" ("id", "user_id", "status", "version") VALUES (?, ?, ?, ?)` | `id user_id status version` |
| `Get()` | `SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "id" = ?` | `id` |
| `UpdateVersioned("version")` | `UPDATE "orders" SET "user_id" = ?, "status" = ?, "version" = "version" + 1 WHERE "id" = ? AND "version" = ?` | `user_id status id version` |
| `Delete()` | `DELETE FROM "orders" WHERE "id" = ?` | `id` |
| `SelectByIndexAll("user_id")` | `SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "user_id" = ? ORDER BY "id" DESC` | `user_id` |

- A composite key or index joins its conditions with ` AND ` and orders by every key column `DESC`
  ("lists are newest first by `id`").
- `Raw` replaces each `:name` (`[A-Za-z_][A-Za-z0-9_]*`) with a placeholder; a name may repeat. It
  skips `'...'` literals (with `''` inside) and `::` (PostgreSQL's cast), so `'10:30'` and
  `x::text` stay as written.
- `qb` panics at program start, as `fault.Define` does, because statements are package-level
  variables and a mistake in them is a bug, not a runtime condition: `NewTable` on an empty name,
  no columns, a repeated column, a key or index column not among the columns or repeated within its
  key or index, an index without columns, an empty or repeated index name, an identifier that is not
  `[a-z_][a-z0-9_]*`; `Get`, `Delete`, `UpdateVersioned`, `SelectByIndexAll` on a table without a key
  ("newest first" needs one); `UpdateVersioned` on a column that is not a column or is in the key;
  `SelectByIndexAll` on an unknown index; `Raw("")`; `Raw` with an unterminated `'`. `qb` cannot
  return `database` faults (`database` imports it), so panicking is also the only consistent choice.

### `database`: the handle

Module `go.g3deon.com/pkgs/database` (packages `database` and `database/qb`); standard library and
`fault`.

```go
// Dialect is what an engine module tells DB about its SQL and its errors.
type Dialect interface {
	Name() string                                  // "sqlite", "postgres", "turso"
	Placeholder(n int) string                      // "?" or "$1"; n from 1
	Classify(err error) (code fault.Code, key string) // an engine error's common code; zero Code if unknown
}

type DB struct{ /* unexported */ }

// New is called by engine modules, never by repositories. It panics on a nil argument.
func New(sqlDB *sql.DB, dialect Dialect, logger *slog.Logger) *DB

func (db *DB) Exec(ctx context.Context, stmt *qb.Statement, args qb.M) (sql.Result, error)
func (db *DB) Query(ctx context.Context, stmt *qb.Statement, args qb.M) (*sql.Rows, error)
func (db *DB) QueryRow(ctx context.Context, stmt *qb.Statement, args qb.M) *Row
func (db *DB) UpdateVersioned(ctx context.Context, stmt *qb.Statement, args qb.M) error

func (db *DB) InTx(ctx context.Context, fn func(ctx context.Context) error) error
func (db *DB) Atomic(ctx context.Context, fn func(ctx context.Context) error) error

func (db *DB) Wrap(err error, args ...any) error
func IsUniqueViolation(err error, key string) bool

func (db *DB) Ping(ctx context.Context) error // for /ready; a fault
func (db *DB) Close() error                   // a fault

type Row struct{ /* unexported */ }

func (r *Row) Scan(dest ...any) error
```

**Running statements.** `Exec`, `Query`, `QueryRow` render the statement with the dialect's
placeholders and bind `args` by the statement's names (extra keys are ignored, so a repository
passes one `values(order)` map to `Insert` and `UpdateVersioned`). A name missing from `args` runs
nothing and is `fault.New(ErrQuery, "argument", name)`. Everything else they return is the engine's
error as it came, `sql.ErrNoRows` from `Row.Scan` included: **every error goes to `db.Wrap`**, which
is the one place that classifies (the guide's rule). `Row` exists because `*sql.Row` cannot carry the
missing-argument fault.

**Versioned writes.** `UpdateVersioned` runs the statement and, when it changed no row, returns
`fault.New(ErrConflict)`: the row was changed since it was read (or deleted; one statement cannot
tell, and the repository read it first).

**Transactions.** `InTx` begins a transaction, puts it in the `ctx` it hands `fn`, commits when `fn`
returns nil and rolls back when `fn` returns an error or panics (the panic goes on). Every
`Exec`/`Query`/`QueryRow`/`UpdateVersioned` made with `fn`'s context joins it; one made with another
context does not. An `InTx` inside `fn`'s context joins the outer transaction (no savepoints): only the
outermost commits. `fn`'s error comes back unchanged (a domain fault stays a domain fault); a failure
to begin or commit comes back already through `Wrap` (`"op", "database.InTx"`), because a use case
calling `Atomic` has no `Wrap` to call; a context that ended before the commit answers `ErrCanceled` or
`ErrTimeout`, whatever `database/sql` returned for the transaction it had already rolled back. A rollback that fails after `fn`'s error is logged
(`database.rollback.failed`, warn) and `fn`'s error is returned. `Atomic` is the same function under
the name the domain's `Transactor` port uses; `*DB` satisfies that port.

**Wrap.** `db.Wrap(err, args...)` (args are `fault` pairs: `"op"`, IDs) returns nil for nil, and
otherwise a fault, chosen in this order:

1. `err` already holds a fault (`fault.Is(err, fault.CodeOf(err))`): that code is kept,
   `fault.Wrap(err, fault.CodeOf(err), args...)`, so a domain fault from `fn` or the `ErrConflict`
   of `UpdateVersioned` keeps its code and gains the pairs.
2. `errors.Is(err, sql.ErrNoRows)`: `ErrNotFound`.
3. `context.DeadlineExceeded`: `ErrTimeout`; `context.Canceled`: `ErrCanceled`.
4. `driver.ErrBadConn`, `sql.ErrConnDone`: `ErrUnavailable`.
5. `dialect.Classify(err)` gives a code: that code. When it also gives a key (`"users.email"`), the
   cause is wrapped in an unexported carrier that remembers it.
6. Anything else: `ErrQuery`.

The driver's text stays as the cause, for the log only: every expected code's message says nothing
about the schema, and the edge never sends a failure's cause.

**Unique violations.** `IsUniqueViolation(err, "users.email")` is true when `err` holds
`ErrUniqueViolation` and the violated key is `users.email`: `table.column`, and for a unique index on
several columns its first column (the guide's naming). The key rides in the unexported carrier,
because `fault`'s context pairs cannot be read back and `Metadata` and `Fields` reach the client. No
`IsForeignKeyViolation(err, key)`: SQLite does not say which key failed.

### Migrations (in package `database`)

```go
type Migration struct {
	Version   int       // NNNN
	Name      string    // the file's name
	Applied   bool
	AppliedAt time.Time // zero when pending
}

func Migrate(ctx context.Context, db *DB, migrations fs.FS) error
func MigrationStatus(ctx context.Context, db *DB, migrations fs.FS) ([]Migration, error)
```

- Files are `NNNN_<name>.up.sql` at the root of `migrations` (the caller passes `fs.Sub` of its
  `embed.FS`), `NNNN` four digits from `0001`, `<name>` `[a-z0-9_]+`. Any other `.sql` file, a
  repeated version or an empty file is `ErrMigrationFiles` (`"file"`) before anything runs; files
  not ending in `.sql` are ignored, except one whose name is a migration's but for its case
  (`0001_x.UP.SQL`), which is `ErrMigrationFiles` too.
- `schema_migrations (version BIGINT PRIMARY KEY, name TEXT NOT NULL, checksum TEXT NOT NULL,
  applied_at TEXT NOT NULL)` is created if missing (SQL that SQLite and PostgreSQL both accept;
  `applied_at` RFC 3339 UTC text, so no engine's time type matters). The checksum is the SHA-256 of
  the file, in hex.
- Before applying, every recorded migration must still be a file with the same checksum; otherwise
  `ErrMigrationChanged` (`"version"`) and nothing runs (the guide: never edit an applied migration).
  A pending version lower than the highest applied one is `ErrMigrationFiles` (`"version"`), not run:
  it was written against an older schema.
- `MigrationStatus` checks files and history exactly as `Migrate` does and returns the same faults;
  on a sound history it lists every file, applied or pending, in order.
- Each pending file runs in its own transaction with its record, in order; the whole file is one
  `Exec` (every candidate driver runs several statements in one `Exec`; the benchmark's gate checks
  it). A failure rolls that file back, keeps the ones before, and is `ErrMigrate` (`"version"`).
  Each applied file logs `database.migration.applied` (info, `version`, `name`, `took`) on the
  `*DB`'s logger. File and record errors go through `Wrap` before they become `ErrMigrate`, so a
  timeout in the middle of a file is `ErrTimeout` as well. Two migrators at once are safe: the second
  fails with `ErrMigrate` when it records a version the first recorded, so nothing is applied twice. `Migrate` and `MigrationStatus` called with the context of an `InTx`
  are `ErrMigrate` (`"reason"`, `"inside a transaction"`) and read nothing: a file would join the
  transaction and no guard could turn foreign keys off in it.
- `MigrationGuard`: an optional interface a `Dialect` implements (`BeforeMigration(ctx, *sql.Conn)`,
  `CheckMigration(ctx, *sql.Tx)`, `AfterMigration(ctx, *sql.Conn)`) when its engine needs the
  connection around a migration. When it does, each file runs on one dedicated connection:
  `BeforeMigration` outside any transaction, the transaction with the file and its record,
  `CheckMigration` before the commit (an error rolls the file back and is `ErrMigrate`), the commit,
  and `AfterMigration` whatever happened (a failure discards the connection and logs a warning,
  `database.migration.restoreFailed` with `version`: the file is committed by then, so it is not an
  error). Its errors and the check's go through `Wrap`, so a timeout there is `ErrTimeout` too. An engine without it
  runs files on the pool. SQLite needs it: rebuilding a table other tables reference (create new,
  copy, drop old, rename) with foreign keys on silently deletes the rows that `ON DELETE CASCADE`
  on it, nulls those that `SET NULL`, and with no action cannot run; and `PRAGMA foreign_keys=OFF`
  does nothing inside a transaction. Its guard is `PRAGMA foreign_keys=OFF` before,
  `PRAGMA foreign_key_check` in the transaction (any row is `ErrMigrate` with the child `"table"`,
  never a row's values), `PRAGMA foreign_keys=ON` after.
- Migrations are functions of `database`, not a method on `*DB`, so the call reads as what it is and
  only `cmd/migrate` makes it; an API that calls it breaks the guide, as before.

### `database/sqlite`: the engine

Module `go.g3deon.com/pkgs/database/sqlite`; standard library, `database`, `fault` and the driver
the benchmark picks.

```go
type Config struct {
	Path string `env:"DATABASE_PATH" yaml:"path" required:"true"` // the database file
}

func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error)
```

- `Open` opens (creating the file if missing; its directory must exist), sets on **every pooled
  connection** `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=5000`, `synchronous=NORMAL`,
  makes transactions take the write lock when they begin (`BEGIN IMMEDIATE`), pings, and logs
  `database.opened` (info, `path`). Any failure is `ErrOpen` (`"path"`), with the database closed.
  An empty `Path` is `ErrOpen` without touching the disk.
- The pool keeps `database/sql`'s defaults except idle connections, which are `max(2, GOMAXPROCS)`:
  under WAL reads run in parallel on several connections, and writes queue for the one write lock
  through `busy_timeout` (no single-connection pool, which would also serialize reads). Every new
  connection pays the pragma setup (about 230 microseconds), and the default of two idle ones would
  close and reopen the rest under parallel reads.
- The dialect implements `database.MigrationGuard` (see Migrations).
- Why immediate transactions: in WAL, a transaction that reads and then writes fails at once with
  `SQLITE_BUSY` when another writer committed in between, and `busy_timeout` does not help. Taking
  the write lock at `BEGIN` makes concurrent transactions wait their turn instead.
- The dialect: `Name` `"sqlite"`, `Placeholder` `"?"`, `Classify` by the driver's **extended result
  code**, never by text alone: `SQLITE_CONSTRAINT_UNIQUE` and `SQLITE_CONSTRAINT_PRIMARYKEY` are
  `ErrUniqueViolation` with the key read from the message (`UNIQUE constraint failed: users.email`,
  the first `table.column` when several are listed); `SQLITE_CONSTRAINT_FOREIGNKEY` is
  `ErrForeignKeyViolation`; `SQLITE_BUSY` and `SQLITE_LOCKED` are `ErrUnavailable`.
- Time: a `time.Time` with microseconds (what PostgreSQL keeps too), in any zone, written to a
  `TIMESTAMP` column and read back is `Equal` to it. If the chosen driver cannot do that, the
  engine documents the column type that does (the gate test says which).
- Config tags follow the logger design's guess at `config`'s syntax; `sqlite` does not read them.

### How later engines fit the `Dialect`

| | SQLite | PostgreSQL (pgx v5 stdlib) | Turso (`tursogo`, assumed) |
|---|---|---|---|
| `Placeholder(n)` | `?` | `$n` | `?` |
| Unique | extended code 2067/1555; key from the message's columns | SQLSTATE `23505`; key `TableName` + `.` + the column from `ConstraintName` by G3deon's index naming (`<table>_<first column>_key`) | as SQLite (libSQL), from its error's code or message |
| Foreign key | 787 | `23503` | as SQLite |
| Unavailable | `SQLITE_BUSY`, `SQLITE_LOCKED` | connection errors, `57P01`, `08xxx` | network errors |
| Timeout | context | context, `57014` | context |
| Migrations | one `Exec` per file, transactional DDL | the same (simple protocol runs several statements); `CREATE INDEX CONCURRENTLY` cannot run in a transaction and is not supported | as SQLite |

The Turso column is unverified: it assumes `tursogo` offers a `database/sql` driver, which `New`
needs; if it does not, its engine adapts a connector to `*sql.DB` or `New` gains a second form then.
PostgreSQL's key depends on index names following G3deon's convention; its engine documents that. A
serialization failure (`40001`) would map to `ErrConflict`; SQLite's immediate transactions never
produce one.

Superseded by `2026-11-30-turso-design.md`: `tursogo` is a `database/sql` driver on a local file
only; it has no extended codes, needs `BEGIN IMMEDIATE` and foreign keys set per connection by the
engine, and has no network errors.

## Fault codes

Module `904`, defined once in `database` and shared by its engines (an engine that needs a code adds
it here, so two modules never `Define` one number).

| Code | Var | Kind | Message | Context |
|---|---|---|---|---|
| `90401` | `ErrNotFound` | `NotFound` | Record not found | caller's |
| `90402` | `ErrUniqueViolation` | `AlreadyExists` | Record already exists | caller's |
| `90403` | `ErrForeignKeyViolation` | `FailedPrecondition` | A related record is missing or still in use | caller's |
| `90404` | `ErrConflict` | `Aborted` | The record changed since it was read | caller's |
| `90405` | `ErrTimeout` | `DeadlineExceeded` | The database did not answer in time | caller's |
| `90406` | `ErrCanceled` | `Canceled` | The database call was canceled | caller's |
| `90407` | `ErrUnavailable` | `Unavailable` | The database is unavailable | caller's |
| `90408` | `ErrQuery` | `Internal` | Database query failed | caller's; `argument` |
| `90409` | `ErrOpen` | `Internal` | Cannot open the database | `path` |
| `90410` | `ErrMigrationFiles` | `InvalidArgument` | The migration files are invalid | `file` or `version` |
| `90411` | `ErrMigrationChanged` | `FailedPrecondition` | An applied migration was changed or removed | `version` |
| `90412` | `ErrMigrate` | `Internal` | A migration failed | `version` |

The kinds give the statuses the guide names: 404, 409, 422, 409 (retry), 504, 500.

## The SQLite driver: benchmark and choice

`tests/bench/sqlite/` (its own module, holding all three candidates) runs each candidate through
`database/sql` on a temporary file with the engine's settings (WAL, `synchronous=NORMAL`,
`foreign_keys`, `busy_timeout`, immediate transactions):

- **Gates** that rule a candidate out: (1) one `Exec` of a three-statement script runs all three;
  (2) a unique violation exposes extended code 2067 (1555 on a primary key) and a foreign-key
  violation 787; (3) 8 goroutines × 25 read-then-write immediate transactions all commit and the
  counter ends at 200. (The pure-Go gate was dropped when the founder accepted cgo; it is now the
  `pure_go` finding.)
- **Findings** the engine adapts to, recorded but not ruling out: `pure_go` (a program that opens,
  writes and reads builds for `linux/amd64` and `linux/arm64` with `CGO_ENABLED=0` and, built that
  way for the host, runs: a cgo driver may compile without cgo and fail only when it opens), the
  unique violation's message (`UNIQUE constraint failed: t.c`, which the key is read from), and
  whether a `time.Time` round trip in a `TIMESTAMP` column is `Equal` (if not, the column type that is).
- Gates and findings are reported as lines (`gate <driver> <name>: pass|FAIL <why>`), not as test
  failures, so a failing check does not stop the run.
- **Benchmarks:** `Insert` (one row, autocommit), `PointRead` (by primary key, also under
  `b.RunParallel`), `Tx` (read a row, update it, insert one, commit), `Open` (open and first query;
  reported, not scored).
- **The winner** is the gate-passing candidate with the lowest geometric mean of `ns/op` over
  `Insert`, `PointRead`, `PointRead` parallel and `Tx` (median of `-count 5`). Candidates within 10%
  of each other tie, and the tie goes to fewer transitive modules in `go.sum`, then the smaller
  `Open` time.
- **cgo:** the founder accepted cgo (2026-11-29): `mattn/go-sqlite3` competes on equal terms and
  the fastest driver wins. Atta's server design (proposed, not approved) asked for a pure-Go driver
  so its binary needs no C compiler; the result below overrides that.

### Results (2026-11-29)

`just bench sqlite` on an Apple M5 (10 cores), darwin/arm64, Go 1.26.0, Apple clang 21.0.0 (cgo for
mattn), a temporary file per benchmark, `-count 5`. Versions: `modernc.org/sqlite` v1.63.0 (SQLite
3.54.1), `github.com/ncruces/go-sqlite3` v0.38.1 (WebAssembly build of SQLite through a pure-Go
runtime), `github.com/mattn/go-sqlite3` v1.14.53 (SQLite 3.54.1 compiled with cgo).

Gates: all three candidates pass every gate. Findings:

| Finding | modernc | ncruces | mattn |
|---|---|---|---|
| needs cgo (`pure_go`) | no: passes | no: passes | **yes**: the `CGO_ENABLED=0` build of the probe links a stub that fails at open ("requires cgo"); the engine, which reads the driver's `sqlite3.Error`, does not compile without cgo, and says so (a `!cgo` file) |
| `unique_message` contains `UNIQUE constraint failed: t.c` | yes | yes | yes |
| `time_round_trip` | no: a `time.Time` is stored as text the driver does not scan back into `time.Time`, in `TIMESTAMP`, `DATETIME` or `TEXT` (not tried with `_time_format`) | yes, `TIMESTAMP` | yes, `TIMESTAMP` |

Median of five runs, `ns/op` · `B/op` · `allocs/op`:

| Benchmark | modernc | ncruces | mattn |
|---|---|---|---|
| `Insert` | 8560 · 255 · 9 | 8146 · 463 · 8 | **7896** · 399 · 10 |
| `PointRead` | 3211 · 647 · 23 | 2886 · 727 · 23 | **2454** · 831 · 27 |
| `PointReadParallel` | 2555 · 701 · 24 | 3018 · 857 · 26 | **1856** · 876 · 29 |
| `Tx` | 23043 · 1726 · 57 | 21419 · 2087 · 52 | **19722** · 2238 · 70 |
| `Open` (not scored) | 245176 · 8730 · 158 | 271319 · 32656 · 604 | **233632** · 4114 · 92 |
| geometric mean of the four scored | 6343 | 6244 | **5161** |

**Winner: `github.com/mattn/go-sqlite3` v1.14.53.** It is fastest in every scored benchmark and its
geometric mean is 17% below ncruces and 19% below modernc, outside the 10% tie band, so the
`go.sum` and `Open` tie-breaks do not apply. ncruces and modernc are within 2% of each other.
The costs, accepted by the founder: building needs a C compiler (`CGO_ENABLED=1`; cross-compiling
to Linux from another system needs a C cross-toolchain such as zig cc), and it has the most allocations on
`Tx` and `PointRead` (70 and 27 against 52-57 and 23).

How `database/sqlite` opens it (Task 4), driver name `"sqlite3"`, one DSN so every pooled
connection gets the same settings:

```text
file:<path>?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL&_foreign_keys=ON&_txlock=immediate
```

- `_busy_timeout=5000`, `_journal_mode=WAL`, `_synchronous=NORMAL` and `_foreign_keys=ON` are the
  driver's own DSN keys (the driver sets `synchronous=NORMAL` itself for WAL; it is written out so
  the DSN says what the engine promises). Each connection runs them when it opens: `PRAGMA` read
  back on two pooled connections gave `wal`, `1` (NORMAL), `1` and `5000` on both.
- `_txlock=immediate` makes `BeginTx` issue `BEGIN IMMEDIATE`, which is what the concurrency gate
  ran on.
- Extended code: `errors.As(err, &e)` with `var e sqlite3.Error` (a value, not a pointer);
  `int(e.ExtendedCode)` is 2067, 1555 or 787, and `e.Code` is the primary code (5 busy, 6 locked).
- Time: declare columns `TIMESTAMP`; a `time.Time` bound and scanned back is `Equal`.

## Files

```text
database/go.mod                  module go.g3deon.com/pkgs/database, go 1.26.0; requires fault v0.0.0, replace ../fault
database/doc.go                  the package's doc comment
database/faults.go               the twelve codes (module 904)
database/dialect.go              Dialect
database/db.go                   DB, New, Exec, Query, QueryRow, Row, UpdateVersioned, Ping, Close, binding
database/tx.go                   InTx, Atomic, the transaction in the context
database/wrap.go                 Wrap, IsUniqueViolation, the key carrier
database/migrate.go              Migration, Migrate, MigrationStatus
database/qb/doc.go               the package's doc comment
database/qb/table.go             M, Index, TableMetadata, Table, NewTable and the builders
database/qb/statement.go         Statement, Raw, SQL, Names
database/sqlite/go.mod           module go.g3deon.com/pkgs/database/sqlite; requires database, fault, the driver
database/sqlite/doc.go           the package's doc comment, naming the driver and the SQLite it bundles
database/sqlite/sqlite.go        Config, Open
database/sqlite/dialect.go       the dialect (unexported)
tests/units/database/            its own module: qb_test.go, raw_test.go, fakes_test.go (a database/sql
                                 driver and a dialect), db_test.go, wrap_test.go, tx_test.go,
                                 migrate_files_test.go, example_test.go
tests/bench/sqlite/              its own module: benchkit/ (the gates and benchmarks, given an
                                 opener), one package per driver (modernc/, ncruces/, mattn/ under
                                 //go:build cgo), because drivers may register the same
                                 database/sql name and could not share a test binary; probe/
                                 programs for gate (1)
tests/integration/sqlite/        its own module, //go:build integration, temp files (no Docker):
                                 open_test.go, errors_test.go, tx_test.go, migrate_test.go
docs/ERRORS.md                   the 904 codes
justfile                         `check` vets but does not run tests/integration and tests/bench;
                                 recipes `integration` and `bench <package>`
```

Engine-specific test folders are named by the engine (`tests/bench/sqlite`,
`tests/integration/sqlite`), as the brief for this design asks; PostgreSQL's will be
`tests/integration/postgres`.

## Calls made by the lead engineer

- `Exec`/`Query`/`QueryRow` return the engine's errors as they came and `Wrap` is the one classifier
  (the guide's wording); `InTx`/`Atomic` wrap their own begin/commit failures because a use case has
  no `Wrap`. `Wrap` keeps an existing fault's code, so a wrapped `ErrConflict` reads its code twice
  in its text (`90404 ... op=X: 90404 ...`); accepted for one rule with no exceptions.
- `Query` returns `*sql.Rows` and `Exec` `sql.Result` (standard library types, no driver); `QueryRow`
  returns our `*Row` so the missing-argument fault can travel.
- `InTx` and `Atomic` are one function under two names (the guide names both: the repository's and
  the `Transactor` port's). Nested calls join; no savepoints.
- `UpdateVersioned` cannot tell a stale version from a deleted row; both are `ErrConflict`.
- The key of a unique violation rides in an unexported error type under the fault: the only way to
  read it back without sending it to the client. No `IsForeignKeyViolation`.
- Added codes beyond the guide's six: `ErrCanceled` (a client that left is not a 500),
  `ErrUnavailable` (busy SQLite, a refused connection), `ErrOpen`, three migration codes. All
  messages say nothing about the schema.
- `qb` quotes with `"` and is engine-free; it panics on misuse at program start. `UpdateVersioned`
  sets every non-key column; there is no unversioned `Update` ("`Update` is versioned").
  `qb.Raw` with `:name` parameters is the escape hatch for joins, upserts, aggregates and
  pagination.
- Migrations: checksums refuse an edited applied file; a name that differs from a migration's only
  by case is refused, not skipped (`ErrMigrationFiles`); an out-of-order pending file is refused, not
  run; one transaction per file; no down migrations; `applied_at` as text.
- SQLite: WAL, `foreign_keys`, `busy_timeout=5000`, `synchronous=NORMAL`, immediate transactions,
  fixed in the engine rather than settings (one `Path` setting); the file is created if missing.
- An interrupted statement (a context canceled while the engine runs it) is classified only if the
  driver's error wraps the context's; otherwise it is `ErrQuery`. `Wrap` has no context to ask.
- `Config.Path` under `DATABASE_PATH`: the guide's example is `DATABASE_URL` and `DATABASE_POOL`
  for a server engine; SQLite takes a file path, and the pool is not a setting (above).
- The fit with Turso is assumed, not checked (above).
- Test and benchmark folders named by engine (above); the benchmark's gates, findings, scoring rule
  and tie-breaks.

## Questions for the founder

1. **Is cgo acceptable for the SQLite engine?** `mattn/go-sqlite3` is the long-standing reference but
   needs a C toolchain to build and cross-compile, and ties the binary to the C library. Without an
   answer it is measured only as a reference and the winner is one of the two pure-Go drivers
   (`modernc.org/sqlite`, `ncruces/go-sqlite3`).

## Left to the builder

Internal names; how the engine sets each pragma and the immediate lock with the chosen driver (DSN
parameters or a connector hook, as its documentation says); caching rendered SQL per dialect.
