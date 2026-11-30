# httpserver Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `go.g3deon.com/pkgs/httpserver`: the HTTP edge (routes, the JSON envelope, strict bodies, error answers from fault kinds, one log line per request, security headers, origins, an authentication hook, update masks, a graceful lifecycle) on the engine a benchmark picks, behind an API that names no engine.

**Architecture:** One Go module at `httpserver/` (standard library, `fault`, `fieldmask`, and the winning engine, imported only by `engine.go`). Handlers are `func(*Ctx) error`; a fixed chain (request ID, security headers, log-and-answer, recovery, origins, routing, authenticator) wraps every request, and the log-and-answer step is the only code that turns an error into a status. Unit tests drive the server in memory through `srv.Test`; lifecycle and client-address tests use a loopback listener under `tests/integration/httpserver`; the engine is chosen in `tests/bench/httpserver`.

**Tech Stack:** Go 1.26 standard library (`net/http`, `encoding/json`, `log/slog`, `crypto/rand`, `net/netip`, `context`), `go.g3deon.com/pkgs/fault`, `go.g3deon.com/pkgs/fieldmask`; candidate `github.com/gofiber/fiber/v3`.

**Spec:** `docs/superpowers/specs/2026-11-29-httpserver-design.md` (and `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md`, `docs/superpowers/specs/2026-11-29-fault-design.md`, `docs/superpowers/specs/2026-11-29-fieldmask-design.md`).

## Global Constraints

- Prerequisite: `fault` and `fieldmask` are merged on `main`. Do not edit `fault/`, `fieldmask/`, `logger/` or their tests.
- Task order: 1 → 2 → 3 → 4 → 5. Task 1 names the engine; Tasks 2–5 are written on it. If both candidates fail a gate, stop and ask the founder.
- `httpserver/go.mod`: `module go.g3deon.com/pkgs/httpserver`, `go 1.26.0`, no `toolchain` line; `require go.g3deon.com/pkgs/fault v0.0.0`, `go.g3deon.com/pkgs/fieldmask v0.0.0` (and `github.com/gofiber/fiber/v3` at the version in the design's results, only if Fiber wins); `replace go.g3deon.com/pkgs/fault => ../fault`, `replace go.g3deon.com/pkgs/fieldmask => ../fieldmask`. It does not require `logger`.
- Test modules: `go.g3deon.com/pkgs/tests/units/httpserver`, `go.g3deon.com/pkgs/tests/integration/httpserver`, `go.g3deon.com/pkgs/tests/bench/httpserver`; `go 1.26.0`, no `toolchain`. The unit and integration modules require `httpserver`, `fault`, `fieldmask` and `logger` (their logs are built with `logger.New`, so durations read `16ms`) at `v0.0.0`, each with its own `replace` to `../../../<module>` (Go ignores `httpserver`'s `replace`). The bench module requires only the candidates and imports no sibling. No `go.work`. Fiber v3.7.0's own `go.mod` says `go 1.26.0` (checked 2026-11-29); if a later version raises it, stay on the latest one that does not and record it.
- Only `httpserver/engine.go` imports Fiber, or, if `net/http` wins, uses `http.Server`, `http.ServeMux`, `http.ResponseWriter` and `*http.Request`. No exported identifier, parameter or return type names Fiber; `net/http` types appear in the API only in `Server.Test`. `http.StatusX` constants may be used anywhere (they are ints).
- Tests never live in `httpserver/`; all use only the public API (`package httpserver_test`). Standard `testing` only; no testify, no mocks. Tables `tests`/`tt`/`give*`/`want*`, each case in `t.Run`; no table when assertions branch. Errors checked with `fault.Is`.
- Unit tests touch no network: they use `srv.Test`. Integration tests start with `//go:build integration` and listen only on `127.0.0.1:0`.
- Test modules `Define` only codes `30101`–`30199` (module `301`), each once per module.
- Never `fmt.Errorf` or `errors.New` for an error that leaves a function. Fault codes exactly as the design's table (`90101`–`90112`, vars, kinds, messages). Panics only where the design says (nil logger, bad pattern, conflicting route, registration after start, `JSON` outside 2xx, `Page` of a non-slice, `Start` twice).
- No client-chosen text unbounded in a log or an answer: path ≤ 256 bytes, origin ≤ 256, unknown field name ≤ 64 (cut at a byte boundary that keeps UTF-8 valid), `updateMask` refused over 1024 bytes.
- Files `snake_case.go`; comments say why; English; no README outside the root and `docs/`.
- Every test run uses `-race`. `just check` from the repository root passes at the end of every task; `just integration` too from Task 5 on.

## Review Focus

- A failure fault carrying `Fields`, `Metadata{"retryAfter": "5"}` and a context pair `"token", "s3cr3t"`: the answer is exactly `{"code":10,"message":"Unavailable"}`, no `Retry-After`, and `s3cr3t` appears nowhere in the body (Task 2 `TestError_Failure_SendsOnlyKind`).
- A client sending its own `X-Request-ID: attacker`: the answer's `X-Request-ID` is a fresh 32-hex value and the log's `correlationID` matches it (Task 2 `TestRequestID_ClientValueIgnored`).
- A 10 000-byte unknown JSON field name and a 10 000-byte `updateMask`: the log's `field` pair is ≤ 64 bytes, the mask is refused as `Too long` before parsing (Task 3 `TestDecode_LongUnknownField_CutInLog`, `TestUpdateMask_TooLong_Refused`).
- A `PATCH` with mask `bill.city` and a body without `bill`, on a type where `Bill` is `*address`: no panic, `Bill` stays nil, `Covers("bill.city")` is true (Task 3 `TestUpdateMask_CoveredPathUnderNilParent_NoPanic`).
- A browser `POST` with `Sec-Fetch-Site: cross-site` to a server with no origins configured is `403 90106`, while the same `POST` with neither `Sec-Fetch-Site` nor `Origin` (the CLI) passes (Task 4 `TestCrossSite_Writes`).

---

### Task 1: The engine benchmark

**Files:**
- Create: `tests/bench/httpserver/go.mod`, `go.sum`
- Create: `tests/bench/httpserver/benchkit/benchkit.go` (gates, benchmarks, the client, the shared chain pieces, given a `Candidate`)
- Create: `tests/bench/httpserver/nethttp/nethttp_test.go`, `tests/bench/httpserver/fiber/fiber_test.go`
- Create: `tests/bench/httpserver/probe/nethttp/main.go`, `tests/bench/httpserver/probe/fiber/main.go` (each starts only that engine's server, for the `modules` finding)
- Modify: `docs/superpowers/specs/2026-11-29-httpserver-design.md` (the "Results" section)

**Interfaces:**
- Consumes: nothing from the package (it does not exist yet).
- Produces: the winning engine, its version, and the engine settings that passed the gates, recorded in the design for Tasks 2–5.

`benchkit.Candidate` is `struct{ Name string; New func(log *slog.Logger) Server }` and `Server` is `interface{ Listen(addr string) (net.Addr, error); Shutdown(ctx context.Context) error; Test(req *http.Request) (*http.Response, error) }`. Each candidate builds the same routes on its engine: `GET /orders/{id}` (id `0` returns a `NotFound` fault; else a 5-field order), `GET /orders/count` (registered after `{id}`), `POST /orders` (strict decode, echo `201`), `GET /echo/{v}` (returns the param), `GET /keep/{v}` (stores param, `q` query and `X-K` header in a slice for gate 2), `GET /panic`, `GET /slow?ms=<n>` (sleeps `n` ms, default 5000, returning early when its context ends). Every answer goes through the same chain, written once in `benchkit` against two small adaptors (read request, write status/headers/body): a 32-hex request ID, the five security headers of the design, a JSON `slog` line on `io.Discard` at `info` (`warn` for the fault), recovery, the envelope via `encoding/json` in one buffered write with `Content-Length`, a body limit of 1 MiB. Strict decode is `json.Decoder` with `DisallowUnknownFields` plus a trailing-data check, for both. The envelope's numbers (`90101`, `90102`, `12`) are written by `benchkit` itself; it imports no `fault`. Each adaptor routes as the package would ship: Fiber's routes registered most specific first, and on both an unclean path (`//`, `.` or `..` segments) answered `90101` by the chain before the engine can redirect it.

- [ ] **Step 1: Create the module.** Require the latest `github.com/gofiber/fiber/v3` (`go list -m -versions github.com/gofiber/fiber/v3`; `v3.7.0` on 2026-11-29); `go mod tidy`. API details (config fields, `Test`'s config, immutability, shutdown) come from Fiber's documentation for that version, never from memory.

- [ ] **Step 2: Write `RunGates(t *testing.T, c Candidate)`**, called by each package's `TestGates`. Each check logs one line `gate <engine> <name>: pass` or `gate <engine> <name>: FAIL <why>` (`finding <engine> <name>: <value>` for findings) and never fails the test:

```go
// gate envelope_everywhere: over the wire, GET /nope → 404 envelope code 90101; DELETE /orders/1 → 404 code 90101;
//   GET /orders//1 and GET /orders/../orders/1 → 404 code 90101 (no 3xx);
//   GET /panic → 500 code 12; POST /orders with a 1 MiB + 1 byte body → 400 code 90102; each has X-Request-ID (32 hex)
// gate strings_stable: 200 concurrent GET /keep/v<i>?q=q<i> with X-K: k<i>; after all answered, every stored triple
//   still equals ("v<i>", "q<i>", "k<i>")
// gate literal_beats_param: GET /orders/count answers the count route, not {id}
// gate param_decoded: GET /echo/a%20b → data "a b"
// gate graceful_shutdown: start GET /slow?ms=1000, call Shutdown(5 s) after 100 ms → the request gets 200,
//   a new dial after Shutdown began fails
// gate shutdown_deadline: GET /slow in flight, Shutdown with a 100 ms deadline returns a non-nil error within 1 s
// gate in_memory_test: Test(GET /orders/42) and the same over the wire give the same status and body
// finding disconnect_cancels: a client closes its connection during GET /slow; "yes" if the handler's context
//   ended within 1 s, else "no"
// finding modules: the number of modules in `go list -deps -f '{{.Module}}' ./<engine>/probe` (a tiny main that
//   starts only that engine's server), unique, non-empty
```

- [ ] **Step 3: Write `RunBenchmarks(b *testing.B, c Candidate)`**, called by each package's `BenchmarkEngine`: sub-benchmarks `GetJSON`, `PostJSON` (a ~300-byte body), `ErrorPath` (`GET /orders/0`), each `Serial` and `Parallel` (`b.RunParallel`, one keep-alive TCP connection per goroutine). The client writes raw HTTP/1.1 and reads the status line, headers and exactly `Content-Length` bytes; it calls `b.Fatalf` on a wrong status or a body length different from the one measured on the first request.

- [ ] **Step 4: Run** `just bench httpserver` (the recipe exists). Expected: exit 0, one gate line per gate per engine, benchmark output for both.

- [ ] **Step 5: Pick the winner by the design's rule** (every gate passed; lowest geometric mean of median `ns/op` of the three `Parallel` benchmarks; within 10% `net/http` wins). Record under "Results": date, machine, Go and Fiber versions, every gate and finding line per engine, a table of median `ns/op`, `B/op`, `allocs/op` per benchmark and engine, the two scores, the winner, and the settings that passed (`Immutable`, body limit, test timeout for Fiber; `ReadHeaderTimeout` etc. for `net/http`).

- [ ] **Step 6: `just check` passes; commit**

```bash
git add tests/bench/httpserver docs/superpowers/specs/2026-11-29-httpserver-design.md
git commit -m "test(httpserver): the engine benchmark and its results"
```

---

### Task 2: Server, routes, answers and the chain

**Files:**
- Create: `httpserver/go.mod`, `doc.go` (one paragraph for now), `faults.go`, `config.go`, `server.go`, `router.go`, `ctx.go`, `answer.go`, `chain.go`, `health.go`, `engine.go`
- Create: `tests/units/httpserver/go.mod`, `helpers_test.go`, `config_test.go`, `routes_test.go`, `answers_test.go`, `logs_test.go`, `health_test.go`
- Modify: `docs/ERRORS.md` (the `### 901 httpserver` section: the design's twelve rows with the Details column)

**Interfaces:**
- Consumes: the winner and its settings (Task 1).
- Produces: `Config` (fields, tags and defaults exactly as the design), `New(cfg Config, logger *slog.Logger, opts ...Option) (*Server, error)`, `type Option func(*options)`, `WithReadyCheck(name string, check func(context.Context) error) Option`, `(*Server).Group(prefix string, mw ...Middleware) *Router`, `Routes() []Route`, `Test(req *http.Request) (*http.Response, error)`; `Route{Method, Pattern string}`; `Handler`, `Middleware`; `Router` with `Group`, `Get`, `Post`, `Put`, `Patch`, `Delete`; `Ctx` with `Context`, `Method`, `Param`, `Query`, `Header`, `SetHeader`, `CorrelationID`, `JSON`, `Page`; the twelve fault vars; internally `answerError(c *Ctx, err error)` and the per-request state the later tasks extend (principal, written flag, the request's body reader).

`helpers_test.go` (shared by every unit test file):

```go
var (
	errOrderNotFound = fault.Define(30101, fault.NotFound, "Order not found")
	errUpstream      = fault.Define(30102, fault.Unavailable, "Upstream down")
	errTooMany       = fault.Define(30103, fault.ResourceExhausted, "Too many requests")
	errInvalidOrder  = fault.Define(30104, fault.InvalidArgument, "The order is invalid")
	errDenied        = fault.Define(30105, fault.Unauthenticated, "Bad token")
)
type syncBuffer struct{ mu sync.Mutex; b bytes.Buffer }      // io.Writer safe for concurrent writes; Lines() []map[string]any
func newServer(t *testing.T, cfg httpserver.Config, opts ...httpserver.Option) (*httpserver.Server, *syncBuffer)
                                                              // logger.New(buf, logger.Config{Level: "debug"}) (JSON)
type apiError struct{ Code int; Message string; Fields, Metadata map[string]string }
type envelope struct{ Data, Meta json.RawMessage; Error *apiError }
type result struct{ Status int; Header http.Header; Body string; Env envelope }
func do(t *testing.T, srv *httpserver.Server, method, target, body string, headers ...string) result
                                                              // httptest.NewRequest, srv.Test, read all; headers are name, value pairs;
                                                              // a "Host" pair sets req.Host (Go ignores a Host header field)
```

- [ ] **Step 1: Create the modules, `faults.go` and `doc.go`**; add the 901 section to `docs/ERRORS.md`.

- [ ] **Step 2: Write the failing tests**

```go
// config_test.go
func TestNew_ZeroConfig_Works(t *testing.T)          // New(Config{}, log) → nil error; GET /health → 200
func TestNew_NilLogger_Panics(t *testing.T)          // recover() != nil
func TestNew_InvalidConfig(t *testing.T)
// table giveCfg / wantSetting / wantReason; each fault.Is(err, httpserver.ErrInvalidConfig) and err.Error() contains
// "setting=<wantSetting> reason=<wantReason>" and never the bad value:
//   Origins{"*"} → origins, wildcard;  Origins{"http://app.example"} → origins, http outside loopback;
//   Origins{"https://app.example/path"} → origins, not scheme://host[:port];  Origins{"app.example"} → same;
//   TrustedProxies{"10.0.0"} → trustedProxies, not an IP or CIDR prefix;  BodyLimit -1 → bodyLimit, negative;
//   ShutdownTimeout -1s → shutdownTimeout, negative
// and Origins{"http://localhost:5173", "http://127.0.0.1:3000", "http://[::1]:8080", "https://app.example"} → nil

// routes_test.go
func TestRoutes_ParamAndPrecedence(t *testing.T)
// Get("/orders/{id}") echoing Param("id") registered BEFORE Get("/orders/count") answering "count":
//   GET /orders/count → data "count";  GET /orders/42 → data "42";  GET /orders/a%20b → data "a b"
func TestRoutes_GroupPrefixAndRoot(t *testing.T)
// Group("/api/v1/orders").Post("/", h) → POST /api/v1/orders → 2xx; POST /api/v1/orders/ → 404 code 90101
func TestRoutes_Unmatched_404(t *testing.T)
// table: GET /nope, DELETE /orders/1 (only GET registered), GET /orders//1, GET /orders/../orders/1 → 404, Env.Error.Code 90101,
// message "Route not found"; and HEAD /orders/1 → 404 (status only: a HEAD answer has no body)
func TestRoutes_InvalidPattern_Panics(t *testing.T)
// table: "orders", "/orders/", "/a//b", "/a/{}", "/a/{1x}", "/a/*", "/a/{id}x", "/a/..", "/a/." → panics
func TestRoutes_Conflict_Panics(t *testing.T)
// table pairs: ("/a/{id}", "/a/{key}"), ("/a/{x}/b", "/a/b/{y}"), ("/a", "/a"), ("/health", —registered by New) → second panics;
// ("/a/{id}" GET, "/a/{id}" POST) → no panic
func TestRoutes_AfterFirstTest_Panics(t *testing.T)  // do(GET /health), then Get("/x") panics
func TestRoutes_List(t *testing.T)
// Post("/b"), Get("/a/{id}"), Get("/b") → Routes() == [{GET /a/{id}} {GET /b} {POST /b} {GET /health} {GET /ready}] sorted by Pattern then Method
func TestMiddleware_Order(t *testing.T)
// group mw "g", nested group mw "n", route mw "r" and the handler each append their name to a slice the test closes over
// → the slice is ["g", "n", "r", "handler"]

// answers_test.go
func TestJSON_Envelope(t *testing.T)
// c.JSON(201, map[string]string{"id": "42"}) → 201, Content-Type "application/json", Body exactly `{"data":{"id":"42"},"error":null}`,
// Content-Length == len(Body)
func TestJSON_Non2xx_Panics_Answers500(t *testing.T)  // c.JSON(404, x) and c.JSON(204, x) → 500, code 12
func TestPage(t *testing.T)
// c.Page([]int{1,2}, "t2") → Body `{"data":[1,2],"meta":{"nextPageToken":"t2"},"error":null}`;
// c.Page([]int(nil), "") → `{"data":[],"meta":{"nextPageToken":""},"error":null}`; c.Page(3, "") → 500
func TestNilWithoutAnswer_204(t *testing.T)          // handler returns nil → 204, Body ""
func TestError_ExpectedFault(t *testing.T)
// fault.Wrap(fault.Fields{"items": "At least one item"}, errInvalidOrder, "orderID", 7) → 400,
// Body exactly `{"data":null,"error":{"code":30104,"message":"The order is invalid","fields":{"items":"At least one item"}}}`
func TestError_StatusByKind(t *testing.T)
// table giveCode (each kind itself, fault.New(fault.NotFound) ...) → wantStatus, and Env.Error.Code == the kind's number:
// NotFound 404, InvalidArgument 400, AlreadyExists 409, Unauthenticated 401, PermissionDenied 403, FailedPrecondition 422,
// ResourceExhausted 429, Canceled 499, DeadlineExceeded 504, Unavailable 503, Unimplemented 501, Internal 500, Aborted 409
func TestError_Failure_SendsOnlyKind(t *testing.T)
// fault.Wrap(fault.Fields{"x": "y"}, errUpstream, "token", "s3cr3t", fault.Metadata{"retryAfter": "5"}) → 503,
// Body exactly `{"data":null,"error":{"code":10,"message":"Unavailable"}}`, Header "Retry-After" == "",
// !strings.Contains(Body, "s3cr3t")
func TestError_PlainError_Internal(t *testing.T)     // errors.New("pq: secret") → 500, `{"code":12,"message":"Internal server error"}`, no "pq"
func TestError_RetryAfter(t *testing.T)              // fault.New(errTooMany, fault.Metadata{"retryAfter": "30"}) → 429, Retry-After "30", metadata sent
func TestPanic_AnswersInternal(t *testing.T)         // panic("boom") → 500 code 12; panic(nil) → 500 code 12
func TestErrorAfterAnswer_AnswerStands(t *testing.T) // c.JSON(200, "ok") then return errUpstream fault → 200, data "ok", one failed log line with status 200
func TestSecurityHeaders_OnEveryAnswer(t *testing.T)
// table: a 200, a 404 (unmatched), a 500 (panic) → each has the design's five headers with their exact values
func TestRequestID_Fresh(t *testing.T)               // two requests → two X-Request-ID values matching ^[0-9a-f]{32}$, different
func TestRequestID_ClientValueIgnored(t *testing.T)  // X-Request-ID: attacker → answer's differs, matches the regexp, equals the log's correlationID
func TestCtx_CorrelationID_MatchesHeader(t *testing.T) // handler returns c.CorrelationID() as data → equals the header

// logs_test.go
func TestLog_Completed(t *testing.T)
// GET /orders/42 on pattern /orders/{id} → exactly one line: msg "http.request.completed", level "INFO", correlationID,
// method "GET", route "/orders/{id}", status 200, duration a string ending in "s" (e.g. "41µs")
func TestLog_Failed_Expected_Warn(t *testing.T)       // errOrderNotFound → one line, "http.request.failed", "WARN", error.code 30101, status 404
func TestLog_Failed_Failure_Error(t *testing.T)       // errUpstream → "ERROR", error.code 30102
func TestLog_Panic_HasStack(t *testing.T)             // panic → "ERROR", error.code 90108, error.panic "boom", error.stack non-empty
func TestLog_Unmatched_PathCut(t *testing.T)          // GET "/" + 1000 × "a" → route "", error.path length 256
func TestLog_OneLinePerRequest_Concurrent(t *testing.T) // 50 concurrent requests → 50 lines, 50 distinct correlationIDs

// health_test.go
func TestHealth(t *testing.T)                         // GET /health → 200 `{"data":{"status":"ok"},"error":null}`; its log line is DEBUG
func TestReady_ChecksInOrder(t *testing.T)
// WithReadyCheck("db", ok), WithReadyCheck("broker", fails with errors.New("x")), WithReadyCheck("cache", records a call)
// → 503, code 10; log ERROR with error.code 90107, error.check "broker"; "cache" never called
func TestReady_AllPass(t *testing.T)                  // → 200, same body as /health
```

- [ ] **Step 3: Run and see them fail.** Run: `cd tests/units/httpserver && go test -race ./...` → FAIL (undefined `httpserver.New`, ...).

- [ ] **Step 4: Implement.** `router.go` validates patterns, keeps routes per method, and panics on conflicts by the design's rule (same segment count; overlap when every position is equal or one side is a parameter; one is more specific when, at every differing position, it has the literal). `chain.go` builds the fixed chain of the design's "The request's chain" (origins are a pass-through until Task 4). `answer.go` maps kind → status as in the design, writes the envelope in one buffered write with `Content-Length`, and is the only place a status is chosen for an error. `engine.go` adapts the winner, with the settings the design's results name; it hands every request (matched or not) to the chain so the engine never answers on its own.

- [ ] **Step 5: Run and see them pass.** Run: `cd tests/units/httpserver && go test -race -count=1 ./...` → PASS.

- [ ] **Step 6: `just check` passes; commit**

```bash
git add httpserver tests/units/httpserver docs/ERRORS.md
git commit -m "feat(httpserver): routes, the envelope, error answers and the request chain"
```

---

### Task 3: Bodies, query parameters and update masks

**Files:**
- Create: `httpserver/decode.go`
- Create: `tests/units/httpserver/decode_test.go`, `tests/units/httpserver/mask_test.go`

**Interfaces:**
- Consumes: `Ctx`, the chain, `answerError`, the fault vars, `BodyLimit` (Task 2); `fieldmask.Parse`, `Mask.IsEmpty`, `Mask.Keep`, `Mask.Covers`.
- Produces: `(*Ctx).Decode(v any) error`, `(*Ctx).QueryInt(name string, def int) (int, error)`, `(*Ctx).UpdateMask(v any) (fieldmask.Mask, error)`.

Shared types in `decode_test.go`: `type address struct{ City string `json:"city"`; Zip string `json:"zip"` }`, `type order struct{ Name string `json:"name"`; Qty int `json:"qty"`; Ship address `json:"ship"`; Bill *address `json:"bill"` }`. Each test mounts one route whose handler decodes into `order` and returns it with `c.JSON(200, ...)` or returns the error.

- [ ] **Step 1: Write the failing tests**

```go
// decode_test.go
func TestDecode_Valid(t *testing.T)    // `{"name":"a","qty":2,"ship":{"city":"Lima"}}`, Content-Type "application/json; charset=utf-8" → 200, fields set
func TestDecode_Refused(t *testing.T)
// table giveContentType / giveBody → 400, code 90102, wantFields (exact map):
//   "text/plain", `{}`                          → {"body": "Expected application/json"}
//   "",           `{}`                          → {"body": "Expected application/json"}
//   json, ""                                    → {"body": "Required"}
//   json, `{"name":`                            → {"body": "Malformed JSON"}
//   json, `{"nmae":"a"}`                        → {"body": "Unknown field"}
//   json, `{"qty":"two"}`                       → {"qty": "Wrong type"}
//   json, `{"ship":{"city":5}}`                 → {"ship.city": "Wrong type"}
//   json, `[1]`                                 → {"body": "Wrong type"}
//   json, `{"name":"a"} {"name":"b"}`           → {"body": "Trailing data"}
// and `{"name":"a"}   \n` → 200 (whitespace after the value is fine)
func TestDecode_TooLarge(t *testing.T)
// BodyLimit 64; a 65-byte valid JSON body → 400, fields {"body": "Too large"}, metadata {"maxBytes": "64"}; a 64-byte one → 200
func TestDecode_LongUnknownField_CutInLog(t *testing.T)
// `{"` + 10000 × "x" + `":1}` → 400 fields {"body": "Unknown field"}; the log's error.field has length 64; Body does not contain "xxxx"
func TestDecode_FaultFromUnmarshal_Unchanged(t *testing.T)
// a type whose UnmarshalJSON returns fault.New(errInvalidOrder) → 400, code 30104
func TestDecode_NotPointer_Internal(t *testing.T)  // c.Decode(order{}) → 500 code 12; log error.code 90109
func TestQueryInt(t *testing.T)
// table giveQuery → want / wantFields: "" → 10 (def); "?n=" → 10; "?n=5" → 5; "?n=-3" → -3;
// "?n=five" → 400 code 90103 {"n": "Not an integer"}; "?n=99999999999999999999" → same

// mask_test.go  (route PATCH /orders/{id}: Decode, UpdateMask, then c.JSON(200, struct{Order order; Paths []string; CoversBillCity bool}))
func TestUpdateMask_KeepsOnlyNamed(t *testing.T)
// ?updateMask=name,ship.city with `{"name":"","qty":3,"ship":{"city":"Lima","zip":"1"}}` → Order{Name:"", Qty:0, Ship:{City:"Lima"}}, Paths ["name","ship.city"]
func TestUpdateMask_Missing(t *testing.T)
// table: no parameter, "?updateMask=", "?updateMask=,", "?updateMask=%20" → 400 code 90103, fields {"updateMask": "Required"}
func TestUpdateMask_Malformed(t *testing.T)  // ?updateMask=a..b → 400 code 91601, fields {"a..b": "Malformed path"}
func TestUpdateMask_Unknown(t *testing.T)    // ?updateMask=nmae,ship.ctiy → 400 code 91601, fields {"nmae": "Unknown field", "ship.ctiy": "Unknown field"}
func TestUpdateMask_TooLong_Refused(t *testing.T)
// updateMask of 1025 bytes ("a," repeated, then "a") → 400 code 90103 {"updateMask": "Too long"}; exactly 1024 bytes of valid paths → not "Too long"
func TestUpdateMask_CoveredPathUnderNilParent_NoPanic(t *testing.T)
// ?updateMask=bill.city with `{"name":"x"}` → 200, Order.Bill == nil, CoversBillCity true
func TestUpdateMask_UnsupportedType_Internal(t *testing.T)
// a request type with an embedded struct without a json name, ?updateMask=name → 500 code 12; log error.code 91603
```

- [ ] **Step 2: Run and see them fail.** Run: `cd tests/units/httpserver && go test -race -run 'TestDecode|TestQueryInt|TestUpdateMask' ./...` → FAIL.

- [ ] **Step 3: Implement `decode.go`.** The body is read through a reader bounded to `BodyLimit + 1` bytes (or the engine's own limit when Task 1 recorded one, mapped to the same fault); `json.Decoder` with `DisallowUnknownFields`, then `dec.More()`/a second `Decode` returning `io.EOF` for the trailing check. The unknown field's name comes from the decoder's error text (`json: unknown field "<name>"`); the wrong-type path from `*json.UnmarshalTypeError.Field` (empty → `body`). An error from `json` that is or wraps a fault (`fault.Is(err, fault.CodeOf(err))`, false only for a plain error) is returned unchanged. `UpdateMask` follows the design's four steps in order, the length check first.

- [ ] **Step 4: Run and see them pass.** Run: `cd tests/units/httpserver && go test -race -count=1 ./...` → PASS.

- [ ] **Step 5: `just check` passes; commit**

```bash
git add httpserver tests/units/httpserver
git commit -m "feat(httpserver): strict bodies, query integers and update masks"
```

---

### Task 4: Access and origins

**Files:**
- Create: `httpserver/access.go`, `httpserver/origins.go`
- Modify: `httpserver/chain.go`, `httpserver/server.go`, `httpserver/ctx.go`
- Create: `tests/units/httpserver/access_test.go`, `tests/units/httpserver/origins_test.go`

**Interfaces:**
- Consumes: the chain, `Ctx`, `Config.Origins`, the fault vars (Task 2).
- Produces: `type Principal interface{ Can(permission string) bool }`, `type Authenticator func(c *Ctx) (Principal, error)`, `WithAuthenticator(a Authenticator) Option`, `(*Ctx).Principal() Principal`, `Authenticated() Middleware`, `Require(permission string) Middleware`; the origins step of the chain.

Test principal: `type user struct{ id int64; perms []string }` with `Can` checking `slices.Contains`. Test authenticator: `Authorization: Bearer good` → `user{7, ["orders.read"]}`; `Bearer bad` → `fault.New(errDenied)`; absent → `nil, nil`.

- [ ] **Step 1: Write the failing tests**

```go
// access_test.go
func TestAuth_AnonymousPassesWithoutGuard(t *testing.T) // no header, route without guard → 200, handler sees Principal() == nil
func TestAuth_BadCredential(t *testing.T)               // Bearer bad → 401 code 30105
func TestAuthenticated(t *testing.T)
// table giveAuth → wantStatus/wantCode: "" → 401/90104; "Bearer good" → 200 and the handler's Principal().(user).id == 7
func TestRequire(t *testing.T)
// Require("orders.read"): "" → 401/90104; good → 200.  Require("orders.write"): good → 403/90105, log error.permission "orders.write"
func TestAuth_NotRunOnUnmatched(t *testing.T)            // an authenticator that counts calls; GET /nope → 404, count 0
func TestAuth_NotRunOnHealth(t *testing.T)               // same counter; GET /health, /ready → count 0

// origins_test.go  (Origins {"https://app.example", "http://localhost:5173"})
func TestPreflight_Allowed(t *testing.T)
// OPTIONS /orders, Origin https://app.example, Access-Control-Request-Method POST → 204, Body "",
// Access-Control-Allow-Origin "https://app.example", Allow-Methods "GET, POST, PUT, PATCH, DELETE",
// Allow-Headers "Authorization, Content-Type", Max-Age "600", Vary contains "Origin", no Access-Control-Allow-Credentials
func TestPreflight_Refused(t *testing.T)                 // Origin https://evil.example → 403 code 90106, no Access-Control-Allow-Origin
func TestCORS_SimpleRequest(t *testing.T)
// GET /orders/1 with Origin https://app.example → Allow-Origin set, Expose-Headers "X-Request-ID, Retry-After, Location";
// with Origin https://evil.example (GET) → 200, no Allow-Origin (reads are not refused, only not shared)
func TestCrossSite_Writes(t *testing.T)
// server with Origins nil; POST /orders (handler returns 204):
//   giveHeaders                                                    → wantStatus
//   (none)                                                         → 204   (CLI, curl)
//   Sec-Fetch-Site: same-origin                                    → 204
//   Sec-Fetch-Site: none                                           → 204
//   Sec-Fetch-Site: cross-site                                     → 403, code 90106
//   Origin: https://evil.example, Host: api.example                → 403
//   Origin: https://api.example, Host: api.example                 → 204
// and on the Origins server, Sec-Fetch-Site: cross-site + Origin: https://app.example → 204
func TestCrossSite_LongOriginCut(t *testing.T)           // Origin "https://" + 1000 × "a" + Sec-Fetch-Site cross-site → 403; log error.origin length 256
```

- [ ] **Step 2: Run and see them fail.** Run: `cd tests/units/httpserver && go test -race -run 'TestAuth|TestRequire|TestPreflight|TestCORS|TestCrossSite' ./...` → FAIL.

- [ ] **Step 3: Implement** `access.go` (the authenticator runs after routing, on matched project routes only; the principal is stored on the `Ctx`) and `origins.go` (the design's "Origins": preflight answered before routing; the allow headers on any answer to an allowed origin, errors included; cross-site writes refused by the stated rule). Origins are compared exactly, after the config check of Task 2.

- [ ] **Step 4: Run and see them pass.** Run: `cd tests/units/httpserver && go test -race -count=1 ./...` → PASS.

- [ ] **Step 5: `just check` passes; commit**

```bash
git add httpserver tests/units/httpserver
git commit -m "feat(httpserver): the authenticator, guards, origins and cross-site writes"
```

---

### Task 5: Lifecycle, client address, docs and examples

**Files:**
- Create: `httpserver/lifecycle.go`
- Modify: `httpserver/ctx.go` (`ClientIP`), `httpserver/doc.go`, `httpserver/engine.go`
- Create: `tests/integration/httpserver/go.mod`, `lifecycle_test.go`, `client_ip_test.go`
- Create: `tests/units/httpserver/example_test.go`
- Create or modify: `docs/CONVENTIONS.md` (the examples rule, verbatim from the design), `docs/README.md` (link it)

**Interfaces:**
- Consumes: everything above; `Config` timeouts, `TrustedProxies`.
- Produces: `(*Server).Start() error`, `Addr() net.Addr`, `Shutdown(ctx context.Context) error`, `Run(ctx context.Context) error`, `(*Ctx).ClientIP() string`.

Integration tests use `Config{Address: "127.0.0.1:0"}` and a plain `http.Client` against `"http://" + srv.Addr().String()`.

- [ ] **Step 1: Write the failing integration tests** (`//go:build integration`)

```go
// lifecycle_test.go
func TestStart_ServesAndLogsListening(t *testing.T)   // Start → nil, Addr() non-nil, GET /health → 200; log "http.server.listening" with address
func TestStart_AddressTaken(t *testing.T)             // second server on the first's Addr → fault.Is(err, httpserver.ErrListen), err contains "address="
func TestStart_Twice_Panics(t *testing.T)
func TestShutdown_BeforeStart_Nil(t *testing.T)
func TestShutdown_WaitsForInFlight(t *testing.T)
// handler sleeps 300 ms; request started; Shutdown(ctx 5 s) after 50 ms → nil; the request got 200; a new request fails to connect;
// log "http.server.stopped"
func TestShutdown_Deadline(t *testing.T)
// handler blocks until its context ends or 5 s; Shutdown(ctx with 100 ms deadline) → fault.Is(err, httpserver.ErrShutdownTimeout) within 1 s
func TestShutdown_ConfigTimeoutWins(t *testing.T)     // ShutdownTimeout 100ms, Shutdown(context.Background()) with a blocked handler → ErrShutdownTimeout within 1 s
func TestRun_StopsOnCancel(t *testing.T)               // go Run(ctx); wait for /health 200; cancel → Run returns nil within 1 s
func TestBodyLimit_OverTheWire(t *testing.T)           // BodyLimit 1024, a 4 KiB POST → 400 code 90102 fields {"body": "Too large"}
                                                       // (a small overshoot, so the client reads the answer before the server closes)

// client_ip_test.go  (route returns c.ClientIP())
func TestClientIP(t *testing.T)
// table giveTrusted / giveXFF → want:
//   nil, "" → "127.0.0.1";  nil, "203.0.113.9" → "127.0.0.1" (peer not trusted);
//   {"127.0.0.1"}, "203.0.113.9" → "203.0.113.9";  {"127.0.0.0/8"}, "198.51.100.1, 203.0.113.9" → "203.0.113.9";
//   {"127.0.0.1", "203.0.113.9"}, "198.51.100.1, 203.0.113.9" → "198.51.100.1";
//   {"127.0.0.1"}, "198.51.100.1, 127.0.0.1" → "198.51.100.1" (rightmost untrusted);
//   {"127.0.0.0/8", "10.0.0.0/8"}, "10.0.0.1, 10.0.0.2" → "10.0.0.1" (every entry trusted: leftmost);
//   {"127.0.0.1"}, "not-an-ip" → "127.0.0.1"
```

- [ ] **Step 2: Run and see them fail.** Run: `cd tests/integration/httpserver && go test -race -tags integration ./...` → FAIL.

- [ ] **Step 3: Implement** `lifecycle.go` (`Start` binds with `net.Listen("tcp", addr)` synchronously, then serves in a goroutine; a serving error after start is logged `http.server.failed`; `Shutdown` uses the earlier of `ctx`'s deadline and `ShutdownTimeout`, closes all connections past it and returns `fault.New(ErrShutdownTimeout, "timeout", d)`; `Run` per the design) and `ClientIP` with `net/netip` (IPv4-mapped unmapped).

- [ ] **Step 4: Run and see them pass.** Run: `just integration` → PASS.

- [ ] **Step 5: Write `example_test.go`** (unit module): `Example` (a group with `Authenticated`, a `POST` that decodes and answers `201` with `JSON`; driven by `srv.Test`; prints status and body; `// Output:`), `Example_error` (a handler returning an expected fault and one returning a failure; prints both bodies), `Example_updateMask` (the nil-parent rule: a `PATCH` type with a value `Ship` and a pointer `Bill`; prints the kept body and `Covers`). The logger writes to `io.Discard`.

- [ ] **Step 6: Write `doc.go`**: what the package is; the handler shape; the chain's order; the status table by kind; the nil-parent rule for `PATCH` types; a usage block copied from `Example`; "Runnable examples: tests/units/httpserver/example_test.go". Write the examples rule into `docs/CONVENTIONS.md` (create it with a one-line heading if missing) and link it from `docs/README.md`.

- [ ] **Step 7: Run all.** Run: `just check && just integration` → PASS.

- [ ] **Step 8: Commit**

```bash
git add httpserver tests/units/httpserver tests/integration/httpserver docs/CONVENTIONS.md docs/README.md
git commit -m "feat(httpserver): lifecycle, client address, docs and examples"
```
