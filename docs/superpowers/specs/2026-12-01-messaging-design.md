# messaging: design

Status: Proposed by the lead engineer, 2026-12-01; built on the defaults. Every question below was ruled by the lead engineer on the founder's delegation, 2026-12-06: each stands on its default, except 13 (an integration module run without its server fails) and 14 (`bench-readme` starts a RabbitMQ, done in the `justfile`).

## Open for the founder

Each point has the lead engineer's default, and the build goes ahead on it. A different ruling changes
the task named in brackets.

1. **How a failed message waits before its next attempt.** Default: **the driver copies the message
   into a delay queue per backoff step, `<queue>.retry.<step>` (1, 2, 3...). Each delay queue has a per-queue TTL
   and dead-letters back to the work queue through the default exchange. The attempt number travels in
   a header of the package's own, `x-messaging-attempt`.** The alternatives are worse:
   - `nack` plus a dead-letter exchange cannot pick the step's delay or carry the attempt and error code.
   - Counting with `x-death` is broker bookkeeping: the count is per queue and reason, it changed meaning
     across RabbitMQ releases, and memory has nothing like it.
   - The delayed-message plugin is not in the plain image.
   - A per-message TTL in one shared queue expires only at the head, so a 10-minute message would hold up
     a 1-second one.

   This was checked against RabbitMQ 4.3.4 (2026-12-01). The quorum delay queue's TTL brought the message
   back to the work queue after 1.03 s, with the package's headers intact and routing key `<queue>`.
   [Tasks 2, 6]
2. **Publisher confirms.** Default: **always on, not configurable.** `Publish` returns nil only after
   the broker confirms the message, which for a quorum queue means a majority of replicas have it. The
   cost is one round trip per publish, measured in `tests/bench/messaging`. [Task 5]
3. **A publish that no queue is bound to.** Default: **accepted and dropped by the broker; `Publish`
   returns nil.** No consumer may exist yet (a new event, or a consumer not deployed), and failing the
   producer's request for that would couple services. The risk is that events published before the first
   `Subscribe` ever declares the queue are lost. The other choice is `mandatory` plus an
   `ErrUnroutable`. The driver's own moves into retry and dead-letter queues are always mandatory, because
   losing those would lose a message the broker had already delivered. [Task 5]
4. **Reconnection.** Default: **the driver's own loop, with amqp091-go's built-in `Config.Recovery`
   left off.** v1.17.0 marks `Recovery` "Experimental", and it reopens consumers on its own, so delivery
   tags change under the driver's acks. The loop:
   - redials with backoff from 100 ms, doubling up to 15 s, with ±20% jitter, until `Close`; the backoff
     starts over only after a connection lived 15 s, so a broker that accepts and drops at once is not
     redialed every 100 ms;
   - redeclares the exchange and every subscription's topology, then restarts the consumers. Every
     subscription is declared even if the broker refuses one (a queue swapped from outside): a refusal
     affects only that subscription, its keeper mends it or it stays refused, and the connection is
     installed, or the publishing channel reopened, after all of them were tried. Only a lost connection
     fails the step;
   - makes a `Publish` called while disconnected wait for the next connection until its context ends;
   - republishes a `Publish` whose confirm was lost with the connection on the next connection, with the
     same ID, so it may arrive twice;
   - mends a channel the broker closes while the connection lives (the exchange or a queue deleted from
     outside) without redialing: the publishing channel is reopened with the exchange and every
     subscription's topology redeclared (deleting an exchange deletes the queues' bindings), and a
     subscription's keeper reopens its consumer and redeclares its topology;
   - keeps running while `Close` waits for handlers, so a handler's follow-up `Publish` can still get
     through; `Close` ends it. `connection.restored` is logged when the connection and the publishing
     channel are back; the subscriptions restore on their own right after (each keeper), so one may still
     be restoring when the line is written;
   - rebinds periodically: an exchange deleted from outside takes the bindings with it, and a consumer is
     told nothing, while whoever declares the exchange again first (another process, an operator, a
     `Subscribe`) leaves it bare, so a `Publish` succeeds and the message is dropped. Each
     subscription's keeper therefore binds its queue again every minute (`QueueBind` per topic,
     idempotent, one round trip each plus opening and closing a channel of its own, silent on success,
     idle while the connection is down). If the exchange is gone the bind meets 404, which closes only
     that channel, and the keeper declares the exchange and the topology again. A queue is bound again
     within about a minute after an outside deletion, whether the process publishes or only consumes (a
     publisher's 404 path mends it at once); a message published to the bare exchange before then is
     dropped. The interval is a constant. The rebind ends with `Close`.

   [Task 7]
5. **Concurrency and prefetch.** Default: **`Concurrency` 8 handlers per subscription, with prefetch
   equal to `Concurrency`.** So the broker never hands a process more messages than it can run at once,
   and a message waiting in the process is not unavailable to another replica for longer than needed.
   [Task 1]
6. **A handler that panics.** Default: **recovered, turned into `ErrPanic` (90810), and retried like
   any error**, so a transient panic (a nil from a flaky dependency) heals. A panic every time reaches
   the dead-letter queue after the last attempt. The alternative is straight to the dead-letter queue.
   [Task 2]
7. **How attempts are counted.** Default: **attempt 1 is the first delivery; each scheduled retry adds
   one; with the default delays a message is tried 5 times (4 retries).** A redelivery after a lost
   connection or a crash is not an attempt: the handler did not fail, the process did. RabbitMQ counts
   those itself, and the work queue's delivery limit of 20 sends a message that keeps crashing the
   process to the dead-letter queue. Retries cannot be turned off; a handler that wants no retry returns
   `Permanent`. [Task 2]
7a. **Retries per queue.** **Ruled by the founder, 2026-12-01: retries are configured per queue.**
   `Subscription.RetryDelays` is that queue's own backoff, so its own number of attempts (`len+1`);
   empty takes `Config.RetryDelays` (the service-wide default, `MESSAGING_RETRY_DELAYS`). It has the
   bounds of the setting: 1 to 10 items, each 1 ms to 24 h and a whole number of milliseconds
   (`Subscription.Validate` refuses it with `ErrInvalidSubscription`, `field` `RetryDelays` and the
   reasons the setting has). Queues are still created only by `Subscribe`; there is no separate
   `Declare`. `Concurrency` and `HandlerTimeout` stay the broker's: only retries are per queue. In
   RabbitMQ a queue declares one delay queue per step of its own list, named `<queue>.retry.<step>`
   (founder, 2026-12-01: no unit in the name). A single `<queue>.retry` with a TTL per message was probed on
   4.3.4 and rejected: a message waiting 10 s at the head held back one that waited 300 ms behind it, so
   a backoff needs a queue per step. A longer list only adds delay queues (topology is never removed); a
   step whose delay changed is refused by the broker as `ErrTopology` until an operator deletes that
   queue once drained; a message already waiting in a delay queue still flows back to the work queue.
   [Tasks 2, 5, 6]
8. **Errors that skip the retries.** Default: **`messaging.Permanent(err)`, and any error whose
   outermost fault has kind `InvalidArgument`, go straight to the dead-letter queue.** This is already
   written in `g3deon-architecture` (errors.md, events.md). Every other kind is retried, including
   `NotFound`, `FailedPrecondition` and `AlreadyExists`, since another event may not have arrived yet.
   A use case that knows a transition can never succeed wraps its error in `Permanent`, as events.md says.
   [Task 2]
9. **How long shutdown waits.** Default: **the context given to `Close` is the only bound; there is no
   setting.** A program passes what its platform allows (25 s under Kubernetes' default 30 s grace).
   When the context ends, handlers' contexts are canceled. A message whose handler then fails is
   requeued, not retried and not counted. `Close` returns `ErrShutdownTimeout`. [Tasks 4, 6]
10. **Who declares the topology.** Default: **the driver declares what it uses.** `Open` declares the
    exchange. `Subscribe` declares the work queue, its dead-letter queue, one delay queue per step
    of its delays and the bindings, all idempotently. A queue declared earlier with other arguments fails with
    `ErrTopology`. The driver adds bindings and never removes them: dropping a topic from code leaves
    its binding until an operator removes it. Infrastructure-as-code would need the names and arguments
    below kept in two places. [Task 6]
11. **Message encoding.** Default: **`Body` is raw bytes, plus a consumer-side `messaging.JSON[T]`
    handler adapter, as events.md sketches.** A body that does not decode is `Permanent(ErrDecode)`.
    Unknown fields are accepted, since events grow by adding fields. There is no publish-side helper:
    `json.Marshal` is one line, and the payload type is the service's own (events.md). [Task 2]
12. **fx and OpenTelemetry modules.** Default: **none now.** A `Handler` is a function, so a later
    `otelmessaging` wraps it, as events.md's `c.telemetry.Handler(...)` does. Trace context travels in
    `Headers` (`traceparent`), set by the caller. [none]
13. **The integration module without a broker.** Default: **`TestMain` prints a note to stderr and
    exits 0, so `just integration` stays green without a broker.** `go test ./...` hides a passing
    package's output, so the skip is silent. PostgreSQL's module exits 1 instead, and its `integration`
    recipe has a `case` that skips it with a visible line. Matching it needs that one-line `case` in the
    middle of the justfile, which the founder adds after merging (the handoff gives it), and then
    `TestMain` could exit 1 like PostgreSQL's. [Tasks 5, 9]
14. **Where the RabbitMQ benchmarks live.** Default: **in the same Go package as the memory benchmarks,
    `tests/bench/messaging`.** Without `-v`, a skipped benchmark prints no `--- SKIP`. A module whose
    benchmarks all skip therefore fails `tools/benchtable` (`ErrNoBenchmarks`), which was checked
    2026-12-01 on `tests/bench/postgres` without `POSTGRES_TEST_URL`. Sharing the package with the memory
    benchmarks keeps `just bench-readme` working without a broker. For the RabbitMQ rows to reach the
    README, `bench-readme` must start a broker the way it starts PostgreSQL; the handoff gives the lines.
    [Task 8]
15. **`q.dlq` has no delivery limit.** Default: **declared with `x-delivery-limit=-1`.** An operator reads
    dead letters with get and reject-with-requeue, and each requeue counts toward a limit of 20, after
    which the broker drops a message with no DLX on `q.dlq`. Probed on 4.3.4 (2026-12-01): a quorum
    queue accepts `-1`, and a message rejected with requeue 30 times stays. The cost is that a poison
    message an operator keeps requeueing is never dropped by the broker. [Task 6]
16. **A refusal that lasts is logged at the backoff cap.** Default: **a failed redial (a changed password,
    a closed port) logs `messaging.connection.retrying`, and a restoration the broker keeps refusing logs
    `messaging.subscription.retrying`, each only once the backoff has reached its 15 s cap**, so at most
    about four lines a minute per cause and an outage is not a flood. The alternative is silence until the
    connection returns, which hides a broker that never will. [Task 7]
17. **How a queue's bindings survive an exchange deleted from outside.** Default: **each subscription's
    keeper rebinds its queue every 1 minute** (a constant, `QueueBind` per topic, no log on success).
    The alternative is to rebind only after a reconnect or a publishing channel that was reopened, which
    costs no traffic but leaves a consume-only process unbound after an outside deletion (an exchange
    recreated bare by another process, an operator or a restart of a service that declares it) until it
    restarts or loses its connection, silently: its `Publish` callers elsewhere succeed and the messages
    are dropped. The cost of the default is one round trip per topic, plus opening and closing a
    channel, per queue per minute. [Task 7]
18. **The minimum broker version.** Default: **RabbitMQ 4.3 or later** (tested on 4.3.4). From 4.3 a
    `nack` with requeue no longer counts toward a queue's delivery limit, which `Close` relies on to give
    back the deliveries it prefetched, and the ones a shutdown interrupted, without moving them toward
    `q.dlq` at 20 giveaways. On an older broker each deploy would spend a message's delivery limit.
    A managed broker (a hosted RabbitMQ) therefore must offer 4.3 or later, or a project must pin its
    own version; otherwise shutdowns would count against messages. [Tasks 4, 6]

## Intent

A G3deon service publishes an event after its write, and other services react to it (events.md of
`g3deon-architecture`). `messaging` is that path:

- a `Publisher` that returns only once the broker has the message;
- a `Subscriber` that runs a handler per message with at-least-once delivery, bounded retries with
  backoff, and a dead-letter queue;
- one set of rules that every implementation keeps: in memory for tests, and RabbitMQ in production.

A conformance suite that both implementations pass is what makes "whatever the broker" a tested
claim and not a hope.

**Goals:**
- Ack only after success, so no message is lost.
- A failure is retried a fixed number of times with growing delays, then parked with its attempt count
  and error code.
- A permanent failure is parked at once.
- Shutdown loses nothing.
- After a broker restart or a network drop, publishing and consuming resume without the program doing
  anything.
- The memory implementation behaves like the real one, so a consumer's unit tests mean something.

**Non-goals:**
- Exactly-once delivery: consumers are idempotent, using the message ID.
- Ordering.
- An outbox: events.md names it as the project's to build.
- Request-reply.
- Streams.
- Replaying the dead-letter queue: an operator's shovel or move in the RabbitMQ management UI does it,
  and a later request may add it.
- Per-subscription settings other than the retry delays (the founder, 2026-12-01, made only those per
  queue): `Concurrency` and `HandlerTimeout` are the broker's.

**Anti-goals:**
- An ack before the handler's result is known.
- A retry that fans out again to other queues.
- An error's context or a payload in a header or a log.
- A URL with credentials in an error or a log.
- A global broker.
- A test helper that makes the in-memory broker kinder than the real one.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| A thin wrapper over amqp091-go per project | Each project re-solves retries, confirms and reconnection | Rejected: what this repository exists to stop |
| Retries inside the process (sleep, then call the handler again) | Simple; a crash or a deploy loses the wait, the message is held unacked for minutes, and the broker's ack timeout (30 min) can close the channel | Rejected |
| `nack(requeue=false)` with a dead-letter exchange to one delay queue | No per-step delay, no own header; the attempt count must come from `x-death` | Rejected |
| **The handler's result decided once in the core (`Process`), executed by each implementation; RabbitMQ moves the message by a confirmed, mandatory publish to a delay queue or the dead-letter queue, then acks the original** | One more publish per failure; a crash between that publish and the ack gives a duplicate, which at-least-once allows | **Chosen** |

There is one candidate library, `github.com/rabbitmq/amqp091-go` (v1.17.0), the client RabbitMQ's team
maintains. The benchmark in `tests/bench/messaging` measures the package's own API, as for `snowflake`
and `ids`, not a choice between libraries.

## The API

Module `go.g3deon.com/pkgs/messaging`: the standard library and `go.g3deon.com/pkgs/fault` v0.1.0.

```go
// Message is one event. On Publish, ID, Topic, Body and Headers are the caller's; on delivery, Attempt
// says which try this is.
type Message struct {
	ID      string            // unique per event, what consumers deduplicate on; Publish fills an empty one
	Topic   string            // the event's name, <thing>.<verb>ed ("order.paid")
	Body    []byte            // the payload; at most 1 MiB
	Headers map[string]string // x-correlation-id, traceparent...; keys starting x-messaging- are this package's
	Attempt int               // on delivery: 1, then +1 per retry; Publish ignores it
}

// On delivery, Body is read-only (it is shared with the retry or dead letter that may follow, not
// copied, to save up to 1 MiB per delivery); Headers is the handler's own copy.

type Handler func(ctx context.Context, msg Message) error

type Subscription struct {
	Queue   string   // <service>.<purpose> ("orders.markPaid"); every replica of a service shares it
	Topics  []string // the topics the queue receives
	Handler Handler

	// RetryDelays is this queue's own backoff, so it is tried len(RetryDelays)+1 times. Empty takes the
	// broker's Config.RetryDelays. Same bounds as that setting (founder, 2026-12-01).
	RetryDelays []time.Duration
}

type Publisher interface {
	// Publish returns nil once the broker has the message.
	Publish(ctx context.Context, msg Message) error
}

type Subscriber interface {
	// Subscribe declares what the queue needs and starts its handlers; ctx bounds only that. The
	// handlers run until Close.
	Subscribe(ctx context.Context, sub Subscription) error
}

// Broker is what an implementation gives a program.
type Broker interface {
	Publisher
	Subscriber
	// Close stops taking messages, waits for running handlers until ctx ends, then releases the
	// connection.
	Close(ctx context.Context) error
}

// Config is the part of every implementation's settings that decides how handlers run; config fills it.
type Config struct {
	Concurrency    int             `env:"MESSAGING_CONCURRENCY"     yaml:"concurrency"    default:"8"`
	HandlerTimeout time.Duration   `env:"MESSAGING_HANDLER_TIMEOUT" yaml:"handlerTimeout" default:"30s"`
	RetryDelays    []time.Duration `env:"MESSAGING_RETRY_DELAYS"    yaml:"retryDelays"    default:"1s,10s,1m,10m"`
}

// Permanent marks err as one no retry can fix: the message goes straight to the dead-letter queue.
func Permanent(err error) error

// JSON adapts a handler of T: the body is decoded into a T first (unknown fields allowed); a body that
// does not decode is Permanent(ErrDecode).
func JSON[T any](h func(ctx context.Context, msg Message, v T) error) Handler
```

**For implementations.** These are exported because a driver is another module. Each holds one rule
in one place, so memory and RabbitMQ cannot drift apart.

```go
// Resolve fills the zero fields with the defaults and refuses a setting out of range (ErrInvalidConfig).
func (c Config) Resolve() (Config, error)

// PrepareMessage checks a message for publishing (ErrInvalidMessage) and gives it an ID when it has
// none: 32 lowercase hex characters from crypto/rand.
func PrepareMessage(msg Message) (Message, error)

// Validate checks a subscription (ErrInvalidSubscription).
func (s Subscription) Validate() error

// ValidName reports whether s follows the name rule below (the driver checks its exchange with it).
func ValidName(s string) bool

// Process runs the handler on one delivery and says what to do with it. ctx is the subscriber's: it
// is canceled when Close's deadline passes. cfg must come from Resolve.
func Process(ctx context.Context, cfg Config, sub Subscription, msg Message) Outcome

type Action int

const (
	Ack        Action = iota + 1 // the handler succeeded
	Retry                        // send Outcome.Message to the queue again after Outcome.Delay
	DeadLetter                   // send Outcome.Message to the queue's dead-letter queue
	Requeue                      // shutdown interrupted the handler: give the delivery back, uncounted
)

type Outcome struct {
	Action  Action
	Delay   time.Duration // Retry only
	Message Message       // Retry and DeadLetter: what to send, Attempt and headers already set
	Err     error         // what the handler's failure is logged as (nil for Ack)
}

// The headers this package sets; a published message may not set any key starting with x-messaging-.
const (
	HeaderTopic   = "x-messaging-topic"   // the topic, which a broker's routing may not keep
	HeaderAttempt = "x-messaging-attempt" // the attempt about to run, as decimal text
	HeaderReason  = "x-messaging-reason"  // dead letters: "permanent" or "exhausted"
	HeaderError   = "x-messaging-error"   // dead letters: the fault code number of the last error, as decimal text
	HeaderQueue   = "x-messaging-queue"   // dead letters: the queue the message failed in
)
```

Package `messaging/memory`:

```go
// New is a broker in this process: every rule of messaging, no network. For tests and single-process tools.
func New(cfg messaging.Config, logger *slog.Logger) (*Broker, error)
func (b *Broker) Publish(ctx context.Context, msg messaging.Message) error
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error
func (b *Broker) Close(ctx context.Context) error
// Wait returns once nothing is queued, running or waiting for a retry, or ctx ends (ErrCanceled/ErrTimeout).
func (b *Broker) Wait(ctx context.Context) error
// DeadLetters is every message dead-lettered from queue so far, oldest first, as copies.
func (b *Broker) DeadLetters(queue string) []messaging.Message
```

Package `messaging/messagingtest`:

```go
// Harness is what RunConformance needs from an implementation.
type Harness struct {
	Broker messaging.Broker
	// DeadLetters returns every message dead-lettered from queue so far, oldest first.
	DeadLetters func(ctx context.Context, queue string) ([]messaging.Message, error)
}

// RunConformance runs the semantics every Broker must keep. newHarness is called once per subtest with
// the settings that subtest needs. It returns a fresh broker and registers its own cleanup with t:
// Close, and removing what it declared.
func RunConformance(t *testing.T, newHarness func(t *testing.T, cfg messaging.Config) Harness)

// Recorder is a Publisher that keeps what is published, for a use case's unit tests. Err, when set, is
// returned by Publish instead. Safe for concurrent use.
type Recorder struct {
	Err error
	// unexported fields
}
func (r *Recorder) Publish(ctx context.Context, msg messaging.Message) error
func (r *Recorder) Messages() []messaging.Message // copies, in publish order
```

Module `go.g3deon.com/pkgs/messaging/rabbitmq`: `messaging`, `fault` and `github.com/rabbitmq/amqp091-go`
v1.17.0.

```go
type Config struct {
	URL      string `env:"RABBITMQ_URL" required:"true"`                          // secret: environment only
	Exchange string `env:"RABBITMQ_EXCHANGE" yaml:"exchange" default:"events"`     // the topic exchange events are published to
	messaging.Config                                                               // concurrency, handler timeout, retry delays
}

// Open connects, declares the exchange and starts the reconnection loop.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Broker, error)
func (b *Broker) Publish(ctx context.Context, msg messaging.Message) error
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error
func (b *Broker) Close(ctx context.Context) error
```

`Open`, `memory.New` and `Process` panic on a nil logger or handler that reaches them. A wiring bug at
start is a panic, as with `database.New`. `Subscription.Validate` refuses a nil handler first.

## The rules

### Names and limits (`PrepareMessage`, `Subscription.Validate`, `Config.Resolve`)

- **Names.** A topic, a queue and the exchange are dot-separated segments of `[A-Za-z0-9_-]+`, at
  most 200 bytes. This leaves room for the `.retry.<step>` suffix under AMQP's 255.
  - There are no wildcards: `*` and `#` are refused. Memory matches exact names, so RabbitMQ's patterns
    would be a behavior only one implementation had. A wildcard is the character anywhere in the name,
    also inside a segment (`order.*x`, `or#der.paid`), not only a segment that is just `*` or `#`: a
    message's topic is refused as "wildcard" (and a subscription's queue or topic as "malformed", its
    reasons being a closed set without it), even when the name is malformed in other ways too.
  - A queue whose last segment is `dlq`, or that has a segment `retry`, is refused. It would collide
    with another queue's dead-letter or delay queue.
  - An exchange starting with `amq.` is refused, because RabbitMQ reserves that prefix.
- **Messages.**
  - An ID is 1 to 255 bytes of printable ASCII without spaces (`!` to `~`).
  - A body is at most 1 MiB (1048576 bytes), well under RabbitMQ 4's maximum message size. Events carry
    IDs (events.md).
  - A header key is 1 to 255 bytes (AMQP's short string: amqp091-go closes the whole connection on a
    longer key) and not reserved. Reserved, in any case (ASCII), are keys starting `x-messaging-`, the
    key `x-death`, and keys starting `x-first-death-` or `x-last-death-`: the broker owns the last
    three and a delivery drops them, so memory and RabbitMQ give a handler the same headers. The keys and
    values of the headers together are at most 65536 bytes, since the header table travels in one frame
    that is not split. Values are any text. When several keys are refused, which key (and so which
    reason: empty, reserved prefix, too long) is reported is unspecified: the map is not sorted.
  - `PrepareMessage` sets `Attempt` to 0: `Publish` ignores a caller's `Attempt`, and the broker numbers
    the attempts.
- **Subscriptions.** A subscription has 1 to 64 topics, each valid; a topic listed twice counts once.
  It needs a non-nil handler. On one broker, a queue may be subscribed only once. `RetryDelays`, when
  set, is the queue's own backoff and is checked last, with the bounds and the reasons of the setting
  below.
- **Settings.**
  - `Concurrency` is 1 to 256.
  - `HandlerTimeout` is 1 ms to 15 min, below RabbitMQ's 30-minute delivery acknowledgement timeout
    (`consumer_timeout`, read from the 4.3.4 image as 1800000 ms).
  - `RetryDelays` has 1 to 10 items. Each is 1 ms to 24 h and a whole number of milliseconds, since it
    becomes a TTL and part of a queue name.
  - A zero field takes its default, whether it came from a struct built by hand or an explicit 0 or
    empty value in the environment or the YAML file. So retries cannot be turned off; see question 7.
    This is about the field, not its items: a zero inside a non-empty `RetryDelays` (`1s,0`, in `Config`
    or in a `Subscription`) is not replaced by a default but refused, "below the minimum".
- **The pairs of a refusal.** It is `ErrInvalidMessage`, `ErrInvalidSubscription` or
  `ErrInvalidConfig`, with the pairs `field` or `setting` and `reason`, from a closed set written in
  `doc.go`. The faults never carry the value: a topic or header could hold anything a caller put there.

### Process: one decision for every implementation

`Process(ctx, cfg, sub, msg)` makes one decision per delivery, in this order:

1. **Attempt.** A message whose `Attempt` is below 1 (a foreign producer, a missing header) is taken
   as attempt 1. `delays` is `sub.RetryDelays`, or `cfg.RetryDelays` when the subscription has none (the
   queue's own backoff, founder 2026-12-01), and `max = len(delays) + 1`.
2. **The handler call.** The handler runs with `context.WithTimeout(ctx, cfg.HandlerTimeout)` and a
   deferred `recover`.
   - A panic becomes `fault.New(ErrPanic, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))`.
   - `Process` waits for the handler to return, whatever happens: it cannot run past
     `Concurrency` handlers at once.
   - The handler gets a copy of `Headers` (`maps.Clone`, and an empty map when there are none: a handler's `Headers` is never nil, so a write cannot panic on one implementation and work on another), so its edits never reach a retry or a dead
     letter. `Body` is shared, not copied, and read-only: a copy would cost up to 1 MiB per delivery.
3. **Classification.** Each case below is checked in order:
   - The handler returned nil: **Ack**, even when ctx ended meanwhile; the work is done.
   - The handler failed and ctx is done (shutdown passed its deadline): **Requeue**. The failure is the
     shutdown's, not the message's, so it is neither counted nor dead-lettered.
   - The handler's own deadline passed, and ctx did not end: the error is
     `fault.Wrap(err, ErrHandlerTimeout, "timeout", cfg.HandlerTimeout.String())`, except when it is
     permanent (the next step's test) or the recovered-panic fault `ErrPanic`. Those keep their meaning
     when they come back late: a late `Permanent` or `InvalidArgument` still dead-letters as permanent
     and a late panic still reports 90810, where the wrap would turn them into a retried timeout.
   - The error is permanent, meaning `errors.As` finds a `Permanent` wrapper, or `fault.CodeOf(err).Kind()`
     is `fault.InvalidArgument`: **DeadLetter**, reason `permanent`.
   - `Attempt < max`: **Retry** with `Delay = delays[Attempt-1]`, and `Message` is a copy
     with `Attempt+1` and without `HeaderReason`, `HeaderError` and `HeaderQueue`, which may have
     arrived with the delivery: a message that is retried is not dead.
   - Otherwise: **DeadLetter**, reason `exhausted`.
4. **What a dead letter carries.** `Outcome.Message` of a dead letter is the message as delivered (ID,
   topic, body, the caller's headers, `Attempt` = the attempts made). Its headers also carry
   `HeaderReason`, `HeaderQueue` (`sub.Queue`) and `HeaderError`, which is
   `strconv.Itoa(fault.CodeOf(err).Number())`:
   - a module code (`10801`) for a fault;
   - `12` (Internal) for a plain error;
   - `90810` for a panic.

   Only the number. Never the message, the pairs, the cause or a stack: those stay in the log line, and
   a dead-letter queue can be read by more people than the logs.
5. **Copies.** `Outcome.Message` never shares `Headers` or `Body` with `msg`.

`Permanent(nil)` is nil. `Permanent(err).Error()` is `err.Error()`; it unwraps to err, so `fault.Is` and
`fault.CodeOf` see through it. It implements `slog.LogValuer` by returning the wrapped error's
`LogValue()` (a fault logs its code and pairs as fields) or its text, so the mark does not flatten a
structured log. A `Permanent` inside another fault (`fault.Wrap(Permanent(x), code)`) is still
permanent, since `errors.As` finds it anywhere in the chain; the dead letter's `HeaderError` is then
the outer fault's number.

`JSON[T]` decodes with `encoding/json` into a new `T`:
- A body that is not JSON is `Permanent(fault.New(ErrDecode, "topic", msg.Topic, "type", <T's name>,
  "reason", "Malformed JSON"))`.
- A value of the wrong type is the same fault, with `reason` "Wrong type" and `field`: the path from the
  body to the value in the type's own JSON names (the `json` tag's name, or the Go field's name when it
  has none), joined by dots (`line.unitPrice`), as `encoding/json` reports it, never the spelling of the
  payload's key (a payload's `ORDERID` is `orderID`). A map key or a slice index, which is payload, never
  appears. `type` is `reflect.Type.String()` of `T` (`messaging_test.blindPayment`, `[]order.Line`).
- "Malformed JSON" covers every decode error that is not a type mismatch (a syntax error, truncated
  input, an empty body).

The JSON error itself is not wrapped. A `SyntaxError` quotes a byte of the payload, and the payload
never reaches an error.

### Delivery semantics (every implementation; the conformance suite checks the starred ones)

- \* **At least once.** A delivery is acked only after its handler returned nil, or after its copy is
  safely in a delay queue or the dead-letter queue (RabbitMQ: confirmed). A handler may therefore see a
  message more than once: after a lost connection, a crash, or a crash between the copy and the ack.
  The consumer deduplicates on `msg.ID`, the same ID on every attempt and every redelivery. Duplicates
  without a failure are not expected, and the suite checks that every message is handled once when
  nothing fails.
- \* **Retry.** After a retryable failure, the message comes back to the same queue (and only to that
  queue, never fanned out again to others bound to the topic) no sooner than the step's delay, with
  `Attempt+1`.
- \* **Dead letter.** It happens after `max` failed attempts, or after one permanent failure. The dead
  letter carries the headers above, and the handler is not called again for it.
- \* **Panic and timeout.** A handler's panic is a failure (`ErrPanic`); it never stops the subscriber
  or the process. A handler that overruns `HandlerTimeout` gets its context canceled, and when it
  returns, its failure is `ErrHandlerTimeout`. A handler that ignores its context keeps its slot until
  it returns.
- \* **Concurrency.** No more than `Concurrency` handlers of one subscription run at once.
- **Ordering.** None. Concurrent handlers, retries and redeliveries reorder messages. A consumer that
  needs an order checks a version in its own data.
- \* **Fan-out.** Every subscription whose topics include the message's topic gets its own copy. Within
  one queue, the replicas of a service compete, and each message goes to one of them.
- \* **Subscribe's context** bounds only the declaration. Consumption continues after it is canceled,
  until `Close`.
- \* **Close(ctx)** moves the broker through two states, in this order:
  1. **Closing.** `Subscribe` returns `ErrClosed`. `Publish` is still accepted, because a running handler
     may publish a follow-up event, and a broker cannot tell a handler's `Publish` from anyone else's.
  2. Stop taking deliveries. RabbitMQ cancels its consumers and gives back the deliveries it prefetched
     but did not start, uncounted (`nack` with requeue).
  3. Wait for the deliveries in flight. A delivery is **in flight** from the moment a worker receives it
     to its last acknowledgement, nack or reject: the handler, the move to a delay queue or the
     dead-letter queue and the ack after it, or the nack of a delivery given back. `Close` waits for
     all of them, and never returns nil while a worker still holds one. Memory counts the same way: from
     the take to the end of the settlement.
  4. If ctx ends first: cancel the handlers' contexts and go to step 5. `Close` then returns
     `fault.Wrap(ctx.Err(), ErrShutdownTimeout, "inFlight", n)`, n being the deliveries in flight. RabbitMQ redelivers any delivery left
     unacked. A handler that ignores its context runs on, and its late ack is lost and logged.
  5. **Closed.** `Publish` and `Subscribe` return `ErrClosed`, and the publisher and the connection are
     released. A `Close` that does not overlap one in progress, made after the first returned, returns
     nil.

  **Overlapping `Close` calls.** The earliest deadline ends the handlers (step 4), and every `Close` call
  that overlaps returns the same `ErrShutdownTimeout` if any handler was interrupted, also a call whose
  own ctx has not ended: a call never returns nil for handlers another call's deadline cut. With no
  handler running, an ended ctx is no failure. The connection is released, and `messaging.broker.closed`
  logged, once.

  Releasing the connection ends by the ctx's deadline. With no deadline in ctx the driver allows 5 s,
  and when ctx has already ended (canceled, or past its deadline) it allows 100 ms: the caller said it
  has no time left. A failure of the connection's own goodbye is not `Close`'s.

  Memory drops what is still queued or waiting for a retry. It is a process's memory, and a test calls
  `Wait` first.
- \* **Publish.** It returns nil only when the message is in every bound queue. On memory, that is
  synchronous. On RabbitMQ, the broker confirmed it.
  - A context already ended returns `ErrCanceled` or `ErrTimeout` before anything is sent.
  - The broker copies `Body` and `Headers`, so the caller may reuse its slice.
  - A topic with no subscription is accepted and dropped (question 3).
- **Idempotency guidance** (in `doc.go`):
  - Publish with a meaningful ID when one exists, such as the event's own snowflake. The generated one
    only covers a re-publish of the same `Message` value.
  - Keep the processed IDs, or make the write itself idempotent (a versioned update, `INSERT ... ON
    CONFLICT DO NOTHING`).
  - A handler that finds the event already applied returns nil.

### RabbitMQ (the driver)

The driver's doc says it is tested against RabbitMQ 4.3 (image `rabbitmq:4.3.4-alpine`) and needs 4.3
or later (see "Acks"). It speaks AMQP 0-9-1, and relies on the quorum-queue delivery limit and on
at-least-once dead-lettering.

**What was checked, and how.**
- **Probed on 4.3.4, 2026-12-01:**
  - the delay queue's round trip, with headers intact;
  - an unroutable publish acked without `mandatory`, and return-before-ack with it (200 runs);
  - `PRECONDITION_FAILED` on redeclaring with other arguments;
  - nack versus reject counting toward the delivery limit;
  - `consumer_timeout` of 1800000 ms;
  - `loopback_users.guest = false` in the image.
- **Read in amqp091-go v1.17.0's source:** confirmations on a closed channel, and the return dispatch.
- **Read only, in RabbitMQ's guides:** at-least-once dead-lettering's requirements, the default
  delivery limit, and the requeue of unacked deliveries when a channel closes.

**Topology.** `Exchange` is a durable `topic` exchange (default `events`). For a subscription to queue
`q`, all queues are durable quorum queues, declared in this order:

| Name | Arguments | Why |
|---|---|---|
| `q.dlq` | `x-queue-type=quorum`, `x-delivery-limit=-1` | Parked messages; no TTL, an operator empties it. No delivery limit (probed on 4.3.4, 2026-12-01: a quorum queue accepts -1, and a message rejected with requeue 30 times stays; with 20 it is gone), so an operator who reads dead letters with get and reject-requeue never has one dropped at the 21st |
| `q.retry.<step>` (one per step of the subscription's effective delays, its own `RetryDelays` or else the broker's; the step counts from 1: `q.retry.1` is the wait after the first attempt failed; the delay is the TTL, not part of the name) | `x-queue-type=quorum`, `x-message-ttl=<ms>`, `x-dead-letter-exchange=""`, `x-dead-letter-routing-key=q`, `x-dead-letter-strategy=at-least-once`, `x-overflow=reject-publish` | Expiry sends the message back to `q` alone, through the default exchange. At-least-once dead-lettering needs `reject-publish`, or it falls back to at-most-once (RabbitMQ's quorum-queue guide) |
| `q` | `x-queue-type=quorum`, `x-dead-letter-exchange=""`, `x-dead-letter-routing-key=q.dlq`, `x-delivery-limit=20` | A message redelivered 20 times without an ack (crash loops) goes to `q.dlq` with the broker's `x-death`, not dropped. 20 is RabbitMQ 4's default, set explicitly so the behavior does not depend on the server's |

The bindings are `q` to `Exchange`, with each topic as the routing key. Changing a queue's delays (its
own `RetryDelays`, or the broker's when it has none): more steps only add delay queues and fewer leave
the last ones unused, since topology is never removed. A step whose delay changed is refused by the
broker (it will not redeclare `q.retry.<step>` with another TTL), so `Subscribe` returns `ErrTopology`
naming that queue with the reason `topology conflict`; an operator deletes the queue once it has
drained (a message already waiting in it still flows back to `q` when its TTL expires, since its
dead-letter route is `q`) and `Subscribe` is called again. Two queues on one broker with different
delays each get their own delay queues. The effective
delays are resolved once at `Subscribe`, so every redeclaration (a move that found its queue gone, the
keeper's, the reconnection's) declares the same ones. A queue
redeclared with other arguments fails with `ErrTopology`, naming the queue and wrapping the fixed reason
"topology conflict" (the broker's `PRECONDITION_FAILED`). The driver never wraps a broker refusal's own
text, which may name the user: the reasons are "topology conflict", "access refused", "not found" and
"refused by the broker".

**On the wire.**

- **Publish.** The message goes to `Exchange` with routing key = `Topic`, `DeliveryMode` persistent,
  `MessageId` = `ID`, and headers = the caller's (string values) plus `x-messaging-topic`. It is not
  mandatory.
- **A move.** A retry or a dead letter goes to the default exchange, with routing key `q.retry.<step>`
  or `q.dlq`. It is mandatory and persistent, with `x-messaging-attempt` and, for a dead letter, the
  three dead-letter headers. A dead-lettered message's routing key and exchange are those of the queue
  it came from, which is why the topic travels in a header.
- **Reading a delivery.**
  - The topic comes from `x-messaging-topic`, or else the routing key (a foreign producer).
  - The attempt comes from `x-messaging-attempt`, or else 1.
  - `ID` comes from `MessageId`.
  - Every other header with a string (or `[]byte`) value is kept. The broker's own bookkeeping
    (`x-death`, `x-first-death-*`, `x-last-death-*`) and non-text values are dropped, so a retry never
    carries them back.
  - So a delivered message's `Headers` are exactly what the publisher set: `x-messaging-topic` and
    `x-messaging-attempt` are consumed into `Topic` and `Attempt`, and no `x-messaging-*` key reaches a
    handler. (A dead letter read through a driver's own means, such as the harness's `DeadLetters`, keeps
    `x-messaging-topic`, `-attempt`, `-reason`, `-error` and `-queue`.) The conformance suite compares
    the maps exactly, on every attempt.

**Channels.**
- **Publishing.** One channel in confirm mode serves every `Publish` (amqp091's channel is safe for
  concurrent publishes), with `PublishWithDeferredConfirmWithContext` and `WaitContext`.
  - A nack on a channel that stays open is `ErrPublish` with `reason` `nacked`.
  - A channel the broker closes under a live connection fails the publish that was waiting on it, in
    fixed words and never the broker's text: `ErrTopology` with `exchange` and the reason "not found" for
    a 404, `ErrPublish` with `reason` "access refused" or "refused by the broker" otherwise. The next
    `Publish` waits for the reopened channel and works. A publish that never reached the wire is sent
    again, not refused.
  - amqp091 marks every pending confirmation as not acked when its channel closes (checked in v1.17.0,
    `deferredConfirmations.Close`). So a "not acked" on a channel that is now closed is a lost
    connection, not a nack, and the publish is sent again on the next connection.
- **Consuming.** Each subscription has a consumer channel, with `Qos(Concurrency, 0, false)`,
  `autoAck=false`, and `Concurrency` workers.
- **Moving.** Each subscription has its own channel for moves, in confirm mode, with
  `NotifyReturn(make(chan Return, 1))`, and moves serialized by a mutex.
  - RabbitMQ sends `basic.return` before `basic.ack`. amqp091's reader dispatches the return to the
    buffered channel before it processes the ack (checked: 200 runs on 4.3.4). So after the confirm, a
    non-blocking read of the return channel says whether the move was routed.
  - An unroutable or nacked move makes the driver redeclare the subscription's topology once and try
    again. If that also fails, the delivery is `Reject`ed with requeue. That counts toward the delivery
    limit, so a queue deleted for good ends with the message in `q.dlq`, not lost.

**Acks.**
- `Ack`, `DeadLetter` and `Retry` end in `Ack(false)`, after the move is confirmed.
- `Requeue` is `Nack(false, true)`, which does not count toward the delivery limit.
- The failed-move fallback is `Reject(true)`, which does count.

That split was probed on 4.3.4, 2026-12-01, on a quorum queue with `x-delivery-limit=2` and a DLX. A
message nacked with requeue six times stayed in the queue. A message rejected with requeue reached the
DLQ on the third delivery. RabbitMQ's quorum-queue guide says nack stopped counting in 4.3, so **the
driver needs RabbitMQ 4.3 or later**. On an older 4.x, a shutdown requeue would count, so a service that
restarts 20 times while holding one message would dead-letter it.

An ack on a closed channel is logged (`messaging.message.ackFailed`, warn). The broker redelivers that
message, and the redelivery counts.

**Connection loss mid-handler.** The handler goes on; its context is not canceled. The broker has already
requeued the delivery for another consumer (RabbitMQ's confirms guide: unacked deliveries are requeued
when their channel closes). That is the duplicate idempotency covers.

So when the handler returns and the consumer channel its delivery came from is closed, the worker does
nothing with it: no move, no ack. It logs `messaging.message.ackFailed`. Moving it would leave two live
copies, the move and the broker's requeued original. One window stays: if the channel closes after that
check and before the move, the broker's requeued original (attempt 1) and the copy in the delay queue
(attempt 2) are both live. The handler may see the message twice, which deduplicating on the ID absorbs.
**Reconnection** is question 4. While disconnected, `Subscribe` waits, like `Publish`, until its context
ends (`ErrTimeout`/`ErrCanceled` with pair `reason` "waiting for the broker").

**Open.**
- `amqp.ParseURI` checks the URL. The schemes are `amqp` and `amqps`; a bad URL is `ErrInvalidConfig`
  `setting=URL`, with a fixed reason and no cause. The parser's error is not trusted to leave the
  password out.
- `ctx` bounds the dial, the handshake, the exchange declaration and the switch to confirm mode, so a
  broker that goes silent after the handshake still lets `ctx` end `Open`. Its failure is
  `ErrUnavailable`, with pairs `host` (host:port) and `vhost`. A network error is wrapped as it came; a
  refusal of the handshake by the broker is wrapped as a fixed reason, never the broker's text, which
  may name the user: `username or password not allowed`, `no access to this vhost` (a vhost that does
  not exist too), `no shared authentication mechanism` or `refused by the broker`. Tests prove it for a
  wrong password and a wrong vhost.
- The URL, the user and the password never appear in an error or a log.
- The heartbeat is amqp091's default.

### Logs

The `*slog.Logger` is injected. The driver logs these events, with camelCase keys, never a body or a
header value:

| Event | Level | Pairs |
|---|---|---|
| `messaging.message.retried` | warn | `queue`, `topic`, `messageID`, `attempt`, `delay`, `error` |
| `messaging.message.deadLettered` | error | `queue`, `topic`, `messageID`, `attempt`, `reason`, `error` |
| `messaging.message.requeued` | debug | `queue`, `topic`, `messageID` |
| `messaging.message.ackFailed` | warn | `queue`, `messageID`, `error` |
| `messaging.connection.lost` | warn | `host`, `error` (RabbitMQ) |
| `messaging.connection.restored` | info | `host`, `downFor` (RabbitMQ) |
| `messaging.connection.retrying` | warn | `host`, `attempt`, `error` (RabbitMQ): a failed redial at the backoff's 15 s cap, so about four a minute at most |
| `messaging.subscription.retrying` | warn | `queue`, `attempt`, `error` (RabbitMQ): a restoration the broker refused, at the same cap |
| `messaging.broker.opened` / `messaging.broker.closed` | info | `host`, `exchange` (RabbitMQ) |

`attempt` is the attempt that just ran: a retry is scheduled after attempt n, and a dead letter says how many were made. `delay` is a `slog.Duration`: `logger` writes it as text (`1m0s`, `Duration.String`), and slog's own JSON handler as integer nanoseconds (`60000000000`).

A success logs nothing: the use case logs its own `completed` (config-and-logging.md, "log once").

## Faults (module 908, for `docs/ERRORS.md`)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90801` | `ErrInvalidConfig` | `InvalidArgument` | Invalid messaging setting | `setting` (`Concurrency`, `HandlerTimeout`, `RetryDelays`, `URL`, `Exchange`), `reason` |
| `90802` | `ErrInvalidMessage` | `InvalidArgument` | The message is invalid | `field` (`ID`, `Topic`, `Body`, `Headers`), `reason` |
| `90803` | `ErrInvalidSubscription` | `InvalidArgument` | The subscription is invalid | `field` (`Queue`, `Topics`, `Handler`, `RetryDelays`), `reason` |
| `90804` | `ErrClosed` | `FailedPrecondition` | The broker is closed | `op` (`publish`, `subscribe`) |
| `90805` | `ErrCanceled` | `Canceled` | The messaging call was canceled | `op`, `reason` when waiting for the broker; wraps the context's error |
| `90806` | `ErrTimeout` | `DeadlineExceeded` | The messaging call timed out | `op`, `reason` when waiting for the broker; wraps the context's error |
| `90807` | `ErrUnavailable` | `Unavailable` | The message broker is unavailable | `host`, `vhost`; wraps a network error, or a fixed reason for a refused handshake |
| `90808` | `ErrPublish` | `Internal` | The broker refused the message | `topic`, `reason` (`nacked`, `access refused`, `refused by the broker`) |
| `90809` | `ErrTopology` | `Internal` | Cannot declare the broker topology | `exchange` or `queue`; wraps the broker's error |
| `90810` | `ErrPanic` | `Internal` | A message handler panicked | `panic`, `stack` |
| `90811` | `ErrHandlerTimeout` | `DeadlineExceeded` | A message handler ran out of time | `timeout`; wraps the handler's error |
| `90812` | `ErrDecode` | `InvalidArgument` | The message body cannot be decoded | `topic`, `type`, `reason` (`Malformed JSON`, `Wrong type`), `field` (wrong type only) |
| `90813` | `ErrShutdownTimeout` | `DeadlineExceeded` | Handlers did not finish before the shutdown deadline | `inFlight`; wraps the context's error |

None of them is meant for a client. A use case wraps a failed `Publish` in its own `ErrPublish`
(events.md). `90810`-`90812` are never returned by an API call: they are what a handler's failure is
logged as, and their number is a dead letter's `x-messaging-error`. `90801`-`90803` are the program's
bugs or a bad setting. No pair holds a URL, a credential, a body, a header value, or a setting's value.
`messaging/rabbitmq` defines no codes of its own and uses these, as the database engines share 904.

## Tests

### Where each rule is tested

| Rule | Conformance (memory and RabbitMQ) | RabbitMQ only (integration) | Unit (`tests/units/...`) |
|---|---|---|---|
| Round trip: ID, topic, body, headers, `Attempt` 1; empty ID filled | yes | | |
| Fan-out to two queues; one queue only gets its topics | yes | | |
| Every message handled once when nothing fails | yes | | |
| Retry: delays as lower bounds, `Attempt` 1..max, then success | yes | | `Process` table |
| A retry goes back to its own queue only | yes | | |
| Exhausted, permanent, `InvalidArgument`, panic → dead letter with headers; no error context in headers | yes | wire headers on `q.dlq` | `Process` table |
| Handler timeout → `ErrHandlerTimeout`, retried | yes | | `Process` |
| Concurrency cap | yes | | |
| Subscribe's context canceled after it returns: consumption continues | yes | | |
| Close drains; Close deadline → `ErrShutdownTimeout`, handler context canceled; `ErrClosed` after | yes | | |
| Validation faults and same-queue-twice | yes | | `PrepareMessage`/`Validate`/`Resolve` tables |
| Publish with an ended context | yes | | |
| `HandlerMayAddHeaders`: a message without headers reaches a handler with a non-nil `Headers` it may write to | yes | | `Process` |
| Publish to a topic with no subscription is nil | yes | | |
| `JSON` decode failures | | | yes |
| Topology names and arguments | | yes (passive declare) | |
| Wire format of a publish; a foreign producer's message | | yes (raw amqp091 in the test) | |
| A deleted delay queue: redeclared, message not lost | | yes | |
| Redelivery after a dropped connection mid-handler; publish and consume resume | | yes (TCP proxy) | |
| A queue rebound within about a minute after an exchange deleted and recreated bare from outside | | yes, slow: up to ~70 s, runs only when `RABBITMQ_SLOW_TESTS` is set (the interval is a constant with no hook) | |
| `Close` with an expired context releases the connection within about 100 ms, not 5 s | | yes (stalled proxy) | |
| Publish while the broker is unreachable → `ErrTimeout` | | yes (proxy closed) | |
| Unacked message after a Close deadline goes to the next broker on the queue | | yes | |
| Persistence across a broker restart | argued, not tested: quorum queues, persistent messages, confirms; driving `docker restart` from a test is the recipe's business and not built | | |
| Delivery limit (20 crashes → `q.dlq`) | argued from RabbitMQ's documentation; too slow to test | | |
| URL never in errors or logs; config validation | | wrong password | closed port, bad URLs |
| Memory's `Wait`, `DeadLetters`, copies, log lines | | | yes |

The suite lives in a shipped package and runs in CI on memory. So it defines no fault codes (it uses the
kinds as codes, `fault.New(fault.NotFound, ...)`). It waits by polling with a 10 s cap, checks delays only
as lower bounds (80% of the step, for timer granularity), and gives every subtest its own queue and
topic names so a shared broker works. A test that checks something does *not* happen does so at a
point where the implementation has already decided: after a dead letter appears, the handler count is
final.

### Modules

- **`tests/units/messaging`.** `Config.Resolve`, `PrepareMessage`, `Subscription.Validate`, the codes,
  the `Process` table, `Permanent` and `JSON`; memory through `messagingtest.RunConformance`, plus
  memory's own `Wait`, `DeadLetters` and log lines; `Recorder`; and examples.
- **`tests/units/rabbitmq`**, with no server: the config tags, and `autoenv` filling the embedded
  `messaging.Config` from flat variables and keys; `Open` refusing bad URLs and exchange
  names without the URL in the error; and `Open` on a closed port (`127.0.0.1:1`) giving `ErrUnavailable`
  with no password in the error or the log.
- **`tests/integration/rabbitmq`** (`//go:build integration`). It reads `RABBITMQ_TEST_URL` and exits 0
  with a note when the variable is unset (question 13). It runs `RunConformance`, with a harness that
  uses a unique exchange per broker and deletes every queue it subscribed (the queue, `.dlq`, and
  `.retry.*`) and the exchange. It also runs the RabbitMQ-only rows above and the example.
- **`tests/bench/messaging`.** Memory: publish, the round trip publish → handled, and parallel publish.
  RabbitMQ: publish with confirm, the round trip, and parallel publish; these skip without
  `RABBITMQ_TEST_URL`.

A blind round follows the build (CLAUDE.md), so `go doc -all` of `messaging`, `memory`, `messagingtest`
and `rabbitmq` must be enough to write the conformance-style tests: every rule above, the reason words,
the header names and the queue names.

## Calls made by the lead engineer

- The limits: names up to 200 bytes; a body of 1 MiB; header keys of 255 bytes and headers of 64 KiB in all; 1 to 64 topics; `Concurrency` up to 256;
  `HandlerTimeout` up to 15 min; 1 to 10 retry delays from 1 ms to 24 h.
- The defaults: 8 handlers; 30 s per handler; delays of 1 s, 10 s, 1 min and 10 min (5 attempts); a
  delivery limit of 20; reconnection backoff from 100 ms to 15 s.
- One `Config` for every subscription of a broker, with one per-subscription override: the retry delays
  (the founder's ruling, 2026-12-01, question 7a). `Concurrency` and `HandlerTimeout` have none in v1.
- `Process`, `Outcome`, `PrepareMessage`, `Resolve` and `Validate` are exported for drivers, so the
  rules live once. An `internal` package could not be shared safely across separately versioned modules.
- Quorum queues everywhere, which gives replication, at-least-once dead-lettering and a delivery limit.
- The header prefix `x-messaging-` (and the broker's `x-death`, `x-first-death-*`, `x-last-death-*`), with every header value as text.
- No wildcard topics.
- The message ID format (32 hex characters).
- `memory.Wait` and `messagingtest.Recorder` as the helpers for consumers' tests.

## Left to the builder

File names inside each package, the internal types of the RabbitMQ session, the closed sets of
`reason` words (written in `doc.go`), and the jitter source. Every other point above is decided.
