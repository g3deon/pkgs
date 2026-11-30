# telemetry: design

Status: approved by the founder, 2026-11-30, with the lead engineer's pick on every question (below).

## Intent

A G3deon program sends traces, metrics and logs to an OpenTelemetry collector, and its code adds a
span in two lines. G3deon's guide (`g3deon-architecture`, `references/config-and-logging.md`,
Observability, and `references/errors.md`) fixes the shape: `telemetry` builds the three providers
once in the composition root; `OTEL_ENABLED=false`, the default, makes them no-ops, so code never
checks; code receives the providers by injection; `tracer.Start(ctx, "orders.createOrder", "orderID",
id)` and `return span.Err(err)`, which records `fault.code`/`fault.kind` and marks the span failed only
for an unexpected error; a collector that is down never stops the program
(`telemetry.export.failed`). `telemetry` is that, on the OpenTelemetry Go SDK. It is the
OpenTelemetry module itself, so it wraps the SDK in its core; the architecture's opt-in rule applies to
other packages' bridges to it (non-goals).

**Goals:** `telemetry.New(cfg.Telemetry, service, log)` gives the three providers over OTLP, or
no-ops when off; turning it off or on is a setting, never code; a span helper that keeps instrumented
code to `Start`/`defer End`/`return span.Err(err)`; an export failure is one log line per outage on
the injected logger, never a panic, a block or a line per batch; `Shutdown` flushes within its
context.
**Non-goals:** the bridges into other packages, each a future opt-in module of its own:
`logger/otellogger` (a `slog.Handler` that adds `traceID`/`spanID` and sends records to
`LoggerProvider`), `httpserver/otelhttpserver` (a server span per request, `traceparent`, request
duration), `database/oteldatabase`, `messaging`'s handler wrapper, and `telemetry/fxtelemetry` (fx
wiring). Metric helpers (question 3). Prometheus pull, stdout exporters, gRPC transport, profiles.
**Anti-goals:** setting OpenTelemetry's globals (`otel.SetTracerProvider`, the global error handler,
the global propagator); a second way to configure (the SDK's `OTEL_*` variables never override a
`Config` setting); a header value or endpoint credential in a log line or an error; an export that
blocks the program or a test that needs Docker.

## Approaches

Measured on 2026-11-30 with throwaway modules (`go mod tidy`, then `go list -deps`, `go build`):

| Build | Modules linked | `go.sum` lines | Binary |
|---|---|---|---|
| API only (`otel`, `trace`, `metric`, `noop`) | 8 | 23 | 5.7 MB |
| SDK + OTLP/HTTP, traces and metrics | 24 | 63 | 17.0 MB |
| SDK + OTLP/gRPC, traces and metrics | 24 | 63 | 17.0 MB |
| SDK + OTLP/HTTP, traces, metrics and logs | 26 | 69 | 17.0 MB |

OTLP/HTTP links `google.golang.org/grpc` too (the OTLP protobuf packages import it), so the transports
cost the same; logs add two modules.

| Approach | Trade-off | Outcome |
|---|---|---|
| One module: `Config` → three SDK providers over OTLP/HTTP, wrapped exporters that log failures, and the span helper | One import for a program; a future bridge that wants `span.Err`'s rule inherits 26 modules, but every program using a bridge already has them through its root | **Recommended** |
| Two modules: `telemetry` (the span helper on the API alone, 8 modules) and `telemetry/otlp` (the SDK setup) | Bridges and libraries stay at 8 modules; two imports and two tags for every program, for a saving no program sees | Rejected: the saving lands only on `pkgs`' own bridge modules |
| Contrib's `autoexport`: the SDK configured by `OTEL_*` variables alone | No settings code; reads the environment past `config` (the guide's "nothing else calls `os.Getenv`"), and pulls both transports, Prometheus and the stdout exporters | Rejected |

**One transport, OTLP/HTTP with protobuf** (port 4318), over gRPC: the same modules (above); it is the
protocol the OpenTelemetry specification recommends as the default; it passes through any HTTP proxy,
load balancer or ingress, and a SaaS collector takes it with a header; no long-lived connection to
manage. A collector that only speaks gRPC is the collector's to fix (its `otlp` receiver takes both).

There is one candidate library (OpenTelemetry), so there is no benchmark.

## The API

Module `go.g3deon.com/pkgs/telemetry`; `fault` and OpenTelemetry Go, versions checked 2026-11-30:
`go.opentelemetry.io/otel`, `otel/trace`, `otel/metric`, `otel/log`, `otel/sdk`, `otel/sdk/metric`,
`otel/sdk/log`, `otel/exporters/otlp/otlptrace/otlptracehttp`,
`otel/exporters/otlp/otlpmetric/otlpmetrichttp`, all `v1.47.0`, and
`otel/exporters/otlp/otlplog/otlploghttp` `v0.23.0` (the logs exporter is not yet `v1`). None needs
cgo (`CGO_ENABLED=0 go build` of the set passes).

```go
// Config is the telemetry section of a program's configuration; config fills it.
type Config struct {
	Enabled     bool    `env:"OTEL_ENABLED" yaml:"enabled" default:"false"`
	Endpoint    string  `env:"OTEL_EXPORTER_OTLP_ENDPOINT" yaml:"endpoint" default:"http://localhost:4318"`
	Headers     string  `env:"OTEL_EXPORTER_OTLP_HEADERS"` // secret: env only
	SampleRatio float64 `env:"OTEL_TRACES_SAMPLE_RATIO" yaml:"sampleRatio" default:"1"`
}

// Service names the program on everything it sends (the OpenTelemetry resource).
type Service struct {
	Name        string // service.name, required: "api"
	Version     string // service.version, optional: the build's version
	Environment string // deployment.environment.name, optional: the stage (APP_ENV)
}

// New validates cfg and service and builds the providers: OTLP/HTTP when cfg.Enabled, no-ops
// otherwise. It does no I/O. A nil logger panics (a program error, found at start).
func New(cfg Config, service Service, logger *slog.Logger) (*Telemetry, error)

type Telemetry struct{ /* unexported */ } // safe for concurrent use

func (t *Telemetry) TracerProvider() trace.TracerProvider
func (t *Telemetry) MeterProvider() metric.MeterProvider
func (t *Telemetry) LoggerProvider() log.LoggerProvider
func (t *Telemetry) ForceFlush(ctx context.Context) error // exports what is pending, now
func (t *Telemetry) Shutdown(ctx context.Context) error   // flushes and stops; later calls return nil

// Propagator reads and writes W3C traceparent/tracestate, for bridges and outgoing calls.
func Propagator() propagation.TextMapPropagator

// Tracer starts spans in one instrumentation scope ("orders", "database"). The zero Tracer, and one
// built on a nil provider, starts no-op spans, so a test that does not look at spans passes nil.
type Tracer struct{ /* unexported */ }
func NewTracer(provider trace.TracerProvider, scope string) Tracer
func (t Tracer) Start(ctx context.Context, name string, args ...any) (context.Context, Span)

// Span is one operation. The zero Span is a no-op.
type Span struct{ /* unexported */ }
func (s Span) Set(args ...any)      // adds attributes known after Start
func (s Span) Err(err error) error  // records err as below and returns it unchanged
func (s Span) End()
```

### Settings

- **Off** (`Enabled` false, the zero `Config`): the providers are OpenTelemetry's `noop` packages; no
  goroutine, no connection; `ForceFlush` and `Shutdown` return nil. A span started under a remote
  parent still carries the parent's context, so `traceparent` passes through a service that is off.
  Tests and local development leave `OTEL_ENABLED` unset; a stage turns it on with `enabled: true` in
  its file or `OTEL_ENABLED=true`. No code changes.
- `Config` is validated whether on or off, so a typo fails in development before production turns it
  on. Every failure is `ErrInvalidConfig` with pairs `setting` and `reason`, never the value:
  - `Endpoint`: empty means `http://localhost:4318`; otherwise an absolute `http` or `https` URL with a
    host, no user info (reason `credentials belong in headers`), no query or fragment, and `https`
    when `Headers` is set and the host is not loopback (`localhost`, `127.0.0.0/8`, `::1`; reason
    `headers need https`), so a token never crosses a network in clear (question 4). A path is a
    prefix: `https://otlp.example.com/otlp` sends to `/otlp/v1/traces`, `/otlp/v1/metrics`,
    `/otlp/v1/logs`.
  - `Headers`: OpenTelemetry's format, `key=value` pairs separated by commas, spaces around each
    trimmed, values percent-decoded (`Authorization=Basic%20abc`). An entry without `=`, a key that is
    not an HTTP token (the curl form `Authorization: Basic x` reads as one), a bad escape or a decoded
    value with a control character other than tab is refused with reason `entry <n> is not key=value`
    (1-based), never its text.
  - `SampleRatio`: from 0 to 1, NaN refused. It is the share of new traces kept; a trace whose
    parent was sampled is always kept (parent-based), so a trace is never cut in the middle. `0` keeps
    no new trace (the zero `Config` is off anyway).
  - `Service.Name` empty: `setting` `Service.Name`, reason `required`.
- **Resource:** `service.name`, and `service.version` and `deployment.environment.name` when given;
  no schema URL, so it merges with any resource the SDK adds.
- **Exporters:** gzip, a 10 s timeout per request, the SDK's retry (429, 502, 503, 504 retried with
  backoff for up to a minute; a refused connection or any other status fails at once: read in the
v1.47.0 sources, and measured for 503, 500 and a refused connection). Spans
  and log records go through the SDK's batch processors (5 s / 1 s, queues that drop when full, never
  block); metrics through a periodic reader (60 s, cumulative).
- **The SDK's `OTEL_*` variables:** every option `telemetry` sets is passed explicitly and wins over
  the variable (checked in the v1.47.0 sources: the exporters, the sampler, the processors apply the
  environment first and options after). The ones it does not set still tune the SDK
  (`OTEL_BSP_*`, `OTEL_BLRP_*`, `OTEL_METRIC_EXPORT_INTERVAL`, `OTEL_EXPORTER_OTLP_CERTIFICATE`,
  `OTEL_RESOURCE_ATTRIBUTES` adds attributes but never replaces the three above). The SDK reads them
  itself; `telemetry` reads no variable. `OTEL_SDK_DISABLED` is not read by the Go SDK (grep of
  v1.47.0), so only `Enabled` turns telemetry off.

### Export failures

Each signal's exporter is wrapped. A failed export is logged, then reported to the SDK as done, so
OpenTelemetry's global error handler (which prints to stderr) never sees it and nothing is logged
twice. Per signal (`traces`, `metrics`, `logs`):

- the first failure after a success (or at start) logs `telemetry.export.failed` at warn with
  `signal` and `error`; the failures after it log nothing;
- the first success after failures logs `telemetry.export.recovered` at info with `signal` and
  `failures` (how many exports failed in between).

So a collector down for an hour costs two lines per signal. The error text is the exporter's up to the
collector's answer: it names the operation, the URL and the status; the response body is cut out
(`(response body omitted)`), because a gateway may reflect the request's headers into it, and the
request's headers are never in the text. The batches of a failed export are lost; the program never
waits for the collector, except in `ForceFlush` and `Shutdown`, which wait at most for their context.

`New` logs `telemetry.started` at info with `endpoint` and `sampleRatio` when on, and
`telemetry.disabled` at debug when off. `Shutdown` logs `telemetry.stopped` at info once.

### Flush and shutdown

`ForceFlush` and `Shutdown` act on the three providers and return:

- nil when every provider finished (an export that failed is the log line above, not an error);
- `ErrFlushTimeout` (pair `operation`: `flush` or `shutdown`) when `ctx` ended first; a 503 that is
  being retried keeps a flush waiting until then (measured);
- `ErrShutdown` wrapping the providers' other errors (joined), pair `operation`. The one a program
  causes: an observable instrument whose callback returns an error makes the metric provider's flush
  and shutdown return it (measured), and that collection is not exported. During the periodic
  collection the same error goes to OpenTelemetry's global error handler (stderr), since no export
  is attempted for the wrapper to see.

`Shutdown` runs once; a later call returns nil, and so does `ForceFlush` after it (the SDK's metric
reader would answer an error); spans, metrics and records made after it are dropped. A program
calls it last, on a fresh context with its own timeout:

```go
defer func() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tel.Shutdown(ctx); err != nil {
		log.Warn("telemetry.shutdownFailed", "error", err)
	}
}()
```

### Spans

- `Start` makes an internal span named `name` (an operation in the guide's camelCase,
  `orders.createOrder`) with `args` as attributes at start, so a sampler sees them.
- `args` are read as `log/slog` reads them: a `slog.Attr`, or a string key followed by its value; a
  value left without a key is kept under `!BADKEY`. A value becomes an attribute by its `slog.Value`
  kind: string, bool, int64 and float64 as they are; uint64 as int64 when it fits, else its decimal
  text; a duration as its text (`16ms`, as in logs); a time as RFC 3339 with nanoseconds; a
  `LogValuer` resolved first; a group flattened to dotted keys (`order.id`); an error as its
  `Error()`; a `[]string` as a string slice; anything else by `fmt.Sprint`. One rule for a log line
  and a span.
- `Err(nil)` is nil and changes nothing. Otherwise, with `code := fault.CodeOf(err)`:
  - attributes `fault.code` = `code.Number()` and `fault.kind` = `code.Kind().Number()` (ints: a plain
    error is `12`/`12`);
  - when `code.Expected()` is false: an exception event (`RecordError`) and status `Error` with the
    code's `Message()` as description;
  - when it is true (the caller's doing: not found, invalid argument...): nothing more, the span stays
    unset, so an error rate counts only the system's failures.
  `Err` does not end the span; `defer span.End()` does.
- `domain` and `application` never import `telemetry` (the guide). A use case that needs its own span
  declares a port in its `domain` and `internal/app` adapts a `telemetry.Tracer` to it; most need none,
  since the HTTP span and the database spans of future bridges surround them.

```go
tracer := telemetry.NewTracer(tel.TracerProvider(), "orders")

func (r *OrderRepository) Save(ctx context.Context, o domain.Order) error {
	ctx, span := r.tracer.Start(ctx, "orders.saveOrder", "orderID", o.ID)
	defer span.End()
	if err := r.db.Exec(ctx, insertOrder, o.ID, o.Total); err != nil {
		return span.Err(err)
	}
	return nil
}
```

## Fault codes

Module `907`.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90701` | `ErrInvalidConfig` | `InvalidArgument` | Invalid telemetry setting | `setting` (`Endpoint`, `Headers`, `SampleRatio`, `Service.Name`), `reason` |
| `90702` | `ErrFlushTimeout` | `DeadlineExceeded` | Telemetry did not flush in time | `operation` (`flush`, `shutdown`) |
| `90703` | `ErrShutdown` | `Internal` | Telemetry did not flush or stop cleanly | `operation`; wraps the providers' errors |

No pair or error text holds a setting's value: not a header, not the endpoint (so not its user info).

## Files

```text
telemetry/go.mod              module go.g3deon.com/pkgs/telemetry, go 1.26.0; fault v0.0.0 (replace ../fault) and the ten OTel modules above
telemetry/doc.go              the package doc and the usage block of tests/units/telemetry/example_test.go
telemetry/faults.go           the three codes
telemetry/config.go           Config, Service, validation, the endpoint's URLs, header parsing
telemetry/telemetry.go        New, Telemetry, its providers, ForceFlush, Shutdown, Propagator
telemetry/exporters.go        the three exporter wrappers and the per-signal failure state
telemetry/tracer.go           Tracer, Span
telemetry/attributes.go       args → attribute.KeyValue
tests/units/telemetry/        own module (package telemetry_test): collector_test.go (an in-process
                              OTLP/HTTP collector on httptest that decodes gzip protobuf), config_test.go,
                              telemetry_test.go, exporters_test.go, tracer_test.go, attributes_test.go,
                              example_test.go
```

The collector in the tests is in-process, so `just check` needs no Docker and no cgo, and the
`justfile` does not change. No integration module: the in-process collector speaks the same protocol.

## Shared changes

One, landed by the controller on `main` before the branch is cut:

- `docs/ERRORS.md`: replace the body of `### 907 telemetry` ("To be filled.") with:

  ```markdown
  | Code | Var | Kind | Message | Pairs |
  |---|---|---|---|---|
  | `90701` | `ErrInvalidConfig` | `InvalidArgument` | Invalid telemetry setting | `setting` (`Endpoint`, `Headers`, `SampleRatio`, `Service.Name`), `reason` |
  | `90702` | `ErrFlushTimeout` | `DeadlineExceeded` | Telemetry did not flush in time | `operation` (`flush`, `shutdown`) |
  | `90703` | `ErrShutdown` | `Internal` | Telemetry did not flush or stop cleanly | `operation`; wraps the providers' errors |

  No pair or text holds a setting's value: a header, or the endpoint.
  ```

## Calls made by the lead engineer

- One module wrapping the SDK, OTLP/HTTP with protobuf only (Approaches), gzip, the SDK's retry.
- No OpenTelemetry globals are set (the guide's "never a global"); a third-party library takes the
  providers through its own option (`WithTracerProvider`).
- Export failures logged once per outage and once on recovery, by wrapping the exporters, instead of
  OpenTelemetry's global error handler; the export is then reported to the SDK as done.
- `Config`'s variables reuse OpenTelemetry's names where the meaning is the same
  (`OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_HEADERS`); `OTEL_ENABLED` is the guide's;
  `OTEL_TRACES_SAMPLE_RATIO` is ours (OpenTelemetry's sampler takes two variables).
- `Headers` is a secret (env only), parsed by `telemetry` and never echoed.
- `Service` is passed in code, not read from settings: the name is the program's, the version the
  build's.
- Settings validated even when off; endpoint user info refused; `http://` refused only with headers to
  a host that is not loopback (question 4).
- `New` takes no context: the HTTP exporters dial nothing at creation.
- Parent-based ratio sampling; no other sampler.
- `Propagator` is W3C trace context only, no baggage: baggage carries whatever a caller puts in it
  to every service downstream, which is how personal data leaks into headers.
- The span helper's attribute rule is `slog`'s, so `Start` reads like a log call.
- `fault.kind` is the kind's number (`fault` has no kind names; a number is also what the wire and
  `ERRORS.md` use).
- Expected faults get no exception event and no error status.
- Zero `Tracer` and zero `Span` are no-ops.
- No benchmark (one candidate); the logs exporter at `v0.23.0` is accepted (question 1).

## Questions for the founder

1. **Logs over OTLP now?** (a) Now: `LoggerProvider` and the `v0.23.0` logs exporter (two more
   modules), ready for `otellogger`; (b) later, with `otellogger`, so `telemetry` is traces and metrics
   until then; (c) never: logs stay JSON on stdout (the platform ships them) and `otellogger` only adds
   `traceID`/`spanID`. **Pick (a)**: the guide and the package table say traces, metrics and logs, it
   costs two modules, and the logs exporter is behind our API, so its `v0` changes reach no program.
   (c) is a sound choice where a platform already collects stdout; it would make `otellogger` smaller.
2. **OpenTelemetry's globals.** (a) Never set them (the guide); (b) `New` sets them, so third-party
   instrumentation (contrib's `otelhttp`, AWS SDK, go-redis's hooks) works with no wiring; (c) a
   `SetGlobal()` method a program calls when it wants it. **Pick (a)**, and (c) is a one-method
   addition the day a program needs a library that only reads the globals.
3. **Metric helpers.** (a) None now: code uses `MeterProvider()` with OpenTelemetry's API (an
   instrument once at start, `counter.Add(ctx, 1, metric.WithAttributes(...))`); (b) `Counter` and
   `Histogram` wrappers taking `slog`-style args like `Start`. **Pick (a)**: the guide names only the
   span helpers, and request duration, the metric most services need, belongs to `otelhttpserver`; (b)
   when two services write the same instrument code.
4. **`http://` endpoints.** The guide wants nothing insecure as a default. (a) Allow `http://` in
   every stage; (b) refuse it in production (`Service.Environment`), which also refuses a node-local
   agent (a DaemonSet on the node's IP, plain HTTP by design); (c) refuse it only when `Headers` is set
   and the host is not loopback. **Pick (c)**: the default (`http://localhost:4318`) is loopback, an
   agent on the node or in the pod needs no token, and what must never travel in clear is the token a
   SaaS collector takes, wherever the program runs.

## Founder decisions (2026-11-30)

1. Logs over OTLP now (a), with the `v0.23.0` logs exporter.
2. OpenTelemetry's globals are never set (a); `SetGlobal()` is added when a program needs it.
3. No metric helpers now (a).
4. `http://` is refused only when `Headers` is set and the host is not loopback (c).
