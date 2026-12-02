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
| `ids` | Lists of IDs that arrive as text (`?ids=12,7,99`): strict, capped, repeats dropped |
| `kvstore` | Short-lived shared values that always expire (revocations, rate-limit counters, idempotency markers), in memory for tests |
| `kvstore/redis` | The Redis or Valkey store, on valkey-go; a counter's expiry is atomic on the server |
| `messaging` | Publishing and consuming events: at least once, retries with backoff, a dead-letter queue; in memory or on RabbitMQ |
| `messaging/rabbitmq` | The RabbitMQ (AMQP 0-9-1) broker, 4.3 or later |
| `notify` | A message to a person: the email and WhatsApp-template ports, shared validation, a recorder for tests |
| `notify/email` | Email over SMTP submission (any server: Postfix, SES, Mailgun, Gmail…), TLS required |
| `notify/whatsapp` | WhatsApp template messages through Meta's Cloud API |
| `objectstore` | Bytes under a key, streaming both ways: the `Store` interface, an in-memory store and the conformance suite every driver passes |
| `objectstore/local` | A directory as an object store, which cannot be made to touch anything outside its root |
| `objectstore/s3` | Any S3-compatible store (tested on MinIO), on minio-go |

## Tests

One cell per test, one box per package: green passes, grey is pending, red fails.

![Test progress: one cell per test](docs/progress.svg)

## Benchmarks

Every package has a benchmark module under [tests/bench](tests/bench); `just bench-readme` runs them
all and redraws the tables below (the raw output is [docs/bench/raw.txt](docs/bench/raw.txt)). Where
a package chose its library by benchmark, both candidates are shown (`sqlite/mattn`,
`httpserver/fiber`...). PostgreSQL's and RabbitMQ's run against a local server in Docker.

<!-- bench:start -->
Measured on Apple M5, darwin/arm64, go1.26.0, 2026-11-30, median of 5 runs.

<details><summary><b>autoenv</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_Environment` | 5.40 µs | 8.81 KiB | 49 |
| `Load_Map` | 4.33 µs | 5.23 KiB | 44 |
| `Load_Defaults` | 3.94 µs | 5.07 KiB | 37 |
| `Load_Layers` | 7.30 µs | 8.35 KiB | 112 |
| `ReadFile` | 10.5 µs | 2.11 KiB | 11 |
| `Load_DotEnv` | 15.6 µs | 7.34 KiB | 56 |

</details>

<details><summary><b>config</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_ConfigDir` | 23.8 µs | 19.6 KiB | 271 |
| `Load_ProcessEnv` | 30.7 µs | 22.9 KiB | 276 |
| `Load_Search` | 40.2 µs | 22.8 KiB | 294 |
| `Load_Sealed` | 26.6 µs | 22.7 KiB | 308 |
| `LoadPart` | 21.6 µs | 18.4 KiB | 212 |

</details>

<details><summary><b>database</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Migrate_applied` | 20.8 µs | 15.8 KiB | 242 |
| `MigrationStatus` | 21.0 µs | 16.4 KiB | 243 |
| `NewTable` | 120 ns | 272 B | 5 |
| `Table_Insert` | 422 ns | 1000 B | 25 |
| `Table_Get` | 295 ns | 656 B | 15 |
| `Table_UpdateVersioned` | 452 ns | 768 B | 20 |
| `Table_Delete` | 125 ns | 224 B | 6 |
| `Table_SelectByIndexAll` | 346 ns | 696 B | 17 |
| `Raw_Select` | 274 ns | 584 B | 12 |
| `Raw_Literals` | 140 ns | 224 B | 5 |
| `Statement_SQL_question` | 44.9 ns | 144 B | 1 |
| `Statement_SQL_dollar` | 116 ns | 156 B | 7 |
| `Statement_Names` | 1.69 ns | 0 B | 0 |
| `SQLite_Insert` | 20.9 µs | 904 B | 14 |
| `SQLite_PointRead` | 5.63 µs | 1.65 KiB | 50 |
| `SQLite_Select100` | 62.9 µs | 18.5 KiB | 814 |
| `SQLite_UpdateVersioned` | 20.4 µs | 935 B | 13 |
| `SQLite_InTx10Inserts` | 122 µs | 9.85 KiB | 171 |
| `Wrap_nil` | 2.15 ns | 0 B | 0 |
| `Wrap_fault` | 139 ns | 248 B | 5 |
| `Wrap_noRows` | 125 ns | 248 B | 5 |
| `Wrap_canceled` | 128 ns | 248 B | 5 |
| `Wrap_deadline` | 123 ns | 248 B | 5 |
| `Wrap_badConn` | 132 ns | 248 B | 5 |
| `Wrap_uniqueViolation` | 203 ns | 328 B | 7 |
| `Wrap_foreignKeyViolation` | 198 ns | 296 B | 6 |
| `Wrap_other` | 175 ns | 296 B | 6 |
| `IsUniqueViolation_match` | 43.9 ns | 8 B | 1 |
| `IsUniqueViolation_otherKey` | 42.9 ns | 8 B | 1 |
| `IsUniqueViolation_notUnique` | 7.90 ns | 0 B | 0 |
| `Exec_missingArgument` | 136 ns | 224 B | 4 |

</details>

<details><summary><b>encryption</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NewKeyring_oneKey` | 632 ns | 1.72 KiB | 9 |
| `NewKeyring_threeKeys` | 1.38 µs | 4.38 KiB | 15 |
| `NewIndex` | 79.3 ns | 88 B | 3 |
| `Seal_short` | 335 ns | 288 B | 6 |
| `Seal_1KiB` | 1.79 µs | 6.41 KiB | 6 |
| `Open_short` | 174 ns | 112 B | 4 |
| `Open_1KiB` | 1.61 µs | 3.16 KiB | 4 |
| `Open_afterRotation` | 170 ns | 112 B | 4 |
| `Open_wrongPurpose` | 290 ns | 360 B | 9 |
| `IndexOf` | 302 ns | 656 B | 11 |
| `IndexMatches` | 292 ns | 656 B | 11 |

</details>

<details><summary><b>fault</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_NoPairs` | 26.1 ns | 80 B | 1 |
| `New_FourPairs` | 195 ns | 432 B | 5 |
| `Wrap_StdError` | 68.5 ns | 112 B | 2 |
| `Is_Code` | 10.4 ns | 0 B | 0 |
| `Is_Kind` | 10.5 ns | 0 B | 0 |
| `Is_Miss` | 12.8 ns | 0 B | 0 |
| `Error_FourPairs` | 270 ns | 269 B | 9 |
| `Error_Chain` | 159 ns | 269 B | 6 |

</details>

<details><summary><b>fieldmask</b> (7 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Keep_Flat/v1` | 300 ns | 400 B | 6 |
| `Keep_Flat/pkgs` | 94.4 ns | 0 B | 0 |
| `Keep_Nested/v1` | 828 ns | 1.42 KiB | 17 |
| `Keep_Nested/pkgs` | 183 ns | 0 B | 0 |
| `Keep_Parallel` | 39.0 ns | 0 B | 0 |
| `Parse` | 802 ns | 1.33 KiB | 21 |
| `Check` | 99.5 ns | 0 B | 0 |

</details>

<details><summary><b>httpserver/fiber</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 39.3 µs | 345 B | 9 |
| `Engine/GetJSON/Parallel` | 12.3 µs | 347 B | 9 |
| `Engine/PostJSON/Serial` | 28.2 µs | 2.71 KiB | 34 |
| `Engine/PostJSON/Parallel` | 13.2 µs | 2.71 KiB | 34 |
| `Engine/ErrorPath/Serial` | 42.3 µs | 297 B | 11 |
| `Engine/ErrorPath/Parallel` | 12.6 µs | 299 B | 11 |

</details>

<details><summary><b>httpserver/nethttp</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 42.2 µs | 2.76 KiB | 35 |
| `Engine/GetJSON/Parallel` | 13.7 µs | 2.77 KiB | 35 |
| `Engine/PostJSON/Serial` | 34.0 µs | 4.96 KiB | 64 |
| `Engine/PostJSON/Parallel` | 14.5 µs | 4.95 KiB | 64 |
| `Engine/ErrorPath/Serial` | 44.2 µs | 2.71 KiB | 36 |
| `Engine/ErrorPath/Parallel` | 14.5 µs | 2.72 KiB | 36 |

</details>

<details><summary><b>httpserver/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 49.0 µs | 768 B | 18 |
| `Engine/GetJSON/Parallel` | 14.0 µs | 776 B | 18 |
| `Engine/PostJSON/Serial` | 31.2 µs | 4.21 KiB | 56 |
| `Engine/PostJSON/Parallel` | 14.5 µs | 4.24 KiB | 56 |
| `Engine/ErrorPath/Serial` | 42.9 µs | 1.47 KiB | 26 |
| `Engine/ErrorPath/Parallel` | 12.6 µs | 1.48 KiB | 26 |

</details>

<details><summary><b>ids</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `ParseList_1` | 34.3 ns | 8 B | 1 |
| `ParseList_10` | 431 ns | 408 B | 4 |
| `ParseList_100` | 3.47 µs | 3.16 KiB | 4 |
| `ParseList_1000` | 31.1 µs | 44.1 KiB | 6 |
| `ParseList_repeats` | 2.58 µs | 3.16 KiB | 4 |
| `ParseList_overCap` | 18.3 µs | 248 B | 5 |
| `ParseList_badItem` | 3.90 µs | 3.41 KiB | 9 |
| `Baseline_SplitParseInt_100` | 4.77 µs | 4.91 KiB | 5 |

</details>

<details><summary><b>logger</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_JSON` | 74.8 ns | 176 B | 4 |
| `New_Pretty` | 39.9 ns | 104 B | 3 |
| `Info_JSON` | 550 ns | 32 B | 2 |
| `Info_Pretty` | 504 ns | 288 B | 3 |
| `Info_Pretty_With` | 372 ns | 272 B | 2 |
| `Debug_Disabled` | 30.5 ns | 32 B | 2 |
| `Error_JSON_Fault` | 705 ns | 240 B | 1 |
| `Error_Pretty_Fault` | 758 ns | 500 B | 3 |

</details>

<details><summary><b>password</b> (10 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Hash` | 17.1 ms | 19.0 MiB | 33 |
| `Hash_rfc9106LowMemory` | 40.8 ms | 64.0 MiB | 84 |
| `Verify` | 19.4 ms | 19.0 MiB | 31 |
| `Verify_wrongPassword` | 19.5 ms | 19.0 MiB | 32 |
| `Verify_invalidHash` | 211 ns | 280 B | 6 |
| `NeedsRehash_current` | 248 ns | 312 B | 7 |
| `NeedsRehash_weaker` | 194 ns | 312 B | 7 |
| `Hash_parallelCap1` | 19.2 ms | 19.0 MiB | 33 |
| `Hash_parallelCap4` | 6.16 ms | 19.0 MiB | 33 |
| `Hash_parallelCap16` | 5.60 ms | 19.0 MiB | 33 |

</details>

<details><summary><b>postgres</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 354 µs | 960 B | 18 |
| `PointRead` | 161 µs | 1.92 KiB | 45 |
| `Select100` | 139 µs | 18.8 KiB | 809 |
| `UpdateVersioned` | 203 µs | 991 B | 17 |
| `InTx10Inserts` | 1.76 ms | 10.6 KiB | 209 |

</details>

<details><summary><b>snowflake/bwmarrin</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 21.9 ns | 0 B | 0 |
| `NextContended` | 81.1 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 19.9 ns | 0 B | 0 |
| `Format` | 21.6 ns | 24 B | 1 |

</details>

<details><summary><b>snowflake/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 26.3 ns | 0 B | 0 |
| `NextContended` | 86.3 ns | 0 B | 0 |
| `NextSaturated` | 249 ns | 0 B | 0 |
| `NextParallelSaturated` | 249 ns | 0 B | 0 |
| `Parse` | 29.8 ns | 0 B | 0 |
| `Format` | 21.5 ns | 24 B | 1 |

</details>

<details><summary><b>sqlite/mattn</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 12.1 µs | 399 B | 10 |
| `Driver/PointRead` | 2.94 µs | 831 B | 27 |
| `Driver/PointReadParallel` | 2.19 µs | 856 B | 28 |
| `Driver/Tx` | 23.9 µs | 2.18 KiB | 70 |
| `Driver/Open` | 356 µs | 3.93 KiB | 91 |

</details>

<details><summary><b>sqlite/modernc</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 9.70 µs | 255 B | 9 |
| `Driver/PointRead` | 3.32 µs | 647 B | 23 |
| `Driver/PointReadParallel` | 2.54 µs | 704 B | 24 |
| `Driver/Tx` | 24.1 µs | 1.69 KiB | 57 |
| `Driver/Open` | 366 µs | 8.51 KiB | 157 |

</details>

<details><summary><b>sqlite/ncruces</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 14.9 µs | 463 B | 8 |
| `Driver/PointRead` | 3.44 µs | 727 B | 23 |
| `Driver/PointReadParallel` | 3.06 µs | 911 B | 27 |
| `Driver/Tx` | 24.5 µs | 2.04 KiB | 52 |
| `Driver/Open` | 336 µs | 31.9 KiB | 603 |

</details>

<details><summary><b>telemetry</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Span_off` | 162 ns | 344 B | 6 |
| `Span_sampledOut` | 314 ns | 568 B | 8 |
| `Span_sampledIn` | 738 ns | 2.50 KiB | 16 |
| `Span_sampledInParallel` | 364 ns | 1.83 KiB | 11 |
| `SpanErr_sampledIn` | 1.12 µs | 3.27 KiB | 31 |
| `CounterAdd_off` | 9.89 ns | 16 B | 1 |
| `CounterAdd_on` | 71.3 ns | 16 B | 1 |
| `Propagator_extract` | 89.2 ns | 128 B | 2 |
| `Propagator_inject` | 57.2 ns | 64 B | 1 |

</details>

<details><summary><b>turso</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 27.4 µs | 2.06 KiB | 68 |
| `PointRead` | 19.7 µs | 3.98 KiB | 169 |
| `Select100` | 314 µs | 124 KiB | 5887 |
| `UpdateVersioned` | 33.9 µs | 2.13 KiB | 67 |
| `InTx10Inserts` | 173 µs | 22.1 KiB | 740 |

</details>
<!-- bench:end -->

## Install

```sh
go get go.g3deon.com/pkgs/fault@v0.1.0
go get go.g3deon.com/pkgs/httpserver@v0.1.0
```

Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); the first fourteen are at `v0.1.0` today and `ids` gets its tag when it is merged.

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
| `just bench <package>` | One package's benchmarks, with its gates |
| `just bench-readme` | Every benchmark, into the tables above |

The banner's photograph is by David Hablützel, from Pexels.
