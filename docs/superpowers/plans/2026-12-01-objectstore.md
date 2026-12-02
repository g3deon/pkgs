# objectstore Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `go.g3deon.com/pkgs/objectstore` (+ `objectstore/local`, `objectstore/s3`): bytes under a key in memory, in a directory or in any S3-compatible store, behind one `Store` interface, streaming both ways, with faults of module 914 and one conformance suite every driver passes.

**Architecture:** The core module holds `Store`, `Info`, `PutOptions`, the key and content-type rules, the faults, `objectstore/memory` and `objectstore/objectstoretest`. `local` is its own module on `os.Root`; `s3` is its own module on the library a benchmark picks (AWS SDK v2 + `transfermanager`, or `minio-go`). Unit tests are one module, `tests/units/objectstore`, with packages `.`, `local/` and `s3/`; integration against MinIO in `tests/integration/s3`; the benchmark in `tests/bench/objectstore`.

**Tech Stack:** Go 1.26 standard library (`os.Root`, `iter`, `mime`, `net/http/httptest`), `go.g3deon.com/pkgs/fault` v0.1.0; candidates `github.com/aws/aws-sdk-go-v2/service/s3` v1.117.1 + `github.com/aws/aws-sdk-go-v2` v1.49.0 + `github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager` v0.6.0, and `github.com/minio/minio-go/v7` v7.4.1; MinIO `cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4`.

**Spec:** `docs/superpowers/specs/2026-12-01-objectstore-design.md`. Read it first, with `CLAUDE.md`, `docs/CONVENTIONS.md`, `docs/ERRORS.md`, `fault/doc.go` and, for style, `password/` and `tests/units/password/`.

## Global Constraints

- **Paths.** Work only in `/Users/eliasrosario/.t3/worktrees/pkgs/feat-objectstore-6f67b53a3ac94e35` (called `$W` below). Never touch `/Users/eliasrosario/Dev/g3deon/pkgs`. Do not push, tag or open PRs.
- **Shared files are never edited:** `README.md`, `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`, `justfile`, `CLAUDE.md`, and every module outside `objectstore/`, `tests/units/objectstore/`, `tests/integration/s3/`, `tests/bench/objectstore/`. Never run `just progress` or `just bench-readme` (they write shared files). `just check` from `$W` is allowed and must pass at the end of every task.
- **go.mod rules.** Every `go.mod` says `go 1.26.0`, no `toolchain` line. `objectstore/go.mod`: `module go.g3deon.com/pkgs/objectstore`, `require go.g3deon.com/pkgs/fault v0.1.0`, no `replace`. `objectstore/local/go.mod` and `objectstore/s3/go.mod`: require `go.g3deon.com/pkgs/objectstore v0.0.0` and `go.g3deon.com/pkgs/fault v0.1.0` (and `local` also `golang.org/x/sys v0.50.0`, for `unix.Unlinkat`/`Openat`; the test module then lists it as indirect), one line `replace go.g3deon.com/pkgs/objectstore => ..`, nothing else replaced. Test and bench modules require each sibling at the version above (`v0.0.0` for untagged `objectstore*`, `v0.1.0` for tagged ones) and `replace` every sibling to its folder (`../../../objectstore`, `../../../objectstore/local`, `../../../objectstore/s3`, `../../../fault`, and for the s3 tests `../../../config`, `../../../autoenv`, `../../../encryption`). Never `go.work`.
- **Faults, verbatim** (`objectstore/faults.go`, one `var (...)` block, comment "Module 914" and which reach clients):

| Code | Var | Kind | Message |
|---|---|---|---|
| 91401 | `ErrInvalidKey` | `fault.InvalidArgument` | `Invalid object key` |
| 91402 | `ErrInvalidContentType` | `fault.InvalidArgument` | `Invalid content type` |
| 91403 | `ErrNotFound` | `fault.NotFound` | `Object not found` |
| 91404 | `ErrKeyConflict` | `fault.FailedPrecondition` | `The key is a parent or a child of another key` |
| 91405 | `ErrBodyRead` | `fault.InvalidArgument` | `Cannot read the content to store` |
| 91406 | `ErrCanceled` | `fault.Canceled` | `The object store call was canceled` |
| 91407 | `ErrTimeout` | `fault.DeadlineExceeded` | `The object store call timed out` |
| 91408 | `ErrUnavailable` | `fault.Unavailable` | `The object store is unavailable` |
| 91409 | `ErrAccessDenied` | `fault.Internal` | `The object store refused access` |
| 91410 | `ErrStorage` | `fault.Internal` | `Object store failure` |
| 91411 | `ErrInvalidConfig` | `fault.InvalidArgument` | `Invalid object store setting` |
| 91412 | `ErrOpen` | `fault.Internal` | `Cannot open the object store` |

- **Pairs.** `ErrInvalidKey`: `argument` (`key` | `prefix`), `reason` from exactly: `Empty`, `Too long`, `Invalid UTF-8`, `Control character`, `Backslash`, `Leading slash`, `Trailing slash`, `Empty segment`, `Dot segment`, `Segment too long`, `Segment too long for a directory` (local only), `Refused by the store` (s3 only). `ErrInvalidContentType`: `reason` from `Too long`, `Not printable ASCII`, `Not a media type`. `ErrNotFound`, `ErrKeyConflict`, `ErrBodyRead`: `key`. Call faults: `op` from `Put`, `Get`, `Stat`, `Delete`, `List`, `Read` (and `Open`, for the faults inside `ErrOpen`), then `key` or `prefix`. `ErrInvalidConfig`: `setting` (Go field name), `reason` (local: `Root` `Empty`; s3: the design's validation table). `ErrStorage` from `local`: `reason` from `Not an object file`, `Corrupt object file`, `Closed`, or none (an `os` error wrapped as it is); from `s3`: `errorCode` (`fault` reserves `code`; absent when the answer had none or was not an S3 error document, whose body is never quoted), `status`. `ErrOpen`: local `root`, `reason` (`Not a directory`, `Does not exist`, `Not writable`, `Temporary directory is not a directory`); s3 `bucket`, `host`. **Never** in a pair, an error text or a log: a refused key, a refused content type, a setting's value, the secret, the access key ID, object bytes.
- **Rules.** Keys: the design's "Key rules" table, checked in that order, first failure reported; `MaxKeyBytes = 1024`, `MaxSegmentBytes = 255`. Content types: `""` → `DefaultContentType` (`application/octet-stream`); else ≤ `MaxContentTypeBytes` (255), bytes 0x20–0x7E, no space as first or last byte (`Not a media type`), `mime.ParseMediaType` ok and media type `type/subtype`; stored verbatim. Info fields per call: the design's table (`Put` has zero `Modified`; `List` has empty `ContentType` and `ETag`). `Delete` of a missing key is nil. `Get`'s `ErrNotFound` comes from `Get`, never from `Read`; a second `Close` of a `Get` reader is nil in every driver (`Basic/CloseTwice`). A driver's `List` skips objects whose keys its rules refuse.
- **G3deon style.** Errors are faults (`fault.New`/`fault.Wrap`), never `fmt.Errorf`/`errors.New` for an error that leaves a function; `io.EOF` from a reader is returned unchanged. Comments say why; files `snake_case.go`; English; no README. Tests only under `tests/`, `package <name>_test`, public API only, standard `testing`, fakes not mocks, tables `tests`/`tt` with a `name` field first, `give*`/`want*`, `t.Parallel()` where nothing is shared (never on the suite's top-level call), faults checked with `fault.Is`/`fault.CodeOf`. Test-defined fault codes use module `314` (the repository's `3xx` for a `9xx` package's tests) as package variables; `399` is reserved for the blind round's `blind_test.go` in the same packages, and `fault.Define` panics on a repeated number. `objectstoretest` ships to consumers, so its own failing reader returns a plain unexported `errors.New` value (never a fault code). Every run uses `-race`.
- **Go skills** (`.superpowers/objectstore/skills/`): `golang-code-style`, `golang-error-handling`, `golang-testing`, `golang-concurrency`, `golang-design-patterns`, `g3deon-architecture`. Where they conflict with this repository (faults, tests under `tests/`, no testify), the repository wins.
- **TDD.** Each task writes its tests first and sees them fail for the right reason, then implements.
- **Per task, before commit:** `cd $W/tests/units/objectstore && go test -race -count=1 ./...`; `gofmt -l` on the changed modules prints nothing; `go vet ./...` in each changed module; `cd $W && just check` exits 0. Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

Named tests for the risky behaviours; a reviewer checks each exists and asserts what it says.

- **Every refused key form** → `ErrInvalidKey` with its exact `reason`, the key's text absent from `err.Error()` and from its slog JSON line, through `ValidateKey` and through every `Store` method of every driver: `TestValidateKey_Refused` (Task 1), suite `Keys/Refused` (Task 3).
- **Path traversal and symlink escape in `local`**, including a link planted after `Open`: `TestLocal_SymlinkPlantedAfterOpen_NothingOutsideTouched`, `TestLocal_SymlinkLastComponent`, `TestLocal_RootIsSymlink`, `TestLocal_DotDotNeverReachesDisk` (Task 6).
- **Case and normalization on APFS:** suite `Keys/CaseAndNormalizationAreDistinct` (`A`/`a`, NFC/NFD `é`) passes on the founder's Mac against `local` (Task 3 + 6).
- **No whole object in memory:** suite `Streaming/Put` and `Streaming/Get` with the live-heap technique (Task 4), against `local` (Task 6), both S3 candidates' `streams` gate (Task 8) and the s3 driver on MinIO (Task 12).
- **Atomic replacement:** suite `Stress/ReadersSeeWholeVersions` and `Stress/FailedPutKeepsOldObject` (Task 4).
- **The S3 secret never leaks:** `TestSecret_NeverPrints` (every fmt verb, `json.Marshal`, slog JSON/text, on the value, on an enclosing struct and on one that keeps the `Config` in an unexported field), `TestConfig_SealedSecretLoads` (Task 10), `TestErrors_NeverHoldTheSecret` and `TestFakeS3_SecretNeverSent` (Task 11), `TestIntegration_WrongSecret_NotInError` (Task 12).
- **Content-type validation:** `TestValidateContentType` (Task 1), suite `Basic/InvalidContentType` (Task 3).
- **`Get` reports a missing object itself:** suite `Basic/GetMissing` (with minio-go: `minio.Core.GetObject`, one GET).
- **Context:** suite `Stress/Context*` (Task 4): canceled before, during a `Put`, during a `Read`.

---

### Task 1: The core module: types, key and content-type rules, faults

**Files:**
- Create: `objectstore/go.mod`, `objectstore/doc.go` (package comment; usage block in Task 2), `objectstore/store.go`, `objectstore/key.go`, `objectstore/content_type.go`, `objectstore/faults.go`
- Create: `tests/units/objectstore/go.mod` (`module go.g3deon.com/pkgs/tests/units/objectstore`; requires `objectstore v0.0.0`, `fault v0.1.0`; replaces both), `tests/units/objectstore/key_test.go`, `content_type_test.go`, `faults_test.go`

**Interfaces (produced):**
```go
const DefaultContentType = "application/octet-stream"
const (MaxKeyBytes = 1024; MaxSegmentBytes = 255; MaxContentTypeBytes = 255)
type Store interface {
	Put(ctx context.Context, key string, body io.Reader, opts PutOptions) (Info, error)
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)
	Stat(ctx context.Context, key string) (Info, error)
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) iter.Seq2[Info, error]
}
type PutOptions struct{ ContentType string }
type Info struct{ Key string; Size int64; ContentType string; ETag string; Modified time.Time }
func ValidateKey(key string) error
func ValidatePrefix(prefix string) error
func ValidateContentType(contentType string) error
// the twelve fault vars of Global Constraints
```
`Store`'s and each method's doc comments carry the design's rules verbatim in substance (Info fields per call, atomic replace, `Get`'s `ErrNotFound`, `Delete` idempotent, `List` order and iteration rules, context faults, `ErrBodyRead`): blind testers read only `go doc`.

- [ ] **Step 1: Write the failing tests.**
  - `TestCodes` (table): each var's `Number()`, `Kind()` and `Message()` exactly as Global Constraints.
  - `TestValidateKey_Accepted` (table): `a`, `A`, `a/b/c`, `é`, `é`, `.hidden`, `x/.y`, `a b`, `%41`, `q?#~`, `trail.`, 255-byte segment `strings.Repeat("k",255)`, 1024-byte key `strings.Repeat("abc/",255)+"abcd"`.
  - `TestValidateKey_Refused` (table, each with `wantReason`): `""` Empty; 1025 bytes Too long; `"\xff"` Invalid UTF-8; `"a\x00b"`, `"a\nb"`, `"a\x7f"`, `"a\u0085"` Control character; `"a\\b"` Backslash; `"/a"` Leading slash; `"a/"` Trailing slash; `"a//b"` Empty segment; `"."`, `".."`, `"a/./b"`, `"a/../b"`, `"../a"` Dot segment; `strings.Repeat("k",256)` and `"d/"+strings.Repeat("k",256)` Segment too long. Assert `fault.Is(err, objectstore.ErrInvalidKey)`, `fault.Is(err, fault.InvalidArgument)`, pair `argument=key` and `reason=<want>` in `err.Error()`, and for keys holding the marker `SECRETMARK` (add `"SECRETMARK\x00"`, `"/SECRETMARK"`, `"SECRETMARK//x"`) neither `err.Error()` nor its `slog.NewJSONHandler` line contains it. Order check: `"/a\\b"` is Backslash (backslash is checked before leading slash); `"/"` is Leading slash.
  - `TestValidateKey_NoAllocations`: `testing.AllocsPerRun` is 0 for a typical key and for the 256-segment key (not parallel).
  - `TestValidatePrefix` (table): accepted `""`, `"a/"`, `"a"`, `"a/b"`, `"a/."`, `"a/.."` (last segment partial), `"a/b/"`; refused `"/a"` Leading slash, `"a//"` Empty segment, `"./a"` and `"a/../"` Dot segment, `"\xff"` Invalid UTF-8, `"a\\"` Backslash, 1025 bytes Too long; refusals carry `argument=prefix`.
  - `TestValidateContentType` (table): accepted `""`, `text/plain`, `text/plain; charset=utf-8`, `text/plain; charset="utf-8"`, `application/vnd.api+json`, 255 bytes; refused 256 bytes Too long, `"text/plain\n"`, `"téxt/plain"` Not printable ASCII, `" text/plain"` and `"text/plain "` Not a media type (HTTP trims header ends, so a driver could not return them), `"text"`, `"text/"`, `"/plain"`, `"text/plain/x"`, `"text/plain; ="` Not a media type; the value never in the error.
- [ ] **Step 2: Run** `cd $W/tests/units/objectstore && go mod tidy && go test ./...` → FAIL (does not build).
- [ ] **Step 3: Implement.** `key.go`: one unexported `checkKey(s string, prefix bool) (reason string)` walking the rules in table order (whole-string checks first, then one pass per rule over the segments with `strings.Cut`, never `strings.Split`: the check runs in every method of every driver and allocates nothing, which `TestValidateKey_NoAllocations` guards); for a prefix, skip Empty and Trailing slash, and skip the dot check and keep the length check on the last segment. `ValidateKey` → `fault.New(ErrInvalidKey, "argument", "key", "reason", r)`. Control characters by decoding runes and `unicode.IsControl`. `content_type.go` as the rules. `doc.go`: what the package is, the modules (memory, local, s3), the key rules with every reason word, content types, the Info-fields table in prose, "keys appear in error pairs: never personal data in a key, use IDs", "a key and a key under it (a and a/b): memory and local refuse the second (ErrKeyConflict), s3 does not check; never rely on either", the fault list.
- [ ] **Step 4: Run** the per-task commands of Global Constraints → PASS.
- [ ] **Step 5: Commit** `feat(objectstore): the Store port, key and content-type rules, faults of module 914`.

### Task 2: `objectstore/memory`

**Files:**
- Create: `objectstore/memory/memory.go`
- Create: `tests/units/objectstore/memory_test.go`, `tests/units/objectstore/example_test.go`
- Modify: `objectstore/doc.go` (usage block from `Example`, naming `tests/units/objectstore/example_test.go`)

**Interfaces:** `package memory`; `func New() *Store`; `*Store` implements `objectstore.Store` (`var _ objectstore.Store = (*Store)(nil)`).

- [ ] **Step 1: Write the failing tests** (`memory_test.go`):
  - `TestMemory_PutGetStat`: Put `docs/a.txt` with `text/plain` → Info{Key, Size 5, ContentType, ETag 32 lowercase hex, Modified zero}; Get returns the bytes and Info with `Modified` UTC within [before, after]; Stat equals Get's Info.
  - `TestMemory_ReaderKeepsItsVersion`: Get v1, Put v2 on the key, read the first reader to the end → v1.
  - `TestMemory_KeyConflict` (table): `a` then `a/b`; `a/b` then `a`; `a/b/c` then `a`; `a` then `a/b/c` → `ErrKeyConflict` with `key`; `a` then `ab`, `a-b`, `a.b` → fine; after Delete of `a/b`, Put `a` works.
  - `TestMemory_ListOrder`: keys `b`, `a-b`, `a.b`, `c/d`, `A`, `é` → `A`, `a-b`, `a.b`, `b`, `c/d`, `é`; prefix `c/` → `c/d`; List yields Info with empty ContentType and ETag.
  - `TestMemory_DeleteWhileListing`: 10 keys, delete each inside the loop: 10 yielded, none twice, store empty after.
  - `TestMemory_CanceledContext`: Put/Get/Stat/Delete/List with a canceled context → `ErrCanceled` wrapping `context.Canceled` (`errors.Is`); expired deadline → `ErrTimeout`; nothing stored (a refused Delete or Put leaves the stored key as it was).
  - `TestMemory_EndlessBodyHitsTheDeadline` (an endless body under a 50 ms deadline → `ErrTimeout` within 2 s) and `TestMemory_ContextWinsOverBodyError` (a body that cancels and returns `ctx.Err()` → `ErrCanceled`, not `ErrBodyRead`; the old object stays).
  - `example_test.go` `Example` (deterministic `// Output:`): `store := memory.New()`; Put `invoices/2127372066616274945.pdf` with `strings.NewReader("%PDF-1.7")` and `application/pdf`; print `info.Size, info.ContentType`; Get, read, print the text; Stat `invoices/missing.pdf`, print `fault.Is(err, objectstore.ErrNotFound)`; `for info, err := range store.List(ctx, "invoices/")` print keys. Output `8 application/pdf`, `%PDF-1.7`, `true`, `invoices/2127372066616274945.pdf`.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement** per the design's "memory": `sync.RWMutex`, `map[string]*object` (`data []byte` never mutated, `contentType`, `etag`, `modified`), a sorted `[]string` kept by `slices.BinarySearch` + `slices.Insert`/`Delete`. Put: validate key and content type, check ctx, `io.ReadAll` the body through a reader that checks ctx before each `Read` (afterwards: ctx done → ctx fault, even if the body failed too; else a read error → `ErrBodyRead` wrapping it), then under the lock the conflict check (each ancestor prefix ending before a `/` is a key in the map; or the first sorted key ≥ `key+"/"` has that prefix) and the swap. ETag `hex.EncodeToString` of 16 `crypto/rand` bytes. Get's reader: `bytes.NewReader` wrapped in a type whose `Read` checks `ctx.Err()` first (→ `ErrCanceled`/`ErrTimeout` with `op` `Read`) and whose `Close` is a no-op. List: validate prefix, then loop: under `RLock` find the first sorted key > last yielded (≥ prefix at start), stop when it lacks the prefix, copy its Info, unlock, check ctx, yield. One unexported `ctxFault(ctx, op, k, v string) error`. Then the `doc.go` usage block.
- [ ] **Step 4: Run** the per-task commands → PASS.
- [ ] **Step 5: Commit** `feat(objectstore): the in-memory store`.

### Task 3: The conformance suite: functional tests

**Files:**
- Create: `objectstore/objectstoretest/suite.go` (`Options`, `Run`), `basic.go`, `keys.go`, `list.go`
- Create: `tests/units/objectstore/conformance_test.go` (`TestMemory_Conformance`: `objectstoretest.Run(t, func(*testing.T) objectstore.Store { return memory.New() }, objectstoretest.Options{KeyConflicts: true, BuffersPuts: true})`; not parallel)

**Interfaces:** the design's `Options` (fields `KeyConflicts`, `BuffersPuts`, `MaxBuffered`, `LargeObject`, `ManyObjects`) and `func Run(t *testing.T, newStore func(t *testing.T) objectstore.Store, opts Options)`. `Run` calls, in order: `t.Run("Streaming", ...)` (Task 4 fills it; here an empty group), then groups `Basic`, `Keys`, `List`, `Stress` (Task 4), each subtest calling `t.Parallel()` and `newStore(t)`.

The suite is the test; its own failures use `t.Errorf`/`t.Fatalf`. Its doc comment lists every subtest and what `Options` changes, so a driver author knows what passing means.

- [ ] **Step 1: Write the subtests** (they fail against nothing until `Run` exists; write `Run` as a stub first that runs no subtest, see the test module build, then fill them in and see `memory` pass or fail per case):
  - `Basic/RoundTrip` (sizes 0, 1, 1025): bytes back equal; Put's Info: Key, Size, ContentType `application/octet-stream`, ETag non-empty without `"`, Modified zero; Stat's and Get's: same Key/Size/ContentType/ETag as Put's, Modified UTC within [before − 10 min, after + 10 min] (S3 keeps seconds, and Docker's VM clock can drift by minutes after the host sleeps; 10 minutes is under S3's 15 of tolerated skew and under any non-zero UTC offset: the check is that it is set, UTC and plausible).
  - `Basic/ContentType`: `text/plain; charset=utf-8` returned verbatim by Put, Stat, Get.
  - `Basic/Replace`: second Put replaces bytes and content type; ETag differs.
  - `Basic/StatMissing`, `Basic/GetMissing`: `ErrNotFound`, `fault.Is(err, fault.NotFound)`, pair `key=<key>`; Get returns a nil reader.
  - `Basic/Delete`: then Stat `ErrNotFound`; Delete again nil; Delete of a never-stored key nil.
  - `Basic/InvalidContentType`: `text` → `ErrInvalidContentType`, nothing stored.
  - `Basic/BodyFails`: a reader returning test error `errBoom` after 1000 bytes → `ErrBodyRead`, `errors.Is(err, errBoom)`, key absent.
  - `Keys/Accepted`: each key of Task 1's accepted list round-trips and is listed (put all in one store; none is a parent of another, so drop `a` when `a/b/c` is present: use `a/b/c` and `z`).
  - `Keys/CaseAndNormalizationAreDistinct`: `A`/`a` and `"é"`/`"é"` with four different contents; each reads back its own; List yields four keys.
  - `Keys/Refused`: every refused key of Task 1 through Put, Get, Stat, Delete → `ErrInvalidKey` with the same `reason`; `SECRETMARK` keys never in `err.Error()`; nothing stored (List empty); List with each refused prefix of Task 1 yields exactly one `ErrInvalidKey` then stops.
  - `Keys/Conflict` (skipped with a message unless `KeyConflicts`): the four conflict cases of Task 2, and Put `c` works after Delete `c/d`.
  - `List/Order`: keys `b`, `a-b`, `a.b`, `a/b`, `c d`, `B`, `~`, `é` (no parent/child pairs) → byte order; Info Key, Size, Modified set, ContentType and ETag empty.
  - `List/Prefix`: keys `p/a`, `p/b/c`, `pa`, `q` → prefix `p/` gives `p/a`, `p/b/c`; prefix `p` gives `p/a`, `p/b/c`, `pa`; prefix `p/b/` gives `p/b/c`; prefix `x/` gives nothing and no error; `""` gives all.
  - `List/Break`: 5 keys; break after the first; then a Put of `b/5` and a Delete of `b/0` must return within 10 s (a deadlock fails the subtest, it does not hang), and List shows `b/1`…`b/5`.
  - `List/DeleteWhileListing`: as Task 2's, with the keys under `d/x/` so the directories empty as the loop deletes.
  - `List/Many` (skipped unless `ManyObjects > 0`): that many 1-byte objects `m/00000`…; all listed once, in order.
- [ ] **Step 2: Run** `go test -race -count=1 -run TestMemory_Conformance -v ./...` → `memory` passes every subtest (fix `memory`, never the suite, when a subtest shows a real bug).
- [ ] **Step 3: Per-task commands** → PASS.
- [ ] **Step 4: Commit** `test(objectstore): the conformance suite's functional tests, run against memory`.

### Task 4: The conformance suite: streaming, context, concurrency

**Files:**
- Create: `objectstore/objectstoretest/streaming.go`, `stress.go`
- Modify: `objectstore/objectstoretest/suite.go`

- [ ] **Step 1: Write the subtests.**
  - The generating reader (unexported): `size int64`, xorshift64 fill, a `sha256` of what it produced, implements only `Read`. A `heapLive()` helper: `runtime.GC(); runtime.ReadMemStats(&m); return m.HeapAlloc`. The reader samples `heapLive()` each time it crosses an 8 MiB boundary and keeps the maximum.
  - `Run` stops (`t.Fatalf`) when `LargeObject ≤ MaxBuffered`: the check could not tell a buffer of the whole object from a stream. The heap is sampled every 8 MiB and once at the end (the `Read` that returns `io.EOF`; for `Get`, after the copy, and after the first `Read`), so an object under 8 MiB is still looked at.
  - `Streaming/Put` (skipped when `BuffersPuts`, saying why): baseline `heapLive()`; `Put` of `LargeObject` (default 64 MiB) bytes; `max − baseline ≤ MaxBuffered` (default 8 MiB), else fail naming both numbers.
  - `Streaming/Get`: Get the same object; copy into a writer that hashes and samples `heapLive()` every 8 MiB; the hash equals the reader's; growth ≤ `MaxBuffered` (memory too: its reader does not copy). Info.Size equals `LargeObject`.
  - Both run sequentially (no `t.Parallel`) and first, before any parallel subtest starts; `Run`'s doc says it must not be called from a parallel test.
  - `Stress/ValidationBeforeContext`: with a canceled and with an expired context, an invalid key (`/a`) on `Put`, `Get`, `Stat`, `Delete` → `ErrInvalidKey`; invalid key and invalid content type together on `Put` → `ErrInvalidKey`; valid key with content type `text` → `ErrInvalidContentType`; invalid prefix on `List` → one `ErrInvalidKey` (the design's order of checks).
  - `Stress/ContextBefore`: canceled context → Put/Get/Stat/Delete `ErrCanceled` (`errors.Is(err, context.Canceled)`), List yields one `ErrCanceled`; expired deadline → `ErrTimeout`; nothing stored.
  - `Stress/ContextDuringPut`: a reader that cancels the context after 1 MiB and keeps producing (4 MiB total) → `ErrCanceled`; a previously stored v1 is still what Get returns.
  - `Stress/ContextWinsOverBodyError`: a body that, after 1 KiB, cancels the context and returns `ctx.Err()` → `fault.Is(err, ErrCanceled)` and `errors.Is(err, context.Canceled)`, not `ErrBodyRead`; a previously stored v1 is still what Get returns. A second case with a deadline: a body that blocks on nothing but keeps producing under a 50 ms timeout → `ErrTimeout` promptly (within 2 s).
  - `Stress/ContextDuringRead`: Put 1 MiB; Get with a cancelable context; read 1 byte; cancel; read to the end → an error that `fault.Is(err, objectstore.ErrCanceled)` (not `io.EOF`, unless the driver had already delivered every byte: use 1 MiB so it cannot have).
  - `Stress/FailedPutKeepsOldObject`: Put v1; Put failing with `errBoom` after 64 KiB → `ErrBodyRead`; Get returns v1 whole.
  - `Stress/ReadersSeeWholeVersions`: 8 writers × 10 Puts of distinct 64 KiB contents on one key while 4 readers Get in a loop until writers finish; every read's SHA-256 is one of the written versions' (or the initial one).
  - `Stress/DistinctKeys`: 16 goroutines each Put/Get/Delete its own key `shared/<n>` 20 times while one goroutine Lists in a loop; no error from any call; eight untouched keys, `r/0`…`3` and `t/0`…`3` (either side of `shared/`, so `local`'s directory `shared` appears and vanishes between them), are stored first; the lister uses prefix `""` and on every pass the keys come strictly increasing, each untouched key comes exactly once with Size 64, and nothing else comes except `shared/0`…`15`; only the untouched keys are left after.
- [ ] **Step 2: Run** `TestMemory_Conformance` with `-race -count=1` → PASS; `go test -race -count=3 -run 'TestMemory_Conformance/Stress' ./...` → PASS.
- [ ] **Step 3: Per-task commands** → PASS.
- [ ] **Step 4: Commit** `test(objectstore): streaming, context and concurrency in the conformance suite`.

### Task 5: `objectstore/local`: names, header, Open, Put, Get, Stat, Delete

**Files:**
- Create: `objectstore/local/go.mod` (Global Constraints), `doc.go`, `config.go`, `store.go`, `names.go`, `header.go`, `put.go`, `read.go`
- Modify: `tests/units/objectstore/go.mod` (add `require go.g3deon.com/pkgs/objectstore/local v0.0.0` and `replace go.g3deon.com/pkgs/objectstore/local => ../../../objectstore/local`)
- Create: `tests/units/objectstore/local/local_test.go`, `tests/units/objectstore/local/helpers_test.go`

**Interfaces:**
```go
type Config struct { Root string `env:"OBJECTSTORE_LOCAL_ROOT" yaml:"root" required:"true"` }
func Open(cfg Config, logger *slog.Logger) (*Store, error)
func (s *Store) Close() error
// Put, Get, Stat, Delete as objectstore.Store; List is a stub returning ErrStorage until Task 6
```

- [ ] **Step 1: Write the failing tests** (`package local_test`; files are inspected on disk with plain `os` in tests only):
  - `TestOpen_Refusals` (table): missing dir → `ErrOpen` `reason=Does not exist`; a file → `Not a directory`; a dir `0500` → `Not writable` (skip when `os.Geteuid() == 0`); empty `Root` → `ErrInvalidConfig` `setting=Root` `reason=Empty`. `TestOpen_NilLoggerPanics`. `TestOpen_LogsOpened`: JSON log line `objectstore.opened` with `driver=local` and the absolute root.
  - `TestNames_OnDisk` (table, Put then check the path exists under the root): `users/123/avatar.png` → `users/123/avatar.png`; `A` → `%41`; `a b` → `a%20b`; `.hidden` → `%2ehidden`; `x/.y` → `x/%2ey`; `é` → `%c3%a9`; `%` → `%25`; `a.b` → `a.b`.
  - `TestNames_SegmentTooLongForADirectory`: 255 × `k` accepted; 255 × `K` (765 escaped bytes) and 86 × `é`… use `strings.Repeat("K", 86)` (258) → `ErrInvalidKey` `reason=Segment too long for a directory`, the same from Get, Stat, Delete; `strings.Repeat("K", 85)` (255) accepted.
  - `TestHeader_Format`: the file of `k` with `text/plain` starts with `objectstore/local 1\n<etag>\ntext/plain\n`, is 512 + len(content) bytes, the bytes after 512 are the content.
  - `TestHeader_Corrupt` (table): a file under 512 bytes, a wrong first line, an ETag line not 32 hex → Stat and Get `ErrStorage` `reason=Corrupt object file`.
  - `TestPut_Permissions`: file `0600`, new directories `0700` (with `syscall.Umask(0)` not used: assert `perm &^ 0o600 == 0` and `&^ 0o700 == 0`).
  - `TestPut_NoTempLeftBehind`: after a successful Put, a failed one (`errBoom` body) and a canceled one, `.tmp` is empty.
  - `TestPut_KeyConflict`: file `a` then `a/b` → `ErrKeyConflict`; `a/b` then `a` → `ErrKeyConflict`; an empty directory `e` made by hand → Put `e` succeeds; a directory holding only an empty directory → `ErrKeyConflict`.
  - `TestDelete_RemovesEmptyParents`: Put `a/b/c`, `a/d`; Delete `a/b/c` → dir `a/b` gone, `a` stays; Delete `a/d` → `a` gone, root and `.tmp` stay.
  - `TestDelete_DirectoryIsNotAnObject`: Put `a/b`; Delete `a` → nil and `a/b` still there; Get `a` → `ErrNotFound`.
  - `TestClose_ThenCallsFail`: after Close, Stat → `ErrStorage` `reason=Closed`.
  - `TestPut_DeepKey`: the 1024-byte key of 256 segments (`strings.Repeat("abc/",255)+"abcd"`) round-trips (256 nested directories through `os.Root`, and the directory `Sync`, on macOS and Linux).
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement** per the design's "local". `names.go`: `encodeSegment`, `decodeName` (ok=false for any name that does not round-trip or starts with `.`), `pathOf(key) (string, error)` (validates the key, escapes each segment, refuses an escaped segment > 255). `header.go`: `const headerSize = 512`, `writeHeader`, `readHeader`. `put.go`: `os.Root.OpenFile(".tmp/<32 hex>", O_CREATE|O_EXCL|O_WRONLY, 0o600)`, header placeholder, copy with a 32 KiB buffer from a body reader that checks `ctx.Err()` on each `Read` and records the body's own error (order: context fault first, even when the body failed too; then body error → `ErrBodyRead`; then write error → `ErrStorage`), `WriteAt` header, `Sync`, `Close`, the key's directories made and opened one name at a time from the root's descriptor (`unix.Mkdirat` + `unix.Openat(O_DIRECTORY|O_NOFOLLOW)`, never `Root.MkdirAll`; a link anywhere in them → `ErrStorage` `reason=Not an object file`; `ENOTDIR` → `ErrKeyConflict`), `unix.Renameat` from `.tmp`'s descriptor (never `Root.Rename`) (target a directory: `Lstat`; empty → `rmdir` and retry, through `unix.Unlinkat(AT_REMOVEDIR)` on the parent, never `Root.Remove`; else `ErrKeyConflict`; `EISDIR` → capped retry; `ENOENT` → retry the walk+`Renameat` until the context ends, at most 100 times without a deadline, then `ErrStorage`), open the directory and `Sync`; `defer` removing the temp unless renamed (failure → warn `objectstore.cleanup.failed`). `read.go`: open the path through its parent: `fstatat(AT_SYMLINK_NOFOLLOW)` first (not a regular file → not opened: directory → `ErrNotFound`, anything else `Not an object file`), then `unix.Openat(O_RDONLY|O_NOFOLLOW|O_NONBLOCK)` and `fstat` the opened file (missing/`ENOTDIR`/directory → `ErrNotFound`; link (`ELOOP`) or not regular → `ErrStorage` `reason=Not an object file`), `readHeader`, `Info{Size: size − 512, Modified: ModTime().UTC()}`; Get returns the file (positioned after the header) wrapped to check ctx and map errors with `op` `Read`. Delete: `Lstat` (missing/dir → nil; not regular → `ErrStorage`), `unix.Unlinkat(parent, name, 0)` (absent, or a directory now there: nil), then remove empty parents up to the root with rmdir only (stop at `ENOTEMPTY`/`EEXIST`/`ENOTDIR`; other errors → warn). `Open`: `os.OpenRoot`, map errors to `ErrOpen` reasons, `.tmp` made if absent and required to be a real directory (a file or link → `Temporary directory is not a directory`), a probe file renamed from `.tmp` into the root and removed (EACCES/EPERM/EROFS → `Not writable`, anything else wraps with no reason), remove `.tmp` entries and `.probe-*` files in the root older than one hour (debug `objectstore.tempFiles.removed` with `count` when > 0), info `objectstore.opened`. Error mapping in one function: `EACCES`/`EPERM` → `ErrAccessDenied`, else `ErrStorage` wrapping. `doc.go`: everything in the design's "local" a caller relies on (Linux and macOS, the local key limit with the 3-bytes rule, the on-disk format, permissions, symlinks, leftovers, parent/child refusal).
- [ ] **Step 4: Per-task commands** → PASS.
- [ ] **Step 5: Commit** `feat(objectstore/local): a directory as an object store`.

### Task 6: `local`: List, conformance, containment, example

**Files:**
- Create: `objectstore/local/list.go`; `tests/units/objectstore/local/conformance_test.go`, `security_test.go`, `list_test.go`, `example_test.go`
- Modify: `objectstore/local/doc.go` (usage block from `Example`, naming `tests/units/objectstore/local/example_test.go`)

- [ ] **Step 1: Write the failing tests.**
  - `TestLocal_Conformance`: `objectstoretest.Run(t, newStore, Options{KeyConflicts: true, MaxBuffered: 4 << 20})`, `newStore` opening `t.TempDir()` and closing in `t.Cleanup`.
  - `TestList_DeepChainHoldsOneDescriptor` (not parallel): a 200-level chain of single-child directories and one more key → listed in order with at most a handful more descriptors open than before.
  - `TestList_SkipsForeignEntries`: in the root, a symlink `zlink` → a stored file, a file `.dotfile`, a file `BAD` (uppercase: not a valid escaped name), a FIFO (`syscall.Mkfifo`), a stale `.tmp` file → List yields only the stored keys.
  - `TestList_EmptyDirectoryYieldsNothing`; `TestList_MissingPrefixDirectory` (prefix `nope/` → no item, no error).
  - `TestOpen_RemovesStaleTempFiles`: two files in `.tmp`, one `Chtimes` two hours back → after Open only the fresh one remains; the debug line has `count=1`.
  - `security_test.go` (the root inside `base/root`, an `outside` dir beside it with a file `secret`; after each test `outside` holds exactly `secret` with its content):
    - `TestLocal_SymlinkPlantedAfterOpen_NothingOutsideTouched`: Open; then `os.Symlink(outside, root/evil)` and `os.Symlink("../outside", root/evilrel)`; Put `evil/x`, Put `evilrel/x`, Get/Stat/Delete `evil/secret` → all `ErrStorage`; List `""` does not yield `evil/secret`.
    - `TestLocal_SymlinkLastComponent`: `root/k` → `outside/secret`; Get/Stat/Delete `k` → `ErrStorage` `reason=Not an object file`; Put `k` succeeds and `outside/secret` is unchanged.
    - `TestLocal_RootIsSymlink`: Open a symlink to a directory; Put/Get work; the files land in the target.
    - `TestLocal_DotDotNeverReachesDisk`: Put `../x`, `a/../../x`, `/etc/x` → `ErrInvalidKey`; no file created anywhere under `base`.
  - `example_test.go` `Example`: Open `os.MkdirTemp` root (removed after), Put `reports/2026-12.csv` with `text/csv`, Stat it, print `info.Size, info.ContentType`, List `reports/` keys; deterministic `// Output:`.
- [ ] **Step 2: Run** → FAIL (List stub).
- [ ] **Step 3: Implement `List`:** validate the prefix; split at its last `/` into a directory part and a name prefix; `Lstat` each directory of the prefix (missing, a file or a link → finish without error: a listing never goes through a link) and open the last with `unix.Openat(holder, name, O_DIRECTORY|O_NOFOLLOW)` (`os.Root.OpenFile` ignores `O_NOFOLLOW`); a recursive walk that reads one directory (`Readdirnames` of a directory opened with `O_DIRECTORY|O_NOFOLLOW`, so a FIFO is skipped, never waited on), decodes names, drops non-decoding names, then takes each candidate's kind, size and time with `unix.Fstatat(AT_SYMLINK_NOFOLLOW)` on the directory's descriptor (never the directory read's entry type, which may be unknown, and never a path through `os.Root`: O(1) per entry at any depth), drops non-regular non-directory entries, symlinks and files under the header, sorts by decoded name with `/` appended for directories, filters by the name prefix at the first level only, skips a subdirectory that is gone when it is opened (`ENOENT`), yields files (size − 512 and mod time from that `fstatat`) and recurses into directories, opening each on its parent's descriptor and closing a directory once its last subdirectory is open; checks ctx before each entry; stops when `yield` returns false. Then the doc's usage block.
- [ ] **Step 4: Per-task commands** → PASS (on macOS this exercises APFS: `Keys/CaseAndNormalizationAreDistinct` must pass). Then check `tools/progress` draws the nested packages without writing the shared picture: `cd $W/tests/units/objectstore && go test -race -count=1 -json ./... | (cd $W/tools && go run ./cmd/progress) > /dev/null` exits 0 (areas `objectstore` and `objectstore/local`).
- [ ] **Step 5: Commit** `feat(objectstore/local): ordered listing; conformance and containment tests`.

### Task 7: The MinIO script and the benchmark of the package's own API

**Files:**
- Create: `.superpowers/objectstore/with-minio.sh` (ignored by git; also copied verbatim into the handoff in Task 14), `chmod +x`
- Create: `tests/bench/objectstore/go.mod` (`module go.g3deon.com/pkgs/tests/bench/objectstore`; requires and replaces `objectstore`, `objectstore/local`, `fault`), `benchkit/benchkit.go`, `pkgs/pkgs_test.go`

`with-minio.sh`, exactly:
```bash
#!/usr/bin/env bash
# Starts a throwaway MinIO, exports OBJECTSTORE_S3_TEST_URL, runs the command given, and always removes
# the container. Usage: with-minio.sh <command> [args...]
set -euo pipefail
image='cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4'
name="pkgs-minio-test-$$"
user=pkgsminio
pass=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
docker run -d --rm --name "$name" -e MINIO_ROOT_USER="$user" -e MINIO_ROOT_PASSWORD="$pass" \
    -p 127.0.0.1::9000 "$image" server /data >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
port=$(docker port "$name" 9000/tcp | head -1 | sed 's/.*://')
for _ in $(seq 1 60); do
    curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready" && break
    sleep 1
done
curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready"
export OBJECTSTORE_S3_TEST_URL="http://${user}:${pass}@127.0.0.1:${port}"
"$@"
```

**Interfaces (benchkit):** `var Sizes = []struct{ Name string; Bytes int }{{"1KiB", 1 << 10}, {"1MiB", 1 << 20}, {"32MiB", 32 << 20}}`; `func Payload(n int) []byte` (deterministic); `func OnlyReader(r io.Reader) io.Reader` (hides `Len`/`Seek`/`WriteTo`); `func NeedMinIO(b testing.TB) *url.URL` (parses `OBJECTSTORE_S3_TEST_URL`; when unset, prints `--- SKIP: <b.Name()>: needs OBJECTSTORE_S3_TEST_URL` to stdout once per process, then `b.Skip`); `func LiveHeapGrowth(fn func(sample func())) uint64` (the suite's GC-then-`HeapAlloc` technique: `sample` is called by the caller's reader every 8 MiB; returns max − baseline).

- [ ] **Step 1: Run the script once by hand:** `$W/.superpowers/objectstore/with-minio.sh sh -c 'curl -sf "http://127.0.0.1:${OBJECTSTORE_S3_TEST_URL##*@}/minio/health/ready" && echo OK'` → `OK`, and `docker ps` shows no `pkgs-minio-test-` container afterwards (also after a command that fails: `with-minio.sh false`).
- [ ] **Step 2: Write `pkgs/pkgs_test.go`** (`package pkgs_test`): `BenchmarkMemoryPut`, `BenchmarkMemoryGet`, `BenchmarkLocalPut`, `BenchmarkLocalGet` with a sub-benchmark per `Sizes` entry (`b.SetBytes`, `b.ReportAllocs`, `b.Loop`, `OnlyReader` bodies, Get reads to `io.Discard`); `BenchmarkMemoryStat`, `BenchmarkLocalStat` (1 KiB object); `BenchmarkMemoryList100`, `BenchmarkLocalList100` (100 keys under `l/`, iterate all). Local roots in `b.TempDir()`.
- [ ] **Step 3: Run** `cd $W/tests/bench/objectstore && go vet ./... && go test -run '^$' -bench . -benchmem -count 1 ./...` → results for every benchmark; then pipe `-count 2` output through `cd $W/tools && go run ./cmd/benchtable -go "$(go env GOVERSION)" -date 2026-12-01` → a table, exit 0.
- [ ] **Step 4: `just check`** → PASS. **Commit** `bench(objectstore): the package's own API on memory and local` (the script is not committed: `.superpowers/` is ignored).

### Task 8: The S3 candidates: adapters, gates, benchmarks

**Files:**
- Modify: `tests/bench/objectstore/go.mod` (`go get github.com/aws/aws-sdk-go-v2@v1.49.0 github.com/aws/aws-sdk-go-v2/service/s3@v1.117.1 github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager@v0.6.0 github.com/minio/minio-go/v7@v7.4.1`; if `go list -m -versions` shows newer ones, record them in your report and keep these). Both adapters set the retry policy of the design (3 attempts, backoff capped at 1 s).
- Modify: `tests/bench/objectstore/benchkit/benchkit.go`; create `benchkit/candidate.go`, `awssdk/awssdk_test.go`, `miniogo/miniogo_test.go`

**Interfaces (benchkit):**
```go
type Client interface {
	MakeBucket(ctx context.Context) error
	PutUnknown(ctx context.Context, key string, body io.Reader, contentType string) error // the path the driver ships
	PutKnown(ctx context.Context, key string, body []byte) error                         // finding: the library's native known-length path
	Get(ctx context.Context, key string, w io.Writer) (int64, error)                     // forces the request before reading (minio-go: Stat first)
	Stat(ctx context.Context, key string) (size int64, contentType string, err error)
	List(ctx context.Context, prefix string) (int, error)
	IsNotFound(err error) bool
}
type Candidate struct {
	Name string
	// New connects with the URL's credentials (secret overridable for the no_secret gate), path-style,
	// region us-east-1, part size 8 MiB, concurrency 2, checksums only when required.
	New func(endpoint *url.URL, secret, bucket string) (Client, error)
}
func RunGates(t *testing.T, c Candidate)        // prints gate lines, never fails
func BenchmarkAll(b *testing.B, c Candidate)    // sub-benchmarks below
```
Adapters: **awssdk**: `s3.New(s3.Options{Region, BaseEndpoint, UsePathStyle: true, Credentials: aws.CredentialsProviderFunc(...static...), RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired, ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired})`; `PutUnknown` = `transfermanager.New(client, func(o *transfermanager.Options){ o.PartSizeBytes = 8 << 20; o.Concurrency = 2; o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired }).UploadObject(ctx, &transfermanager.UploadObjectInput{Bucket, Key, Body: body, ContentType})`; `PutKnown` = `PutObject` with `bytes.NewReader`; `Get` = `GetObject` + `io.Copy`; `Stat` = `HeadObject`; `List` = `s3.NewListObjectsV2Paginator`; `IsNotFound` = `errors.As` `*types.NoSuchKey` or `*types.NotFound`. **miniogo**: `minio.New(host, &minio.Options{Creds: credentials.NewStaticV4(user, secret, ""), Secure: false, Region: "us-east-1", BucketLookup: minio.BucketLookupPath})`; `PutUnknown` = `PutObject(ctx, bucket, key, body, -1, minio.PutObjectOptions{ContentType, PartSize: 8 << 20, NumThreads: 2, ConcurrentStreamParts: true})`; `PutKnown` = `PutObject` with the size; `Get` = `GetObject` then `obj.Stat()` then `io.Copy`; `List` = `ListObjects(..., Recursive: true)` drained (cancel its context to stop early); `IsNotFound` = `minio.ToErrorResponse(err).Code` is `NoSuchKey` or status 404.

- [ ] **Step 1: Probe and record** (in your report, for the design's Results): with MinIO up, (a) awssdk `PutUnknown` of 0 bytes and of 1 byte work; (b) the checksum settings: do both `WhenRequired` and the SDK default work against MinIO; (c) the peak live-heap growth of each candidate's 64 MiB `PutUnknown`, sampled during the upload (the `LiveHeapGrowth` technique), the number Task 12's bound comes from; (d) whether a body under one part is sent as a single `PUT` (count requests with a logging `http.RoundTripper` on each client); (e) each library's retry defaults, and that the 3-attempts / 1 s-cap policy can be set (AWS: `retry.NewStandard` with `MaxAttempts` 3 and `MaxBackoff` 1 s; minio-go: `Options.MaxRetries`). If (a) fails for 0 bytes, the driver handles an empty body with a plain `PutObject` of `bytes.NewReader(nil)`: note it.
- [ ] **Step 2: Gates** (`TestGates` in each candidate package, calling `benchkit.RunGates`; skip via `NeedMinIO` when the variable is unset): `roundtrip`, `streams` (64 MiB `OnlyReader` of a generating reader, growth under 32 MiB, half the object; the peak is printed as `finding <candidate> streams_peak: <MiB>`), `not_found` (Get and Stat of a missing key → `IsNotFound`), `no_secret` (a client with secret `NOTTHESECRET-<random>`: Stat's error `Error()` and `%+v` do not contain the secret). Lines `gate <candidate> <name>: pass|FAIL <why>` to `t.Output()`.
- [ ] **Step 3: Benchmarks** in `BenchmarkAll` (each candidate package: `func BenchmarkS3(b *testing.B) { benchkit.BenchmarkAll(b, candidate) }`, so names are `S3/PutUnknown/1KiB` etc.): `PutUnknown/<size>`, `PutKnown/<size>`, `Get/<size>`, `Stat`, `List100`; a bucket per process (`bench-<pid>-<candidate>`), objects made untimed; `b.SetBytes`, `b.ReportAllocs`. Every one calls `NeedMinIO` first.
- [ ] **Step 4: Run without MinIO:** `go test -run '^$' -bench . -benchmem -count 2 ./...` prints the SKIP lines and no failure, and the output piped through `tools/cmd/benchtable` exits 0 (the `pkgs` package's table only). **With MinIO:** `$W/.superpowers/objectstore/with-minio.sh sh -c 'cd $W/tests/bench/objectstore && go test -count=1 -v -run TestGates ./... && go test -run "^$" -bench S3 -benchmem -count 1 ./...'` → every gate line printed, every benchmark has a result. Also record, from two throwaway `main` programs under `/tmp` that open a client and do one Put/Get/Stat/List each, the `CGO_ENABLED=0` binary size per library.
- [ ] **Step 5: `just check`** → PASS. **Commit** `bench(objectstore): the AWS SDK and minio-go against MinIO`.

### Task 9 (orchestrator): Run the benchmark and decide the library

Not for an implementer: the orchestrator runs it with nothing else on the machine.

- [ ] **Step 1:** Three runs, one after another: `$W/.superpowers/objectstore/with-minio.sh sh -c 'cd $W/tests/bench/objectstore && go test -count=1 -v -run TestGates ./... && go test -run "^$" -bench . -benchmem -count 5 ./...' | tee /tmp/objectstore-bench-<n>.txt`.
- [ ] **Step 2: Apply the design's rule:** a gate failure loses; score = geometric mean of the median `ns/op` of `S3/PutUnknown/{1KiB,1MiB,32MiB}`, `S3/Get/{1KiB,1MiB,32MiB}`, `S3/Stat`, `S3/List100`; the AWS SDK wins when the median of the three runs' score(awssdk) ÷ score(miniogo) is ≤ 1.10, else minio-go.
- [ ] **Step 3: Record** under the design's "Results": date, machine (and Docker VM: 2 CPUs, 4 GiB), Go version, library versions, gate lines, Task 8's probe findings (including each `streams_peak`; Task 12's `MaxBuffered` is the winner's peak rounded up to a MiB, plus 8 MiB) and binary sizes, a median table (ns/op · B/op · allocs/op) per benchmark and candidate, `memory`/`local` medians, the three scores and ratios, the winner. Update "Open for the founder" item 14 if minio-go wins (it then no longer applies).
- [ ] **Step 4: Commit** `docs(objectstore): the S3 library chosen by the benchmark`.

### Task 10: `objectstore/s3`: settings and the secret

No library yet: the module requires only `objectstore` and `fault`.

**Files:**
- Create: `objectstore/s3/go.mod` (Global Constraints), `objectstore/s3/doc.go` (package comment: settings, env names, sealing the secret, validation reasons), `config.go`, `secret.go`
- Modify: `tests/units/objectstore/go.mod` (add `objectstore/s3 v0.0.0`, `config v0.1.0`, `autoenv v0.1.0`, `encryption v0.1.0`, with `replace` to `../../../objectstore/s3`, `../../../config`, `../../../autoenv`, `../../../encryption`)
- Create: `tests/units/objectstore/s3/config_test.go`, `secret_test.go`

**Interfaces:** the design's `Config` (tags verbatim); `type Secret struct{ v *string }` (opaque: fmt prints an address behind an unexported field) with `NewSecret(string) Secret`, `(*Secret).UnmarshalText([]byte) error` (refuses a text holding `enc:` with `ErrInvalidConfig`, pairs `setting` `SecretAccessKey`, `reason` `Sealed text`, never the text), `Reveal() string`, `String() string`, `Format(fmt.State, rune)`, `MarshalText() ([]byte, error)`, `LogValue() slog.Value`, all `"[REDACTED]"`; unexported `func (c Config) validated() (Config, error)` (defaults, then the design's validation table; Task 11's `Open` calls it first).

- [ ] **Step 1: Write the failing tests.**
  - `TestConfig_Tags`: by `reflect`, every field's `env`, `yaml`, `default`, `required` tags exactly as the design.
  - `TestSecret_NeverPrints` (table of renderings of a `Secret`, a `Config` holding it and a struct holding the `Config` in an exported field, and structs holding it in an unexported field or an unexported pointer field, by value and pointer; behind an unexported field only the absence of the secret is asserted): `%v %+v %#v %s %q %x %X`, `fmt.Sprint`, `json.Marshal`, slog JSON and text → none contains the secret, each contains `[REDACTED]` where the secret was.
  - `TestConfig_SealedSecretLoads`: a temp `configs/api/dev.yml` with `storage.secretAccessKey: <sealed>` (seal with `encryption.NewKeyring` and `config.Purpose("storage.secretAccessKey")`, as `tests/units/config/helpers_test.go` does), `config.Load("api", &cfg, config.WithWorkingDir(dir), config.WithEnvironment(...))` → `cfg.Storage.SecretAccessKey.Reveal()` is the plaintext; the same from `OBJECTSTORE_S3_SECRET_ACCESS_KEY` in the environment; `TestConfig_SealedTextInEnvironmentRefused`: an `enc:v1:...` in that variable fails `Load` (config cannot see into a `Secret`, so `UnmarshalText` refuses it); `TestSecret_UnmarshalText_SealedTextIsInvalidConfig`: `json.Unmarshal` of an `enc:` secret into a `Config` is `ErrInvalidConfig` with exactly those pairs and no text in `Error()` or slog JSON.
  - `TestOpen_InvalidConfig` (in `config_test.go`; Task 11 keeps it passing unchanged): `Open` is added in this task, in `config.go`, as a stub that validates and then returns `ErrOpen` (Task 11 moves it to `store.go` and makes it real). Cases: every row of the design's validation table, one case each, plus the defaults (`Region ""`, `PartSizeMiB 0`, `Concurrency 0` accepted, i.e. not `ErrInvalidConfig`); `ErrInvalidConfig` with `setting` and `reason`; for `Endpoint "https://user:SECRETMARK@host"` the error text and its JSON log line do not contain `SECRETMARK`.
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement**, then the per-task commands → PASS.
- [ ] **Step 4: Commit** `feat(objectstore/s3): settings, validation and a secret that never prints`.

### Task 11: `objectstore/s3`: the driver on the winner, tested offline

**Files:**
- Modify: `objectstore/s3/go.mod` (add only the winner's module: **minio-go won, Task 9**: `github.com/minio/minio-go/v7` v7.4.1), `doc.go`, `config.go`
- Create: `objectstore/s3/store.go`, `errors.go`, and `client_aws.go` or `client_minio.go`
- Create: `tests/units/objectstore/s3/fakes3_test.go`, `errors_test.go`, `open_test.go`, `example_test.go`

**Interfaces:** `func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Store, error)`; `*Store` implements `objectstore.Store`; `func (s *Store) Close() error` (nil; idle connections closed). `store.go` calls a small unexported `client` interface (Task 8's `Client` shape plus `Delete`, `PutUnknown` returning the ETag, `Get` returning a reader and its metadata, `List` yielding pages; `Store.List` skips keys `ValidateKey` refuses) implemented in the one `client_minio.go` file, from Task 8's adapter with its `PutUnknown` as re-measured in the design's "Shipped path, re-measured" (the small-object path), with the retry policy (3 attempts, backoff capped at 1 s) and checksums when required. Mapping: AWS via `smithy.APIError.ErrorCode()` and `*smithyhttp.ResponseError.HTTPStatusCode()`; minio via `minio.ToErrorResponse(err)` `.Code`/`.StatusCode`.

- [ ] **Step 1: Write the failing tests.**
  - `fakes3_test.go`: an `httptest.Server` speaking enough S3 for path-style requests with bodies under one part (bucket HEAD; object PUT, GET, HEAD, DELETE; `GET ?list-type=2` with continuation tokens at 2 keys a page), storing objects in a map, recording every request's method, path, query, headers and body, and counting requests; per-test switches to answer an S3 XML error (`<Error><Code>…</Code><Message>…</Message></Error>`) with a status, or to close the connection. The shipped path sends a body that ends within `PartSizeMiB` as one `PUT` (Task 8 probe: 0 B to 7 MiB, one request), so the fake answers a single PUT for small bodies. For a body over one part minio-go makes a multipart upload; Task 11 tests that only if it adds a minimal multipart fake (`POST ?uploads` giving an `UploadId`, `PUT ?partNumber` giving an ETag, `POST ?uploadId` completing, `DELETE ?uploadId` aborting); otherwise integration (Task 12) covers it. Note that minio-go's `Options.MaxRetries` counts attempts (3 gives exactly 3 requests, as the error-mapping test expects).
  - `TestFakeS3_RoundTrip`: Open against the fake, Put/Get/Stat/List (5 keys: three pages)/Delete; key `a b/é%` arrives decoded intact.
  - `TestStore_ListSkipsKeysItsRulesRefuse`: keys `a//2`, `b/`, `dir/`, `x\y`, `/lead` among valid ones in the fake → only the valid ones yielded, in order, the paging unchanged (5 requests for 9 keys), and `Delete` of each yielded key is nil.
  - `TestFakeS3_SecretNeverSent`: across all requests of a round trip, no header, URL or body contains the secret.
  - `TestErrors_Mapping` (table, for Stat, Get, Put and List; cases run in parallel): `NoSuchKey` 404 / HEAD 404 → `ErrNotFound`; `AccessDenied` 403, `SignatureDoesNotMatch` 403, `InvalidAccessKeyId` 403 → `ErrAccessDenied`; `SlowDown` 503, `InternalError` 500, a closed connection → `ErrUnavailable` after exactly 3 requests; `XMinioInvalidObjectName` 400 → `ErrInvalidKey` `reason=Refused by the store`; `WeirdCode` 400 → `ErrStorage` with `errorCode=WeirdCode`, `status=400`; each carries `op`. A non-XML answer (400 or 502 with an HTML body that echoes the `Authorization` header) has `status` and no `errorCode`, and neither the body, the access key ID nor the secret appears in `Error()` or `%+v`.
  - `TestErrors_NeverHoldTheSecret`: every fault above: `Error()`, `%+v`, slog JSON hold neither the secret nor the access key ID.
  - `TestOpen_BucketCheck`: HEAD 404 `NoSuchBucket` → `ErrOpen` with `bucket`, `host`; 403 → `ErrOpen` wrapping `ErrAccessDenied`; refused port → `ErrOpen` wrapping `ErrUnavailable`; success logs `objectstore.opened` with `driver=s3`, `bucket`, `host` and nothing else.
  - `TestContext_Deadline`: a fake that blocks until the request context ends; Stat with a 50 ms deadline → `ErrTimeout`.
  - `example_test.go` `Example_open` (compiles, no `// Output:`: it needs a server): `s3.Open(ctx, s3.Config{Endpoint: "http://127.0.0.1:9000", Bucket: "uploads", AccessKeyID: "...", SecretAccessKey: s3.NewSecret("..."), PathStyle: true}, logger)`, then Put.
- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement** per the design's "s3": `Open` validates (Task 10), builds the client, HEADs the bucket, logs; `Put` wraps the body (counting, recording its error), calls the upload path, maps (context first, even when the body failed too; then body error → `ErrBodyRead`; then the table), strips quotes from the ETag, aborts on failure with `context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)` where the library leaves an upload open; `Get` is one GET through `minio.Core.GetObject` (the request is made before it returns, and the `Info` and the body are of the same version), wraps the body (ctx and `op` `Read` mapping, `io.EOF` unchanged); `List` pages with `ListObjectsIter` (no goroutine, so a break stops the paging), yields `Info{Key, Size, Modified: UTC}`, and after the loop yields the context's fault when the context ended (the library ends a listing silently between pages). `doc.go`: memory per upload (a few parts of `PartSizeMiB`; unknown-length objects up to `PartSizeMiB` × 10 000), the retry policy, the lifecycle-rule advice, "tested against MinIO; AWS S3 and Cloudflare R2 untested", parent/child keys not checked, the error mapping, the usage block from `Example_open`.
- [ ] **Step 4: Per-task commands** → PASS; also `cd $W/objectstore/s3 && CGO_ENABLED=0 go build ./...`.
- [ ] **Step 5: Commit** `feat(objectstore/s3): the S3-compatible driver on <winner>`.

### Task 12: Integration against MinIO, and the driver's benchmark

**Files:**
- Create: `tests/integration/s3/go.mod` (`module go.g3deon.com/pkgs/tests/integration/s3`; requires and replaces `objectstore`, `objectstore/s3`, `fault`; the winner's module for bucket administration), `helpers_test.go`, `conformance_test.go`, `open_test.go`, `example_test.go` (all `//go:build integration`)
- Create: `tests/bench/objectstore/s3driver/s3driver_test.go`; modify `tests/bench/objectstore/go.mod` (add `objectstore/s3` with its `replace`)

- [ ] **Step 1: Write the tests.** `helpers_test.go`: `minio(t)` reads `OBJECTSTORE_S3_TEST_URL` and `t.Skip("OBJECTSTORE_S3_TEST_URL is not set: run .superpowers/objectstore/with-minio.sh")` when unset; `newBucket(t)` creates `t-<pid>-<n>` with the winner's client and, in `t.Cleanup` with a fresh 30 s context, deletes every object (listed through the driver) and the bucket; `openStore(t, bucket, cfg)`.
  - `TestIntegration_Conformance`: `objectstoretest.Run(t, newStore, Options{ManyObjects: 1005, MaxBuffered: 25 << 20})`, each store on its own bucket with the driver's defaults (`PartSizeMiB` 8, `Concurrency` 2: what Task 8 measured). `MaxBuffered` is 25 MiB: the shipped path's measured peak (16.4 MiB) rounded up to a MiB, plus 8 MiB (design, Results, "Shipped path, re-measured").
  - The suite's `Keys/Accepted` here is the check that MinIO accepts every key our rules accept; a refusal is reported to the orchestrator, not worked around.
  - `TestIntegration_ListSkipsFolderMarker`: minio-go puts a `dir/` marker among valid keys → List yields only the valid ones; the bucket cleanup deletes with minio-go, so what the driver skips cannot keep it from going.
  - `TestIntegration_ParentAndChildKeys`: records MinIO's behaviour (Put `a` and `a/b` both succeed; List `""` yields what MinIO yields) with `t.Log`, asserting only that both Puts succeed: the design rules programs must not rely on it.
  - `TestIntegration_OpenMissingBucket` → `ErrOpen`; `TestIntegration_WrongSecret_NotInError`: Open with a wrong secret → `ErrOpen` wrapping `ErrAccessDenied`, the secret in neither `Error()`, `%+v` nor the log buffer.
  - `example_test.go`: `Example_minio` with no `// Output:` (an example cannot skip, and the variable may be unset), showing Open + Put + Get + List; `TestIntegration_Example` runs the same flow and asserts its results.
  - `s3driver_test.go`: `BenchmarkS3Driver/{Put,Get}/<size>`, `Stat`, `List100` through `objectstore/s3` with its defaults, `NeedMinIO` first.
- [ ] **Step 2: Run without MinIO:** `cd $W/tests/integration/s3 && go vet -tags integration ./... && go test -race -count=1 -tags integration ./...` → ok, every test skipped. **With MinIO:** `$W/.superpowers/objectstore/with-minio.sh sh -c 'cd $W/tests/integration/s3 && go test -race -count=1 -tags integration ./...'` → PASS. Fix the driver, never the suite, when a subtest shows a driver bug; if MinIO itself contradicts a design rule, stop and report it.
- [ ] **Step 3: `just check`** → PASS. **Commit** `test(objectstore/s3): conformance against MinIO, and the driver's benchmark`.

### Task 13: Blind-test preparation

**Files:** Create (ignored, under `$W/.superpowers/blind/`): `objectstore.txt`, `objectstore-memory.txt`, `objectstore-objectstoretest.txt`, `objectstore-local.txt`, `objectstore-s3.txt`, from `go doc -all` in each package (`cd $W/objectstore && go doc -all . > ...`, `go doc -all ./memory`, `./objectstoretest`; `cd $W/objectstore/local && go doc -all .`; `cd $W/objectstore/s3 && go doc -all .`).

- [ ] **Step 1:** Generate the five files. Read each as a blind tester would and check it states every rule of the design a caller relies on (key reasons, content-type reasons, Info fields per call, `Get`'s `ErrNotFound`, `Delete` idempotent, List order and iteration, context faults, `ErrBodyRead`, local's key limit and symlink rules, s3's settings, defaults, validation reasons, `Secret`'s redaction, the error mapping). Add what is missing to the doc comments, regenerate, run the per-task commands.
- [ ] **Step 2:** Write `$W/.superpowers/blind/objectstore-README.txt` naming where each `blind_test.go` goes: `tests/units/objectstore/blind_test.go` (core + memory, `package objectstore_test`), `tests/units/objectstore/local/blind_test.go`, `tests/units/objectstore/s3/blind_test.go` (offline only: settings, `Secret`, `Open` refusals before any request), `tests/integration/s3/blind_test.go` (`//go:build integration`, skips without `OBJECTSTORE_S3_TEST_URL`); identifiers prefixed `blind`, test faults of module `399`; the tester gets the matching `go doc` file plus `docs/ERRORS.md` (which then still lacks 914: give it the design's fault table) and `docs/CONVENTIONS.md`.
- [ ] **Step 3: Commit** `docs(objectstore): doc comments complete for the blind round` (only if docs changed).

### Task 14: The handoff

**Files:** Create `docs/superpowers/handoff/objectstore.md`.

- [ ] **Step 1: Write it**, for the founder to apply after merging, each part as text ready to paste:
  1. **Tag order:** `objectstore/v0.1.0`; then in `objectstore/local` and `objectstore/s3`, `require go.g3deon.com/pkgs/objectstore v0.1.0`, remove the `replace`, `go mod tidy`, commit; then `objectstore/local/v0.1.0`, `objectstore/s3/v0.1.0`; check `go get go.g3deon.com/pkgs/objectstore/s3@v0.1.0` from an empty module.
  2. **`docs/ERRORS.md`:** replace "### 914 objectstore / To be filled." with the design's fault table and its paragraph on which codes reach clients and what never appears in a pair.
  3. **`README.md`:** the row for `objectstore` (+ `local`, `s3`): "Bytes under a key: memory, a directory, or any S3-compatible store (tested on MinIO), streaming both ways".
  4. **`CLAUDE.md`:** row 18's text, a "State" paragraph (built, the library chosen and its score, MinIO by Chainguard digest, not merged or tagged), and the open items the founder has not ruled on.
  5. **`justfile`:** in `integration`, a `case` skipping `tests/integration/s3` without `OBJECTSTORE_S3_TEST_URL` (as PostgreSQL's); a recipe `integration-s3` whose body is `with-minio.sh`'s text followed by `cd tests/integration/s3 && go test -race -count=1 -tags integration ./...`; in `bench-readme`, start MinIO the same way when `OBJECTSTORE_S3_TEST_URL` is unset (otherwise the S3 tables are left out; the run still succeeds, thanks to the printed SKIP lines); the full `with-minio.sh` text.
  6. **Redraw:** `just progress` (three new boxes: `objectstore`, `objectstore/local`, `objectstore/s3`) and `just bench-readme` with MinIO, after the `justfile` change.
  7. **`.superpowers/blind/`:** where the blind tests go (Task 13's README).
- [ ] **Step 2: Commit** `docs(objectstore): the handoff for the shared files`.

## Blind round (2026-12-01): what changed after the plan

The blind testers (who saw only `go doc`) found seven places where code, doc and design disagreed; the
design's "local", "s3" and `Info` sections say the final rules, and the tasks above stand with these
changes:

- **local**: a symlink further up a key's path is followed only when it is relative and stays inside the
  root (`os.Root`'s rule; an absolute one is `ErrStorage`, even to a directory inside the root); the
  `objectstore.opened` log's `root` is the given root made absolute and cleaned, nothing resolved.
- **s3 `Open`** refuses a `Secret` holding `enc:` (built with `NewSecret`) with `ErrInvalidConfig`
  (`SecretAccessKey`, `Sealed text`) before any request, as `UnmarshalText` does.
- **s3 HEAD answers** (`Stat`, `Open`'s bucket check): `status` only, no `errorCode`, a fixed cause (a Stat's 404 included), mapped
  by status (`TestErrors_Mapping` and `TestOpen_BucketCheck` follow the same table).
- **s3 retries** are minio-go's own rule, documented exactly (`ExpiredToken`, 408, 429, 499, 520 are in it); recorded as Open item 19 of the design, with the default as built.
- **`Secret`**: `%p` is the one verb that does not print `[REDACTED]` (fmt takes it before `Format`; only
  an address appears).
- **s3 `List`** with a prefix ending in `.` or `..`: listed from the prefix cut at its last `/`, filtered
  client-side (`TestStore_ListPrefixEndingInDot`, `TestIntegration_ListPrefixEndingInDot`).
- **s3 `List`'s `Modified`** is cut to the UTC second, as `Get` and `Stat` give it (`TestStore_ListModifiedIsUTCToTheSecond`).
