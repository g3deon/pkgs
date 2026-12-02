# pkgs

G3deon's shared Go packages: the code every G3deon project needs and today copies (errors,
configuration, logging, telemetry, HTTP, databases, IDs...), written once with one style, so every
project reads the same and switching projects costs nothing. Each package wraps the best-performing
library for its job behind a G3deon API, so a project never depends on the library underneath.

**Language:** code, comments and documents in English. The founder writes in Spanish; answer in
Spanish.

## Tests

The README shows every test as a cell of a picture, passing, pending or failing, in the style of
Atta's `docs/progress.svg`. `just progress` draws `docs/progress.svg` from one run of the unit suite
and of the integration modules that need no server (`tools/progress`, adapted from Atta's; its tests
are in `tests/units/tools`). A box is a package and holds all its tests: `pkgs` has no requirements
file, so Atta's "area and requirement" became just the package (read from the founder's 2026-11-30
"fewer subdivisions"), a call the founder may overturn. A package that ran no test (a build failure,
a `TestMain` that stops) fails the recipe without touching the picture. PostgreSQL's integration
module needs a server and is left out. Redraw the picture when a package is added or its tests
change.

`.github/workflows/ci.yml` (badge "CI" in the README) runs `just check` on Linux for every push to
`main` and every pull request; it passed on PRs #2 and #3. The README is short on purpose (founder,
2026-11-30): the badges, one table of packages, the picture, install and usage; the rest is in
`docs/`.

## Blind tests (2026-11-30)

Each package has a `blind_test.go` (`TestBlind*`, every identifier prefixed `blind`, fault module
`399`) written by an Opus agent that saw only the package's `go doc -all` header (kept in
`.superpowers/blind/`), `docs/ERRORS.md` and `docs/CONVENTIONS.md`, never the code or the other
tests. A second agent, which may read everything, then fixes the code until they pass; a test is
edited only if it contradicts the package's own design. The first round (13 packages, 197 tests)
found three bugs: a key printable through `fmt`'s `%s` (`encryption`), a commit after the deadline
(`database.InTx`) and a stale status table (`httpserver`). `password` went through the same round
(18 tests, all passing) and an Opus review whose findings were fixed. To repeat it for a new
package: `go doc -all` into `.superpowers/blind/`, a tester, then a fixer. The picture counts these
tests like any other.

## State (2026-11-30)

Fourteen modules are built, reviewed, merged and tagged `<module>/v0.1.0`: `fault`, `logger`,
`encryption`, `autoenv`, `config`, `fieldmask`, `httpserver`, `database` (with `qb`),
`database/sqlite`, `database/turso`, `database/postgres`, `telemetry`, `snowflake` and `password`;
`messaging` and `messaging/rabbitmq` were tagged `v0.1.0` on 2026-12-01 (see below).
Every package module requires its siblings at `v0.1.0` with no `replace`; the test modules keep
theirs. The repository is `github.com/g3deon/pkgs`, public (founder, 2026-11-29), so `go get` needs
no `GOPRIVATE`; `go.g3deon.com` serves every path under `/pkgs`, and `go get
go.g3deon.com/pkgs/<package>@v0.1.0` works from an empty module (checked 2026-11-30 for `fault`,
`httpserver` and `password`). The repository was started from a conversation in the `atta`
repository, whose server needs `fault`, `config`, `logger`, `httpserver` and `database/sqlite`.

The first release (2026-11-29) is `fault`, `logger`, `encryption`, `autoenv`, `config`, `fieldmask`,
`httpserver`, `database` + `qb` and `database/sqlite`. The SQLite engine wraps `mattn/go-sqlite3`
(cgo, chosen by `tests/bench/sqlite`). `httpserver` was built on `net/http` and then moved to Fiber
v3 (founder, 2026-11-29: Fiber in copy mode was 11.3% faster in `tests/bench/httpserver`; the founder
chose it over `net/http`'s fewer modules, cancellation on disconnect and over-limit delivery; the API
did not change).

The fourth wave (2026-11-30) is `telemetry` (OTLP/HTTP, off by default, no OpenTelemetry globals,
logs over OTLP with the `v0` exporter), `database/turso` (`tursogo`, no cgo, a local file only, one
process per file), `database/postgres` (pgx v5 through `database/sql`, no migration lock) and
`snowflake` (the standard library won `tests/bench/snowflake`: the founder ruled that the median of
three runs of pkgs ÷ bwmarrin decides, at most 1.10; it was 1.077). Snowflake keeps Twitter's epoch
and the 41/10/12 layout, as `bwmarrin`'s copies in prima and agrotrack already store; the node is
`SNOWFLAKE_NODE` per process in production, an exception to the three-stage-files rule still to be
written in the `tools` repository's guide. The Go skills (`g3 skills` group `go`) are applied by
designers, implementers and reviewers (founder, 2026-11-30).

`password` (15, 2026-11-30; design in `docs/superpowers/specs/2026-11-30-password-design.md`) is
Argon2id on `golang.org/x/crypto/argon2`, PHC strings, OWASP's minimum profile by default (19 MiB,
t=2, p=1, at most 4 hashes at once), configured through `config` tags (founder, 2026-11-30, who
chose the light profile over RFC 9106's 64 MiB and 2 GiB ones, `bcrypt` being weaker against
specialized hardware, and its own module over living in `encryption`). It was reviewed by an Opus
reviewer and blind-tested.

`ids` (14, 2026-11-30; design in `docs/superpowers/specs/2026-11-30-ids-design.md`) is one function,
`ParseList(raw, max) ([]int64, error)`, faults of module `917`, the item rule (and reasons) of
`snowflake.Parse` without importing it; its unit tests compare the two by fuzzing. Built by Sonnet
agents (engineer, blind tester, benchmarks) and reviewed by Opus; not merged or tagged yet.

`kvstore` (16, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-kvstore-design.md`, handoff in
`docs/superpowers/handoff/kvstore.md`): five methods, every write with a TTL, faults of module `910`,
`memory` and `kvstoretest` (the conformance suite) in the core module; the driver `kvstore/redis` on
`valkey-go` (median ratio 1.04 against rueidis's 1.09 and go-redis's 1.44, which also allocates 9–14
times per call against 1–4; the run was on a loaded machine), tested against Redis 8.12, Valkey 9.2
and once Redis 6.2. Built by Sonnet agents, reviewed by Opus (six final rounds) and blind-tested.
Merged to `main` 2026-12-01, not pushed or tagged; `kvstore/redis` requires `kvstore` v0.0.0 with
`replace` until `kvstore/v0.1.0` is tagged. Founder (2026-12-01) accepted the defaults of the nine open
items: valkey-go over rueidis, `REDIS_URL` from the environment only, a fault never names the key, a key
of 1 to 1024 bytes and a value of at most 1 MiB, no key prefix, one endpoint (no Cluster or Sentinel),
the benchmark verdict kept, the `PTTL`-guarded `Increment` script, and no cap on a `Get` without a
deadline (documented).

`messaging` (17, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-messaging-design.md`, handoff in
`docs/superpowers/handoff/messaging.md`) is publishing and consuming events: at-least-once delivery,
bounded retries with backoff, a dead-letter queue. `messaging` holds the contract, the rules every
implementation shares (`Process`, `PrepareMessage`, `Validate`, `Resolve`, faults of module `908`),
`messaging/memory` and the conformance suite `messaging/messagingtest`; `messaging/rabbitmq` is the driver
(amqp091-go v1.17.0, its own reconnection loop, publisher confirms always on). Retries are configured per
queue (founder, 2026-12-01): `Subscription.RetryDelays` is that queue's backoff and its number of attempts;
empty takes `Config.RetryDelays`; `Concurrency` and `HandlerTimeout` stay the broker's. Queues are created
only by `Subscribe`: the driver declares its topology there (quorum queues: the work queue, `.dlq`, one
`.retry.<delay>` queue per distinct delay; it adds bindings and never removes anything) and needs RabbitMQ
4.3 or later, tested on `rabbitmq:4.3.4-alpine`: from 4.3 a requeueing nack does not count toward the
delivery limit, which `Close` relies on. Integration tests: `just integration-rabbitmq` (a throwaway broker
in Docker; without `RABBITMQ_TEST_URL` the module skips). Built by Sonnet agents, reviewed by Opus (task
reviews and three final rounds) and blind-tested (67 tests, all passing). Merged to `main` and tagged
`messaging/v0.1.0` and `messaging/rabbitmq/v0.1.0` 2026-12-01; the design's open points 2 to 18 stand on the
lead engineer's defaults until the founder rules on them.

**Benchmarks** (founder, 2026-11-30: "benchmarks of everything, results in the README"): every
package has a module in `tests/bench/<package>` (the new ones measure the package's own API; the
older ones compare candidate libraries). `just bench-readme` runs them all, `-count 5`, saves the raw
output to `docs/bench/raw.txt` and writes the medians between the README's `bench:start`/`bench:end`
markers (`tools/benchtable`, tests in `tests/units/tools`). Run it with nothing else on the machine;
it needs cgo, and when `POSTGRES_TEST_URL`, `REDIS_TEST_URL`, `VALKEY_TEST_URL` or `RABBITMQ_TEST_URL` is unset it
starts a throwaway PostgreSQL, Redis, Valkey or RabbitMQ in Docker
(Kiri on the founder's Mac: 2 CPUs, 4 GiB, so PostgreSQL's times are not comparable with the local
files'). It stops without touching the README rather than drop a table. Redraw it when a package or
a benchmark changes. The 2026-11-30 run put snowflake's `Next` at 1.18–1.20 × bwmarrin, over the
founder's 1.10; left for the founder to rule on.

**How packages are built** (founder, 2026-11-29): each package gets a design and a plan (an Opus
designer), approved by the founder, then is run by subagents with TDD: implementers on Sonnet, task
and final reviewers on Opus, both at high effort; several packages at once when they depend only on
what is built. Agents' scratch (ledgers, briefs, review packages) lives in `.superpowers/`, ignored.

**Next:** Atta adopts the first release, and each package becomes `v1.0.0` once a program runs on
it; then the rest of the table from `kvstore` (16) on. Founder decisions on the way: `autoenv` without
`Export`; `fieldmask` without `Copy` and refusing embedded structs; cgo accepted for SQLite (fastest
driver wins); sealed values are written by a `g3 seal` command in G3deon's tools repository.
`config` and `httpserver` designs approved (2026-11-29): config reads stage and directory only from
`APP_ENV`/`CONFIG_DIR`, plain secrets in stage files are forbidden by a written rule (not enforced in
v1); httpserver statuses come only from fault kinds, uploads are JSON.

## Decisions taken with the founder (2026-11-29)

- **One repository, one Go module per package.** Each package has its own `go.mod` and is installed
  on its own (`go get go.g3deon.com/pkgs/fault`), so a project that imports `fault` does not inherit
  Fiber, OpenTelemetry, AWS, Redis or RabbitMQ in its `go.sum`.
- **Import paths** `go.g3deon.com/pkgs/<package>`; the repository is
  `github.com/g3deon/pkgs`. `go.g3deon.com` already serves one repository per path
  (`go.g3deon.com/autoenv` → `github.com/g3deon/autoenv`); the `go-imports` Worker answers every path
  under `/pkgs` with `github.com/g3deon/pkgs` (2026-11-30).
- **Versions** are tagged per package: `fault/v1.0.0`, `httpserver/v1.2.0`.
- **The same style everywhere:** G3deon's architecture rules (the `g3deon-architecture` skill): errors
  are `fault` codes, the `*slog.Logger` is injected, settings through `config`, tests under
  `tests/units/<package>/` (each its own module), standard `testing` with fakes, `-race`, files
  `snake_case.go`, comments say why, no README outside the root and `docs/`.
  The convention every package follows is written once in `docs/`.
- **A driver is its own module.** Where a package has a heavy implementation behind its interface,
  the interface, the in-memory implementation and the test helpers form one module, and each driver
  is another: `kvstore` + `kvstore/redis`, `messaging` + `messaging/rabbitmq`, `objectstore` +
  `objectstore/s3`, `notify` + `notify/email`/`notify/whatsapp`, as `database` + `database/sqlite`.
  Importing `kvstore` never pulls in go-redis.
- **fx and OpenTelemetry are opt-in.** A package's core needs only the standard library and the one
  library it wraps; fx wiring (modules, the fx event logger) and OpenTelemetry bridges live in
  separate modules a project adds when it uses them. Atta, the first consumer, uses neither.
- **`encryption` is built before `config`**, which seals secrets with it; the order below reflects it.
- **Everything is written from scratch** (founder, 2026-11-29). No code is copied from the packages
  in `prima-integrations/packages/go` or `agrotrack/packages/go`; they are only a record of what
  projects have needed so far, so the list below is not forgotten. Each package is designed here,
  tests first.
- **A driver targets a protocol, not one vendor, and is named after the best-known server.**
  `kvstore/redis` works against Redis or Valkey (both speak RESP), `messaging/rabbitmq` against an
  AMQP 0-9-1 broker, `objectstore/s3` against AWS S3, R2 or MinIO; each one's doc names the servers
  it is tested against.
- **`autoenv` and `fieldmask` move into this repository** as `go.g3deon.com/pkgs/autoenv` and
  `go.g3deon.com/pkgs/fieldmask`, **rewritten from scratch** in this style (faults, tests under
  `tests/`), keeping what they do.
- **The architecture's design is approved** (founder, 2026-11-29):
  `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md`, including the lead engineer's calls
  it lists (module numbers `900`–`999` keeping prima's, opt-in modules named `fx<package>` /
  `otel<package>`, tests and benchmarks as modules under `tests/`, `v0.x` until a program runs on a
  module, `telemetry` after the first release).
- **The first release is what Atta needs:** `fault`, `logger`, `encryption`, `autoenv`, `config`,
  `fieldmask`, `httpserver`, `database` + `qb` and `database/sqlite`, each designed, tested and tagged
  `v1` before the rest is started.

## Lead engineer's proposals, approved with the architecture's design

- **Modules depend on each other by version** (`httpserver` requires `fault` and `logger`); during
  development they are joined with `replace`, never `go.work` (G3deon's rule). Go ignores a
  dependency's `replace`, so before a module is tagged every sibling it requires is tagged first and
  required at that real version.
- **Performance:** the library under each package is chosen by a benchmark kept in the repository,
  against the candidates in the table; replacing it later needs a benchmark that shows the gain, and
  the package's API does not change.
- **One `just check`** formats, vets and tests every module with `-race` (in place, 2026-11-29).
  The SQLite engine, and the integration and benchmark modules on it, need a C compiler (cgo); `just check` skips
  them when `CGO_ENABLED=0`.
- **Atta adopts each package as it is tagged**, so the API is tested on a real program; a module is
  `v0.x` until a G3deon program runs on it (Atta for the first release), then `v1.0.0`.
- **Module numbers `900`–`999`** for `pkgs`' faults, each package keeping the number prima's copy
  gave it (`901` httpserver, `904` database, `911` config...); the table is in the design.
- **`autoenv`'s and `fieldmask`'s old repositories** are archived with a note naming the new path.

## The packages

In the order proposed for building (a package comes after those it imports); the first release is
1 to 9. "Candidates" are the libraries a benchmark chooses between, not a decision.

| # | Package | What it is | Candidates |
|---|---|---|---|
| 1 | `fault` | Errors identified by a number (`MMMEE`: module + error), common codes in the style of gRPC, context as key-value pairs, client-visible `Metadata` and `Fields` | standard library |
| 2 | `logger` | A structured `*slog.Logger`: JSON for machines, a colored line for a person | `log/slog` |
| 3 | `encryption` | Personal data at rest: AES-256-GCM seals and HMAC-SHA256 blind indexes | standard library |
| 4 | `autoenv` | Environment variables and a `.env` file into a struct, by its `env` or `json` tags | standard library |
| 5 | `config` | A program's whole configuration: environment, `.env`, the stage's YAML file, sealed secrets | `go.yaml.in/yaml/v3` |
| 6 | `fieldmask` | Dot-separated field paths over a struct: keep or apply only the fields a mask names | standard library |
| 7 | `httpserver` | The HTTP edge: app, middleware (security headers, origin, auth), JSON envelope, error answers from faults, update masks, lifecycle | Fiber v3, `net/http` |
| 8 | `database` (+ `qb`) | Engine-independent SQL storage: the DB repositories depend on, dialects, embedded migrations, common errors, a query builder | standard library |
| 9 | `database/sqlite` | The SQLite engine (Atta's server needs it) | `modernc.org/sqlite`, `ncruces/go-sqlite3`, `mattn/go-sqlite3` |
| 10 | `telemetry` | OpenTelemetry traces, metrics and logs over OTLP, and helpers that keep instrumented code short | OpenTelemetry |
| 11 | `database/turso` | The Turso engine | `turso.tech/database/tursogo` |
| 12 | `database/postgres` | The PostgreSQL engine | pgx v5 |
| 13 | `snowflake` | 64-bit time-sortable IDs, unique across nodes | standard library, `bwmarrin/snowflake` |
| 14 | `ids` | IDs that arrive as text: lists, caps, validation | standard library |
| 15 | `password` | Argon2id password hashes (OWASP's minimum profile by default, 19 MiB; a cap on simultaneous hashes; RFC 9106's profiles by configuration) | `golang.org/x/crypto` |
| 16 | `kvstore` (+ `redis`) | Short-lived shared values: revocations, counters, markers; every value expires. Memory for tests, Redis or Valkey (one Lua script makes a counter's expiry atomic) | `valkey-go` (chosen by `tests/bench/kvstore`), `rueidis`, `go-redis` v9 |
| 17 | `messaging` (+ `rabbitmq`) | Publishing and consuming events with retries and a dead-letter queue, whatever the broker. Memory for tests, RabbitMQ 4.3+ | `amqp091-go` v1.17.0 |
| 18 | `objectstore` (+ `s3`, `local`) | Bytes under a key: any S3-compatible store, a local directory, memory | AWS SDK v2, `minio-go` |
| 19 | `notify` (+ `email`, `whatsapp`) | A message to a person: a WhatsApp template or an email | — |
| 20 | `currency` | ISO 4217 currencies as a database stores them (numeric code) | standard library, `Rhymond/go-money` |

`telemetry` moved after the first release (proposal): with OpenTelemetry opt-in, nothing there needs it.

## Open, for the next session

- How `agrotrack` and `prima-integrations` move to `pkgs`, and when.
- Whether `password`'s `Verify` needs a tighter ceiling: it follows the parameters stored in a hash
  (up to 4 GiB and 64 iterations), so the cap of `MaxConcurrent` × `Memory` holds only for hashes
  made with the current settings.
- `messaging`: the open points 2 to 18 of its design, each built on the lead engineer's default
  (`docs/superpowers/handoff/messaging.md`, section 8); two need the founder's hand: whether the
  integration module without a broker should fail like PostgreSQL's (13) and whether `bench-readme`
  starts a RabbitMQ (14, done in the `justfile`).
