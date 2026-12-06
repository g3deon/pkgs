# messaging: handoff for the founder

**Status 2026-12-01 (after merging):** sections 1 (both tags pushed), 2 (README), 3 (`docs/ERRORS.md`), 4 (`CLAUDE.md`)
and 5 (`justfile`: the `integration` case and the RabbitMQ broker in `bench-readme`) are done on `main`. Still to do:
`just progress` and `just bench-readme` (section 6), and the open points of section 8.

Built on branch `feat/messaging` (2026-12-01): `messaging` (with `messaging/memory` and
`messaging/messagingtest`) and `messaging/rabbitmq`. Design: `docs/superpowers/specs/2026-12-01-messaging-design.md`;
plan: `docs/superpowers/plans/2026-12-01-messaging.md`. The branch does not touch `README.md`,
`docs/ERRORS.md`, `CLAUDE.md`, `justfile` (except the appended `integration-rabbitmq`), `docs/progress.svg`,
`docs/bench/` or `tools/`: what to add to them after merging is below, ready to paste.

## 1. Tag order

```bash
git tag messaging/v0.1.0 && git push origin messaging/v0.1.0
# messaging/rabbitmq/go.mod: delete the line `replace go.g3deon.com/pkgs/messaging => ../`;
# the `require go.g3deon.com/pkgs/messaging v0.1.0` stays.
(cd messaging/rabbitmq && go mod tidy)
git commit -am "chore(rabbitmq): require messaging v0.1.0 without replace"
git tag messaging/rabbitmq/v0.1.0 && git push origin messaging/rabbitmq/v0.1.0
# From an empty module:
mkdir /tmp/t && cd /tmp/t && go mod init t && go get go.g3deon.com/pkgs/messaging@v0.1.0 \
  && go get go.g3deon.com/pkgs/messaging/rabbitmq@v0.1.0
```

- `go mod tidy` in `messaging/rabbitmq` needs the first tag to be public already, hence the order.
- The test modules (`tests/units/{messaging,rabbitmq}`, `tests/integration/rabbitmq`, `tests/bench/messaging`)
  already require both modules at `v0.1.0` and keep their `replace` lines.
- `messaging/memory` and `messaging/messagingtest` are packages of the `messaging` module (no `go.mod` of
  their own), so they ship with `messaging/v0.1.0`.

## 2. `README.md`

Packages table, after `ids` (the table lists `database/postgres` as its own row, so the driver gets one):

```
| `messaging` | Publishing and consuming events: at least once, retries with backoff, a dead-letter queue; in memory or on RabbitMQ |
| `messaging/rabbitmq` | The RabbitMQ (AMQP 0-9-1) broker, 4.3 or later |
```

Also: the sentence above the bench tables ("PostgreSQL's run against a local server in Docker") should
add "and RabbitMQ's"; then redraw (section 5).

## 3. `docs/ERRORS.md`: replace "To be filled." under `### 908 messaging`

The codes are exactly those of `messaging/faults.go`. The pairs follow `messaging/doc.go` and
`messaging/rabbitmq/doc.go` as built: `op` is `open`, `publish`, `subscribe` or `wait` (memory's `Wait`).

```markdown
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
| `90812` | `ErrDecode` | `InvalidArgument` | The message body cannot be decoded | `topic`, `type`, `reason` (`Malformed JSON`, `Wrong type`), `field` (wrong type only) |
| `90813` | `ErrShutdownTimeout` | `DeadlineExceeded` | Handlers did not finish before the shutdown deadline | `inFlight`; wraps the context's error |

None of them reaches a client: a use case wraps a failed `Publish` in its own error (events.md). `90810`
to `90812` are never returned by a call: they are what a handler's failure is logged as, and their number
is a dead letter's `x-messaging-error`. `90801` to `90803` are the program's bugs or a bad setting. No pair
or text holds a URL, a credential, a body, a header value or a setting's value.

`messaging/rabbitmq` shares module 908 and defines no codes of its own.
```

## 4. `CLAUDE.md`

**Row 17** keeps its description ("Publishing and consuming events with retries and a dead-letter queue,
whatever the broker"). Optionally add the version to the candidates cell: `amqp091-go` (v1.17.0).

**State**: add a paragraph (and, once merged and tagged, add `messaging` and `messaging/rabbitmq` to the
list of tagged modules):

```markdown
`messaging` (17, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-messaging-design.md`) is
publishing and consuming events: at-least-once delivery, bounded retries with backoff, a dead-letter
queue. `messaging` holds the contract, the rules every implementation shares (`Process`, `PrepareMessage`,
`Validate`, `Resolve`, faults of module `908`), `messaging/memory` and the conformance suite
`messaging/messagingtest`; `messaging/rabbitmq` is the driver (amqp091-go v1.17.0, its own reconnection
loop, publisher confirms always on). Retries are configured per queue (founder, 2026-12-01):
`Subscription.RetryDelays` is that queue's backoff and its number of attempts; empty takes
`Config.RetryDelays`; `Concurrency` and `HandlerTimeout` stay the broker's. The driver declares its
topology on `Subscribe` (quorum queues: the work queue, `.dlq`, one `.retry.<step>` queue per step
delay; it adds bindings and never removes anything) and needs RabbitMQ 4.3 or later, tested on
`rabbitmq:4.3.4-alpine`: from 4.3 a requeueing nack does not count toward the delivery limit, which
`Close` relies on. Integration tests: `just integration-rabbitmq` (a throwaway broker in Docker).
Built by Sonnet agents, reviewed by Opus, blind-tested (67 tests, all passing); not merged or tagged yet.
```

**Open decisions**: add to "Open, for the next session" a line "`messaging`: the open points 2 to 18 of
its design, each built on the lead engineer's default (handoff section 8)", plus the two that need the
founder's hand in the justfile (questions 13 and 14).

## 5. `justfile`

- **Appended by the build** (already in the branch): `integration-rabbitmq version="4.3.4-alpine" *flags`.
  It starts `rabbitmq:<version>` (user and password `test`, a random local port), waits on the log line
  `Server startup complete` (a CLI call before the first start completes made the container exit, seen on
  4.3.4), exports `RABBITMQ_TEST_URL`, runs `tests/integration/rabbitmq`, and removes the container on
  exit. `flags` pass to `go test`: `just integration-rabbitmq 4.3.4-alpine -count=5`.
- **`integration`**: today the rabbitmq module is picked up by its `find` and, without `RABBITMQ_TEST_URL`,
  its `TestMain` prints a note to stderr and exits 0 (`go test ./...` hides a passing package's output, so
  the skip is silent). To make it visible like PostgreSQL's, add a pattern to the existing `case "$mod"`:

  ```bash
              tests/integration/rabbitmq)
                  if [ -z "${RABBITMQ_TEST_URL:-}" ]; then
                      echo "   skipped: needs RabbitMQ (just integration-rabbitmq starts one)"
                      continue
                  fi ;;
  ```

  Then `TestMain` may exit 1 without the variable, like PostgreSQL's (design question 13); until then it
  exits 0.
- **`progress`**: leave the rabbitmq integration module out, like PostgreSQL's. It needs a server, and
  without one `TestMain` runs no test, which `tools/progress` reports as `ErrNoTests` and fails the recipe.
  Nothing to change: the loop over `tests/units/*` already takes `messaging` and `rabbitmq`.
- **`bench-readme`**: the RabbitMQ rows reach the README only if the recipe starts a broker. Without
  `RABBITMQ_TEST_URL`, `tests/bench/messaging` prints only the memory rows (the RabbitMQ benchmarks skip).
  One trap must now remove two containers, so replace the PostgreSQL trap and the later
  `[ -n "${name:-}" ] || trap ...` line with this (after `fi` of the PostgreSQL block, add the RabbitMQ
  block):

  ```bash
      # Throwaway servers started below; one trap removes them and the table.
      started=""
      trap 'for n in $started; do docker rm -f "$n" >/dev/null; done; rm -f "${table:-}"' EXIT
      if [ -z "${POSTGRES_TEST_URL:-}" ]; then
          name="pkgs-postgres-bench-$$"
          docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 postgres:18.7-alpine >/dev/null
          started="$started $name"
          # ...the readiness lines and POSTGRES_TEST_URL, unchanged; the old `trap` line is deleted
      fi
      if [ -z "${RABBITMQ_TEST_URL:-}" ]; then
          # As integration-rabbitmq. Through Docker's network on macOS, so its times are not
          # comparable with the memory rows' either.
          name="pkgs-rabbitmq-bench-$$"
          docker run -d --rm --name "$name" -e RABBITMQ_DEFAULT_USER=test -e RABBITMQ_DEFAULT_PASS=test -p 127.0.0.1::5672 rabbitmq:4.3.4-alpine >/dev/null
          started="$started $name"
          for _ in $(seq 1 60); do
              docker logs "$name" 2>&1 | grep -q 'Server startup complete' && break
              sleep 1
          done
          docker exec "$name" rabbitmq-diagnostics -q check_port_connectivity >/dev/null
          port=$(docker port "$name" 5672/tcp | head -1 | sed 's/.*://')
          export RABBITMQ_TEST_URL="amqp://test:test@127.0.0.1:${port}/"
      fi
  ```

  The scratch script `.superpowers/messaging/bench-rabbitmq.sh` (ignored) does the same steps by hand.
  The comment above the recipe ("PostgreSQL's without POSTGRES_TEST_URL...") should also name RabbitMQ.
- **Slow tests**: `RABBITMQ_SLOW_TESTS=1 just integration-rabbitmq` also runs the two rebind tests
  (`TestRebind_ExchangeRecreatedBare`, `TestRebind_ExchangeLeftGone`, up to about 70 s each: the
  keeper's rebind interval is a one-minute constant). Without it they skip, and the picture shows them
  as pending.

## 6. Redraws and counts

After merging, the founder runs `just progress` and `just bench-readme` (the build wrote neither the
picture nor the README tables). Counts measured on 2026-12-01 at HEAD `190c2c6`, one cell per test
function (as `tools/progress` draws, subtests inside the function):

| Module | Test functions | Subtests | Result |
|---|---:|---:|---|
| `tests/units/messaging` (`messaging`) | 113 | 388 | all pass |
| `tests/units/rabbitmq` (`rabbitmq`) | 6 | 7 | all pass |
| `tests/integration/rabbitmq`, `just integration-rabbitmq 4.3.4-alpine -count=1` | 67 (65 pass, 2 skipped: the slow rebind tests) | 94 | exit 0 |

Unit cells to add to the picture: 119. The integration module is not in `progress` (section 5).

**Benchmarks** (`tests/bench/messaging`, Apple M5, `-count 5`, median; from `.superpowers/messaging/bench-raw.txt`,
which predates the per-queue retry change: the memory path is unchanged, so rerun anyway for the README):

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `Memory/Publish` | 1.20 µs | 698 B | 6 |
| `Memory/RoundTrip` | 1.35 µs | 640 B | 7 |
| `Memory/PublishParallel` | 921 ns | 841 B | 4 |
| `RabbitMQ/Publish` (confirm) | 1.73 ms | 4.71 KiB | 115 |
| `RabbitMQ/RoundTrip` | 1.10 ms | 4.71 KiB | 116 |
| `RabbitMQ/PublishParallel` | 243 µs | 4.11 KiB | 97 |

The RabbitMQ rows are noisy: the five runs of one benchmark span up to 13x (`PublishParallel`: 144 µs to
1.89 ms), the broker runs in Docker beside the benchmark on a laptop, and the median is a coarse summary.
Read them as "about a millisecond per confirmed publish", not as a precise figure.

Checks run at HEAD for this handoff (plan Task 9, step 1):

- `just check`: exit 0 (55 modules: gofmt, vet and `-race` tests of the unit and package modules, vet with the integration tag of the integration and bench modules)
- `just integration` (no broker): exit 0; the rabbitmq module reports `ok` in 1.2 s with no broker (`TestMain` returns 0), PostgreSQL's prints its `skipped` line
- `just integration-rabbitmq 4.3.4-alpine -count=1`: exit 0 (table above).
- `just integration-rabbitmq 4.3.4-alpine -count=5` at 190c2c6 (the last code change; 36ea34d only rewraps
  comments): exit 0 in 186 s, with `-race`. The slow rebind tests passed once with `RABBITMQ_SLOW_TESTS=1`
  in the second final review.

## 7. The blind round

67 blind tests, all passing: 48 unit (`tests/units/messaging/blind_test.go`, `TestBlind*`) and 19
integration (`tests/integration/rabbitmq/blind_test.go`, needs the broker). The tester saw only the
`go doc -all` headers of `messaging`, `messaging/memory`, `messaging/messagingtest` and
`messaging/rabbitmq`, plus `docs/ERRORS.md` and `docs/CONVENTIONS.md`. The header pack is in
`.superpowers/blind/` (`messaging.txt`, `messaging-memory.txt`, `messaging-messagingtest.txt`,
`messaging-rabbitmq.txt`, and `messaging-pack/`), ignored by git. The blind tests are in the counts above.
To repeat it after an API change, regenerate the four headers with `go doc -all`.

## 8. Open for the founder (design numbering; each built on its default)

**Ruled by the lead engineer on the founder's delegation, 2026-12-06.** Every point stands on its default, with two changes: 13, the integration module run
without `RABBITMQ_TEST_URL` now exits 1 like PostgreSQL's (`just integration` already leaves it out when the
variable is unset, so nothing else goes red; Redis's, S3's and libSQL's follow the same rule), and 14,
`bench-readme` starts a RabbitMQ (already in the `justfile`). Nothing in this section is open any more.

1. **Retry wait:** a delay queue per backoff step (`<queue>.retry.<step>`, per-queue TTL, back to the work
   queue through the default exchange), attempt in header `x-messaging-attempt`.
2. **Publisher confirms:** always on, not configurable.
3. **Publish with no queue bound:** accepted and dropped by the broker, `Publish` returns nil (the other
   choice is `mandatory` plus an `ErrUnroutable`). Moves into retry and dead-letter queues are mandatory.
4. **Reconnection:** the driver's own loop (100 ms to 15 s with jitter), amqp091-go's experimental
   `Recovery` off; unconfirmed publishes are resent with the same ID (may arrive twice).
5. **Concurrency and prefetch:** 8 handlers per broker, prefetch equal.
6. **A handler that panics:** recovered as `ErrPanic` (90810) and retried like any error (the other choice
   is straight to the dead-letter queue).
7. **Attempts:** attempt 1 is the first delivery; a redelivery after a crash is not an attempt; default 5
   attempts. Retries cannot be turned off: `Permanent` skips them.
7a. **Retries per queue: ruled by the founder, 2026-12-01.** `Subscription.RetryDelays` (1 to 10 items,
   1 ms to 24 h, whole milliseconds); empty takes `Config.RetryDelays`. `Concurrency` and `HandlerTimeout`
   stay per broker. Queues are created only by `Subscribe`. Delay queues are named by step, `<queue>.retry.1`, `.2`...
   (founder, 2026-12-01: no unit in the name). Changing a queue's delays adds queues and removes none; a step whose
   delay changed is refused as `ErrTopology` until the operator deletes that queue.
8. **Errors that skip the retries:** `Permanent(err)` and any outermost fault of kind `InvalidArgument`.
9. **Shutdown:** the context given to `Close` is the only bound; at the deadline handlers are canceled and
   `Close` returns `ErrShutdownTimeout`.
10. **Topology:** the driver declares it (`Open` the exchange, `Subscribe` the queues and bindings); bindings
    are added, never removed; a queue declared with other arguments is `ErrTopology`.
11. **Encoding:** `Body` is raw bytes plus a consumer-side `messaging.JSON[T]`; a body that does not decode
    is `Permanent(ErrDecode)`; no publish-side helper.
12. **fx and OpenTelemetry modules:** none now; `traceparent` travels in `Headers`, set by the caller.
13. **Integration module without a broker:** `TestMain` exits 0 with a note. Needs the one-line `case`
    (section 5), then it could exit 1 like PostgreSQL's.
14. **RabbitMQ benchmarks:** in the same package as the memory ones; they reach the README only if
    `bench-readme` starts a broker (section 5).
15. **`q.dlq` has no delivery limit** (`x-delivery-limit=-1`); a poison message an operator keeps requeueing
    is never dropped by the broker.
16. **A lasting refusal is logged at the backoff cap** (15 s): at most about four lines a minute per cause.
17. **Rebinding:** each subscription's keeper rebinds its queue every minute (a constant), so a consumer
    survives an exchange recreated bare from outside; the cost is one round trip per topic per queue per
    minute.
18. **Minimum broker version:** RabbitMQ 4.3 or later (tested on 4.3.4). A hosted RabbitMQ must offer it, or
    a shutdown spends a message's delivery limit.

## 9. Container and test notes

- Image: `rabbitmq:4.3.4-alpine`. The recipe's container is named `pkgs-rabbitmq-test-<pid>` and is removed
  on exit.
- If Docker Hub answers 429 (unauthenticated pull limit), pull the same image once through Google's mirror:

  ```bash
  docker pull mirror.gcr.io/library/rabbitmq:4.3.4-alpine
  docker tag mirror.gcr.io/library/rabbitmq:4.3.4-alpine rabbitmq:4.3.4-alpine
  ```

- Without `RABBITMQ_TEST_URL` the integration module and the RabbitMQ benchmarks do nothing and exit 0.
