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
| `permissions` | Service permissions as text (`atta:agents.edit.selected`): grammar, catalogs, grant sets from JSON with the scopes `all`, `own` and resource lists and explicit denials, and a pure `Allows` that denies by default; vectors shared with Rust |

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
Measured on Apple M5, darwin/arm64, go1.26.0, 2026-12-04, median of 5 runs.

<details><summary><b>autoenv</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_Environment` | 5.37 µs | 11.4 KiB | 49 |
| `Load_Map` | 4.22 µs | 5.23 KiB | 44 |
| `Load_Defaults` | 3.84 µs | 5.07 KiB | 37 |
| `Load_Layers` | 7.09 µs | 8.35 KiB | 112 |
| `ReadFile` | 10.2 µs | 2.11 KiB | 11 |
| `Load_DotEnv` | 15.9 µs | 7.34 KiB | 56 |

</details>

<details><summary><b>config</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Load_ConfigDir` | 23.4 µs | 19.6 KiB | 271 |
| `Load_ProcessEnv` | 24.3 µs | 23.0 KiB | 276 |
| `Load_Search` | 39.0 µs | 22.8 KiB | 294 |
| `Load_Sealed` | 25.4 µs | 22.7 KiB | 308 |
| `LoadPart` | 20.9 µs | 18.4 KiB | 212 |

</details>

<details><summary><b>currency/cgo</b> (4 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 15.0 ns | 0 B | 0 |
| `AlphaHit` | 16.0 ns | 0 B | 0 |
| `NumericMiss` | 14.6 ns | 0 B | 0 |
| `AlphaMiss` | 14.8 ns | 0 B | 0 |

</details>

<details><summary><b>currency/gomoney</b> (13 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 587 ns | 0 B | 0 |
| `AlphaHit` | 12.3 ns | 0 B | 0 |
| `NumericMiss` | 976 ns | 0 B | 0 |
| `AlphaMiss` | 6.68 ns | 0 B | 0 |
| `NumericHitSprintf` | 620 ns | 13 B | 1 |
| `AmountNew` | 15.7 ns | 16 B | 1 |
| `AmountAdd` | 28.9 ns | 32 B | 2 |
| `AmountSub` | 28.4 ns | 32 B | 2 |
| `AmountCompare` | 1.66 ns | 0 B | 0 |
| `AmountSplit3` | 38.5 ns | 72 B | 4 |
| `AmountFormat` | 92.6 ns | 56 B | 5 |
| `AmountParse` | 23.2 ns | 16 B | 1 |
| `AmountJSONRoundTrip` | 948 ns | 1017 B | 25 |

</details>

<details><summary><b>currency/pkgs</b> (17 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 2.95 ns | 0 B | 0 |
| `AlphaHit` | 2.57 ns | 0 B | 0 |
| `NumericMiss` | 79.2 ns | 240 B | 4 |
| `AlphaMiss` | 39.6 ns | 112 B | 2 |
| `Scan` | 2.35 ns | 0 B | 0 |
| `Value` | 6.47 ns | 8 B | 1 |
| `MarshalText` | 9.57 ns | 8 B | 1 |
| `UnmarshalText` | 2.35 ns | 0 B | 0 |
| `JSONRoundTrip` | 239 ns | 248 B | 6 |
| `AmountNew` | 1.65 ns | 0 B | 0 |
| `AmountAdd` | 1.96 ns | 0 B | 0 |
| `AmountSub` | 2.07 ns | 0 B | 0 |
| `AmountCompare` | 1.88 ns | 0 B | 0 |
| `AmountSplit3` | 10.9 ns | 48 B | 1 |
| `AmountFormat` | 8.56 ns | 0 B | 0 |
| `AmountParse` | 6.27 ns | 0 B | 0 |
| `AmountJSONRoundTrip` | 492 ns | 376 B | 8 |

</details>

<details><summary><b>currency/xtext</b> (4 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NumericHit` | 1.86 ns | 0 B | 0 |
| `AlphaHit` | 20.9 ns | 0 B | 0 |
| `NumericMiss` | 1.66 ns | 0 B | 0 |
| `AlphaMiss` | 14.5 ns | 0 B | 0 |

</details>

<details><summary><b>database</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Migrate_applied` | 20.5 µs | 15.8 KiB | 242 |
| `MigrationStatus` | 20.7 µs | 16.4 KiB | 243 |
| `NewTable` | 118 ns | 272 B | 5 |
| `Table_Insert` | 429 ns | 1000 B | 25 |
| `Table_Get` | 304 ns | 656 B | 15 |
| `Table_UpdateVersioned` | 462 ns | 768 B | 20 |
| `Table_Delete` | 121 ns | 224 B | 6 |
| `Table_SelectByIndexAll` | 341 ns | 696 B | 17 |
| `Raw_Select` | 268 ns | 584 B | 12 |
| `Raw_Literals` | 136 ns | 224 B | 5 |
| `Statement_SQL_question` | 42.3 ns | 144 B | 1 |
| `Statement_SQL_dollar` | 119 ns | 156 B | 7 |
| `Statement_Names` | 1.67 ns | 0 B | 0 |
| `SQLite_Insert` | 18.2 µs | 904 B | 14 |
| `SQLite_PointRead` | 4.82 µs | 1.66 KiB | 50 |
| `SQLite_Select100` | 53.9 µs | 18.5 KiB | 815 |
| `SQLite_UpdateVersioned` | 15.9 µs | 935 B | 13 |
| `SQLite_InTx10Inserts` | 98.5 µs | 9.86 KiB | 171 |
| `Wrap_nil` | 1.75 ns | 0 B | 0 |
| `Wrap_fault` | 122 ns | 248 B | 5 |
| `Wrap_noRows` | 116 ns | 248 B | 5 |
| `Wrap_canceled` | 124 ns | 248 B | 5 |
| `Wrap_deadline` | 121 ns | 248 B | 5 |
| `Wrap_badConn` | 126 ns | 248 B | 5 |
| `Wrap_uniqueViolation` | 195 ns | 328 B | 7 |
| `Wrap_foreignKeyViolation` | 173 ns | 296 B | 6 |
| `Wrap_other` | 171 ns | 296 B | 6 |
| `IsUniqueViolation_match` | 39.6 ns | 8 B | 1 |
| `IsUniqueViolation_otherKey` | 38.3 ns | 8 B | 1 |
| `IsUniqueViolation_notUnique` | 6.30 ns | 0 B | 0 |
| `Exec_missingArgument` | 77.8 ns | 224 B | 4 |

</details>

<details><summary><b>encryption</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `NewKeyring_oneKey` | 334 ns | 1.72 KiB | 9 |
| `NewKeyring_threeKeys` | 845 ns | 4.38 KiB | 15 |
| `NewIndex` | 57.5 ns | 88 B | 3 |
| `Seal_short` | 306 ns | 288 B | 6 |
| `Seal_1KiB` | 1.12 µs | 6.41 KiB | 6 |
| `Open_short` | 131 ns | 112 B | 4 |
| `Open_1KiB` | 1.04 µs | 3.16 KiB | 4 |
| `Open_afterRotation` | 132 ns | 112 B | 4 |
| `Open_wrongPurpose` | 221 ns | 360 B | 9 |
| `IndexOf` | 266 ns | 656 B | 11 |
| `IndexMatches` | 273 ns | 656 B | 11 |

</details>

<details><summary><b>fault</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_NoPairs` | 15.9 ns | 80 B | 1 |
| `New_FourPairs` | 142 ns | 432 B | 5 |
| `Wrap_StdError` | 45.0 ns | 112 B | 2 |
| `Is_Code` | 9.64 ns | 0 B | 0 |
| `Is_Kind` | 9.79 ns | 0 B | 0 |
| `Is_Miss` | 12.5 ns | 0 B | 0 |
| `Error_FourPairs` | 255 ns | 269 B | 9 |
| `Error_Chain` | 113 ns | 269 B | 6 |

</details>

<details><summary><b>fieldmask</b> (7 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Keep_Flat/v1` | 217 ns | 400 B | 6 |
| `Keep_Flat/pkgs` | 78.1 ns | 0 B | 0 |
| `Keep_Nested/v1` | 623 ns | 1.42 KiB | 17 |
| `Keep_Nested/pkgs` | 181 ns | 0 B | 0 |
| `Keep_Parallel` | 33.1 ns | 0 B | 0 |
| `Parse` | 666 ns | 1.33 KiB | 21 |
| `Check` | 85.4 ns | 0 B | 0 |

</details>

<details><summary><b>httpserver/fiber</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 24.3 µs | 345 B | 9 |
| `Engine/GetJSON/Parallel` | 10.7 µs | 346 B | 9 |
| `Engine/PostJSON/Serial` | 29.3 µs | 2.70 KiB | 34 |
| `Engine/PostJSON/Parallel` | 11.3 µs | 2.71 KiB | 34 |
| `Engine/ErrorPath/Serial` | 23.9 µs | 296 B | 11 |
| `Engine/ErrorPath/Parallel` | 10.6 µs | 298 B | 11 |

</details>

<details><summary><b>httpserver/nethttp</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 30.3 µs | 2.76 KiB | 35 |
| `Engine/GetJSON/Parallel` | 12.6 µs | 2.77 KiB | 35 |
| `Engine/PostJSON/Serial` | 33.9 µs | 4.96 KiB | 64 |
| `Engine/PostJSON/Parallel` | 13.0 µs | 4.95 KiB | 64 |
| `Engine/ErrorPath/Serial` | 30.2 µs | 2.71 KiB | 36 |
| `Engine/ErrorPath/Parallel` | 12.0 µs | 2.72 KiB | 36 |

</details>

<details><summary><b>httpserver/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Engine/GetJSON/Serial` | 26.6 µs | 768 B | 18 |
| `Engine/GetJSON/Parallel` | 11.9 µs | 775 B | 18 |
| `Engine/PostJSON/Serial` | 33.0 µs | 4.21 KiB | 56 |
| `Engine/PostJSON/Parallel` | 14.0 µs | 4.23 KiB | 56 |
| `Engine/ErrorPath/Serial` | 27.7 µs | 1.47 KiB | 26 |
| `Engine/ErrorPath/Parallel` | 11.6 µs | 1.48 KiB | 26 |

</details>

<details><summary><b>ids</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `ParseList_1` | 30.6 ns | 8 B | 1 |
| `ParseList_10` | 350 ns | 408 B | 4 |
| `ParseList_100` | 3.17 µs | 3.16 KiB | 4 |
| `ParseList_1000` | 31.3 µs | 44.1 KiB | 6 |
| `ParseList_repeats` | 2.56 µs | 3.16 KiB | 4 |
| `ParseList_overCap` | 15.9 µs | 248 B | 5 |
| `ParseList_badItem` | 3.41 µs | 3.41 KiB | 9 |
| `Baseline_SplitParseInt_100` | 3.76 µs | 4.91 KiB | 5 |

</details>

<details><summary><b>kvstore/goredis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 67.4 µs | 364 B | 9 |
| `Get/valkey` | 67.9 µs | 364 B | 9 |
| `Set/redis` | 68.8 µs | 384 B | 12 |
| `Set/valkey` | 68.4 µs | 384 B | 12 |
| `SetIfAbsent/redis` | 71.4 µs | 455 B | 13 |
| `SetIfAbsent/valkey` | 75.4 µs | 455 B | 13 |
| `Increment/redis` | 71.5 µs | 415 B | 13 |
| `Increment/valkey` | 70.4 µs | 415 B | 13 |
| `GetParallel/redis` | 22.6 µs | 376 B | 9 |
| `GetParallel/valkey` | 22.4 µs | 376 B | 9 |
| `SetParallel/redis` | 23.1 µs | 396 B | 12 |
| `SetParallel/valkey` | 22.9 µs | 396 B | 12 |
| `SetIfAbsentParallel/redis` | 24.6 µs | 469 B | 14 |
| `SetIfAbsentParallel/valkey` | 24.4 µs | 469 B | 14 |
| `IncrementParallel/redis` | 23.4 µs | 429 B | 14 |
| `IncrementParallel/valkey` | 23.8 µs | 428 B | 14 |

</details>

<details><summary><b>kvstore/memory</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get` | 54.5 ns | 64 B | 1 |
| `Set` | 60.3 ns | 64 B | 1 |
| `SetIfAbsent` | 112 ns | 95 B | 2 |
| `Increment` | 90.0 ns | 8 B | 1 |
| `GetParallel` | 162 ns | 64 B | 1 |
| `SetParallel` | 189 ns | 64 B | 1 |
| `SetIfAbsentParallel` | 300 ns | 94 B | 2 |
| `IncrementParallel` | 228 ns | 8 B | 1 |

</details>

<details><summary><b>kvstore/redis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 67.1 µs | 144 B | 1 |
| `Get/valkey` | 67.1 µs | 219 B | 1 |
| `Set/redis` | 69.4 µs | 245 B | 2 |
| `Set/valkey` | 69.8 µs | 237 B | 2 |
| `SetIfAbsent/redis` | 82.6 µs | 309 B | 4 |
| `SetIfAbsent/valkey` | 81.6 µs | 329 B | 4 |
| `Increment/redis` | 73.9 µs | 186 B | 1 |
| `Increment/valkey` | 76.4 µs | 267 B | 1 |
| `GetParallel/redis` | 16.0 µs | 100 B | 1 |
| `GetParallel/valkey` | 16.1 µs | 101 B | 1 |
| `SetParallel/redis` | 16.9 µs | 114 B | 2 |
| `SetParallel/valkey` | 17.3 µs | 110 B | 2 |
| `SetIfAbsentParallel/redis` | 18.0 µs | 171 B | 4 |
| `SetIfAbsentParallel/valkey` | 17.0 µs | 170 B | 4 |
| `IncrementParallel/redis` | 18.4 µs | 49 B | 1 |
| `IncrementParallel/valkey` | 19.0 µs | 52 B | 1 |

</details>

<details><summary><b>kvstore/rueidis</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 75.4 µs | 218 B | 1 |
| `Get/valkey` | 68.0 µs | 218 B | 1 |
| `Set/redis` | 75.8 µs | 265 B | 2 |
| `Set/valkey` | 69.4 µs | 237 B | 2 |
| `SetIfAbsent/redis` | 71.1 µs | 288 B | 4 |
| `SetIfAbsent/valkey` | 67.1 µs | 291 B | 4 |
| `Increment/redis` | 68.6 µs | 168 B | 1 |
| `Increment/valkey` | 72.7 µs | 219 B | 1 |
| `GetParallel/redis` | 16.0 µs | 100 B | 1 |
| `GetParallel/valkey` | 15.6 µs | 102 B | 1 |
| `SetParallel/redis` | 15.6 µs | 106 B | 2 |
| `SetParallel/valkey` | 16.2 µs | 107 B | 2 |
| `SetIfAbsentParallel/redis` | 16.7 µs | 163 B | 4 |
| `SetIfAbsentParallel/valkey` | 18.0 µs | 161 B | 4 |
| `IncrementParallel/redis` | 16.8 µs | 46 B | 1 |
| `IncrementParallel/valkey` | 16.7 µs | 45 B | 1 |

</details>

<details><summary><b>kvstore/valkeygo</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Get/redis` | 72.3 µs | 241 B | 1 |
| `Get/valkey` | 65.9 µs | 217 B | 1 |
| `Set/redis` | 68.7 µs | 235 B | 2 |
| `Set/valkey` | 69.6 µs | 235 B | 2 |
| `SetIfAbsent/redis` | 82.9 µs | 299 B | 4 |
| `SetIfAbsent/valkey` | 70.4 µs | 372 B | 4 |
| `Increment/redis` | 77.0 µs | 183 B | 1 |
| `Increment/valkey` | 72.3 µs | 173 B | 1 |
| `GetParallel/redis` | 15.2 µs | 84 B | 1 |
| `GetParallel/valkey` | 15.3 µs | 100 B | 1 |
| `SetParallel/redis` | 15.8 µs | 108 B | 2 |
| `SetParallel/valkey` | 15.9 µs | 107 B | 2 |
| `SetIfAbsentParallel/redis` | 17.1 µs | 162 B | 4 |
| `SetIfAbsentParallel/valkey` | 19.0 µs | 175 B | 4 |
| `IncrementParallel/redis` | 20.1 µs | 51 B | 1 |
| `IncrementParallel/valkey` | 17.2 µs | 46 B | 1 |

</details>

<details><summary><b>logger</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `New_JSON` | 59.7 ns | 176 B | 4 |
| `New_Pretty` | 42.9 ns | 104 B | 3 |
| `Info_JSON` | 546 ns | 32 B | 2 |
| `Info_Pretty` | 421 ns | 288 B | 3 |
| `Info_Pretty_With` | 322 ns | 272 B | 2 |
| `Debug_Disabled` | 25.1 ns | 32 B | 2 |
| `Error_JSON_Fault` | 643 ns | 240 B | 1 |
| `Error_Pretty_Fault` | 774 ns | 500 B | 3 |

</details>

<details><summary><b>messaging</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Memory/Publish` | 976 ns | 746 B | 7 |
| `Memory/RoundTrip` | 1.38 µs | 688 B | 8 |
| `Memory/PublishParallel` | 821 ns | 876 B | 5 |
| `RabbitMQ/Publish` | 739 µs | 4.71 KiB | 115 |
| `RabbitMQ/RoundTrip` | 811 µs | 4.70 KiB | 116 |
| `RabbitMQ/PublishParallel` | 85.7 µs | 4.11 KiB | 97 |

</details>

<details><summary><b>notify</b> (13 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `SendEmail/none/small` | 223 µs | 26.0 KiB | 122 |
| `SendEmail/none/64KiB` | 1.07 ms | 436 KiB | 200 |
| `SendEmail/starttls/small` | 625 µs | 157 KiB | 983 |
| `SendEmail/starttls/64KiB` | 1.25 ms | 584 KiB | 1088 |
| `EmailValidate/small` | 104 ns | 0 B | 0 |
| `EmailValidate/limits` | 1.45 ms | 0 B | 0 |
| `TemplateValidate/small` | 70.0 ns | 0 B | 0 |
| `TemplateValidate/limits` | 309 µs | 3.41 KiB | 3 |
| `RecorderSendEmail` | 215 ns | 704 B | 3 |
| `RecorderSendEmail_parallel` | 336 ns | 704 B | 3 |
| `SendTemplate/1param` | 82.5 µs | 12.8 KiB | 123 |
| `SendTemplate/10params` | 69.5 µs | 13.6 KiB | 123 |
| `SendTemplate/parallel` | 29.4 µs | 13.1 KiB | 121 |

</details>

<details><summary><b>objectstore/awssdk</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.62 ms | 43.2 KiB | 536 |
| `S3/PutKnown/1KiB` | 1.72 ms | 39.3 KiB | 508 |
| `S3/Get/1KiB` | 292 µs | 32.2 KiB | 486 |
| `S3/PutUnknown/1MiB` | 8.32 ms | 2.23 MiB | 571 |
| `S3/PutKnown/1MiB` | 7.95 ms | 72.1 KiB | 509 |
| `S3/Get/1MiB` | 1.23 ms | 32.2 KiB | 486 |
| `S3/PutUnknown/32MiB` | 95.2 ms | 59.0 MiB | 3332 |
| `S3/PutKnown/32MiB` | 105 ms | 76.6 KiB | 520 |
| `S3/Get/32MiB` | 13.0 ms | 32.1 KiB | 485 |
| `S3/Stat` | 203 µs | 34.8 KiB | 467 |
| `S3/List100` | 3.80 ms | 251 KiB | 6041 |

</details>

<details><summary><b>objectstore/miniogo</b> (11 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3/PutUnknown/1KiB` | 1.58 ms | 99.0 KiB | 323 |
| `S3/PutKnown/1KiB` | 1.13 ms | 95.0 KiB | 316 |
| `S3/Get/1KiB` | 405 µs | 31.4 KiB | 406 |
| `S3/PutUnknown/1MiB` | 5.37 ms | 4.45 MiB | 1074 |
| `S3/PutKnown/1MiB` | 6.21 ms | 412 KiB | 1042 |
| `S3/Get/1MiB` | 1.58 ms | 33.0 KiB | 407 |
| `S3/PutUnknown/32MiB` | 72.8 ms | 52.0 MiB | 26292 |
| `S3/PutKnown/32MiB` | 66.7 ms | 20.0 MiB | 26252 |
| `S3/Get/32MiB` | 14.5 ms | 30.2 KiB | 404 |
| `S3/Stat` | 189 µs | 13.5 KiB | 185 |
| `S3/List100` | 4.80 ms | 489 KiB | 8601 |

</details>

<details><summary><b>objectstore/pkgs</b> (16 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `MemoryPut/1KiB` | 612 ns | 2.34 KiB | 9 |
| `MemoryPut/1MiB` | 121 µs | 2.12 MiB | 29 |
| `MemoryPut/32MiB` | 2.74 ms | 73.7 MiB | 38 |
| `MemoryGet/1KiB` | 84.0 ns | 96 B | 2 |
| `MemoryGet/1MiB` | 13.8 µs | 96 B | 2 |
| `MemoryGet/32MiB` | 558 µs | 100 B | 2 |
| `MemoryStat` | 29.5 ns | 0 B | 0 |
| `MemoryList100` | 3.59 µs | 96 B | 3 |
| `LocalPut/1KiB` | 7.95 ms | 33.1 KiB | 30 |
| `LocalPut/1MiB` | 9.10 ms | 33.1 KiB | 30 |
| `LocalPut/32MiB` | 46.9 ms | 33.1 KiB | 30 |
| `LocalGet/1KiB` | 22.1 µs | 1.21 KiB | 18 |
| `LocalGet/1MiB` | 96.3 µs | 1.21 KiB | 18 |
| `LocalGet/32MiB` | 3.06 ms | 1.26 KiB | 18 |
| `LocalStat` | 20.3 µs | 1.16 KiB | 17 |
| `LocalList100` | 140 µs | 18.6 KiB | 529 |

</details>

<details><summary><b>objectstore/s3driver</b> (8 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `S3Driver/Put/1KiB` | 1.33 ms | 130 KiB | 321 |
| `S3Driver/Put/1MiB` | 5.65 ms | 4.42 MiB | 1068 |
| `S3Driver/Put/32MiB` | 76.0 ms | 36.0 MiB | 26284 |
| `S3Driver/Get/1KiB` | 247 µs | 14.2 KiB | 195 |
| `S3Driver/Get/1MiB` | 922 µs | 16.4 KiB | 324 |
| `S3Driver/Get/32MiB` | 17.0 ms | 79.1 KiB | 4332 |
| `S3Driver/Stat` | 201 µs | 13.7 KiB | 187 |
| `S3Driver/List100` | 5.06 ms | 487 KiB | 8600 |

</details>

<details><summary><b>password</b> (10 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Hash` | 16.6 ms | 19.0 MiB | 33 |
| `Hash_rfc9106LowMemory` | 27.5 ms | 64.0 MiB | 84 |
| `Verify` | 17.7 ms | 19.0 MiB | 31 |
| `Verify_wrongPassword` | 17.2 ms | 19.0 MiB | 32 |
| `Verify_invalidHash` | 166 ns | 280 B | 6 |
| `NeedsRehash_current` | 189 ns | 312 B | 7 |
| `NeedsRehash_weaker` | 200 ns | 312 B | 7 |
| `Hash_parallelCap1` | 17.2 ms | 19.0 MiB | 33 |
| `Hash_parallelCap4` | 5.43 ms | 19.0 MiB | 33 |
| `Hash_parallelCap16` | 3.66 ms | 19.0 MiB | 33 |

</details>

<details><summary><b>permissions</b> (31 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Parse/15B` | 24.1 ns | 0 B | 0 |
| `Parse/25B` | 41.0 ns | 0 B | 0 |
| `Parse/127B` | 114 ns | 0 B | 0 |
| `Parse/refused` | 55.9 ns | 128 B | 3 |
| `ParseSet/10_grants` | 1.74 µs | 3.69 KiB | 38 |
| `ParseSet/10_grants_encoding_json_floor` | 1.97 µs | 2.20 KiB | 60 |
| `ParseSet/100_grants` | 14.9 µs | 35.8 KiB | 301 |
| `ParseSet/100_grants_encoding_json_floor` | 17.0 µs | 19.6 KiB | 513 |
| `ParseSet/1024_repeats` | 1.31 ms | 244 KiB | 6159 |
| `MarshalJSON` | 4.93 µs | 15.3 KiB | 22 |
| `Allows/unscoped_hit` | 5.57 ns | 0 B | 0 |
| `Allows/unscoped_miss` | 5.23 ns | 0 B | 0 |
| `Allows/all_hit` | 5.84 ns | 0 B | 0 |
| `Allows/limited_hit_through_all` | 5.99 ns | 0 B | 0 |
| `Allows/limited_hit_through_list` | 17.7 ns | 0 B | 0 |
| `Allows/limited_miss` | 17.4 ns | 0 B | 0 |
| `Allows/limited_miss_no_grant` | 8.31 ns | 0 B | 0 |
| `Can/hit` | 24.4 ns | 0 B | 0 |
| `Can/miss` | 25.9 ns | 0 B | 0 |
| `Can/limited` | 32.7 ns | 0 B | 0 |
| `Can/refused` | 4.88 ns | 0 B | 0 |
| `NewRequirement` | 55.5 ns | 24 B | 1 |
| `ParseCatalog` | 24.8 µs | 39.4 KiB | 1016 |
| `Coverage/none` | 47.0 ns | 0 B | 0 |
| `Coverage/some_of_10` | 79.1 ns | 160 B | 1 |
| `Coverage/all` | 44.9 ns | 0 B | 0 |
| `Admit/100_admitted` | 8.37 µs | 9.76 KiB | 15 |
| `Admit/10_refused` | 8.18 µs | 10.7 KiB | 19 |
| `NewSet/1024_distinct` | 28.4 µs | 123 KiB | 19 |
| `NewSet/1024_same` | 11.9 µs | 400 B | 2 |
| `NewSet/1024_merging` | 1.16 ms | 37.0 KiB | 14 |

</details>

<details><summary><b>postgres</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 129 µs | 960 B | 18 |
| `PointRead` | 82.9 µs | 1.92 KiB | 45 |
| `Select100` | 128 µs | 18.8 KiB | 810 |
| `UpdateVersioned` | 153 µs | 991 B | 17 |
| `InTx10Inserts` | 1.13 ms | 10.6 KiB | 209 |

</details>

<details><summary><b>snowflake/bwmarrin</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 18.4 ns | 0 B | 0 |
| `NextContended` | 79.7 ns | 0 B | 0 |
| `NextSaturated` | 244 ns | 0 B | 0 |
| `NextParallelSaturated` | 244 ns | 0 B | 0 |
| `Parse` | 20.1 ns | 0 B | 0 |
| `Format` | 17.2 ns | 24 B | 1 |

</details>

<details><summary><b>snowflake/pkgs</b> (6 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Next` | 21.1 ns | 0 B | 0 |
| `NextContended` | 83.1 ns | 0 B | 0 |
| `NextSaturated` | 245 ns | 0 B | 0 |
| `NextParallelSaturated` | 251 ns | 0 B | 0 |
| `Parse` | 25.6 ns | 0 B | 0 |
| `Format` | 17.7 ns | 24 B | 1 |

</details>

<details><summary><b>sqlite/mattn</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 7.32 µs | 399 B | 10 |
| `Driver/PointRead` | 2.41 µs | 831 B | 27 |
| `Driver/PointReadParallel` | 1.81 µs | 874 B | 29 |
| `Driver/Tx` | 19.7 µs | 2.19 KiB | 70 |
| `Driver/Open` | 248 µs | 4.05 KiB | 92 |

</details>

<details><summary><b>sqlite/modernc</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.88 µs | 255 B | 9 |
| `Driver/PointRead` | 3.33 µs | 647 B | 23 |
| `Driver/PointReadParallel` | 2.57 µs | 704 B | 24 |
| `Driver/Tx` | 24.8 µs | 1.69 KiB | 57 |
| `Driver/Open` | 283 µs | 8.53 KiB | 158 |

</details>

<details><summary><b>sqlite/ncruces</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Driver/Insert` | 8.63 µs | 463 B | 8 |
| `Driver/PointRead` | 3.00 µs | 727 B | 23 |
| `Driver/PointReadParallel` | 2.43 µs | 867 B | 26 |
| `Driver/Tx` | 22.9 µs | 2.04 KiB | 52 |
| `Driver/Open` | 285 µs | 31.9 KiB | 604 |

</details>

<details><summary><b>telemetry</b> (9 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Span_off` | 164 ns | 344 B | 6 |
| `Span_sampledOut` | 330 ns | 568 B | 8 |
| `Span_sampledIn` | 821 ns | 2.44 KiB | 16 |
| `Span_sampledInParallel` | 356 ns | 1.83 KiB | 11 |
| `SpanErr_sampledIn` | 1.14 µs | 3.25 KiB | 31 |
| `CounterAdd_off` | 9.84 ns | 16 B | 1 |
| `CounterAdd_on` | 78.8 ns | 16 B | 1 |
| `Propagator_extract` | 93.5 ns | 128 B | 2 |
| `Propagator_inject` | 59.4 ns | 64 B | 1 |

</details>

<details><summary><b>turso</b> (5 benchmarks)</summary>

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Insert` | 19.2 µs | 2.06 KiB | 68 |
| `PointRead` | 20.0 µs | 3.99 KiB | 169 |
| `Select100` | 328 µs | 124 KiB | 5887 |
| `UpdateVersioned` | 24.5 µs | 2.13 KiB | 67 |
| `InTx10Inserts` | 141 µs | 22.1 KiB | 740 |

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
