# Error codes

Every error of `pkgs` is a `fault` code. A published code is never renumbered or reused.

## The `MMMEE` rule

A code has five digits: a three-digit module and a two-digit error, so `10801` is error `01` of
module `108`. The error part goes from `01` to `99`; `00` is not an error. G3deon gives modules
`100`-`899` to a project's services and `900`-`999` to shared libraries, which is what `pkgs` owns.

## Common kinds

Every code has one of thirteen kinds, in the style of gRPC. A kind says who caused the failure
(`Expected`: the caller did) and is what the edge maps to a status. A kind is its own code, with a
number from `1` to `89` (`1`-`13` are used today; new kinds take the next free one).

| Number | Var | Message | Expected |
|---|---|---|---|
| 1 | `NotFound` | Not found | yes |
| 2 | `InvalidArgument` | Invalid argument | yes |
| 3 | `AlreadyExists` | Already exists | yes |
| 4 | `Unauthenticated` | Unauthenticated | yes |
| 5 | `PermissionDenied` | Permission denied | yes |
| 6 | `FailedPrecondition` | Failed precondition | yes |
| 7 | `ResourceExhausted` | Resource exhausted | yes |
| 8 | `Canceled` | Canceled | yes |
| 9 | `DeadlineExceeded` | Deadline exceeded | no |
| 10 | `Unavailable` | Unavailable | no |
| 11 | `Unimplemented` | Unimplemented | no |
| 12 | `Internal` | Internal server error | no |
| 13 | `Aborted` | Aborted | yes |

Kind numbers `90`-`99` are reserved for clients (a browser or an app naming its own failures) and are
never sent by a server.

## Modules

| Module | Package | | Module | Package |
|---|---|---|---|---|
| `901` | `httpserver` | | `909` | `encryption` |
| `903` | `currency` | | `910` | `kvstore` |
| `904` | `database` (and its engines) | | `911` | `config` |
| `905` | `snowflake` | | `912` | `notify` |
| `906` | `password` | | `913` | retired (prima's `didit`; never reused) |
| `907` | `telemetry` | | `914` | `objectstore` |
| `908` | `messaging` | | `915` | `autoenv` |
| `902` | `logger` | | `916` | `fieldmask` |

A package not in the table takes the next free number (`917` onward) when it is designed.

## Codes

Each package lists its codes here when it is designed.

### 901 httpserver

To be filled.

### 902 logger

To be filled.

### 903 currency

To be filled.

### 904 database

| Code | Var | Kind | Message |
|---|---|---|---|
| `90401` | `ErrNotFound` | `NotFound` | Record not found |
| `90402` | `ErrUniqueViolation` | `AlreadyExists` | Record already exists |
| `90403` | `ErrForeignKeyViolation` | `FailedPrecondition` | A related record is missing or still in use |
| `90404` | `ErrConflict` | `Aborted` | The record changed since it was read |
| `90405` | `ErrTimeout` | `DeadlineExceeded` | The database did not answer in time |
| `90406` | `ErrCanceled` | `Canceled` | The database call was canceled |
| `90407` | `ErrUnavailable` | `Unavailable` | The database is unavailable |
| `90408` | `ErrQuery` | `Internal` | Database query failed |
| `90409` | `ErrOpen` | `Internal` | Cannot open the database |
| `90410` | `ErrMigrationFiles` | `InvalidArgument` | The migration files are invalid |
| `90411` | `ErrMigrationChanged` | `FailedPrecondition` | An applied migration was changed or removed |
| `90412` | `ErrMigrate` | `Internal` | A migration failed |

The engines (`database/sqlite`, `database/postgres`, `database/turso`) share module 904 and define no codes of their own.

### 905 snowflake

To be filled.

### 906 password

To be filled.

### 907 telemetry

To be filled.

### 908 messaging

To be filled.

### 909 encryption

To be filled.

### 910 kvstore

To be filled.

### 911 config

To be filled.

### 912 notify

To be filled.

### 914 objectstore

To be filled.

### 915 autoenv

To be filled.

### 916 fieldmask

To be filled.
