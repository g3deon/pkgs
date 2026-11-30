# telemetry Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `go.g3deon.com/pkgs/telemetry`: `New(cfg, service, log)` gives OpenTelemetry trace, metric and log providers over OTLP/HTTP (no-ops when off), `ForceFlush`/`Shutdown`, export failures logged once per outage, and the span helper `Tracer.Start` / `Span.Err`.

**Architecture:** One Go module at `telemetry/` (`fault` and the OpenTelemetry Go SDK with its three OTLP/HTTP exporters) and one test module at `tests/units/telemetry/`. `New` validates the settings and either returns the `noop` providers or builds the SDK providers on exporters wrapped so a failed export becomes a log line. The span helper is independent of `New`: it works on any `trace.TracerProvider`.

**Tech Stack:** Go 1.26, `go.opentelemetry.io/otel` `v1.47.0` (`otel`, `trace`, `metric`, `log`, `sdk`, `sdk/metric`, `sdk/log`, `otlptracehttp`, `otlpmetrichttp`) and `otlploghttp` `v0.23.0`, `go.g3deon.com/pkgs/fault`; tests with standard `testing`, `net/http/httptest`, `go.opentelemetry.io/otel/sdk/trace/tracetest`, `go.opentelemetry.io/proto/otlp`, `google.golang.org/protobuf/proto`.

**Spec:** `docs/superpowers/specs/2026-11-30-telemetry-design.md` (and `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md` for the layout, `docs/superpowers/specs/2026-11-29-fault-design.md` for the fault API).

**Prerequisite:** the design's "Shared changes" (`docs/ERRORS.md`, section `907`) are on `main`; this plan does not touch `docs/ERRORS.md`.

## Global Constraints

- `telemetry/go.mod`: `module go.g3deon.com/pkgs/telemetry`, `go 1.26.0`, no `toolchain` line, `require go.g3deon.com/pkgs/fault v0.0.0` with `replace go.g3deon.com/pkgs/fault => ../fault`, and the OpenTelemetry modules at the spec's versions (`v1.47.0`; `otlploghttp` `v0.23.0`), nothing else direct. Run `go mod tidy`; never add `otlp*grpc`, contrib or `autoexport`.
- `tests/units/telemetry/go.mod`: `module go.g3deon.com/pkgs/tests/units/telemetry`, `go 1.26.0`, no `toolchain` line, `require go.g3deon.com/pkgs/telemetry v0.0.0` and `go.g3deon.com/pkgs/fault v0.0.0`, `replace go.g3deon.com/pkgs/telemetry => ../../../telemetry`, `replace go.g3deon.com/pkgs/fault => ../../../fault`; OpenTelemetry, `go.opentelemetry.io/proto/otlp` and `google.golang.org/protobuf` as `go mod tidy` resolves them. No `go.work`.
- Apply the Go skills in `.claude/skills/` (`golang-code-style`, `golang-error-handling`, `golang-testing`, `golang-concurrency`, `golang-design-patterns`), implementers and reviewers alike. Where they conflict with G3deon's rules, G3deon's win: faults instead of `fmt.Errorf`/sentinels, tests under `tests/`, standard `testing` without testify or goleak.
- Never `fmt.Errorf` or `errors.New` for an error that leaves a function: every error is a fault of module `907` (`ErrInvalidConfig` 90701, `ErrFlushTimeout` 90702, `ErrShutdown` 90703). `errors.Join` is allowed only as the cause wrapped by `ErrShutdown`.
- No OpenTelemetry global is set or read: never `otel.SetTracerProvider`, `SetMeterProvider`, `SetTextMapPropagator`, `SetErrorHandler`, `global.SetLoggerProvider`, nor `otel.Tracer(...)`. The package reads no environment variable.
- The `*slog.Logger` is injected; a nil one panics in `New` with `"telemetry: New needs a logger"`. Log messages exactly: `telemetry.started`, `telemetry.disabled`, `telemetry.stopped`, `telemetry.export.failed`, `telemetry.export.recovered`.
- No pair, error text or log line holds a setting's value (a header, the endpoint's user info).
- Tests never live in `telemetry/`; all are in `tests/units/telemetry/`, `package telemetry_test`, public API only. Test codes, defined once at the top of `tracer_test.go`: `errOrderNotFound = fault.Define(30701, fault.NotFound, "Order not found")`, `errPaymentsDown = fault.Define(30702, fault.Unavailable, "Payments are down")`.
- Tests that call `t.Setenv` or `otel.SetErrorHandler` do not call `t.Parallel()`; every other test does. Table tests use `tests`, `tt`, `give*`, `want*`, each case in `t.Run`. Every wait in a test has a deadline (a `context.WithTimeout` of at most 5 s), so a bug fails instead of hanging.
- Files `snake_case.go`; comments say why, never what; English.
- Every test run uses `-race`. `just check` (from the repository root) passes at the end of each task; it needs no Docker and no cgo.

## Pre-flight rulings (2026-11-30)

The controller's rulings on conflicts found before Task 1; the spec is the authority. Each one is repeated in the task it affects, marked **Pre-flight ruling**.

- **R1 (`go.mod`, all tasks).** The OpenTelemetry list in Global Constraints is the module's state at the end of Task 3, not Task 1's: `go mod tidy` drops what no file imports yet. A task that first imports an OpenTelemetry module adds it with `go get <module>@v1.47.0` (`otlploghttp@v0.23.0`) before `go mod tidy`, so tidy never picks a newer release. Tasks 2, 3 and 4 may change `telemetry/go.mod`, `telemetry/go.sum`, `tests/units/telemetry/go.mod` and `tests/units/telemetry/go.sum`.
- **R2 (empty `Headers`, Task 1).** `Headers` `""` means no headers (the valid cases `Config{}` and `Headers ""`); `parseHeaders("")` returns an empty map and no error. Any other text refuses an empty entry (`"a=b,"` is `entry 2 is not key=value`).
- **R3 (`SampleRatio` in on-path tests, Tasks 3 and 4).** A literal `Config` has `SampleRatio` 0, which keeps no new trace; the `default:"1"` tag is `config`'s, not `New`'s. Every on-path test sets `SampleRatio: 1` unless it tests the ratio, and `New` never treats 0 as unset.
- **R4 (`telemetry.stopped`, Tasks 1 and 3).** The first `Shutdown` logs `telemetry.stopped` at info if and only if it returns nil, on or off; later calls log nothing. (A call on the spec's "`Shutdown` logs `telemetry.stopped` at info once", read with `ErrShutdown`'s "did not flush or stop cleanly"; reversible.)
- **R5 (`signalURL`, Tasks 1 and 3).** `signalURL` is written in Task 3, where `TestNew_On_EndpointPathIsPrefix` and `TestNew_On_ExportsThreeSignals` test it, not in Task 1, where nothing would call or test it.
- **R6 (shared test helpers, Tasks 1, 3 and 4).** One helper per need, never a copy: Task 1 writes the JSON log capture (a `*slog.Logger` at debug into a buffer, and a reader of its records) in `telemetry_test.go`; Task 3 writes `closedEndpoint(t) string` (listen on `127.0.0.1:0`, close, return `http://` + address) in `collector_test.go`; later tasks reuse both.
- **R7 (`doc.go` usage block, Task 4).** The block is the `Example` body copied as it is (`findOrder` stays), not rewritten as `r.db.Exec`; only the `// Output:` comment may be left out (the `fmt.Println(span.Err(findOrder(ctx, 42)))` line stays: it is the `span.Err` call the block exists to show).

## Review Focus

- A machine where `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_TRACES_SAMPLER=always_off`, `OTEL_EXPORTER_OTLP_HEADERS` or `OTEL_SERVICE_NAME` are set: the `Config` still wins on every one (Task 3 test `TestNew_On_OTELVariablesDoNotOverride`).
- A collector that hangs: `ForceFlush` and `Shutdown` return `ErrFlushTimeout` at their context's deadline, and the program is never blocked elsewhere (Task 3 tests `TestForceFlush_CollectorHangs_FlushTimeout`, `TestShutdown_CollectorHangs_FlushTimeout`).
- A collector down for many batches: one `telemetry.export.failed` per signal, not one per batch, and nothing on OpenTelemetry's global error handler (Task 4 tests `TestExport_Failing_LogsOncePerOutage`, `TestExport_Failing_GlobalHandlerSilent`).
- A secret header (`Authorization=Bearer%20s3cr3t`), malformed, failing, or about to go to a remote `http://` endpoint: `s3cr3t` is in no error text and no log line, and plain HTTP to a non-loopback host is refused (Task 1 tests `TestNew_InvalidConfig_NeverEchoesValue`, `TestNew_InvalidConfig` case `headers need https`; Task 4 test `TestExport_Failing_HeadersNeverLogged`).
- `Shutdown` called twice, or a span started after it: nil, one `telemetry.stopped`, nothing exported after (Task 3 test `TestShutdown_FlushesOnceAndStops`).

---

### Task 1: The module, settings, codes and the "off" path

**Files:**
- Create: `telemetry/go.mod`, `telemetry/doc.go`, `telemetry/faults.go`, `telemetry/config.go`, `telemetry/telemetry.go`
- Create: `tests/units/telemetry/go.mod`, `tests/units/telemetry/config_test.go`, `tests/units/telemetry/telemetry_test.go`

**Interfaces:**
- Consumes: `fault.Define`, `fault.New`, `fault.Is`.
- Produces: `type Config struct{ Enabled bool; Endpoint string; Headers string; SampleRatio float64 }` with the spec's tags; `type Service struct{ Name, Version, Environment string }`; `func New(cfg Config, service Service, logger *slog.Logger) (*Telemetry, error)`; methods `TracerProvider() trace.TracerProvider`, `MeterProvider() metric.MeterProvider`, `LoggerProvider() log.LoggerProvider`, `ForceFlush(ctx context.Context) error`, `Shutdown(ctx context.Context) error`; `func Propagator() propagation.TextMapPropagator`; vars `ErrInvalidConfig`, `ErrFlushTimeout`, `ErrShutdown` (spec's table). Internally, for Task 3: `func (c Config) validate(s Service) error`, `func parseHeaders(text string) (map[string]string, error)`. (**Pre-flight ruling R5:** `signalURL` is not written here; Task 3 writes it.)

- [ ] **Step 1: Create both `go.mod` files** as in Global Constraints and `telemetry/doc.go` (what it builds, off by default, no globals; the usage block is added in Task 4). **Pre-flight ruling R1:** add only the OpenTelemetry modules this task imports (`otel`, `otel/trace`, `otel/metric`, `otel/log`), each with `go get <module>@v1.47.0`, then `go mod tidy`; the SDK and the exporters come with Task 3.

- [ ] **Step 2: Write the failing tests in `config_test.go`**

```go
func TestNew_InvalidConfig(t *testing.T)
// table giveConfig / giveService (Service{Name: "api"} unless stated) / wantText (err.Error());
// each also fault.Is(err, telemetry.ErrInvalidConfig) and the *Telemetry is nil:
//   Endpoint "localhost:4318"  → "90701 Invalid telemetry setting setting=Endpoint reason=scheme must be http or https"
//   Endpoint "ftp://otel.example.com" → same text
//   Endpoint "::bad"           → "... setting=Endpoint reason=not a URL"
//   Endpoint "http://"         → "... setting=Endpoint reason=no host"
//   Endpoint "https://u:pw@otel.example.com" → "... setting=Endpoint reason=credentials belong in headers"
//   Endpoint "https://otel.example.com?x=1" and "https://otel.example.com#f" → "... setting=Endpoint reason=query or fragment"
//   Endpoint "http://otel.example.com:4318" with Headers "a=b" → "... setting=Endpoint reason=headers need https"
//   Headers "a=b,c"   → "... setting=Headers reason=entry 2 is not key=value"
//   Headers "=v"      → "... setting=Headers reason=entry 1 is not key=value"
//   Headers "k=%zz"   → "... setting=Headers reason=entry 1 is not key=value"
//   SampleRatio -0.1, 1.5, math.NaN() → "... setting=SampleRatio reason=must be from 0 to 1"
//   Service{} → "... setting=Service.Name reason=required"
// Enabled is false in every case: settings are checked when off too.

func TestNew_InvalidConfig_NeverEchoesValue(t *testing.T)
// Headers "Authorization=Bearer%20s3cr3t,broken" and Endpoint "https://user:s3cr3t@otel.example.com"
// (two calls): neither err.Error() nor the JSON slog line of slog.Any("error", err) contains "s3cr3t".

func TestNew_ValidConfig(t *testing.T)
// table, each New(...) returns a non-nil *Telemetry and nil error:
//   Config{} ; Endpoint "https://otlp.example.com/otlp/" ; Headers "" ;
//   Headers "Authorization=Basic%20abc, x-team = core" ; SampleRatio 0 ; SampleRatio 1 ;
//   Headers "a=b" with Endpoint "http://localhost:4318", "http://127.0.0.1:4318", "http://[::1]:4318",
//   "https://otel.example.com" (loopback or https: a header may go)
```

- [ ] **Step 3: Write the failing tests in `telemetry_test.go`** (a plain `httptest.Server` counting requests stands in for a collector here)

```go
func TestNew_Off_NoOpsAndNoRequests(t *testing.T)
// counting server; New(Config{Endpoint: srv.URL}, Service{Name: "api"}, log);
// TracerProvider().Tracer("t").Start(ctx, "x") → !span.SpanContext().IsValid(); span.End();
// MeterProvider().Meter("m").Int64Counter("c") → no error, Add works;
// LoggerProvider().Logger("l").Emit(ctx, log.Record{}) works;
// ForceFlush(ctx) == nil; Shutdown(ctx) == nil twice; the server saw 0 requests.

func TestNew_Off_KeepsRemoteParent(t *testing.T)
// parent := trace.NewSpanContext(TraceID 0x01..., SpanID 0x02..., TraceFlags sampled, Remote true);
// ctx := trace.ContextWithRemoteSpanContext(ctx, parent); start a span from the off provider →
// span.SpanContext().TraceID() == parent.TraceID().

func TestNew_Off_LogsDisabled(t *testing.T)
// JSON slog handler at debug into a buffer → exactly one record, msg "telemetry.disabled", level "DEBUG".
// Pre-flight ruling R4: then Shutdown(ctx) twice, both nil → exactly two records in all, the second
// msg "telemetry.stopped", level "INFO".
// Pre-flight ruling R6: the JSON log capture written for this test is the one helper every later
// test that reads log lines uses.

func TestNew_NilLogger_Panics(t *testing.T)
// recover() value == "telemetry: New needs a logger".

func TestPropagator_TraceContextOnly(t *testing.T)
// telemetry.Propagator().Fields() sorted == []string{"traceparent", "tracestate"}.
```

- [ ] **Step 4: Run and see them fail**

Run: `cd tests/units/telemetry && go test -race ./...`
Expected: FAIL (undefined `telemetry.New`, ...).

- [ ] **Step 5: Implement `faults.go`, `config.go`, `telemetry.go`**

`validate` checks in order Endpoint (parse, scheme, host, user info, query/fragment), Headers (syntax), then `headers need https` (Headers non-empty, scheme `http`, host neither `localhost` nor a loopback IP by `netip`), SampleRatio, Service.Name and returns the first failure via one helper `invalidSetting(setting, reason string) error`, as `httpserver`'s does. `url.Parse` failing is `not a URL`. `parseHeaders` splits on `,`, skips nothing (an empty entry is refused), splits each at the first `=`, trims spaces, `url.PathUnescape`s the value. **Pre-flight ruling R2:** `parseHeaders("")` is an empty map and nil (no headers), before any split; only a non-empty text has its empty entries refused. When off, `New` keeps `tracenoop.NewTracerProvider()`, `metricnoop.NewMeterProvider()`, `lognoop.NewLoggerProvider()` and nil SDK providers, so `ForceFlush`/`Shutdown` return nil. **Pre-flight ruling R4:** the first `Shutdown` logs `telemetry.stopped` at info, on the off path too, and later calls log nothing (a `sync.Once`, which Task 3 keeps). `Propagator` returns `propagation.TraceContext{}`.

- [ ] **Step 6: Run and see them pass**

Run: `cd tests/units/telemetry && go test -race -count=1 ./...` then `just check` from the root.
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add telemetry tests/units/telemetry
git commit -m "feat(telemetry): settings, codes and the off path"
```

---

### Task 2: The span helper

**Files:**
- Create: `telemetry/tracer.go`, `telemetry/attributes.go`
- Create: `tests/units/telemetry/tracer_test.go`, `tests/units/telemetry/attributes_test.go`
- Modify (**Pre-flight ruling R1**): `telemetry/go.mod`, `telemetry/go.sum`, `tests/units/telemetry/go.mod`, `tests/units/telemetry/go.sum`. The test module gets `go.opentelemetry.io/otel/sdk` (for `sdktrace` and `tracetest`) with `go get go.opentelemetry.io/otel/sdk@v1.47.0`, then `go mod tidy`.

**Interfaces:**
- Consumes: `fault.CodeOf`, `Code.Number`, `Code.Kind`, `Code.Expected`, `Code.Message`.
- Produces: `type Tracer struct{...}`; `func NewTracer(provider trace.TracerProvider, scope string) Tracer`; `func (t Tracer) Start(ctx context.Context, name string, args ...any) (context.Context, Span)`; `type Span struct{...}`; `func (s Span) Set(args ...any)`, `func (s Span) Err(err error) error`, `func (s Span) End()`. Internally `func attributes(args []any) []attribute.KeyValue`.

Tests build an SDK provider: `rec := tracetest.NewSpanRecorder(); tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))`, read `rec.Ended()`.

- [ ] **Step 1: Write the failing tests in `tracer_test.go`**

```go
func TestTracer_Start_NameScopeAndAttributes(t *testing.T)
// NewTracer(tp, "orders").Start(ctx, "orders.createOrder", "orderID", 42, "paid", true); End →
// one ended span: Name "orders.createOrder", SpanKind trace.SpanKindInternal,
// InstrumentationScope().Name "orders", Attributes == [orderID=Int64(42), paid=Bool(true)].

func TestTracer_Start_ChildOfSpanInContext(t *testing.T)
// ctx1, parent := Start(ctx, "a"); _, child := Start(ctx1, "b") → child's Parent().SpanID() == parent's SpanID.

func TestSpan_Set_AddsAttributes(t *testing.T)
// Start(ctx, "a"); span.Set("orderID", 7) → attributes contain orderID=Int64(7).

func TestSpan_Err(t *testing.T)
// table giveErr / wantCode / wantKind / wantStatus (codes.Code) / wantDescription / wantEvents:
//   fault.New(errOrderNotFound, "orderID", 7)  → 30701, 1, codes.Unset, "", 0
//   fault.New(errPaymentsDown)                 → 30702, 10, codes.Error, "Payments are down", 1 (Name "exception")
//   errors.New("boom")                         → 12, 12, codes.Error, "Internal server error", 1
//   fault.Wrap(fault.New(errOrderNotFound), errPaymentsDown) → 30702, 10, codes.Error, "Payments are down", 1
// each: span.Err(giveErr) == giveErr (same value); attributes fault.code=Int64(wantCode), fault.kind=Int64(wantKind).

func TestSpan_Err_Nil(t *testing.T)
// span.Err(nil) == nil; no fault.* attributes, Status().Code == codes.Unset, no events.

func TestSpan_Err_DoesNotEnd(t *testing.T)
// span.Err(errors.New("x")) → rec.Ended() is empty until span.End().

func TestTracer_ZeroAndNil_NoOp(t *testing.T)
// var zero telemetry.Tracer; telemetry.NewTracer(nil, "x"); for each: Start returns a usable ctx,
// Set/End do not panic, Err(e) == e; var s telemetry.Span; s.Set("a", 1); s.End(); s.Err(nil) == nil.
```

- [ ] **Step 2: Write the failing tests in `attributes_test.go`**

```go
func TestStart_ArgsToAttributes(t *testing.T)
// table giveArgs / want []attribute.KeyValue (Start(ctx, "a", giveArgs...), compare the span's attributes):
//   "s", "x"                         → String("s", "x")
//   "i", -3                          → Int64("i", -3)
//   "u", uint64(7)                   → Int64("u", 7)
//   "big", uint64(math.MaxUint64)    → String("big", "18446744073709551615")
//   "f", 1.5                         → Float64("f", 1.5)
//   "b", true                        → Bool("b", true)
//   "d", 16*time.Millisecond         → String("d", "16ms")
//   "t", time.Date(2026, 11, 30, 9, 5, 7, 12, time.UTC) → String("t", "2026-11-30T09:05:07.000000012Z")
//   "e", errors.New("boom")          → String("e", "boom")
//   "ss", []string{"a", "b"}         → StringSlice("ss", []string{"a", "b"})
//   slog.Int("n", 1)                 → Int64("n", 1)
//   slog.Group("order", "id", 7, "total", 1.5) → Int64("order.id", 7), Float64("order.total", 1.5)
//   "v", valuer{} (LogValue() → slog.StringValue("resolved")) → String("v", "resolved")
//   "x", struct{ A int }{1}          → String("x", "{1}")
//   42                               → Int64("!BADKEY", 42)
//   "lonely"                         → String("!BADKEY", "lonely")
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/telemetry && go test -race ./...`
Expected: FAIL (undefined `telemetry.NewTracer`, ...).

- [ ] **Step 4: Implement `attributes.go` and `tracer.go`**

`attributes` reads `args` with `log/slog`'s rule (as `fault`'s `parseArgs` does), turns each value into `slog.AnyValue(v).Resolve()` and maps by `Kind()` as the spec's list says; a group recurses with `prefix + "."`, an empty group key inlines. `NewTracer(nil, ...)` and the zero `Tracer` use `tracenoop.NewTracerProvider()`'s tracer at `Start`; the zero `Span` holds a nil `trace.Span` and each method checks it. `Start` passes `trace.WithAttributes(attributes(args)...)`. `Err` uses `fault.CodeOf`; for an unexpected code `RecordError(err)` then `SetStatus(codes.Error, code.Message())`.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/telemetry && go test -race -count=1 ./...` then `just check`.
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add telemetry tests/units/telemetry
git commit -m "feat(telemetry): Tracer.Start and Span.Err"
```

---

### Task 3: The "on" path over OTLP/HTTP, flush and shutdown

**Files:**
- Modify: `telemetry/telemetry.go`, `telemetry/config.go` (`signalURL`, **Pre-flight ruling R5**)
- Create: `tests/units/telemetry/collector_test.go`
- Modify: `tests/units/telemetry/telemetry_test.go` (the on-path tests below)
- Modify (**Pre-flight ruling R1**): `telemetry/go.mod`, `telemetry/go.sum`, `tests/units/telemetry/go.mod`, `tests/units/telemetry/go.sum`. `telemetry` gets `otel/sdk`, `otel/sdk/metric`, `otel/sdk/log`, `otlptracehttp`, `otlpmetrichttp` with `go get <module>@v1.47.0` and `otlploghttp` with `go get go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp@v0.23.0`, then `go mod tidy`; after this task its `go.mod` is the full list in Global Constraints.

**Interfaces:**
- Consumes: Task 1's `validate`, `parseHeaders`; Task 2's `NewTracer`; Task 1's JSON log capture helper (**Pre-flight ruling R6**).
- Produces: `func signalURL(endpoint, path string) string` (**Pre-flight ruling R5**, moved here from Task 1: base `http://localhost:4318` when empty, trailing `/` trimmed, then `path`: `"/v1/traces"`, `"/v1/metrics"`, `"/v1/logs"`); the SDK providers behind the same methods; for Task 4 the exporters are created in one place each (`newTraceExporter`, `newMetricExporter`, `newLogExporter`) so Task 4 wraps them there; the test helper `closedEndpoint(t) string` in `collector_test.go` (**Pre-flight ruling R6**).

`collector_test.go` (test helper, no tests of its own): `type collector` on `httptest.NewServer`, `newCollector(t) *collector` (registers `srv.Close`, then a cleanup that releases a hang, so the release runs first); `srv.URL` as the endpoint; `setStatus(code int)` (default 200, answered with `Content-Type: application/x-protobuf` and an empty body, which the exporters read as a full success); `hang()` makes every later request wait until cleanup or `release()`; records per request the path and headers, and decodes the gzip body with `proto.Unmarshal` into `coltracepb.ExportTraceServiceRequest`, `colmetricpb.ExportMetricsServiceRequest` or `collogspb.ExportLogsServiceRequest` by path suffix; accessors `paths() []string`, `header(path, name string) string`, `spanNames() []string`, `metricNames() []string`, `logBodies() []string`, `resourceAttr(path, key string) string`. Guarded by a mutex. Also `closedEndpoint(t) string` (**Pre-flight ruling R6**): listen on `127.0.0.1:0`, close the listener, return `"http://" + addr`; `TestNew_On_NoIOAtNew` here and `TestExport_CollectorDown_NeverBlocks` in Task 4 both use it.

- [ ] **Step 1: Write the failing tests in `telemetry_test.go`**

**Pre-flight ruling R3:** every test below builds its `Config` with `SampleRatio: 1` unless it says otherwise (`TestNew_On_SampleRatioZero`); `New` never reads 0 as "unset". **Pre-flight ruling R4:** `telemetry.stopped` is logged by the first `Shutdown` if and only if it returns nil.

```go
func TestNew_On_ExportsThreeSignals(t *testing.T)
// New(Config{Enabled: true, Endpoint: c.URL, SampleRatio: 1}, Service{Name: "api", Version: "1.2.3", Environment: "test"}, log);
// a span "orders.createOrder" via NewTracer(tel.TracerProvider(), "orders"); counter "orders.created" Add 1;
// LoggerProvider().Logger("orders").Emit with body "hello"; ForceFlush(5 s ctx) == nil →
// paths contain "/v1/traces", "/v1/metrics", "/v1/logs"; spanNames ["orders.createOrder"]; metricNames
// contains "orders.created"; logBodies ["hello"]; for each path resourceAttr service.name "api",
// service.version "1.2.3", deployment.environment.name "test"; header Content-Encoding "gzip".

func TestNew_On_EndpointPathIsPrefix(t *testing.T)
// Endpoint c.URL + "/otlp/" → a flushed span arrives at "/otlp/v1/traces".

func TestNew_On_SendsHeaders(t *testing.T)
// Headers "Authorization=Basic%20abc, x-team = core" → on /v1/traces: Authorization "Basic abc", X-Team "core".

func TestNew_On_SampleRatioZero(t *testing.T)
// SampleRatio 0: a root span is not sampled (!SpanContext().IsSampled()); a span under a remote sampled
// parent is sampled; after ForceFlush the collector has only the child's name.

func TestNew_On_OTELVariablesDoNotOverride(t *testing.T) // not parallel
// t.Setenv: OTEL_EXPORTER_OTLP_ENDPOINT and OTEL_EXPORTER_OTLP_TRACES_ENDPOINT "http://127.0.0.1:1",
// OTEL_TRACES_SAMPLER "always_off", OTEL_EXPORTER_OTLP_HEADERS "x-from-env=1", OTEL_SERVICE_NAME "other",
// OTEL_EXPORTER_OTLP_COMPRESSION "none", OTEL_SDK_DISABLED "true" → the span reaches c, sampled; service.name "api";
// header X-From-Env ""; Content-Encoding "gzip".

func TestNew_On_NoIOAtNew(t *testing.T)
// Endpoint of a closed port (listen on 127.0.0.1:0, close) → New returns nil error and logs one
// "telemetry.started" at INFO with endpoint == that URL and sampleRatio == 1.

func TestForceFlush_CollectorHangs_FlushTimeout(t *testing.T)
// c.hang(); span; ForceFlush(200 ms ctx) → fault.Is(err, ErrFlushTimeout),
// err.Error() == "90702 Telemetry did not flush in time operation=flush"; returns within 2 s.

func TestShutdown_CollectorHangs_FlushTimeout(t *testing.T)
// c.hang(); span; Shutdown(200 ms ctx) → "90702 Telemetry did not flush in time operation=shutdown".

func TestShutdown_FlushesOnceAndStops(t *testing.T)
// span ended, no ForceFlush; Shutdown(ctx) == nil → spanNames ["a"]; Shutdown(ctx) again == nil;
// a span started after it, then ForceFlush(ctx) == nil (not the metric reader's ErrReaderShutdown)
// → still ["a"]; exactly one "telemetry.stopped" line at INFO.

func TestForceFlush_CallbackFails_Shutdown(t *testing.T)
// an Int64ObservableGauge on MeterProvider() whose callback returns errors.New("callback failed") →
// ForceFlush(ctx): fault.Is(err, ErrShutdown),
// err.Error() == "90703 Telemetry did not flush or stop cleanly operation=flush: callback failed";
// Shutdown(ctx) → "90703 Telemetry did not flush or stop cleanly operation=shutdown: callback failed",
// and no "telemetry.stopped" line.
```

- [ ] **Step 2: Run and see them fail**

Run: `cd tests/units/telemetry && go test -race ./...`
Expected: FAIL (spans never reach the collector: the providers are still no-ops when on).

- [ ] **Step 3: Implement the on path in `telemetry.go`**

Write `signalURL` in `config.go` (**Pre-flight ruling R5**). Exporters with `WithEndpointURL(signalURL(cfg.Endpoint, "/v1/<signal>"))`, `WithHeaders(parsed)` (always, an empty map too, so `OTEL_EXPORTER_OTLP_HEADERS` never applies), `WithCompression(GzipCompression)`, `WithTimeout(10 * time.Second)`, created with `context.Background()` (they dial nothing). Resource `resource.NewSchemaless(...)` with the three attributes. `sdktrace.NewTracerProvider(WithBatcher(exp), WithResource(res), WithSampler(ParentBased(TraceIDRatioBased(cfg.SampleRatio))))`; `sdkmetric.NewMeterProvider(WithReader(NewPeriodicReader(exp)), WithResource(res))`; `sdklog.NewLoggerProvider(WithProcessor(NewBatchProcessor(exp)), WithResource(res))`. `ForceFlush`/`Shutdown` call the three in turn with `ctx`; when `ctx.Err() != nil` afterwards the result is `fault.New(ErrFlushTimeout, "operation", op)`, else any errors are `fault.Wrap(errors.Join(errs...), ErrShutdown, "operation", op)`. `Shutdown` runs under a `sync.Once` keeping its result for the first caller and nil for later ones; it logs `telemetry.stopped` only when it returns nil. Once `Shutdown` has started, `ForceFlush` returns nil without calling the providers (the SDK's metric reader would answer `ErrReaderShutdown`). `New` logs `telemetry.started` with `endpoint` (the base URL) and `sampleRatio`.

- [ ] **Step 4: Run and see them pass**

Run: `cd tests/units/telemetry && go test -race -count=1 ./...` then `just check`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add telemetry tests/units/telemetry
git commit -m "feat(telemetry): providers over OTLP/HTTP, flush and shutdown"
```

---

### Task 4: Export failures, the example and the doc

**Files:**
- Create: `telemetry/exporters.go`, `tests/units/telemetry/exporters_test.go`, `tests/units/telemetry/example_test.go`
- Modify: `telemetry/telemetry.go` (wrap the three exporters), `telemetry/doc.go` (usage block)
- Modify, only if `go mod tidy` changes them (**Pre-flight ruling R1**): `telemetry/go.mod`, `telemetry/go.sum`, `tests/units/telemetry/go.mod`, `tests/units/telemetry/go.sum`; any OpenTelemetry module added is pinned with `go get <module>@v1.47.0` first.

**Interfaces:**
- Consumes: Task 3's `newTraceExporter`, `newMetricExporter`, `newLogExporter`; the collector helper and `closedEndpoint` (Task 3), the JSON log capture (Task 1), the test codes `errOrderNotFound`/`errPaymentsDown` (Task 2's `tracer_test.go`; `Example` uses them and never calls `fault.Define` again, which would panic on a duplicate number). **Pre-flight ruling R6:** no new copy of any of these helpers.
- Produces: unexported wrappers embedding `sdktrace.SpanExporter`, `sdkmetric.Exporter`, `sdklog.Exporter`, each overriding its export method (`ExportSpans`, `Export`, `Export`) and sharing `type exportState struct{ mu sync.Mutex; failures int }` per signal with `func (s *exportState) record(ctx context.Context, log *slog.Logger, signal string, err error)`.

- [ ] **Step 1: Write the failing tests in `exporters_test.go`**

`ForceFlush` flushes all three providers and the metric reader posts even with no instrument (measured), so a failing collector also logs a `metrics` failure: every count below is of records with the named `signal`. **Pre-flight ruling R3:** every `Config` below has `Enabled: true` and `SampleRatio: 1`, or no span reaches the exporter.

```go
func TestExport_Failing_LogsOncePerOutage(t *testing.T)
// c.setStatus(500); JSON log buffer; span + ForceFlush, twice → both ForceFlush == nil; exactly one
// record msg "telemetry.export.failed" with signal "traces", level "WARN", error containing "500".
// c.setStatus(200); span + ForceFlush → exactly one "telemetry.export.recovered" with signal "traces",
// level "INFO", failures 2; one more span + ForceFlush → no new record with signal "traces".

func TestExport_Failing_PerSignal(t *testing.T)
// table giveSignal / produce func(*telemetry.Telemetry): "traces" (a span), "metrics" (counter Add),
// "logs" (Emit) with c.setStatus(500) → exactly one "telemetry.export.failed" with signal == giveSignal.

func TestExport_CollectorDown_NeverBlocks(t *testing.T)
// Endpoint of a closed port; span; ForceFlush(5 s ctx) == nil and returns within 2 s;
// exactly one "telemetry.export.failed" with signal "traces".

func TestExport_Failing_HeadersNeverLogged(t *testing.T)
// Headers "Authorization=Bearer%20s3cr3t"; c.setStatus(500); span + ForceFlush → the log buffer
// does not contain "s3cr3t".

func TestExport_Failing_GlobalHandlerSilent(t *testing.T) // not parallel
// prev := otel.GetErrorHandler(); otel.SetErrorHandler(counting handler); t.Cleanup restores prev;
// c.setStatus(500); span + ForceFlush → the counting handler was called 0 times.
```

- [ ] **Step 2: Write `example_test.go`**

```go
func Example()
// telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, slog.New(slog.DiscardHandler));
// defer tel.Shutdown(context.Background()); tracer := telemetry.NewTracer(tel.TracerProvider(), "orders");
// ctx, span := tracer.Start(context.Background(), "orders.createOrder", "orderID", 42); defer span.End();
// fmt.Println(span.Err(findOrder(ctx, 42)))  // findOrder returns fault.New(errOrderNotFound, "orderID", id)
// Output: 30701 Order not found orderID=42
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/telemetry && go test -race ./...`
Expected: FAIL (no `telemetry.export.failed` line; the global handler is called).

- [ ] **Step 4: Implement `exporters.go` and wrap the exporters in `telemetry.go`**

Each wrapper calls the inner export; on error it calls `record` and returns nil (the failure is handled here, so the SDK and its global handler never see it); on success it calls `record` with nil. `record` logs `telemetry.export.failed` (warn, `signal`, `error`) when `failures` goes from 0 to 1, and `telemetry.export.recovered` (info, `signal`, `failures`) when a success follows failures, then resets to 0. Use the `...Context` log calls with the export's `ctx`.

- [ ] **Step 5: Copy the `Example` body into `doc.go`** as its one usage block (an indented block), naming `tests/units/telemetry/example_test.go`, as `docs/CONVENTIONS.md` asks. **Pre-flight ruling R7:** the block is the `Example` body as it is, `findOrder` included, not rewritten as `r.db.Exec`: the spec's Files row says `doc.go` holds "the usage block of tests/units/telemetry/example_test.go", `docs/CONVENTIONS.md` says it is copied and a reviewer checks the two read alike, and `httpserver/doc.go` copies its `Example` line for line; only the `// Output:` comment may be left out (the `fmt.Println(span.Err(findOrder(ctx, 42)))` line stays: it is the `span.Err` call the block exists to show). The doc also says: off by default (`OTEL_ENABLED`), which `OTEL_*` variables the SDK still reads, no globals, and `Shutdown` last with its own timeout.

- [ ] **Step 6: Run and see them pass**

Run: `cd tests/units/telemetry && go test -race -count=1 ./...` then `just check`.
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add telemetry tests/units/telemetry
git commit -m "feat(telemetry): export failures logged once per outage, example and doc"
```
