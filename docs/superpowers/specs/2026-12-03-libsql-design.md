
`Classify` also reads an error the driver gave bare (a program's own `*sql.DB` of the same driver, whose errors it gives to `Wrap`) as the connector would have, so both get one code.

**A trigger whose `RAISE(ABORT, ...)` message imitates SQLite's own is classified as SQLite's.** Checked on sqld on 2026-12-04: the Hrana answer for a real unique violation and for a trigger raising `UNIQUE constraint failed: users.email` are byte for byte the same (`{"message":"SQLite error: ...","code":"SQLITE_CONSTRAINT"}`), and so for a foreign key. Hrana carries the primary code only, `SQLITE_CONSTRAINT`, never the extended `SQLITE_CONSTRAINT_TRIGGER` that the SQLite engine reads. A trigger imitating `database is locked` does differ on the wire (`SQLITE_CONSTRAINT` where a real one is `SQLITE_BUSY`), but `libsql-client-go` drops the code of a statement's error (`errors.New(r.Error.Message)` in `hranaV2.go`), so it cannot be used without replacing the driver, and replacing it would not separate the unique and foreign key cases. The documentation states the limitation; a trigger that raises a message of its own is `ErrQuery`. Ruled by the lead engineer on the founder's delegation, 2026-12-06: accepted as documented (no fix exists short of replacing the driver, and a trigger should raise a message of its own).
# database/libsql: design

Status: built 2026-12-03 from the lead engineer's brief and a spike run the same day. The founder
approved the design on 2026-12-03, in the session that produced it, and decided the same day to pin
`libsql-client-go` at the pseudo-version. The driver was evaluated again on 2026-12-04 for the review of
PR #6 (section Driver), and after that evaluation the founder chose to keep `libsql-client-go`
(2026-12-04). Which calls were approved by name and which stand as defaults is listed at the end
(Calls). A blind round on 2026-12-04 changed the error handling described under Classification and
the error filter, and the documentation.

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

## The pinned driver, checked (2026-12-03)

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

## Driver

Status: evaluated 2026-12-04 for the review of PR #6. **After this evaluation the founder chose to keep
(a), `libsql-client-go`, on 2026-12-04.** Everything below was run, read in the
source, or fetched from the upstream repositories on that date; what could not be checked is said so.
The raw output is `docs/bench/libsql-raw.txt`; the module is `tests/bench/libsql`.

### The four candidates

| | (a) `libsql-client-go` | (b) `go-libsql` | (c) `tursogo` | (d) a Hrana client of our own |
|---|---|---|---|---|
| Module, version | `github.com/tursodatabase/libsql-client-go`, no tag ever; pinned `v0.0.0-20260528064733-9d5d30a29a60` | `github.com/tursodatabase/go-libsql`, no tag; `v0.0.0-20260424063416-3051e37e6e04` | `turso.tech/database/tursogo` `v0.8.4` (2026-11-20); `v0.9.0-pre.8` (2026-12-02) | none yet |
| Upstream status | README says **deprecated** since 2025-12-18 and points to go-libsql for Turso Cloud; still took commits on 2026-05-13 and 2026-05-28 | Not marked deprecated; last commit 2026-04-24 (deprecated its own `Sync()` in favor of `tursogo`); native libraries are libsql 0.9.25 (2025-10-24) | Active (a release or pre-release every one to six weeks); BETA, "keep backups"; pre-1.0 | ours |
| cgo | No (pure Go) | **Yes** (a Rust static library through cgo) | No (`purego`, loads a shared library at run time) | No |
| Platforms | Every Go target | **linux/amd64, linux/arm64, darwin/arm64** only: the README names darwin/amd64 but its `lib/` has no such directory; **no Windows** | Linux, macOS, Windows | Every Go target |
| Reaches a remote server | Yes: sqld and Turso Cloud, over http(s) | Yes, `sql.Open("libsql", "https://...")` reaches both (gates below) | **No remote queries.** Its only network mode is a sync replica: a local database kept in step with a remote by `Push`/`Pull`. Against sqld it fails (`sync engine ... status=404`); against Cloud it opens, and `SELECT 1` runs locally | Yes |
| Token | `WithAuthToken` option: an `Authorization` header | Only the `?authToken=` query parameter of the URL | (sync config field) | Header |
| Multi-statement `Exec` (a migration file) | Works | **Silently runs only the first statement** and returns nil | n/a | Hrana `sequence` request (works on sqld and Cloud) |
| `context` | Used | **Ignored** by `ExecContext` and `QueryContext` (read in `libsql.go`) | n/a | Ours |
| Errors | `fmt` wrappers around the server's `message`; the Hrana `code` is dropped except `STREAM_EXPIRED`, which becomes `driver.ErrBadConn`; the text holds the statement for some | `fmt.Errorf("... error code = N: <Hrana text>")`, N a binding status (1 or 2), not SQLite's; the text holds the statement | n/a | Structured `code` (see below) |
| Real `Ping` | No (the driver's is a no-op, the engine adds one) | No (`Ping` is nil with the server down) | n/a | Ours |
| Builds on Go 1.26.11 | Yes | **No**: `disallowed LTO section ".llvmbc"` (below) | Yes | Yes |

**(a) as it is.** All gates pass on sqld and on Turso Cloud, it builds everywhere and its failure modes are
known and already wrapped by the engine (the connector in `connector.go` and `errors.go` exists because of
them). Its costs: deprecated and untagged (a bump is a pseudo-version, and there is nobody to report a bug
to), about 450 allocations per point read (it parses every statement with an ANTLR-generated parser, 31,000
lines, to count parameters and split scripts), `http.DefaultClient` with no timeouts, and a
fire-and-forget goroutine that closes a stream with no timeout of its own.

**(b) `go-libsql`.** It can work remote-only (`sql.Open("libsql", url)`, no local file), against sqld and
Cloud, and it is the faster and lighter one in the benchmark below. The reasons against it, in the order
of weight, and **Windows binaries are not the first**:

1. **It does not build with the current Go.** Go 1.26.11 and 1.27.4 refuse the Rust static library
   (`libsql_experimental.a` carries an `.llvmbc` section): `go build` fails with `disallowed LTO section`
   (golang/go#83126, a regression of a security fix; a fix is queued as CL 864082 and, for 1.26, CL 865044,
   backport issue #83135, and is in no release yet: the `golang:1.26` image of CI, 1.26.11, still refuses it
   on 2026-12-04). It builds
   on 1.26.10 and earlier, which is where the numbers below were taken. Temporary, but it is what a `go get`
   hits today.
2. **It loses migrations without an error:** `Exec` of a script runs the first statement and returns nil
   (gate `multi_statement_exec`). `database.Migrate` hands one file over in one `Exec`, so the engine would
   have to split scripts itself.
3. **The token must travel in the URL** (`?authToken=`), against this engine's stated goal that a token never
   sits in a URL.
4. It ignores `context`: no deadline or cancellation reaches a call (the engine's `callTimeout` and request
   contexts would not work).
5. Its errors are `fmt` strings that quote the statement.
6. **Platforms:** the libraries are Linux amd64 and arm64 and macOS arm64. There is no Windows binary and no
   macOS Intel one. cgo itself is not the objection (`database/sqlite` already needs it), and the
   production target (`com` in a Linux container) is covered; but the team's own machines, this Windows one
   included, could not build the engine, and `just check` would skip it as it skips SQLite without a C
   compiler. So Windows is a real cost for development and **not** the reason that decides it.
7. Same upkeep as (a): untagged, last commit April 2026, and upstream already points its sync users at
   `tursogo`.

**(c) `tursogo`.** It cannot be this engine: it has no remote-only mode. `NewTursoSyncDb` makes a local
database (a file or memory) that pulls from and pushes to a remote; queries and writes run locally and reach
the server only on `Push`. That is a different consistency model (two programs on one remote database would
not see each other's writes until a pull) and the sync protocol is Turso's own, which sqld does not speak.
It stays the engine of `database/turso`, where the local file is what is wanted. Not benchmarked.

**(d) A Hrana-over-HTTP client of our own**, behind `database/sql`. Hrana is specified
(`docs/HRANA_3_SPEC.md` of `tursodatabase/libsql`) and is plain JSON over `POST /v2/pipeline`. Findings:

- *Size.* `libsql-client-go`'s own non-generated code is about 1,800 lines for HTTP (`hranaV2.go` 616,
  `shared/` 344, `hrana/` 440, `sql.go` 408), without the WebSocket half and without the parser. Ours drops
  the parser (Hrana's `sequence` request runs a script and the server splits it; `NumInput` can be -1) and
  the replication-index and WebSocket parts: estimate **700 to 900 lines of Go** (request and response types
  and value encoding about 150, the `database/sql/driver` types about 300, stream and baton lifecycle about
  100, errors about 80, the rest glue), plus tests, for which the unit suite's fake of the server already
  exists. About a week for an engineer, including the Cloud checks.
- *Errors.* Hrana's `Error` carries a `code`, but **it is the primary SQLite code only**, and the spec says
  "the error codes are not yet stabilized and depend on the server implementation". Checked on sqld
  (image of `scripts/integration-libsql.sh`) and on Cloud: a unique, primary-key, foreign-key and NOT NULL
  violation are all `SQLITE_CONSTRAINT`; parse errors are `SQL_PARSE_ERROR`; a second statement in
  `execute` is `SQL_MANY_STATEMENTS`; sqld's source adds `TRANSACTION_TIMEOUT`, `TRANSACTION_BUSY`,
  `SQLITE_BUSY`, `SQLITE_LOCKED`, `STREAM_EXPIRED`, `BLOCKED`. So a client of ours would read the
  machine code for busy, locked, timeout, expired and parse (today matched by text or by HTTP status), but
  **the constraint kind and the key (`users.email`) would still come from SQLite's own message**
  (`UNIQUE constraint failed: users.email`). That phrase is SQLite's, identical on sqld and Cloud, and has
  not changed in decades; the classifier's dependence on `"SQLite error: "` is on the server's wrapper, not
  on a Go library. The honest gain of (d) is therefore smaller than "no message text".
- *Risks.* The protocol is Turso's and moves without us (Cloud already differs from sqld: it closes the
  stream after every statement outside a transaction, words transaction expiry differently, and rejects
  double-quoted string literals, below); Hrana v2 versus v3 pipelines and Cloud's support for each; value
  encoding (integers as decimal strings, blobs as base64, `NaN`); cancellation that must close the stream
  and never leak a transaction; HTTP client tuning (keep-alive, HTTP/2, timeouts) that (a) leaves at the
  defaults; and the upkeep, which is ours forever. Turso's attention is on the new Turso Database and its
  sync protocol; Hrana stays because Cloud's libSQL databases speak it, and we have no word from Turso on
  how long that lasts (not verifiable from outside).

### Benchmark: `tests/bench/libsql`

Layout as `tests/bench/sqlite`: a module with `benchkit` (the gates, findings and benchmarks every candidate
runs through `database/sql`), one package per candidate that supplies only a `Candidate` and `TestGates` and
`BenchmarkDriver` (each its own test binary, because both drivers register the name `libsql`), and a
`probe/<candidate>` program for the build findings. The candidate's name is its package directory, so
`tools/benchtable` shows `libsql/clientgo` and `libsql/golibsql` and compares them when both ran.
`just bench libsql` runs the gates and then the benchmarks against the sqld of `LIBSQL_TEST_URL` (they skip
without it; `just bench-readme` starts the pinned sqld for it). The `golibsql` package builds only with
`-tags golibsql` and cgo, so a current toolchain still passes `just check` and `just bench-readme`:
`GOFLAGS=-tags=golibsql just bench libsql`, with Go 1.26.10 or earlier. The gates also run on Turso Cloud when
`LIBSQL_CLOUD_TEST_URL` and `LIBSQL_CLOUD_TEST_TOKEN` are set (the benchmarks never do: they would measure
the network); every table the module makes starts with `pkgs_test_` and is dropped when its test ends.

Operations measured, as the engine performs them (no prepared statements): `PointRead` and
`PointReadParallel` (a primary-key read on 10,000 rows), `Insert` (one autocommit insert), `Tx` (begin, read,
update, insert, commit) and `Migrate` (a four-statement file in one `Exec`: table, index, row, then dropped).

**Gates and findings** (printed, never failing; sqld and Cloud, both candidates):

| | `clientgo` | `golibsql` |
|---|---|---|
| `multi_statement_exec` | pass, both servers | **FAIL**, both: `Exec` returns nil, the second statement did not run |
| `interactive_tx` | pass | pass |
| `unique_message` (`UNIQUE constraint failed: t.c` in the error) | pass | pass |
| `foreign_key_enforced`, `foreign_keys_on` (4 simultaneous connections read 1) | pass, both servers | pass, both servers |
| `ping_reaches_server` | FAIL (the driver's ping is a no-op; the engine's connector adds a real one) | FAIL (same) |
| `idle_reuse` (write first, read first, after a transaction), 12 s and **70 s** | pass on sqld and Cloud | pass on sqld and Cloud |
| error chain / holds statement / has code method | `*fmt.wrapError > *errors.errorString` / no / no | `*errors.errorString` / **yes** / no |
| `pure_go` (linux amd64 and arm64, darwin amd64 and arm64, windows amd64) | pass | FAIL: build constraints exclude all Go files without cgo |
| token via | header (`WithAuthToken`) | URL query |

**Numbers**, three interleaved runs of `-count 5` on a 12th Gen Intel i7-12700H with sqld in Docker on the same
host (Go 1.26.10, `GOMAXPROCS` 20). Each cell is the median of the three runs' medians; the runs are in the
raw file, and **they are noisy** (a laptop, Docker on WSL: one `Insert` run of `clientgo` read 62.7 ms
against 19 to 21 in the others, one `Migrate` run 509 ms against about 80):

| Benchmark | `clientgo` | `golibsql` |
|---|---:|---:|
| `PointRead` | **2.67 ms**, 43 KiB, 447 allocs | 3.69 ms, 1.4 KiB, 64 allocs |
| `PointReadParallel` | 1.09 ms, 90 KiB, 525 allocs | **0.59 ms**, 1.6 KiB, 66 allocs |
| `Insert` | 21.2 ms, 44 KiB, 430 allocs | 20.7 ms, 0.2 KiB, 11 allocs |
| `Tx` | 31.0 ms, 138 KiB, 1407 allocs | 35.1 ms, 2.5 KiB, 100 allocs |
| `Migrate` | 85.9 ms, 76 KiB, 741 allocs | not run: the script does not run whole |

`Insert` and `Tx` are sqld's commit (about 20 ms each on this host), so the drivers tie there. By the
protocol of the earlier benchmarks (score the geometric mean of the shared medians, ratio against the lowest,
median of three runs), over the four shared benchmarks `clientgo` is 1.15 (1.26, 1.15, 1.00) and `golibsql`
1.00 (1.00, 1.00, 1.00): `go-libsql` is the faster driver on a parallel read and allocates a tenth of
the memory (its B/op counts the Go side only), and that does not change the verdict, because it fails a gate.
Neither number is the engine's: the engine wraps (a), which these runs measure bare. Allocation counts
matter little at a network round trip of a millisecond or more.

### Turso Cloud, checked on 2026-12-04

On the throwaway database the founder made (empty, synthetic data, destroyed afterwards; only `pkgs_test_`
tables, dropped at the end of each test). The address and the token come from `LIBSQL_CLOUD_TEST_URL` and
`LIBSQL_CLOUD_TEST_TOKEN`, are never printed (the harness scrubs them from what it prints) and are in no file.
`tests/integration/libsql/cloud_test.go` and `idle_test.go` are these checks, and skip without the variables.

1. **`PRAGMA foreign_keys`: Cloud starts every connection with it on.** `Open` (which refuses anything but 1
   and sets nothing) succeeds, four simultaneous streams read 1, and an orphan insert is
   `ErrForeignKeyViolation`. `Open` needs no change. (Also gate `foreign_keys_on` for both drivers.)
2. **Idle connections.** The review's worry, "the request failed" on a connection left idle past the
   server's expiry, is not what happens, but the test found a real bug on Cloud.
   - *Expiry.* sqld forgets a stream 10 seconds after its last request (`EXPIRATION` in
     `libsql-server/src/hrana/http/stream.rs`; the expired id is remembered 300 s more). Cloud measured: a
     transaction's stream answers at 8 s idle and is rolled back at 12 s (`SQLite error: interactive
     transaction was rolled back because the stream was idle for too long`, then HTTP 404 `stream not
     found`). Cloud's value is not published; about 10 s.
   - *Outside a transaction an idle connection is safe, on sqld by two mechanisms:* `database/sql` calls
     `ResetSession` before it reuses a connection and the driver's reset drops its baton, so the next call opens
     a new stream; and the driver turns a coded `STREAM_EXPIRED` into `driver.ErrBadConn`, which `database/sql`
     retries on another connection. A mutation check (the wrapper's `ResetSession` made a no-op) fails the
     idle test on sqld at 12 s with HTTP 400. The wrapper forwards the reset, and
     `TestIdleConnection_ServerForgotItsStream_NextCallOpensANewOne` now pins it with the fake. **So
     `SetConnMaxIdleTime` is not needed**, and it would only churn connections that recover by themselves.
   - *The bug, on Cloud.* Cloud closes the stream when a statement ends outside a transaction (the answer has
     no baton), so the driver marks that connection unusable and its next use is `driver.ErrBadConn`.
     `database/sql` retries that on another connection for every statement, **but not for `Ping`**, so
     `Ping` failed with `driver: bad connection` **every other call, with no idle time at all** (sqld keeps
     its streams and never showed it): a readiness probe red with the database up. Test first:
     `TestPing_ServerClosesStreams_AnswersEveryTime` failed (`Ping() number 1 error = 90407 ... driver: bad
     connection`) and passes with the fix, which replaces the connection once inside `Ping`
     (`connector.go`). With it, the 70 s idle test passes on sqld and on Cloud (the same test failed on Cloud
     before: the `Ping()` after 70 s idle). Cost: on Cloud every pooled connection is spent after one
     statement and `database/sql` dials the next (no new TCP connection: the driver's HTTP client keeps its
     own); nothing to fix, to know.
   - *Fixed after the blind round (2026-12-04).* A transaction idle for more than 10 s between two
     statements is rolled back by the server, and the next statement failed with a text the dialect did not
     know (sqld: HTTP 400 with no body; Cloud: the message above, then HTTP 404), so it was `ErrQuery`. Both
     are `ErrTimeout` now, as `Transaction timed out` is; see Classification for how they are told from
     other 400 and 404 answers.
3. **Other differences Cloud showed**, none an engine change today: it **rejects double-quoted string
   literals** (`no such column: "a"`), which sqld accepts, so a migration with `"text"` passes the integration
   suite and fails on Cloud: migrations must use single quotes; a malformed token is **HTTP 400**, not 401
   (`statusCode` in `errors.go` maps only 401, 403, 429 and 5xx to `ErrUnavailable`, so a refused token
   may not read as one there: an expired, well-formed token was not tried); its `PRAGMA`, constraint and
   `BEGIN`/`COMMIT`/`ROLLBACK` messages equal sqld's, and the rollback after a failed statement logs no
   warning there either. `database.Migrate` was first run on Cloud in the review that followed (below, "Migrate on Cloud").
4. **Each candidate that reaches Cloud ran the same two checks** (`foreign_keys_on`, `idle_reuse` at 12 s and
   70 s, three ways each): both pass. `go-libsql` was run bare, without a wrapper; why it recovers was not
   examined.

### Recommendation (accepted by the founder, 2026-12-04)

Keep (a), `libsql-client-go`, behind the engine's connector, for v0.1. It is the only candidate that passes
every gate on both servers, it is pure Go on every platform the team uses, and its defects are known and
contained in `connector.go` and `errors.go` (and Cloud's, one found today, is fixed and tested). Do not
adopt (b): it does not build on the current Go, drops statements of a script, and puts the token in the URL.
(c) cannot serve a remote database. Write (d) when one of these happens: Go or a dependency breaks
`libsql-client-go`'s build, Cloud changes behavior the wrapper cannot absorb, or the founder prefers owning the
protocol client over the wrapper; the benchmark module and the unit suite's fake are its safety net, and its
first deliverable is the same gates passing. The classifier would still read SQLite's messages for the
constraint kinds, so (d) is a maintenance choice, not an accuracy fix. If the founder wants to move now, (d)
is about a week and the `database/libsql` API does not change.

**Not verified:** an expired but well-formed token against Cloud; Cloud's own stream-expiry constant (measured
between 8 and 12 s); `go-libsql` on macOS arm64 and on a Go release that has the fix of #83126; how long
Turso keeps Hrana on Cloud; the engine through `com` (the API did not change).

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
cannot be reached or refuses the token is `ErrOpen` with `host` and the sanitized cause. **The host (and
port) is named on purpose**: the other engines do the same (`host` of PostgreSQL's `ErrOpen`, of the
object store's and of the broker's in `docs/ERRORS.md`), it is not a secret, and an operator needs to see
which server failed. What never appears is the URL, a path, a user name or the token. The package documentation said "an error names a fixed reason"; it now says a URL's refusal does and a server's failure names the host. The success
line is `database.opened` with `host`.

Files: `libsql.go` (`Config`, `Open`, URL rules), `connector.go` (the wrapper), `errors.go` (the
sanitizer), `dialect.go` (`Classify`), `guard.go` (`MigrationGuard`), `doc.go`.

### What the error filter keeps

The driver's text holds the statement, the URL or a proxy's page, and `database.Wrap` keeps the cause
"for the log". So the connector's wrapper replaces every error of the driver, in `ExecContext`,
`QueryContext`, `BeginTx`, `Commit`, `Rollback`, `Prepare*` and the rows' result sets:

- the context's errors and `driver.ErrBadConn` come back as themselves (`database/sql` and `Wrap` read them);
- a net error: `libsql: the server cannot be reached`, `ErrUnavailable`;
- an answer that is not whole (a body that ends early, a 200 that is not JSON: a proxy's page, a captive
  portal): `libsql: the server's answer is not whole`, `ErrUnavailable`;
- the innermost error's text, from its last `SQLite error: ` on, as it is (`SQLite error: UNIQUE
  constraint failed: users.email`: the schema's names and a trigger's own message, never a row's value);
- `error code NNN:`: `libsql: the server answered HTTP NNN`, `ErrUnavailable` for 401, 403, 429 and 5xx; a
  400 whose body is empty is `ErrTimeout` (sqld's answer to a request on a stream it forgot after about 10
  seconds; every other 400 it sends carries a text, checked on 2026-12-04: bad JSON, an invalid baton, an
  unknown request type);
- `Transaction timed out`: `ErrTimeout`;
- Cloud's `interactive transaction was rolled back because the stream was idle for too long` and any
  answer saying `stream not found`: `ErrTimeout` (**from the 2026-12-04 measurement on Cloud; the exact
  form of the 404 answer, its JSON, was not captured**, so the match is on the words alone);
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

### Migrate on Cloud (review, 2026-12-04)

It failed, as the review expected. `database.Migrate` keeps one `*sql.Conn`, runs `PRAGMA foreign_keys=OFF`,
then begins; Cloud closes the stream when a statement ends outside a transaction, so the `BEGIN` found a dead
connection (`driver: bad connection`, which `sql.Conn` does not retry), and the setting would have died with the
stream anyway. The test that showed it is `TestCloud_Migrate_TwiceAndARebuildOfAReferencedTable` (two runs and a
rebuild of a parent whose child is `ON DELETE CASCADE`: with foreign keys on, the rebuild deletes the child).
SQLite ignores `PRAGMA foreign_keys` inside a transaction, so the pragma cannot move into it; what works on both
servers is to send it with the `BEGIN` in one request (one Hrana batch, one stream): `BeforeMigration` marks
the connection and `BeginTx` sends `PRAGMA foreign_keys=OFF; BEGIN`. `BeginTx` also replaces a connection whose
stream is gone, once (as `Ping` does). Cloud closes the stream at the `COMMIT`, taking the setting with it, so
`AfterMigration` treats a bad connection as nothing to restore; on sqld it turns the setting on again. Checked
with a mutation: with a plain `BEGIN` the Cloud test fails with the child deleted (`children = 0`). No change to
`database` was needed. Passing on sqld and on Cloud.

## Calls

Approved by the founder, by name: the design as a whole (2026-12-03, in the session that produced it);
pinning `libsql-client-go` at its pseudo-version (2026-12-03); keeping it after the evaluation
(2026-12-04); and, as the default, `ErrTimeout` for a transaction the server ended by idleness
(2026-12-04).

Standing as defaults, because the brief was silent and the founder has not ruled on them one by one (he
may overrule any):

1. No `go.work` and no `replace` in the module; the test modules `replace` the siblings, as the others do.
2. `Pool` (default 10) as PostgreSQL's: one connection is one stream on the server.
3. A URL with credentials or a query is refused, not passed to the driver.
4. The error filter (above) goes beyond the brief's "classify", because the driver's text holds SQL.
5. `libsql://` is refused with `ws` and `file`, since it is not http(s).
6. No `BEGIN IMMEDIATE`, no retry; the busy code is `ErrUnavailable`, as SQLite's and Turso's engines.
7. `Transaction timed out` is `ErrTimeout`.
8. The host is named in `ErrOpen` (blind round, 2026-12-04).
9. A trigger's message that imitates SQLite's is classified as SQLite's, documented as a limitation
   (blind round, 2026-12-04).
10. `Classify` reads the driver's bare errors as the connector's (blind round, 2026-12-04).
11. A bare 400 (empty body) is read as an expired stream, and the Cloud words of an idle transaction as
    `ErrTimeout`, on the evidence above.
12. Commit and Rollback go through the connection with the context of `BeginTx` (Commit) or one that cannot
    be canceled and ends after 5 seconds (Rollback), not through the driver's, which wait without a limit
    (review, 2026-12-04).
13. The migration guard's pragma travels with the BEGIN in one request (Migrate on Cloud).

## Left for the lead engineer

- `database.InTx` has no hook for a benign rollback error; the engine does it in the connector. A hook in
  `database` would let any engine say it from its dialect, but that is a change to `database`.
