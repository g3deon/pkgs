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

To be filled.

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

Pairs never hold a setting's value. `field` is the Go path (`HTTP.Port`), `key` the document path
(`http.port`), `source` one of `environment`, `variables`, `document`, `default`.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91501` | `ErrInvalidTarget` | `Internal` | The target is not a pointer to a struct | `type` |
| `91502` | `ErrUnsupportedType` | `Internal` | A field's type cannot be loaded | `field`, `type` (`variable` instead of `type`, for two fields on one variable; `key` instead, for two on one key) |
| `91503` | `ErrMissing` | `InvalidArgument` | A required setting is missing | `variable`, `key`, `field` |
| `91504` | `ErrInvalidValue` | `InvalidArgument` | A setting's value does not parse as its type | `variable`, `key`, `field`, `source`, `type` (only `key` and `source`, for a `map[any]any` with a non-string key) |
| `91505` | `ErrNotAnOption` | `InvalidArgument` | A setting's value is not one of its options | `variable`, `key`, `field`, `source`, `options` |
| `91506` | `ErrUnknownKey` | `InvalidArgument` | A document key is not read by any field | `key` |
| `91507` | `ErrUnreadableFile` | `Internal` | Cannot read the variables file | `path`; wraps the `os` error |
| `91508` | `ErrInvalidFile` | `InvalidArgument` | A line of the variables file is not a variable | `path`, `line` |

### 916 fieldmask

To be filled.
