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
| `permissions` | Service permissions as text (`atta:agents.edit.selected`): grammar, catalogs, grant sets from JSON, and a pure `Allows` that denies by default; vectors shared with Rust |

## Tests

One cell per test, one box per package: green passes, grey is pending, red fails.

![Test progress: one cell per test](docs/progress.svg)

## Benchmarks

Every package has a benchmark module under [tests/bench](tests/bench); `just bench-readme` runs them
all and redraws the tables below (the raw output is [docs/bench/raw.txt](docs/bench/raw.txt)). Where
a package chose its library by benchmark, both candidates are shown (`sqlite/mattn`,
`httpserver/fiber`, `objectstore/miniogo`...). PostgreSQL's, RabbitMQ's and S3's run against a local
server in Docker (S3's against MinIO).

<!-- bench:start -->
Measured on Apple M5, darwin/arm64, go1.26.0, 2026-12-02, median of 5 runs.

<details><summary><b>autoenv</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_Environment` | 12.0 µs | 11.4 KiB | 49 |
| `Load_Map` | 9.59 µs | 5.23 KiB | 44 |
| `Load_Defaults` | 8.13 µs | 5.07 KiB | 37 |
| `Load_Layers` | 16.5 µs | 8.35 KiB | 112 |
| `ReadFile` | 27.1 µs | 2.11 KiB | 11 |
| `Load_DotEnv` | 31.5 µs | 7.34 KiB | 56 |

</details>

<details><summary><b>config</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_ConfigDir` | 49.4 µs | 19.6 KiB | 271 |
| `Load_ProcessEnv` | 52.9 µs | 22.9 KiB | 276 |
| `Load_Search` | 75.2 µs | 22.8 KiB | 294 |
| `Load_Sealed` | 48.9 µs | 22.7 KiB | 308 |
| `LoadPart` | 46.0 µs | 18.4 KiB | 212 |

</details>

<details><summary><b>currency/cgo</b> (4 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 38.6 ns | 0 B | 0 |
| `AlphaHit` | 16.2 ns | 0 B | 0 |
| `NumericMiss` | 15.1 ns | 0 B | 0 |
| `AlphaMiss` | 16.2 ns | 0 B | 0 |

</details>

<details><summary><b>currency/gomoney</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 605 ns | 0 B | 0 |
| `AlphaHit` | 13.9 ns | 0 B | 0 |
| `NumericMiss` | 972 ns | 0 B | 0 |
| `AlphaMiss` | 9.82 ns | 0 B | 0 |
| `NumericHitSprintf` | 595 ns | 13 B | 1 |

</details>

<details><summary><b>currency/pkgs</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 2.79 ns | 0 B | 0 |
| `AlphaHit` | 2.34 ns | 0 B | 0 |
| `NumericMiss` | 80.0 ns | 240 B | 4 |
| `AlphaMiss` | 40.2 ns | 112 B | 2 |
| `Scan` | 2.15 ns | 0 B | 0 |
| `Value` | 6.84 ns | 8 B | 1 |
| `MarshalText` | 10.6 ns | 8 B | 1 |
| `UnmarshalText` | 2.23 ns | 0 B | 0 |
| `JSONRoundTrip` | 235 ns | 248 B | 6 |

</details>

<details><summary><b>currency/xtext</b> (4 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 1.93 ns | 0 B | 0 |
| `AlphaHit` | 22.6 ns | 0 B | 0 |
| `NumericMiss` | 1.95 ns | 0 B | 0 |
| `AlphaMiss` | 14.7 ns | 0 B | 0 |

</details>

<details><summary><b>database</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Migrate_applied` | 20.3 µs | 15.8 KiB | 242 |
| `MigrationStatus` | 20.6 µs | 16.4 KiB | 243 |
| `NewTable` | 271 ns | 272 B | 5 |
| `Table_Insert` | 1.13 µs | 1000 B | 25 |
| `Table_Get` | 770 ns | 656 B | 15 |
| `Table_UpdateVersioned` | 486 ns | 768 B | 20 |
| `Table_Delete` | 117 ns | 224 B | 6 |
| `Table_SelectByIndexAll` | 355 ns | 696 B | 17 |
| `Raw_Select` | 298 ns | 584 B | 12 |
| `Raw_Literals` | 144 ns | 224 B | 5 |
| `Statement_SQL_question` | 62.0 ns | 144 B | 1 |
| `Statement_SQL_dollar` | 128 ns | 156 B | 7 |
| `Statement_Names` | 1.78 ns | 0 B | 0 |
| `SQLite_Insert` | 17.1 µs | 904 B | 14 |
| `SQLite_PointRead` | 4.88 µs | 1.65 KiB | 50 |
| `SQLite_Select100` | 53.9 µs | 18.5 KiB | 814 |
| `SQLite_UpdateVersioned` | 14.8 µs | 935 B | 13 |
| `SQLite_InTx10Inserts` | 261 µs | 9.85 KiB | 171 |
| `Wrap_nil` | 2.47 ns | 0 B | 0 |
| `Wrap_fault` | 128 ns | 248 B | 5 |
| `Wrap_noRows` | 127 ns | 248 B | 5 |
| `Wrap_canceled` | 177 ns | 248 B | 5 |
| `Wrap_deadline` | 235 ns | 248 B | 5 |
| `Wrap_badConn` | 209 ns | 248 B | 5 |
| `Wrap_uniqueViolation` | 225 ns | 328 B | 7 |
| `Wrap_foreignKeyViolation` | 182 ns | 296 B | 6 |
| `Wrap_other` | 178 ns | 296 B | 6 |
| `IsUniqueViolation_match` | 41.5 ns | 8 B | 1 |
| `IsUniqueViolation_otherKey` | 40.2 ns | 8 B | 1 |
| `IsUniqueViolation_notUnique` | 6.60 ns | 0 B | 0 |
| `Exec_missingArgument` | 79.6 ns | 224 B | 4 |

</details>

<details><summary><b>encryption</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NewKeyring_oneKey` | 341 ns | 1.72 KiB | 9 |
| `NewKeyring_threeKeys` | 852 ns | 4.38 KiB | 15 |
| `NewIndex` | 58.4 ns | 88 B | 3 |
| `Seal_short` | 313 ns | 288 B | 6 |
| `Seal_1KiB` | 1.07 µs | 6.41 KiB | 6 |
| `Open_short` | 136 ns | 112 B | 4 |
| `Open_1KiB` | 1.06 µs | 3.16 KiB | 4 |
| `Open_afterRotation` | 135 ns | 112 B | 4 |
| `Open_wrongPurpose` | 218 ns | 360 B | 9 |
| `IndexOf` | 267 ns | 656 B | 11 |
| `IndexMatches` | 278 ns | 656 B | 11 |

</details>

<details><summary><b>fault</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_NoPairs` | 20.6 ns | 80 B | 1 |
| `New_FourPairs` | 123 ns | 432 B | 5 |
| `Wrap_StdError` | 38.2 ns | 112 B | 2 |
| `Is_Code` | 8.14 ns | 0 B | 0 |
| `Is_Kind` | 9.05 ns | 0 B | 0 |
| `Is_Miss` | 11.8 ns | 0 B | 0 |
| `Error_FourPairs` | 243 ns | 269 B | 9 |
| `Error_Chain` | 108 ns | 269 B | 6 |

</details>

<details><summary><b>fieldmask</b> (7 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Keep_Flat/v1` | 208 ns | 400 B | 6 |
| `Keep_Flat/pkgs` | 71.4 ns | 0 B | 0 |
| `Keep_Nested/v1` | 583 ns | 1.42 KiB | 17 |
| `Keep_Nested/pkgs` | 162 ns | 0 B | 0 |
| `Keep_Parallel` | 27.2 ns | 0 B | 0 |
| `Parse` | 591 ns | 1.33 KiB | 21 |
| `Check` | 80.0 ns | 0 B | 0 |

</details>

<details><summary><b>httpserver/fiber</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 23.3 µs | 345 B | 9 |
| `Engine/GetJSON/Parallel` | 10.5 µs | 347 B | 9 |
| `Engine/PostJSON/Serial` | 28.1 µs | 2.70 KiB | 34 |
| `Engine/PostJSON/Parallel` | 11.1 µs | 2.71 KiB | 34 |
| `Engine/ErrorPath/Serial` | 23.4 µs | 297 B | 11 |
| `Engine/ErrorPath/Parallel` | 10.7 µs | 299 B | 11 |

</details>

<details><summary><b>httpserver/nethttp</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 29.0 µs | 2.76 KiB | 35 |
| `Engine/GetJSON/Parallel` | 11.6 µs | 2.77 KiB | 35 |
| `Engine/PostJSON/Serial` | 32.7 µs | 4.96 KiB | 64 |
| `Engine/PostJSON/Parallel` | 12.4 µs | 4.95 KiB | 64 |
| `Engine/ErrorPath/Serial` | 28.6 µs | 2.71 KiB | 36 |
| `Engine/ErrorPath/Parallel` | 12.6 µs | 2.72 KiB | 36 |

</details>

<details><summary><b>httpserver/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 25.3 µs | 769 B | 18 |
| `Engine/GetJSON/Parallel` | 13.7 µs | 775 B | 18 |
| `Engine/PostJSON/Serial` | 54.3 µs | 4.21 KiB | 56 |
| `Engine/PostJSON/Parallel` | 12.3 µs | 4.23 KiB | 56 |
| `Engine/ErrorPath/Serial` | 27.5 µs | 1.47 KiB | 26 |
| `Engine/ErrorPath/Parallel` | 10.9 µs | 1.48 KiB | 26 |

</details>

<details><summary><b>ids</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `ParseList_1` | 29.7 ns | 8 B | 1 |
| `ParseList_10` | 336 ns | 408 B | 4 |
| `ParseList_100` | 3.07 µs | 3.16 KiB | 4 |
| `ParseList_1000` | 29.9 µs | 44.1 KiB | 6 |
| `ParseList_repeats` | 2.48 µs | 3.16 KiB | 4 |
| `ParseList_overCap` | 15.4 µs | 248 B | 5 |
| `ParseList_badItem` | 7.03 µs | 3.41 KiB | 9 |
| `Baseline_SplitParseInt_100` | 7.23 µs | 4.91 KiB | 5 |

</details>

<details><summary><b>kvstore/goredis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 118 µs | 364 B | 9 |
| `Get/valkey` | 151 µs | 364 B | 9 |
| `Set/redis` | 75.8 µs | 384 B | 12 |
| `Set/valkey` | 66.9 µs | 384 B | 12 |
| `SetIfAbsent/redis` | 106 µs | 455 B | 13 |
| `SetIfAbsent/valkey` | 111 µs | 455 B | 13 |
| `Increment/redis` | 78.4 µs | 415 B | 13 |
| `Increment/valkey` | 75.1 µs | 415 B | 13 |
| `GetParallel/redis` | 24.0 µs | 377 B | 9 |
| `GetParallel/valkey` | 24.3 µs | 377 B | 9 |
| `SetParallel/redis` | 24.9 µs | 398 B | 12 |
| `SetParallel/valkey` | 25.8 µs | 398 B | 12 |
| `SetIfAbsentParallel/redis` | 27.4 µs | 470 B | 14 |
| `SetIfAbsentParallel/valkey` | 24.7 µs | 468 B | 14 |
| `IncrementParallel/redis` | 24.2 µs | 429 B | 14 |
| `IncrementParallel/valkey` | 24.1 µs | 429 B | 14 |

</details>

<details><summary><b>kvstore/memory</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get` | 65.3 ns | 64 B | 1 |
| `Set` | 60.3 ns | 64 B | 1 |
| `SetIfAbsent` | 114 ns | 95 B | 2 |
| `Increment` | 86.5 ns | 8 B | 1 |
| `GetParallel` | 203 ns | 64 B | 1 |
| `SetParallel` | 239 ns | 64 B | 1 |
| `SetIfAbsentParallel` | 393 ns | 93 B | 2 |
| `IncrementParallel` | 272 ns | 8 B | 1 |

</details>

<details><summary><b>kvstore/redis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 68.5 µs | 210 B | 1 |
| `Get/valkey` | 68.3 µs | 150 B | 1 |
| `Set/redis` | 70.4 µs | 293 B | 2 |
| `Set/valkey` | 95.6 µs | 322 B | 2 |
| `SetIfAbsent/redis` | 132 µs | 499 B | 5 |
| `SetIfAbsent/valkey` | 162 µs | 480 B | 5 |
| `Increment/redis` | 149 µs | 418 B | 2 |
| `Increment/valkey` | 143 µs | 370 B | 2 |
| `GetParallel/redis` | 22.3 µs | 104 B | 1 |
| `GetParallel/valkey` | 19.8 µs | 108 B | 1 |
| `SetParallel/redis` | 19.5 µs | 114 B | 2 |
| `SetParallel/valkey` | 20.7 µs | 120 B | 2 |
| `SetIfAbsentParallel/redis` | 21.5 µs | 172 B | 4 |
| `SetIfAbsentParallel/valkey` | 17.0 µs | 159 B | 4 |
| `IncrementParallel/redis` | 16.5 µs | 48 B | 1 |
| `IncrementParallel/valkey` | 16.0 µs | 44 B | 1 |

</details>

<details><summary><b>kvstore/rueidis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 64.1 µs | 214 B | 1 |
| `Get/valkey` | 66.2 µs | 207 B | 1 |
| `Set/redis` | 62.9 µs | 288 B | 2 |
| `Set/valkey` | 103 µs | 350 B | 2 |
| `SetIfAbsent/redis` | 68.6 µs | 287 B | 4 |
| `SetIfAbsent/valkey` | 72.7 µs | 288 B | 4 |
| `Increment/redis` | 106 µs | 301 B | 1 |
| `Increment/valkey` | 88.2 µs | 206 B | 1 |
| `GetParallel/redis` | 19.0 µs | 107 B | 1 |
| `GetParallel/valkey` | 18.8 µs | 85 B | 1 |
| `SetParallel/redis` | 18.3 µs | 110 B | 2 |
| `SetParallel/valkey` | 14.8 µs | 105 B | 2 |
| `SetIfAbsentParallel/redis` | 19.7 µs | 168 B | 4 |
| `SetIfAbsentParallel/valkey` | 18.4 µs | 164 B | 4 |
| `IncrementParallel/redis` | 19.2 µs | 51 B | 1 |
| `IncrementParallel/valkey` | 16.3 µs | 43 B | 1 |

</details>

<details><summary><b>kvstore/valkeygo</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 61.9 µs | 151 B | 1 |
| `Get/valkey` | 61.1 µs | 209 B | 1 |
| `Set/redis` | 62.7 µs | 215 B | 2 |
| `Set/valkey` | 62.1 µs | 216 B | 2 |
| `SetIfAbsent/redis` | 100 µs | 323 B | 4 |
| `SetIfAbsent/valkey` | 78.4 µs | 352 B | 4 |
| `Increment/redis` | 67.0 µs | 158 B | 1 |
| `Increment/valkey` | 65.5 µs | 154 B | 1 |
| `GetParallel/redis` | 14.3 µs | 96 B | 1 |
| `GetParallel/valkey` | 15.9 µs | 97 B | 1 |
| `SetParallel/redis` | 15.8 µs | 105 B | 2 |
| `SetParallel/valkey` | 15.1 µs | 105 B | 2 |
| `SetIfAbsentParallel/redis` | 16.7 µs | 165 B | 4 |
| `SetIfAbsentParallel/valkey` | 20.5 µs | 182 B | 4 |
| `IncrementParallel/redis` | 23.0 µs | 61 B | 1 |
| `IncrementParallel/valkey` | 17.3 µs | 48 B | 1 |

</details>

<details><summary><b>logger</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_JSON` | 49.3 ns | 176 B | 4 |
| `New_Pretty` | 37.2 ns | 104 B | 3 |
| `Info_JSON` | 523 ns | 32 B | 2 |
| `Info_Pretty` | 402 ns | 288 B | 3 |
| `Info_Pretty_With` | 634 ns | 272 B | 2 |
| `Debug_Disabled` | 57.1 ns | 32 B | 2 |
| `Error_JSON_Fault` | 1.05 µs | 240 B | 1 |
| `Error_Pretty_Fault` | 1.38 µs | 500 B | 3 |

</details>

<details><summary><b>messaging</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Memory/Publish` | 1.11 µs | 742 B | 7 |
| `Memory/RoundTrip` | 1.36 µs | 688 B | 8 |
| `Memory/PublishParallel` | 801 ns | 876 B | 5 |
| `RabbitMQ/Publish` | 699 µs | 4.71 KiB | 116 |
| `RabbitMQ/RoundTrip` | 699 µs | 4.70 KiB | 116 |
| `RabbitMQ/PublishParallel` | 67.3 µs | 4.10 KiB | 97 |

</details>

<details><summary><b>notify</b> (13 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `SendEmail/none/small` | 199 µs | 26.0 KiB | 122 |
| `SendEmail/none/64KiB` | 848 µs | 436 KiB | 200 |
| `SendEmail/starttls/small` | 567 µs | 157 KiB | 984 |
| `SendEmail/starttls/64KiB` | 1.62 ms | 584 KiB | 1088 |
| `EmailValidate/small` | 101 ns | 0 B | 0 |
| `EmailValidate/limits` | 1.69 ms | 0 B | 0 |
| `TemplateValidate/small` | 61.1 ns | 0 B | 0 |
| `TemplateValidate/limits` | 310 µs | 3.41 KiB | 3 |
| `RecorderSendEmail` | 257 ns | 704 B | 3 |
| `RecorderSendEmail_parallel` | 338 ns | 704 B | 3 |
| `SendTemplate/1param` | 57.8 µs | 12.8 KiB | 122 |
| `SendTemplate/10params` | 59.9 µs | 13.6 KiB | 123 |
| `SendTemplate/parallel` | 21.9 µs | 13.0 KiB | 121 |

</details>

<details><summary><b>objectstore/awssdk</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 981 µs | 43.1 KiB | 536 |
| `S3/PutKnown/1KiB` | 996 µs | 39.1 KiB | 508 |
| `S3/Get/1KiB` | 200 µs | 32.2 KiB | 486 |
| `S3/PutUnknown/1MiB` | 5.58 ms | 2.23 MiB | 571 |
| `S3/PutKnown/1MiB` | 4.70 ms | 72.1 KiB | 509 |
| `S3/Get/1MiB` | 713 µs | 32.3 KiB | 486 |
| `S3/PutUnknown/32MiB` | 64.1 ms | 59.0 MiB | 3330 |
| `S3/PutKnown/32MiB` | 81.9 ms | 73.5 KiB | 519 |
| `S3/Get/32MiB` | 10.4 ms | 32.1 KiB | 485 |
| `S3/Stat` | 188 µs | 34.8 KiB | 467 |
| `S3/List100` | 1.29 ms | 250 KiB | 6040 |

</details>

<details><summary><b>objectstore/miniogo</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.07 ms | 96.5 KiB | 323 |
| `S3/PutKnown/1KiB` | 915 µs | 92.8 KiB | 316 |
| `S3/Get/1KiB` | 363 µs | 31.5 KiB | 406 |
| `S3/PutUnknown/1MiB` | 4.47 ms | 4.45 MiB | 1074 |
| `S3/PutKnown/1MiB` | 4.49 ms | 407 KiB | 1041 |
| `S3/Get/1MiB` | 999 µs | 32.7 KiB | 407 |
| `S3/PutUnknown/32MiB` | 64.0 ms | 52.0 MiB | 26293 |
| `S3/PutKnown/32MiB` | 70.5 ms | 20.0 MiB | 26253 |
| `S3/Get/32MiB` | 12.4 ms | 30.4 KiB | 404 |
| `S3/Stat` | 169 µs | 13.6 KiB | 185 |
| `S3/List100` | 1.92 ms | 491 KiB | 8602 |

</details>

<details><summary><b>objectstore/pkgs</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `MemoryPut/1KiB` | 589 ns | 2.34 KiB | 9 |
| `MemoryPut/1MiB` | 111 µs | 2.12 MiB | 29 |
| `MemoryPut/32MiB` | 2.20 ms | 73.7 MiB | 38 |
| `MemoryGet/1KiB` | 88.8 ns | 96 B | 2 |
| `MemoryGet/1MiB` | 15.4 µs | 96 B | 2 |
| `MemoryGet/32MiB` | 522 µs | 100 B | 2 |
| `MemoryStat` | 32.3 ns | 0 B | 0 |
| `MemoryList100` | 3.58 µs | 96 B | 3 |
| `LocalPut/1KiB` | 7.08 ms | 33.1 KiB | 30 |
| `LocalPut/1MiB` | 7.02 ms | 33.1 KiB | 30 |
| `LocalPut/32MiB` | 38.9 ms | 33.1 KiB | 30 |
| `LocalGet/1KiB` | 19.4 µs | 1.21 KiB | 18 |
| `LocalGet/1MiB` | 87.2 µs | 1.21 KiB | 18 |
| `LocalGet/32MiB` | 2.70 ms | 1.25 KiB | 18 |
| `LocalStat` | 18.5 µs | 1.16 KiB | 17 |
| `LocalList100` | 129 µs | 18.6 KiB | 529 |

</details>

<details><summary><b>objectstore/s3driver</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3Driver/Put/1KiB` | 1.10 ms | 127 KiB | 320 |
| `S3Driver/Put/1MiB` | 4.05 ms | 4.42 MiB | 1068 |
| `S3Driver/Put/32MiB` | 65.6 ms | 36.0 MiB | 26284 |
| `S3Driver/Get/1KiB` | 202 µs | 14.2 KiB | 195 |
| `S3Driver/Get/1MiB` | 744 µs | 16.3 KiB | 325 |
| `S3Driver/Get/32MiB` | 11.2 ms | 78.6 KiB | 4325 |
| `S3Driver/Stat` | 172 µs | 13.7 KiB | 187 |
| `S3Driver/List100` | 1.79 ms | 487 KiB | 8600 |

</details>

<details><summary><b>password</b> (10 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Hash` | 18.0 ms | 19.0 MiB | 33 |
| `Hash_rfc9106LowMemory` | 46.7 ms | 64.0 MiB | 84 |
| `Verify` | 16.7 ms | 19.0 MiB | 31 |
| `Verify_wrongPassword` | 15.6 ms | 19.0 MiB | 32 |
| `Verify_invalidHash` | 160 ns | 280 B | 6 |
| `NeedsRehash_current` | 182 ns | 312 B | 7 |
| `NeedsRehash_weaker` | 181 ns | 312 B | 7 |
| `Hash_parallelCap1` | 15.3 ms | 19.0 MiB | 33 |
| `Hash_parallelCap4` | 4.64 ms | 19.0 MiB | 33 |
| `Hash_parallelCap16` | 3.15 ms | 19.0 MiB | 33 |

</details>

<details><summary><b>postgres</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 124 µs | 960 B | 18 |
| `PointRead` | 81.9 µs | 1.92 KiB | 45 |
| `Select100` | 122 µs | 18.8 KiB | 810 |
| `UpdateVersioned` | 128 µs | 991 B | 17 |
| `InTx10Inserts` | 929 µs | 10.6 KiB | 209 |

</details>

<details><summary><b>snowflake/bwmarrin</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 18.0 ns | 0 B | 0 |
| `NextContended` | 80.4 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 18.4 ns | 0 B | 0 |
| `Format` | 16.8 ns | 24 B | 1 |

</details>

<details><summary><b>snowflake/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 21.0 ns | 0 B | 0 |
| `NextContended` | 79.7 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 24.9 ns | 0 B | 0 |
| `Format` | 16.3 ns | 24 B | 1 |

</details>

<details><summary><b>sqlite/mattn</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 6.97 µs | 399 B | 10 |
| `Driver/PointRead` | 2.33 µs | 831 B | 27 |
| `Driver/PointReadParallel` | 1.91 µs | 876 B | 29 |
| `Driver/Tx` | 18.6 µs | 2.19 KiB | 70 |
| `Driver/Open` | 232 µs | 4.00 KiB | 92 |

</details>

<details><summary><b>sqlite/modernc</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.50 µs | 255 B | 9 |
| `Driver/PointRead` | 3.23 µs | 647 B | 23 |
| `Driver/PointReadParallel` | 2.50 µs | 697 B | 24 |
| `Driver/Tx` | 23.0 µs | 1.69 KiB | 57 |
| `Driver/Open` | 241 µs | 8.53 KiB | 158 |

</details>

<details><summary><b>sqlite/ncruces</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.27 µs | 463 B | 8 |
| `Driver/PointRead` | 2.83 µs | 727 B | 23 |
| `Driver/PointReadParallel` | 2.72 µs | 856 B | 26 |
| `Driver/Tx` | 21.3 µs | 2.04 KiB | 52 |
| `Driver/Open` | 273 µs | 31.9 KiB | 604 |

</details>

<details><summary><b>telemetry</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Span_off` | 160 ns | 344 B | 6 |
| `Span_sampledOut` | 303 ns | 568 B | 8 |
| `Span_sampledIn` | 707 ns | 2.49 KiB | 16 |
| `Span_sampledInParallel` | 328 ns | 1.84 KiB | 11 |
| `SpanErr_sampledIn` | 1.12 µs | 3.24 KiB | 31 |
| `CounterAdd_off` | 9.71 ns | 16 B | 1 |
| `CounterAdd_on` | 69.8 ns | 16 B | 1 |
| `Propagator_extract` | 86.1 ns | 128 B | 2 |
| `Propagator_inject` | 55.8 ns | 64 B | 1 |

</details>

<details><summary><b>turso</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 17.5 µs | 2.06 KiB | 68 |
| `PointRead` | 19.3 µs | 4.00 KiB | 170 |
| `Select100` | 307 µs | 124 KiB | 5887 |
| `UpdateVersioned` | 21.1 µs | 2.12 KiB | 67 |
| `InTx10Inserts` | 132 µs | 22.1 KiB | 740 |

</details>
<!-- bench:end -->

## Install

```sh
go get go.g3deon.com/pkgs/fault@v0.1.0
go get go.g3deon.com/pkgs/httpserver@v0.1.0
```

Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); every module is at `v0.1.0` today except `messaging/rabbitmq`, at `v0.1.1` (its delay queues are named by step), and `ids`, `currency` and `permissions`, which are not tagged yet.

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
| `just integration` | Integration tests (PostgreSQL's only with `POSTGRES_TEST_URL`, S3's only with `OBJECTSTORE_S3_TEST_URL`) |
| `just integration-s3` | The S3 integration tests against a throwaway MinIO in Docker |
| `just bench <package>` | One package's benchmarks, with its gates |
| `just bench-readme` | Every benchmark, into the tables above |

The banner's photograph is by David Hablützel, from Pexels.
