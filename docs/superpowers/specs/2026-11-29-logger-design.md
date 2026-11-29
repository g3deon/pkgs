# logger: design

Status: approved by the founder, 2026-11-29.

## Intent

Every G3deon program logs through one injected `*slog.Logger`, built once in `cmd/<program>` from
two settings: a level and a format. Machines read JSON (test and production); a person reads one
colored line per record (development). `logger` builds that logger and nothing more: what a line
says (event names `<service>.<useCase>.<state>`, camelCase keys, no personal data, log once) is the
caller's discipline, set by G3deon's guide (`g3deon-architecture`, `references/config-and-logging.md`).
Written from scratch on `log/slog` alone (`CLAUDE.md`).

**Goals:** `logger.New(os.Stdout, cfg.Log)` gives the program's logger; a fault logged as
`"error", err` reads well in both formats (its `slog.LogValuer` group: `code`, `message`, context,
`metadata`, `cause`); durations read `16ms` in both formats, as the guide asks; the `trace` level the
guide names exists.
**Non-goals:** where logs go (the caller passes an `io.Writer`, normally `os.Stdout`); log rotation,
sampling, files; changing the level while running; the fx event logger and the OpenTelemetry bridge
(future opt-in modules, below).
**Anti-goals:** a global or default logger (`slog.SetDefault`, a package-level logger); a second way
to carry the correlation ID; a dependency outside the standard library and `fault`.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| `slog.JSONHandler` for machines and our own small pretty handler for a person, both behind `New` | One handler to write and test (`testing/slogtest` checks it); full control of the line | **Recommended** |
| `slog.JSONHandler` and `slog.TextHandler` (logfmt) | No handler of our own, but no color, and `time=... level=... msg=...` is noisy for a person | Rejected: the format a person reads is the point of `pretty` |
| A third-party pretty handler (tint, zerolog's console writer) | Less code; a dependency in every G3deon program for cosmetics | Rejected: the package table names `log/slog` only, and a core module wraps nothing else |

## The API

Module `go.g3deon.com/pkgs/logger`; standard library and `go.g3deon.com/pkgs/fault`.

```go
// Config is the logger's section of a program's configuration; config fills it.
type Config struct {
	Level  string `env:"LOG_LEVEL" yaml:"level" default:"info" options:"trace,debug,info,warn,error"`
	Format string `env:"LOG_FORMAT" yaml:"format" default:"json" options:"json,pretty"`
}

// LevelTrace is below slog.LevelDebug: fx container events (the guide's "trace").
const LevelTrace = slog.Level(-8)

// New builds the program's logger writing to w.
func New(w io.Writer, cfg Config) (*slog.Logger, error)

var (
	ErrUnknownLevel  = fault.Define(90201, fault.InvalidArgument, "Unknown log level")
	ErrUnknownFormat = fault.Define(90202, fault.InvalidArgument, "Unknown log format")
)
```

- **Level:** `trace`, `debug`, `info`, `warn`, `error`, case-insensitive, surrounding spaces ignored;
  empty is `info`. Anything else: `fault.New(ErrUnknownLevel, "level", cfg.Level)`.
- **Format:** `json` or `pretty`, the same way; empty is `json`. Anything else:
  `fault.New(ErrUnknownFormat, "format", cfg.Format)`. The zero `Config` is therefore a working
  `info`/`json` logger, so tests and small tools need no settings.
- The `Config` tags follow the guide (`env`, `yaml`, `default`, `options`); `logger` does not read
  them, `config` does. Neither setting is a secret.

### `json`

`slog.NewJSONHandler(w, opts)` with the level and a `ReplaceAttr` for two rules (`pretty` applies
the same two itself):

- a `time.Duration` value, at any depth (inside groups and a fault's context), becomes its
  `String()`: `"took":"16ms"` instead of slog's nanoseconds;
- the top-level `level` of a `LevelTrace` record is `"TRACE"` instead of slog's `"DEBUG-4"`.

Keys stay slog's (`time`, `level`, `msg`); the level is slog's upper case (`"INFO"`). A fault logged as
`"error", err` is a nested object; a plain error is its text.

### `pretty`

One line per record, written with a single `Write` under a mutex shared by every logger derived with
`With`/`WithGroup`, so concurrent records never interleave:

```text
<time> <level> <message> <key>=<value> ...
09:05:07.012 INFO  orders.createOrder.completed correlationID=c-1 orderID=42 took=16ms
09:05:07.013 WARN  http.request.failed correlationID=c-2 error.code=10801 error.message="Order not found" error.orderID=42
```

- **time:** local `15:04:05.000`, dim (`\x1b[2m`); left out, with its space, when the record's time
  is zero (as slog's handlers do).
- **level:** the name padded to five (`TRACE`, `DEBUG`, `INFO `, `WARN `, `ERROR`; a level between
  names prints slog's `INFO+2`), colored: trace gray `\x1b[90m`, debug blue `\x1b[34m`, info green
  `\x1b[32m`, warn yellow `\x1b[33m`, error red `\x1b[31m` (by the highest name at or below it).
- **message:** bold (`\x1b[1m`).
- **attributes:** key cyan (`\x1b[36m`), then `=` and the value uncolored. Groups (a fault's, a
  `slog.Group`, `WithGroup`) flatten to dotted keys (`error.cause.code`); an empty group prints
  nothing; a group with an empty key is inlined; an empty attribute is skipped.
- **values:** strings as they are; numbers and bools by `strconv`; a duration by `String()`; a time
  as RFC 3339 with nanoseconds; an error by `Error()`; anything else by `fmt.Sprint`. Every
  `LogValuer` is resolved first.
- **quoting:** a message or value is written with `strconv.Quote` when it is empty or holds a space,
  `=`, `"`, or any rune that is not printable (newline, tab, `ESC`). So a value can never break the
  line in two or inject color codes.
- Every color code is followed by a reset (`\x1b[0m`). Color is always on: `pretty` exists for a
  person at a terminal, and a program that pipes its logs uses `json`.

## The correlation ID: not in `logger`

The guide fixes how a correlation ID travels: generated at the entry point (`httpserver` per
request, a consumer from the message headers), passed **explicitly in the use case input**, logged
as `"correlationID", input.CorrelationID`; "nothing reads it from a global". A context helper
(`logger.WithCorrelationID(ctx, id)`) and a handler that adds it would be a second way to carry the
same value, and the worse one: a use case's log line would depend on what some caller put in a
context, the input would stop being the contract, and the anti-goal "two ways to do one thing"
would hold in the package every other one imports. So `logger` has no correlation ID; `httpserver`
owns `CorrelationID(c)`.

What does ride on the context is the trace: the guide's `...Context` calls exist so records under a
span carry `traceID`/`spanID`. That comes from `logger/otellogger` (below), a handler that wraps
these two and reads the span from `ctx`; both handlers here ignore `ctx`, so nothing is lost when it
is added.

## Future opt-in modules (not in the first release)

Atta uses neither fx nor OpenTelemetry, so neither is built now. Each will be its own module, so
`logger` never pulls in fx or OpenTelemetry:

- `logger/fxlogger` (`go.g3deon.com/pkgs/logger/fxlogger`): an `fxevent.Logger` on a `*slog.Logger`,
  logging fx's container events at `logger.LevelTrace` (the guide's levels table).
- `logger/otellogger` (`go.g3deon.com/pkgs/logger/otellogger`): a `slog.Handler` wrapper that adds
  `traceID`/`spanID` from the span in `ctx`, and, if `telemetry` exports logs over OTLP, the bridge to
  its logger provider.

## Fault codes

Module `902` (free in the registry; `logger` takes it).

| Code | Var | Kind | Message | Context |
|---|---|---|---|---|
| `90201` | `ErrUnknownLevel` | `InvalidArgument` | Unknown log level | `level` |
| `90202` | `ErrUnknownFormat` | `InvalidArgument` | Unknown log format | `format` |

## Files

```text
logger/go.mod                 module go.g3deon.com/pkgs/logger, go 1.26.0; requires fault v0.0.0, replace ../fault
logger/doc.go                 the package's doc comment
logger/logger.go              Config, New, the level and format parsing
logger/faults.go              ErrUnknownLevel, ErrUnknownFormat (module 902)
logger/level.go               LevelTrace, the level names, the JSON ReplaceAttr (durations, TRACE)
logger/pretty_handler.go      the pretty handler (unexported; New is the only way to get it)
tests/units/logger/           its own module (package logger_test): logger_test.go, json_test.go,
                              pretty_handler_test.go, pretty_derived_test.go, pretty_parse_test.go
                              (a parser so slogtest reads the pretty line), example_test.go
docs/ERRORS.md                the 902 row and its two codes
```

## Calls made by the lead engineer

- `New(w, cfg)` takes the writer as an argument, not a setting.
- The `Config` tags' syntax (`options` comma-separated, `default`) is a guess at what `autoenv` and
  `config` will parse; it follows whatever they settle. `New` accepts any case, whatever `options`
  matching `config` chooses.
- Unknown level or format is a fault from `New`, not a fallback: a typo in `LOG_LEVEL` stops startup,
  as the guide wants of every invalid setting (and `config`'s `options` tag catches it earlier).
- Empty level means `info` and empty format `json`, so the zero `Config` works; values are
  case-insensitive.
- Codes `90201`/`90202` of kind `InvalidArgument`; module `902`.
- `LevelTrace = -8` and the name `TRACE`, built now (one constant) so `fxlogger` and `LOG_LEVEL=trace`
  need nothing new later.
- Durations as `String()` in JSON too (the guide's "Durations log as `16ms`").
- JSON keeps slog's keys and upper-case levels; no renaming to `message`/`severity`.
- The pretty line's layout, colors, dotted group keys and quoting rule; color always on, no terminal
  detection and no `NO_COLOR` (it would mean `os.Getenv` or a third setting).
- No redaction handler: the guide forbids logging personal data at the call site; a key blacklist
  would hide the mistake rather than prevent it.
- No source location (`AddSource`), no exported pretty handler, no `Discard()` helper
  (`slog.New(slog.DiscardHandler)` is standard).
- The correlation ID stays out of `logger` (above).

## Questions for the founder

None that change what gets built. The calls above are the ones worth a look, the always-on color
first.
