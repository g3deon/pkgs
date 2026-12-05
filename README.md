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
| `database/libsql` | The libSQL engine, on a remote database: Turso Cloud or `sqld` over http(s) |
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
| `permissions` | Service permissions as text (`atta:agents.edit.selected`): grammar, catalogs, grant sets from JSON with the scopes `all`, `own` and resource lists and explicit denials, and a pure `Allows` that denies by default; vectors shared with Rust |

## Tests

One cell per test, one box per package: green passes, grey is pending, red fails.

![Test progress: one cell per test](docs/progress.svg)

## Benchmarks

Every package has a benchmark module under [tests/bench](tests/bench); `just bench-readme` runs them
all and redraws the tables below (the raw output is [docs/bench/raw.txt](docs/bench/raw.txt)), one
collapsible block per package. Where a package was measured against other Go libraries (go-money and
`x/text` for `currency`, Fiber and `net/http` for `httpserver`, the Redis clients for `kvstore`...),
its block opens with a comparison of their times on the benchmarks they share, then a table per
library or sub-package. PostgreSQL's,
RabbitMQ's, libSQL's and S3's run against a local server in Docker (S3's against MinIO, libSQL's against `sqld`).

<!-- bench:start -->
Measured on Apple M5, darwin/arm64, go1.26.0, 2026-12-04, median of 5 runs.

<details><summary><b>autoenv</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_Environment` | 5.05 µs | 11.4 KiB | 49 |
| `Load_Map` | 4.09 µs | 5.23 KiB | 44 |
| `Load_Defaults` | 3.74 µs | 5.07 KiB | 37 |
| `Load_Layers` | 6.97 µs | 8.35 KiB | 112 |
| `ReadFile` | 10.2 µs | 2.11 KiB | 11 |
| `Load_DotEnv` | 14.7 µs | 7.34 KiB | 56 |

</details>

<details><summary><b>config</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_ConfigDir` | 22.3 µs | 19.6 KiB | 271 |
| `Load_ProcessEnv` | 23.4 µs | 23.0 KiB | 276 |
| `Load_Search` | 37.9 µs | 22.8 KiB | 294 |
| `Load_Sealed` | 24.9 µs | 22.7 KiB | 308 |
| `LoadPart` | 20.5 µs | 18.4 KiB | 212 |

</details>

<details><summary><b>currency</b> (38 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `cgo` | `gomoney` | `pkgs` | `xtext` |
|---|---:|---:|---:|---:|
| `NumericHit` | 15.0 ns | 566 ns | 3.05 ns | **1.84 ns** |
| `AlphaHit` | 15.8 ns | 11.3 ns | **2.47 ns** | 20.6 ns |
| `NumericMiss` | 14.6 ns | 977 ns | 79.3 ns | **1.63 ns** |
| `AlphaMiss` | 15.0 ns | **6.81 ns** | 40.0 ns | 14.5 ns |
| `AmountNew` | — | 15.2 ns | **1.63 ns** | — |
| `AmountAdd` | — | 26.0 ns | **1.91 ns** | — |
| `AmountSub` | — | 26.6 ns | **1.91 ns** | — |
| `AmountCompare` | — | **1.67 ns** | 1.90 ns | — |
| `AmountSplit3` | — | 39.0 ns | **10.7 ns** | — |
| `AmountFormat` | — | 91.5 ns | **8.68 ns** | — |
| `AmountParse` | — | 22.5 ns | **6.10 ns** | — |
| `AmountJSONRoundTrip` | — | 960 ns | **472 ns** | — |

#### currency/cgo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 15.0 ns | 0 B | 0 |
| `AlphaHit` | 15.8 ns | 0 B | 0 |
| `NumericMiss` | 14.6 ns | 0 B | 0 |
| `AlphaMiss` | 15.0 ns | 0 B | 0 |

#### currency/gomoney

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 566 ns | 0 B | 0 |
| `AlphaHit` | 11.3 ns | 0 B | 0 |
| `NumericMiss` | 977 ns | 0 B | 0 |
| `AlphaMiss` | 6.81 ns | 0 B | 0 |
| `NumericHitSprintf` | 592 ns | 13 B | 1 |
| `AmountNew` | 15.2 ns | 16 B | 1 |
| `AmountAdd` | 26.0 ns | 32 B | 2 |
| `AmountSub` | 26.6 ns | 32 B | 2 |
| `AmountCompare` | 1.67 ns | 0 B | 0 |
| `AmountSplit3` | 39.0 ns | 72 B | 4 |
| `AmountFormat` | 91.5 ns | 56 B | 5 |
| `AmountParse` | 22.5 ns | 16 B | 1 |
| `AmountJSONRoundTrip` | 960 ns | 1017 B | 25 |

#### currency/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 3.05 ns | 0 B | 0 |
| `AlphaHit` | 2.47 ns | 0 B | 0 |
| `NumericMiss` | 79.3 ns | 240 B | 4 |
| `AlphaMiss` | 40.0 ns | 112 B | 2 |
| `Scan` | 2.12 ns | 0 B | 0 |
| `Value` | 6.54 ns | 8 B | 1 |
| `MarshalText` | 9.53 ns | 8 B | 1 |
| `UnmarshalText` | 2.32 ns | 0 B | 0 |
| `JSONRoundTrip` | 231 ns | 248 B | 6 |
| `AmountNew` | 1.63 ns | 0 B | 0 |
| `AmountAdd` | 1.91 ns | 0 B | 0 |
| `AmountSub` | 1.91 ns | 0 B | 0 |
| `AmountCompare` | 1.90 ns | 0 B | 0 |
| `AmountSplit3` | 10.7 ns | 48 B | 1 |
| `AmountFormat` | 8.68 ns | 0 B | 0 |
| `AmountParse` | 6.10 ns | 0 B | 0 |
| `AmountJSONRoundTrip` | 472 ns | 376 B | 8 |

#### currency/xtext

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 1.84 ns | 0 B | 0 |
| `AlphaHit` | 20.6 ns | 0 B | 0 |
| `NumericMiss` | 1.63 ns | 0 B | 0 |
| `AlphaMiss` | 14.5 ns | 0 B | 0 |

</details>

<details><summary><b>database</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Migrate_applied` | 20.1 µs | 15.8 KiB | 242 |
| `MigrationStatus` | 20.3 µs | 16.4 KiB | 243 |
| `NewTable` | 114 ns | 272 B | 5 |
| `Table_Insert` | 419 ns | 1000 B | 25 |
| `Table_Get` | 290 ns | 656 B | 15 |
| `Table_UpdateVersioned` | 444 ns | 768 B | 20 |
| `Table_Delete` | 114 ns | 224 B | 6 |
| `Table_SelectByIndexAll` | 332 ns | 696 B | 17 |
| `Raw_Select` | 266 ns | 584 B | 12 |
| `Raw_Literals` | 133 ns | 224 B | 5 |
| `Statement_SQL_question` | 41.4 ns | 144 B | 1 |
| `Statement_SQL_dollar` | 111 ns | 156 B | 7 |
| `Statement_Names` | 1.63 ns | 0 B | 0 |
| `SQLite_Insert` | 16.3 µs | 904 B | 14 |
| `SQLite_PointRead` | 4.73 µs | 1.66 KiB | 50 |
| `SQLite_Select100` | 53.2 µs | 18.5 KiB | 815 |
| `SQLite_UpdateVersioned` | 15.6 µs | 935 B | 13 |
| `SQLite_InTx10Inserts` | 92.7 µs | 9.86 KiB | 171 |
| `Wrap_nil` | 1.70 ns | 0 B | 0 |
| `Wrap_fault` | 115 ns | 248 B | 5 |
| `Wrap_noRows` | 113 ns | 248 B | 5 |
| `Wrap_canceled` | 120 ns | 248 B | 5 |
| `Wrap_deadline` | 116 ns | 248 B | 5 |
| `Wrap_badConn` | 124 ns | 248 B | 5 |
| `Wrap_uniqueViolation` | 198 ns | 328 B | 7 |
| `Wrap_foreignKeyViolation` | 168 ns | 296 B | 6 |
| `Wrap_other` | 171 ns | 296 B | 6 |
| `IsUniqueViolation_match` | 40.9 ns | 8 B | 1 |
| `IsUniqueViolation_otherKey` | 38.8 ns | 8 B | 1 |
| `IsUniqueViolation_notUnique` | 6.38 ns | 0 B | 0 |
| `Exec_missingArgument` | 79.0 ns | 224 B | 4 |

</details>

<details><summary><b>encryption</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NewKeyring_oneKey` | 342 ns | 1.72 KiB | 9 |
| `NewKeyring_threeKeys` | 865 ns | 4.38 KiB | 15 |
| `NewIndex` | 59.6 ns | 88 B | 3 |
| `Seal_short` | 318 ns | 288 B | 6 |
| `Seal_1KiB` | 1.10 µs | 6.41 KiB | 6 |
| `Open_short` | 134 ns | 112 B | 4 |
| `Open_1KiB` | 1.07 µs | 3.16 KiB | 4 |
| `Open_afterRotation` | 133 ns | 112 B | 4 |
| `Open_wrongPurpose` | 214 ns | 360 B | 9 |
| `IndexOf` | 262 ns | 656 B | 11 |
| `IndexMatches` | 272 ns | 656 B | 11 |

</details>

<details><summary><b>fault</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_NoPairs` | 15.9 ns | 80 B | 1 |
| `New_FourPairs` | 120 ns | 432 B | 5 |
| `Wrap_StdError` | 38.6 ns | 112 B | 2 |
| `Is_Code` | 8.14 ns | 0 B | 0 |
| `Is_Kind` | 8.45 ns | 0 B | 0 |
| `Is_Miss` | 11.5 ns | 0 B | 0 |
| `Error_FourPairs` | 242 ns | 269 B | 9 |
| `Error_Chain` | 107 ns | 269 B | 6 |

</details>

<details><summary><b>fieldmask</b> (7 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Keep_Flat/v1` | 214 ns | 400 B | 6 |
| `Keep_Flat/pkgs` | 74.0 ns | 0 B | 0 |
| `Keep_Nested/v1` | 588 ns | 1.42 KiB | 17 |
| `Keep_Nested/pkgs` | 164 ns | 0 B | 0 |
| `Keep_Parallel` | 30.0 ns | 0 B | 0 |
| `Parse` | 582 ns | 1.33 KiB | 21 |
| `Check` | 83.4 ns | 0 B | 0 |

</details>

<details><summary><b>httpserver</b> (18 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `fiber` | `nethttp` | `pkgs` |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | **22.7 µs** | 28.4 µs | 23.8 µs |
| `Engine/GetJSON/Parallel` | **9.91 µs** | 11.0 µs | 10.1 µs |
| `Engine/PostJSON/Serial` | **27.6 µs** | 31.9 µs | 30.4 µs |
| `Engine/PostJSON/Parallel` | **10.9 µs** | 11.8 µs | 11.4 µs |
| `Engine/ErrorPath/Serial` | **22.7 µs** | 28.0 µs | 25.2 µs |
| `Engine/ErrorPath/Parallel` | **9.97 µs** | 11.0 µs | 10.3 µs |

#### httpserver/fiber

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 22.7 µs | 344 B | 9 |
| `Engine/GetJSON/Parallel` | 9.91 µs | 347 B | 9 |
| `Engine/PostJSON/Serial` | 27.6 µs | 2.70 KiB | 34 |
| `Engine/PostJSON/Parallel` | 10.9 µs | 2.71 KiB | 34 |
| `Engine/ErrorPath/Serial` | 22.7 µs | 297 B | 11 |
| `Engine/ErrorPath/Parallel` | 9.97 µs | 298 B | 11 |

#### httpserver/nethttp

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 28.4 µs | 2.76 KiB | 35 |
| `Engine/GetJSON/Parallel` | 11.0 µs | 2.77 KiB | 35 |
| `Engine/PostJSON/Serial` | 31.9 µs | 4.96 KiB | 64 |
| `Engine/PostJSON/Parallel` | 11.8 µs | 4.95 KiB | 64 |
| `Engine/ErrorPath/Serial` | 28.0 µs | 2.71 KiB | 36 |
| `Engine/ErrorPath/Parallel` | 11.0 µs | 2.72 KiB | 36 |

#### httpserver/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 23.8 µs | 769 B | 18 |
| `Engine/GetJSON/Parallel` | 10.1 µs | 774 B | 18 |
| `Engine/PostJSON/Serial` | 30.4 µs | 4.21 KiB | 56 |
| `Engine/PostJSON/Parallel` | 11.4 µs | 4.23 KiB | 56 |
| `Engine/ErrorPath/Serial` | 25.2 µs | 1.47 KiB | 26 |
| `Engine/ErrorPath/Parallel` | 10.3 µs | 1.48 KiB | 26 |

</details>

<details><summary><b>ids</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `ParseList_1` | 29.2 ns | 8 B | 1 |
| `ParseList_10` | 336 ns | 408 B | 4 |
| `ParseList_100` | 3.02 µs | 3.16 KiB | 4 |
| `ParseList_1000` | 29.3 µs | 44.1 KiB | 6 |
| `ParseList_repeats` | 2.44 µs | 3.16 KiB | 4 |
| `ParseList_overCap` | 15.6 µs | 248 B | 5 |
| `ParseList_badItem` | 3.17 µs | 3.41 KiB | 9 |
| `Baseline_SplitParseInt_100` | 3.67 µs | 4.91 KiB | 5 |

</details>

<details><summary><b>kvstore</b> (72 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `goredis` | `redis` | `rueidis` | `valkeygo` |
|---|---:|---:|---:|---:|
| `Get/redis` | 71.4 µs | **61.6 µs** | 62.1 µs | 61.9 µs |
| `Get/valkey` | **61.3 µs** | 62.0 µs | 68.3 µs | 61.9 µs |
| `Set/redis` | 62.2 µs | **61.7 µs** | 68.0 µs | 64.9 µs |
| `Set/valkey` | 61.8 µs | **60.6 µs** | 64.0 µs | 68.0 µs |
| `SetIfAbsent/redis` | **63.1 µs** | 66.1 µs | 73.0 µs | 70.3 µs |
| `SetIfAbsent/valkey` | 67.4 µs | 63.0 µs | 62.7 µs | **62.0 µs** |
| `Increment/redis` | 68.0 µs | 65.1 µs | 63.4 µs | **62.8 µs** |
| `Increment/valkey` | 64.6 µs | 66.0 µs | 63.9 µs | **62.8 µs** |
| `GetParallel/redis` | 20.0 µs | 15.2 µs | **14.1 µs** | 14.2 µs |
| `GetParallel/valkey` | 20.0 µs | 16.3 µs | 16.5 µs | **13.9 µs** |
| `SetParallel/redis` | 20.7 µs | 16.4 µs | 15.5 µs | **14.2 µs** |
| `SetParallel/valkey` | 20.1 µs | 16.5 µs | **14.3 µs** | 14.3 µs |
| `SetIfAbsentParallel/redis` | 20.6 µs | 15.7 µs | **14.8 µs** | 15.5 µs |
| `SetIfAbsentParallel/valkey` | 21.2 µs | 14.9 µs | **14.7 µs** | 17.2 µs |
| `IncrementParallel/redis` | 20.7 µs | **15.0 µs** | 15.9 µs | 22.5 µs |
| `IncrementParallel/valkey` | 20.8 µs | 16.2 µs | 15.9 µs | **15.6 µs** |

#### kvstore/goredis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 71.4 µs | 364 B | 9 |
| `Get/valkey` | 61.3 µs | 364 B | 9 |
| `Set/redis` | 62.2 µs | 384 B | 12 |
| `Set/valkey` | 61.8 µs | 384 B | 12 |
| `SetIfAbsent/redis` | 63.1 µs | 455 B | 13 |
| `SetIfAbsent/valkey` | 67.4 µs | 455 B | 13 |
| `Increment/redis` | 68.0 µs | 415 B | 13 |
| `Increment/valkey` | 64.6 µs | 415 B | 13 |
| `GetParallel/redis` | 20.0 µs | 375 B | 9 |
| `GetParallel/valkey` | 20.0 µs | 374 B | 9 |
| `SetParallel/redis` | 20.7 µs | 395 B | 12 |
| `SetParallel/valkey` | 20.1 µs | 394 B | 12 |
| `SetIfAbsentParallel/redis` | 20.6 µs | 467 B | 14 |
| `SetIfAbsentParallel/valkey` | 21.2 µs | 467 B | 14 |
| `IncrementParallel/redis` | 20.7 µs | 427 B | 14 |
| `IncrementParallel/valkey` | 20.8 µs | 427 B | 14 |

#### kvstore/memory

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get` | 51.4 ns | 64 B | 1 |
| `Set` | 57.5 ns | 64 B | 1 |
| `SetIfAbsent` | 108 ns | 95 B | 2 |
| `Increment` | 85.2 ns | 8 B | 1 |
| `GetParallel` | 156 ns | 64 B | 1 |
| `SetParallel` | 182 ns | 64 B | 1 |
| `SetIfAbsentParallel` | 288 ns | 94 B | 2 |
| `IncrementParallel` | 222 ns | 8 B | 1 |

#### kvstore/redis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 61.6 µs | 208 B | 1 |
| `Get/valkey` | 62.0 µs | 212 B | 1 |
| `Set/redis` | 61.7 µs | 228 B | 2 |
| `Set/valkey` | 60.6 µs | 212 B | 2 |
| `SetIfAbsent/redis` | 66.1 µs | 291 B | 4 |
| `SetIfAbsent/valkey` | 63.0 µs | 275 B | 4 |
| `Increment/redis` | 65.1 µs | 158 B | 1 |
| `Increment/valkey` | 66.0 µs | 156 B | 1 |
| `GetParallel/redis` | 15.2 µs | 99 B | 1 |
| `GetParallel/valkey` | 16.3 µs | 101 B | 1 |
| `SetParallel/redis` | 16.4 µs | 111 B | 2 |
| `SetParallel/valkey` | 16.5 µs | 112 B | 2 |
| `SetIfAbsentParallel/redis` | 15.7 µs | 163 B | 4 |
| `SetIfAbsentParallel/valkey` | 14.9 µs | 157 B | 4 |
| `IncrementParallel/redis` | 15.0 µs | 40 B | 1 |
| `IncrementParallel/valkey` | 16.2 µs | 57 B | 1 |

#### kvstore/rueidis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 62.1 µs | 146 B | 1 |
| `Get/valkey` | 68.3 µs | 218 B | 1 |
| `Set/redis` | 68.0 µs | 229 B | 2 |
| `Set/valkey` | 64.0 µs | 218 B | 2 |
| `SetIfAbsent/redis` | 73.0 µs | 295 B | 4 |
| `SetIfAbsent/valkey` | 62.7 µs | 274 B | 4 |
| `Increment/redis` | 63.4 µs | 229 B | 1 |
| `Increment/valkey` | 63.9 µs | 154 B | 1 |
| `GetParallel/redis` | 14.1 µs | 97 B | 1 |
| `GetParallel/valkey` | 16.5 µs | 96 B | 1 |
| `SetParallel/redis` | 15.5 µs | 105 B | 2 |
| `SetParallel/valkey` | 14.3 µs | 103 B | 2 |
| `SetIfAbsentParallel/redis` | 14.8 µs | 158 B | 4 |
| `SetIfAbsentParallel/valkey` | 14.7 µs | 159 B | 4 |
| `IncrementParallel/redis` | 15.9 µs | 44 B | 1 |
| `IncrementParallel/valkey` | 15.9 µs | 58 B | 1 |

#### kvstore/valkeygo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 61.9 µs | 211 B | 1 |
| `Get/valkey` | 61.9 µs | 218 B | 1 |
| `Set/redis` | 64.9 µs | 239 B | 2 |
| `Set/valkey` | 68.0 µs | 232 B | 2 |
| `SetIfAbsent/redis` | 70.3 µs | 331 B | 4 |
| `SetIfAbsent/valkey` | 62.0 µs | 272 B | 4 |
| `Increment/redis` | 62.8 µs | 153 B | 1 |
| `Increment/valkey` | 62.8 µs | 152 B | 1 |
| `GetParallel/redis` | 14.2 µs | 82 B | 1 |
| `GetParallel/valkey` | 13.9 µs | 96 B | 1 |
| `SetParallel/redis` | 14.2 µs | 103 B | 2 |
| `SetParallel/valkey` | 14.3 µs | 103 B | 2 |
| `SetIfAbsentParallel/redis` | 15.5 µs | 158 B | 4 |
| `SetIfAbsentParallel/valkey` | 17.2 µs | 168 B | 4 |
| `IncrementParallel/redis` | 22.5 µs | 45 B | 1 |
| `IncrementParallel/valkey` | 15.6 µs | 41 B | 1 |

</details>

<details><summary><b>libsql</b> (5 benchmarks)</summary>

The libSQL driver, `libsql-client-go`, against an `sqld` in Docker, measured on its own run (12th Gen Intel(R) Core(TM) i7-12700H, linux/amd64, go1.26.11, 2026-12-04); `just bench-readme` replaces this note with its own measurements. `Insert` and `Tx` are `sqld`'s commit time. The comparison with `go-libsql` is in the [design](docs/superpowers/specs/2026-12-03-libsql-design.md#driver).

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/PointRead` | 2.37 ms | 44.3 KiB | 447 |
| `Driver/PointReadParallel` | 1.21 ms | 92.0 KiB | 525 |
| `Driver/Insert` | 21.7 ms | 45.0 KiB | 430 |
| `Driver/Tx` | 26.0 ms | 138 KiB | 1407 |
| `Driver/Migrate` | 77.3 ms | 80.2 KiB | 737 |

</details>

<details><summary><b>logger</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_JSON` | 51.9 ns | 176 B | 4 |
| `New_Pretty` | 38.0 ns | 104 B | 3 |
| `Info_JSON` | 533 ns | 32 B | 2 |
| `Info_Pretty` | 408 ns | 288 B | 3 |
| `Info_Pretty_With` | 314 ns | 272 B | 2 |
| `Debug_Disabled` | 23.4 ns | 32 B | 2 |
| `Error_JSON_Fault` | 603 ns | 240 B | 1 |
| `Error_Pretty_Fault` | 716 ns | 500 B | 3 |

</details>

<details><summary><b>messaging</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Memory/Publish` | 941 ns | 744 B | 7 |
| `Memory/RoundTrip` | 1.33 µs | 688 B | 8 |
| `Memory/PublishParallel` | 787 ns | 872 B | 5 |
| `RabbitMQ/Publish` | 797 µs | 4.71 KiB | 115 |
| `RabbitMQ/RoundTrip` | 766 µs | 4.71 KiB | 116 |
| `RabbitMQ/PublishParallel` | 73.3 µs | 4.11 KiB | 97 |

</details>

<details><summary><b>notify</b> (13 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `SendEmail/none/small` | 194 µs | 26.0 KiB | 122 |
| `SendEmail/none/64KiB` | 885 µs | 436 KiB | 200 |
| `SendEmail/starttls/small` | 548 µs | 157 KiB | 984 |
| `SendEmail/starttls/64KiB` | 1.21 ms | 585 KiB | 1088 |
| `EmailValidate/small` | 96.2 ns | 0 B | 0 |
| `EmailValidate/limits` | 1.44 ms | 0 B | 0 |
| `TemplateValidate/small` | 61.7 ns | 0 B | 0 |
| `TemplateValidate/limits` | 285 µs | 3.41 KiB | 3 |
| `RecorderSendEmail` | 195 ns | 704 B | 3 |
| `RecorderSendEmail_parallel` | 321 ns | 704 B | 3 |
| `SendTemplate/1param` | 56.6 µs | 12.8 KiB | 122 |
| `SendTemplate/10params` | 57.9 µs | 13.6 KiB | 123 |
| `SendTemplate/parallel` | 22.4 µs | 13.0 KiB | 121 |

</details>

<details><summary><b>objectstore</b> (46 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `awssdk` | `miniogo` |
|---|---:|---:|
| `S3/PutUnknown/1KiB` | **1.05 ms** | 1.21 ms |
| `S3/PutKnown/1KiB` | 1.06 ms | **975 µs** |
| `S3/Get/1KiB` | **208 µs** | 370 µs |
| `S3/PutUnknown/1MiB` | 5.83 ms | **5.38 ms** |
| `S3/PutKnown/1MiB` | 5.16 ms | **4.58 ms** |
| `S3/Get/1MiB` | **911 µs** | 1.95 ms |
| `S3/PutUnknown/32MiB` | 67.4 ms | **62.1 ms** |
| `S3/PutKnown/32MiB` | 95.7 ms | **60.2 ms** |
| `S3/Get/32MiB` | **10.7 ms** | 11.1 ms |
| `S3/Stat` | 178 µs | **166 µs** |
| `S3/List100` | **4.13 ms** | 5.10 ms |

#### objectstore/awssdk

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.05 ms | 43.2 KiB | 536 |
| `S3/PutKnown/1KiB` | 1.06 ms | 39.3 KiB | 508 |
| `S3/Get/1KiB` | 208 µs | 32.2 KiB | 486 |
| `S3/PutUnknown/1MiB` | 5.83 ms | 2.23 MiB | 571 |
| `S3/PutKnown/1MiB` | 5.16 ms | 72.4 KiB | 509 |
| `S3/Get/1MiB` | 911 µs | 32.3 KiB | 486 |
| `S3/PutUnknown/32MiB` | 67.4 ms | 59.0 MiB | 3331 |
| `S3/PutKnown/32MiB` | 95.7 ms | 76.3 KiB | 520 |
| `S3/Get/32MiB` | 10.7 ms | 32.1 KiB | 485 |
| `S3/Stat` | 178 µs | 34.8 KiB | 467 |
| `S3/List100` | 4.13 ms | 251 KiB | 6041 |

#### objectstore/miniogo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.21 ms | 98.2 KiB | 323 |
| `S3/PutKnown/1KiB` | 975 µs | 94.3 KiB | 316 |
| `S3/Get/1KiB` | 370 µs | 31.5 KiB | 406 |
| `S3/PutUnknown/1MiB` | 5.38 ms | 4.45 MiB | 1075 |
| `S3/PutKnown/1MiB` | 4.58 ms | 415 KiB | 1043 |
| `S3/Get/1MiB` | 1.95 ms | 32.5 KiB | 407 |
| `S3/PutUnknown/32MiB` | 62.1 ms | 52.0 MiB | 26294 |
| `S3/PutKnown/32MiB` | 60.2 ms | 20.0 MiB | 26251 |
| `S3/Get/32MiB` | 11.1 ms | 30.4 KiB | 404 |
| `S3/Stat` | 166 µs | 13.6 KiB | 185 |
| `S3/List100` | 5.10 ms | 491 KiB | 8602 |

#### objectstore/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `MemoryPut/1KiB` | 569 ns | 2.34 KiB | 9 |
| `MemoryPut/1MiB` | 114 µs | 2.12 MiB | 29 |
| `MemoryPut/32MiB` | 2.24 ms | 73.7 MiB | 38 |
| `MemoryGet/1KiB` | 79.7 ns | 96 B | 2 |
| `MemoryGet/1MiB` | 14.4 µs | 96 B | 2 |
| `MemoryGet/32MiB` | 504 µs | 100 B | 2 |
| `MemoryStat` | 27.7 ns | 0 B | 0 |
| `MemoryList100` | 3.35 µs | 96 B | 3 |
| `LocalPut/1KiB` | 8.00 ms | 33.1 KiB | 30 |
| `LocalPut/1MiB` | 9.54 ms | 33.1 KiB | 30 |
| `LocalPut/32MiB` | 42.4 ms | 33.1 KiB | 30 |
| `LocalGet/1KiB` | 18.8 µs | 1.21 KiB | 18 |
| `LocalGet/1MiB` | 88.2 µs | 1.21 KiB | 18 |
| `LocalGet/32MiB` | 2.93 ms | 1.25 KiB | 18 |
| `LocalStat` | 19.3 µs | 1.16 KiB | 17 |
| `LocalList100` | 123 µs | 18.6 KiB | 529 |

#### objectstore/s3driver

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3Driver/Put/1KiB` | 1.31 ms | 130 KiB | 321 |
| `S3Driver/Put/1MiB` | 5.03 ms | 4.42 MiB | 1069 |
| `S3Driver/Put/32MiB` | 123 ms | 36.0 MiB | 26290 |
| `S3Driver/Get/1KiB` | 186 µs | 14.1 KiB | 195 |
| `S3Driver/Get/1MiB` | 849 µs | 16.4 KiB | 324 |
| `S3Driver/Get/32MiB` | 14.0 ms | 78.9 KiB | 4329 |
| `S3Driver/Stat` | 196 µs | 13.6 KiB | 187 |
| `S3Driver/List100` | 5.10 ms | 486 KiB | 8600 |

</details>

<details><summary><b>password</b> (10 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Hash` | 15.6 ms | 19.0 MiB | 33 |
| `Hash_rfc9106LowMemory` | 26.1 ms | 64.0 MiB | 84 |
| `Verify` | 15.4 ms | 19.0 MiB | 31 |
| `Verify_wrongPassword` | 15.3 ms | 19.0 MiB | 32 |
| `Verify_invalidHash` | 162 ns | 280 B | 6 |
| `NeedsRehash_current` | 184 ns | 312 B | 7 |
| `NeedsRehash_weaker` | 180 ns | 312 B | 7 |
| `Hash_parallelCap1` | 15.4 ms | 19.0 MiB | 33 |
| `Hash_parallelCap4` | 4.76 ms | 19.0 MiB | 33 |
| `Hash_parallelCap16` | 3.53 ms | 19.0 MiB | 33 |

</details>

<details><summary><b>permissions</b> (44 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Parse/15B` | 23.9 ns | 0 B | 0 |
| `Parse/25B` | 36.6 ns | 0 B | 0 |
| `Parse/127B` | 106 ns | 0 B | 0 |
| `Parse/refused` | 50.6 ns | 128 B | 3 |
| `ParseSet/10_grants` | 1.35 µs | 3.34 KiB | 37 |
| `ParseSet/10_grants_encoding_json_floor` | 1.85 µs | 2.20 KiB | 60 |
| `ParseSet/100_grants` | 13.0 µs | 30.6 KiB | 292 |
| `ParseSet/100_grants_encoding_json_floor` | 16.3 µs | 19.6 KiB | 513 |
| `ParseSet/100_grants_10_denials` | 16.7 µs | 34.4 KiB | 381 |
| `ParseSet/1024_repeats` | 1.15 ms | 244 KiB | 6159 |
| `MarshalJSON` | 6.35 µs | 15.7 KiB | 12 |
| `Allows/unscoped_hit` | 6.82 ns | 0 B | 0 |
| `Allows/unscoped_miss` | 5.71 ns | 0 B | 0 |
| `Allows/all_hit` | 6.68 ns | 0 B | 0 |
| `Allows/limited_hit_through_all` | 6.87 ns | 0 B | 0 |
| `Allows/limited_hit_through_list` | 17.0 ns | 0 B | 0 |
| `Allows/limited_miss` | 15.9 ns | 0 B | 0 |
| `Allows/limited_miss_no_grant` | 9.38 ns | 0 B | 0 |
| `Allows/own_hit` | 14.5 ns | 0 B | 0 |
| `Allows/own_miss` | 13.2 ns | 0 B | 0 |
| `Allows/denied_resource` | 14.4 ns | 0 B | 0 |
| `Allows/denied_whole` | 6.26 ns | 0 B | 0 |
| `Can/hit` | 24.2 ns | 0 B | 0 |
| `Can/miss` | 25.7 ns | 0 B | 0 |
| `Can/limited` | 31.8 ns | 0 B | 0 |
| `Can/refused` | 4.94 ns | 0 B | 0 |
| `NewRequirement` | 65.5 ns | 48 B | 1 |
| `ParseCatalog` | 23.8 µs | 39.4 KiB | 1016 |
| `Coverage/none` | 64.7 ns | 0 B | 0 |
| `Coverage/some_of_10` | 98.5 ns | 160 B | 1 |
| `Coverage/all` | 66.2 ns | 0 B | 0 |
| `Coverage/own` | 68.9 ns | 0 B | 0 |
| `Coverage/all_except_10` | 106 ns | 160 B | 1 |
| `Admit/100_admitted` | 10.2 µs | 10.1 KiB | 5 |
| `Admit/10_refused` | 9.78 µs | 11.0 KiB | 9 |
| `NewSet/1024_distinct` | 23.8 µs | 107 KiB | 12 |
| `NewSet/1024_same` | 12.1 µs | 400 B | 2 |
| `NewSet/1024_merging` | 976 µs | 37.0 KiB | 14 |
| `Denies/hit` | 14.7 ns | 0 B | 0 |
| `Denies/miss` | 11.2 ns | 0 B | 0 |
| `Denies/no_denials` | 2.43 ns | 0 B | 0 |
| `Denied/none` | 41.0 ns | 0 B | 0 |
| `Denied/ten_ids` | 71.0 ns | 160 B | 1 |
| `Denied/all` | 45.1 ns | 0 B | 0 |

</details>

<details><summary><b>postgres</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 142 µs | 960 B | 18 |
| `PointRead` | 80.4 µs | 1.92 KiB | 45 |
| `Select100` | 133 µs | 18.8 KiB | 810 |
| `UpdateVersioned` | 148 µs | 991 B | 17 |
| `InTx10Inserts` | 1.11 ms | 10.6 KiB | 209 |

</details>

<details><summary><b>snowflake</b> (12 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `bwmarrin` | `pkgs` |
|---|---:|---:|
| `Next` | **18.2 ns** | 21.7 ns |
| `NextContended` | **78.5 ns** | 83.9 ns |
| `NextSaturated` | **244 ns** | 245 ns |
| `NextParallelSaturated` | **244 ns** | 251 ns |
| `Parse` | **19.2 ns** | 25.8 ns |
| `Format` | **16.9 ns** | 17.7 ns |

#### snowflake/bwmarrin

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 18.2 ns | 0 B | 0 |
| `NextContended` | 78.5 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 19.2 ns | 0 B | 0 |
| `Format` | 16.9 ns | 24 B | 1 |

#### snowflake/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 21.7 ns | 0 B | 0 |
| `NextContended` | 83.9 ns | 0 B | 0 |
| `NextSaturated` | 245 ns | 0 B | 0 |
| `NextParallelSaturated` | 251 ns | 0 B | 0 |
| `Parse` | 25.8 ns | 0 B | 0 |
| `Format` | 17.7 ns | 24 B | 1 |

</details>

<details><summary><b>sqlite</b> (15 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `mattn` | `modernc` | `ncruces` |
|---|---:|---:|---:|
| `Driver/Insert` | **7.38 µs** | 8.71 µs | 8.26 µs |
| `Driver/PointRead` | **2.32 µs** | 3.19 µs | 2.86 µs |
| `Driver/PointReadParallel` | **1.86 µs** | 2.54 µs | 2.75 µs |
| `Driver/Tx` | **18.8 µs** | 23.1 µs | 21.5 µs |
| `Driver/Open` | **233 µs** | 251 µs | 266 µs |

#### sqlite/mattn

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 7.38 µs | 399 B | 10 |
| `Driver/PointRead` | 2.32 µs | 831 B | 27 |
| `Driver/PointReadParallel` | 1.86 µs | 875 B | 29 |
| `Driver/Tx` | 18.8 µs | 2.19 KiB | 70 |
| `Driver/Open` | 233 µs | 4.02 KiB | 92 |

#### sqlite/modernc

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.71 µs | 255 B | 9 |
| `Driver/PointRead` | 3.19 µs | 647 B | 23 |
| `Driver/PointReadParallel` | 2.54 µs | 699 B | 24 |
| `Driver/Tx` | 23.1 µs | 1.69 KiB | 57 |
| `Driver/Open` | 251 µs | 8.53 KiB | 158 |

#### sqlite/ncruces

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.26 µs | 463 B | 8 |
| `Driver/PointRead` | 2.86 µs | 727 B | 23 |
| `Driver/PointReadParallel` | 2.75 µs | 870 B | 26 |
| `Driver/Tx` | 21.5 µs | 2.04 KiB | 52 |
| `Driver/Open` | 266 µs | 31.9 KiB | 604 |

</details>

<details><summary><b>telemetry</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Span_off` | 159 ns | 344 B | 6 |
| `Span_sampledOut` | 309 ns | 568 B | 8 |
| `Span_sampledIn` | 713 ns | 2.51 KiB | 16 |
| `Span_sampledInParallel` | 340 ns | 1.83 KiB | 11 |
| `SpanErr_sampledIn` | 1.08 µs | 3.31 KiB | 31 |
| `CounterAdd_off` | 9.57 ns | 16 B | 1 |
| `CounterAdd_on` | 69.8 ns | 16 B | 1 |
| `Propagator_extract` | 86.4 ns | 128 B | 2 |
| `Propagator_inject` | 57.1 ns | 64 B | 1 |

</details>

<details><summary><b>turso</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 17.9 µs | 2.06 KiB | 68 |
| `PointRead` | 19.6 µs | 3.99 KiB | 169 |
| `Select100` | 307 µs | 124 KiB | 5887 |
| `UpdateVersioned` | 21.6 µs | 2.12 KiB | 67 |
| `InTx10Inserts` | 136 µs | 22.1 KiB | 740 |

</details>
<!-- bench:end -->

## Install

```sh
go get go.g3deon.com/pkgs/fault@v0.1.0
go get go.g3deon.com/pkgs/httpserver@v0.1.0
```

Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); every module is at `v0.1.0` today except `messaging/rabbitmq`, at `v0.1.1` (its delay queues are named by step).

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
| `just integration` | Integration tests (PostgreSQL's only with `POSTGRES_TEST_URL`, libSQL's only with `LIBSQL_TEST_URL`, S3's only with `OBJECTSTORE_S3_TEST_URL`) |
| `just integration-libsql` | The libSQL integration tests against a throwaway `sqld` in Docker |
| `just integration-s3` | The S3 integration tests against a throwaway MinIO in Docker |
| `just bench <package>` | One package's benchmarks, with its gates |
| `just bench-readme` | Every benchmark, into the tables above |

The recipes need [just](https://just.systems) 1.40 or newer and run in bash on Windows, macOS and Linux, from PowerShell too. On Windows that is
[Git for Windows](https://gitforwindows.org) in its default folder (`C:/Program Files/Git`), not WSL's `bash`; Git installed elsewhere needs
`just --shell 'D:/Tools/Git/bin/bash.exe' --shell-arg -euc <recipe>`. The longer recipes are scripts in [scripts/](scripts). `-race` needs
cgo, so a C compiler (on Windows, for instance MinGW-w64's gcc) must be on the `PATH`.

The banner's photograph is by David Hablützel, from Pexels.
