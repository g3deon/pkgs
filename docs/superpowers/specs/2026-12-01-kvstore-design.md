# kvstore: design

Status: proposed (2026-12-01). The build proceeds on the defaults below unless the founder overrules
them.

## Open for the founder

Each item has the lead engineer's default, which the plan is written on.

1. **valkey-go or rueidis, if they tie.** Their sources at v1.0.80 are the same code: the same 51 root
   files, `pipe.go` differs only in the import path, and both have the same `go.mod`, licence
   (Apache-2.0) and release day (2026-11-16). They will tie on speed. **Default: `valkey-go`.** It is the
   client of the Valkey project, and the driver targets the protocol, not a vendor. go-redis v9 is a
   different code base and is scored normally.
2. **Is `REDIS_URL` a secret given only by the environment, or one a stage file may hold sealed?**
   **Default: environment only** (`env` tag, no `yaml` tag), as `DATABASE_URL` and the guide's rule ("a
   secret has an `env` tag and no `yaml` tag"). Adding `yaml:"url"` later lets `config` read it sealed
   from a stage file; nothing else changes.
3. **A fault never names the key.** Keys often hold personal data: `rate:login:<email>`, an IP
   address, a token ID. **Default: no key and no value in any fault, log or error text.** A fault names
   the operation (`op`) only, and a caller that wants the key in its own logs wraps the fault with its
   own pairs.
4. **Size limits.** **Default: a key of 1 to 1024 bytes and a value of at most 1 MiB**, the same in
   memory and on a server. Redis allows 512 MB. The limits keep the store for short values and keep
   `memory` and the server alike.
5. **No key prefix in the driver.** **Default: none.** A caller names its keys (`<service>:<use>:<id>`).
   Services that share one server use different database numbers in the URL (`/1`, `/2`) or ACL users.
6. **One server, no Cluster or Sentinel.** **Default: one endpoint** (a standalone server or a managed
   service's single endpoint). Cluster would need a hash tag in keys and a different client setup. It is
   a later request.

Added during the build (2026-12-01); the build follows each default:

7. **The benchmark ran on a loaded machine** (other sessions building, load 10–18), and its
   `Increment` rows predate the script changes below. The verdict holds under every load-resistant
   scoring the reviewer tried. **Default: keep it**; `just bench-readme` publishes fresh numbers.
8. **The Increment script changed after the final reviews** (see "Changed after ..." under
   Approaches): a guarded `redis.replicate_commands()`, then `PEXPIRE` only when `PTTL` is -1, instead
   of `PEXPIRE ... NX`, so Redis 5.0–6.x cannot leave a counter without an expiry. **Default: keep it.**
9. **A `Get` with no deadline against a dead server** waits as long as valkey-go retries. The doc
   tells callers to give every call a deadline and to treat `ErrUnavailable` as revoked in a
   revocation check. **Default: document, don't cap.**

## Intent

Services need a few short-lived values shared between their replicas:

- **revocations:** a token ID revoked until the token would have expired anyway;
- **counters:** a rate limit's window;
- **markers:** an idempotency key, a "done once" flag.

`kvstore` gives these values one small port, `kvstore.Store`. It has an in-memory implementation for
tests and single-process programs (`kvstore/memory`) and a driver for Redis or Valkey
(`kvstore/redis`). Both pass one conformance suite (`kvstore/kvstoretest`), so a use case tested on
memory behaves the same in production. **Every value expires:** no method stores without a TTL, so the
store never fills with values nobody removes. Faults are module **910**. Written from scratch.

**Goals:**
- the three uses above in five methods;
- a counter's first increment and its expiry are one step on the server;
- `memory` and the driver are interchangeable, which the shared suite proves;
- no secret, key or value in any error or log;
- the driver's client is chosen by a benchmark kept in `tests/bench/kvstore`.

**Non-goals:**
- a Redis client: no lists, hashes, sets, pub/sub, scans, pipelines or client-side caching;
- reading a value's remaining TTL;
- incrementing by more than 1;
- Cluster and Sentinel;
- fx and OpenTelemetry modules (opt-in later, as `fxkvstore` and `otelkvstore`, if asked);
- choosing fail-open or fail-closed when the store is down. That is the caller's choice: a revocation
  check should fail closed, and the doc says so.

**Anti-goals:**
- a value that never expires;
- a counter that a crash between two commands leaves without an expiry;
- the URL or password, a key or a value in a fault, an error text or a log;
- a project that imports `kvstore` and finds a Redis client in its `go.sum`;
- `memory` and the driver disagreeing on any rule the suite can check.

## Approaches

**The counter's atomic expiry.** Three ways were considered.

| Approach | Trade-off | Outcome |
|---|---|---|
| `INCR`, then `PEXPIRE` in a second round trip | A crash or a lost connection between the two leaves a counter that never expires | Rejected (anti-goal) |
| `MULTI` / `SET k 0 PX ttl NX` / `INCR k` / `EXEC` | Atomic, and needs no scripting. But a key that already exists without a TTL (written by another tool) never gets one, and it takes four commands per call | Rejected |
| **A Lua script: `INCR`, then `PEXPIRE` when `PTTL` says the key has no expiry, run by `EVALSHA` (with `EVAL` when the server answers `NOSCRIPT`)** | One command, atomic on the server. It gives a TTL to any counter that lacks one and never extends a TTL that is set. Needs only scripting (no `NX` option, which is Redis 7.0 or later) | **Chosen** |

The script, verbatim:

```lua
if redis.replicate_commands then redis.replicate_commands() end
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n
```

Changed after the final review (2026-12-01): `PTTL` check instead of `PEXPIRE NX`, so Redis 6 cannot leave a counter without expiry.
(`PEXPIRE ... NX` is a wrong-arity error on Redis 6.x, raised after `INCR` has run and not rolled back.)
Changed after the second final review (2026-12-01): the script starts with `redis.replicate_commands()`, because on Redis 5.0 to 6.2 with `lua-replicate-commands no` a write after `PTTL` (a `random` command) is refused after `INCR` has run; on Redis 7.0 or later and on Valkey it is a no-op that returns true.
Changed after the third final review (2026-12-01): the call is guarded (`if redis.replicate_commands then ... end`), so a future server that drops the deprecated function cannot break every Increment. Its Increment benchmark rows predate both script changes.
Changed after the blind round (2026-12-01): rule 6 of the classification also covers a reply of a type the command never gets (every method checks its reply, so a `SetIfAbsent` never reads an array as "stored"); `reply` is read from the raw reply, so an `ERR` reply is `ERR` whatever its text says, with two exceptions that can only yield a code on the list: the connection's handshake (`HELLO`, `AUTH`, `SELECT`), whose error reaches the driver with `ERR ` already removed by the client, and `Increment` on Redis 6.2, which wraps the script command's error in an `ERR` reply naming the script (the word after the script position is the reply when it is on the list); `host` is the address `Open` dials, with `:6379` added when the URL has no port; a decimal outside `int64` is `Not an integer`; keys that differ after a NUL are held apart.

Probed on 2026-12-01 against `redis:8.12.0-alpine` (8.12.0) and `valkey/valkey:9.2.1-alpine` (9.2.1);
the two servers gave identical results:

- two calls return 1, then 2, and `PTTL` stays near the first call's 60000;
- on a key holding `5` with no TTL, it returns 6 and gives the key the TTL;
- `-5` gives −4;
- `abc`, `01`, ` 5`, `+5` and `-0` are refused with `ERR value is not an integer or out of range`;
- `9223372036854775807` is refused with `ERR increment or decrement would overflow`;
- Redis adds `script: <sha>, on @user_script:1.` to the error and Valkey adds `script: on
  @user_script:1.`, so errors are matched by substring;
- after the final review, the script was run again (the whole integration module, `-race -count=5`) on
  `redis:6.2.24-alpine`, Redis 8.12.0 and Valkey 9.2.1: it passes on all three, and the old `NX` script
  failed every `Increment` on 6.2 with `reply=ERR`;
- `SET k v PX 1000 NX` answers OK, then nil;
- `SET k v PX 0` is refused (`ERR invalid expire time`), so a positive TTL under 1 ms must be rounded up
  (see the rules below).

**The client** is chosen by the benchmark below, between `github.com/valkey-io/valkey-go` v1.0.80,
`github.com/redis/rueidis` v1.0.80 (both 2026-11-16) and `github.com/redis/go-redis/v9` v9.24.1
(2026-11-27). Versions were checked with `go list -m -json <mod>@latest` on 2026-12-01.

What the module graphs pull in:
- valkey-go and rueidis require `golang.org/x/sys` (their `gomega` is a test dependency);
- go-redis requires `cespare/xxhash`, `zeebo/xxh3`, `klauspost/cpuid`, `go.uber.org/atomic` and
  `golang.org/x/sys`. It also logs through a package-level logger (`internal.Logger`, 114 call sites),
  which a driver could only silence globally.

**The missing key** is `(nil, false, nil)` from `Get`, not a `NotFound` fault. Absence is the normal
answer: most revocation checks find nothing, and an absent marker is the common case. A fault there
would cost an allocation on the hot path and a `fault.Is` in every caller. `false` cannot be mistaken
for a failure.

## The API

### `kvstore` (module `go.g3deon.com/pkgs/kvstore`; standard library and `fault`)

```go
const (
	MaxKeyBytes   = 1024    // a key is 1 to 1024 bytes, any bytes
	MaxValueBytes = 1 << 20 // a value is 0 to 1 MiB
)

// Store holds short-lived values shared between a program's replicas. Every value expires.
type Store interface {
	// Get returns a copy of the value and true, or nil and false when the key holds nothing
	// (never set, deleted or expired).
	Get(ctx context.Context, key string) ([]byte, bool, error)
	// Set stores value under key for ttl, replacing any value and its expiry.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	// SetIfAbsent stores value for ttl only when the key holds nothing, and says whether it did.
	// An existing value keeps its value and its expiry.
	SetIfAbsent(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error)
	// Increment adds 1 to the counter under key and returns the new count. A key holding nothing
	// becomes 1 and expires after ttl. A key that already has an expiry keeps it, so a window
	// is fixed from its first increment.
	Increment(ctx context.Context, key string, ttl time.Duration) (int64, error)
	// Delete removes the key's value. A key holding nothing is not an error.
	Delete(ctx context.Context, key string) error
}
```

**Rules**, the same for every implementation. The suite checks each one.

- **Checks run in this order.** First the arguments:
  - a key of 0 bytes or over `MaxKeyBytes`;
  - on writes, a value over `MaxValueBytes`;
  - on `Set`, `SetIfAbsent` and `Increment`, a `ttl <= 0`.

  Then a closed store, then the context: one already canceled or past its deadline. A refused call
  changes nothing.
- **A TTL is rounded up to a whole millisecond** (1 ns becomes 1 ms, 1.5 ms becomes 2 ms), because a
  server keeps milliseconds and refuses `PX 0`. The rounding divides first and adds 1 ms on a
  remainder, so it cannot overflow.
- **There is no maximum TTL.** The longest `time.Duration` (`math.MaxInt64`, about 292 years) becomes
  9223372036855 ms. Both servers accept that in `SET ... PX` and in the script's `PEXPIRE`: probed on
  2026-12-01, `PTTL` then reads about 9223372036843. A caller that wants "forever" has to say so in
  years, which is the point.
- **A value is copied** on the way in and on the way out. A nil value is stored as empty, and `Get`
  returns a non-nil empty slice for it.
- **Keys and values are any bytes:** NUL, newlines and invalid UTF-8 are allowed.
- **A counter is a value.** `Increment` stores the count as canonical decimal text, so `Get` reads `"3"`.
  It can also increment a value written by `Set` when that value is canonical decimal `int64`
  (`-5`, `0` and `41` are; `01`, `+5`, ` 5` and `-0` are not, as the servers decide).
  - A value that is not canonical decimal, or a decimal outside `int64`, is refused with
    `ErrNotCounter` (`Not an integer`); one at
    `MaxInt64` is refused with `ErrNotCounter` (`Overflow`). Both refusals leave the value and its expiry
    unchanged.
- **Expiry.** A value set for `ttl` at instant `t` is readable before `t+ttl` and is gone from `t+ttl`
  on.
  - In `memory`, that instant is exact.
  - On a server it is the server's clock: the value is gone after `t+ttl` and, as a client sees it,
    within a few milliseconds of it.
- Implementations are safe for concurrent use. `Increment` never loses a count, and of several
  `SetIfAbsent` calls on one key exactly one stores.

### Faults (module 910, in `kvstore/faults.go`)

All codes live in the core, so `fault.Is(err, kvstore.ErrUnavailable)` holds whichever implementation
runs. `memory` returns `91001`–`91005`; the driver may return any code. No pair, error text or log holds
a key, a value, the URL, the user name or the password.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91001` | `ErrInvalidArgument` | `InvalidArgument` | Invalid key-value store argument | `op`, `reason`: `Empty key`, `Key too long`, `Value too large`, `TTL not positive` |
| `91002` | `ErrNotCounter` | `FailedPrecondition` | The value is not a counter | `op` (`increment`), `reason`: `Not an integer`, `Overflow` |
| `91003` | `ErrClosed` | `FailedPrecondition` | The key-value store is closed | `op` |
| `91004` | `ErrCanceled` | `Canceled` | The key-value store call was canceled | `op`; wraps the context's error |
| `91005` | `ErrTimeout` | `DeadlineExceeded` | The key-value store did not answer in time | `op`; wraps the context's error |
| `91006` | `ErrUnavailable` | `Unavailable` | The key-value store is unavailable | `op`; `host` (only with `op=open`); either `reply` (a server error code from a closed list, `ERR` for any other; never the error's text), or the client's network error as the cause |
| `91007` | `ErrCommand` | `Internal` | A key-value store command failed | `op`, `reply` (a server error code from the closed list: `WRONGTYPE`, `NOPERM`, `ERR`…; `ERR` for any other); no cause |
| `91008` | `ErrInvalidConfig` | `InvalidArgument` | Invalid key-value store setting | `setting` (`URL`), `reason`: `Empty`, `Invalid URL`; no cause |

- **`op`** is one of `get`, `set`, `setIfAbsent`, `increment`, `delete`, `open`.
- **A server's error text never becomes a cause** (`reply` is a code from a closed list, and `ERR` for
  a reply whose first word is not on it, `ERR` itself included: an `ERR` reply is `ERR` whatever its
  text says; the two exceptions, the connection's handshake and `Increment` on Redis 6.2, are in the
  note "Changed after the blind round" above). Some server errors repeat a command's arguments, and so a
  key: `unknown command ... with args beginning with`.
- **A network error is kept as the cause.** Its text names the address, never the password; the tests
  check this.
- **What reaches a client.** `91001` may come from a client's input (an idempotency key too long). A
  caller that passes client text checks `MaxKeyBytes` first. Every other code is the program's.
- **Which server replies are `ErrUnavailable`:** `OOM`, `LOADING`, `BUSY`, `MASTERDOWN`, `READONLY`,
  `TRYAGAIN`, `CLUSTERDOWN`, `NOAUTH` and `WRONGPASS`, plus any connection failure. Every other server
  reply is `ErrCommand`, except the two `INCR` refusals, which are `ErrNotCounter`.

### `kvstore/memory` (a package of the `kvstore` module)

```go
type Option func(*options)
func WithClock(now func() time.Time) Option // default time.Now
func New(opts ...Option) *Store            // *Store implements kvstore.Store
func (s *Store) Close() error              // later calls are ErrClosed; Close again is nil
func (s *Store) Len() int                  // entries held, expired ones not yet swept included
```

- One mutex. **No goroutine**, so none can leak.
- **Bounded memory.** `Get` removes the expired entry it finds. Every write (`Set`, `SetIfAbsent`,
  `Increment`) counts: when the writes since the last sweep reach `max(1024, Len() right after the last
  sweep)`, that write first removes every expired entry. The store therefore holds at most about twice
  the live entries plus 1024, at O(1) amortized cost. Go maps do not shrink, so the map's capacity stays
  at its high-water mark.
- `memory` is for tests and for one process. Two replicas each with their own `memory` share nothing.
  The doc says production uses the driver (the guide: production refuses in-process stores).

### `kvstore/kvstoretest` (a package of the `kvstore` module)

```go
// Harness opens a fresh store for one subtest and returns it with the function that lets time pass
// for it: a fake clock's Advance for memory, time.Sleep for a server. It registers its own cleanup.
type Harness func(t *testing.T) (store kvstore.Store, wait func(time.Duration))

// Run runs the conformance suite: every rule of kvstore.Store, as parallel subtests.
func Run(t *testing.T, open Harness)

// Clock is a fake clock safe for concurrent use, for memory.WithClock.
type Clock struct{ /* mutex, now */ }
func NewClock(start time.Time) *Clock
func (c *Clock) Now() time.Time
func (c *Clock) Advance(d time.Duration)
```

- **Keys.** Each subtest writes only keys under its own unique prefix
  (`kvstoretest:<unix nanos>:<counter>:`), so runs of `-count=5` and parallel subtests never meet on one
  server. Nothing is flushed.
- **Expiry against a server's own clock.** The suite only asserts "still there" and "gone" with wide
  margins, never an exact instant:
  - "gone": a 500 ms TTL, then a wait of 1 s;
  - "still there": a 10 s TTL, read at once;
  - the fixed window: a 1 s TTL; increment; wait 600 ms; increment; wait 600 ms more; the key is gone.
    Had the second increment extended the window, the key would live until about 1.6 s, so the margin is
    400 ms either way.

  With a fake clock, these waits take no time. The exact instants (`t+ttl-1ns` present, `t+ttl` gone,
  1 ns rounded to 1 ms) are tested on `memory` only, in its unit tests.
- **Check order.** It is checked on every store:
  - an invalid argument with a canceled context gives `ErrInvalidArgument`;
  - a closed store with a canceled context gives `ErrClosed`.
- **A closed store.** If the store also implements `io.Closer`, a subtest closes it and expects
  `ErrClosed` from every method and `nil` from a second `Close`.

### `kvstore/redis` (module `go.g3deon.com/pkgs/kvstore/redis`)

It requires the standard library, `kvstore`, `fault` and the winning client.

```go
// Config is the driver's settings; config fills it.
type Config struct {
	URL string `env:"REDIS_URL" required:"true"` // secret: environment only (Open for the founder, 2)
}

// Open connects to the server, checks it answers (PING), logs kvstore.opened and returns the store.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Store, error)
func (s *Store) Get / Set / SetIfAbsent / Increment / Delete // kvstore.Store
func (s *Store) Close() error // later calls are ErrClosed; Close again is nil
```

- **The URL.** It is `redis://[user:password@]host:port/<db>` or `rediss://...` (TLS).
  - The driver parses it with `net/url` first. An empty URL, one that does not parse, or a scheme other
    than `redis`/`rediss` is `ErrInvalidConfig` with no cause: `url.Parse`'s error quotes the whole URL,
    password included.
  - The URL is then handed to the client's parser; a failure there is `Invalid URL` with no cause.
- **`Open`'s failures.**
  - A nil logger panics, naming it.
  - A failed connection or `PING` is `ErrUnavailable` (`op=open`, `host`, the network error or `reply`),
    and the client is closed.
- **Logging.** One line, `kvstore.opened` (info), with `host` (the address `Open` dials, `:6379` added
  when the URL has no port) and `database`. Nothing is logged per
  call: the edge logs failures once (the guide).
- **The wire commands:**

  | Method | Command |
  |---|---|
  | `Get` | `GET` |
  | `Set` | `SET k v PX ms` |
  | `SetIfAbsent` | `SET k v PX ms NX` (OK or nil) |
  | `Increment` | the script above, through the client's script helper (`EVALSHA`, then `EVAL` on `NOSCRIPT`) |
  | `Delete` | `DEL` |

- **Classifying a failure.** Before sending, the driver checks the arguments, then whether it is
  closed, then the context. After a failure it tries these in order:
  1. the context ended, or the client reports that the call ran out of its context's time (its
     connection deadline can fire an instant before the context's own timer) → `ErrCanceled` or
     `ErrTimeout`, wrapping `context.Canceled` or `context.DeadlineExceeded`;
  2. the client is closed → `ErrClosed`;
  3. the server's reply is the `INCR` refusal → `ErrNotCounter` (substrings
     `value is not an integer` and `would overflow`);
  4. a reply in the unavailable list → `ErrUnavailable` with `reply` and no cause; a network or
     connection error (a client's socket timeout is one) → `ErrUnavailable`, the network error as the
     cause;
  5. any other server reply → `ErrCommand` with `reply`;
  6. anything else from the client (a reply it cannot parse, or of a type the command never gets) →
     `ErrUnavailable` with `op` only and no cause. Its text is the client's and is not known to be free of arguments.
- **Client settings.**
  - valkey-go and rueidis: `DisableCache: true`, auto-pipelining as it comes.
  - go-redis: its default pool.
  - No retries beyond what the client does by itself.
  - No timeouts in `Config`: contexts are the timeout, as in `database/postgres`.

## The benchmark and its decision rule (written before running)

**Where it lives.** `tests/bench/kvstore` is one module, with one package per candidate (`valkeygo`,
`rueidis`, `goredis`) on a shared `benchkit`, plus `memory` and `redis` for the package's own API. Each
candidate is its own test binary, so two clients never share a process. A single module keeps every
candidate's dependencies out of the driver's `go.sum`, and its `go.sum` holds all of them.

**Servers.** `REDIS_TEST_URL` and `VALKEY_TEST_URL`. A benchmark runs one sub-benchmark per server
(`/redis`, `/valkey`), and a sub-benchmark whose variable is unset skips.

**Workload.** Every candidate sends the same commands with a 64-byte value and a 60 s TTL:

| Benchmark | What it measures |
|---|---|
| `Get` | a hit on a seeded key |
| `Set` | `SET PX` |
| `SetIfAbsent` | `SET PX NX` on a fresh key each time |
| `Increment` | the script, on one key |
| `GetParallel`, `SetParallel`, `SetIfAbsentParallel`, `IncrementParallel` | the same under `b.RunParallel` at the default `GOMAXPROCS` |

That is 8 benchmarks × 2 servers = 16 scored medians. Each reports ns/op, B/op and allocs/op
(`-benchmem`, `-count 5`).

**Gates**, printed as `gate <candidate> <server> <name>: pass|FAIL <why>` and never failing the test.
A candidate that fails any gate cannot win:
- a GET miss reads as absent;
- an empty value reads as present and empty;
- a 256-byte value of every byte round-trips;
- the second `SET NX` is refused;
- the script returns 1, then 2, and `PTTL` is between 1 and 60000 ms;
- `EVALSHA` after `SCRIPT FLUSH` still works.

**The rule.**
1. A candidate's **score** in one run is the geometric mean of its 16 median ns/op.
2. In each run, every gate-passing candidate's **ratio** is its score ÷ the lowest score in that run.
3. Do three runs one after another, on an otherwise idle machine, each on a fresh pair of servers:
   `.superpowers/with-redis.sh bash -c 'cd tests/bench/kvstore && go test -run "^$" -bench . -benchmem -count 5 ./valkeygo ./rueidis ./goredis'`.
   A candidate's result is the median of its three ratios.
4. **The winner** is the lowest median ratio. Candidates within **1.10** of it are tied, as in the
   founder's `snowflake` rule.
5. **Ties** are broken, in order:
   1. by fewer modules that provide packages to a build. Count them in a scratch module whose one
      file imports only the candidate, with
      `go list -deps -f '{{with .Module}}{{.Path}}{{end}}' . | sort -u | grep -v '^x$' | wc -l` (the
      scratch module is named `x`). Test-only requirements do not count;
   2. by the lower geometric mean of median allocs/op;
   3. by API fit (no global logger; a script helper; an explicit nil reply);
   4. if valkey-go and rueidis are still tied, by Open item 1 (default valkey-go).

**Results.** Task 3 writes them, with the three runs' scores and the verdict, into a "Results" section
appended to this design. It also replaces each `<the winner>` in "Shared changes" with the module path.
The driver task reads that section.

**Keys.** Every gate and benchmark key starts with `<candidate>:<pid>:<nanos>:`. The three candidate
binaries run at the same time on the same servers, and must never touch each other's keys.

Docker here is a 2-CPU, 4 GiB VM behind macOS's network. Serial round trips may not separate the
clients, and the parallel benchmarks are where auto-pipelining shows. The verdict names the machine.

## Tests

- **`tests/units/kvstore`** (own module, `just check`):
  - the faults' numbers, kinds and messages;
  - `memory`'s exact expiry (`t+ttl-1ns` present, `t+ttl` gone, 1 ns rounded to 1 ms);
  - the sweep, through `Len`;
  - `kvstoretest.Clock`;
  - `kvstoretest.Run` on `memory`;
  - concurrency under `-race`;
  - `example_test.go` (`Example`: a rate limit, a marker, a revocation; deterministic output).
- **`tests/units/redis`** (own module, `just check`, no server):
  - `Open`'s refusals: an empty URL, one that does not parse, a `http://` scheme, an unreachable port
    (`127.0.0.1:1`);
  - the password is in neither `err.Error()` nor the fault's JSON log line;
  - a nil logger panics;
  - `Config`'s tags.
- **`tests/integration/redis`** (own module, `//go:build integration`, `-race -count=5`; Redis 8.12.0
  and Valkey 9.2.1):
  - `kvstoretest.Run` on each server;
  - and, per server:
    - a key written without a TTL by a raw client gets one from `Increment`;
    - a later `Increment` never extends the TTL;
    - `SCRIPT FLUSH`, then `Increment` works;
    - a list under the key gives `ErrCommand` with `reply=WRONGTYPE` and no key in the text;
    - an ACL user with a wrong password gives `ErrUnavailable` at `Open`, with the password nowhere;
    - a TCP proxy (standard library) that drops connections gives `ErrUnavailable` or `ErrTimeout`
      within the context's deadline, and the store works again once the proxy is back;
    - `kvstore.opened` carries `host` and `database` and no password;
  - `Example` (copied into the driver's `doc.go`).

  **Without a server it skips.** `TestMain` prints `skipped: needs REDIS_TEST_URL or VALKEY_TEST_URL`
  and exits 0 when both are unset. When only one is set, the other server's subtests skip. (Lead
  engineer's call: this branch cannot change `just integration`. The Shared change below adds the skip
  there too, and `just integration-redis` always sets both.)
- **Blind round** after the build, by the controller.

## Files

```text
kvstore/go.mod                 module go.g3deon.com/pkgs/kvstore; requires fault v0.1.0
kvstore/doc.go                 the package doc: the three uses, every rule, every fault code with kind, pairs, reasons; usage block
kvstore/store.go               Store, MaxKeyBytes, MaxValueBytes
kvstore/faults.go              the eight codes
kvstore/memory/doc.go          what memory is for, the clock, the sweep and Len, the codes it returns
kvstore/memory/memory.go       Store, New, WithClock, Close, Len, the methods
kvstore/kvstoretest/doc.go     how to run the suite on a store, the margins, the key prefix
kvstore/kvstoretest/clock.go   Clock
kvstore/kvstoretest/suite.go   Harness, Run
kvstore/redis/go.mod           module go.g3deon.com/pkgs/kvstore/redis; requires kvstore v0.0.0 (replace => ..), fault v0.1.0, the client
kvstore/redis/doc.go           servers tested, URL, script, classification, every code it returns; usage block
kvstore/redis/redis.go         Config, Open, Store, methods, Close
kvstore/redis/errors.go        classification
tests/units/kvstore/           own module: faults_test, memory_test, sweep_test, clock_test, conformance_test, example_test
tests/units/redis/             own module: open_test
tests/integration/redis/       own module, //go:build integration: main_test, conformance_test, driver_test, proxy_test, example_test
tests/bench/kvstore/           own module: benchkit/, valkeygo/, rueidis/, goredis/, memory/, redis/
```

## Shared changes

These go into `docs/superpowers/handoff/kvstore.md`, which supersedes this section where the two
differ (its README rows and `CLAUDE.md` text are the final ones). None of them is made on this branch.

**1. `docs/ERRORS.md`:** replace `### 910 kvstore` / `To be filled.` with:

```markdown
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
```

**2. `CLAUDE.md`:**
- Row 16 becomes: `| 16 | \`kvstore\` (+ \`redis\`) | Short-lived shared values: revocations, counters,
  markers; every value expires. Memory for tests, Redis or Valkey (one Lua script makes a counter's
  expiry atomic) | \`github.com/valkey-io/valkey-go\` (chosen by \`tests/bench/kvstore\`) |`.
- Add to "State": `\`kvstore\` (16, 2026-12-01; design in
  \`docs/superpowers/specs/2026-12-01-kvstore-design.md\`): five methods, every write with a TTL,
  faults of module \`910\`, \`memory\` and \`kvstoretest\` in the core module, the driver
  \`kvstore/redis\` on \`github.com/valkey-io/valkey-go\` tested against Redis 8.12 and Valkey 9.2. Not merged or tagged yet;
  \`kvstore/redis\` requires \`kvstore\` v0.0.0 with \`replace\` until \`kvstore/v0.1.0\` is tagged.`
- Add any founder rulings on "Open for the founder".

**3. `justfile`.**

In `integration`, change the comment to `# Run every integration module under tests/integration
(SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL; Redis/Valkey only with
REDIS_TEST_URL or VALKEY_TEST_URL).` and add this case after the `postgres` one:

```bash
            tests/integration/redis)
                if [ -z "${REDIS_TEST_URL:-}" ] && [ -z "${VALKEY_TEST_URL:-}" ]; then
                    echo "   skipped: needs Redis or Valkey (just integration-redis starts both)"
                    continue
                fi ;;
```

Add this recipe:

```just
# Run kvstore's driver tests against a throwaway Redis and a throwaway Valkey in Docker.
integration-redis redis="8.12.0-alpine" valkey="9.2.1-alpine":
    #!/usr/bin/env bash
    set -euo pipefail
    r="pkgs-redis-test-$$"
    v="pkgs-valkey-test-$$"
    trap 'docker rm -f "$r" "$v" >/dev/null 2>&1 || true' EXIT
    docker run -d --rm --name "$r" -p 127.0.0.1::6379 "redis:{{redis}}" >/dev/null
    docker run -d --rm --name "$v" -p 127.0.0.1::6379 "valkey/valkey:{{valkey}}" >/dev/null
    for _ in $(seq 1 60); do
        docker exec "$r" redis-cli ping >/dev/null 2>&1 && docker exec "$v" valkey-cli ping >/dev/null 2>&1 && break
        sleep 0.5
    done
    docker exec "$r" redis-cli ping >/dev/null
    docker exec "$v" valkey-cli ping >/dev/null
    export REDIS_TEST_URL="redis://127.0.0.1:$(docker port "$r" 6379/tcp | head -1 | sed 's/.*://')/0"
    export VALKEY_TEST_URL="redis://127.0.0.1:$(docker port "$v" 6379/tcp | head -1 | sed 's/.*://')/0"
    cd tests/integration/redis && go test -race -count=5 -tags integration ./...
```

`bench-readme` must start both servers when their variables are unset. `tools/benchtable` refuses a
package that printed no benchmark line (`ErrNoBenchmarks`; checked on 2026-12-01 with
`tests/bench/postgres` and no server). With both variables unset, `kvstore/valkeygo`, `rueidis`,
`goredis` and `redis` would print none.

In `bench-readme`, replace the block from `if [ -z "${POSTGRES_TEST_URL:-}" ]; then` through its
`fi`, and the later `table=$(mktemp)` / `[ -n "${name:-}" ] || trap ...` lines, with one trap for
every container:

```bash
    containers=""
    table=""
    trap '[ -z "$containers" ] || docker rm -f $containers >/dev/null 2>&1; [ -z "$table" ] || rm -f "$table"' EXIT
    if [ -z "${POSTGRES_TEST_URL:-}" ]; then
        # As integration-postgres: a throwaway server in Docker. Through Docker's network on macOS,
        # so PostgreSQL's times are not comparable with SQLite's and Turso's local files.
        name="pkgs-postgres-bench-$$"
        docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 postgres:18.7-alpine >/dev/null
        containers="$containers $name"
        for _ in $(seq 1 60); do
            docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
            sleep 1
        done
        docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
        port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
        export POSTGRES_TEST_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
    fi
    # kvstore's candidates and driver: a package whose servers are all missing prints no benchmark,
    # and benchtable refuses it.
    if [ -z "${REDIS_TEST_URL:-}" ]; then
        r="pkgs-redis-bench-$$"
        docker run -d --rm --name "$r" -p 127.0.0.1::6379 redis:8.12.0-alpine >/dev/null
        containers="$containers $r"
        for _ in $(seq 1 60); do docker exec "$r" redis-cli ping >/dev/null 2>&1 && break; sleep 0.5; done
        docker exec "$r" redis-cli ping >/dev/null
        export REDIS_TEST_URL="redis://127.0.0.1:$(docker port "$r" 6379/tcp | head -1 | sed 's/.*://')/0"
    fi
    if [ -z "${VALKEY_TEST_URL:-}" ]; then
        v="pkgs-valkey-bench-$$"
        docker run -d --rm --name "$v" -p 127.0.0.1::6379 valkey/valkey:9.2.1-alpine >/dev/null
        containers="$containers $v"
        for _ in $(seq 1 60); do docker exec "$v" valkey-cli ping >/dev/null 2>&1 && break; sleep 0.5; done
        docker exec "$v" valkey-cli ping >/dev/null
        export VALKEY_TEST_URL="redis://127.0.0.1:$(docker port "$v" 6379/tcp | head -1 | sed 's/.*://')/0"
    fi
```

…and before the `benchtable` call, `table=$(mktemp)` alone. The recipe's comment adds: "Redis and
Valkey likewise without REDIS_TEST_URL / VALKEY_TEST_URL." The container and trap block was
smoke-tested on its own in a throwaway justfile; the full `bench-readme` with the change has not run.

**4. `README.md`:** add a row to the packages table: `kvstore` — "Short-lived shared values that always
expire (revocations, rate-limit counters, idempotency markers), in memory or on Redis/Valkey". Then
`just bench-readme` and `just progress` are run on `main` after the merge, so `docs/bench/raw.txt`, the
README's tables and `docs/progress.svg` are redrawn there.

**5.** No change to `.github/`: CI runs `just check`, which vets the integration and bench modules and
runs the unit modules; no module here needs cgo.

## Calls made by the lead engineer

- Five methods. `Get` returns `(value, ok)`, never `NotFound`. There is no `Exists`: a revocation check
  is `Get`'s `ok`.
- The counter is a Lua script (`INCR`, then `PEXPIRE` if `PTTL` is -1), not `MULTI`. Probed on both servers.
- Every TTL is rounded up to 1 ms, and there is no maximum TTL (probed). Key and value limits (Open
  item 4).
- A client failure that is neither a server reply nor a network error is `ErrUnavailable` with no
  cause.
- Faults name `op` only, never the key (Open item 3). A server's error text is reduced to its first
  word (`reply`), never a cause.
- One `ErrUnavailable` covers a down server, a refused login and a server answering `OOM`/`LOADING`. A
  refused login at startup stops the program either way.
- `ErrClosed` is its own code (`FailedPrecondition`): a call after `Close` is a bug, not an outage.
- All codes are in the core module, as `database` holds its engines' codes.
- `memory` has no goroutine and sweeps on writes. `Len` is public so the bound can be tested.
- `kvstoretest` has a `Harness` with a `wait` function. That one hook lets the same suite run on a fake
  clock and on a server's real clock.
- The integration module skips without servers instead of failing as `postgres` does (the brief, and
  this branch cannot edit `just integration`).
- One bench module, `tests/bench/kvstore`, with one package per candidate, holding both the candidate
  comparison and the package's own API.
- `REDIS_URL` (not `KVSTORE_URL`): the name every Redis tool and host already uses.

## Left to the builder

File splits inside a package; the unexported helpers; the exact client calls of the winner (its script
helper, its nil check, its closed-client error); the TCP proxy's code; the benchmark's key naming and
seeding.

## Results

Run on 2026-12-01 by the Task 3 implementer, with the rule above applied as written.

**Machine.** Apple M5 (10 cores, 16 GiB), macOS 27.0.1, `go1.26.0 darwin/arm64`; Docker 27.5.1 in a 2-CPU, 3.9 GiB VM, with `redis:8.12.0-alpine` and `valkey/valkey:9.2.1-alpine` published on 127.0.0.1. Candidates: `github.com/valkey-io/valkey-go` v1.0.80, `github.com/redis/rueidis` v1.0.80, `github.com/redis/go-redis/v9` v9.24.1. Each run used a fresh pair of servers (`.superpowers/with-redis.sh`, as the rule says), `-count 5`; the raw output is in `.superpowers/kvstore/bench-run-{1,2,3}.txt` (240 benchmark lines each, ignored by git). `go test -bench` runs packages one after another, so the three candidates never ran at the same time.

**Load, honestly.** The machine was **not idle**: other sessions were running `go test` on it. Before each run no other `go test`/`go build` process was running (the controller asked for that check; I waited until it held), but the one-minute load average was 17.6 at the start of run 1, 11.9 at the start of run 2 and 10.5 at the start of run 3, and the end-of-run snapshots of every run show another test binary busy: `password.test` started at 12:23 (run 1) and 12:31 (run 2), `atta.test` at 12:42 (run 3, about 416% CPU). The packages run in the order valkeygo, rueidis, goredis (the `pkg:` lines of the raw files confirm it in all three runs), so that load fell on go-redis's segment each time, a bias against go-redis, not for it. Load was sampled only at the start and the end of each run, so run 2's slow rueidis (ratio 1.3161, against 1.0000 and 1.0859) is unexplained. The scores move by tens of percent between runs: rueidis is best in run 1, go-redis in run 2 and valkey-go in run 3.

**Gates.** All 36 lines (3 candidates × 2 servers × 6) print `pass`; no gate failed.

**Medians of run 1** (ns/op / B/op / allocs/op; each cell the median of 5). The load shows in the serial cells near 120 µs and above: valkey-go and rueidis are the same code, so a cell where one is twice the other (rueidis `Set/redis`) is noise, not the client. The packages ran in the same order in every run (valkeygo, rueidis, goredis); a rerun should rotate it. After the runs, a warm-up call was added before each timer starts, so go-redis's lazy dial no longer falls in the timed loop (under 1%, against go-redis):

| Benchmark | Server | valkey-go | rueidis | go-redis |
|---|---|---|---|---|
| Get | redis | 61933 / 248 / 1 | 64341 / 286 / 1 | 66382 / 364 / 9 |
| Get | valkey | 62626 / 206 / 1 | 72626 / 234 / 1 | 86181 / 364 / 9 |
| Set | redis | 66460 / 306 / 2 | 124851 / 492 / 3 | 127345 / 391 / 12 |
| Set | valkey | 61410 / 291 / 2 | 64990 / 302 / 2 | 127412 / 391 / 12 |
| SetIfAbsent | redis | 64042 / 357 / 4 | 64496 / 350 / 4 | 121284 / 463 / 14 |
| SetIfAbsent | valkey | 63287 / 346 / 4 | 64407 / 352 / 4 | 93132 / 460 / 14 |
| Increment | redis | 64098 / 231 / 1 | 64442 / 233 / 1 | 122385 / 423 / 14 |
| Increment | valkey | 108455 / 382 / 2 | 64170 / 232 / 1 | 214989 / 423 / 13 |
| GetParallel | redis | 15605 / 104 / 1 | 14432 / 114 / 1 | 40356 / 380 / 9 |
| GetParallel | valkey | 19386 / 112 / 1 | 14403 / 98 / 1 | 44570 / 382 / 9 |
| SetParallel | redis | 15344 / 120 / 2 | 14763 / 121 / 2 | 48044 / 410 / 12 |
| SetParallel | valkey | 15943 / 121 / 2 | 15016 / 122 / 2 | 48447 / 402 / 12 |
| SetIfAbsentParallel | redis | 16446 / 177 / 4 | 18897 / 180 / 4 | 25032 / 473 / 14 |
| SetIfAbsentParallel | valkey | 18113 / 184 / 4 | 15580 / 177 / 4 | 24491 / 470 / 14 |
| IncrementParallel | redis | 21377 / 79 / 1 | 15991 / 60 / 1 | 23557 / 430 / 14 |
| IncrementParallel | valkey | 22279 / 80 / 1 | 16589 / 61 / 1 | 23561 / 430 / 14 |

**Scores** (geometric mean of the 16 median ns/op, in ns) and **ratios** (score ÷ the run's lowest score):

| Run | valkey-go | rueidis | go-redis |
|---|---|---|---|
| 1 | 34826 (1.0442) | 33352 (1.0000) | 61256 (1.8367) |
| 2 | 39253 (1.0489) | 49252 (1.3161) | 37423 (1.0000) |
| 3 | 33457 (1.0000) | 36331 (1.0859) | 48315 (1.4441) |
| **Median ratio** | **1.0442** | **1.0859** | **1.4441** |

**Applying the rule.**
1. The lowest median ratio is valkey-go's, 1.0442. Within 1.10 of it: rueidis (1.0859), so **valkey-go and rueidis are tied**. go-redis is out because its median ratio, 1.4441, is beyond 1.10. Apart from the rule: it sends 9 to 14 allocations per call where the other two send 1 to 4, and even in run 2, its best, it led valkey-go by only 1.049 (39253 / 37423), so no tie that included go-redis could have survived tie-break 1 (4 modules against 2).
2. Tie-break 1, modules that provide packages to a build (`go list -deps -f '{{with .Module}}{{.Path}}{{end}}' . | sort -u | grep -v '^x$' | wc -l`, in a scratch module `x` whose `main.go` imports only the candidate and makes a client): valkey-go **2** (itself and `golang.org/x/sys`), rueidis **2** (itself and `golang.org/x/sys`); for the record go-redis 4. **Still tied.**
3. Tie-break 2, geometric mean of the median allocs/op. The rule does not say how to combine three runs, so both readings are given: per run valkey-go 1.7563, 1.8059, 1.6818 and rueidis 1.7250, 1.9530, 1.7563. On the geometric mean over all 48 medians, valkey-go is lower (**1.7472** against **1.8087**), and **valkey-go wins here**. On the median of the three per-run figures, the two are equal (**1.7563** each), and the tie goes on to steps 3 and 4, which both end at valkey-go. The winner is the same either way.
4. Tie-break 3, API fit: the two clients are the same code at v1.0.80 (Open item 1), and both adapters are line for line the same; the script helper, the explicit nil reply (`IsValkeyNil`/`IsRedisNil`) and the absence of a global logger hold for both. **Still tied.**
5. Tie-break 4, Open item 1: **valkey-go**, the client of the Valkey project. It also has the lowest median ratio and, on the pooled figure, the fewest allocations, so every step that separates the two points the same way.

**Notes for the driver.**
- go-redis's `Set` and `SetNX` send `EX` for a whole-second TTL, so the go-redis adapter sent `SET ... PX` through `Do` to match the design's commands. This does not affect the verdict (go-redis was out on allocations and ratio) but a go-redis driver would have needed the same.
- The serial benchmarks are dominated by one network round trip through Docker (about 60 µs); only the parallel ones show the clients' own cost, where valkey-go and rueidis auto-pipeline.

**Winner: github.com/valkey-io/valkey-go v1.0.80**
