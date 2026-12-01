![pkgs: written once, read the same everywhere](assets/banner.png)

# pkgs

Shared Go packages for G3deon's projects: errors, configuration, logging, HTTP, databases, IDs and
more, written once in one style. Each package is its own Go module, so you install only what you use.

[![CI](https://github.com/g3deon/pkgs/actions/workflows/ci.yml/badge.svg)](https://github.com/g3deon/pkgs/actions/workflows/ci.yml) [![Go version](https://img.shields.io/github/go-mod/go-version/g3deon/pkgs?filename=fault%2Fgo.mod)](fault/go.mod) [![Last commit](https://img.shields.io/github/last-commit/g3deon/pkgs)](https://github.com/g3deon/pkgs/commits/main) [![Stars](https://img.shields.io/github/stars/g3deon/pkgs?style=flat)](https://github.com/g3deon/pkgs/stargazers) [![Issues](https://img.shields.io/github/issues/g3deon/pkgs)](https://github.com/g3deon/pkgs/issues) [![Pull requests](https://img.shields.io/github/issues-pr/g3deon/pkgs)](https://github.com/g3deon/pkgs/pulls) [![Code size](https://img.shields.io/github/languages/code-size/g3deon/pkgs)](https://github.com/g3deon/pkgs)

## Packages

| Package | What it does |
|---|---|
| `fault` | Errors identified by a number, with a kind (who caused it), log context and client-visible fields |
| `logger` | A structured `*slog.Logger`: JSON for machines, a colored line for a person |
| `encryption` | Personal data at rest: AES-256-GCM seals and HMAC-SHA256 blind indexes |
| `autoenv` | Environment variables and a `.env` file into a struct |
| `config` | A program's configuration: environment, `.env`, the stage's YAML file and sealed secrets |
| `fieldmask` | Dot-separated field paths over a struct, for PATCH-style updates |
| `httpserver` | The HTTP edge on Fiber v3: middleware, JSON envelope, error answers from faults, lifecycle |
| `database` + `qb` | Engine-independent SQL storage: dialects, migrations, common errors, a query builder |
| `database/sqlite` | The SQLite engine |
| `database/turso` | The Turso engine, on a local file |
| `database/postgres` | The PostgreSQL engine |
| `telemetry` | OpenTelemetry traces, metrics and logs over OTLP, off by default |
| `snowflake` | 64-bit time-sortable IDs, unique across nodes |
| `password` | Argon2id password hashes, with a cap on how many run at once |

## Tests

One cell per test, one box per package: green passes, grey is pending, red fails.

![Test progress: one cell per test](docs/progress.svg)

## Install

```sh
go get go.g3deon.com/pkgs/fault@v0.1.0
go get go.g3deon.com/pkgs/httpserver@v0.1.0
```

Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); the first thirteen are at `v0.1.0` today and `password` gets its tag when it is merged.

## Usage

Every example here is condensed from a runnable `Example` under [tests/units](tests/units).

**Errors with a number, a kind and context** (`fault`), answered by the HTTP edge (`httpserver`):

```go
var errOrderNotFound = fault.Define(30101, fault.NotFound, "Order not found")

err := fault.New(errOrderNotFound, "orderID", 42)
fmt.Println(err)                                   // 30101 Order not found orderID=42
fmt.Println(fault.Is(err, fault.NotFound))         // true: decide by kind, not by text

srv, _ := httpserver.New(httpserver.Config{}, log)
srv.Group("").Get("/orders/{id}", func(c *httpserver.Ctx) error {
	return fault.New(errOrderNotFound, "id", c.Param("id"))
})
// GET /orders/7 -> 404 {"data":null,"error":{"code":30101,"message":"Order not found"}}
```

**Configuration** from the environment, `.env` and the stage's YAML (`config`):

```go
var cfg struct {
	HTTP struct {
		Port int `yaml:"port" default:"8080"`
	} `yaml:"http"`
	Database struct {
		URL string `env:"DATABASE_URL"`
	}
}
err := config.Load("api", &cfg) // reads configs/api/<stage>.yml, the stage from APP_ENV
```

**Personal data at rest** (`encryption`):

```go
ring, _ := encryption.NewKeyring("k1:" + key)
sealed := ring.Seal("001-1234567-8", "users.national_id")
opened, _ := ring.Open(sealed, "users.national_id") // "001-1234567-8"
```

**Update only the fields a PATCH names** (`fieldmask`):

```go
m, _ := fieldmask.Parse("name,ship.city")
m.Keep(&body)          // clears what the client sent but did not name
m.Covers("note")       // false
```

**Queries and IDs** (`database/qb`, `snowflake`):

```go
orders := qb.NewTable(&qb.TableMetadata{
	Name:       "orders",
	Columns:    []string{"id", "user_id", "status", "version"},
	PrimaryKey: []string{"id"},
})
insertOrder := orders.Insert() // INSERT INTO "orders" ("id", "user_id", ...) VALUES (?, ?, ...)

gen, _ := snowflake.New(snowflake.Config{Node: 7})
id := snowflake.ID(gen.Next())
```

## More

| | |
|---|---|
| [Conventions](docs/CONVENTIONS.md) | The rules every package follows |
| [Error codes](docs/ERRORS.md) | Every fault code, the `MMMEE` rule and the module registry |
| [Designs](docs/superpowers/) | A design and a plan for each package |
| `just check` | Format, vet and test every module with `-race` |
| `just progress` | Redraw the test picture above |
| `just integration` | Integration tests (PostgreSQL's only with `POSTGRES_TEST_URL`) |
| `just bench <package>` | The benchmark behind a package's library |

The banner's photograph is by David Hablützel, from Pexels.
