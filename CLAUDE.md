# pkgs

G3deon's shared Go packages: the code every G3deon project needs and today copies (errors,
configuration, logging, telemetry, HTTP, databases, IDs...), written once with one style, so every
project reads the same and switching projects costs nothing. Each package wraps the best-performing
library for its job behind a G3deon API, so a project never depends on the library underneath.

**Language:** code, comments and documents in English. The founder writes in Spanish; answer in
Spanish.

## Tests, when there is code

The README shows every test as a cell of a picture by area and requirement, passing, pending or
failing, in the style of Atta's `docs/progress.svg` (drawn by `just progress` from one run of the
suite; Atta's `tools/progress` and QLT-6). Not built yet.

## State (2026-11-29)

Nothing is built. The repository holds this file (the idea, the decisions taken so far and the list
of packages) and a README with the idea. It is `github.com/g3deon/pkgs`, private for now (a library
`go get` fetches from `go.g3deon.com` is public, as `autoenv` is, or needs `GOPRIVATE`), and is not
yet served by `go.g3deon.com`. It was started from a conversation in the `atta` repository, whose server needs
`fault`, `config`, `logger`, `httpserver` and `database/sqlite`.

**Next session:** brainstorm what is still open (below), write the design to
`docs/superpowers/specs/`, get the founder's approval, then a plan, then tests, then code
(Superpowers, as in `atta`).

## Decisions taken with the founder (2026-11-29)

- **One repository, one Go module per package.** Each package has its own `go.mod` and is installed
  on its own (`go get go.g3deon.com/pkgs/fault`), so a project that imports `fault` does not inherit
  Fiber, OpenTelemetry, AWS, Redis or RabbitMQ in its `go.sum`.
- **Import paths** `go.g3deon.com/pkgs/<package>`; the repository is meant to be
  `github.com/g3deon/pkgs`. `go.g3deon.com` already serves one repository per path
  (`go.g3deon.com/autoenv` → `github.com/g3deon/autoenv`); it needs a `go-import` entry for `pkgs`,
  which the founder adds.
- **Versions** are tagged per package: `fault/v1.0.0`, `httpserver/v1.2.0`.
- **The same style everywhere:** G3deon's architecture rules (the `g3deon-architecture` skill): errors
  are `fault` codes, the `*slog.Logger` is injected, settings through `config`, tests under
  `tests/units/<package>/` (each its own module), standard `testing` with fakes, `-race`, files
  `snake_case.go`, comments say why, no README outside the root and `docs/`.
  The convention every package follows is written once in `docs/`.

## Lead engineer's proposals, not yet approved

- **The starting point is the copy in `prima-integrations/packages/go`** (module
  `go.prima.com.do/packages/go`), the newest (2026-11-13) and most complete. The copy in
  `agrotrack/packages/go` (`go.agrotrack.do/packages/go`) is older and has drifted: `config` lacks
  sealed values, `database` lacks the `sqlite` and `turso` engines, `httpserver` differs. Both are
  one module for every package; they are split here.
- **Generalised on the way in:** whatever names a product goes (`PRIMA_SECRET` becomes a variable the
  caller names; prima's module and package names); product-specific packages stay behind (`didit`,
  the client of a vendor prima uses).
- **Modules depend on each other by version** (`httpserver` requires `fault` and `logger`); during
  development they are joined with `replace`, never `go.work` (G3deon's rule).
- **Performance:** the first release keeps prima's libraries. Replacing the library under a package
  needs a benchmark kept in the repository that shows the gain; the package's API does not change.
- **One `just check`** formats, vets and tests every module with `-race`.

## The packages

In the order proposed for building. "Wraps" is what prima's copy uses today.

| # | Package | What it is | Wraps |
|---|---|---|---|
| 1 | `fault` | Errors identified by a number (`MMMEE`: module + error), common codes in the style of gRPC, context as key-value pairs, client-visible `Metadata` and `Fields` | standard library |
| 2 | `logger` | A structured `*slog.Logger`: JSON for machines, a colored line for a person | `log/slog` |
| 3 | `config` | A program's whole configuration: environment, `.env`, the stage's YAML file, sealed secrets | `go.g3deon.com/autoenv`, `go.yaml.in/yaml/v3` |
| 4 | `telemetry` | OpenTelemetry traces, metrics and logs over OTLP, and helpers that keep instrumented code short | OpenTelemetry |
| 5 | `httpserver` | The HTTP edge: app, middleware (security headers, origin, auth), JSON envelope, error answers from faults, update masks, lifecycle | Fiber v3, uber/fx, `go.g3deon.com/fieldmask` |
| 6 | `database` (+ `qb`) | Engine-independent SQL storage: the DB repositories depend on, dialects, embedded migrations, common errors, a query builder | standard library |
| 7 | `database/postgres` | The PostgreSQL engine | pgx v5 |
| 8 | `database/sqlite` | The SQLite engine (Atta's server needs it) | `modernc.org/sqlite` |
| 9 | `database/turso` | The Turso engine | `turso.tech/database/tursogo` |
| 10 | `snowflake` | 64-bit time-sortable IDs, unique across nodes | `github.com/bwmarrin/snowflake` |
| 11 | `ids` | IDs that arrive as text: lists, caps, validation | standard library |
| 12 | `encryption` | Personal data at rest: AES-256-GCM seals and HMAC-SHA256 blind indexes | standard library |
| 13 | `password` | Argon2id password hashes (RFC 9106, second recommended parameters) | `golang.org/x/crypto` |
| 14 | `kvstore` | Short-lived shared values: revocations, counters, markers; every value expires | `go-redis` v9 |
| 15 | `messaging` (+ `rabbitmq`) | Publishing and consuming events with retries and a dead-letter queue, whatever the broker | `amqp091-go` |
| 16 | `objectstore` | Bytes under a key: R2 (S3 API), a local directory, memory | AWS SDK v2 |
| 17 | `notify` | A message to a person: a WhatsApp template or an email | — |
| 18 | `currency` | ISO 4217 currencies as a database stores them (numeric code) | `github.com/Rhymond/go-money` |

## Open, for the next session

- Approve or change the proposals above (prima as the base, the order, the benchmark rule).
- Whether `go.g3deon.com/autoenv` and `go.g3deon.com/fieldmask` join this repository or stay apart.
- Which candidates to benchmark first (for example `rueidis` against `go-redis`, a pure-Go SQLite
  against the C one).
- How `agrotrack`, `prima-integrations` and `atta` move to `pkgs`, and when.
- The convention document's name and contents.
