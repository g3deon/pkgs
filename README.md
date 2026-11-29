![pkgs: written once, read the same everywhere](assets/banner.png)

# pkgs

G3deon's shared Go packages: written once, in one style, so every project reads the same.

## The idea

Every G3deon project needs the same things: errors a client can rely on, configuration, logs,
telemetry, an HTTP edge, databases, IDs. Today each project carries its own copy, and the copies
drift apart.

`pkgs` holds them once. Each package wraps the best-performing library for its job behind a G3deon
API, so a project never depends on the library underneath, and replacing it, when a benchmark kept
here shows the gain, changes no project. Each package is its own Go module, installed on its own:

```sh
go get go.g3deon.com/pkgs/fault
```

so a project that only needs `fault` does not pull in an HTTP framework, a broker or a cloud SDK.

The first packages are `fault`, `logger`, `config` and `telemetry`; then the HTTP edge, the databases
(PostgreSQL, SQLite, Turso) and the rest. The full list, in order, is in [CLAUDE.md](CLAUDE.md).

## Status

An idea. Nothing is built yet; the decisions taken so far and what is open are in
[CLAUDE.md](CLAUDE.md). When there is code, each test will be a cell of a picture here, as in Atta.

Its picture is a honeycomb: every cell built once to one shape, so the whole hive reads the same.
The banner's photograph is by David Hablützel, from Pexels.
