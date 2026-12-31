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
| `approvals` | Verification of person-signed approvals (WebAuthn passkey assertions over a canonical statement) and of the signed, versioned manifest of trusted keys; standard library only |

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
Measured on Apple M5, darwin/arm64, go1.27.4, 2026-12-05, median of 5 runs.

<details><summary><b>approvals</b> (3 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Verify` | 41.0 µs | 16.2 KiB | 149 |
| `Canonicalize4KiB` | 30.6 µs | 80.2 KiB | 721 |
| `Next` | 193 µs | 316 KiB | 1952 |

</details>

<details><summary><b>autoenv</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_Environment` | 5.18 µs | 11.4 KiB | 49 |
| `Load_Map` | 4.13 µs | 5.23 KiB | 44 |
| `Load_Defaults` | 3.78 µs | 5.07 KiB | 37 |
| `Load_Layers` | 6.83 µs | 8.35 KiB | 112 |
| `ReadFile` | 10.3 µs | 2.11 KiB | 11 |
| `Load_DotEnv` | 15.0 µs | 7.34 KiB | 56 |

</details>

<details><summary><b>config</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_ConfigDir` | 22.1 µs | 19.6 KiB | 271 |
| `Load_ProcessEnv` | 23.2 µs | 23.0 KiB | 276 |
| `Load_Search` | 38.5 µs | 22.8 KiB | 294 |
| `Load_Sealed` | 24.6 µs | 22.7 KiB | 308 |
| `LoadPart` | 20.4 µs | 18.4 KiB | 212 |

</details>

<details><summary><b>currency</b> (38 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `cgo` | `gomoney` | `pkgs` | `xtext` |
|---|---:|---:|---:|---:|
| `NumericHit` | 15.3 ns | 546 ns | 2.94 ns | **1.81 ns** |
| `AlphaHit` | 15.5 ns | 11.2 ns | **2.46 ns** | 20.4 ns |
| `NumericMiss` | 14.3 ns | 910 ns | 61.6 ns | **1.63 ns** |
| `AlphaMiss` | 15.4 ns | **6.74 ns** | 31.7 ns | 14.5 ns |
| `AmountNew` | — | 10.9 ns | **1.63 ns** | — |
| `AmountAdd` | — | 17.7 ns | **1.87 ns** | — |
| `AmountSub` | — | 17.7 ns | **2.05 ns** | — |
| `AmountCompare` | — | **1.65 ns** | 1.86 ns | — |
| `AmountSplit3` | — | 25.8 ns | **8.58 ns** | — |
| `AmountFormat` | — | 85.5 ns | **8.77 ns** | — |
| `AmountParse` | — | 18.9 ns | **5.96 ns** | — |
| `AmountJSONRoundTrip` | — | 734 ns | **302 ns** | — |

#### currency/cgo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 15.3 ns | 0 B | 0 |
| `AlphaHit` | 15.5 ns | 0 B | 0 |
| `NumericMiss` | 14.3 ns | 0 B | 0 |
| `AlphaMiss` | 15.4 ns | 0 B | 0 |

#### currency/gomoney

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 546 ns | 0 B | 0 |
| `AlphaHit` | 11.2 ns | 0 B | 0 |
| `NumericMiss` | 910 ns | 0 B | 0 |
| `AlphaMiss` | 6.74 ns | 0 B | 0 |
| `NumericHitSprintf` | 578 ns | 13 B | 1 |
| `AmountNew` | 10.9 ns | 16 B | 1 |
| `AmountAdd` | 17.7 ns | 32 B | 2 |
| `AmountSub` | 17.7 ns | 32 B | 2 |
| `AmountCompare` | 1.65 ns | 0 B | 0 |
| `AmountSplit3` | 25.8 ns | 72 B | 4 |
| `AmountFormat` | 85.5 ns | 56 B | 5 |
| `AmountParse` | 18.9 ns | 16 B | 1 |
| `AmountJSONRoundTrip` | 734 ns | 617 B | 16 |

#### currency/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 2.94 ns | 0 B | 0 |
| `AlphaHit` | 2.46 ns | 0 B | 0 |
| `NumericMiss` | 61.6 ns | 240 B | 4 |
| `AlphaMiss` | 31.7 ns | 112 B | 2 |
| `Scan` | 1.99 ns | 0 B | 0 |
| `Value` | 5.78 ns | 8 B | 1 |
| `MarshalText` | 9.15 ns | 8 B | 1 |
| `UnmarshalText` | 2.31 ns | 0 B | 0 |
| `JSONRoundTrip` | 193 ns | 26 B | 2 |
| `AmountNew` | 1.63 ns | 0 B | 0 |
| `AmountAdd` | 1.87 ns | 0 B | 0 |
| `AmountSub` | 2.05 ns | 0 B | 0 |
| `AmountCompare` | 1.86 ns | 0 B | 0 |
| `AmountSplit3` | 8.58 ns | 48 B | 1 |
| `AmountFormat` | 8.77 ns | 0 B | 0 |
| `AmountParse` | 5.96 ns | 0 B | 0 |
| `AmountJSONRoundTrip` | 302 ns | 160 B | 4 |

#### currency/xtext

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 1.81 ns | 0 B | 0 |
| `AlphaHit` | 20.4 ns | 0 B | 0 |
| `NumericMiss` | 1.63 ns | 0 B | 0 |
| `AlphaMiss` | 14.5 ns | 0 B | 0 |

</details>

<details><summary><b>database</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Migrate_applied` | 20.3 µs | 15.8 KiB | 242 |
| `MigrationStatus` | 20.4 µs | 16.4 KiB | 243 |
| `NewTable` | 106 ns | 272 B | 5 |
| `Table_Insert` | 379 ns | 1000 B | 25 |
| `Table_Get` | 266 ns | 656 B | 15 |
| `Table_UpdateVersioned` | 415 ns | 768 B | 20 |
| `Table_Delete` | 96.3 ns | 224 B | 6 |
| `Table_SelectByIndexAll` | 312 ns | 696 B | 17 |
| `Raw_Select` | 242 ns | 584 B | 12 |
| `Raw_Literals` | 114 ns | 224 B | 5 |
| `Statement_SQL_question` | 40.9 ns | 144 B | 1 |
| `Statement_SQL_dollar` | 111 ns | 156 B | 7 |
| `Statement_Names` | 1.62 ns | 0 B | 0 |
| `SQLite_Insert` | 15.3 µs | 904 B | 14 |
| `SQLite_PointRead` | 4.80 µs | 1.67 KiB | 50 |
| `SQLite_Select100` | 53.2 µs | 18.6 KiB | 815 |
| `SQLite_UpdateVersioned` | 15.4 µs | 935 B | 13 |
| `SQLite_InTx10Inserts` | 91.4 µs | 9.87 KiB | 171 |
| `Wrap_nil` | 1.72 ns | 0 B | 0 |
| `Wrap_fault` | 98.5 ns | 248 B | 5 |
| `Wrap_noRows` | 95.9 ns | 248 B | 5 |
| `Wrap_canceled` | 103 ns | 248 B | 5 |
| `Wrap_deadline` | 97.7 ns | 248 B | 5 |
| `Wrap_badConn` | 106 ns | 248 B | 5 |
| `Wrap_uniqueViolation` | 166 ns | 328 B | 7 |
| `Wrap_foreignKeyViolation` | 148 ns | 296 B | 6 |
| `Wrap_other` | 143 ns | 296 B | 6 |
| `IsUniqueViolation_match` | 37.7 ns | 8 B | 1 |
| `IsUniqueViolation_otherKey` | 37.3 ns | 8 B | 1 |
| `IsUniqueViolation_notUnique` | 6.41 ns | 0 B | 0 |
| `Exec_missingArgument` | 66.0 ns | 224 B | 4 |

</details>

<details><summary><b>encryption</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NewKeyring_oneKey` | 326 ns | 1.72 KiB | 9 |
| `NewKeyring_threeKeys` | 837 ns | 4.38 KiB | 15 |
| `NewIndex` | 51.0 ns | 88 B | 3 |
| `Seal_short` | 297 ns | 288 B | 6 |
| `Seal_1KiB` | 1.06 µs | 6.41 KiB | 6 |
| `Open_short` | 124 ns | 112 B | 4 |
| `Open_1KiB` | 995 ns | 3.16 KiB | 4 |
| `Open_afterRotation` | 124 ns | 112 B | 4 |
| `Open_wrongPurpose` | 199 ns | 360 B | 9 |
| `IndexOf` | 256 ns | 656 B | 11 |
| `IndexMatches` | 266 ns | 656 B | 11 |

</details>

<details><summary><b>fault</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_NoPairs` | 13.0 ns | 80 B | 1 |
| `New_FourPairs` | 106 ns | 432 B | 5 |
| `Wrap_StdError` | 31.6 ns | 112 B | 2 |
| `Is_Code` | 8.57 ns | 0 B | 0 |
| `Is_Kind` | 8.47 ns | 0 B | 0 |
| `Is_Miss` | 11.9 ns | 0 B | 0 |
| `Error_FourPairs` | 223 ns | 269 B | 9 |
| `Error_Chain` | 94.3 ns | 269 B | 6 |

</details>

<details><summary><b>fieldmask</b> (7 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Keep_Flat/v1` | 195 ns | 400 B | 6 |
| `Keep_Flat/pkgs` | 75.2 ns | 0 B | 0 |
| `Keep_Nested/v1` | 533 ns | 1.42 KiB | 17 |
| `Keep_Nested/pkgs` | 175 ns | 0 B | 0 |
| `Keep_Parallel` | 27.7 ns | 0 B | 0 |
| `Parse` | 503 ns | 1.33 KiB | 21 |
| `Check` | 84.2 ns | 0 B | 0 |

</details>

<details><summary><b>httpserver</b> (18 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `fiber` | `nethttp` | `pkgs` |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | **22.5 µs** | 27.9 µs | 23.7 µs |
| `Engine/GetJSON/Parallel` | **10.3 µs** | 11.2 µs | 10.4 µs |
| `Engine/PostJSON/Serial` | **26.3 µs** | 32.0 µs | 30.4 µs |
| `Engine/PostJSON/Parallel` | **10.6 µs** | 12.1 µs | 12.3 µs |
| `Engine/ErrorPath/Serial` | **21.9 µs** | 28.0 µs | 24.9 µs |
| `Engine/ErrorPath/Parallel` | **10.3 µs** | 11.1 µs | 11.6 µs |

#### httpserver/fiber

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 22.5 µs | 529 B | 12 |
| `Engine/GetJSON/Parallel` | 10.3 µs | 532 B | 12 |
| `Engine/PostJSON/Serial` | 26.3 µs | 3.13 KiB | 28 |
| `Engine/PostJSON/Parallel` | 10.6 µs | 3.15 KiB | 28 |
| `Engine/ErrorPath/Serial` | 21.9 µs | 321 B | 12 |
| `Engine/ErrorPath/Parallel` | 10.3 µs | 323 B | 12 |

#### httpserver/nethttp

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 27.9 µs | 2.94 KiB | 38 |
| `Engine/GetJSON/Parallel` | 11.2 µs | 2.95 KiB | 38 |
| `Engine/PostJSON/Serial` | 32.0 µs | 5.38 KiB | 57 |
| `Engine/PostJSON/Parallel` | 12.1 µs | 5.41 KiB | 57 |
| `Engine/ErrorPath/Serial` | 28.0 µs | 2.73 KiB | 37 |
| `Engine/ErrorPath/Parallel` | 11.1 µs | 2.74 KiB | 37 |

#### httpserver/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 23.7 µs | 961 B | 21 |
| `Engine/GetJSON/Parallel` | 10.4 µs | 968 B | 21 |
| `Engine/PostJSON/Serial` | 30.4 µs | 5.04 KiB | 49 |
| `Engine/PostJSON/Parallel` | 12.3 µs | 5.13 KiB | 49 |
| `Engine/ErrorPath/Serial` | 24.9 µs | 1.50 KiB | 27 |
| `Engine/ErrorPath/Parallel` | 11.6 µs | 1.51 KiB | 27 |

</details>

<details><summary><b>ids</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `ParseList_1` | 31.8 ns | 8 B | 1 |
| `ParseList_10` | 353 ns | 408 B | 4 |
| `ParseList_100` | 3.24 µs | 3.16 KiB | 4 |
| `ParseList_1000` | 30.2 µs | 44.1 KiB | 6 |
| `ParseList_repeats` | 2.54 µs | 3.16 KiB | 4 |
| `ParseList_overCap` | 15.7 µs | 248 B | 5 |
| `ParseList_badItem` | 3.14 µs | 3.41 KiB | 9 |
| `Baseline_SplitParseInt_100` | 3.60 µs | 4.91 KiB | 5 |

</details>

<details><summary><b>kvstore</b> (72 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `goredis` | `redis` | `rueidis` | `valkeygo` |
|---|---:|---:|---:|---:|
| `Get/redis` | 75.1 µs | 95.5 µs | 61.2 µs | **61.2 µs** |
| `Get/valkey` | 70.8 µs | 99.2 µs | **60.8 µs** | 68.5 µs |
| `Set/redis` | 75.7 µs | 102 µs | **61.3 µs** | 64.6 µs |
| `Set/valkey` | 80.1 µs | 98.5 µs | 62.0 µs | **61.6 µs** |
| `SetIfAbsent/redis` | 78.4 µs | 111 µs | **63.8 µs** | 66.2 µs |
| `SetIfAbsent/valkey` | 98.7 µs | 99.4 µs | **61.6 µs** | 61.9 µs |
| `Increment/redis` | 113 µs | 99.2 µs | **62.6 µs** | 64.7 µs |
| `Increment/valkey` | 105 µs | 98.4 µs | **62.9 µs** | 65.1 µs |
| `GetParallel/redis` | 36.4 µs | 28.9 µs | 14.6 µs | **14.5 µs** |
| `GetParallel/valkey` | 37.7 µs | **14.0 µs** | 14.4 µs | 14.6 µs |
| `SetParallel/redis` | 38.2 µs | **14.0 µs** | 14.8 µs | 14.6 µs |
| `SetParallel/valkey` | 38.7 µs | 15.3 µs | 14.7 µs | **14.7 µs** |
| `SetIfAbsentParallel/redis` | 40.7 µs | 15.2 µs | 15.2 µs | **15.0 µs** |
| `SetIfAbsentParallel/valkey` | 39.6 µs | 15.1 µs | 15.2 µs | **14.9 µs** |
| `IncrementParallel/redis` | 44.2 µs | 15.5 µs | 15.6 µs | **15.5 µs** |
| `IncrementParallel/valkey` | 40.3 µs | 15.8 µs | 15.8 µs | **15.8 µs** |

#### kvstore/goredis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 75.1 µs | 364 B | 9 |
| `Get/valkey` | 70.8 µs | 364 B | 9 |
| `Set/redis` | 75.7 µs | 384 B | 12 |
| `Set/valkey` | 80.1 µs | 384 B | 12 |
| `SetIfAbsent/redis` | 78.4 µs | 455 B | 13 |
| `SetIfAbsent/valkey` | 98.7 µs | 455 B | 13 |
| `Increment/redis` | 113 µs | 415 B | 13 |
| `Increment/valkey` | 105 µs | 415 B | 13 |
| `GetParallel/redis` | 36.4 µs | 382 B | 9 |
| `GetParallel/valkey` | 37.7 µs | 384 B | 9 |
| `SetParallel/redis` | 38.2 µs | 405 B | 12 |
| `SetParallel/valkey` | 38.7 µs | 404 B | 12 |
| `SetIfAbsentParallel/redis` | 40.7 µs | 477 B | 14 |
| `SetIfAbsentParallel/valkey` | 39.6 µs | 477 B | 14 |
| `IncrementParallel/redis` | 44.2 µs | 440 B | 14 |
| `IncrementParallel/valkey` | 40.3 µs | 437 B | 14 |

#### kvstore/memory

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get` | 66.3 ns | 64 B | 1 |
| `Set` | 82.3 ns | 64 B | 1 |
| `SetIfAbsent` | 134 ns | 95 B | 2 |
| `Increment` | 102 ns | 8 B | 1 |
| `GetParallel` | 256 ns | 64 B | 1 |
| `SetParallel` | 353 ns | 64 B | 1 |
| `SetIfAbsentParallel` | 582 ns | 92 B | 2 |
| `IncrementParallel` | 452 ns | 8 B | 1 |

#### kvstore/redis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 95.5 µs | 281 B | 1 |
| `Get/valkey` | 99.2 µs | 278 B | 1 |
| `Set/redis` | 102 µs | 351 B | 2 |
| `Set/valkey` | 98.5 µs | 286 B | 2 |
| `SetIfAbsent/redis` | 111 µs | 417 B | 4 |
| `SetIfAbsent/valkey` | 99.4 µs | 364 B | 4 |
| `Increment/redis` | 99.2 µs | 287 B | 1 |
| `Increment/valkey` | 98.4 µs | 286 B | 1 |
| `GetParallel/redis` | 28.9 µs | 116 B | 1 |
| `GetParallel/valkey` | 14.0 µs | 97 B | 1 |
| `SetParallel/redis` | 14.0 µs | 102 B | 2 |
| `SetParallel/valkey` | 15.3 µs | 105 B | 2 |
| `SetIfAbsentParallel/redis` | 15.2 µs | 159 B | 4 |
| `SetIfAbsentParallel/valkey` | 15.1 µs | 158 B | 4 |
| `IncrementParallel/redis` | 15.5 µs | 41 B | 1 |
| `IncrementParallel/valkey` | 15.8 µs | 42 B | 1 |

#### kvstore/rueidis

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 61.2 µs | 207 B | 1 |
| `Get/valkey` | 60.8 µs | 135 B | 1 |
| `Set/redis` | 61.3 µs | 285 B | 2 |
| `Set/valkey` | 62.0 µs | 228 B | 2 |
| `SetIfAbsent/redis` | 63.8 µs | 303 B | 4 |
| `SetIfAbsent/valkey` | 61.6 µs | 269 B | 4 |
| `Increment/redis` | 62.6 µs | 156 B | 1 |
| `Increment/valkey` | 62.9 µs | 152 B | 1 |
| `GetParallel/redis` | 14.6 µs | 81 B | 1 |
| `GetParallel/valkey` | 14.4 µs | 97 B | 1 |
| `SetParallel/redis` | 14.8 µs | 104 B | 2 |
| `SetParallel/valkey` | 14.7 µs | 104 B | 2 |
| `SetIfAbsentParallel/redis` | 15.2 µs | 159 B | 4 |
| `SetIfAbsentParallel/valkey` | 15.2 µs | 160 B | 4 |
| `IncrementParallel/redis` | 15.6 µs | 41 B | 1 |
| `IncrementParallel/valkey` | 15.8 µs | 42 B | 1 |

#### kvstore/valkeygo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 61.2 µs | 140 B | 1 |
| `Get/valkey` | 68.5 µs | 149 B | 1 |
| `Set/redis` | 64.6 µs | 220 B | 2 |
| `Set/valkey` | 61.6 µs | 214 B | 2 |
| `SetIfAbsent/redis` | 66.2 µs | 281 B | 4 |
| `SetIfAbsent/valkey` | 61.9 µs | 273 B | 4 |
| `Increment/redis` | 64.7 µs | 157 B | 1 |
| `Increment/valkey` | 65.1 µs | 158 B | 1 |
| `GetParallel/redis` | 14.5 µs | 97 B | 1 |
| `GetParallel/valkey` | 14.6 µs | 97 B | 1 |
| `SetParallel/redis` | 14.6 µs | 104 B | 2 |
| `SetParallel/valkey` | 14.7 µs | 103 B | 2 |
| `SetIfAbsentParallel/redis` | 15.0 µs | 175 B | 4 |
| `SetIfAbsentParallel/valkey` | 14.9 µs | 159 B | 4 |
| `IncrementParallel/redis` | 15.5 µs | 41 B | 1 |
| `IncrementParallel/valkey` | 15.8 µs | 60 B | 1 |

</details>

<details><summary><b>libsql</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/PointRead` | 316 µs | 40.0 KiB | 396 |
| `Driver/PointReadParallel` | 168 µs | 49.1 KiB | 401 |
| `Driver/Insert` | 1.16 ms | 43.1 KiB | 394 |
| `Driver/Tx` | 2.59 ms | 137 KiB | 1250 |
| `Driver/Migrate` | 3.09 ms | 73.2 KiB | 596 |

</details>

<details><summary><b>logger</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_JSON` | 37.9 ns | 176 B | 4 |
| `New_Pretty` | 25.9 ns | 104 B | 3 |
| `Info_JSON` | 484 ns | 32 B | 2 |
| `Info_Pretty` | 379 ns | 288 B | 3 |
| `Info_Pretty_With` | 295 ns | 272 B | 2 |
| `Debug_Disabled` | 20.6 ns | 32 B | 2 |
| `Error_JSON_Fault` | 572 ns | 240 B | 1 |
| `Error_Pretty_Fault` | 668 ns | 500 B | 3 |

</details>

<details><summary><b>messaging</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Memory/Publish` | 889 ns | 744 B | 7 |
| `Memory/RoundTrip` | 1.33 µs | 688 B | 8 |
| `Memory/PublishParallel` | 810 ns | 884 B | 5 |
| `RabbitMQ/Publish` | 607 µs | 4.70 KiB | 116 |
| `RabbitMQ/RoundTrip` | 588 µs | 4.70 KiB | 116 |
| `RabbitMQ/PublishParallel` | 70.7 µs | 4.11 KiB | 97 |

</details>

<details><summary><b>notify</b> (13 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `SendEmail/none/small` | 198 µs | 26.0 KiB | 122 |
| `SendEmail/none/64KiB` | 896 µs | 436 KiB | 200 |
| `SendEmail/starttls/small` | 548 µs | 157 KiB | 967 |
| `SendEmail/starttls/64KiB` | 1.30 ms | 584 KiB | 1059 |
| `EmailValidate/small` | 95.0 ns | 0 B | 0 |
| `EmailValidate/limits` | 1.35 ms | 0 B | 0 |
| `TemplateValidate/small` | 63.5 ns | 0 B | 0 |
| `TemplateValidate/limits` | 276 µs | 3.41 KiB | 3 |
| `RecorderSendEmail` | 202 ns | 704 B | 3 |
| `RecorderSendEmail_parallel` | 309 ns | 704 B | 3 |
| `SendTemplate/1param` | 55.8 µs | 12.9 KiB | 115 |
| `SendTemplate/10params` | 57.5 µs | 13.7 KiB | 115 |
| `SendTemplate/parallel` | 21.2 µs | 13.3 KiB | 115 |

</details>

<details><summary><b>objectstore</b> (46 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `awssdk` | `miniogo` |
|---|---:|---:|
| `S3/PutUnknown/1KiB` | **1.02 ms** | 1.18 ms |
| `S3/PutKnown/1KiB` | **1.03 ms** | 1.07 ms |
| `S3/Get/1KiB` | **195 µs** | 375 µs |
| `S3/PutUnknown/1MiB` | 6.84 ms | **5.42 ms** |
| `S3/PutKnown/1MiB` | 5.47 ms | **4.79 ms** |
| `S3/Get/1MiB` | **1.31 ms** | 2.46 ms |
| `S3/PutUnknown/32MiB` | **62.1 ms** | 64.1 ms |
| `S3/PutKnown/32MiB` | 90.7 ms | **65.8 ms** |
| `S3/Get/32MiB` | **9.64 ms** | 12.2 ms |
| `S3/Stat` | 175 µs | **169 µs** |
| `S3/List100` | 4.18 ms | **3.99 ms** |

#### objectstore/awssdk

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.02 ms | 43.0 KiB | 536 |
| `S3/PutKnown/1KiB` | 1.03 ms | 39.1 KiB | 508 |
| `S3/Get/1KiB` | 195 µs | 32.2 KiB | 487 |
| `S3/PutUnknown/1MiB` | 6.84 ms | 2.23 MiB | 571 |
| `S3/PutKnown/1MiB` | 5.47 ms | 72.0 KiB | 509 |
| `S3/Get/1MiB` | 1.31 ms | 32.3 KiB | 487 |
| `S3/PutUnknown/32MiB` | 62.1 ms | 59.0 MiB | 3334 |
| `S3/PutKnown/32MiB` | 90.7 ms | 75.8 KiB | 520 |
| `S3/Get/32MiB` | 9.64 ms | 32.1 KiB | 486 |
| `S3/Stat` | 175 µs | 34.8 KiB | 467 |
| `S3/List100` | 4.18 ms | 251 KiB | 6042 |

#### objectstore/miniogo

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.18 ms | 98.8 KiB | 323 |
| `S3/PutKnown/1KiB` | 1.07 ms | 94.6 KiB | 316 |
| `S3/Get/1KiB` | 375 µs | 31.5 KiB | 407 |
| `S3/PutUnknown/1MiB` | 5.42 ms | 4.45 MiB | 1074 |
| `S3/PutKnown/1MiB` | 4.79 ms | 411 KiB | 1042 |
| `S3/Get/1MiB` | 2.46 ms | 32.7 KiB | 408 |
| `S3/PutUnknown/32MiB` | 64.1 ms | 52.0 MiB | 26294 |
| `S3/PutKnown/32MiB` | 65.8 ms | 20.0 MiB | 26254 |
| `S3/Get/32MiB` | 12.2 ms | 30.3 KiB | 405 |
| `S3/Stat` | 169 µs | 13.6 KiB | 185 |
| `S3/List100` | 3.99 ms | 491 KiB | 8603 |

#### objectstore/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `MemoryPut/1KiB` | 539 ns | 2.34 KiB | 9 |
| `MemoryPut/1MiB` | 112 µs | 2.12 MiB | 29 |
| `MemoryPut/32MiB` | 1.98 ms | 73.7 MiB | 38 |
| `MemoryGet/1KiB` | 75.7 ns | 96 B | 2 |
| `MemoryGet/1MiB` | 14.5 µs | 96 B | 2 |
| `MemoryGet/32MiB` | 510 µs | 99 B | 2 |
| `MemoryStat` | 32.8 ns | 0 B | 0 |
| `MemoryList100` | 3.28 µs | 96 B | 3 |
| `LocalPut/1KiB` | 7.93 ms | 33.1 KiB | 30 |
| `LocalPut/1MiB` | 9.81 ms | 33.1 KiB | 30 |
| `LocalPut/32MiB` | 41.1 ms | 33.1 KiB | 30 |
| `LocalGet/1KiB` | 18.6 µs | 1.21 KiB | 18 |
| `LocalGet/1MiB` | 86.4 µs | 1.21 KiB | 18 |
| `LocalGet/32MiB` | 2.43 ms | 1.23 KiB | 18 |
| `LocalStat` | 17.7 µs | 1.16 KiB | 17 |
| `LocalList100` | 120 µs | 18.6 KiB | 529 |

#### objectstore/s3driver

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3Driver/Put/1KiB` | 1.10 ms | 131 KiB | 321 |
| `S3Driver/Put/1MiB` | 5.64 ms | 4.42 MiB | 1068 |
| `S3Driver/Put/32MiB` | 58.2 ms | 36.0 MiB | 26283 |
| `S3Driver/Get/1KiB` | 189 µs | 14.2 KiB | 196 |
| `S3Driver/Get/1MiB` | 894 µs | 16.5 KiB | 325 |
| `S3Driver/Get/32MiB` | 9.61 ms | 78.8 KiB | 4320 |
| `S3Driver/Stat` | 164 µs | 13.7 KiB | 187 |
| `S3Driver/List100` | 5.58 ms | 487 KiB | 8601 |

</details>

<details><summary><b>password</b> (10 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Hash` | 14.6 ms | 19.0 MiB | 33 |
| `Hash_rfc9106LowMemory` | 23.5 ms | 64.0 MiB | 84 |
| `Verify` | 14.4 ms | 19.0 MiB | 31 |
| `Verify_wrongPassword` | 14.4 ms | 19.0 MiB | 32 |
| `Verify_invalidHash` | 146 ns | 280 B | 6 |
| `NeedsRehash_current` | 166 ns | 312 B | 7 |
| `NeedsRehash_weaker` | 164 ns | 312 B | 7 |
| `Hash_parallelCap1` | 14.5 ms | 19.0 MiB | 33 |
| `Hash_parallelCap4` | 4.44 ms | 19.0 MiB | 33 |
| `Hash_parallelCap16` | 3.16 ms | 19.0 MiB | 33 |

</details>

<details><summary><b>permissions</b> (44 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Parse/15B` | 23.9 ns | 0 B | 0 |
| `Parse/25B` | 37.7 ns | 0 B | 0 |
| `Parse/127B` | 104 ns | 0 B | 0 |
| `Parse/refused` | 40.7 ns | 128 B | 3 |
| `ParseSet/10_grants` | 1.18 µs | 3.34 KiB | 37 |
| `ParseSet/10_grants_encoding_json_floor` | 2.08 µs | 2.31 KiB | 76 |
| `ParseSet/100_grants` | 10.8 µs | 30.6 KiB | 292 |
| `ParseSet/100_grants_encoding_json_floor` | 19.0 µs | 22.7 KiB | 722 |
| `ParseSet/100_grants_10_denials` | 13.8 µs | 34.4 KiB | 381 |
| `ParseSet/1024_repeats` | 1.10 ms | 244 KiB | 6159 |
| `MarshalJSON` | 5.86 µs | 15.7 KiB | 12 |
| `Allows/unscoped_hit` | 6.13 ns | 0 B | 0 |
| `Allows/unscoped_miss` | 5.21 ns | 0 B | 0 |
| `Allows/all_hit` | 6.39 ns | 0 B | 0 |
| `Allows/limited_hit_through_all` | 6.29 ns | 0 B | 0 |
| `Allows/limited_hit_through_list` | 15.9 ns | 0 B | 0 |
| `Allows/limited_miss` | 15.3 ns | 0 B | 0 |
| `Allows/limited_miss_no_grant` | 8.27 ns | 0 B | 0 |
| `Allows/own_hit` | 11.9 ns | 0 B | 0 |
| `Allows/own_miss` | 10.5 ns | 0 B | 0 |
| `Allows/denied_resource` | 14.1 ns | 0 B | 0 |
| `Allows/denied_whole` | 5.87 ns | 0 B | 0 |
| `Can/hit` | 24.6 ns | 0 B | 0 |
| `Can/miss` | 24.7 ns | 0 B | 0 |
| `Can/limited` | 31.5 ns | 0 B | 0 |
| `Can/refused` | 4.82 ns | 0 B | 0 |
| `NewRequirement` | 60.4 ns | 48 B | 1 |
| `ParseCatalog` | 19.6 µs | 39.4 KiB | 1016 |
| `Coverage/none` | 66.2 ns | 0 B | 0 |
| `Coverage/some_of_10` | 94.6 ns | 160 B | 1 |
| `Coverage/all` | 67.5 ns | 0 B | 0 |
| `Coverage/own` | 75.4 ns | 0 B | 0 |
| `Coverage/all_except_10` | 104 ns | 160 B | 1 |
| `Admit/100_admitted` | 9.10 µs | 10.1 KiB | 5 |
| `Admit/10_refused` | 9.05 µs | 11.0 KiB | 9 |
| `NewSet/1024_distinct` | 21.0 µs | 107 KiB | 12 |
| `NewSet/1024_same` | 12.1 µs | 400 B | 2 |
| `NewSet/1024_merging` | 1.08 ms | 37.0 KiB | 14 |
| `Denies/hit` | 13.9 ns | 0 B | 0 |
| `Denies/miss` | 11.2 ns | 0 B | 0 |
| `Denies/no_denials` | 2.45 ns | 0 B | 0 |
| `Denied/none` | 40.9 ns | 0 B | 0 |
| `Denied/ten_ids` | 72.3 ns | 160 B | 1 |
| `Denied/all` | 42.8 ns | 0 B | 0 |

</details>

<details><summary><b>postgres</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 117 µs | 960 B | 18 |
| `PointRead` | 75.6 µs | 1.84 KiB | 44 |
| `Select100` | 138 µs | 18.7 KiB | 809 |
| `UpdateVersioned` | 131 µs | 991 B | 17 |
| `InTx10Inserts` | 928 µs | 10.6 KiB | 209 |

</details>

<details><summary><b>snowflake</b> (12 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `bwmarrin` | `pkgs` |
|---|---:|---:|
| `Next` | 20.6 ns | **20.4 ns** |
| `NextContended` | 89.0 ns | **88.3 ns** |
| `NextSaturated` | **244 ns** | 244 ns |
| `NextParallelSaturated` | **244 ns** | 245 ns |
| `Parse` | **18.3 ns** | 21.6 ns |
| `Format` | 12.8 ns | **12.6 ns** |

#### snowflake/bwmarrin

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 20.6 ns | 0 B | 0 |
| `NextContended` | 89.0 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 18.3 ns | 0 B | 0 |
| `Format` | 12.8 ns | 24 B | 1 |

#### snowflake/pkgs

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 20.4 ns | 0 B | 0 |
| `NextContended` | 88.3 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 245 ns | 0 B | 0 |
| `Parse` | 21.6 ns | 0 B | 0 |
| `Format` | 12.6 ns | 24 B | 1 |

</details>

<details><summary><b>sqlite</b> (15 benchmarks)</summary>

#### Comparison

Time per operation of each candidate (fastest in bold; — not measured):

| Benchmark | `mattn` | `modernc` | `ncruces` |
|---|---:|---:|---:|
| `Driver/Insert` | **6.87 µs** | 8.36 µs | 8.01 µs |
| `Driver/PointRead` | **2.31 µs** | 3.13 µs | 2.67 µs |
| `Driver/PointReadParallel` | **1.87 µs** | 2.43 µs | 2.55 µs |
| `Driver/Tx` | **18.1 µs** | 22.4 µs | 21.1 µs |
| `Driver/Open` | **228 µs** | 241 µs | 255 µs |

#### sqlite/mattn

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 6.87 µs | 399 B | 10 |
| `Driver/PointRead` | 2.31 µs | 847 B | 27 |
| `Driver/PointReadParallel` | 1.87 µs | 895 B | 29 |
| `Driver/Tx` | 18.1 µs | 2.22 KiB | 70 |
| `Driver/Open` | 228 µs | 4.05 KiB | 92 |

#### sqlite/modernc

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.36 µs | 255 B | 9 |
| `Driver/PointRead` | 3.13 µs | 663 B | 23 |
| `Driver/PointReadParallel` | 2.43 µs | 713 B | 24 |
| `Driver/Tx` | 22.4 µs | 1.72 KiB | 57 |
| `Driver/Open` | 241 µs | 8.54 KiB | 158 |

#### sqlite/ncruces

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.01 µs | 463 B | 8 |
| `Driver/PointRead` | 2.67 µs | 639 B | 15 |
| `Driver/PointReadParallel` | 2.55 µs | 777 B | 18 |
| `Driver/Tx` | 21.1 µs | 1.97 KiB | 44 |
| `Driver/Open` | 255 µs | 32.0 KiB | 603 |

</details>

<details><summary><b>telemetry</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Span_off` | 141 ns | 344 B | 6 |
| `Span_sampledOut` | 280 ns | 568 B | 8 |
| `Span_sampledIn` | 688 ns | 2.91 KiB | 18 |
| `Span_sampledInParallel` | 320 ns | 1.89 KiB | 11 |
| `SpanErr_sampledIn` | 1.03 µs | 3.74 KiB | 33 |
| `CounterAdd_off` | 6.68 ns | 16 B | 1 |
| `CounterAdd_on` | 63.5 ns | 16 B | 1 |
| `Propagator_extract` | 82.0 ns | 128 B | 2 |
| `Propagator_inject` | 51.7 ns | 64 B | 1 |

</details>

<details><summary><b>turso</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 17.1 µs | 2.06 KiB | 68 |
| `PointRead` | 19.4 µs | 4.01 KiB | 169 |
| `Select100` | 294 µs | 124 KiB | 5887 |
| `UpdateVersioned` | 21.2 µs | 2.12 KiB | 67 |
| `InTx10Inserts` | 133 µs | 22.2 KiB | 740 |

</details>
<!-- bench:end -->

## Install

```sh
go get go.g3deon.com/pkgs/fault@v0.1.0
go get go.g3deon.com/pkgs/httpserver@v0.5.0
```

Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); every module is at `v0.1.0` today except `messaging/rabbitmq`, at `v0.1.1` (its delay queues are named by step), `messaging`, at `v0.2.0` (on Go 1.27's default json v2 a wrong type names no field), `config`, at `v0.2.0` (`Stage`), and `httpserver`, at `v0.5.0` (error answers carry codes; `DebugErrors` adds the message in development; opt-in credentialed CORS and extra preflight headers; per-route body limit, raw `Body`, `Stream` and `Status` 413/415 for routes that take or send bytes).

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
// GET /orders/7 -> 404 {"data":null,"error":{"code":30101}}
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
| `just install` | Download the dependencies of every module |
| `just check` | Format, vet and test every module with `-race` |
| `just test` | The unit tests alone, without `-race` |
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
