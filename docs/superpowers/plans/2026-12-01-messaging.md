# messaging Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `go.g3deon.com/pkgs/messaging` and `go.g3deon.com/pkgs/messaging/rabbitmq` let a program publish
events and consume them with at-least-once delivery, retries with backoff and a dead-letter queue. The
same rules hold in memory and on RabbitMQ, and one conformance suite proves it.

**Architecture:**
- **The core module** (`messaging`) holds the types, the settings, the faults (module 908) and
  `Process`, the one function that turns a handler's result into an action (ack, retry, dead letter,
  requeue).
- **`messaging/memory`** is the in-process broker.
- **`messaging/messagingtest`** holds `RunConformance` and a recording publisher.
- **The driver module** (`messaging/rabbitmq`) runs `Process`'s actions over AMQP 0-9-1:
  - a topic exchange;
  - quorum work queues, `<queue>.retry.<delay>` TTL queues that dead-letter back, and `<queue>.dlq`;
  - publisher confirms;
  - its own reconnection loop.

**Tech Stack:** Go 1.26, `go.g3deon.com/pkgs/fault` v0.1.0, `github.com/rabbitmq/amqp091-go` v1.17.0,
RabbitMQ 4.3.4 (`rabbitmq:4.3.4-alpine`) for integration tests.

**Spec:** `docs/superpowers/specs/2026-12-01-messaging-design.md`. Read it whole before any task: it is
the contract, and this plan only splits it. Read `CLAUDE.md`, `docs/CONVENTIONS.md`, `docs/ERRORS.md`
and `fault/doc.go` with it. For style, read `password/` and `snowflake/` (module files) and
`database/postgres` with `tests/integration/postgres` (driver and integration harness).

ROOT below is `/Users/eliasrosario/.t3/worktrees/pkgs/feat-messaging-678fb7ee435d9c9e` (branch
`feat/messaging`). Every command uses ROOT paths. Never run anything in `/Users/eliasrosario/Dev/g3deon/pkgs`.

## Global Constraints

- **Modules.** Every module has `go 1.26.0`.
  - `messaging/go.mod` requires `go.g3deon.com/pkgs/fault v0.1.0`, with NO `replace`.
  - `messaging/rabbitmq/go.mod` requires `go.g3deon.com/pkgs/fault v0.1.0`,
    `go.g3deon.com/pkgs/messaging v0.1.0` with `replace go.g3deon.com/pkgs/messaging => ../`, and
    `github.com/rabbitmq/amqp091-go v1.17.0`. The replace stays until the founder tags
    `messaging/v0.1.0`; the handoff says so.
  - The test modules (`tests/units/messaging`, `tests/units/rabbitmq`, `tests/integration/rabbitmq`,
    `tests/bench/messaging`) are named `go.g3deon.com/pkgs/tests/<level>/<name>`. They keep a `replace`
    for every sibling they use (`../../../messaging`, `../../../messaging/rabbitmq`, `../../../fault`).
  - Never `go.work`.
- **Do not edit these shared files** (five packages are built in parallel): `README.md`,
  `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`, `CLAUDE.md`. The `justfile` may change only by
  appending the `integration-rabbitmq` recipe at its end (Task 5). Do not edit `tools/`.
- **Faults.** Module 908, defined once in `messaging/faults.go`. The table is copied verbatim from the
  spec's "Faults" section (13 codes, 90801-90813).
  - `messaging/rabbitmq` defines no code.
  - Test files that need a code of their own define it as a package variable in the 30800-30899 range
    (as `tests/integration/postgres` does with 30461): `fault.Define` panics on a repeated number under
    `-count=2`.
  - `messagingtest` (a shipped package) defines NO code; it uses the kinds (`fault.NotFound`, ...).
- **Defaults.**
  - `Concurrency` 8, `HandlerTimeout` 30s, `RetryDelays` 1s,10s,1m,10m.
  - Exchange `events`, delivery limit 20.
  - Reconnection backoff 100 ms, doubling to 15 s, with ±20% jitter.
- **Limits.**
  - Names: `[A-Za-z0-9_-]+` segments joined by `.`, at most 200 bytes, with no `*` or `#`.
  - A queue may not have a last segment `dlq` or any segment `retry`. The exchange may not start with
    `amq.`.
  - An ID is 1-255 bytes of `!`-`~`. A body is at most 1048576 bytes.
  - A header key is non-empty and does not start with `x-messaging-` in any case.
  - A subscription has 1-64 topics (duplicates count once).
  - `Concurrency` is 1-256. `HandlerTimeout` is 1ms-15m. `RetryDelays` has 1-10 items, each 1ms-24h and
    a whole number of milliseconds.
  - A zero field takes its default.
- **Header names:** `x-messaging-topic`, `x-messaging-attempt`, `x-messaging-reason` (`permanent` |
  `exhausted`), `x-messaging-error` (decimal fault number), `x-messaging-queue`.
- **Queue names:** `q`, `q.dlq`, `q.retry.<n>s` (a whole number of seconds) or `q.retry.<n>ms`
  (otherwise). The arguments are exactly those in the spec's topology table.
- **Logs.** The event names and pairs are exactly the spec's "Logs" table. A body, a header value or a
  URL never appears in a log line or an error.
- **G3deon style.**
  - The `*slog.Logger` is injected; a nil logger panics with `"<package>: <Func> needs a *slog.Logger"`.
  - Comments say why. Files are `snake_case.go`. No README in a package.
  - Tests use standard `testing`, fakes not mocks, tables `tests`/`tt`/`give*`/`want*`, and `-race`.
- **TDD.** Write the tests first and see them fail for the right reason: a compile error naming the
  missing identifier, or an assertion. Then write the code.
- **Commits.** Every task ends with one commit on `feat/messaging`.
  - `git add` names explicit paths. Use a Conventional Commits subject.
  - The body ends with the line `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
  - Do not push.
- **Examples.** As `docs/CONVENTIONS.md` says, each package's `doc.go` has one usage block copied from
  an `Example` function and names the file it comes from.
- **Blind round.** A blind round follows the build. Every rule, reason word, header name and queue name
  a tester needs must be in `go doc -all` of the package concerned, not only in this plan.

## Review Focus

These are the failure modes most likely to bite a user, and the task that pins each one with a test.

1. **A move that is confirmed but not routed** (its delay queue or DLQ deleted) must not lose the
   message. The original stays unacked until the copy is both confirmed and not returned. Task 6:
   `TestRetry_DeletedDelayQueue`.
2. **A "not acked" confirmation from a channel that closed** is a lost connection, not a nack. Publish
   must send again on the next connection, not return `ErrPublish`. Task 7:
   `TestReconnect_PublishAndConsumeResume` (publish across a drop) and
   `TestReconnect_PublishInFlightResent`.
3. **A retry fanned out again**, to every queue bound to the topic instead of only the failing one.
   Task 3: conformance `RetryStaysInItsQueue` (runs on both implementations).
4. **The handlers' publisher closed before the handlers finish** during `Close`: a handler that
   publishes a follow-up event while `Close` drains must succeed. Task 3: conformance
   `CloseLetsHandlersPublish`.
5. **Secrets leaking into text.**
   - The URL's password in an error or a log: Task 5, `TestOpen_ClosedPort_NoPassword` (unit) and
     `TestOpen_WrongPassword` (integration).
   - An error's context pairs in a dead letter's headers: Task 2,
     `TestProcess_DeadLetterHoldsOnlyTheCode`; Task 3, conformance `DeadLetterHoldsNoErrorContext`.

---

### Task 1: The core module: settings, messages, subscriptions, faults

**Files:**
- Create: `messaging/go.mod`, `messaging/faults.go`, `messaging/config.go`, `messaging/message.go`,
  `messaging/subscription.go`, `messaging/broker.go` (the three interfaces and `Handler`),
  `messaging/names.go` (the shared name rule), `messaging/doc.go` (package comment without the usage
  block, which Task 4 adds).
- Create: `tests/units/messaging/go.mod`, `tests/units/messaging/config_test.go`,
  `tests/units/messaging/message_test.go`, `tests/units/messaging/subscription_test.go`,
  `tests/units/messaging/codes_test.go`.

**Interfaces (produces):**
- `type Message struct{ ID, Topic string; Body []byte; Headers map[string]string; Attempt int }`
- `type Handler func(ctx context.Context, msg Message) error`
- `type Subscription struct{ Queue string; Topics []string; Handler Handler }`
- `func (s Subscription) Validate() error`
- `type Publisher interface{ Publish(ctx context.Context, msg Message) error }`
- `type Subscriber interface{ Subscribe(ctx context.Context, sub Subscription) error }`
- `type Broker interface{ Publisher; Subscriber; Close(ctx context.Context) error }`
- `type Config struct{ Concurrency int; HandlerTimeout time.Duration; RetryDelays []time.Duration }`,
  with the spec's tags.
- `func (c Config) Resolve() (Config, error)`
- `func PrepareMessage(msg Message) (Message, error)`
- `func ValidName(s string) bool`: the name rule, exported because the driver checks its `Exchange`
  with it. Document that rule in its comment.
- The constants `HeaderTopic`, `HeaderAttempt`, `HeaderReason`, `HeaderError`, `HeaderQueue`.
- The 13 fault variables `ErrInvalidConfig` ... `ErrShutdownTimeout`.

- [ ] **Step 1: Write the failing tests** (package `messaging_test`)
  - **`codes_test.go`, `TestCodes`.** A table of all 13 codes: `Number()`, `Kind()` and `Message()`
    equal to the spec's table, e.g. `{messaging.ErrClosed, 90804, fault.FailedPrecondition, "The broker
    is closed"}`.
  - **`config_test.go`:**
    - `TestConfig_Tags`: via `reflect`, each field has exactly the spec's `env`, `yaml` and `default`
      tags. A rename would silently break programs' configuration.
    - `TestResolve_Defaults`: `Config{}.Resolve()` gives `8`, `30*time.Second` and
      `[]time.Duration{time.Second, 10*time.Second, time.Minute, 10*time.Minute}`.
    - `TestResolve_Boundaries`, a table. Accepted:
      - `Concurrency` 1 and 256;
      - `HandlerTimeout` 1ms and 15m;
      - one delay of 1ms; one of 24h; ten delays.

      Refused with `fault.Is(err, messaging.ErrInvalidConfig)` and the pair `setting` named in
      `err.Error()`:
      - `Concurrency` -1 and 257;
      - `HandlerTimeout` -1, 999µs and 15m+1ms;
      - eleven delays;
      - a delay of 0, -1s, 24h+1ms and 1500µs (not a whole number of milliseconds).
    - `TestResolve_DoesNotShareDelays`: changing the returned `RetryDelays[0]` does not change the input
      slice.
  - **`message_test.go`:**
    - `TestPrepareMessage_FillsID`: an empty ID becomes a value matching `^[0-9a-f]{32}$`, and two calls
      give different IDs. A given ID is kept as it is.
    - `TestPrepareMessage_Refusals`, a table. Each case gives `fault.Is(err, messaging.ErrInvalidMessage)`
      with `field=<Field>` in `err.Error()`:
      - Topic: `""`, `"a..b"`, `".a"`, `"a."`, `"a b"`, `"order.*"`, `"order.#"`, 201 bytes;
      - ID: 256 bytes, `"a b"`, `"\x7f"`;
      - Body: 1048577 bytes;
      - Headers: key `""`, key `"x-messaging-attempt"`, key `"X-Messaging-Foo"`.

      Accepted: a topic of exactly 200 bytes, a body of exactly 1048576 bytes, header
      `"x-correlation-id"`, and `"user.emailUpdated"`.
    - `TestPrepareMessage_NeverQuotesValues`: a topic `"s3cr3t*"` and a header key `"x-messaging-s3cr3t"`
      are refused, and neither `err.Error()` nor the `slog` JSON rendering of the error contains
      `"s3cr3t"`.
  - **`subscription_test.go`, `TestSubscriptionValidate`**, a table. Refused (`ErrInvalidSubscription`,
    `field` named):
    - Queue: `""`, `"orders.dlq"`, `"orders.retry.x"`, `"retry"`, `"a*"`, 201 bytes;
    - Topics: nil, 65 topics, one invalid topic;
    - Handler: nil.

    Accepted: `"orders.markPaid"` with 64 topics; a topic listed twice.
- [ ] **Step 2: Run** `cd ROOT/tests/units/messaging && go test ./...`. Expected: FAIL, does not compile
  (`undefined: messaging.Config` ...).
- [ ] **Step 3: Implement.**
  - **`faults.go`:** the 13 `fault.Define` calls, with a comment saying module 908, that none is for
    clients, and which are only log/header codes.
  - **`config.go`:** `Resolve` fills the zero fields, validates, and returns a copy (with a fresh delays
    slice). Refusals are `fault.New(ErrInvalidConfig, "setting", name, "reason", words)`, with reasons
    from a fixed set without digits: `below the minimum`, `above the maximum`, `too many`,
    `not whole milliseconds`.
  - **`names.go`:** `ValidName`, a hand-written byte loop, no regexp.
  - **`message.go`:** `PrepareMessage`, whose ID comes from `crypto/rand.Read` of 16 bytes, hex. A
    reason is one of `empty`, `too long`, `malformed`, `wildcard`, `not printable ASCII`, `too large`,
    `reserved prefix`.
  - **`subscription.go`:** `Validate`, with the reasons `empty`, `too long`, `malformed`,
    `reserved name`, `too many`, `missing`.
  - **`doc.go`:** what the package is, the delivery rules in short, the name rules and every reason word.
- [ ] **Step 4: Run** `cd ROOT/tests/units/messaging && go test -race -count=1 ./...`, then
  `gofmt -l ROOT/messaging ROOT/tests/units/messaging` and `go vet ./...` in both modules. Expected: PASS,
  no output from gofmt.
- [ ] **Step 5: Commit** `feat(messaging): messages, subscriptions, settings and the faults of module 908`.

### Task 2: Process, Permanent and JSON

**Files:**
- Create: `messaging/process.go` (`Process`, `Action`, `Outcome`), `messaging/permanent.go`,
  `messaging/json.go`.
- Create: `tests/units/messaging/process_test.go`, `tests/units/messaging/json_test.go`.

**Interfaces:**
- Consumes: Task 1's types and faults.
- Produces:
  - `func Process(ctx context.Context, cfg Config, sub Subscription, msg Message) Outcome`
  - `type Action int` with the constants `Ack`, `Retry`, `DeadLetter`, `Requeue` (`iota + 1`), and a
    `String()` giving `"ack"`, `"retry"`, `"deadLetter"`, `"requeue"`
  - `type Outcome struct{ Action Action; Delay time.Duration; Message Message; Err error }`
  - `func Permanent(err error) error`
  - `func JSON[T any](h func(ctx context.Context, msg Message, v T) error) Handler`

- [ ] **Step 1: Write the failing tests.** Use `cfg := messaging.Config{Concurrency: 1, HandlerTimeout:
  time.Second, RetryDelays: []time.Duration{10*time.Millisecond, 20*time.Millisecond}}` resolved, so the
  most attempts is 3. Use `var errTest = fault.Define(30801, fault.NotFound, "Test failure")`.
  - **`TestProcess`**, a table of `giveAttempt`, `giveErr`, `wantAction`, `wantDelay`, `wantAttempt`,
    `wantReason`, `wantErrorHeader`:

    | Case | Attempt | Error | Action | Delay | Next attempt | Reason | `x-messaging-error` |
    |---|---|---|---|---|---|---|---|
    | success | 1 | nil | `Ack` | | | | |
    | first failure | 1 | `errTest` | `Retry` | 10ms | 2 | | |
    | second failure | 2 | `errTest` | `Retry` | 20ms | 3 | | |
    | last failure | 3 | `errTest` | `DeadLetter` | | | `exhausted` | `"30801"` |
    | attempt 0 counts as 1 | 0 | `errTest` | `Retry` | 10ms | 2 | | |
    | attempt above the maximum | 7 | `errTest` | `DeadLetter` | | | `exhausted` | |
    | `Permanent` | 1 | `Permanent(errTest)` | `DeadLetter` | | | `permanent` | `"30801"` |
    | `InvalidArgument` kind | 1 | `fault.New(fault.InvalidArgument)` | `DeadLetter` | | | `permanent` | `"2"` |
    | plain error | 3 | `errors.New("x")` | `DeadLetter` | | | | `"12"` |
    | `InvalidArgument` wrapped by a non-permanent fault | 1 | `fault.Wrap(fault.New(fault.InvalidArgument), errTest)` | `Retry` (outermost kind decides) | | | | |

    For every `DeadLetter` case, `HeaderQueue` equals `sub.Queue` and `Message.Attempt` equals the attempt
    as delivered.
  - **`TestProcess_Panic`:** a handler that does `panic("boom")` gives `Retry`, with
    `fault.Is(out.Err, messaging.ErrPanic)` and `strings.Contains(out.Err.Error(), "panic=boom")`. On the
    last attempt it gives `DeadLetter` with error header `"90810"`.
  - **`TestProcess_HandlerTimeout`:** with `HandlerTimeout: 20*time.Millisecond`, a handler that returns
    `ctx.Err()` after `<-ctx.Done()` gives `Retry`, with `fault.Is(out.Err, messaging.ErrHandlerTimeout)`
    and `errors.Is(out.Err, context.DeadlineExceeded)`.
  - **`TestProcess_WaitsForTheHandler`:** with a 10ms timeout and a handler that ignores its context and
    sleeps 100ms before setting an atomic flag, the flag is set when `Process` returns.
  - **`TestProcess_ShutdownRequeues`:** with a parent ctx canceled while the handler runs, and the
    message on attempt 3, so a counted failure would dead-letter it:
    - a handler returning `ctx.Err()` gives `out.Action == messaging.Requeue`, with `out.Delay == 0`;
    - a handler returning nil gives `out.Action == messaging.Ack`.
  - **`TestProcess_DeadLetterHoldsOnlyTheCode`:** `Permanent(fault.New(errTest, "secret", "s3cr3t"))` and a
    panic with the value `"s3cr3t"`. No header value of `out.Message` contains `"s3cr3t"`. The caller's
    headers (`x-correlation-id`) are kept.
  - **`TestProcess_DoesNotShareTheMessage`:** writing to `out.Message.Headers` and `out.Message.Body[0]`
    changes neither `msg.Headers` nor `msg.Body`.
  - **`TestPermanent`:** `Permanent(nil) == nil`; `.Error()` equals the inner error's; `errors.Is` and
    `fault.CodeOf` see through it.
  - **`json_test.go`:**
    - `TestJSON_Decodes`: with `type paid struct{ OrderID string \`json:"orderID"\` }`, the body
      `{"orderID":"7","extra":1}` reaches the handler as `paid{"7"}`; unknown fields are accepted.
    - `TestJSON_Malformed`: body `{"orderID":"s3cr3t` gives an error where `fault.Is(err,
      messaging.ErrDecode)`, the text contains `reason=Malformed JSON`, and the text has no `s3cr3t`.
      Through `Process` it is a `DeadLetter` with reason `permanent` and error `"90812"`.
    - `TestJSON_WrongType`: body `{"orderID":7}` gives `reason=Wrong type` and `field=orderID`, and the
      handler is not called.
- [ ] **Step 2: Run** `cd ROOT/tests/units/messaging && go test ./...`. Expected: FAIL (`undefined:
  messaging.Process`).
- [ ] **Step 3: Implement** in the order the spec's "Process" section gives. The handler runs in the
  calling goroutine with a deferred `recover`, so there is no extra goroutine and `Process` returns only
  after the handler.
  - The shutdown check is `ctx.Err() != nil` after a failure. The handler-timeout check is the handler
    context's `Err() == context.DeadlineExceeded` with the parent still alive.
  - `Permanent` is an unexported type with `Error` and `Unwrap`, detected with `errors.As`.
  - The `JSON` type name comes from `reflect.TypeFor[T]().String()`.
  - Copy headers with `maps.Clone` (nil stays a fresh empty map only when headers must be added) and the
    body with `bytes.Clone`.
  - Write the rules and the action table into `doc.go`.
- [ ] **Step 4: Run** `cd ROOT/tests/units/messaging && go test -race -count=1 ./...`, plus `gofmt -l` and
  `go vet` in both modules. Expected: PASS.
- [ ] **Step 5: Commit** `feat(messaging): Process decides ack, retry, dead letter or requeue; Permanent and JSON`.

### Task 3: The conformance suite and the recording publisher

**Files:**
- Create: `messaging/messagingtest/doc.go`, `messaging/messagingtest/conformance.go` (with helpers in
  `messaging/messagingtest/wait.go` if it grows), `messaging/messagingtest/recorder.go`.
- Create: `tests/units/messaging/recorder_test.go`.

**Interfaces:**
- Consumes: everything in Tasks 1-2.
- Produces:
  - `type Harness struct{ Broker messaging.Broker; DeadLetters func(ctx context.Context, queue string) ([]messaging.Message, error) }`
  - `func RunConformance(t *testing.T, newHarness func(t *testing.T, cfg messaging.Config) Harness)`
  - `type Recorder struct{ Err error; ... }`, with `func (r *Recorder) Publish(ctx context.Context, msg
    messaging.Message) error` and `func (r *Recorder) Messages() []messaging.Message`

**Suite rules** (write them in `doc.go`; the spec's "Tests" section has the reasons):
- **Base settings.** Each subtest calls `newHarness(t, cfg)`, where `cfg` is
  `Config{Concurrency: 4, HandlerTimeout: 2*time.Second, RetryDelays: {100ms, 200ms}}` unless the subtest
  says otherwise.
- **Unique names.** Names are made per subtest from 8 random hex characters: queue
  `conf-<hex>.<purpose>`, topic `conf-<hex>.<event>ed`.
- **Waiting.** It polls every 10ms up to a 10s cap with `eventually(t, func() bool)` and fails with a
  description at the cap.
- **No negative sleeps.** A check that something does not happen is made only after the implementation
  has decided.
- **Delays as lower bounds.** A delay is checked only as a lower bound of 80% of the step. The gap is
  measured from the time the failing handler returned to the time the next attempt started.
- **No codes of its own.** Use `fault.New(fault.NotFound, "secret", "s3cr3t")` and `fault.InvalidArgument`.
- **Every goroutine a handler blocks is released by `t.Cleanup`.**

**Subtests** (`t.Run` names, sequential):
- **`RoundTrip`:** publish `{ID: "id-1", Topic, Body: "hello", Headers: {"x-correlation-id": "c1"}}`. The
  handler sees the same ID, topic, body and header, and `Attempt == 1`.
- **`GeneratedID`:** an empty ID arrives as 32 hex characters.
- **`FanOut`:** two queues on one topic each get it once.
- **`OnlySubscribedTopics`:** queue A on topic X, publish Y then X; A sees only X.
- **`PublishWithoutSubscriber`:** returns nil.
- **`EachMessageOnceWithoutFailures`:** 100 messages; each ID is handled exactly once, checked after all
  100 arrived and `Close` returned.
- **`RetryThenSuccess`:** fail on attempts 1 and 2, succeed on 3. The attempts seen are `[1 2 3]`, the
  gaps are at least 80ms and 160ms, the ID is the same each time, and `DeadLetters` is empty after `Close`.
- **`RetryStaysInItsQueue`:** queues A and B on one topic; A fails once. B sees the message once, A twice.
  Check B's count after A's second attempt has finished.
- **`ExhaustedDeadLetter`:** always fail with `fault.New(fault.NotFound)`. Exactly one dead letter, with
  `Attempt 3`, `x-messaging-reason=exhausted`, `x-messaging-error=1`, `x-messaging-queue=<queue>`, the
  original body and the caller's headers. The handler count equals 3 when the dead letter is seen.
- **`PermanentDeadLetter`:** `Permanent(errors.New("x"))` gives 1 call, reason `permanent`, error `12`.
- **`InvalidArgumentDeadLetter`:** `fault.New(fault.InvalidArgument)` gives 1 call, reason `permanent`,
  error `2`.
- **`PanicRetriedThenDeadLetter`:** a panic each time gives 3 calls, then reason `exhausted`, error
  `90810`. The broker keeps working: a later message on the same queue is handled.
- **`HandlerTimeout`:** with `HandlerTimeout: 200ms`, a handler that waits on `ctx.Done()` and records
  `ctx.Err()` sees `context.DeadlineExceeded`. It is retried (attempt 2 is seen), and the dead letter at
  the end has error `90811`.
- **`DeadLetterHoldsNoErrorContext`:** `Permanent(fault.New(fault.NotFound, "secret", "s3cr3t"))`. No
  header value of the dead letter contains `s3cr3t`.
- **`ConcurrencyCap`:** with `Concurrency: 3`, 9 messages whose handlers block on a shared gate.
  Eventually 3 are running; the most ever running stays ≤ 3 (tracked with an atomic compare-and-swap max).
  Releasing the gate lets all 9 finish.
- **`SubscribeContextOnlyBoundsDeclaration`:** subscribe with a ctx, cancel it after Subscribe returns,
  then publish. The message is handled.
- **`CloseWaitsForHandlers`:** a handler blocks until released. `Close(ctx 10s)` runs in a goroutine, the
  test releases the handler 100ms later, and `Close` returns nil only after the handler returned (the
  flag is set before `Close` returns).
- **`CloseLetsHandlersPublish`:** a handler on queue A blocks on a gate, then publishes to topic Y. Close
  starts, the gate is released, and the handler's `Publish` returns nil. `Close` returns nil. Do not
  assert that Y is delivered, since consumers stopped.
- **`CloseDeadline`:** a handler records its ctx's end and then blocks on a test gate (released in
  cleanup). `Close(ctx 200ms)` returns `fault.Is(err, messaging.ErrShutdownTimeout)`, and the handler's
  ctx is done within 1s after.
- **`ClosedBroker`:** after `Close` returned, Publish and Subscribe give `ErrClosed`, and a second `Close`
  gives nil.
- **`SubscribeWhileClosing`:** while `Close` waits on a blocked handler, `Subscribe` gives `ErrClosed`
  and `Publish` gives nil.
- **`InvalidMessage`:** an empty topic gives `ErrInvalidMessage`; a header `x-messaging-topic` too.
- **`InvalidSubscription`:** an empty queue gives `ErrInvalidSubscription`. The same queue subscribed
  twice on one broker gives `ErrInvalidSubscription` the second time.
- **`PublishEndedContext`:** a canceled ctx gives `ErrCanceled` with `errors.Is(err, context.Canceled)`.
  An expired deadline gives `ErrTimeout`.

- [ ] **Step 1: Write the failing tests.** `recorder_test.go`:
  - `TestRecorder_Keeps`: two publishes come back in order, as copies; mutating the returned body does
    not change a second `Messages()` call.
  - `TestRecorder_Err`: with `Err` set, Publish returns it and keeps nothing.
  - `TestRecorder_Concurrent`: 50 goroutines publish; there are 50 messages; run under `-race`.
- [ ] **Step 2: Run** `cd ROOT/tests/units/messaging && go test ./...`. Expected: FAIL
  (`undefined: messagingtest.Recorder`).
- [ ] **Step 3: Implement** `Recorder`, then write `RunConformance` with every subtest above. The suite
  cannot run until Task 4 gives it an implementation. Its correctness is the reviewer's to check, line by
  line, against the spec's "Delivery semantics".
- [ ] **Step 4: Run** `cd ROOT/tests/units/messaging && go test -race -count=1 ./...`, then `go vet ./...`
  in `ROOT/messaging` (which compiles `messagingtest`) and `gofmt -l`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(messagingtest): the conformance suite every broker passes, and a recording publisher`.

### Task 4: The in-memory broker

**Files:**
- Create: `messaging/memory/doc.go`, `messaging/memory/broker.go`, `messaging/memory/subscription.go`
  (one subscription's queue and workers).
- Create: `tests/units/messaging/memory_test.go`, `tests/units/messaging/example_test.go`.
- Modify: `messaging/doc.go`, to add the usage block copied from `Example`.

**Interfaces:**
- Consumes: Tasks 1-3.
- Produces (`package memory`):
  - `func New(cfg messaging.Config, logger *slog.Logger) (*Broker, error)`
  - `Publish`, `Subscribe`, `Close` as in `messaging.Broker`
  - `func (b *Broker) Wait(ctx context.Context) error`
  - `func (b *Broker) DeadLetters(queue string) []messaging.Message`

- [ ] **Step 1: Write the failing tests** (`memory_test.go`, `example_test.go`)
  - **`TestMemory_Conformance`:** `messagingtest.RunConformance(t, func(t *testing.T, cfg messaging.Config)
    messagingtest.Harness { ... })`. It builds `memory.New(cfg, discard())`, registers a `Close` in
    cleanup (with a 5s ctx), and wraps `DeadLetters` as `func(_ context.Context, q string)
    ([]messaging.Message, error) { return b.DeadLetters(q), nil }`.
  - **`TestMemory_Wait`:** after one success, one message retried once and one dead-lettered, `Wait`
    returns nil only when all three are settled: handler counts 1/2/1 and one dead letter. A ctx that
    expires while a retry is pending gives `messaging.ErrTimeout`.
  - **`TestMemory_PublishCopies`:** mutating the published body and headers after Publish does not change
    what the handler sees.
  - **`TestMemory_DeadLettersAreCopies`:** mutating a returned dead letter does not change the next call.
  - **`TestMemory_Logs`:** a JSON logger to a buffer.
    - A retry logs `messaging.message.retried` at WARN, with `queue`, `topic`, `messageID`, `attempt`,
      `delay` and `error`.
    - A dead letter logs `messaging.message.deadLettered` at ERROR, with `reason`.
    - The body `"s3cr3t-body"` and a header value `"s3cr3t-header"` appear nowhere in the buffer.
  - **`TestMemory_New`:** an invalid config gives `ErrInvalidConfig`, and a nil logger panics with
    `"memory: New needs a *slog.Logger"`.
  - **`example_test.go`:**
    - `Example`: memory broker → `Subscribe` with `messaging.JSON` on queue `orders.markPaid`, topic
      `payment.captured` → `Publish` of `{"orderID":"7"}` with ID `"evt-1"` → `Wait` → print `paid order 7
      (message evt-1, attempt 1)`. It has `// Output:`.
    - `Example_deadLetter`: a handler returning `messaging.Permanent(...)` → `Wait` → print the dead
      letter's `x-messaging-reason` and `x-messaging-error`. It has `// Output:`.
- [ ] **Step 2: Run** `cd ROOT/tests/units/messaging && go test ./...`. Expected: FAIL
  (`undefined: memory.New`).
- [ ] **Step 3: Implement**, following `golang-concurrency`:
  - **State.** One mutex per broker for the subscription map and the closed flag.
  - **Queues.** Each subscription has a slice queue with a `sync.Cond` (or a channel) and `Concurrency`
    worker goroutines that run `messaging.Process` with a stop context. The stop context is canceled only
    when Close's ctx ends.
  - **Retries.** A retry is `time.AfterFunc(out.Delay, enqueue)`, tracked so that `Wait` counts it and
    `Close` stops it.
  - **Dead letters** are appended per queue.
  - **Requeue** puts the message back at the head.
  - **`Wait`** blocks until queued, running and pending retries are all 0 (a counter plus a channel
    broadcast) or ctx ends (`ErrCanceled`/`ErrTimeout` with `op=wait`).
  - **Publish** copies body and headers once per matching subscription.
  - **Close** follows the spec's steps, with two states. While **closing**, `Subscribe` gives
    `ErrClosed` and `Publish` still works. Once **closed**, both give `ErrClosed`.
  - **Logs and docs.** Log exactly the spec's events. Write `memory/doc.go`: what it is, what it shares
    with RabbitMQ (all of `Process`), and what it does not do (no persistence; Close drops what is
    queued), with the usage block from `Example_deadLetter`. Then add `messaging/doc.go`'s usage block
    from `Example`, naming `tests/units/messaging/example_test.go`.
- [ ] **Step 4: Run** `cd ROOT/tests/units/messaging && go test -race -count=3 ./...` (repetition shows
  races), plus `gofmt -l` and `go vet` in both modules. Expected: PASS three times.
- [ ] **Step 5: Commit** `feat(messaging): the in-memory broker passes the conformance suite`.

### Task 5: The RabbitMQ driver: settings, Open, Publish, Close; the integration harness and recipe

**Files:**
- Create: `messaging/rabbitmq/go.mod` (requires as in Global Constraints; run `go mod tidy`),
  `messaging/rabbitmq/doc.go`, `messaging/rabbitmq/config.go`, `messaging/rabbitmq/broker.go` (`Open`,
  `Close`, the session holder), `messaging/rabbitmq/publish.go`, `messaging/rabbitmq/wire.go` (message
  ↔ `amqp091.Publishing`/`Delivery`).
- Create: `tests/units/rabbitmq/go.mod`, `tests/units/rabbitmq/open_test.go`.
- Create: `tests/integration/rabbitmq/go.mod` (also requires `github.com/rabbitmq/amqp091-go`, which the
  tests use directly to inspect the broker), `tests/integration/rabbitmq/main_test.go`,
  `tests/integration/rabbitmq/proxy_test.go` (the same shape as
  `tests/integration/postgres/proxy_test.go`; copy it, since test modules cannot share code),
  `tests/integration/rabbitmq/publish_test.go`.
- Modify: `justfile`, appending the recipe below at the END and nothing else.

**Interfaces:**
- Consumes: `messaging.Config.Resolve`, `messaging.PrepareMessage`, `messaging.ValidName`, the faults.
- Produces:
  - `type Config struct{ URL string; Exchange string; messaging.Config }` with the spec's tags (the
    embedded field untagged);
  - `func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Broker, error)`;
  - `(*Broker).Publish`, `(*Broker).Close`, and a `Subscribe` that returns `fault.New(fault.Unimplemented)`
    until Task 6;
  - unexported, used by Tasks 6-7: `type session struct{ conn *amqp.Connection; pub *amqp.Channel }`, a
    `(*Broker).current(ctx context.Context, op string) (*session, error)` that returns the live session
    or waits for one (Task 7 makes the waiting real), and `toPublishing(msg messaging.Message)
    amqp.Publishing` / `fromDelivery(d amqp.Delivery) messaging.Message`.

**Recipe** (append exactly this shape; the comment lines are part of it):
```just
# Run the RabbitMQ integration tests against a throwaway broker in Docker (version: an image tag; flags: extra go test flags, e.g. -count=5).
integration-rabbitmq version="4.3.4-alpine" *flags="":
    #!/usr/bin/env bash
    set -euo pipefail
    name="pkgs-rabbitmq-test-$$"
    docker run -d --rm --name "$name" -e RABBITMQ_DEFAULT_USER=test -e RABBITMQ_DEFAULT_PASS=test -p 127.0.0.1::5672 "rabbitmq:{{version}}" >/dev/null
    trap 'docker rm -f "$name" >/dev/null' EXIT
    # Wait on the log, not the CLI: a CLI run before the server's first start completes made the
    # container exit (seen 2026-12-01 on 4.3.4).
    for _ in $(seq 1 60); do
        docker logs "$name" 2>&1 | grep -q 'Server startup complete' && break
        sleep 1
    done
    docker exec "$name" rabbitmq-diagnostics -q check_port_connectivity >/dev/null
    port=$(docker port "$name" 5672/tcp | head -1 | sed 's/.*://')
    export RABBITMQ_TEST_URL="amqp://test:test@127.0.0.1:${port}/"
    cd tests/integration/rabbitmq && go test -race -count=1 -tags integration {{flags}} ./...
```
If Docker Hub answers 429 (unauthenticated pull limit), pull the same image once through Google's
mirror:

```bash
docker pull mirror.gcr.io/library/rabbitmq:4.3.4-alpine
docker tag mirror.gcr.io/library/rabbitmq:4.3.4-alpine rabbitmq:4.3.4-alpine
```

The design session already tagged it on this machine. A broker is started only through this recipe.

**Integration harness** (`main_test.go`, `//go:build integration`):
- **Without a broker.** `TestMain` → `run(m)`. When `RABBITMQ_TEST_URL` is empty, print `RABBITMQ_TEST_URL
  is not set: run just integration-rabbitmq` to stderr and return 0 (spec question 13).
- **The admin connection.** Otherwise it dials an admin `*amqp.Connection` for inspection and cleanup,
  closed after `m.Run`.
- **Helpers:**
  - `open(t, mutate func(*rabbitmq.Config), logger)`: a unique `Exchange` per call
    (`pkgs-test-<pid>-<n>`), `RetryDelays {100ms, 200ms}`, `HandlerTimeout 2s`, Close in cleanup with
    10s, and the exchange deleted in cleanup.
  - `deleteQueues(t, queue)`: deletes `q`, `q.dlq`, `q.retry.100ms`, `q.retry.200ms` and any delay
    queue the test names.
  - `rawQueue(t, exchange, topic)`: a raw consumer queue bound for inspection, deleted in cleanup.
  - `logLine(err)` and `discard()`, as postgres's.
- **`callTimeout`** is 30s.

- [ ] **Step 1: Verify the library facts the code relies on** (no code). Run `go doc` in
  `ROOT/messaging/rabbitmq` after `go mod tidy` for `Channel.PublishWithDeferredConfirmWithContext`,
  `DeferredConfirmation.WaitContext`, `Channel.Confirm`, `Channel.IsClosed`, `ParseURI` and `DialConfig`.
  Confirm their signatures match the uses below, and say so in the report.
- [ ] **Step 2: Write the failing tests**
  - **`tests/units/rabbitmq/open_test.go`** (no server):
    - `TestConfig_Tags`: `URL` has `env:"RABBITMQ_URL" required:"true"` and no `yaml`; `Exchange` has
      `env:"RABBITMQ_EXCHANGE" yaml:"exchange" default:"events"`; the embedded `messaging.Config` is
      anonymous and untagged.
    - `TestOpen_InvalidSettings`, a table. Each gives `fault.Is(err, messaging.ErrInvalidConfig)`, the
      pair `setting` named, and an error text with no `s3cr3t`:
      - URL `""`, `"http://u:s3cr3t@h/"`, `"amqp://u:s3cr3t@[::1"`;
      - Exchange `"amq.topic"`, `"a*b"`, 201 bytes;
      - `Concurrency: -1`.
    - `TestOpen_ClosedPort_NoPassword`: URL `amqp://u:s3cr3t@127.0.0.1:1/` with a 5s ctx gives `fault.Is(err,
      messaging.ErrUnavailable)` and `host=127.0.0.1:1` in the text. `s3cr3t` is absent from `err.Error()`,
      from `logLine(err)` and from the logger's buffer.
    - `TestOpen_EndedContext`: a canceled ctx gives `ErrCanceled`.
    - `TestOpen_NilLogger`: it panics with `"rabbitmq: Open needs a *slog.Logger"`.
    - `TestConfig_LoadsFlat`: this proves the embedded `messaging.Config` flattens.
      - Load a `rabbitmq.Config` with `autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{
        "RABBITMQ_URL": "amqp://h/", "MESSAGING_CONCURRENCY": "3"}), autoenv.WithDocument(map[string]any{
        "exchange": "ev", "retryDelays": []any{"1s", "2s"}, "handlerTimeout": "5s"}),
        autoenv.WithStrictDocument())`. Check the exact option names with `go doc autoenv`.
      - It gives `URL`, `Exchange "ev"`, `Concurrency 3`, `HandlerTimeout 5s` and `RetryDelays [1s 2s]`.
      - The test module adds `go.g3deon.com/pkgs/autoenv v0.1.0` with a `replace` to `../../../autoenv`.
  - **`tests/integration/rabbitmq/publish_test.go`:**
    - `TestOpen_WrongPassword`: the URL with the password replaced by `s3cr3t-wrong` gives `ErrUnavailable`,
      with no `s3cr3t` in the error or the logs.
    - `TestOpen_LogsOpened`: `messaging.broker.opened` with `host` and `exchange`.
    - `TestOpen_ExchangeConflict`: the exchange is declared first as `fanout` with the admin connection,
      so `Open` with it gives `fault.Is(err, messaging.ErrTopology)` with `exchange=<name>`.
    - `TestPublish_WireFormat`: `rawQueue` on topic `order.paid`; Publish `{ID: "id-1", Topic, Body,
      Headers: {"x-correlation-id": "c1"}}`. A raw `Get` gives routing key `order.paid`, `MessageId` `id-1`,
      `DeliveryMode` 2, headers `x-correlation-id=c1` and `x-messaging-topic=order.paid` (both `string`),
      and the body.
    - `TestPublish_NoSubscriber`: nil.
    - `TestPublish_Concurrent`: 50 goroutines; the raw queue gets 50 distinct IDs.
    - `TestClose_ThenPublish`: after `Close` returned, Publish gives `ErrClosed`; a second `Close` gives
      nil; it logs `messaging.broker.closed`.
- [ ] **Step 3: Run**
  `cd ROOT/tests/units/rabbitmq && go test ./...` (FAIL: undefined) and `cd ROOT && just integration-rabbitmq`
  (FAIL: compile). Then run `cd ROOT/tests/integration/rabbitmq && go test -tags integration ./...` with
  no variable set. Expected after the implementation: `ok`, exit 0.
- [ ] **Step 4: Implement**
  - **Validation.** `Open` resolves the config and validates the URL with `amqp.ParseURI`. The scheme
    must be `amqp` or `amqps`; a refusal gives a fixed reason and does not wrap the parser's error.
    `Exchange` is checked with `ValidName` and the `amq.` rule.
  - **Dialing.** `DialConfig` with `Dial` built on `net.Dialer.DialContext(ctx, ...)`, so ctx bounds the
    TCP and AMQP handshake (bound the handshake with a deadline from ctx), with `Recovery` nil.
  - **Setup.** Declare the exchange (`topic`, durable). Open the publish channel and call `Confirm(false)`.
  - **Publish:**
    - It runs `PrepareMessage`.
    - A ctx already ended gives `ErrCanceled`/`ErrTimeout` with `op=publish`; a closed broker gives
      `ErrClosed`.
    - It calls `PublishWithDeferredConfirmWithContext(ctx, exchange, topic, false, false, toPublishing(msg))`,
      then `WaitContext(ctx)`.
    - Not acked on an open channel is `ErrPublish` with `reason=nacked`. Not acked on a closed channel is
      left to Task 7: return `ErrUnavailable` for now, with a `// Task 7` comment.
  - **The wire.** `toPublishing` sets persistent mode, `MessageId`, the caller's headers as `string`
    values, and `x-messaging-topic`. `fromDelivery` follows the spec's "Reading a delivery".
  - **Close** marks the broker closed, closes the channel and the connection, and logs.
  - **`doc.go`** carries:
    - what the driver is and the servers it is tested against (RabbitMQ 4.3, `rabbitmq:4.3.4-alpine`);
    - the settings and the variables;
    - the topology table with every argument;
    - the wire format, the header names and the reconnection rules (Task 7 fills them in);
    - "never a URL in errors or logs".

    The usage block comes from Task 6's Example; until then, write the package comment only.
  - **The recipe** is appended to the justfile.
- [ ] **Step 5: Run**
  - `cd ROOT/tests/units/rabbitmq && go test -race -count=1 ./...`
  - `cd ROOT && just integration-rabbitmq`
  - `gofmt -l`, and `go vet ./...` (with `-tags integration` for the integration module)

  Expected: PASS.
- [ ] **Step 6: Commit** `feat(rabbitmq): open, confirmed publish and close; integration harness and recipe`.

### Task 6: The RabbitMQ driver: Subscribe, topology, moves, Close drain

**Files:**
- Create: `messaging/rabbitmq/topology.go`, `messaging/rabbitmq/subscribe.go` (consumer channel and
  workers), `messaging/rabbitmq/move.go` (the mover channel).
- Modify: `messaging/rabbitmq/broker.go` (Close drains as the spec says), `messaging/rabbitmq/doc.go`
  (the usage block).
- Create: `tests/integration/rabbitmq/conformance_test.go`, `tests/integration/rabbitmq/topology_test.go`,
  `tests/integration/rabbitmq/subscribe_test.go`, `tests/integration/rabbitmq/example_test.go`.

**Interfaces:**
- Consumes: Task 5's session, wire functions and Open; `messaging.Process`, `Outcome` and `Subscription.Validate`.
- Produces: the real `(*Broker).Subscribe`, and an unexported `retryQueue(queue string, d time.Duration)
  string` following the naming rule.

- [ ] **Step 1: Write the failing tests**
  - **`conformance_test.go`, `TestConformance`:** `messagingtest.RunConformance` with a harness built
    from `open(t, ...)` with the suite's `cfg`. The harness wraps `Subscribe` to record queue names, which
    its cleanup deletes with `deleteQueues`.
    - Its `DeadLetters` drains `<q>.dlq` with raw `Get` + `Ack` and appends to a per-queue slice kept by
      the harness. It returns a copy of the slice.
    - It converts each message the way the spec's wire section says: the topic and attempt from headers,
      string headers only, without `x-death` or `x-first-death-*`/`x-last-death-*`.
  - **`topology_test.go`:**
    - `TestTopology_NamesAndArguments`: subscribe `q` with `RetryDelays {100ms, 1s, 1s}`. Then the admin
      channel redeclares `q`, `q.dlq`, `q.retry.100ms` and `q.retry.1s` with exactly the spec's arguments
      (types: `int32` for TTL and delivery limit, `string` for the rest), and each redeclare succeeds.
      Redeclaring identically succeeds only if every argument matches.
    - `TestTopology_Conflict`: the admin declares `q` as a classic queue first, so Subscribe gives
      `fault.Is(err, messaging.ErrTopology)` with `queue=q`.
    - `TestTopology_RetryNames`: `2500ms` gives `q.retry.2500ms` and `600s` gives `q.retry.600s`; observe
      them via passive declare.
  - **`subscribe_test.go`:**
    - `TestDeadLetter_WireHeaders`: a permanent failure. A raw `Get` on `q.dlq` shows `MessageId`,
      `DeliveryMode` 2, the body, and the headers `x-messaging-reason`, `x-messaging-error`,
      `x-messaging-queue`, `x-messaging-attempt` and `x-messaging-topic`, all of Go type `string`.
    - `TestDelivery_ForeignProducer`: the admin publishes to the exchange on the topic with `MessageId:
      "f-1"` and no headers. The handler sees `Topic` equal to the topic, `Attempt 1` and `ID "f-1"`.
    - `TestRetry_DeletedDelayQueue`: subscribe, then the admin deletes `q.retry.100ms`; a handler that fails
      once is eventually called with `Attempt 2`. Nothing is lost.
    - `TestClose_DeadlineRedelivers`: broker A's handler blocks, ignoring its ctx (released in cleanup).
      A's `Close(200ms)` gives `ErrShutdownTimeout`. Broker B on the same queue receives the same ID.
    - `TestClose_PrefetchedGoBack`: `Concurrency: 1`, publish 3. The first handler blocks; Close(10s) starts;
      the handler is released, and Close gives nil. Broker B receives the other two IDs.
  - **`example_test.go`, `Example`:** `rabbitmq.Open` with a unique exchange → `Subscribe` on
    `orders.markPaid` with `messaging.JSON` → `Publish` → wait for the handler through a channel → print →
    `Close`. It has `// Output:` and its queues are deleted at the end.
- [ ] **Step 2: Run** `cd ROOT && just integration-rabbitmq`. Expected: FAIL (`Unimplemented` from
  Subscribe; conformance subtests fail).
- [ ] **Step 3: Implement**
  - **Subscribe:**
    - It validates, then returns `ErrClosed` for a closed broker and `ErrInvalidSubscription` (reason
      `already subscribed`) for a queue already subscribed.
    - It gets the session with `current(ctx, "subscribe")`.
    - It declares, in the spec's order, `q.dlq`, the distinct delay queues and `q`, then binds each topic.
      Any failure is `ErrTopology` with `queue` or `exchange`, wrapping the broker's error. A failed
      declare closes the channel in amqp091, so declare on a dedicated channel and discard it on error.
    - It opens the consumer channel (`Qos(cfg.Concurrency, 0, false)`, `Consume(q, tag, false, false,
      false, false, nil)`) and the mover channel (`Confirm(false)`, `NotifyReturn(make(chan amqp.Return,
      1))`).
    - It starts `Concurrency` workers.
  - **The broker version.** The driver needs RabbitMQ 4.3 or later: from 4.3, nack with requeue does not
    count toward the delivery limit and reject does (probed on 4.3.4; see the spec's "Acks"). Say so in
    `doc.go`.
  - **A worker:** `out := messaging.Process(stopCtx, cfg, sub, fromDelivery(d))`. If the consumer
    channel the delivery came from is closed by now, it does nothing: no move and no ack, and it logs
    `ackFailed`, since the broker already requeued the delivery (spec, "Connection loss mid-handler").
    Otherwise:
    - `Ack` → `d.Ack(false)`;
    - `Retry` / `DeadLetter` → `move(out)`, then `d.Ack(false)`;
    - `Requeue` → `d.Nack(false, true)`.

    Then it logs per the spec.
  - **`move`:** under the subscription's mutex, publish to `""` with routing key `retryQueue(q, delay)`
    or `q+".dlq"`, mandatory and persistent, then `WaitContext` (bounded by a 30s ctx). Then
    `select { case <-returns: unroutable; default: routed }`. On a nack, a return or an error, it
    redeclares the topology once and tries again. If that fails too, `d.Reject(true)` and log
    `messaging.message.ackFailed`.
  - **Close:**
    1. Mark the broker closing: `Subscribe` gives `ErrClosed`, and `Publish` still works.
    2. `Cancel` each consumer. Workers then `Nack(false, true)` whatever they read after stopping, without
       running `Process`.
    3. Wait for the workers' WaitGroup or ctx. On ctx's end, cancel `stopCtx`, close the connection, and
       return `ErrShutdownTimeout` with `inFlight`.
    4. Only after the workers are done, or the deadline passed, mark the broker closed (`Publish` then
       gives `ErrClosed`) and close the publish channel.
  - Copy the `Example` into `doc.go`.
- [ ] **Step 4: Run** `cd ROOT && just integration-rabbitmq`, then `just integration-rabbitmq 4.3.4-alpine
  -count=3`. Expected: PASS both.
- [ ] **Step 5: Commit** `feat(rabbitmq): subscriptions with delay queues, dead letters and a draining close`.

### Task 7: The RabbitMQ driver: reconnection

**Files:**
- Create: `messaging/rabbitmq/reconnect.go` (the supervisor loop and backoff).
- Modify: `messaging/rabbitmq/broker.go`, `publish.go`, `subscribe.go` (restart after reconnection),
  `doc.go` (the reconnection rules).
- Create: `tests/integration/rabbitmq/reconnect_test.go`.

**Interfaces:**
- Consumes: Tasks 5-6.
- Produces no new exported identifier.

- [ ] **Step 1: Write the failing tests** (every broker opened through `newProxy(t, host:port of the test
  URL)`, with the URL rewritten to the proxy's address)
  - **`TestReconnect_PublishAndConsumeResume`:** subscribe, and a first message is handled. Then
    `proxy.DropAll()`, then `Publish` with a 15s ctx returns nil and the message is handled. The logs hold
    `messaging.connection.lost` (WARN) then `messaging.connection.restored` (INFO), and no `test:test`
    or password in the buffer.
  - **`TestReconnect_InFlightRedelivered`:** the first call blocks on a gate. `DropAll` while it is
    blocked, then release it. The same ID is handled again (count ≥ 2). Eventually `q` holds 0 messages
    and 0 unacked; check with the admin's `QueueDeclarePassive(...).Messages` and a raw consumer count of
    0 after Close.
  - **`TestReconnect_PublishInFlightResent`:** 200 publishes from 4 goroutines while the test calls
    `DropAll` once in the middle. Every `Publish` returns nil, and `rawQueue` eventually holds every ID
    at least once.
  - **`TestReconnect_PublishWaitsThenTimesOut`:** `proxy.Close()` then `DropAll()`, so no new
    connections. `Publish` with a 300ms ctx gives `fault.Is(err, messaging.ErrTimeout)`,
    `errors.Is(err, context.DeadlineExceeded)` and `reason=waiting for the broker`.
  - **`TestReconnect_CloseDuringOutage`:** in the same proxy state, `Close` with a 2s ctx returns within
    2s, either nil or `ErrShutdownTimeout`, and does not hang.
- [ ] **Step 2: Run** `cd ROOT && just integration-rabbitmq`. Expected: FAIL (publish after a drop gives
  `ErrUnavailable`; consumption stops).
- [ ] **Step 3: Implement**
  - **The supervisor.** One goroutine per broker watches `conn.NotifyClose(make(chan *amqp.Error, 1))`.
    On an unexpected close it:
    1. marks the session down (`current` then blocks on a `ready` channel that is replaced on every
       state change);
    2. logs `connection.lost`;
    3. redials with the backoff (100ms ×2 up to 15s, ±20% jitter from `math/rand/v2`), stopping when
       Close starts;
    4. redeclares the exchange, reopens the publish channel, then for each subscription redeclares the
       topology and reopens its consumer and mover channels with the same workers;
    5. logs `connection.restored` with `downFor`.
  - **Publish.** When `WaitContext` returns not-acked and the channel `IsClosed()`, wait for the next
    session and publish again (same message), until ctx ends. While waiting, an ended ctx gives
    `ErrCanceled`/`ErrTimeout` with `reason=waiting for the broker`. Remove the `// Task 7` placeholder.
  - **Workers** reading from a closed delivery channel wait for the next consumer channel rather than
    exit, unless the broker is closing.
  - **An ack on an old channel** fails; log `ackFailed` (WARN) and go on. A failed handler whose
    delivery came from a channel that is now closed is not moved (Task 6's rule).
    `TestReconnect_InFlightRedelivered` gets a second case for it: the first call fails with an error
    after the drop. The message is then handled again with `Attempt 1` (the broker's redelivery), and no
    `Attempt 2` copy ever appears.
- [ ] **Step 4: Run** `cd ROOT && just integration-rabbitmq 4.3.4-alpine -count=5`. Expected: PASS five
  times. If a reconnection test is flaky, find the race; do not loosen the assertion.
- [ ] **Step 5: Commit** `feat(rabbitmq): reconnect after a lost connection, resend unconfirmed publishes, resume consumers`.

### Task 8: Benchmarks

**Files:**
- Create: `tests/bench/messaging/go.mod` (requires `messaging`, `messaging/rabbitmq` and
  `github.com/rabbitmq/amqp091-go`, with replaces for messaging, messaging/rabbitmq and fault; no cgo),
  `tests/bench/messaging/memory_bench_test.go`, `tests/bench/messaging/rabbitmq_bench_test.go`.

**Interfaces:**
- Consumes: the public APIs only.

- [ ] **Step 1: Write the benchmarks** (one Go package; see spec question 14 for why), all with `b.ReportAllocs()`:
  - **`BenchmarkMemory`**, with sub-benchmarks:
    - `Publish`: one subscription whose handler returns nil; publish a 256-byte body. Call `Wait` once
      after the loop, outside the timer.
    - `RoundTrip`: publish, then wait for the handler through a channel, so each op is one handled message.
    - `PublishParallel`: `b.RunParallel`.
  - **`BenchmarkRabbitMQ`:**
    - It calls `b.Skip("needs RABBITMQ_TEST_URL")` when the variable is unset.
    - Its sub-benchmarks are `Publish` (confirmed), `RoundTrip` and `PublishParallel`.
    - Each gets a unique exchange and queue, deleted in `b.Cleanup` with a raw amqp091 connection.
    - A `Concurrency` of 8.
- [ ] **Step 2: Run** `cd ROOT/tests/bench/messaging && env -u RABBITMQ_TEST_URL go test -run '^$' -bench .
  -benchmem -count 1 ./...`.

  Expected: three `BenchmarkMemory/...` result lines, no RabbitMQ lines, and `ok`.

  Then feed that output to `cd ROOT/tools && go run ./cmd/benchtable -go x -date 2026-12-01`. Expected: a
  `messaging` table and exit 0, which proves `just bench-readme` keeps working without a broker. Then run
  the same `go test` under `just integration-rabbitmq`'s broker, by starting one the same way by hand
  and exporting the URL, or skip that if Docker is unavailable and say so. Expected: six result lines.
- [ ] **Step 3: Run** `go vet ./...` and `gofmt -l` in the module. Expected: clean.
- [ ] **Step 4: Commit** `test(bench): the messaging benchmarks, memory and RabbitMQ`.

### Task 9: Handoff and the final check

**Files:**
- Create: `docs/superpowers/handoff/messaging.md`.

- [ ] **Step 1: Run every check** from ROOT:
  - `cd ROOT && just check`. Expected: exit 0. It takes minutes; it vets the integration and bench
    modules and tests the unit modules.
  - `cd ROOT && just integration`. Expected: exit 0; the rabbitmq module passes silently without the
    variable.
  - `cd ROOT && just integration-rabbitmq 4.3.4-alpine -count=5`. Expected: PASS, since races show only
    under repetition.

  Record the three results in the handoff.
- [ ] **Step 2: Write `docs/superpowers/handoff/messaging.md`** with exactly what the founder adds after
  merging:
  1. **The tag order:**
     - tag `messaging/v0.1.0`;
     - in `messaging/rabbitmq/go.mod`, drop the `replace` and keep `require go.g3deon.com/pkgs/messaging
       v0.1.0`; run `go mod tidy`;
     - tag `messaging/rabbitmq/v0.1.0`.

     Test modules keep their replaces.
  2. **The `README.md` rows** for the packages table:
     - `messaging`: Publishing and consuming events: at least once, retries with backoff, a dead-letter
       queue; in memory or on RabbitMQ
     - `messaging/rabbitmq`: The RabbitMQ (AMQP 0-9-1) broker

     Also say: redraw the bench tables.
  3. **The `docs/ERRORS.md` section** `### 908 messaging`: the full 13-row table from the spec, then the
     paragraph on which codes reach whom and what pairs never hold. Also: `messaging/rabbitmq` shares
     908 and defines no codes.
  4. **The `CLAUDE.md` lines:**
     - row 17 of the table: what it is, unchanged;
     - candidates: `amqp091-go` (v1.17.0);
     - a "State" paragraph naming the defaults and the open questions;
     - the `just integration-rabbitmq` recipe.
  5. **The `justfile` edits in the middle of the file:**
     - In `integration`, the `case`: `tests/integration/rabbitmq) if [ -z "${RABBITMQ_TEST_URL:-}" ];
       then echo "   skipped: needs RabbitMQ (just integration-rabbitmq starts one)"; continue; fi ;;`.
       Then, optionally, `TestMain` may exit 1 like PostgreSQL's (spec question 13).
     - In `bench-readme`: start `rabbitmq:4.3.4-alpine` when `RABBITMQ_TEST_URL` is unset, with the same
       readiness lines as the recipe, and extend the trap. Without it, the README's messaging table has
       only the memory rows.
     - `progress` needs nothing: it loops over `tests/units/*`.
  6. **`tools/`:** no change needed (checked in Task 8: benchtable accepts the module with RabbitMQ
     skipped).
  7. **Redraws:** `just progress` (two new unit packages) and `just bench-readme`.
  8. **The blind round:** run `go doc -all` for `messaging`, `messaging/memory`,
     `messaging/messagingtest` and `messaging/rabbitmq` into `.superpowers/blind/`. Name the tester's
     targets:
     - `tests/units/messaging/blind_test.go`;
     - `tests/integration/rabbitmq/blind_test.go` (needs the broker).
  9. **The spec's "Open for the founder"**, listed with the defaults that were built.
- [ ] **Step 3: Commit** `docs(messaging): handoff for the founder` with only `docs/superpowers/handoff/messaging.md`.
