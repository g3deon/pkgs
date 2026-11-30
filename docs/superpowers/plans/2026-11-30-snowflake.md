# snowflake Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `go.g3deon.com/pkgs/snowflake`: a concurrent Snowflake generator whose `Next() int64` is the domain's `IDGenerator` port, and an `ID` type that is decimal text and a JSON string, parsed strictly with faults of module `905`; then benchmark it against `github.com/bwmarrin/snowflake` and record the choice.

**Architecture:** One Go module at `snowflake/` (standard library and `fault`). `id.go` holds the layout constants and the `ID` type; `generator.go` holds `Config`, `Generator`, `New`, `Next` (a mutex, a monotonic anchor taken in `New`, sleep on sequence exhaustion). Unit tests in `tests/units/snowflake/` use `testing/synctest` for every clock-dependent exact assertion and the real clock for concurrency. `tests/bench/snowflake/` imports the core itself as the standard-library candidate.

**Tech Stack:** Go 1.26 standard library (`sync`, `time`, `strconv`, `encoding/json`, `database/sql`, `testing/synctest`), `go.g3deon.com/pkgs/fault`; bench candidate `github.com/bwmarrin/snowflake` v0.3.0.

**Spec:** `docs/superpowers/specs/2026-11-30-snowflake-design.md` (and `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md`, `docs/superpowers/specs/2026-11-29-fault-design.md`).

## Global Constraints

- Prerequisite: the design's "Shared changes" (the `905` table in `docs/ERRORS.md`) are on `main`. Do not edit `docs/ERRORS.md`, `fault/`, the `justfile` or any other module.
- Task order: 1 → 2 → 3. Task 3 may change only `snowflake/generator.go` (and the test named in its Step 6) if bwmarrin wins.
- `snowflake/go.mod`: `module go.g3deon.com/pkgs/snowflake`, `go 1.26.0`, no `toolchain` line, `require go.g3deon.com/pkgs/fault v0.0.0`, `replace go.g3deon.com/pkgs/fault => ../fault`.
- `tests/units/snowflake/go.mod`: `module go.g3deon.com/pkgs/tests/units/snowflake`, `go 1.26.0`, no `toolchain`; requires `go.g3deon.com/pkgs/snowflake v0.0.0` and `go.g3deon.com/pkgs/fault v0.0.0`, `replace` each to `../../../snowflake` and `../../../fault`. No `go.work`.
- `tests/bench/snowflake/go.mod`: `module go.g3deon.com/pkgs/tests/bench/snowflake`, same rules, plus `require github.com/bwmarrin/snowflake v0.3.0`.
- The design's values, verbatim: epoch Unix ms `1288834974657` (`2010-11-04T01:42:54.657Z`); range end `2080-07-10T17:30:30.208Z`; layout 41 bits ms / 10 bits node / 12 bits sequence; node `0`–`1023`; `Config.Node` tag `env:"SNOWFLAKE_NODE" yaml:"node" required:"true"`.
- Faults exactly as the design's table: `90501 ErrInvalidID InvalidArgument "Invalid ID"`, `90502 ErrInvalidNode InvalidArgument "Invalid Snowflake node"`, `90503 ErrClock Internal "The clock is outside the ID range"`. No pair ever holds the text given to `Parse`/`UnmarshalText`. Never `fmt.Errorf` or `errors.New` for an error that leaves a function.
- Tests: only in `tests/`, `package snowflake_test`, public API only. Standard `testing` (no testify, no mocks). Tables `tests`/`tt`/`give*`/`want*`, each case in `t.Run`. Faults checked with `fault.Is`. Test files declare `const epochMillis = 1288834974657` and `const exampleID snowflake.ID = 2127372066616274945` (2026-11-30T12:00:00Z, node 7, sequence 1) once, in `id_test.go`; every other value derives from them.
- `testing/synctest` bubbles hold one goroutine only (a mutex wait is not durably blocking) and are the only place a test asserts an exact time. Tests that start goroutines use the real clock.
- Apply the Go skills in `.claude/skills/` (`golang-code-style`, `golang-error-handling`, `golang-testing`, `golang-concurrency`, `golang-design-patterns`), implementers and reviewers alike; where they conflict with `g3deon-architecture` or this repository (faults, tests under `tests/`, no testify, no `fmt.Errorf` wrapping), G3deon's rules win.
- Files `snake_case.go`; comments say why; English; no README outside the root and `docs/`.
- Every test run uses `-race`. `just check` from the repository root passes at the end of every task.

### Pre-flight rulings (2026-11-30)

The controller's conflict scan; the spec and its "Founder decisions" bind where the plan differs. Each ruling adds to the text it names; nothing above is removed.

- **P1, Task 3's scope.** "Task 3 may change only `snowflake/generator.go` (and the test named in its Step 6)" is narrower than Task 3's own Files list and Step 6. Task 3's Files list governs: always the bench module and the design's "Results" section; only if bwmarrin wins, also `snowflake/generator.go`, `snowflake/go.mod`, `snowflake/doc.go`, `tests/units/snowflake/generator_test.go` and the design's Intent, "Generation" and "Calls made by the lead engineer".
- **P2, bwmarrin's version.** v0.3.0 is pinned (spec, Global Constraints). If `go list -m -versions` shows a newer one, record it in "Results" and report it to the controller; do not adopt it (Task 3 Step 1's "and use it" is overruled).
- **P3, exact times.** "synctest bubbles ... are the only place a test asserts an exact time" covers times read from the clock. Decoding a fixed ID (`TestID_TimeAndNode`, `ExampleParse`) asserts its exact time outside a bubble, as specified.
- **P4, literal expectations.** "every other value derives from them" means no second declaration of the epoch or the example ID. The literal dates and error texts Tasks 1 and 2 give (`2010-11-04T01:42:54.657Z`, `2080-07-10T17:30:30.208Z`, `"90503 ... now=2000-01-01T00:00:00Z ..."`) stay literal: they are the spec's values (checked by the controller), and recomputing them with the code's own arithmetic would prove nothing.
- **P5, table names.** Every table has a `name string` first field passed to `t.Run`, as `tests/units/*` do (`golang-testing` rule 1), e.g. `"empty"`, `"full-width digit"`, `"one MiB of digits"`; the give text is never the subtest name (it may be empty or 1 MiB).
- **P6, `t.Parallel`.** Top-level tests and table subtests that share no state call `t.Parallel()`, as `tests/units/*` do. Never call it on the `t` a `synctest.Test` bubble passes (unsupported there); the outer test may.
- **P7, discarded errors.** `gen, _ :=` and `next, _ =` in the sketches are shorthand: tests check the error (`t.Fatal`), benchmarks too (`b.Fatal`); gates print `FAIL <why>` instead of failing.
- **P8, `errors.As` or `errors.AsType`.** Either is accepted for `*json.UnmarshalTypeError` (the repository uses `errors.As`; Go 1.26 has `AsType`).
- **P9, mandated shapes reviewers do not flag.** `TestGates` never fails (spec: gates report, `just bench` reads them); `NextContended` is a `b.N` loop (the plan's stated exception to `b.Loop`); `doc.go`'s usage block repeats `Example` (spec: "copied from Example").
- **P10, Go skills the spec overrides.** `New(cfg Config)` with no functional options; `Next` sleeps while holding the mutex (spec: the mutex is held for the whole call); `Next` panics past 2080 (spec: the port has no error); fault messages are capitalized (`fault`'s convention); no `goleak` (the package starts no goroutine and the tests add no dependency); faults, never `fmt.Errorf`.
- **P11** (one `ErrClock` helper for `New` and `Next`) is written in Task 2 Step 4; **P12** (bwmarrin's range check) in Task 3 Step 6.

## Review Focus

- A browser sending `{"id": 2127372066616274945}` (a number it may already have rounded): refused as a type error, never accepted (Task 1 `TestID_UnmarshalJSON_Refusals`).
- Client text `"01"`, `"+1"`, `" 1"`, `"１"` (full-width digit) and a 1 MiB string: refused quickly, and the given text appears in neither `err.Error()` nor its JSON `slog` line (Task 1 `TestParse_Invalid`, `TestParse_TextNeverInError`).
- 4097 IDs in one millisecond: the 4097th is the next millisecond at sequence 0, never a repeat (Task 2 `TestNext_SequenceExhausted_NextMillisecond`).
- Many goroutines sharing one generator: unique, each goroutine's IDs increasing, `-race` clean (Task 2 `TestNext_Concurrent_UniqueAndIncreasing`).
- A wall clock stepped back while running: `Next` must not see it. No test can step the clock; the reviewer checks by inspection that every millisecond `Next` puts in an ID comes from `time.Since(g.epoch)` (the exhaustion sleep's `time.Until` only decides how long to wait) and that `g.epoch` comes from `start.Add(...)` of a `time.Now()` taken in `New` (so it keeps the monotonic reading).

---

### Task 1: Module, faults and the ID type

**Files:**
- Create: `snowflake/go.mod`, `snowflake/doc.go` (package doc; the usage block is added in Task 2), `snowflake/faults.go`, `snowflake/id.go`
- Create: `tests/units/snowflake/go.mod`, `tests/units/snowflake/id_test.go`

**Interfaces:**
- Consumes: `fault.Define`, `fault.New`, `fault.InvalidArgument`, `fault.Internal`.
- Produces: `type ID int64`; `func Parse(s string) (ID, error)`; `func (id ID) String() string`; `func (id ID) MarshalText() ([]byte, error)`; `func (id *ID) UnmarshalText(b []byte) error`; `func (id ID) Time() time.Time`; `func (id ID) Node() int`; vars `ErrInvalidID`, `ErrInvalidNode`, `ErrClock`; unexported constants in `id.go`: `epochMillis int64 = 1288834974657`, `nodeBits = 10`, `sequenceBits = 12`, `timeShift = 22`, `maxNode = 1023`, `maxSequence = 4095`, `maxMillis int64 = 1<<41 - 1`.

- [ ] **Step 1: Create both `go.mod` files and `snowflake/doc.go`** as in Global Constraints (doc: what an ID is, the layout, that JSON is a string, that failures are faults of module 905).

- [ ] **Step 2: Write the failing tests in `id_test.go`**

```go
const epochMillis = 1288834974657
const exampleID snowflake.ID = 2127372066616274945 // 2026-11-30T12:00:00Z, node 7, sequence 1

func TestParse_Valid(t *testing.T)
// table giveText / wantID:
//   "1" → 1;  "2127372066616274945" → exampleID;  "9223372036854775807" → 9223372036854775807

func TestParse_Invalid(t *testing.T)
// table giveText / wantText (err.Error()); each also fault.Is(err, snowflake.ErrInvalidID) and the returned ID == 0:
//   ""                     → "90501 Invalid ID reason=Empty"
//   "abc", "+1", "-1", "01", " 1", "1 ", "1.0", "0x1f", "１" (U+FF11), "1_000"
//                          → "90501 Invalid ID reason=Not a decimal number"
//   "0", "9223372036854775808", "99999999999999999999"
//                          → "90501 Invalid ID reason=Out of range"
//   "1" followed by strings.Repeat("0", 1<<20)
//                          → "90501 Invalid ID reason=Out of range"

func TestParse_TextNeverInError(t *testing.T)
// give := "s3cr3t-token"; _, err := snowflake.Parse(give)
// strings.Contains(err.Error(), give) == false; and the line written by
// slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err) does not contain give

func TestID_String(t *testing.T)
// exampleID.String() == "2127372066616274945"; fmt.Sprint(exampleID) == "2127372066616274945"

func TestID_TimeAndNode(t *testing.T)
// exampleID.Time().Equal(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)); exampleID.Time().Location() == time.UTC;
// exampleID.Node() == 7;
// snowflake.ID(0).Time().Equal(time.UnixMilli(epochMillis)); snowflake.ID(1023 << 12).Node() == 1023

func TestID_JSON_RoundTrip(t *testing.T)
// type payload struct { ID snowflake.ID `json:"id"`; IDs []snowflake.ID `json:"ids"`; Counts map[snowflake.ID]int `json:"counts"` }
// json.Marshal(payload{ID: exampleID, IDs: []snowflake.ID{1, 2}, Counts: map[snowflake.ID]int{7: 1}}) ==
//   `{"id":"2127372066616274945","ids":["1","2"],"counts":{"7":1}}`
// and json.Unmarshal of that text gives back an equal payload (reflect.DeepEqual)

func TestID_UnmarshalJSON_Refusals(t *testing.T)
// into struct{ ID snowflake.ID `json:"id"` }:
//   `{"id":2127372066616274945}` → errors.As(err, new(*json.UnmarshalTypeError)) == true
//   `{"id":"01"}`, `{"id":"abc"}`, `{"id":""}` → fault.Is(err, snowflake.ErrInvalidID)
//   `{"id":null}` → err == nil and ID == 0 (the caller refuses zero)

func TestID_Database(t *testing.T)
// v, err := driver.DefaultParameterConverter.ConvertValue(exampleID) → err nil, v == int64(2127372066616274945) (type int64)
// var n sql.Null[snowflake.ID]
// n.Scan(int64(5)) → nil, n.V == 5, n.Valid; n.Scan([]byte("6")) → nil, n.V == 6
```

Pre-flight rulings P3, P4, P5, P6 and P8 apply to these tests (Global Constraints).

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/snowflake && go test -race ./...`
Expected: FAIL (undefined `snowflake.Parse`, ...).

- [ ] **Step 4: Implement `faults.go` and `id.go`**

`Parse` checks in order: empty → `Empty`; any byte outside `'0'`–`'9'`, or a leading `'0'` with length > 1 → `Not a decimal number`; length > 19, `"0"`, or `strconv.ParseInt` failing → `Out of range`. The byte scan runs before the length check so a long string with a letter says `Not a decimal number`; a long all-digit string fails on length without being converted. Each refusal is `fault.New(ErrInvalidID, "reason", <reason>)`. `UnmarshalText` is `Parse(string(b))` and leaves `*id` unchanged on failure. `MarshalText` uses `strconv.AppendInt`. `Time` is `time.UnixMilli(int64(id)>>timeShift + epochMillis).UTC()`; `Node` is `int(int64(id) >> sequenceBits & maxNode)`.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/snowflake && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 6: `just check` passes; commit**

```bash
git add snowflake tests/units/snowflake
git commit -m "feat(snowflake): the ID type, its text and module 905"
```

---

### Task 2: The generator

**Files:**
- Create: `snowflake/generator.go`
- Modify: `snowflake/doc.go` (usage block copied from `Example`, naming `tests/units/snowflake/example_test.go`)
- Create: `tests/units/snowflake/generator_test.go`, `tests/units/snowflake/example_test.go`

**Interfaces:**
- Consumes: `ID`, the constants, `ErrInvalidNode`, `ErrClock` (Task 1).
- Produces: ``type Config struct{ Node int `env:"SNOWFLAKE_NODE" yaml:"node" required:"true"` }``; `type Generator struct` (unexported `mu sync.Mutex`, `node int64`, `epoch time.Time`, `last int64` starting at `-1`, `sequence int64`); `func New(cfg Config) (*Generator, error)`; `func (g *Generator) Next() int64`.

- [ ] **Step 1: Write the failing tests in `generator_test.go`**

```go
// at is a helper used inside a synctest bubble: time.Sleep(time.Until(t)); the bubble's clock starts at
// 2000-01-01T00:00:00Z, so it only moves forward.
func at(t time.Time)

func TestGenerator_IsTheDomainPort(t *testing.T)
// var _ interface{ Next() int64 } = (*snowflake.Generator)(nil)  (compiles); and New(snowflake.Config{}) → nil error

func TestNew_InvalidNode(t *testing.T)
// table giveNode / wantText, each fault.Is(err, snowflake.ErrInvalidNode) and gen == nil:
//   -1   → "90502 Invalid Snowflake node node=-1 max=1023"
//   1024 → "90502 Invalid Snowflake node node=1024 max=1023"
// and nodes 0 and 1023 → nil error

func TestNew_ClockOutsideRange(t *testing.T)
// two subtests, each in synctest.Test:
//   at nothing (bubble start) → err.Error() == "90503 The clock is outside the ID range now=2000-01-01T00:00:00Z from=2010-11-04T01:42:54.657Z until=2080-07-10T17:30:30.208Z"
//   at(2080-07-10T17:30:30.209Z) → fault.Is(err, snowflake.ErrClock), err.Error() contains "now=2080-07-10T17:30:30.209Z"

func TestNext_ExactIDs(t *testing.T)
// synctest.Test: at(2026-11-30T12:00:00.000Z); gen, _ := New(Config{Node: 7})
// first := gen.Next() → first == int64(exampleID) - 1 (sequence 0)
// gen.Next() == int64(exampleID) (same millisecond, sequence 1)
// time.Sleep(time.Millisecond); third := gen.Next() →
//   snowflake.ID(third).Time().Equal(2026-11-30T12:00:00.001Z), third & 4095 == 0, Node() == 7

func TestNext_TimeIsTruncatedToMillisecond(t *testing.T)
// synctest.Test: at(2026-11-30T12:00:00.000999Z); New(Config{}); ID(Next()).Time().Equal(2026-11-30T12:00:00.000Z)

func TestNext_SequenceExhausted_NextMillisecond(t *testing.T)
// synctest.Test: at(2026-11-30T12:00:00Z); gen, _ := New(Config{Node: 1})
// ids := 4097 calls of gen.Next()
// ids[4095] & 4095 == 4095 and its Time() == 12:00:00.000Z;
// ids[4096] & 4095 == 0 and its Time() == 12:00:00.001Z; ids strictly increasing;
// time.Now() is not before 12:00:00.001Z (Next waited in its own sleep)

func TestNext_PastRange_Panics(t *testing.T)
// synctest.Test: at(2080-07-10T17:30:30.207Z); gen, err := New(Config{}) → nil
// time.Sleep(time.Millisecond); gen.Next() does not panic (17:30:30.208Z, the last millisecond)
// time.Sleep(time.Millisecond); calling gen.Next() panics; recover() value is an error with
// fault.Is(v.(error), snowflake.ErrClock)

func TestNext_Concurrent_UniqueAndIncreasing(t *testing.T)
// real clock, -race: gen, _ := New(Config{Node: 3}); 8 goroutines (sync.WaitGroup.Go) × 20 000 Next each,
// each into its own slice; then: each slice strictly increasing; all 160 000 distinct (a map);
// every ID's Node() == 3; per millisecond (id >> 22) at most 4096 IDs;
// every ID's Time() within [before.Truncate(ms) - 1ms, after + 1ms], before/after read around the run
```

Pre-flight rulings P4, P5, P6 and P7 apply to these tests (Global Constraints).

- [ ] **Step 2: Write `example_test.go`**

```go
func Example()
// gen, err := snowflake.New(snowflake.Config{Node: 7}); if err != nil { fmt.Println(err); return }
// id := snowflake.ID(gen.Next())
// fmt.Println(id > 0, id.Node())
// Output: true 7

func ExampleParse()
// id, err := snowflake.Parse("2127372066616274945"); if err != nil { ... }
// fmt.Println(id.Time(), id.Node())
// b, _ := json.Marshal(struct{ ID snowflake.ID `json:"id"` }{id}); fmt.Println(string(b))
// _, err = snowflake.Parse("01"); fmt.Println(err)
// Output:
// 2026-11-30 12:00:00 +0000 UTC 7
// {"id":"2127372066616274945"}
// 90501 Invalid ID reason=Not a decimal number
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/snowflake && go test -race ./...`
Expected: FAIL (undefined `snowflake.New`, ...).

- [ ] **Step 4: Implement `generator.go` and the `doc.go` block**

`New`: refuse the node (`fault.New(ErrInvalidNode, "node", cfg.Node, "max", maxNode)`); `start := time.Now()`; `epoch := start.Add(time.UnixMilli(epochMillis).Sub(start))`; `now := time.Since(epoch).Milliseconds()`; if `now < 0 || now > maxMillis`, return `fault.New(ErrClock, "now", <start in UTC>, "from", <epoch>, "until", <end>)`, each `UTC().Format(time.RFC3339Nano)`. `Next`, under the mutex for the whole call:

```go
now := time.Since(g.epoch).Milliseconds()
if now < g.last { // a monotonic clock never goes back; kept so a bug never reuses a pair
	now = g.last
}
if now == g.last {
	g.sequence = (g.sequence + 1) & maxSequence
	if g.sequence == 0 {
		for now <= g.last { // sleep, never spin: the bubble's clock and the CPU both need it
			time.Sleep(time.Until(g.epoch.Add(time.Duration(g.last+1) * time.Millisecond)))
			now = time.Since(g.epoch).Milliseconds()
		}
	}
} else {
	g.sequence = 0
}
if now > maxMillis {
	panic(fault.New(ErrClock, ...)) // same three pairs as New
}
g.last = now
return now<<timeShift | g.node<<sequenceBits | g.sequence
```

(This body and the Step 1 bubble tests were run in a probe on 2026-11-30: all pass under `-race`.) `doc.go` gets the `Example` body as its usage block.

Pre-flight ruling P11 (2026-11-30): "same three pairs as New" is not written twice. One unexported helper in `generator.go` takes the time to report as `now` and returns the `ErrClock` fault with `now`, `from` and `until`, each `UTC().Format(time.RFC3339Nano)`. `New` passes `start`; `Next`'s panic passes `g.epoch.Add(time.Duration(now) * time.Millisecond)`, the anchor's time, never a fresh `time.Now()` (the wall clock is not read again after `New`). The body above is otherwise kept as written.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/snowflake && go test -race -count=1 ./...`
Expected: PASS (and `go test -race -count=20 -run TestNext_Concurrent ./...` passes too).

- [ ] **Step 6: `just check` passes; commit**

```bash
git add snowflake tests/units/snowflake
git commit -m "feat(snowflake): the generator"
```

---

### Task 3: The benchmark and the choice

**Files:**
- Create: `tests/bench/snowflake/go.mod`, `go.sum`, `benchkit/benchkit.go`, `pkgs/pkgs_test.go`, `bwmarrin/bwmarrin_test.go`
- Modify: `docs/superpowers/specs/2026-11-30-snowflake-design.md` (a "Results" section under "Library: the benchmark")
- Modify, only if bwmarrin wins: `snowflake/generator.go`, `snowflake/go.mod`, `snowflake/doc.go`, `tests/units/snowflake/generator_test.go`

**Interfaces:**
- Consumes: `snowflake.New`, `Next`, `Parse`, `ID.String` (Tasks 1–2).
- Produces: the winner and its version, recorded in the design.

`benchkit.Candidate` is `struct{ Name string; New func(node int) (next func() int64, err error); Parse func(string) (int64, error); Format func(int64) string }`, with `const EpochMillis = 1288834974657`. The `pkgs` candidate wraps `snowflake.New(snowflake.Config{Node: node})`, `snowflake.Parse`, `snowflake.ID(v).String()`. The `bwmarrin` candidate wraps `bw.NewNode(int64(node))` and `int64(n.Generate())`, `bw.ParseString`, `bw.ID(v).String()`; it never assigns `bw.Epoch`, `bw.NodeBits` or `bw.StepBits`.

- [ ] **Step 1: Create the module.** `go get github.com/bwmarrin/snowflake@v0.3.0`, the two `replace` lines, `go mod tidy`; confirm `go list -m -versions github.com/bwmarrin/snowflake` still ends at `v0.3.0` (record a newer one if it appeared, and use it).

Pre-flight ruling P2 (2026-11-30): stay on v0.3.0; a newer version is recorded in "Results" and reported to the controller, not used. P7 and P9 apply to this module.

- [ ] **Step 2: Write `RunGates(t *testing.T, c Candidate)`**, called by each package's `TestGates`, printing `gate <candidate> <name>: pass` or `gate <candidate> <name>: FAIL <why>` with `fmt.Fprintf(t.Output(), ...)`, never failing the test:

```go
// gate unique_increasing: node 1; 8 goroutines × 50 000 IDs; all 400 000 distinct; each goroutine's strictly increasing
// gate rate_and_time: one goroutine, 100 000 IDs; at most 4096 per (id >> 22); for each ID,
//   (id >> 22) + EpochMillis within [wall ms before the call − 1, wall ms after the call + 1]
// gate layout: nodes 0 and 1023 → (id >> 12) & 1023 equals the node; nodes −1 and 1024 → New returns an error
// gate epoch_local: pkgs passes; bwmarrin passes when EpochMillis == 1288834974657 (its default, read
//   from bw.Epoch without writing it), else FAIL "needs a package-level epoch"
// finding exhaustion_cpu: syscall.Getrusage(RUSAGE_SELF) user+system time over 200 ms of a tight Next loop
//   on one goroutine, divided by the wall time; printed as a ratio with two decimals
```

- [ ] **Step 3: Write the benchmarks in `benchkit`**, run by each package as `BenchmarkNext(b) { benchkit.Next(b, candidate) }` and so on:

```go
// Below the cap without sleeping: a fresh generator (c.New(1), untimed) never waits for its first 4096 IDs,
// so each batch of at most 4000 IDs gets its own.
// Next (scored): i := 0; for b.Loop() { if i%4000 == 0 { b.StopTimer(); next, _ = c.New(1); b.StartTimer() }; sink = next(); i++ }
// NextContended (scored): b.N counts IDs, so it is a b.N loop of rounds (the one exception to b.Loop):
//   for made := 0; made < b.N; { n := min(4000, b.N-made); untimed fresh generator; 8 goroutines
//   (sync.WaitGroup.Go), goroutine w makes n/8 IDs plus one when w < n%8; wg.Wait(); made += n }
// NextSaturated (finding): b.Loop() { next() }
// NextParallelSaturated (finding): b.RunParallel(func(pb) { for pb.Next() { next() } })
// Parse (finding): c.Parse("2127372066616274945"); Format (finding): c.Format(2127372066616274945)
// every benchmark calls b.ReportAllocs() and sinks its result into a package-level variable
```

- [ ] **Step 4: Run.** `just check` (vets the bench module), then `just bench snowflake`. Expected: about 2 minutes on an Apple M5 (a probe of these shapes took 6 s per candidate per count, plus the gates); run it in the background if your command limit is shorter.

- [ ] **Step 5: Pick the winner by the design's rule** (every gate passed; lowest geometric mean of median `ns/op` of `Next` and `NextContended`; within 10% `pkgs` wins). Record under "Results": date, machine, Go version, bwmarrin's version, every gate and finding line per candidate, a table of median `ns/op` · `B/op` · `allocs/op` per benchmark and candidate, the two scores, and the winner.

- [ ] **Step 6: Only if bwmarrin wins:** `generator.go` keeps `New`'s node and clock checks, then holds a `*bw.Node` from `bw.NewNode(int64(cfg.Node))` and `Next` returns `int64(n.Generate())`, after checking the millisecond against `maxMillis` as before; `snowflake/go.mod` requires `github.com/bwmarrin/snowflake v0.3.0`; `doc.go` names it. bwmarrin spins at exhaustion, which never returns inside a synctest bubble, so `TestNext_SequenceExhausted_NextMillisecond` is replaced by `TestNext_SequenceExhausted_RealClock` (real clock: 50 000 IDs on one goroutine, strictly increasing, at most 4096 per millisecond). Every other test stays unchanged and passes. In the design, "Generation" and "Calls made by the lead engineer" say the generator spins on exhaustion (bwmarrin's), not sleeps, and the Intent names bwmarrin as the library under the generator.

Pre-flight ruling P12 (2026-11-30): "checking the millisecond against `maxMillis` as before" means checking the ID bwmarrin returned, under no lock of ours: bwmarrin shifts a millisecond past 2^41 − 1 into bit 63, so a negative ID is past the range and `Next` panics with the P11 helper's `ErrClock` fault, its `now` from `New`'s own anchor (`g.epoch`, still kept). P1 lists the files this step may change.

- [ ] **Step 7: `just check` passes; commit**

```bash
git add tests/bench/snowflake docs/superpowers/specs/2026-11-30-snowflake-design.md
git commit -m "bench(snowflake): the generator against bwmarrin, and the choice"
```

(Add `snowflake` and `tests/units/snowflake` to the commit if Step 6 ran.)
