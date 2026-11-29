# fault: design

Status: approved by the founder, 2026-11-29.

## Intent

Every error that leaves a G3deon function is a fault: identified by a number a client can rely on,
never by its text. `fault` is the first package of `pkgs` because every other one returns faults.
Its contract comes from G3deon's errors guide (`g3deon-architecture`, `references/errors.md`); this
document fixes the details the guide leaves open. Written from scratch (`CLAUDE.md`).

**Goals:** one way to declare, return, inspect and log an error; numbers that never change meaning.
**Non-goals:** HTTP statuses and the JSON answer (`httpserver` maps a kind to a status); stack traces;
translations (clients show their own text per number).
**Anti-goals:** a client seeing a failure's module code, context or cause; a second way to do the same
thing (sentinels, custom error types).

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| A `Code` value (number, kind, message) declared with `Define`; one unexported error type | Codes compare with `==`, carry their kind; the error type cannot be built by hand | **Chosen** (the guide's API) |
| Codes as `int` constants and a kind table | Constants, but every lookup goes through a table and a code can be used undeclared | Rejected: a code must carry its kind |
| An exported `*Error` struct | Callers could build or mutate faults without `New`/`Wrap` | Rejected: two ways to make a fault |

## The API

Module `go.g3deon.com/pkgs/fault`, standard library only.

### Codes and kinds

```go
type Code struct{ /* number, kind, message: unexported, comparable */ }

func (c Code) Number() int      // 10801; a kind's own number (1–13); 0 for the zero Code
func (c Code) Kind() Code       // the common kind; a kind is its own kind
func (c Code) Message() string  // short English for developers
func (c Code) Expected() bool   // the caller caused it (from the kind)
func (c Code) String() string   // "10801 Order not found"

func Define(number int, kind Code, message string) Code
```

The thirteen kinds are package variables (`var`, since a `Code` is a struct):

| Var | Number | Message | Expected |
|---|---|---|---|
| `NotFound` | 1 | Not found | yes |
| `InvalidArgument` | 2 | Invalid argument | yes |
| `AlreadyExists` | 3 | Already exists | yes |
| `Unauthenticated` | 4 | Unauthenticated | yes |
| `PermissionDenied` | 5 | Permission denied | yes |
| `FailedPrecondition` | 6 | Failed precondition | yes |
| `ResourceExhausted` | 7 | Resource exhausted | yes |
| `Canceled` | 8 | Canceled | yes |
| `DeadlineExceeded` | 9 | Deadline exceeded | no |
| `Unavailable` | 10 | Unavailable | no |
| `Unimplemented` | 11 | Unimplemented | no |
| `Internal` | 12 | Internal server error | no |
| `Aborted` | 13 | Aborted | yes |

`Define` panics, at program start, when the number is not `MMMEE` (outside `10000`–`99999`, or
ending in `00`), when `kind` is not one of the thirteen, when the message is empty, or when the
number was already defined in this program (a number is never reused; the registry is safe for
concurrent `Define`).

### Making faults

```go
func New(code Code, args ...any) error
func Wrap(err error, code Code, args ...any) error   // Wrap(nil, ...) is nil

type Fields map[string]string     // field → problem; an error, so it can be wrapped
type Metadata map[string]string   // public, for the client to act on
```

- `args` are slog-style context pairs (`"orderID", id`) or `slog.Attr` values, read as `log/slog`
  reads them. A key that is not a string, or a key without a value, is kept under `!BADKEY`.
- `code`, `message`, `metadata` and `cause` are the fault's own keys in its log group, so a pair with one
  of them as its key is kept as `!code`, `!message`... (in `Error()` and in logs): nothing is lost and
  the fault's number is never hidden. A `Metadata` value anywhere in `args` is the
  fault's metadata, not a pair; several are merged, later keys winning.
- Validation: `fault.Wrap(fault.Fields{"items": "At least one item"}, ErrInvalidOrder)`.
- The zero `Code` given to `New` or `Wrap` is taken as `Internal`, so a bug never builds a fault
  without a kind.
- `New` and `Wrap` copy the `Metadata` they get, and `Wrap` copies a `Fields` given directly as the
  cause; `MetadataOf` and `FieldsOf` return copies.
- `Wrap` of a `Fields` with no entries (empty or nil) is nil, as `Wrap(nil, ...)` is: validation
  collects into `fault.Fields{}` and returns `fault.Wrap(f, ErrInvalidX)` without checking `len(f)`.
- `Error()` is `<number> <message>`, then ` <key>=<value>` per pair, then `: <cause>` when it wraps
  one: `10803 Cannot publish an order event op=BrokerPublisher.Publish: dial tcp: refused`.
  Metadata is not in the text. `Unwrap()` returns the cause.
- `Fields.Error()` is its pairs sorted by key, `items: At least one item; name: Required`.

### Inspecting faults

```go
func Is(err error, code Code) bool   // any fault in the chain has code; a kind matches its module codes
func CodeOf(err error) Code          // the outermost fault's code; Internal for a plain error; zero for nil
func Expected(err error) bool        // CodeOf(err).Expected()
func FieldsOf(err error) Fields      // the first Fields in the chain, a copy; nil if none
func MetadataOf(err error) Metadata  // the outermost fault's metadata, a copy; nil if none
```

The chain is walked through `Unwrap() error` and `Unwrap() []error`, so faults inside `errors.Join`
and `fmt.Errorf("%w")` are found. `Is` only matches faults: `Is(plainErr, Internal)` is false, even
though `CodeOf(plainErr)` is `Internal`.

### Logging

A fault implements `slog.LogValuer`, so `slog.Any("err", err)` logs a group: `code` (the number),
`message`, each context pair, `metadata` (a group, when there is any) and `cause` (a wrapped fault's
own group, or a plain error's text). Keys are camelCase as given.

## Files

```text
fault/go.mod        module go.g3deon.com/pkgs/fault, go 1.26.0
fault/doc.go        the package's doc comment
fault/code.go       Code, the kinds, Define and its registry
fault/fault.go      the error type, New, Wrap, Error, Unwrap, context pairs
fault/details.go    Fields, Metadata
fault/inspect.go    Is, CodeOf, Expected, FieldsOf, MetadataOf, the chain walk
fault/log_value.go  LogValue
tests/units/fault/  its own module (package fault_test): code_test.go, fault_test.go,
                    inspect_test.go, log_value_test.go, example_test.go
docs/ERRORS.md      the kinds and the module registry of pkgs
docs/README.md      the index of docs
```

`fault` defines no codes of its own, so it takes no module number.

## Calls made by the lead engineer

The kinds' messages; `Is` matching only faults; the zero `Code` taken as `Internal`; `!BADKEY` for bad
pairs; metadata merged and copied; the `Error()` text; `Fields.Error()` sorted; `Define` refusing a
number already defined.

## Left to the builder

Internal names, the walk's implementation, test names beyond those the plan gives.
