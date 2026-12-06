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
a `TestMain` that stops) fails the recipe without touching the picture. PostgreSQL's, S3's and
libSQL's integration modules need a server (PostgreSQL, MinIO, sqld) and are left out (`just
integration-postgres`, `just integration-s3`, `just integration-libsql`). Redraw the picture when a package is added or its tests
change.

`.github/workflows/ci.yml` (badge "CI" in the README) runs `just check` on Linux for every push to
`main` and every pull request; it passed on PRs #2 and #3. Since 2026-12-05 it runs Go 1.27 (json v2 by default) and a second job, `check-nojsonv2`, runs `just check` again with `GOEXPERIMENT=nojsonv2` (json v1); its actions are pinned by commit and its token reads only. A third job, `recipes`, calls `just` on Ubuntu, macOS and Windows (from PowerShell there, through Git for Windows' bash), checked out with `core.autocrlf=true`: `_bench-splice` on the README and on a copy, and `just integration`. Recipes longer than a command live in `scripts/*.sh`. The README is short on purpose (founder,
2026-11-30): the badges, one table of packages, the picture, install and usage; the rest is in
`docs/`.

## G3deon's tools (`g3`)

They live in `g3deon/tools`, checked out beside this repository, and run as `g3` (installed by `just
install` there). `g3 tools` lists every tool and its command (skills, `g3 check`, brand, banners,
papers, sounds); `g3 doctor` says which programs are missing. Use them instead of copying a tool or
a skill into this repository.

**Skills work like `node_modules`.** `skills-lock.json` is the manifest and lock: it pins each skill
to a source commit and a content hash, and it is committed. The skills themselves (`.agents/`,
`.claude/skills/`) and Superpowers' working state (`.superpowers/`) are git-ignored and never
pushed.

- `just skills` runs `g3 skills add base go`: it merges the catalog's pinned entries into the lock
  (never bumping one already pinned), restores exactly what the lock pins with a pinned `skills` CLI
  and `--frozen-lockfile`, and copies G3deon's private skills (`g3deon-architecture`).
- `g3 skills` lists the groups (`base`, `go`, `web`, `design`, `motion`, `backend`, `rust`); `g3
  skills add <group|skill>` adds one. `base` is always included.
- To look for a skill, use the `find-skills` skill (in `base`). A skill worth keeping goes into
  `tools/skills/catalog.json` with its `commit` and `computedHash` (`g3` refuses an entry without
  them), then into this project with `g3 skills add`; never `npx skills add` straight into a
  project.
- Bumping a skill is a commit of `skills-lock.json` of its own, never a side effect.
- `g3 check` runs the checks of the technologies this project uses.

## Worktrees (git-twig)

- For a parallel checkout use `git twig new -b <branch> ../<folder> HEAD`, never `git worktree add`;
  it takes the same arguments and makes an ordinary worktree.
- `git twig list` lists them. Ask Daniel before cleaning one up with `git twig remove`.
- A new worktree stays on the same disk as the repository. It copies neither local changes nor
  ignored files (`.env`, `node_modules`, `.superpowers/`).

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

`objectstore` (2026-12-01) went through it in four files, 125 tests: core and `memory` 28, `local` 38,
`s3` offline 31 and `s3` on MinIO 28 (the last skip without `OBJECTSTORE_S3_TEST_URL`). They found:
`Open` accepted a `Secret` built with `NewSecret` that held a sealed `enc:` text; the answers to HEAD
requests (`Stat`, `Open`'s check of the bucket) carried codes minio-go invents; a prefix ending in `.`
that MinIO refuses; `List`'s `Modified` kept milliseconds where `Get` and `Stat` give seconds; and docs
that disagreed with the code (absolute symlinks in `local`, `%p` past `Secret`'s redaction, the retry
rule). All fixed; one blind test (`ExpiredToken`) was edited to the documented rule (open item 19).

## State (2026-11-30)

2026-12-06: error answers became codes only (`{"code":10801}`, plus `fields` and `metadata`); `httpserver`'s
`Config.DebugErrors` adds `message` and `debug` in development (a warning at `New`; not limited to loopback,
the founder needs it through Docker), and `config` gained `Stage` (a `Stage` field `Load` would not set, or a
tagged one, is refused). Built by Sonnet on m4well, reviewed by Opus (tasks and final) and by Fable for
security (no Critical or High; fixed and re-checked); tagged `httpserver/v0.3.0` and `config/v0.2.0`. Design in
`docs/superpowers/specs/2026-12-06-error-codes-only-design.md`.

Fourteen modules are built, reviewed, merged and tagged `<module>/v0.1.0`: `fault`, `logger`,
`encryption`, `autoenv`, `config`, `fieldmask`, `httpserver`, `database` (with `qb`),
`database/sqlite`, `database/turso`, `database/postgres`, `telemetry`, `snowflake` and `password`;
`messaging`, `messaging/rabbitmq`, `kvstore`, `kvstore/redis`, `notify`, `notify/email` and
`notify/whatsapp` were tagged `v0.1.0` on 2026-12-01, `objectstore`,
`objectstore/local` and `objectstore/s3` on 2026-12-02, `ids`, `currency` and `permissions` on 2026-12-04, and
`database/libsql` and `approvals` (`v0.1.0`), `httpserver` and `messaging` (`v0.2.0`) on 2026-12-05 (see below):
every module on `main` is tagged.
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
agents (engineer, blind tester, benchmarks) and reviewed by Opus; merged to `main`, tagged `ids/v0.1.0` 2026-12-04.

`kvstore` (16, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-kvstore-design.md`, handoff in
`docs/superpowers/handoff/kvstore.md`): five methods, every write with a TTL, faults of module `910`,
`memory` and `kvstoretest` (the conformance suite) in the core module; the driver `kvstore/redis` on
`valkey-go` (median ratio 1.04 against rueidis's 1.09 and go-redis's 1.44, which also allocates 9–14
times per call against 1–4; the run was on a loaded machine), tested against Redis 8.12, Valkey 9.2
and once Redis 6.2. Built by Sonnet agents, reviewed by Opus (six final rounds) and blind-tested.
Merged to `main` and tagged `kvstore/v0.1.0` and `kvstore/redis/v0.1.0` 2026-12-01; `kvstore/redis`
requires `kvstore` v0.1.0 with no `replace`. Founder (2026-12-01) accepted the defaults of the nine open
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
`.retry.<step>` queue per step of the delays, `orders.retry.1`, `.2`...; it adds bindings and never removes
anything, and a step whose delay changed is refused as `ErrTopology`) and needs RabbitMQ
4.3 or later, tested on `rabbitmq:4.3.4-alpine`: from 4.3 a requeueing nack does not count toward the
delivery limit, which `Close` relies on. Integration tests: `just integration-rabbitmq` (a throwaway broker
in Docker; without `RABBITMQ_TEST_URL` the module skips). Built by Sonnet agents, reviewed by Opus (task
reviews and three final rounds) and blind-tested (67 tests, all passing). Merged to `main` and tagged
`messaging/v0.1.0` and `messaging/rabbitmq/v0.1.0` 2026-12-01, and `messaging/rabbitmq/v0.1.1` 2026-12-02
after the founder asked for delay queues named by step (`orders.retry.1`, no unit in the name; v0.1.0 named
them `orders.retry.10s`); the design's open points 2 to 18 stand on the
lead engineer's defaults until the founder rules on them.

`objectstore` (18, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-objectstore-design.md`, handoff
in `docs/superpowers/handoff/objectstore.md`) is `Store` (`Put`, `Get`, `Stat`, `Delete`, `List`), one key
rule and one content-type rule enforced the same in every driver, faults of module `914`, and three
modules: `objectstore` (the port, `memory` and `objectstoretest`, the conformance suite every driver
passes), `objectstore/local` (a directory, on `os.Root` and `golang.org/x/sys/unix`, one file per object
with a 512-byte header; Linux and macOS) and `objectstore/s3` (any S3-compatible store, tested only on
MinIO; AWS S3 and R2 are named as untested). The S3 library is `minio-go`, chosen by the memory gate of
`tests/bench/objectstore`: the AWS SDK was faster (median score ratio 0.757 over three noisy runs) but
its 64 MiB streaming `Put` peaked at 40.1 MiB of live heap against the 32 MiB gate, and a candidate that
fails a gate loses whatever its score (the founder's call to overrule, item 14). The shipped
small-object path sends a body of up to one part as one `PUT` (minio-go alone makes three requests and
allocates 17 MiB even for 1 KiB); a larger one is a multipart upload that peaks at 16.4 MiB. MinIO for
the tests is Chainguard's image pinned by digest (the official images are no longer published):
`just integration-s3`, and `bench-readme` starts one. Built by Sonnet agents with TDD, reviewed by Opus
(task reviews and five final rounds) and blind-tested. Merged to `main` and tagged `objectstore/v0.1.0`,
`objectstore/local/v0.1.0` and `objectstore/s3/v0.1.0` 2026-12-02; the design's 19 open items stand on
their defaults until the founder rules on them.

`currency` (20, 2026-12-01; designs in `docs/superpowers/specs/2026-12-01-currency-design.md` and
`2026-12-01-currency-amount-design.md`, handoff in `docs/superpowers/handoff/currency.md`) is a `uint16`
numeric code over a compact table (258 dense rows, a numeric index and a two-level alphabetic index: 23,084
bytes of arrays against 75,152 flat, accepted by the 1 ns rule) generated from SIX's ISO 4217 lists one
(2026-09-17) and three (2026-01-01), `Parse` in any case, and an `Amount` (`int64` minor units and a
`Currency`, checked arithmetic, `Split`, JSON `{"amountMinor","currency"}`), with faults `90301`-`90306`;
go-money failed the gates. Merged; tagged `currency/v0.1.0` 2026-12-04.

`permissions` (21, 2026-12-02, DEVOPS-511; design in `docs/superpowers/specs/2026-12-02-permissions-design.md`,
an example integration in `docs/superpowers/specs/2026-12-03-permissions-limited-scopes.md`, handoff in
`docs/superpowers/handoff/permissions.md`): a generic library (founder, 2026-12-04: `pkgs` is open source and
G3deon is one consumer). A service declares a catalog, an issuer assigns grants and denials, an enforcer loads
a set and asks `Allows(set, requirement)`, a pure check with no allocation. A permission is
`service:domain.action[.scope]`; a scope is `all` (covers every scope of its permission), `own` (no resource
list: the owning service says whether the caller owns the resource, `req.On(id).Owned(true)`) or a list whose
grant carries resource IDs (`{"permission":"atta:agents.edit.selected","resources":["12"]}`, text IDs
`[A-Za-z0-9_-]{1,64}`, exact comparison). A grant may be a denial (`"deny":true`, for a whole permission or for
resources) and a denial always wins, `all` included; `own` cannot be denied. An enforcer loads a set with
`Catalog.Admit`, which keeps every denial and what the catalog admits and lists what it refuses
(`Catalog.CheckSet`, all or nothing, is the issuer's). `Set.Coverage` answers a list in eight states (none,
some, all, own, their combinations and "except" the denied IDs) for a query filter; `Denies` and `Set.Denied`
answer denials. `Format` and `LogValue` print counts, never a resource ID (`%p`, `%w` and a `Set` nested in
another value given to slog's JSON handler stay the caller's). Strict JSON reader (keys after unescaping,
duplicates, surrogates, BOM all `Malformed JSON`) so serde and Go agree; `permissions/vectors.json` (version 2)
is the contract GodEye passes too. Faults of module `918`. In G3deon's integration (the analysis, labelled an
example): tokens carry identity only; a set is one user's in one organization, looked up in Com and cached in
`kvstore`, dropped by a `messaging` event from an outbox, with a revocation floor so a removed grant never
survives; Com down with nothing cached is 503; a handler loads what it acts on within the caller's
organization before `Allows`. Three rounds: designed by Opus (rounds 1-2) and Fable (round 3) and coordinated by
Opus, built by Sonnet with TDD, reviewed by Opus and by Fable for security, blind-tested in three rounds (98 tests,
all passing), fuzzed on Windows (round 2: about 182 million executions; round 3: about 287 million, 15 minutes
a target; no failure). Every open item was decided by the founder on 2026-12-04 (the design's status). Merged
to `main` 2026-12-03 (rounds 1-2) and 2026-12-04 (round 3), and tagged
`permissions/v0.1.0` 2026-12-04 (at `a79c65f`), the tag GodEye copies the vectors from.

`database/libsql` (22, 2026-12-03; design in `docs/superpowers/specs/2026-12-03-libsql-design.md`) is the
engine of `database` for a remote libSQL database: Turso Cloud, and `sqld` on a machine. The driver is
`libsql-client-go` (pure Go, pinned at a pseudo-version, deprecated upstream and untagged): the founder
pinned it on 2026-12-03 and, after the evaluation of 2026-12-04 (`tests/bench/libsql`: it passes every gate on
sqld and on Cloud; `go-libsql` is faster, 1.00 against 1.15, but does not build on Go 1.26.11, runs only the
first statement of a migration file and needs the token in the URL; `tursogo` has no remote mode; a Hrana
client of our own is about a week and would still read SQLite's messages), chose to keep it that day. The
engine wraps the driver's connector so that no error carries a statement, a URL or a token, adds the `Ping`
the driver lacks, and classifies by SQLite's message (Hrana gives the primary code only). Checked on a
Turso Cloud database the founder made (destroyed afterwards): foreign keys on in every connection, idle
connections safe, and one bug found and fixed (`Ping` failed every other call because Cloud closes a stream
after each statement outside a transaction). Blind round (2026-12-04): 44 tests by an Opus agent that saw
only `go doc`, 41 passing at first and 3 failing, now all passing. They found: an `ErrOpen` that names the
host while the docs said "a fixed reason" (the host is intended, as in PostgreSQL's; the docs say so), a
trigger whose `RAISE` imitates SQLite's message, classified as SQLite's (Hrana gives no extended code to tell
them apart, so the docs state the limitation, open item for the founder), and the driver's bare errors
(`Transaction timed out`, a transaction idle past 10 seconds: sqld's bodiless 400, Cloud's message and 404)
that `Wrap` did not read as `ErrTimeout` (now they do, as the connector's). Built by the backend engineer
(Opus 5.5, as the commits say), blind-tested by one Opus agent and fixed by another. The Opus final review
(2026-12-04) found no blockers and two things to fix, both fixed: `database.Migrate` failed on Cloud (it
keeps one connection and runs `PRAGMA foreign_keys=OFF` apart from the `BEGIN`, and Cloud closes a stream
after a statement outside a transaction; now the pragma and the `BEGIN` travel in one request, tested on
Cloud with a rebuild of a table a child references with `ON DELETE CASCADE`, and on sqld) and `Commit` and
`Rollback` had no time limit (the driver's use a context that never ends; now they go through the
connection, the commit with the transaction's context and the rollback within 5 seconds). Smaller fixes: an
answer cut short or not JSON is `ErrUnavailable`, and the docs of `ErrOpen`'s fields and this paragraph's
bench sentence. Nothing of the review is left pending. Merged to `main` (PR #6) and tagged
`database/libsql/v0.1.0` 2026-12-05.

`approvals` (23, 2026-12-02, round 2 on 2026-12-04; designs in `docs/superpowers/specs/2026-12-02-approvals-design.md` and `docs/superpowers/specs/2026-12-04-approvals-round2-design.md`, plan in `docs/superpowers/plans/2026-12-02-approvals.md`, handoff in `docs/superpowers/handoff/approvals.md`) verifies that a person approved an action: a WebAuthn assertion (ES256, a passkey) over the SHA-256 of a canonical statement that names the deployment, the Host, the proposal, the capability, the arguments' hash, the evidence's hash and the job version, and the signed, versioned manifest of trusted keys. Round 2 (DEVOPS-561, 562, 564, 575, the founder's decisions of 2026-12-04): a key holds one use for life (`approve` or `admin`); every manifest carries a signed `issuedAt` and `Verify` refuses a head older than `MaxManifestAge` (30 days by default, 1 to 90) with `ErrManifestStale`; `Verify` checks the signature before comparing the statement (no oracle), takes the evidence bytes and returns the canonical arguments; a statement may require a second factor (`otp`, suite `webauthn-es256+factors`), fail-closed, whose proof the caller checks (`ErrFactor`); the package never sends or stores codes. Hand-written protocol code on the standard library only (`crypto/ecdsa`, `crypto/sha256`, `crypto/subtle`; `encoding/json` only inside `jcs.Decode`): one module, three packages (`jcs`, `webauthn`, `approvals`), faults of module `919`. Built by Sonnet agents, fuzzed (13 targets; ten of them one hour each on an idle Linux VM on 2026-12-04, the round 2 targets 2 to 5 minutes each on Go 1.27, no finding), blind-tested (64 tests: 38, then 26 in round 2) and fixed after Opus review rounds (three before round 2; for round 2 a design review, a code and security review with mutation testing and a re-check); security-reviewed by Fable on 2026-12-05 (8 findings, none Critical or High, all fixed); CI runs every module on Go 1.27 default (json v2) and on `GOEXPERIMENT=nojsonv2`. Merged to `main` and tagged `approvals/v0.1.0` 2026-12-05 (PRs #10 and #11; `httpserver` and `messaging` tagged `v0.2.0` the same day, json v2 naming no field). **Not reviewed by Enmanuel yet**: it must not protect anything before that review.

**Benchmarks** (founder, 2026-11-30: "benchmarks of everything, results in the README"): every
package has a module in `tests/bench/<package>` (most of the new ones measure the package's own API; the
older ones and `libsql` compare candidate libraries, the drivers in `libsql`'s case). `just bench-readme` runs them all, `-count 5`, saves the raw
output to `docs/bench/raw.txt` and writes the medians between the README's `bench:start`/`bench:end`
markers (`tools/benchtable`, tests in `tests/units/tools`): a collapsible block per package; when it
compared libraries, a `#### Comparison` of their times side by side (only benchmarks two of them
share, by exact name), then a `####` subtitle and table per library or sub-package (founder,
2026-12-04). Run it with nothing else on the machine;
it needs cgo, and when `POSTGRES_TEST_URL`, `REDIS_TEST_URL`, `VALKEY_TEST_URL`, `RABBITMQ_TEST_URL` or
`OBJECTSTORE_S3_TEST_URL` is unset it starts a throwaway PostgreSQL, Redis, Valkey, RabbitMQ or MinIO in Docker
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
- **`approvals`** (founder, 2026-12-04): a dedicated RP ID and origin for approvals; `g3deon/pkgs-ts` for the
  TypeScript twins; one use per key; the second factor as an extension point; 30 days of manifest age. The
  rest of its open items were ruled by the lead engineer on the founder's delegation, 2026-12-05 (its handoff).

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
| 18 | `objectstore` (+ `local`, `s3`) | Bytes under a key: memory, a directory or any S3-compatible store (tested on MinIO), streaming both ways; one conformance suite every driver passes | `minio-go` (chosen by `tests/bench/objectstore`), AWS SDK v2 |
| 19 | `notify` (+ `email`, `whatsapp`) | A message to a person: a WhatsApp template or an email | — |
| 20 | `currency` | ISO 4217 currencies as a database stores them (numeric code) | standard library, `Rhymond/go-money` |
| 21 | `permissions` | Service permissions `service:domain.action[.scope]`: catalogs per service, grant sets, `Allows` (deny by default, no wildcards; scopes `all`, `own` and resource lists; explicit denials that always win), vectors for GodEye's Rust | standard library |
| 22 | `database/libsql` | The libSQL engine, on a remote database: Turso Cloud or `sqld` over http(s) | `libsql-client-go`, `go-libsql`, `tursogo` |
| 23 | `approvals` | Person-signed approvals: WebAuthn ES256 assertions over a canonical statement, the signed, versioned and dated manifest of trusted keys, and a fail-closed point for a second factor the caller checks. Hand-written protocol code | standard library |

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
- `objectstore`, items for the founder (design "Open for the founder"; the build follows each default):
  1. keys `a` and `a/b`: refused by `memory` and `local`, not checked by `s3`;
  2. a valid key appears in error pairs, so keys never hold personal data;
  3. `local`'s files: one per object with a 512-byte header, so a static server cannot serve them;
  4. left out of v1: copy, byte ranges, presigned URLs, conditional create, user metadata, folder
     listing, `StartAfter`, a size cap per `Put`;
  5. `s3` takes static keys only, no IAM roles;
  6. plain `http://` endpoints are accepted;
  7. an interrupted multipart upload may stay on the server (the doc asks for a lifecycle rule);
  8. `PartSizeMiB` 8 and `Concurrency` 2, a large `Put` holds up to 24 MiB, their product is at most
     256 MiB;
  9. `memory` has no size limit;
  10. MinIO for tests is Chainguard's image by digest;
  11. `s3` is tested only on MinIO (AWS S3 and R2 named as untested);
  12. settings are `OBJECTSTORE_S3_*` and `OBJECTSTORE_LOCAL_ROOT`, so one program cannot load two
      buckets from the environment;
  13. one units module with three packages, so the picture draws three boxes;
  14. the S3 library: minio-go by the memory gate, the AWS SDK faster (0.757) but 8 MiB over the gate;
  15. `local` depends on `golang.org/x/sys/unix`, so Linux and macOS only;
  16. `s3`'s `List` skips objects whose keys the rules refuse (the console's `dir/` markers);
  17. `Secret` is a struct around a pointer, not a string type, so a `Config` literal uses `NewSecret`;
  18. `s3.Open` takes a context and `local.Open` does not; `Close` differs by driver;
  19. `s3` retries minio-go's own list (`ExpiredToken` is tried 3 times), documented exactly.
- `approvals`: Enmanuel's review (DEVOPS-504) before it protects anything; the picture draws five boxes for
  it (the test doubles under `internal` have their own tests); the TypeScript twin in `g3deon/pkgs-ts`
  (round 2's vectors).
- `database/libsql`: libsql-client-go sends every request through `http.DefaultClient`, which keeps 2 idle
  connections per host, so with more than 2 queries at once the rest open a new TCP connection each (a
  handshake per query and sockets in TIME_WAIT; `tests/bench/libsql` ran a Mac out of ephemeral ports on
  2026-12-05 and now raises it to the pool's 10, 18% faster in `PointReadParallel`). The engine cannot pass
  its own client to the driver; a busy program raises `http.DefaultTransport`'s `MaxIdleConnsPerHost`
  itself. Whether the engine documents or works around this is open.
