# pkgs: architecture of the repository

Status: approved by the founder, 2026-11-29.

## Intent

Every G3deon project needs the same Go code (errors, configuration, logs, HTTP, databases, IDs) and
today each carries a drifting copy. `pkgs` holds it once, in one style, each package wrapping the
best-performing library for its job behind a G3deon API, so a project never depends on the library
underneath and switching projects costs nothing.

This document is the shape every package is built into: folders, modules, tests, benchmarks, error
codes, opt-in integrations and releases. Each package then gets its own design (its API) before its
tests and code. The decisions it rests on are in `CLAUDE.md`.

**Goals:** a project installs only what it imports; every package reads the same; the library under
a package can be replaced without touching a project.
**Non-goals:** product-specific code (a vendor's client, a product's settings); frontend packages.
**Anti-goals:** a project that imports `fault` and finds Fiber, fx, OpenTelemetry or a database
driver in its `go.sum`; two packages that solve the same thing two ways.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| One module for everything, as in prima and agrotrack | One tag, one `go.mod`; every project downloads every dependency | Rejected by the founder |
| One module per package | Isolation per package, but `kvstore` still drags go-redis, `logger` fx and OpenTelemetry | Rejected by the founder |
| One module per package, per driver and per opt-in integration | More `go.mod` files and tags; a project gets only what it imports | **Chosen by the founder** |

Everything is written from scratch: the copies in prima and agrotrack are only a record of what
projects have needed.

## Layout

```text
pkgs/
  fault/                      go.mod  go.g3deon.com/pkgs/fault
  logger/                     go.mod
  logger/fxlogger/            go.mod  opt-in: the fx event logger on a *slog.Logger
  encryption/                 go.mod
  autoenv/                    go.mod
  config/                     go.mod
  fieldmask/                  go.mod
  httpserver/                 go.mod
  httpserver/fxhttpserver/    go.mod  opt-in: the server as an fx module with its lifecycle
  database/                   go.mod  database and database/qb (qb is a package of this module)
  database/sqlite/            go.mod
  ...                         the rest, in the order of CLAUDE.md
  tests/
    units/<package>/          go.mod  standard testing and fakes, run by `just check`
    integration/<package>/    go.mod  //go:build integration; drivers against real servers
    bench/<package>/          go.mod  one benchmark per candidate library
  docs/
    README.md                 the index of docs
    CONVENTIONS.md            how every package is written, once
    ERRORS.md                 the module numbers and every fault code pkgs defines
    superpowers/specs/, superpowers/plans/
  justfile, skills-lock.json, CLAUDE.md, AGENTS.md, README.md
```

- **A package is a module** in a folder at the root, named as it is imported. A driver or an opt-in
  integration is a module in a folder inside it (`kvstore/redis`, `logger/fxlogger`). Go leaves a
  nested module out of its parent, so `kvstore` never sees go-redis.
- **A package's folder holds only what a consumer downloads:** no tests, no `cmd/`. Tests live in
  `tests/`, as in every G3deon project; the module path of a test module is
  `go.g3deon.com/pkgs/tests/<level>/<package>`.
- **Helpers a consumer's own tests use** (an in-memory store, a fake) are packages inside the module
  they belong to (`kvstore/memory`, `kvstore/kvstoretest`), never in `tests/`.
- **Every `go.mod`** has the same `go 1.26.0` line. No `toolchain` line while it would repeat the
  `go` line: `go mod tidy` removes it then, so pinning a different toolchain is a decision of its own.

## Dependencies between modules

- Each module requires its siblings by version. While a sibling is not tagged, it is required as
  `v0.0.0` with `replace go.g3deon.com/pkgs/<sibling> => ../<sibling>`; no `go.work`.
- Go ignores a dependency's `replace`, so a tagged module must not need one: before a module is
  tagged, every sibling it requires is tagged first, its `require` names that version and the
  `replace` is removed. (A check for this in `just check` is to be built with the first release.)
- A package's core imports only the standard library, its siblings and the one library it wraps.
  fx, OpenTelemetry and anything else a project may not use live in an opt-in module named
  `<integration><package>` inside the package (`logger/fxlogger`, `httpserver/otelhttpserver`), so
  its Go package name says both what it is and what it adapts.

## Error codes

`fault` codes are `MMMEE`: a three-digit module and a two-digit error. G3deon gives `100`–`899` to a
project's services and `900`–`999` to shared libraries (`g3deon-architecture`, errors). `pkgs` owns
`900`–`999`, and a package keeps the module number prima's and agrotrack's copies already gave it,
so a project that moves sees the same modules:

| Module | Package | | Module | Package |
|---|---|---|---|---|
| `901` | `httpserver` | | `909` | `encryption` |
| `903` | `currency` | | `910` | `kvstore` |
| `904` | `database` (and its engines) | | `911` | `config` |
| `905` | `snowflake` | | `912` | `notify` |
| `906` | `password` | | `913` | retired (prima's `didit`; never reused) |
| `907` | `telemetry` | | `914` | `objectstore` |
| `908` | `messaging` | | | |

A package not in the table takes the next free number (`915` onward; `902` is free too) when it is
designed. The errors inside a module are designed anew with the package, so a code's two last digits
promise nothing from the old copies. `docs/ERRORS.md` holds every module and code; a published code
is never renumbered or reused.

## Tests and benchmarks

- `tests/units/<package>/`: standard `testing`, fakes, tables `tests`/`tt`/`give*`/`want*`, `-race`.
  Run by `just check` (in place).
- `tests/integration/<package>/`: each driver against every server its doc names, in Docker
  (`kvstore/redis` against Redis and Valkey). Run by `just integration`, to be built with the first
  driver.
- `tests/bench/<package>/`: the benchmark that chose the library under a package, kept so the choice
  can be repeated; its `go.sum` holds every candidate, so the package's own does not. Run by
  `just bench <package>`, to be built with the first package that has candidates; its results go in
  that package's design.
- The README's progress picture (as in Atta) is drawn from the unit suite once the first package
  exists.

## Releases

- Tags per module: `fault/v1.0.0`, `database/sqlite/v1.0.0`. A module is tagged `v0.x` while its
  API may change and `v1.0.0` once a G3deon program runs on it: Atta for the first release, the
  first project that adopts it for the rest.
- Written from scratch, the API owes nothing to prima's or agrotrack's: a project that moves to
  `pkgs` changes its code where the API differs, not only its imports.
- `go.g3deon.com` must answer for `go.g3deon.com/pkgs` and every path under it with
  `<meta name="go-import" content="go.g3deon.com/pkgs git https://github.com/g3deon/pkgs">`; the
  founder adds it before the first tag.
- `autoenv` and `fieldmask` move here from their own repositories, rewritten from scratch in this
  style and keeping what they do (founder). Their old repositories are then archived with a note
  naming the new path.

## Calls made by the lead engineer

Marked so they can be checked: the `fx<package>` / `otel<package>` naming of opt-in modules; tests and
benchmarks as their own modules under `tests/` (so tests use only a package's public API);
`v0.x` until a program runs on a module; module numbers `900`–`999`, keeping prima's; `telemetry`
built after the first release.

## Left to the builder

Each package's API (its own design, in the order of `CLAUDE.md`), the content of
`docs/CONVENTIONS.md` beyond this document, and how `agrotrack` and `prima-integrations` adopt `pkgs`.
