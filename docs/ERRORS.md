# Error codes

Every error of `pkgs` is a `fault` code. A published code is never renumbered or reused.

Clients get codes, not texts: an error answer carries the code (and `fields` and `metadata` when there
are any). The frontend owns every text a person reads and maps each code to it, which is what makes it
i18n. A `Message` is for developers: logs, `err.Error()` and, in development only,
`httpserver.Config.DebugErrors`, which adds `message` (and `debug`, for an unexpected fault) to the answer.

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
| `917` | `ids` | | `918` | `permissions` |
| `919` | `approvals` | | | |

A package not in the table takes the next free number (`920` onward) when it is designed.

## Codes

Each package lists its codes here when it is designed.

### 901 httpserver

| Code | Var | Kind | Message | Details |
|---|---|---|---|---|
| `90101` | `ErrRouteNotFound` | `NotFound` | Route not found | pairs `method`, `path` (≤ 256 bytes) |
| `90102` | `ErrInvalidBody` | `InvalidArgument` | The request body is invalid | `Fields` as in the httpserver design, "Bodies" (`docs/superpowers/specs/2026-11-29-httpserver-design.md`); metadata `maxBytes` when too large; pair `field` (≤ 64 bytes) for an unknown field |
| `90103` | `ErrInvalidParameter` | `InvalidArgument` | A request parameter is invalid | `Fields{<parameter>: "Required" \| "Too long" \| "Not an integer"}` |
| `90104` | `ErrUnauthenticated` | `Unauthenticated` | Authentication required | |
| `90105` | `ErrPermissionDenied` | `PermissionDenied` | Permission denied | pair `permission` |
| `90106` | `ErrCrossOrigin` | `PermissionDenied` | Cross-origin request refused | pair `origin` (≤ 256 bytes) |
| `90107` | `ErrNotReady` | `Unavailable` | The service is not ready | pair `check`; wraps the check's error |
| `90108` | `ErrPanic` | `Internal` | A handler panicked | pairs `panic`, `stack` |
| `90109` | `ErrEncoding` | `Internal` | A value cannot be encoded or decoded as JSON | pair `type`; wraps the `encoding/json` error |
| `90110` | `ErrInvalidConfig` | `InvalidArgument` | Invalid HTTP server setting | pairs `setting`, `reason` |
| `90111` | `ErrListen` | `Internal` | Cannot listen on the address | pair `address`; wraps |
| `90112` | `ErrShutdownTimeout` | `DeadlineExceeded` | The server did not stop in time | pair `timeout` (the bound waited), or `reason` when the context had already ended |
| `90113` | `ErrAlreadyAnswered` | `Internal` | The request is already answered | |

`90101`-`90106` reach clients as they are; `90107`-`90109` reach them as `10` or `12` (as themselves with
`DebugErrors` on, as every code that reaches a client as its kind); `90110`-`90112`
are startup and shutdown errors that never reach a client; `90113` is a handler bug (a second answer to one request) and reaches clients as `12`.

### 902 logger

| Code | Var | Kind | Message | Context |
|---|---|---|---|---|
| `90201` | `ErrUnknownLevel` | `InvalidArgument` | Unknown log level | `level` |
| `90202` | `ErrUnknownFormat` | `InvalidArgument` | Unknown log format | `format` |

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

The engines (`database/sqlite`, `database/postgres`, `database/turso`, `database/libsql`) share module 904 and define no codes of their own. An `ErrOpen` of `database/postgres` (with `database`) and `database/libsql` that follows a refused or failed connection names `host`, with its port for libsql, never the URL, a password or a token; `database/libsql` names a fixed `reason` for a URL it refuses. On `database/libsql` a trigger's `RAISE(ABORT, ...)` is `ErrQuery` unless its message imitates SQLite's own, which is classified as SQLite's (the server gives no extended result code).

### 905 snowflake

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90501` | `ErrInvalidID` | `InvalidArgument` | Invalid ID | `reason`: `Empty`, `Not a decimal number`, `Out of range`; never the text given |
| `90502` | `ErrInvalidNode` | `InvalidArgument` | Invalid Snowflake node | `node`, `max` |
| `90503` | `ErrClock` | `Internal` | The clock is outside the ID range | `now`, `from`, `until` (RFC 3339, UTC) |

`90501` reaches clients as it is; `90502` and `90503` stop startup (`90503` is also `Next`'s panic
value past July 2080).

### 906 password

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90601` | `ErrInvalidConfig` | `InvalidArgument` | Invalid password hashing setting | `setting` (`Memory`, `Iterations`, `MaxConcurrent`), `reason`: `above the maximum`, `below the minimum`, `below the minimum for the threads`; never the value |
| `90602` | `ErrPasswordTooLong` | `InvalidArgument` | The password is too long | `maxBytes` |
| `90603` | `ErrMismatch` | `Unauthenticated` | The password does not match | |
| `90604` | `ErrInvalidHash` | `Internal` | The stored password hash is invalid | `reason`: `Malformed hash`, `Too long`, `Not Argon2id`, `Unsupported version`, `Malformed parameters`, `Parameter out of range`, `Malformed salt`, `Malformed key`, `Salt length out of range`, `Key length out of range`; never the text |
| `90605` | `ErrCanceled` | `Canceled` | Password hashing was canceled | wraps the context's error |
| `90606` | `ErrTimeout` | `DeadlineExceeded` | Password hashing timed out | wraps the context's error |

`90602` and `90603` can come from a client and reach it as they are; the rest are the program's. No pair or text holds the password, a stored hash or a setting's value. A zero setting, including an explicit 0 in the environment or the YAML file, takes its default, so it is never refused.

### 907 telemetry

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90701` | `ErrInvalidConfig` | `InvalidArgument` | Invalid telemetry setting | `setting` (`Endpoint`, `Headers`, `SampleRatio`, `Service.Name`), `reason` |
| `90702` | `ErrFlushTimeout` | `DeadlineExceeded` | Telemetry did not flush in time | `operation` (`flush`, `shutdown`) |
| `90703` | `ErrShutdown` | `Internal` | Telemetry did not flush or stop cleanly | `operation`; wraps the providers' errors |

No pair or text holds a setting's value: a header, or the endpoint.

### 908 messaging

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90801` | `ErrInvalidConfig` | `InvalidArgument` | Invalid messaging setting | `setting` (`Concurrency`, `HandlerTimeout`, `RetryDelays`, `URL`, `Exchange`), `reason`; never the value |
| `90802` | `ErrInvalidMessage` | `InvalidArgument` | The message is invalid | `field` (`ID`, `Topic`, `Body`, `Headers`), `reason` |
| `90803` | `ErrInvalidSubscription` | `InvalidArgument` | The subscription is invalid | `field` (`Queue`, `Topics`, `Handler`, `RetryDelays`), `reason` (`already subscribed` for a queue subscribed twice on one broker) |
| `90804` | `ErrClosed` | `FailedPrecondition` | The broker is closed | `op` (`publish`, `subscribe`) |
| `90805` | `ErrCanceled` | `Canceled` | The messaging call was canceled | `op` (`open`, `publish`, `subscribe`, `wait`), `reason` when waiting for the broker; wraps the context's error |
| `90806` | `ErrTimeout` | `DeadlineExceeded` | The messaging call timed out | `op` (as `90805`), `reason` when waiting for the broker; wraps the context's error |
| `90807` | `ErrUnavailable` | `Unavailable` | The message broker is unavailable | `host`, `vhost`; wraps a network error, or a fixed reason for a refused handshake |
| `90808` | `ErrPublish` | `Internal` | The broker refused the message | `topic`, `reason` (`nacked`, `access refused`, `refused by the broker`) |
| `90809` | `ErrTopology` | `Internal` | Cannot declare the broker topology | `exchange` or `queue`; wraps a fixed reason (`topology conflict`, `access refused`, `not found`, `refused by the broker`) |
| `90810` | `ErrPanic` | `Internal` | A message handler panicked | `panic`, `stack` |
| `90811` | `ErrHandlerTimeout` | `DeadlineExceeded` | A message handler ran out of time | `timeout`; wraps the handler's error |
| `90812` | `ErrDecode` | `InvalidArgument` | The message body cannot be decoded | `topic`, `type`, `reason` (`Malformed JSON`, `Wrong type`), `field` (wrong type on json v1 only; none on json v2, Go 1.27's default) |
| `90813` | `ErrShutdownTimeout` | `DeadlineExceeded` | Handlers did not finish before the shutdown deadline | `inFlight`; wraps the context's error |

None of them reaches a client: a use case wraps a failed `Publish` in its own error (events.md). `90810`
to `90812` are never returned by a call: they are what a handler's failure is logged as, and their number
is a dead letter's `x-messaging-error`. `90801` to `90803` are the program's bugs or a bad setting. No pair
or text holds a URL, a credential, a body, a header value or a setting's value.

`messaging/rabbitmq` shares module 908 and defines no codes of its own.

### 909 encryption

| Code | Var | Kind | Message | Context |
|---|---|---|---|---|
| `90901` | `ErrInvalidKey` | `InvalidArgument` | Invalid encryption key | `entry` (keyring only), `reason` |
| `90902` | `ErrMalformed` | `Internal` | The sealed value is malformed | `purpose`, `reason` |
| `90903` | `ErrUnknownKey` | `Internal` | The sealed value names an unknown key | `keyID`, `purpose` |
| `90904` | `ErrOpen` | `Internal` | Cannot open the sealed value | `keyID`, `purpose` |

### 910 kvstore

Pairs never hold a key, a value, the URL, a user name or a password. `op` is one of `get`, `set`,
`setIfAbsent`, `increment`, `delete`, `open`; `reply` is only an error code from a closed list, and `ERR`
for any other (a reply's text can repeat a command's arguments).

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91001` | `ErrInvalidArgument` | `InvalidArgument` | Invalid key-value store argument | `op`, `reason`: `Empty key`, `Key too long`, `Value too large`, `TTL not positive` |
| `91002` | `ErrNotCounter` | `FailedPrecondition` | The value is not a counter | `op`, `reason`: `Not an integer`, `Overflow` |
| `91003` | `ErrClosed` | `FailedPrecondition` | The key-value store is closed | `op` |
| `91004` | `ErrCanceled` | `Canceled` | The key-value store call was canceled | `op`; wraps the context's error |
| `91005` | `ErrTimeout` | `DeadlineExceeded` | The key-value store did not answer in time | `op`; wraps the context's error |
| `91006` | `ErrUnavailable` | `Unavailable` | The key-value store is unavailable | `op`, `host` (open only), `reply`, or wraps the network error |
| `91007` | `ErrCommand` | `Internal` | A key-value store command failed | `op`, `reply` |
| `91008` | `ErrInvalidConfig` | `InvalidArgument` | Invalid key-value store setting | `setting` (`URL`), `reason`: `Empty`, `Invalid URL` |

`91001` can come from a client's input (a key built from a header) and reaches it as it is; the rest
are the program's. `kvstore/memory` returns `91001`–`91005`, the driver `kvstore/redis` any of them.

### 911 config

Pairs never hold a setting's value, a scalar's text, a key that is not valid, a keyring or a
plaintext. A file path is named (`path`, `from`), even when `CONFIG_DIR`'s text is part of it; the
values of `APP_ENV` and `CONFIG_DIR` themselves never are. `key` is the dotted path from the file's
root (`database.url`), `field` the Go path (`Database.URL`). `autoenv`'s faults (`915xx`) are
returned as they are, not wrapped in a `911` code.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91101` | `ErrInvalidCall` | `Internal` | Invalid call to config | `service`, `section`, or `option` (`WithKeysVariable`, given an empty name), or `field` and `reason` for a `config.Stage` field `Load` would not set or one with a tag |
| `91102` | `ErrStage` | `InvalidArgument` | APP_ENV does not name a stage | `variable` (`APP_ENV`), `options` (`development,test,production`) |
| `91103` | `ErrNoConfigDir` | `FailedPrecondition` | No configuration directory for the service | `service`, `from` (the working directory: the one the search started from, or the one `WithWorkingDir` gave when it cannot be made absolute; absent when the process's own cannot be read). The working directory is resolved only when `CONFIG_DIR` is relative or empty; when it cannot be, the fault wraps the `os` error |
| `91104` | `ErrMissingFile` | `FailedPrecondition` | The stage's settings file is missing | `path` |
| `91105` | `ErrUnreadableFile` | `Internal` | Cannot read the stage's settings file | `path`; wraps the `os` error |
| `91106` | `ErrInvalidFile` | `InvalidArgument` | The stage's settings file is invalid | `path`, `reason`, `key` (when known), `line` (when known) |
| `91107` | `ErrInvalidKeys` | `InvalidArgument` | The configuration keyring is invalid | `variable`; wraps encryption's `90901` |
| `91108` | `ErrKeysInFile` | `InvalidArgument` | The configuration keyring is in a file | `variable`, `path` (the `.env`) |
| `91109` | `ErrNoKeys` | `InvalidArgument` | A sealed setting needs the configuration keyring | `variable`, `key`, `line` |
| `91110` | `ErrOpen` | `InvalidArgument` | Cannot open a sealed setting | `path`, `key`, `line`; wraps `90902`, `90903` or `90904` |
| `91111` | `ErrSealedOutsideFile` | `InvalidArgument` | A sealed value came from outside the stage's file | `field` |

### 912 notify

To be filled.

### 914 objectstore

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91401` | `ErrInvalidKey` | `InvalidArgument` | Invalid object key | `argument` (`key` or `prefix`), `reason`: the first rule broken, in this order `Empty`, `Too long`, `Invalid UTF-8`, `Control character`, `Backslash`, `Leading slash`, `Trailing slash`, `Empty segment`, `Dot segment`, `Segment too long`; a driver adds `Segment too long for a directory` (`local`) and `Refused by the store` (`s3`); never the key |
| `91402` | `ErrInvalidContentType` | `InvalidArgument` | Invalid content type | `reason`: `Too long`, `Not printable ASCII`, `Not a media type`; never the value |
| `91403` | `ErrNotFound` | `NotFound` | Object not found | `key` |
| `91404` | `ErrKeyConflict` | `FailedPrecondition` | The key is a parent or a child of another key | `key` (`memory` and `local`; `s3` does not check) |
| `91405` | `ErrBodyRead` | `InvalidArgument` | Cannot read the content to store | `key`; wraps the reader's error |
| `91406` | `ErrCanceled` | `Canceled` | The object store call was canceled | `op`, `key` or `prefix`; wraps the context's error |
| `91407` | `ErrTimeout` | `DeadlineExceeded` | The object store call timed out | `op`, `key` or `prefix`; wraps the context's error |
| `91408` | `ErrUnavailable` | `Unavailable` | The object store is unavailable | `op`, `key` or `prefix`; `errorCode` and `status` when the server answered (`s3`); wraps |
| `91409` | `ErrAccessDenied` | `Internal` | The object store refused access | `op`, `key` or `prefix`; `errorCode` and `status` when the server answered (`s3`); wraps |
| `91410` | `ErrStorage` | `Internal` | Object store failure | `op`, `key` or `prefix`; `reason` (`local`: `Not an object file`, `Corrupt object file`, `Closed`) or `errorCode` and `status` when the server answered (`s3`); wraps |
| `91411` | `ErrInvalidConfig` | `InvalidArgument` | Invalid object store setting | `setting` (the Go field's name: `Root`, `Endpoint`, `Region`, `Bucket`, `AccessKeyID`, `SecretAccessKey`, `PartSizeMiB`, `Concurrency`), `reason`: `Empty`, `Not a URL`, `Not http or https`, `Has credentials`, `Has a path`, `Not a region`, `Not a bucket name`, `Too long`, `Not printable ASCII`, `Sealed text`, `below the minimum`, `above the maximum`, `Part size times concurrency above 256 MiB`; never the value |
| `91412` | `ErrOpen` | `Internal` | Cannot open the object store | `local`: `root`, `reason` (`Does not exist`, `Not a directory`, `Not writable`, `Temporary directory is not a directory`; absent for any other failure); `s3`: `bucket`, `host`; wraps the cause |

`op` is `Put`, `Get`, `Stat`, `Delete`, `List`, `Read` (a failed `Read` of the reader `Get` returned) or
`Open` (the failures inside `ErrOpen`, which name neither `key` nor `prefix`). `key` names what a call
on one object was about and `prefix` what a `List` was about. A valid key appears in pairs because
debugging needs it, so a key never holds personal data: use IDs. A key or prefix that fails validation
never appears, nor does a refused content type.

The `s3` pair is named `errorCode`, not `code`, because `fault` reserves `code` (with `message`,
`metadata` and `cause`) for its own number and would store the pair as `!code`. It is the server's code,
and absent when the answer had none or was not an S3 error document (the cause is then a fixed text,
never the body, which a proxy's page may fill with request headers). The answer to a `HEAD` request
(`Stat`, and `Open`'s check of the bucket) has no body, so it carries `status` and no `errorCode`, its
cause is a fixed text (a `Stat`'s 404 included, whose fault is `ErrNotFound` with the fixed cause), and
it is mapped by status alone. `host` of `ErrOpen` is the endpoint's host (and port) only.

`91401`-`91405` can come from a client's input and may reach it as they are. `91406` and `91407` come
from the caller's own context. `91411` and `91412` stop startup and never reach a client. `91408`,
`91409` and `91410` are the program's and reach clients as `Unavailable` (10) or `Internal` (12).
`ErrAccessDenied` is `Internal` on purpose: refused credentials are the program's misconfiguration,
never a client's 403.

What never appears in a pair, an error's text or a log line: a secret (`SecretAccessKey`), the access
key ID, object contents, a content type that was refused, a key or prefix that was refused, a
setting's value.

One call picks its fault in this order: its arguments (the key or prefix, then the content type), then
the context (`ErrCanceled` or `ErrTimeout`, wrapping the context's own error), then, in a `Put`, the
body (`ErrBodyRead`, wrapping the reader's error), and only then the store's own faults.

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

| Number | Var | Kind | Message |
|---|---|---|---|
| `91601` | `ErrInvalidMask` | `InvalidArgument` | The field mask is invalid |
| `91602` | `ErrNotStruct` | `Internal` | The value is not a struct or a pointer to one |
| `91603` | `ErrUnsupportedType` | `Internal` | The struct type cannot be masked |

- `91601` carries `Fields` keyed by path (`"Malformed path"`, `"Unknown field"`) and is sent to clients. Context pair `type` (the struct's type, as `reflect.Type.String` gives it) from `Check` and `Keep`; `New` and `Parse` give none, since they know no type.
- `91602` is a bug (the program passed something that is not a struct) and is never sent. Context pair `type` (`%T` of the value, `<nil>` for nil).
- `91603` is a bug (a struct type with a field `fieldmask` cannot name) and is never sent. Context pairs `type` (the struct's type) and `field` (the Go name of the field). Three causes: an embedded struct, or pointer to one, with no `json` name; an unexported embedded struct, or pointer to one, even with a `json` name; or a second field whose name is already taken by another field of the struct (`field` names the second).

### 917 ids

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91701` | `ErrInvalidList` | `InvalidArgument` | Invalid ID list | `reason`: `Empty`, `Empty item`, `Not a decimal number`, `Out of range`; `index` (zero-based among the items as written; not with `Empty`); never the text given |
| `91702` | `ErrTooManyIDs` | `InvalidArgument` | Too many IDs | `count` (items as written, repeats included), `max` |

Both codes reach clients as they are.

### 918 permissions

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91801` | `ErrInvalidPermission` | `InvalidArgument` | Invalid permission | `reason`: `Empty`, `Too long`, `Invalid character`, `No service`, `Too many colons`, `Too few segments`, `Too many segments`, `Empty segment`, `Segment too long`, `Segment must start with a letter`, `Reserved word`; `grant` (zero-based) inside a set; never the text |
| `91802` | `ErrInvalidGrant` | `InvalidArgument` | Invalid grant | `permission` (absent for `Zero grant`), `reason`: `Resources not allowed`, `No resources`, `Too many resources`, `Invalid resource`, `Zero grant`, `Own cannot be denied` (a denial of the scope `own`); `resourceIndex` (with `Invalid resource`); `grant` (zero-based) inside a set; never a resource |
| `91803` | `ErrInvalidSet` | `InvalidArgument` | Invalid permission set | `reason`: `Too large`, `Malformed JSON`, `Too many grants` |
| `91804` | `ErrInvalidRequirement` | `InvalidArgument` | Invalid permission requirement | `permission`, `reason`: `Resource without a scope`, `Resource with scope all`, `Scope needs a resource`, `Invalid resource`; a text that is not a permission is `91801` |
| `91805` | `ErrInvalidCatalog` | `InvalidArgument` | Invalid permission catalog | `field` (`service`, `permissions`, `name`, `description`, `scopes`; absent for `Too large`, `Malformed JSON` and `Zero catalog`), `index` (the permission's, when there is one), `reason`, `name` (once the name is valid); `reason`: `Too large`, `Malformed JSON`, `Zero catalog` (a zero `Catalog`'s `Check`, `CheckSet` or `Admit`, with no other pair), `Empty segment`, `Invalid character`, `Segment too long`, `Segment must start with a letter`, `Reserved word` (`all` as the service, or as a name's domain or action; as a scope it is allowed), `No permissions`, `Too many permissions`, `Empty`, `Too long`, `Not domain.action`, `Repeated name`, `Control character`, `Too many scopes` (over 32 scopes in one permission), `Repeated scope` |
| `91806` | `ErrNotInCatalog` | `InvalidArgument` | The permission is not in the catalog | `permission`, `reason`: `Other service`, `Unknown permission`, `Scope not allowed`, `Scope required`, `Scope not admitted` |

A permission text is named in a pair only once it parsed, since it is then a catalog word and not
personal data; a refused text, a resource ID and a description never appear. All six are the
caller's to fix and none is a program's fault at runtime except through a wrong constant. A denial
that `Catalog.Check` refuses is `91806` with the reasons a grant gets; a bad value of the key `deny`
is `Malformed JSON`. A refusal by `Allows` is not a fault: `Allows` is a bool, and the HTTP edge
answers a false with `httpserver`'s `90105`. The reasons are also the strings
`permissions/vectors.json` pins, so another implementation refuses with the same words.
`Catalog.Admit` reports a refused grant as text (the permission and one of `91806`'s reasons) and returns
only `91805` with `Zero catalog`.

### 919 approvals

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91901` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`json`, `receipt`, `statement`, `webauthn`), `reason` (a closed list, see `approvals/doc.go` and `jcs/doc.go`: `Noncharacter` among the reader's, `Zero hash` for an `argsHash` or `evidenceHash` of 32 zero bytes, and `Invalid factors`, `Factors disagree`, `Suite and factors disagree` for a second factor's members); never a piece of the input |
| `91902` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91903` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` (`deployment`, `host`, `proposal`, `capability`, `jobVersion`, `argsHash`, `evidenceHash`, `factors`, `nonce`, `issuedAt`, `expiresAt`; the last three only when the caller set them in `Expected`); only for a receipt whose signature has verified |
| `91904` | `ErrExpired` | `PermissionDenied` | The approval has expired | |
| `91905` | `ErrNotYetValid` | `PermissionDenied` | The approval is not valid yet | |
| `91906` | `ErrTTLTooLong` | `PermissionDenied` | The approval's lifetime is too long | (none: the maximum is a setting, and a setting's value never goes in a fault) |
| `91907` | `ErrUnknownKey` | `PermissionDenied` | The approval key is not trusted | (none: the key ID of a receipt for an unknown key is the sender's text, never one the manifest published) |
| `91908` | `ErrKeyRevoked` | `PermissionDenied` | The approval key is revoked | `keyId` |
| `91909` | `ErrKeyNotAllowed` | `PermissionDenied` | The key may not sign this | `keyId`, `use` |
| `91910` | `ErrAssertion` | `PermissionDenied` | The passkey assertion is invalid | `check` (`clientData`, `type`, `challenge`, `origin`, `topOrigin`, `crossOrigin`, `authenticatorData`, `rpIdHash`, `userPresent`, `userVerified`, `attestedData`, `backupState`, `extensions`) |
| `91911` | `ErrSignature` | `PermissionDenied` | The approval signature is invalid | `keyId` (from `Verify`; `webauthn` alone does not know it) |
| `91912` | `ErrReplay` | `PermissionDenied` | The approval was already used | none; never returned by this package: the caller's record of consumed nonces returns it |
| `91913` | `ErrCounter` | `PermissionDenied` | The passkey's signature counter did not increase | |
| `91914` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason` (a closed list, see `approvals/doc.go`; `Approve and admin`, `Uses changed` and `Invalid issue time` are the newest), `version` (when read: never for the envelope's reasons, `Genesis digest mismatch` or a refusal of `Next`'s signatures, which come before the body is read) |
| `91915` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting` (`Deployment`, `RPID`, `Origins`, `GenesisDigest`, `MaxTTL`, `ClockSkew`, `MaxManifestAge`), `reason` (`Required`, `Invalid`, `Not a lowercase DNS name`, `Single label`, `Too many`, `Invalid origin`, `Negative`, `Below the minimum`, `Above the maximum`); never the value |
| `91916` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` (among them `want.Evidence`, `want.Factors`, `want.Nonce`, `want.IssuedAt` and `want.ExpiresAt` for a binding with some of the three set, `Statement.ArgsHash`, `Statement.EvidenceHash`, `Statement.Factors`, `trust` and `m` for a manifest opened by a verifier of another genesis, `deployment` for a name `ReviewGenesis` refuses by `Config.Deployment`'s rule, and `m` for a `Manifest` no `Verifier` opened); `reason` (`Array target`, `Map key not a string`, `Map key decoder`, `Promoted decoder`, `Inexact number target`, `String option target`, `Number target`, `Tag name`, `Tag option`, `Streaming decoder`, `Unexported embed tag`, `Unexported embed pointer`, `Decoder panic`) from `jcs.Decode` for a target it cannot read faithfully |
| `91917` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not acceptable JSON | `reason` (the strict reader's list, see `jcs/doc.go`; `Null` from `ArgsHash`, `jcs.CanonicalizeArgs` and `jcs.Decode`; `Not decodable` and `Name not exact` from `jcs.Decode`) |
| `91918` | `ErrManifestStale` | `FailedPrecondition` | The trusted key manifest is too old or dated in the future | `reason` (`Too old`, `Issued in the future`), `version` (the head's); never the setting or the age |
| `91919` | `ErrFactor` | `PermissionDenied` | A second factor of the approval is not proven | `type` (`otp`); never the caller's error, a proof or a code |

No pair holds a signature, a public key, a challenge, a nonce, arguments, evidence, a factor's proof
or a setting's value; a key ID is named only when the manifest lists it (never for `ErrUnknownKey`).
`jcs` returns `91901` (`part=json`) and `91917`; `webauthn` returns `91910`, `91911` and `91916`;
`fault.Is` matches either package's name for a code. `91903` to `91909`, `91911`, `91913` and `91919`
reach a client as `PermissionDenied`; the app decides what to show. `91918` is the deployment's state,
not the sender's: Host alerts its operators on it (it is also what `Verifier.CheckFresh` returns ahead
of time) and tells the person that approvals are paused.
