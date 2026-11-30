# snowflake: design

Status: approved by the founder, 2026-11-30, with the lead engineer's pick on every question (below).

## Intent

G3deon's guide fixes how entities are identified (`g3deon-architecture`, `references/backend.md` and
`persistence.md`): a Snowflake `int64` from an `IDGenerator` port (`Next() int64`), newest-first lists
ordered by `id`, strings on the wire, every process writing the database on its own node, and
production refusing an unset node. `snowflake` gives that generator, and the `ID` type that carries an
ID across the edges (JSON, URL parameters, settings) as decimal text. Written from scratch on the
standard library, unless the benchmark below picks `github.com/bwmarrin/snowflake` for the generator.

**Goals:** `snowflake.New(cfg.Snowflake)` returns a generator that satisfies the domain's
`IDGenerator` as it is; IDs unique across up to 1024 processes and increasing within each; an ID in
JSON is a string, so JavaScript never rounds it; text from a client is parsed strictly, with a fault.
**Non-goals:** lists and caps of IDs that arrive as text (row 14, `ids`); choosing nodes for replicas
(the platform's job, below); IDs that hide their creation time or count (use a random token there).
**Anti-goals:** `Next` returning an error (the port has none); a global generator; an ID that loses
precision in a browser; a node derived from a hostname or address (a collision would repeat IDs
silently); a dependency in the core besides the one the benchmark picks.

## Approaches

The candidates differ little in their API; what decides correctness is how the generator reads the
clock, so the approaches are the clock strategies.

| Approach | Failure mode | Outcome |
|---|---|---|
| **Monotonic anchor**: read the wall clock once in `New`, then count milliseconds with Go's monotonic clock (`time.Since` of a `time.Time` that carries a monotonic reading) | A wall clock that was wrong at start stays wrong (by the same offset) for the process's life; after a suspend or a VM freeze the monotonic clock may lag the wall clock, so IDs carry an older time. Neither breaks uniqueness or order inside the process | **Recommended** (bwmarrin does the same) |
| Wall clock each call, clamped to the last millisecond used | An NTP step back of an hour makes the generator keep the last millisecond and run ahead of the clock (borrowing sequence space) until the clock catches up; IDs' times are wrong in that window | Rejected: a step is common (NTP at boot), and its effect is harder to reason about |
| Wall clock each call, waiting when it goes back | A step back of an hour stalls every `Next` for an hour | Rejected |

**Limitation of all three:** none sees a step back across a restart. A process restarted on the same
node after its wall clock moved back by more than its downtime can issue an ID it issued before. The
table's primary key refuses the second insert (`90402`, record already exists), so it fails loudly
instead of corrupting; the program needs no code for it.

## The API

Module `go.g3deon.com/pkgs/snowflake`; standard library and `go.g3deon.com/pkgs/fault` (and
`github.com/bwmarrin/snowflake` only if it wins the benchmark).

```go
// ID is a Snowflake ID. Its text is decimal; in JSON it is a string, because JavaScript numbers
// lose precision above 2^53. database/sql stores it as an int64 with no Scanner or Valuer.
type ID int64

// Parse reads the canonical decimal text of a positive ID: ASCII digits only, no sign, no
// leading zero, no spaces, at most 9223372036854775807. Anything else is ErrInvalidID.
func Parse(s string) (ID, error)

func (id ID) String() string                  // decimal
func (id ID) MarshalText() ([]byte, error)    // decimal; JSON writes it as a string (also as a map key)
func (id *ID) UnmarshalText(b []byte) error   // Parse; JSON reads only a string
func (id ID) Time() time.Time                 // the millisecond it was made, in UTC
func (id ID) Node() int                       // the node that made it

// Config is the generator's section of a program's configuration; config fills it.
type Config struct {
	Node int `env:"SNOWFLAKE_NODE" yaml:"node" required:"true"`
}

// Generator makes IDs for one node. Safe for concurrent use.
type Generator struct{ /* unexported: mutex, node, anchor, last millisecond, sequence */ }

// New refuses a node outside 0..1023 (ErrInvalidNode) and a clock outside the IDs' range
// (ErrClock).
func New(cfg Config) (*Generator, error)

// Next returns the next ID, greater than every ID this generator returned before.
func (g *Generator) Next() int64
```

A program wires it once: `gen, err := snowflake.New(cfg.Snowflake)` in `cmd/<program>`, and passes
`gen` where a domain `IDGenerator` is asked for. Infrastructure converts: a JSON payload field is
`snowflake.ID` (`ID: snowflake.ID(order.ID)`), a URL parameter is `snowflake.Parse(c.Param("id"))`.
The domain keeps `int64` (the guide).

### Layout and epoch

Bit 63 is always 0 (the ID is positive as an `int64`); then 41 bits of milliseconds since the epoch,
10 bits of node (0–1023), 12 bits of sequence (4096 IDs per millisecond per node). This is the
layout Twitter published and bwmarrin's default.

The epoch is `2010-11-04T01:42:54.657Z` (Unix milliseconds `1288834974657`, Twitter's and bwmarrin's
default), pending question 1; the 41 bits run out at `2080-07-10T17:30:30.208Z` (computed: epoch +
2^41 − 1 ms). The epoch and the bit widths are unexported constants: one epoch for all of G3deon, so
IDs from two projects compare by time.

### Generation

- `New` anchors the clock: `start := time.Now()`, and the generator keeps
  `epoch := start.Add(time.UnixMilli(epochMillis).Sub(start))`, a `time.Time` at the epoch that still
  carries `start`'s monotonic reading. Every millisecond `Next` puts in an ID is
  `time.Since(epoch).Milliseconds()`, which subtracts monotonic readings: the wall clock is never read
  again.
- `New` returns `ErrClock` when the anchored millisecond is below 0 or above 2^41 − 1.
- `Next` holds a mutex for the whole call. If the millisecond is the last one used, the sequence
  increases; when it would pass 4095, `Next` **sleeps** until the next millisecond (it does not spin
  a CPU) and starts that millisecond at sequence 0. A new millisecond starts at sequence 0. A
  millisecond below the last one (impossible on a monotonic clock, kept so a bug never reuses a pair)
  is treated as the last one.
- When the millisecond passes 2^41 − 1 (a process still running in July 2080), `Next` panics with an
  `ErrClock` fault: the port cannot return an error, and a wrapped ID would collide.

### Text, JSON and parsing

- **Decimal text**, the same digits the database, the logs and an SQL console show. Base32/58/62 are
  shorter but would give every ID two spellings across tools.
- **JSON is a string**, through `MarshalText` (so `[]ID` and `map[ID]T` keys work too). A JSON number
  is refused: `encoding/json` reports `*json.UnmarshalTypeError` (verified), which `httpserver`
  answers as `400 90102` with `Fields{"<field>": "Wrong type"}`. Accepting numbers would accept IDs a
  browser already rounded.
- **A malformed string** (`"abc"`, `"01"`) makes `UnmarshalText` return `ErrInvalidID`;
  `encoding/json` returns it unwrapped (verified), and `httpserver`'s decoder passes a fault through
  as it is (`httpserver/decode.go`), so the answer is `400 {"code":90501,"message":"Invalid ID"}`
  without the field's name.
- **JSON `null`** does not call `UnmarshalText` (verified): the field stays `0`. An ID `0` is never
  generated and `Parse` refuses it, so the use case or domain that requires an ID refuses `0` (it
  already must, for a missing field).
- **Canonical only:** a sign, a leading zero, a space or a non-ASCII digit is refused, so one ID has
  one text (cache keys, comparisons in logs).
- `autoenv` reads an `ID` setting through `UnmarshalText`, so a setting can be an `ID` too.

### Database

`ID` is a named `int64`. `database/sql`'s default converter passes it as `int64`, and scanning into
`*ID` works by its kind: verified with `mattn/go-sqlite3` v1.14.53 (insert with `ID` as argument, scan
into `*ID`), and with `sql.Null[ID].Scan` from `int64` and from `[]byte("8")`. No `Scanner` or
`Valuer` is needed; repositories store `int64` anyway (the guide).

### Nodes

- Node `0` is valid, so an unset node cannot be told from `0` by value. `required:"true"` makes
  `config` refuse startup when no layer gives `SNOWFLAKE_NODE` (empty is unset), in every stage.
- `dev.yml` and `test.yml` say `snowflake: {node: 0}`; `prod.yml` leaves the key out, and each
  process gets its own `SNOWFLAKE_NODE` from the platform (a replica's ordinal, a task index). A
  `prod.yml` that names a node gives every replica the same one: not enforced (question 2). The rule
  belongs in `g3deon-architecture`'s `references/infrastructure.md` (next to "every process writing
  the database has its own Snowflake node"); that skill lives in G3deon's tools repository, so the
  founder or the controller adds it there, not this package's plan.
- `New` refuses `-1` and `1024` with `ErrInvalidNode`; the zero `Config` (node 0) works, so tests need
  no setting.

### Concurrency

One `*Generator` is shared by every goroutine of the process; a `sync.Mutex` guards the last
millisecond and the sequence (the critical section is a clock read and a few integer operations). An
atomic compare-and-swap version is not written: nothing in a G3deon service makes 4 million IDs a
second, and the benchmark compares the mutex against bwmarrin's mutex. No goroutine is started; no
logger is needed (nothing is logged), so none is injected.

## Library: the benchmark

Candidates (versions checked 2026-11-30):

- **The standard library**: this package's own generator, as Task 2 writes it. The benchmark imports
  the core module itself, so the recorded result describes what ships.
- **`github.com/bwmarrin/snowflake` v0.3.0** (`go list -m -versions`: v0.0.0–v0.3.0; v0.3.0 dated
  2019-04-12, the latest; no `go.mod`; imports only the standard library; builds with
  `CGO_ENABLED=0`). Read from its source: `Epoch`, `NodeBits` and `StepBits` are package variables,
  and `NewNode` writes package-level masks; `ID.Time()` reads those globals; `Generate` busy-spins
  when the sequence is exhausted; `ParseString` is `strconv.ParseInt` (accepts `+1`, `-1`, `01`) and
  returns plain errors; JSON is a string.

**If bwmarrin wins,** the core wraps only its `Node.Generate` behind `New`/`Next` (node and clock
checks stay ours, before `NewNode`). `ID`, `Parse` and the text forms stay this package's own code in
both cases: wrapping bwmarrin's parser would still need the canonical check and the fault, so its
parse and format speeds are recorded but not scored.

**Gates** (a candidate must pass all; each is printed `gate <candidate> <name>: pass|FAIL <why>` by
`TestGates`, never failing the run):

1. `unique_increasing`: 8 goroutines × 50 000 IDs on node 1: all 400 000 distinct; each goroutine's
   IDs strictly increasing.
2. `rate_and_time`: 100 000 IDs on one goroutine: at most 4096 per millisecond (`id >> 22`), and
   each ID's time (`id >> 22` + epoch) within 1 ms of the wall-clock bracket around its call.
3. `layout`: nodes 0 and 1023 decode from bits 12–21; nodes −1 and 1024 are refused.
4. `epoch_local`: the candidate makes IDs on the design's epoch without writing a package variable
   another importer shares. bwmarrin passes only while the epoch is its default `1288834974657`; if
   the founder picks another epoch (question 1), it fails and the standard library wins outright.

**Benchmarks.** A tight `Next` loop is capped at 4096 IDs per millisecond (a floor of about 244 ns per
ID), so it would measure the wait at exhaustion, not the generator. Scored, below the cap:

- `Next`: one goroutine; every 4000 IDs the timer stops and a fresh generator is made (a new
  generator never waits for its first 4096 IDs, so no sleep is needed).
- `NextContended`: rounds of 8 goroutines sharing one fresh generator, 4000 IDs per round (timed);
  `ns/op` is per ID.

A probe of these shapes on an Apple M5 (2026-11-30, the standard-library generator): `Next` 21 ns,
`NextContended` 99 ns, both saturated ones 245–247 ns (the cap); about 6 s per candidate per count.

Findings (recorded, not scored): `NextSaturated` (tight loop: IDs per second at the cap) and
`NextParallelSaturated` (`b.RunParallel`), `Parse` and `Format` of `"2127372066616274945"`, and
`exhaustion_cpu` (process CPU time ÷ wall time over 200 ms of saturated generation on one
goroutine: a spinning wait reads near 1, a sleeping one well below).

**The winner** is the gate-passing candidate with the lowest geometric mean of median `ns/op` of
`Next` and `NextContended` (`just bench snowflake`, `-count 5`). Within 10% the standard library wins
(no module in a consumer's `go.sum`, no package globals). The library chosen can be replaced later
only by a benchmark that shows the gain, and the API does not change.

### Results

Measured 2026-11-30 on an Apple M5 (darwin/arm64, 10 cores), Go 1.26.0, `bwmarrin/snowflake` v0.3.0
(still the latest: `go list -m -versions` ends at v0.3.0). The module is `tests/bench/snowflake`; it
imports the core module itself.

**Gates and findings** (`TestGates`, the same lines in all three runs unless noted):

```
gate pkgs unique_increasing: pass          gate bwmarrin unique_increasing: pass
gate pkgs rate_and_time: pass              gate bwmarrin rate_and_time: pass
gate pkgs layout: pass                     gate bwmarrin layout: pass
gate pkgs epoch_local: pass                gate bwmarrin epoch_local: pass
finding pkgs exhaustion_cpu: 0.14, 0.18, 0.14      finding bwmarrin exhaustion_cpu: 1.00, 0.84, 1.00
```

Every gate passed for both candidates (bwmarrin's `epoch_local` passes only because the design's epoch
is its default). `exhaustion_cpu` confirms the reading of the source: bwmarrin spins at exhaustion, this
generator sleeps.

**Medians** of `just bench snowflake` (`-count 5`), run 1; the scored benchmarks of runs 2 and 3 follow
the table. `B/op` and `allocs/op` are 0 for every `Next` benchmark.

| Benchmark | pkgs ns/op | bwmarrin ns/op | B/op · allocs/op (both) |
|---|---|---|---|
| `Next` (scored) | 20.70 | 17.33 | 0 · 0 |
| `NextContended` (scored) | 82.36 | 79.70 | 0 · 0 |
| `NextSaturated` (finding) | 247.5 | 244.0 | 0 · 0 |
| `NextParallelSaturated` (finding) | 244.4 | 244.0 | 0 · 0 |
| `Parse` (finding) | 24.71 | 18.64 | 0 · 0 |
| `Format` (finding) | 17.11 | 17.14 | 24 · 1 |

Both saturated ones sit at the cap of 4096 IDs per millisecond (about 244 ns an ID), so neither
generator is slower where it matters when IDs are demanded faster than the format allows.

Scored medians of the three clean runs, ns/op (Next, NextContended):

| Run | pkgs Next | pkgs NextContended | bwmarrin Next | bwmarrin NextContended |
|---|---|---|---|---|
| 1 | 20.70 | 82.36 | 17.33 | 79.70 |
| 2 | 20.63 | 81.27 | 18.02 | 80.26 |
| 3 | 20.65 | 81.21 | 18.64 | 79.53 |

**Scores** (geometric mean of the medians of `Next` and `NextContended`), three runs one after another
(load average 1.5 to 3.6):

| Run | pkgs | bwmarrin | pkgs ÷ bwmarrin | bwmarrin ÷ pkgs |
|---|---|---|---|---|
| 1 | 41.29 | 37.16 | 1.111 | 0.900 |
| 2 | 40.95 | 38.03 | 1.077 | 0.929 |
| 3 | 40.95 | 38.50 | 1.064 | 0.940 |

Three earlier runs, while the disk was almost full and another Go process ran, gave 1.118, 1.25 and
1.09; they were set aside after their results were seen, so they are recorded here and decide nothing.
(The one of them kept in full, 41.82 against 37.40, has pkgs `NextContended` samples of 81 to 88 ns;
in the three clean runs they all fall between 78 and 83 ns.)

**Verdict: pending the founder's ruling.** The rule above does not say how many runs decide, and does
not say whether "within 10%" is measured against pkgs' score (pkgs ÷ bwmarrin at most 1.10) or
against bwmarrin's (bwmarrin ÷ pkgs at least 0.90). The same data reads three ways:

- One run (the rule as written): run 1 decides. pkgs ÷ bwmarrin is 1.111, over 1.10, so bwmarrin wins;
  bwmarrin ÷ pkgs is 0.900, on the line to within rounding.
- The median of three runs: the median ratio is 1.077, within 10%, so the standard library wins.
- Two of three runs: runs 2 and 3 are within 10%, so the standard library wins.

bwmarrin is faster in `Next` by about 10 to 16% and in `NextContended` by about 1 to 3%. Every gate
passes for both candidates in every run. Nothing is wrapped until the ruling: `snowflake/` stays as
Task 2 wrote it. The ruling is written here as the protocol, then the verdict follows from it; if
bwmarrin wins, Task 3 Step 6 follows (wrapping bwmarrin, the range check P12,
`TestNext_SequenceExhausted_RealClock`, and the Intent, Generation and Calls sections).

## Fault codes

Module `905`. Pairs never hold the text a client sent.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90501` | `ErrInvalidID` | `InvalidArgument` | Invalid ID | `reason`: `Empty`, `Not a decimal number` (sign, space, leading zero, any byte but `0`–`9`), `Out of range` (`0`, or above 9223372036854775807) |
| `90502` | `ErrInvalidNode` | `InvalidArgument` | Invalid Snowflake node | `node` (the number given), `max` (`1023`) |
| `90503` | `ErrClock` | `Internal` | The clock is outside the ID range | `now`, `from`, `until`: RFC 3339 UTC with milliseconds (`time.RFC3339Nano` of the UTC time) |

`90501` reaches clients as it is (an expected kind; `reason` is a context pair, so only code and
message leave). `90502` stops startup. `90503` stops startup from `New`, and is the panic value of
`Next` past the range.

## Files

```text
snowflake/go.mod            module go.g3deon.com/pkgs/snowflake, go 1.26.0; requires fault v0.0.0, replace ../fault
snowflake/doc.go            the package doc, with the usage block copied from Example
snowflake/faults.go         the three codes
snowflake/id.go             ID, Parse, text, Time, Node; the epoch and bit-width constants
snowflake/generator.go      Config, Generator, New, Next
tests/units/snowflake/      go.mod, id_test.go, generator_test.go, example_test.go
tests/bench/snowflake/      go.mod, go.sum, benchkit/benchkit.go, pkgs/pkgs_test.go, bwmarrin/bwmarrin_test.go
```

No integration module: nothing here talks to a server. No fx or OpenTelemetry module: nothing to
wire beyond `New`, nothing to trace. `just check` vets the bench module and runs the unit module; no
cgo anywhere; `just bench snowflake` works with the existing recipe.

## Shared changes

For the controller to land on `main` before the branch is cut.

1. `docs/ERRORS.md`: replace the `### 905 snowflake` section's body, `To be filled.`, with:

```markdown
| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90501` | `ErrInvalidID` | `InvalidArgument` | Invalid ID | `reason`: `Empty`, `Not a decimal number`, `Out of range`; never the text given |
| `90502` | `ErrInvalidNode` | `InvalidArgument` | Invalid Snowflake node | `node`, `max` |
| `90503` | `ErrClock` | `Internal` | The clock is outside the ID range | `now`, `from`, `until` (RFC 3339, UTC) |

`90501` reaches clients as it is; `90502` and `90503` stop startup (`90503` is also `Next`'s panic
value past July 2080).
```

No `justfile`, `CLAUDE.md` or other module changes.

## Calls made by the lead engineer

- Layout 41/10/12 and positive `int64` (the guide: never `uint64`).
- The monotonic anchor, the clamp, sleeping (not spinning) on exhaustion, and a panic past 2080.
- `Next() int64` exactly as the guide's port; no `NextID() ID`, no error from `Next`.
- `ID` as a named `int64` with text methods; no `Scanner`/`Valuer` (verified unneeded).
- Decimal text, JSON string only (numbers refused), canonical parsing, `0` refused by `Parse`.
- No `Sequence()`, no `FromTime` (lowest ID at a time, for time-range queries), no base32/58: add
  them when a service needs them.
- The benchmark imports the core as the standard-library candidate; scored only on generation below
  the cap; within 10% the standard library wins.
- Fault kinds: `ErrClock` is `Internal` (the system's clock, not the caller's mistake).

## Questions for the founder

1. **The epoch.** It is fixed forever once IDs are stored. A project that moves to `pkgs` with IDs
   already stored under another epoch gets new IDs that sort *before* its old ones (newest-first lists
   by `id` break at once) and, years later, new IDs that can equal old ones (when the new time part
   reaches the old IDs' age).
   - (a) Twitter's `2010-11-04T01:42:54.657Z`, bwmarrin's default; runs to 2080-07-10. Keeps order
     with any IDs a bwmarrin-default copy already stored; bwmarrin stays eligible.
   - (b) G3deon's own `2026-01-01T00:00:00Z`; runs to 2095-09-07. Safe only if no G3deon database
     holds Snowflake IDs yet.
   - (c) Whatever IDs G3deon already stores use, if neither: `prima-integrations` and `agrotrack`
     (I may not read their code), or `go.g3deon.com/pkg/uid`, the guide's "canon variant" (its path
     answers 404 today, so I could not read it). Atta, `tools`, `godeye`, `host` and `com` hold no
     Snowflake code (searched).
   **Pick: (a)**, unless (c) names another epoch. It changes one constant in `id.go`, the test
   constant `epochMillis`, the example ID's digits and the "until" dates.
2. **Where the node comes from.**
   - (a) `required:"true"` with `env` and `yaml` tags: dev and test files say `node: 0`, production
     sets `SNOWFLAKE_NODE` per process; unset stops startup in every stage (checked in `autoenv`: a
     document `node: 0` is the text `"0"`, which satisfies `required`). It departs from the guide's
     rule that a setting with both tags has its key in all three stage files: `prod.yml` must leave
     this one out, an exception the guide would name.
   - (b) `env` only: development needs `SNOWFLAKE_NODE` in `.env`, which the guide keeps for
     `APP_ENV` and secrets.
   - (c) A default of `0` and a production check in each program (the package does not know stages).
   **Pick: (a).**

## Founder decisions (2026-11-30)

1. Epoch (a), Twitter's `2010-11-04T01:42:54.657Z`. Checked by the lead engineer: `prima-integrations`
   and `agrotrack` use `bwmarrin/snowflake` v0.3.0 without changing its epoch or bit counts, so their
   stored IDs already use this epoch and the 41/10/12 layout.
2. Node (a): `required:"true"` with `env` and `yaml` tags; `node: 0` in dev and test, `SNOWFLAKE_NODE`
   per process in production. The exception to the three-stage-files rule is to be written in the
   `tools` repository's guide (`infrastructure.md`), outside this repository.
