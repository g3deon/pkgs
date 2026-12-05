# permissions, round 3: implementation plan

**Goal:** build what the founder ruled on 2026-12-04 into `go.g3deon.com/pkgs/permissions`: the
scope `own`, explicit denials, `Denies` and `Set.Denied`, the eight answers of `Coverage`, docs that describe a
generic library, and the speed of an ordinary set (ruling 4). The design
(`docs/superpowers/specs/2026-12-02-permissions-design.md`) already describes the result, in its
paragraphs marked *(round 3)*; where the two disagree, the design wins and the coordinator is told.
The integration's side is `docs/superpowers/specs/2026-12-03-permissions-limited-scopes.md`; none
of it is built here.

**Roles** (founder, 2026-12-04): Fable designed this and reviews the code; one implementer (Sonnet
5.5, high effort) builds tasks 1 to 9 with TDD; an Opus tester runs the blind round on what is
new; the coordinator owns `permissions/vectors.json`, `tests/units/permissions/blind_test.go` and
the handoff. No agent validates its own work. Long fuzzing runs on the linked laptop, never here.

## Rules for the implementer

- Branch `feat/permissions-round3` only, one commit per task, each ending with the
  `Co-Authored-By` line of the model that wrote it. No push, pull request, merge or tag.
- Tests first: write the test, see it fail for the reason the task names, then write the code.
- **`permissions/vectors.json` changes only through the script of "Vectors" below**, once, in
  task 1. Never type a vector, never edit one, never add one of your own. A vector that fails
  once its task is built is reported to the coordinator with the output; it is not changed and
  the code is not bent to it without an answer.
- **`tests/units/permissions/blind_test.go` is not yours to edit**, not even to make it compile.
  "Before task 1" says what the coordinator changed in it and why. If a blind test fails after a
  task, report it with the output.
- A bound this plan gives (bytes, allocations, a ratio, a hash) that you cannot meet is reported,
  never loosened.
- Do not touch `README.md`, `CLAUDE.md`, `docs/progress.svg`, `docs/bench/` or the two documents
  under `docs/superpowers/specs/`.
- **The branch is not safe between tasks 2 and 5**: a set can hold denials from task 2, `Allows`
  honours them from task 3 and `Catalog.Admit` keeps them from task 5. Each commit says so in one
  line until task 5.
- From task 1 to task 5 some `TestVectors_*` tests are red on purpose; each task names the ones it
  turns green. After every task run the whole suite (`go test -race ./...` in
  `tests/units/permissions`) and check that **nothing else** is red. `just check` must pass from
  task 5 on.
- Before task 1: `just check` passes on the branch as it is. If a timing test of another package
  fails (`password`, `objectstore/s3`), run it again before reading anything into it.

## What changes, in one table

| Ruling | Change | Task |
|---|---|---|
| all | 239 vectors, three groups, version 2 | 1 |
| 2, 3 | `own` grants take no resources; `NewDenial`, `Grant.IsDenial`; `deny` in JSON; a set keeps denials | 2 |
| 2, 3 | `Requirement.Owned`, `IsOwned`; `Allows` with denials and ownership; `Denies` | 3 |
| 2, 3 | `Coverage` with eight extents, `Except`, `Covers`; `Set.Denied` | 4 |
| 3 | `Catalog.Check`, `CheckSet` and `Admit` with denials | 5 |
| 10 | printing of the new values | 6 |
| 4 | the map of a build: room for an ordinary set at once | 7 |
| framing | `doc.go` and every comment describe a generic library; `docs/ERRORS.md`; examples; benchmarks | 8 |
| | final checks | 9 |

One reason is added (`Own cannot be denied`, `91802`); no fault code is.

## The prototype

The designer built round 3 outside the repository (a copy of the package, its tests and its
benchmarks under `/tmp`, thrown away) to check this plan before writing it. What it showed:

- **Every vector of the file below passes**, all fourteen groups, also under `-race`.
- An oracle written from the design's tables, using `Set.Grants()` only, agrees with `Allows`,
  `Denies` and `Can` over 4,000 random sets with denials and `own` (two services, two names, five
  scopes, five resources; every requirement owned and not owned).
- The properties of the design hold over 3,000 random sets, and those sets reach all eight
  extents. `Admit` never added access in 3,000 random sets against a catalog.
- Task 1's list of red tests is what `main`'s package gives with task 1's changes and nothing
  else: exactly the eight tests it names.
- `Allows`, `Denies`, `On`, `Owned` allocate nothing.
- With the thirteen edited lines of "Before task 1", the whole suite of `main` passes on the
  prototype, except one unit test this plan changes (`TestExtent_String`, task 4); and the
  edited `blind_test.go` passes on `main`'s package too.
- The numbers of task 7.

The prototype is not a reference: write the code from the design and the tests. Its numbers are
given so that a bound you cannot meet is a finding and not a surprise.

## Vectors

The script is `.superpowers/apply_vectors_round3.py` (the directory is ignored by git; the
coordinator hands it over). It holds every new vector as Python data and no escape typed by hand:
an escape (a backslash, `u` and four hex digits) typed through a tool can arrive already decoded,
so the script builds its three from `chr(92)` and counts them before it writes.

```sh
shasum -a 256 .superpowers/apply_vectors_round3.py
3da62ad4008926231fc14d54f116f6eb5b3828f34533c7f779d98fc20e88dff6  .superpowers/apply_vectors_round3.py

python3 -I .superpowers/apply_vectors_round3.py
796df1d5ba380fe3b9c9f634cc3cb08f735c248fdb1d0fe2458d0b4c286538d2 120629
permission 55, grant 44, set 123, requirement 14, allows 94, resources 14, catalog 65, check 2, check_set 2, caps 38, admit 2, denies 21, coverage 37, denied 19

shasum -a 256 permissions/vectors.json
796df1d5ba380fe3b9c9f634cc3cb08f735c248fdb1d0fe2458d0b4c286538d2  permissions/vectors.json
```

If the script's hash is not that one, stop and ask. It refuses any file but round 2's
(`23a00f41ae8ecd7933e7cbb220e4600c74f17bb7f2986124aea0e22ea8a815ce`), and run a second time it
changes nothing and says "already round 3". It sets `"version"` to 2, appends to `notes`, extends
ten groups and adds `denies`, `coverage` and `denied`. Every vector it adds is listed in the
appendix of this plan, as a record of what the file holds; the appendix does not give the order of
the keys inside a vector, so the script, not the appendix, is what makes the file, and the hash is
what says it is the right one. Task 9 checks the hash again.

## Before task 1: the coordinator's edit of `blind_test.go`

A blind test is edited only when it contradicts the design. Rounds 1 and 2 used `own` as the name
of an ordinary list with resources, which round 3 reserves (design, "Scopes"), and tested that
`Extent(3)` and `Extent(4)` print as "none", which are now `ExtentOwn` and `ExtentSomeOrOwn`. The
edit keeps every case and changes only the word: **thirteen lines**, the same on `main`'s code and
on round 3's, so it is committed before the build starts. Line numbers are those of `6391780`.

| Line | Test | Change |
|---|---|---|
| 366 | `TestBlindNewGrantValid` | `"atta:agents.edit.own"` becomes `"atta:agents.edit.picked"` |
| 490 | `TestBlindNewSet` | the same |
| 1042, 1055 | `TestBlindAllowsMonotone` | the same, in the grant and in the requirement |
| 1183 | `TestBlindSetCoverage` | `"atta:agents.view.own"` becomes `"atta:agents.view.picked"` |
| 1490 | `TestBlindCatalogCheck` | `atta:agents.edit.own` becomes `atta:agents.edit.picked`, both times |
| 1508 | `TestBlindCatalogCheck` | the same, once |
| 1539 | `TestBlindCatalogCheckSet` | `"atta:jobs.retry.own"` becomes `"atta:jobs.retry.picked"` |
| 1598 | `blindR2Limited` | `"atta:agents.edit.own"` becomes `"atta:agents.edit.picked"` |
| 1683 | `TestBlindRound2ExtentString` | `3: "none", 4: "none"` becomes `8: "none", 9: "none"` |
| 1718, 1736 | `TestBlindRound2CoverageStates` | `"atta:agents.edit.own"` becomes `"atta:agents.edit.picked"` (the helper's text, and the text asked of the case "own scope on its own") |
| 2197 | `TestBlindRound2NewSetMergeCap` | the same |

Afterwards `grep -c 'picked' tests/units/permissions/blind_test.go` gives 12 (thirteen
occurrences on twelve lines) and `git diff --stat` shows 13 lines changed. The other places where
the blind tests say `own` stay, because they are still true: `all` covers `own` (lines 1007, 1216,
1734), a `selected` grant does not answer an `own` requirement (1018), `Coverage` of `…own` over
lists alone is none (1192), an `own` requirement allocates nothing (1104), and `"own"` as a word
written into a copy of a catalog's scopes (1272, 1274).

The commit says why: "the blind tests name their second list picked: round 3 reserves own as a
scope word, and Extent 3 and 4 are now extents (design of 2026-12-04)".

## Task 1: the vectors and their plumbing

**Files:** `permissions/vectors.json` (the script), `tests/units/permissions/vectors_test.go`,
`vectors_set_test.go`, `vectors_catalog_test.go`. No file of `permissions/` but the vectors.

1. Run the script and check the three hashes of "Vectors".
2. `loadVectors` wants version 2. The `vector` struct gains `Owned bool` (`owned`), `Denied bool`
   (`denied`), `Extent string` (`extent`) and `Except []string` (`except`); the group is still
   decoded with `DisallowUnknownFields`.
3. `capsDocument` gets the nine kinds the `notes` text defines (appendix, "caps"), written like
   the existing ones, without whitespace and with one comma between elements:
   `denied_resources`, `merged_denied_resources`, `grant_and_denial`, `grants_and_denials`,
   `repeated_denials`, `denied_scopes`, `own_denied_resources`, `resources_scope_own`,
   `denied_resources_bad_deny`. The `kinds` map of `TestVectors_EveryGroupHasARunner` names them.
4. Do **not** write the runners of `denies`, `coverage` and `denied` yet, nor pass `owned` to
   `Allows`: their API does not exist. Tasks 3 and 4 do.

**Red after this task, and why** (exactly these eight; the designer ran it):
`TestVectors_EveryGroupHasARunner` (no runner for `coverage`, `denied` and `denies`); `TestVectors_Grant`, `TestVectors_Set`, `TestVectors_CapsSet` (the key `deny`, and
`own` with resources); `TestVectors_Allows`, `TestVectors_Check`, `TestVectors_CheckSet`,
`TestVectors_Admit` (their sets hold `deny`). `TestVectors_Permission`, `_Requirement`,
`_Resources`, `_Catalog` and `_CapsCatalog` are green: their new vectors hold on `main`'s code.

## Task 2: grants, denials and sets

**Files:** `permissions/permission.go`, `grant.go`, `set.go`, `json.go`, `faults.go`; tests in
`grant_test.go`, `set_test.go`, `json_test.go`, `memory_test.go`.

**API:**

```go
// NewDenial is NewGrant for a denial: a grant that takes access away. (Full comment: task 8.)
func NewDenial(permission string, resources ...string) (Grant, error)

// IsDenial says whether the grant is a denial.
func (g Grant) IsDenial() bool
```

**Rules** (design, "Scopes", "Grants, denials and sets", "JSON"):

- A scope's kind is its word. One unexported helper says it, and every file uses it instead of
  comparing with `"all"`: `kindNone` (no scope), `kindAll`, `kindOwn`, `kindList`.
- `NewGrant` and the JSON form: resources given on `kindNone`, `kindAll` **or `kindOwn`** are
  `Resources not allowed`. `kindList` is as today.
- `NewDenial` checks the text, then `kindOwn` is `Own cannot be denied` (new reason constant,
  `ErrInvalidGrant`, with `permission`), then the resources as `NewGrant`. One function builds
  both, as `buildGrant` does today.
- A `Set` keeps grants and denials apart: entries merge only with the same text **and** the same
  kind. The merge rule, the cap after merging, the `grant` index of the entry that crossed and the
  bookkeeping of which lists a build owns are today's, applied to each. A grant and a denial of
  one text are both kept.
- `Set.Len()` is the number of entries, grants and denials. `Set.Grants()` returns both in
  canonical order: by permission text, bytewise, and for one text the grant before the denial.
- JSON: the key `deny`, compared after unescaping like the other keys, at most once, with the
  literal `true` or `false` as its value and nothing else (anything else is `Malformed JSON`).
  `false` is the same as no key. `MarshalJSON` writes the canonical order above, an object's keys
  as `permission`, `resources`, `deny`, and `deny` only as `true`; a denial is always an object.
- `Catalog.CheckSet`, `Catalog.Admit`, `Set.Coverage`, `Allows` and `Can` still compile and still
  read the grants only. Tasks 3 to 5 make them right.

**Tests first:**

- `grant_test.go`: `TestNewGrant_Own` (`atta:agents.edit.own` without resources is valid; with
  one, `Resources not allowed`; `atta:agents.edit.owned` is a list and needs resources);
  `TestNewDenial_Valid` (no scope; scope `all`; a list with resources sorted and unique;
  `IsDenial` true, and false for every `NewGrant`); `TestNewDenial_Invalid`, a table in the order
  of the checks: a bad text is `ErrInvalidPermission`; `…own` is `Own cannot be denied` without
  resources **and with them**; a list without resources `No resources`; resources on no scope and
  on `all` `Resources not allowed`; a bad resource `Invalid resource` with `resourceIndex`; 1,025
  resources `Too many resources`. `TestGrant_ZeroValue` adds `IsDenial() == false`.
- `set_test.go`: `TestNewSet_KeepsAGrantAndADenialOfOneText` (`Len` 2, `Grants()` gives the grant
  then the denial); `TestNewSet_MergesDenialsWithDenialsOnly` (two denials of one list join their
  resources; the grant of the same text keeps its own); `TestNewSet_DenialsCountAsGrants` (1,024
  entries of which half are denials is valid, 1,025 is `Too many grants`);
  `TestNewSet_DenialMergeOverTheCapNamesTheLaterEntry`; `TestNewSet_OrderDoesNotMatter` (the same
  entries shuffled twenty times marshal to the same document);
  `TestNewSet_MergingNeverWritesToAGrant` gains a denial of the same list.
- `json_test.go`: `TestParseSet_Malformed` gains every bad `deny` of the appendix's `set` table
  (rows 6 to 26 and 30 to 37; rows 27 to 29 hold an escape and stay in the vectors);
  `TestParseSet_Accepts` gains `"deny":false` and the key order `deny`, `resources`, `permission`; `TestSet_MarshalJSON` gains the canonical
  form with denials; `TestSet_RoundTripIsAFixedPoint` and the property test of canonical JSON
  generate denials.
- `memory_test.go`: the two repeat tests gain a third document each, document A with every entry
  a denial; the bounds are the same.

**Green after this task:** `TestVectors_Grant`, `TestVectors_Set`, `TestVectors_CapsSet`.

## Task 3: requirements, ownership, `Allows` and `Denies`

**Files:** `permissions/requirement.go`, `set.go`; tests in `requirement_test.go`,
`property_test.go`, `fuzz_test.go`, `memory_test.go`, `vectors_requirement_test.go`.

**API:**

```go
// Owned returns a copy of the requirement that says whether the caller owns the resource it is
// on. (Full comment: task 8.)
func (r Requirement) Owned(owned bool) Requirement

// IsOwned is what Owned was last told; false until then.
func (r Requirement) IsOwned() bool

// Denies says whether the requirement is refused whatever the set grants: a denial covers it, or
// it is a requirement nothing can satisfy. (Full comment: task 8.)
func Denies(granted Set, required Requirement) bool
```

**Rules** (design, "Requirements, ownership and `Allows`"):

- A requirement of scope `own` needs a resource, like a list's: `NewRequirement`, `MustRequire`
  and `On` treat `kindOwn` and `kindList` alike. (They already do, since `own` was a list name;
  the code now says so by kind.)
- `Owned` on a requirement without a resource returns it unchanged. **`On` returns a requirement
  that is not owned**, whatever the receiver was.
- `Allows`: refused when a denial covers the requirement; otherwise allowed by `all`, by the list
  of the requirement's own scope holding the resource, or by `own` when the requirement is owned.
  The table of the design is the specification, with the rule that a requirement of scope `all` is
  refused by any denial of its permission.
- `Denies`: true exactly when no grant added to the set could make `Allows` true. That is the
  "denied by" column, **and** the two requirements nothing satisfies: the zero `Requirement`, and
  `kindOwn` or `kindList` without a resource. Both are true on any set, the empty one included,
  so a handler that ignored an error of `On` is refused by the veto.
- `Can` honours denials as `Allows` does.
- **The index.** A set with denials keeps, beside them, one map built once when the set is: from
  the text of a permission without a scope, or the `all` text of one with scopes, to what the set
  denies of it (the whole, or a sorted list of IDs without repeats). A permission denied under
  one list name shares that list; under several, the lists are counted, copied into one slice of
  their total, sorted and compacted, once per permission. A set without denials builds no index.
- **No allocation.** A `Requirement` keeps the texts `Allows` looks up: its own and, for
  `kindOwn` and `kindList`, the `all` and `own` texts of its permission. Build the two in one
  allocation (one string, sliced), so `NewRequirement` allocates once as it does today. `Allows`
  and `Denies` are at most four map lookups and two binary searches.

**Tests first:**

- `requirement_test.go`: `TestAllows_Rules` becomes the design's table, one row per cell, each
  owned and not owned; `TestAllows_DenialWins` (a denial of each of the three shapes against a
  grant of `all`, of the list, of `own` owned, and of all three together);
  `TestAllows_ADenialOfResourcesRefusesScopeAll`; `TestAllows_ADenialTouchesNothingElse` (another
  action, another service, the permission without a scope beside the denial of `…all` and the
  other way round); `TestDenies` (the table's first column; and true, on the empty set too, for
  the zero `Requirement` and for `MustRequire` of a resource scope that was given no resource);
  `TestRequirement_Owned` (`IsOwned`; unchanged without a resource; **`On` clears it**:
  `r.On("1")` then `.Owned(true)` then `.On("2")` is not owned and `Allows` refuses it on a set
  with only `own`); `TestSet_Can` gains denials; `TestAllows_DoesNotAllocate` gains a set with
  denials and `own`, requirements owned and not, `Denies`, and `On` followed by `Owned`.
- `property_test.go`: the vocabulary gains the scope `own` (a grant of it takes no resources).
  `randomGrant` still makes grants only, so the properties of `Coverage` and of the catalog, which
  tasks 4 and 5 rewrite, stay green until then; a new `randomEntry` makes a denial one time in
  three (never of `own`), and the properties of this task use it. `oracleAllows` is rewritten from
  the design's tables, still the slowest way and still from `Set.Grants()` alone, with an
  `oracleDenies` beside it; `TestProperty_AllowsMatchesTheTable` runs both, every requirement
  owned and not.
  `TestProperty_Monotone` becomes the design's properties 1 to 5 and 9 (grants only add, denials
  only take, a denial wins, grants minus denials, ownership only adds, order does not matter).
  Property 6 is a test of its own, `TestProperty_Round2IsTheRuleWithoutTheNewWords`, against a
  copy of round 2's oracle kept in the test file.
- `fuzz_test.go`: `FuzzAllows` gains a boolean `owned` and a boolean `deny` for its extra grant,
  and asserts the oracle and properties 1 to 5. Its check of `Coverage` in three states goes in
  this task (a parsed document can now hold a denial, which `Coverage` does not see until task 4)
  and comes back as property 7 in task 4. **The fifty seeds already under
  `testdata/fuzz/FuzzAllows/` have five values and the target now takes seven**, and Go fails the
  test on a seed with the wrong number ("wrong number of values in corpus entry: 5, want 7"), in
  plain `go test` too: add the two lines `bool(false)` to the end of each of the fifty, and to
  every `f.Add` of the target. Six new seeds under `testdata/fuzz/FuzzAllows/`
  (`round3-001` to `round3-006`), in the format of the files there: rows 1, 4, 23, 30, 37 and 48
  of the appendix's `allows` table, with `deny` false and an extra grant of `atta:jobs.retry`.
- `memory_test.go`: `TestParseSet_TheIndexOfDenialsFollowsTheDocument`: 1,024 denials
  `{"permission":"a:b.c.sN","resources":[…],"deny":true}`, N = 0..1023, each with the 100
  resources `r*1024+N` for r = 0..99 (865,701 bytes); it parses, and `allocated` is at most
  `24 * len(doc)` (the prototype: 19.1 times).
- `vectors_requirement_test.go`: `TestVectors_Allows` passes `v.Owned` through `Owned`;
  `TestVectors_Denies` runs the group and also checks that, where `denied` is true, `Allows` is
  false owned and not.

**Green after this task:** `TestVectors_Allows`, `TestVectors_Denies`.

## Task 4: `Coverage`

**Files:** `permissions/coverage.go`; tests in `coverage_test.go`, `property_test.go`,
`fuzz_test.go`, `vectors_requirement_test.go`, `example_test.go`.

**API** (the three existing constants keep their values; the comments are in task 8):

```go
const (
	ExtentNone            Extent = iota // nothing
	ExtentSome                          // the resources listed
	ExtentAll                           // every resource
	ExtentOwn                           // the resources the caller owns
	ExtentSomeOrOwn                     // listed, or owned
	ExtentOwnExcept                     // owned, except the ones denied
	ExtentSomeOrOwnExcept               // listed, or owned and not denied
	ExtentAllExcept                     // every resource except the ones denied
)

func (c Coverage) Except() []string
func (c Coverage) Covers(resource string, owned bool) bool

// Denied is what a set denies of one permission, whatever it grants: the answer of Set.Denied.
// Its zero value denies nothing.
type Denied struct{ /* unexported: the whole permission, or the sorted IDs */ }

func (s Set) Denied(permission string) Denied
func (d Denied) All() bool
func (d Denied) Resources() []string
func (d Denied) Covers(resource string) bool
```

`Extent.String()` is `none`, `some`, `all`, `own`, `some or own`, `own except`,
`some or own except`, `all except`; any other value is `none`.

**Rule:** the table of the design's "`Coverage`", row by row. `Resources()` is the listed IDs
without the denied ones, non-nil exactly for the three "some" extents; `Except()` is every ID the
set denies under any list name of the permission, non-nil exactly for the three "except" extents;
both are sorted and are new copies on every call. `Covers` allocates nothing.

**`Set.Denied`** (design, "Two requirements") reads the index of denials task 3 built. For a text
with a scope, whatever its word: `All()` when the set denies the permission's `all` text;
otherwise `Resources()` is the IDs it denies under any list name, a copy, nil when there are
none. For a text without a scope: `All()` is whether the set denies it. **For a text that is not a
permission, `All()` is true.** `Covers(r)` is `All()` or the list holding `r`, and allocates
nothing. It is in `coverage.go`.

**Tests first:**

- `coverage_test.go`: `TestSet_Coverage` gains one case per row of the design's table and the
  cases of the appendix's `coverage` table that differ in kind (the list the denials empty is
  none; a denial under another list name removes the ID from `Resources`; `…own` asked over lists
  alone is none; scope `all` wins over `own` and lists); `TestCoverage_ExceptIsACopy`;
  `TestCoverage_Covers` (each extent, a listed, a denied, an owned and a stranger's resource);
  `TestExtent_String` names the eight and expects `none` for `Extent(8)` and `Extent(255)` (today
  it expects `none` for `Extent(7)`, which is now `all except`).
- `property_test.go`: `TestProperty_CoverageAgreesWithAllows` becomes property 7, with `Covers`
  and with the handler's own reading of the table written out in the test (a `switch` over the
  eight extents); it fails unless the random sets reached all eight extents.
- `fuzz_test.go`: `FuzzAllows` asserts property 7, where round 2's three-state check was.
- `coverage_test.go`, for `Denied`: `TestSet_Denied` (a set that denies an ID and grants nothing;
  the join over two list names; the whole permission, alone and beside a denial of resources; a
  permission without a scope; another service and another action; grants only; an invalid text
  and the empty text are `All()`); `TestDenied_ZeroValue`; `TestDenied_ResourcesIsACopy`.
- `property_test.go`: property 8, `Denied` against `Denies` and against `Coverage.Except`.
- `vectors_requirement_test.go`: `TestVectors_Coverage` compares `Extent().String()` with
  `extent`, and `Resources()` and `Except()` with the two lists, an empty list in the vector
  meaning nil. `TestVectors_Denied` compares `All()` with `all` and `Resources()` with
  `resources`, the same way. `TestVectors_Resources` is unchanged and stays green.
- `example_test.go`: `ExampleSet_Coverage` is the `switch` over the eight extents, each case
  printing the filter it stands for, with `// Output:`.

**Green after this task:** `TestVectors_Coverage`, `TestVectors_Denied`,
`TestVectors_EveryGroupHasARunner`.

## Task 5: the catalog

**Files:** `permissions/catalog.go`; tests in `catalog_test.go`, `property_test.go`,
`example_test.go`.

**Rules** (design, "Catalog"):

- `Check` holds a denial to the rules of the grant of the same text, with one exception: a denial
  of scope `all` on a permission declared **with** scopes is accepted whether or not `all` is one
  of them. On a permission declared without scopes it is `Scope not allowed`, as the grant is.
- `CheckSet` walks grants and denials of the catalog's service in canonical order and returns the
  first failure.
- `Admit` keeps every denial of the catalog's service and never lists one in `refused`; grants are
  admitted or refused as today; entries of other services are in neither result. The admitted
  set has its index of denials.
- A catalog has no key for denials: `deny` in a catalog document stays `Malformed JSON`.

**Tests first:**

- `catalog_test.go`: `TestCatalog_Check_Denials` (the cases of the appendix's `check` table);
  `TestCatalog_CheckSet` gains a refused denial that comes first and one that comes second in
  canonical order; `TestCatalog_Admit_KeepsEveryDenial` (declared, undeclared, an unknown name;
  none is in `refused`; `Denies` of the admitted set equals the set's);
  `TestCatalog_Admit_OtherServicesDenialsAreInNeither`; the zero catalog still refuses everything.
- `property_test.go`: the catalog's properties move to `randomEntry`.
  `TestProperty_AdmitAgreesWithCheckSet` becomes property 10 and the relation of the design: `CheckSet(s)` is the first entry `Check` refuses, in canonical order;
  `refused` is exactly the grants `Check` refuses; `admitted.Len() + len(refused)` is the number of
  entries of the catalog's service; `Allows(admitted, r)` implies `Allows(s, r)` for every
  requirement, owned and not; `Admit(admitted)` gives `admitted` back.
- `example_test.go`: `ExampleCatalog_Admit` gains a denial the catalog does not declare, which
  stays.

**Green after this task:** every `TestVectors_*` test, and `just check`.

## Task 6: printing

**Files:** `permissions/print.go`; tests in `print_test.go`.

The texts of the design's "Printing". The existing ones do not change by a byte; the new ones are:
`permissions.Set{grants: 3, denials: 1}` (only when the set holds a denial);
`permissions.Grant{deny atta:jobs.retry}`, `permissions.Grant{deny atta:agents.edit.selected,
resources: 2}`; `permissions.Requirement{atta:agents.edit.selected, on one resource, owned}`;
`permissions.Coverage{own}`, `{some or own, resources: 2}`, `{own except, except: 1}`,
`{some or own except, resources: 2, except: 1}`, `{all except, except: 3}`;
`permissions.Denied{none}`, `permissions.Denied{resources: 2}`, `permissions.Denied{all}`, with
`Format` and `LogValue` as the other four types have them.

**Tests first** (`print_test.go`): each new value built with the resource `zzmark77`, in a denial,
in an `Except` and in a `Denied`, through every verb, both `slog` handlers, a slice, a map, a pointer and an
exported field, as the existing tests do: exactly its text, never the ID.

## Task 7: the map of a build (ruling 4)

**Files:** `permissions/set.go`, `json.go`; tests in `memory_test.go`. After task 5, so that what
is measured is round 3's code.

**Rule** (design, "Performance"). `newBuild(size)` knows how many entries it will be given:

- `size <= presizeMax` (a constant, 128): the map of grants is made with room for `size`.
- otherwise: it is made without room; when it holds `firstRoom` (8) permissions it is rebuilt with
  room for `presizeMax`, and when it holds `presizeMax`, with room for `size`. `firstFull` and
  `growStep` go.
- The map of denials is made on the first denial, without room, and grows by itself.
- `newBuild` returns a `build` value, not a pointer, and the build does not escape: the prototype
  lost one allocation of 48 bytes per set when it did.

**Tests first** (`memory_test.go`, none parallel). Each measures its own baseline, so no figure
depends on the Go version:

- `TestNewSet_AnOrdinarySetGetsItsMapAtOnce`: for 10, 100 and 128 distinct grants without
  resources, `NewSet` allocates no more times than `make(map[string][]string, n)` does, and at
  most 64 bytes more. On `main` this fails (13 allocations against 4 for 100 grants); the
  prototype: 4 and 5,464 bytes for 100.
- `TestNewSet_ALongListFollowsItsDistinctPermissions`: 129 and 1,000 copies of one grant allocate
  no more times than 2 copies do, and at most 256 bytes more (the prototype: 2 allocations, 400
  bytes, all three).
- `TestNewSet_AShortListOfRepeatsWastesAtMostItsOwnRoom`: 128 copies of one grant allocate at
  most what `make(map[string][]string, 128)` does plus 64 bytes (the prototype: 10,968 bytes).
- `TestNewSet_RepeatsOfAGrantAllocateNothing` and the blind `TestBlindRound2MergeAllocations` stay
  as they are and stay green: they compare 2 copies with 1,000.

**The benchmark protocol.** Two sides, measured in one session with nothing else running on the
machine:

```sh
old=$(mktemp -d)                      # the code before 080a344, with main's benchmarks
git archive 080a344^ permissions | tar -x -C "$old"
git archive 6391780 fault tests/bench/permissions | tar -x -C "$old"
bench='BenchmarkParseSet|BenchmarkNewSet$'
for round in 1 2 3 4 5; do
  (cd "$old/tests/bench/permissions" && go test -run '^$' -bench "$bench" -benchmem -count 2 . >> "$old/old.txt")
  (cd tests/bench/permissions        && go test -run '^$' -bench "$bench" -benchmem -count 2 . >> "$old/new.txt")
done
```

Ten samples a side, alternated; take the median of each benchmark. `…_encoding_json_floor` is the
control: it does not touch the package, so its ratio between the sides is the machine's drift. If
it is outside 0.97 to 1.03 for either size, run again.

| Benchmark | The bound | The prototype (Apple M5) | `main` today |
|---|---|---|---|
| `ParseSet/10_grants` | B/op and allocs/op **equal** to the old side's; time at most 1.05 of it, after dividing by the control's ratio | 3,424 B, 37 allocs; 1.02 (control 0.99) | 3,776 B, 38; 1.08 |
| `ParseSet/100_grants` | the same | 31,320 B, 292 allocs; 0.98 (control 1.02) | 36,624 B, 301; 1.13 |
| `NewSet/1024_same` | 2 allocs/op, at most 448 B/op | 2 allocs, 400 B | 2, 400 B |
| `NewSet/1024_distinct` | at most 1.25 of the old side's time | 1.18 (15 allocs, 110,544 B) | 1.41 (19, 125,584 B) |
| `ParseSet/1024_repeats`, `NewSet/1024_merging` | no slower than `main` today by more than 5% | 0.92, 0.93 of the old side | 0.91, 0.91 |
| `Allows`, every case | 0 allocs/op | 6 to 17 ns | 5 to 16 ns |

Report the two files' medians in the commit message. A bound not met is reported with the numbers;
do not change `presizeMax` to meet it without an answer.

**Docs:** `NewSet`'s comment, second paragraph: "Merging costs no more than the entries
themselves: an entry that adds no resource allocates nothing, and a list grows by being copied
once into room for twice its length. A list of at most 128 entries, the ordinary set, gets its map
with room for all of them at once; a longer one starts small and is given room as it meets new
permissions, so a thousand copies of one grant allocate what two do. A Grant, and a Set that is
finished, are never written to."

## Task 8: the docs of a generic library, examples, benchmarks

**`permissions/doc.go`** is rewritten. The package comment has these sections, in this order, and
says these things; the wording is yours where a sentence is not quoted:

- First paragraph: "Package permissions is a permission rule that programs share: a grammar for a
  permission's text, a catalog of what a service understands, a set of grants and denials for a
  subject, and one pure function, Allows, that refuses by default. Three roles use it and the
  package does not care who plays them: a service declares a Catalog and asks Allows before it
  acts; an issuer assigns grants and checks them against the catalog; an enforcer loads a
  subject's set and passes it to Allows. The same rule, pinned by the vectors in vectors.json, is
  what another implementation in another language must answer." Then one sentence: the examples
  use the service name atta, which is only an example.
- "Permissions" (the grammar, as today) and the three scope kinds: all, own, and a list.
- "Grants, denials and sets": a grant; a denial and what each shape of it denies; "A denial always
  wins"; own cannot be denied and why in one sentence; a set merges grants with grants and denials
  with denials and keeps both.
- "Requirements and ownership": a requirement; `Owned`, with the three rules (of one resource, not
  saying is not owned, it only adds) and "What own means is the service's rule: created by the
  caller, assigned to them, or anything else, as long as it is the same rule in the check of one
  resource and in the query of a list."
- "Allows": the precedence in one paragraph (denied, then all, then listed or owned), what
  reaches past its text (all and own), "at most four map lookups and two binary searches, and no
  allocation". Then "Two requirements", with the five lines of code of the design, what `Denies`
  answers for a requirement nothing can satisfy, and `Set.Denied` for a list that joins two
  coverages.
- "Lists": `Coverage` and its eight extents as a table of extent and filter; why a handler
  branches on `Extent` with a default that answers nothing; `Covers`.
- "JSON": as today, with `deny`.
- "Catalogs": as today in the generic words, with own declared like any scope, denials held to
  the catalog by Check and kept by Admit.
- "Printing": as today.
- "Behind an HTTP edge": the three rules of the authenticator and the three of the handler
  (design), in the generic words: "tenant" where today's text says organization, "the issuer"
  where it says Com, "the enforcer" where it says Host. `httpserver` may be named as this
  repository's edge.
- "Faults" and "Usage": as today; the usage block is still copied from `Example()`, which gains
  two lines for a denial and two for `Owned`.

**Every other comment of `permissions/*.go`** follows: `Grant`, `NewGrant`, `NewDenial`, `Set`,
`NewSet`, `ParseSet`, `MarshalJSON`, `Requirement`, `Owned`, `Allows`, `Denies`, `Can`,
`Coverage` and each `Extent`, `Except`, `Covers`, `Denied` and `Set.Denied`, `Definition`, `Catalog`, `Check`, `CheckSet`,
`Refused`, `Admit`, the faults' block. The design is the source of each. Checks, all on
`go doc -all ./permissions` (run in `permissions/`):

```sh
go doc -all . | grep -n -w -E 'Com|Host|Atta|GodEye|G3deon|organization|organizations'   # nothing
go doc -all . | grep -n -i -E 'only grants|never denies|monotone|two map lookups|three states|limited'  # nothing
go doc -all . | grep -n 'the one grant that reaches past'   # nothing: own is the second
go doc -all . | grep -c -i 'denial'     # many
```

`serde` and Rust's `char::is_control` may be named where a rule exists because of them (they are
a library and a language, not consumers).

**`docs/ERRORS.md`, section `918`:** row `91802` gains the reason `Own cannot be denied` ("a
denial of the scope `own`"); the paragraph after the table says "A denial that `Catalog.Check`
refuses is `91806` with the reasons a grant gets; a bad value of the key `deny` is `Malformed
JSON`. A refusal by `Allows` is not a fault". The words Com, Host and GodEye leave the section
("another implementation" for GodEye).

**Examples** (`example_test.go`, each with `// Output:`): `ExampleNewDenial`,
`ExampleRequirement_Owned` (a set with `own`; the owner is allowed, a stranger is not),
`ExampleDenies` (the two-requirements rule), and the existing ones in the generic words.

**Benchmarks** (`tests/bench/permissions`): `BenchmarkAllows` gains `own_hit`, `own_miss`,
`denied_resource` and `denied_whole` on a set of 100 entries of which ten are denials;
`BenchmarkDenies` (hit, miss, a set without denials); `BenchmarkCoverage` gains `own` and
`all_except_10`; `BenchmarkDenied` (none, ten IDs, all); `BenchmarkParseSet` gains `100_grants_10_denials`. `go vet` and one run of each.

**The blind tester's header:** `go doc -all` of the package into
`.superpowers/blind/permissions.txt`.

## Task 9: final checks

`just check`; each of the four fuzz targets for 30 seconds
(`go test -run '^$' -fuzz FuzzAllows -fuzztime 30s`, and the other three); the hash of "Vectors";
the four `grep` checks of task 8; `go doc -all` into `.superpowers/blind/permissions.txt` once
more. On Windows, a clone that already exists keeps the CRLF copy of `vectors.json` (git does not
rewrite a file whose blob did not change, and `git status` stays clean): delete
`permissions/vectors.json` and `tests/units/permissions/testdata`, then `git checkout --` both,
before the hash check. A fresh clone is right. Then stop and report to the coordinator: the commits, the output of `just check`, the fuzz
runs, the benchmark medians of task 7, and anything this plan asked for that you could not do.

## After the build

1. A Fable review of the round's diff, for correctness and security, with this plan, the design
   and the analysis.
2. A blind round on what is new: an Opus tester that sees only the new `go doc -all`,
   `docs/ERRORS.md` and `docs/CONVENTIONS.md` writes `TestBlindRound3*` in `blind_test.go` (`own`
   and `Owned`, denials and their three shapes, `Denies`, `Set.Denied` and the two-requirements
   rule, the eight extents and `Covers`, `Check` and `Admit` with denials, the new printed texts, `deny` in JSON,
   the sentence about `NewSet`'s map); a fixer if needed, which may read everything.
3. Long fuzzing of the four targets on the linked laptop, from pushed commits only: it needs the
   founder's word to push the branch.
4. The coordinator updates `docs/superpowers/handoff/permissions.md`: the test counts; the
   README's row and `CLAUDE.md`'s row 21, which both say "no denials"; the paragraph for
   `CLAUDE.md`; the benchmark tables (`just bench-readme`) and the picture (`just progress`).
5. The tag: `permissions/v0.1.0` is the founder's to give, and the second implementation copies
   `vectors.json`, version 2, at it.

## Appendix: the vectors of round 3

Written by a script from the two files (round 2's and the script's result), never typed: this is
the record of what `.superpowers/apply_vectors_round3.py` adds, in the order it adds it. A
document is shown as the parser receives it. Row numbers are those of this appendix, counted from
the first vector the script adds to the group.

### `permission` (3)

| # | Text | Expected |
|---|---|---|
| 1 | `atta:agents.edit.own` | valid: service `atta`, name `agents.edit`, scope `own` |
| 2 | `own:own.own` | valid: service `own`, name `own.own`, scope none |
| 3 | `own:own.own.own` | valid: service `own`, name `own.own`, scope `own` |

### `grant` (23)

Each is run as a one-element set, so a failure is `grant` 0.

| # | Grant | Expected |
|---|---|---|
| 1 | `"atta:agents.edit.own"` | valid |
| 2 | `{"permission": "atta:agents.edit.own"}` | valid |
| 3 | `{"permission": "atta:agents.edit.own", "resources": ["1"]}` | `invalid_grant`, `Resources not allowed` |
| 4 | `{"permission": "atta:agents.edit.own", "resources": []}` | `invalid_grant`, `Resources not allowed` |
| 5 | `{"permission": "atta:agents.edit.owned", "resources": ["1"]}` | valid |
| 6 | `"atta:agents.edit.owned"` | `invalid_grant`, `No resources` |
| 7 | `{"permission": "atta:jobs.retry", "deny": true}` | valid |
| 8 | `{"permission": "atta:agents.edit.all", "deny": true}` | valid |
| 9 | `{"permission": "atta:agents.edit.selected", "resources": ["12", "7"], "deny": true}` | valid |
| 10 | `{"permission": "atta:jobs.retry", "deny": false}` | valid |
| 11 | `{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": false}` | valid |
| 12 | `{"permission": "atta:agents.edit.own", "deny": false}` | valid |
| 13 | `{"permission": "atta:agents.edit.own", "deny": true}` | `invalid_grant`, `Own cannot be denied` |
| 14 | `{"permission": "atta:agents.edit.own", "resources": ["1"], "deny": true}` | `invalid_grant`, `Own cannot be denied` |
| 15 | `{"permission": "atta:agents.edit.own", "resources": [], "deny": true}` | `invalid_grant`, `Own cannot be denied` |
| 16 | `{"permission": "atta:agents.edit.own", "resources": ["1"], "deny": false}` | `invalid_grant`, `Resources not allowed` |
| 17 | `{"permission": "atta:agents.edit.selected", "deny": true}` | `invalid_grant`, `No resources` |
| 18 | `{"permission": "atta:agents.edit.selected", "resources": [], "deny": true}` | `invalid_grant`, `No resources` |
| 19 | `{"permission": "atta:jobs.retry", "resources": ["1"], "deny": true}` | `invalid_grant`, `Resources not allowed` |
| 20 | `{"permission": "atta:agents.edit.all", "resources": ["1"], "deny": true}` | `invalid_grant`, `Resources not allowed` |
| 21 | `{"permission": "atta:agents.edit.selected", "resources": ["12", "*"], "deny": true}` | `invalid_grant`, `Invalid resource`, resourceIndex 1 |
| 22 | `{"permission": "atta:jobs.*", "deny": true}` | `invalid_permission`, `Invalid character` |
| 23 | `{"permission": "atta:own.*.own", "deny": true}` | `invalid_permission`, `Invalid character` |

### `set` (53)

| # | Document | Expected |
|---|---|---|
| 1 | `[{"permission":"atta:jobs.retry","deny":true}]` | valid; canonical `[{"permission":"atta:jobs.retry","deny":true}]` |
| 2 | `[{"deny":true,"resources":["7","12"],"permission":"atta:agents.edit.selected"}]` | valid; canonical `[{"permission":"atta:agents.edit.selected","resources":["12","7"],"deny":true}]` |
| 3 | `[{"permission":"atta:jobs.retry","deny":false}]` | valid; canonical `["atta:jobs.retry"]` |
| 4 | `[{"permission":"atta:agents.edit.selected","resources":["7"],"deny":false}]` | valid; canonical `[{"permission":"atta:agents.edit.selected","resources":["7"]}]` |
| 5 | ` [ { "permission" : "atta:jobs.retry" , "deny" : true } ] ` | valid; canonical `[{"permission":"atta:jobs.retry","deny":true}]` |
| 6 | `[{"permission":"atta:jobs.retry","deny":null}]` | `invalid_set`, `Malformed JSON` |
| 7 | `[{"permission":"atta:jobs.retry","deny":1}]` | `invalid_set`, `Malformed JSON` |
| 8 | `[{"permission":"atta:jobs.retry","deny":0}]` | `invalid_set`, `Malformed JSON` |
| 9 | `[{"permission":"atta:jobs.retry","deny":"true"}]` | `invalid_set`, `Malformed JSON` |
| 10 | `[{"permission":"atta:jobs.retry","deny":"false"}]` | `invalid_set`, `Malformed JSON` |
| 11 | `[{"permission":"atta:jobs.retry","deny":[true]}]` | `invalid_set`, `Malformed JSON` |
| 12 | `[{"permission":"atta:jobs.retry","deny":{}}]` | `invalid_set`, `Malformed JSON` |
| 13 | `[{"permission":"atta:jobs.retry","deny":True}]` | `invalid_set`, `Malformed JSON` |
| 14 | `[{"permission":"atta:jobs.retry","deny":TRUE}]` | `invalid_set`, `Malformed JSON` |
| 15 | `[{"permission":"atta:jobs.retry","deny":tru}]` | `invalid_set`, `Malformed JSON` |
| 16 | `[{"permission":"atta:jobs.retry","deny":truee}]` | `invalid_set`, `Malformed JSON` |
| 17 | `[{"permission":"atta:jobs.retry","deny":true1}]` | `invalid_set`, `Malformed JSON` |
| 18 | `[{"permission":"atta:jobs.retry","deny":falsetrue}]` | `invalid_set`, `Malformed JSON` |
| 19 | `[{"permission":"atta:jobs.retry","deny":}]` | `invalid_set`, `Malformed JSON` |
| 20 | `[{"permission":"atta:jobs.retry","deny"}]` | `invalid_set`, `Malformed JSON` |
| 21 | `[{"permission":"atta:jobs.retry","Deny":true}]` | `invalid_set`, `Malformed JSON` |
| 22 | `[{"permission":"atta:jobs.retry","DENY":true}]` | `invalid_set`, `Malformed JSON` |
| 23 | `[{"permission":"atta:jobs.retry","denied":true}]` | `invalid_set`, `Malformed JSON` |
| 24 | `[{"permission":"atta:jobs.retry","deny":true,"deny":true}]` | `invalid_set`, `Malformed JSON` |
| 25 | `[{"permission":"atta:jobs.retry","deny":true,"deny":false}]` | `invalid_set`, `Malformed JSON` |
| 26 | `[{"permission":"atta:jobs.retry","deny":false,"deny":false}]` | `invalid_set`, `Malformed JSON` |
| 27 | `[{"permission":"atta:jobs.retry","d\u0065ny":true}]` | valid; canonical `[{"permission":"atta:jobs.retry","deny":true}]` |
| 28 | `[{"permission":"atta:jobs.retry","deny":true,"d\u0065ny":true}]` | `invalid_set`, `Malformed JSON` |
| 29 | `[{"permission":"atta:jobs.retry","d\u0065ny":false,"deny":true}]` | `invalid_set`, `Malformed JSON` |
| 30 | `[{"deny":true}]` | `invalid_set`, `Malformed JSON` |
| 31 | `[{"deny":true,"resources":["1"]}]` | `invalid_set`, `Malformed JSON` |
| 32 | `[{"permission":"atta:jobs.retry","deny":true,"resources":null}]` | `invalid_set`, `Malformed JSON` |
| 33 | `[["atta:jobs.retry",null,true]]` | `invalid_set`, `Malformed JSON` |
| 34 | `[["atta:agents.edit.selected",["12"],true]]` | `invalid_set`, `Malformed JSON` |
| 35 | `[["atta:jobs.retry",true]]` | `invalid_set`, `Malformed JSON` |
| 36 | `[true]` | `invalid_set`, `Malformed JSON` |
| 37 | `[{"permission":true}]` | `invalid_set`, `Malformed JSON` |
| 38 | `["atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]` | valid; canonical `["atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]` |
| 39 | `[{"permission":"atta:jobs.retry","deny":true},"atta:jobs.retry"]` | valid; canonical `["atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]` |
| 40 | `[{"permission":"atta:a.b.selected","resources":["2"],"deny":true},{"permission":"atta:a.b.selected","resources":["1","2"],"deny":true},{"permission":"atta:a.b.selected","resources":["3","2"]}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["2","3"]},{"permission":"atta:a.b.selected","resources":["1","2"],"deny":true}]` |
| 41 | `[{"permission":"atta:a.b.all","deny":true},{"permission":"atta:a.b.all","deny":true},"atta:a.b.all"]` | valid; canonical `["atta:a.b.all",{"permission":"atta:a.b.all","deny":true}]` |
| 42 | `[{"permission":"b:x.y","deny":true},"c:x.y",{"permission":"a:x.y","deny":true},"b:x.y"]` | valid; canonical `[{"permission":"a:x.y","deny":true},"b:x.y",{"permission":"b:x.y","deny":true},"c:x.y"]` |
| 43 | `[{"permission":"atta:a.b","deny":false},"atta:a.b"]` | valid; canonical `["atta:a.b"]` |
| 44 | `[{"permission":"atta:a.b.selected","resources":["7"],"deny":true},{"permission":"atta:a.b.teams","resources":["7"],"deny":true}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["7"],"deny":true},{"permission":"atta:a.b.teams","resources":["7"],"deny":true}]` |
| 45 | `["atta:agents.edit.own","atta:agents.edit.own",{"permission":"atta:agents.edit.own"}]` | valid; canonical `["atta:agents.edit.own"]` |
| 46 | `["atta:agents.edit.own","atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["1"]}]` | valid; canonical `["atta:agents.edit.all","atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["1"]}]` |
| 47 | `["atta:jobs.retry",{"permission":"atta:agents.edit.own","resources":["1"]}]` | `invalid_grant`, `Resources not allowed`, grant 1 |
| 48 | `["atta:jobs.retry",{"permission":"atta:agents.edit.own","deny":true}]` | `invalid_grant`, `Own cannot be denied`, grant 1 |
| 49 | `[{"permission":"atta:agents.edit.own","deny":true},5]` | `invalid_set`, `Malformed JSON` |
| 50 | `[{"permission":"atta:a.*","deny":1}]` | `invalid_set`, `Malformed JSON` |
| 51 | `[{"permission":"atta:a.*","deny":true}]` | `invalid_permission`, `Invalid character`, grant 0 |
| 52 | `[{"permission":"atta:a.b.own","resources":["*"],"deny":true},"atta:a.*"]` | `invalid_grant`, `Own cannot be denied`, grant 0 |
| 53 | `[{"permission":"atta:a.b.selected","resources":["*"],"deny":true}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 |

### `requirement` (3)

| # | Permission | Resource | Expected |
|---|---|---|---|
| 1 | `atta:agents.edit.own` | `12` | valid |
| 2 | `atta:agents.edit.own` | none | `invalid_requirement`, `Scope needs a resource` |
| 3 | `atta:agents.edit.own` | `*` | `invalid_requirement`, `Invalid resource` |

### `allows` (58)

`owned` is what the owning service says of the resource; a dash is the field left out, which is false.

| # | Granted | Permission | Resource | Owned | Allowed |
|---|---|---|---|---|---|
| 1 | `["atta:agents.edit.own"]` | `atta:agents.edit.own` | `12` | yes | yes |
| 2 | `["atta:agents.edit.own"]` | `atta:agents.edit.own` | `12` | no | no |
| 3 | `["atta:agents.edit.own"]` | `atta:agents.edit.own` | `12` | - | no |
| 4 | `["atta:agents.edit.own"]` | `atta:agents.edit.selected` | `12` | yes | yes |
| 5 | `["atta:agents.edit.own"]` | `atta:agents.edit.selected` | `12` | no | no |
| 6 | `["atta:agents.edit.own"]` | `atta:agents.edit.teams` | `12` | yes | yes |
| 7 | `["atta:agents.edit.all"]` | `atta:agents.edit.own` | `12` | no | yes |
| 8 | `["atta:agents.edit.all"]` | `atta:agents.edit.own` | `12` | yes | yes |
| 9 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}, "atta:agents.edit.own"]` | `atta:agents.edit.selected` | `8` | yes | yes |
| 10 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}, "atta:agents.edit.own"]` | `atta:agents.edit.selected` | `8` | no | no |
| 11 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}, "atta:agents.edit.own"]` | `atta:agents.edit.selected` | `12` | no | yes |
| 12 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}]` | `atta:agents.edit.own` | `12` | yes | no |
| 13 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}]` | `atta:agents.edit.selected` | `8` | yes | no |
| 14 | `["atta:agents.read.own"]` | `atta:agents.edit.selected` | `12` | yes | no |
| 15 | `["godeye:agents.edit.own"]` | `atta:agents.edit.own` | `12` | yes | no |
| 16 | `["atta:agents.edit.own"]` | `atta:agents.edit` | none | - | no |
| 17 | `["atta:agents.edit.own"]` | `atta:agents.edit.all` | none | - | no |
| 18 | `["atta:agents.edit.own"]` | `atta:agents.edit.all` | none | yes | no |
| 19 | `["atta:agents.edit"]` | `atta:agents.edit.own` | `12` | yes | no |
| 20 | `["atta:jobs.retry"]` | `atta:jobs.retry` | none | yes | yes |
| 21 | `[{"permission": "atta:agents.edit.owned", "resources": ["12"]}]` | `atta:agents.edit.own` | `12` | yes | no |
| 22 | `["atta:agents.edit.own"]` | `atta:agents.edit.owned` | `12` | yes | yes |
| 23 | `["atta:jobs.retry", {"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.retry` | none | - | no |
| 24 | `[{"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.retry` | none | - | no |
| 25 | `[{"permission": "atta:jobs.retry", "deny": true}, "atta:jobs.cancel"]` | `atta:jobs.cancel` | none | - | yes |
| 26 | `[{"permission": "godeye:jobs.retry", "deny": true}, "atta:jobs.retry"]` | `atta:jobs.retry` | none | - | yes |
| 27 | `[{"permission": "atta:jobs.retry", "deny": false}]` | `atta:jobs.retry` | none | - | yes |
| 28 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.all` | none | - | no |
| 29 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 30 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.own` | `12` | yes | no |
| 31 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}, "atta:agents.edit.own", {"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.selected` | `12` | yes | no |
| 32 | `["atta:agents.edit", {"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit` | none | - | yes |
| 33 | `["atta:agents.edit.all", {"permission": "atta:agents.edit", "deny": true}]` | `atta:agents.edit.all` | none | - | yes |
| 34 | `["atta:agents.edit.all", {"permission": "atta:agents.edit", "deny": true}]` | `atta:agents.edit.selected` | `12` | - | yes |
| 35 | `["atta:agents.edit.all", {"permission": "godeye:agents.edit.all", "deny": true}]` | `atta:agents.edit.selected` | `12` | - | yes |
| 36 | `["atta:agents.edit.all", {"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.edit.selected` | `12` | - | yes |
| 37 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 38 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `7` | - | yes |
| 39 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.all` | none | - | no |
| 40 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.teams` | `12` | - | no |
| 41 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.own` | `12` | yes | no |
| 42 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.own` | `7` | no | yes |
| 43 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `012` | - | yes |
| 44 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["abc"], "deny": true}]` | `atta:agents.edit.selected` | `ABC` | - | yes |
| 45 | `[{"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}, {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 46 | `[{"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}, {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `7` | - | yes |
| 47 | `["atta:agents.edit.own", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.own` | `12` | yes | no |
| 48 | `["atta:agents.edit.own", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | yes | no |
| 49 | `["atta:agents.edit.own", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `7` | yes | yes |
| 50 | `[{"permission": "atta:agents.edit.teams", "resources": ["12"]}, {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.teams` | `12` | - | no |
| 51 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}, {"permission": "atta:agents.edit.teams", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 52 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}, {"permission": "atta:agents.edit.teams", "resources": ["7"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 53 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}, {"permission": "atta:agents.edit.teams", "resources": ["7"], "deny": true}]` | `atta:agents.edit.selected` | `7` | - | no |
| 54 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}, {"permission": "atta:agents.edit.teams", "resources": ["7"], "deny": true}]` | `atta:agents.edit.selected` | `8` | - | yes |
| 55 | `["atta:agents.edit.all", {"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | yes |
| 56 | `["atta:agents.edit.all", {"permission": "godeye:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | yes |
| 57 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | - | no |
| 58 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `7` | - | no |

### `denies` (21, a new group)

| # | Granted | Permission | Resource | Denied |
|---|---|---|---|---|
| 1 | `[]` | `atta:jobs.retry` | none | no |
| 2 | `["atta:jobs.cancel"]` | `atta:jobs.retry` | none | no |
| 3 | `[{"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.retry` | none | yes |
| 4 | `["atta:jobs.retry", {"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.retry` | none | yes |
| 5 | `[{"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.cancel` | none | no |
| 6 | `[{"permission": "atta:jobs.retry", "deny": true}]` | `godeye:jobs.retry` | none | no |
| 7 | `[{"permission": "atta:jobs.retry", "deny": true}]` | `atta:jobs.retry.all` | none | no |
| 8 | `[{"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.all` | none | yes |
| 9 | `[{"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.selected` | `12` | yes |
| 10 | `[{"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit.own` | `12` | yes |
| 11 | `[{"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.edit` | none | no |
| 12 | `[{"permission": "atta:agents.edit.all", "deny": true}]` | `atta:agents.read.selected` | `12` | no |
| 13 | `[{"permission": "atta:agents.edit", "deny": true}]` | `atta:agents.edit.selected` | `12` | no |
| 14 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `12` | yes |
| 15 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.selected` | `7` | no |
| 16 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.teams` | `12` | yes |
| 17 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.own` | `12` | yes |
| 18 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit.all` | none | yes |
| 19 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `atta:agents.edit` | none | no |
| 20 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["7"]}]` | `atta:agents.edit.selected` | `8` | no |
| 21 | `[{"permission": "atta:agents.edit.selected", "resources": ["12"]}]` | `atta:agents.edit.selected` | `12` | no |

### `coverage` (37, a new group)

| # | Granted | Permission | Extent | Resources | Except |
|---|---|---|---|---|---|
| 1 | `[]` | `atta:agents.read.selected` | none | - | - |
| 2 | `[{"permission": "atta:agents.read.selected", "resources": ["7", "12"]}]` | `atta:agents.read.selected` | some | `["12", "7"]` | - |
| 3 | `["atta:agents.read.all"]` | `atta:agents.read.selected` | all | - | - |
| 4 | `["atta:agents.read.own"]` | `atta:agents.read.selected` | own | - | - |
| 5 | `["atta:agents.read.own"]` | `atta:agents.read.own` | own | - | - |
| 6 | `["atta:agents.read.own"]` | `atta:agents.read.teams` | own | - | - |
| 7 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["7", "12"]}]` | `atta:agents.read.selected` | some or own | `["12", "7"]` | - |
| 8 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["7", "12"]}]` | `atta:agents.read.own` | own | - | - |
| 9 | `["atta:agents.read.own", {"permission": "atta:agents.read.teams", "resources": ["1"]}]` | `atta:agents.read.selected` | own | - | - |
| 10 | `[{"permission": "atta:agents.read.selected", "resources": ["1"]}]` | `atta:agents.read.own` | none | - | - |
| 11 | `["atta:agents.read.all", "atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1"]}]` | `atta:agents.read.selected` | all | - | - |
| 12 | `["atta:agents.read.all"]` | `atta:agents.read.own` | all | - | - |
| 13 | `["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.selected` | all except | - | `["12", "7"]` |
| 14 | `["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.teams` | all except | - | `["12", "7"]` |
| 15 | `["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.own` | all except | - | `["12", "7"]` |
| 16 | `["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true}, {"permission": "atta:agents.read.teams", "resources": ["7", "12", "1"], "deny": true}]` | `atta:agents.read.selected` | all except | - | `["1", "12", "7"]` |
| 17 | `["atta:agents.read.all", "atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1"]}, {"permission": "atta:agents.read.selected", "resources": ["1"], "deny": true}]` | `atta:agents.read.selected` | all except | - | `["1"]` |
| 18 | `["atta:agents.read.all", {"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.read.selected` | none | - | - |
| 19 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1"]}, {"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.read.selected` | none | - | - |
| 20 | `[{"permission": "atta:agents.read.selected", "resources": ["1", "2", "3"]}, {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.selected` | some | `["1", "3"]` | - |
| 21 | `[{"permission": "atta:agents.read.selected", "resources": ["1", "2", "3"]}, {"permission": "atta:agents.read.teams", "resources": ["2", "9"], "deny": true}]` | `atta:agents.read.selected` | some | `["1", "3"]` | - |
| 22 | `[{"permission": "atta:agents.read.selected", "resources": ["2"]}, {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.selected` | none | - | - |
| 23 | `[{"permission": "atta:agents.read.selected", "resources": ["1", "2"]}, {"permission": "atta:agents.read.selected", "resources": ["1", "2", "3"], "deny": true}]` | `atta:agents.read.selected` | none | - | - |
| 24 | `[{"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.selected` | none | - | - |
| 25 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.selected` | own except | - | `["2"]` |
| 26 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.own` | own except | - | `["2"]` |
| 27 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1", "2"]}, {"permission": "atta:agents.read.selected", "resources": ["9", "2"], "deny": true}]` | `atta:agents.read.selected` | some or own except | `["1"]` | `["2", "9"]` |
| 28 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["2"]}, {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.selected` | own except | - | `["2"]` |
| 29 | `["atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1", "2"]}, {"permission": "atta:agents.read.selected", "resources": ["2"], "deny": true}]` | `atta:agents.read.own` | own except | - | `["2"]` |
| 30 | `["atta:agents.read.all", {"permission": "atta:agents.read", "deny": true}]` | `atta:agents.read.selected` | all | - | - |
| 31 | `["atta:agents.read.all", {"permission": "godeye:agents.read.all", "deny": true}]` | `atta:agents.read.selected` | all | - | - |
| 32 | `["atta:agents.read.all", {"permission": "atta:agents.edit.selected", "resources": ["1"], "deny": true}]` | `atta:agents.read.selected` | all | - | - |
| 33 | `["atta:agents.read.own"]` | `atta:agents.read.all` | none | - | - |
| 34 | `["atta:agents.read.own"]` | `atta:agents.read` | none | - | - |
| 35 | `["atta:agents.read.own"]` | `atta:agents.read.*` | none | - | - |
| 36 | `["godeye:agents.read.own"]` | `atta:agents.read.selected` | none | - | - |
| 37 | `["atta:agents.edit.own"]` | `atta:agents.read.selected` | none | - | - |

### `denied` (19, a new group)

| # | Granted | Permission | All | Resources |
|---|---|---|---|---|
| 1 | `[]` | `atta:agents.read.selected` | no | - |
| 2 | `[{"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.selected` | no | `["12", "7"]` |
| 3 | `[{"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.teams` | no | `["12", "7"]` |
| 4 | `[{"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.own` | no | `["12", "7"]` |
| 5 | `[{"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read.all` | no | `["12", "7"]` |
| 6 | `[{"permission": "atta:agents.read.selected", "resources": ["12", "7"], "deny": true}]` | `atta:agents.read` | no | - |
| 7 | `[{"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true}, {"permission": "atta:agents.read.teams", "resources": ["7", "12", "1"], "deny": true}]` | `atta:agents.read.selected` | no | `["1", "12", "7"]` |
| 8 | `[{"permission": "atta:agents.read.selected", "resources": ["1"]}, {"permission": "atta:agents.read.selected", "resources": ["1", "2"], "deny": true}]` | `atta:agents.read.selected` | no | `["1", "2"]` |
| 9 | `["atta:agents.read.all", {"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.read.selected` | yes | - |
| 10 | `[{"permission": "atta:agents.read.all", "deny": true}, {"permission": "atta:agents.read.selected", "resources": ["1"], "deny": true}]` | `atta:agents.read.selected` | yes | - |
| 11 | `[{"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.read.all` | yes | - |
| 12 | `[{"permission": "atta:agents.read.all", "deny": true}]` | `atta:agents.read` | no | - |
| 13 | `[{"permission": "atta:agents.read", "deny": true}]` | `atta:agents.read` | yes | - |
| 14 | `[{"permission": "atta:agents.read", "deny": true}]` | `atta:agents.read.selected` | no | - |
| 15 | `["atta:agents.read.all", "atta:agents.read.own", {"permission": "atta:agents.read.selected", "resources": ["1"]}]` | `atta:agents.read.selected` | no | - |
| 16 | `[{"permission": "godeye:agents.read.selected", "resources": ["1"], "deny": true}]` | `atta:agents.read.selected` | no | - |
| 17 | `[{"permission": "atta:agents.edit.selected", "resources": ["1"], "deny": true}]` | `atta:agents.read.selected` | no | - |
| 18 | `["atta:agents.read.all"]` | `atta:agents.read.*` | yes | - |
| 19 | `[]` | the empty text | yes | - |

### `catalog` (6)

| # | Document | Expected |
|---|---|---|
| 1 | `{"service": "atta", "permissions": [{"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "own", "selected"]}]}` | valid |
| 2 | `{"service": "atta", "permissions": [{"name": "agents.edit", "description": "Edit an agent", "scopes": ["own"]}]}` | valid |
| 3 | `{"service": "own", "permissions": [{"name": "own.own", "description": "x", "scopes": ["own"]}]}` | valid |
| 4 | `{"service": "atta", "permissions": [{"name": "agents.edit", "description": "x", "scopes": ["own", "own"]}]}` | `invalid_catalog`, `Repeated scope`, field scopes, index 0 |
| 5 | `{"service": "atta", "permissions": [{"name": "a.b", "description": "x", "deny": true}]}` | `invalid_catalog`, `Malformed JSON` |
| 6 | `{"service": "atta", "deny": true, "permissions": [{"name": "a.b", "description": "x"}]}` | `invalid_catalog`, `Malformed JSON` |

### `check`, `check_set` and `admit`: one catalog

The three new entries share this catalog:

```json
{
 "service": "atta",
 "permissions": [
  {
   "name": "jobs.retry",
   "description": "Retry a failed job"
  },
  {
   "name": "agents.edit",
   "description": "Edit an agent",
   "scopes": [
    "all",
    "own",
    "selected"
   ]
  },
  {
   "name": "agents.read",
   "description": "Read agents",
   "scopes": [
    "selected"
   ]
  },
  {
   "name": "agents.view",
   "description": "View agents",
   "scopes": [
    "own"
   ]
  }
 ]
}
```

`check` (20 cases):

| # | Grant | Expected |
|---|---|---|
| 1 | `"atta:agents.edit.own"` | valid |
| 2 | `"atta:agents.view.own"` | valid |
| 3 | `"atta:agents.read.own"` | `not_in_catalog`, `Scope not admitted` |
| 4 | `"atta:jobs.retry.own"` | `not_in_catalog`, `Scope not allowed` |
| 5 | `"atta:agents.view.all"` | `not_in_catalog`, `Scope not admitted` |
| 6 | `{"permission": "atta:agents.view.selected", "resources": ["1"]}` | `not_in_catalog`, `Scope not admitted` |
| 7 | `{"permission": "atta:jobs.retry", "deny": true}` | valid |
| 8 | `{"permission": "atta:agents.edit.all", "deny": true}` | valid |
| 9 | `{"permission": "atta:agents.read.all", "deny": true}` | valid |
| 10 | `{"permission": "atta:agents.view.all", "deny": true}` | valid |
| 11 | `{"permission": "atta:agents.edit.selected", "resources": ["1"], "deny": true}` | valid |
| 12 | `{"permission": "atta:agents.read.selected", "resources": ["1"], "deny": true}` | valid |
| 13 | `{"permission": "atta:agents.view.selected", "resources": ["1"], "deny": true}` | `not_in_catalog`, `Scope not admitted` |
| 14 | `{"permission": "atta:agents.edit.teams", "resources": ["1"], "deny": true}` | `not_in_catalog`, `Scope not admitted` |
| 15 | `{"permission": "atta:jobs.retry.all", "deny": true}` | `not_in_catalog`, `Scope not allowed` |
| 16 | `{"permission": "atta:jobs.retry.selected", "resources": ["1"], "deny": true}` | `not_in_catalog`, `Scope not allowed` |
| 17 | `{"permission": "atta:agents.edit", "deny": true}` | `not_in_catalog`, `Scope required` |
| 18 | `{"permission": "atta:jobs.cancel", "deny": true}` | `not_in_catalog`, `Unknown permission` |
| 19 | `{"permission": "atta:zzz.y.all", "deny": true}` | `not_in_catalog`, `Unknown permission` |
| 20 | `{"permission": "godeye:jobs.retry", "deny": true}` | `not_in_catalog`, `Other service` |

`check_set` (5 cases):

| # | Granted | Expected |
|---|---|---|
| 1 | `["atta:agents.edit.own", {"permission": "atta:agents.read.all", "deny": true}, {"permission": "atta:jobs.retry", "deny": true}, {"permission": "godeye:x.y.all", "deny": true}]` | valid |
| 2 | `["atta:agents.edit.all", {"permission": "atta:agents.edit.teams", "resources": ["1"], "deny": true}]` | `not_in_catalog`, `Scope not admitted`, permission `atta:agents.edit.teams` |
| 3 | `[{"permission": "atta:agents.read.all", "deny": true}, "atta:agents.read.all"]` | `not_in_catalog`, `Scope not admitted`, permission `atta:agents.read.all` |
| 4 | `[{"permission": "godeye:x.y.all", "deny": true}, {"permission": "atta:zzz.y", "deny": true}, "atta:agents.view.all"]` | `not_in_catalog`, `Scope not admitted`, permission `atta:agents.view.all` |
| 5 | `["atta:jobs.retry", {"permission": "atta:jobs.cancel", "deny": true}]` | `not_in_catalog`, `Unknown permission`, permission `atta:jobs.cancel` |

`admit` (6 cases):

| # | Granted | Admitted | Refused |
|---|---|---|---|
| 1 | `["atta:agents.edit.own", "atta:agents.read.own", "atta:agents.view.own"]` | `["atta:agents.edit.own","atta:agents.view.own"]` | `atta:agents.read.own` Scope not admitted |
| 2 | `[{"permission": "atta:jobs.cancel", "deny": true}, {"permission": "atta:agents.edit.teams", "resources": ["1"], "deny": true}, {"permission": "atta:agents.view.selected", "resources": ["2"], "deny": true}, "atta:jobs.retry"]` | `[{"permission":"atta:agents.edit.teams","resources":["1"],"deny":true},{"permission":"atta:agents.view.selected","resources":["2"],"deny":true},{"permission":"atta:jobs.cancel","deny":true},"atta:jobs.retry"]` | none |
| 3 | `["atta:agents.read.all", {"permission": "atta:agents.read.all", "deny": true}]` | `[{"permission":"atta:agents.read.all","deny":true}]` | `atta:agents.read.all` Scope not admitted |
| 4 | `[{"permission": "godeye:agents.edit.all", "deny": true}, "atta:agents.edit.all", {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true}]` | `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]` | none |
| 5 | `[{"permission": "godeye:agents.edit.all", "deny": true}, "godeye:agents.edit.own"]` | `[]` | none |
| 6 | `["atta:jobs.retry.own", {"permission": "atta:jobs.retry", "deny": true}]` | `[{"permission":"atta:jobs.retry","deny":true}]` | `atta:jobs.retry.own` Scope not allowed |

### `caps` (13)

| # | Kind | With | Expected |
|---|---|---|---|
| 1 | `denied_resources` | count 1024 | valid |
| 2 | `denied_resources` | count 1025 | `invalid_grant`, `Too many resources`, grant 0 |
| 3 | `merged_denied_resources` | counts [512, 512] | valid |
| 4 | `merged_denied_resources` | counts [1024, 1] | `invalid_grant`, `Too many resources`, grant 1 |
| 5 | `grant_and_denial` | count 1024 | valid |
| 6 | `grants_and_denials` | count 1024 | valid |
| 7 | `grants_and_denials` | count 1025 | `invalid_set`, `Too many grants` |
| 8 | `repeated_denials` | count 1024 | valid; canonical `[{"permission":"atta:d.p","deny":true}]` |
| 9 | `repeated_denials` | count 1025 | `invalid_set`, `Too many grants` |
| 10 | `denied_scopes` | count 1024 | valid |
| 11 | `own_denied_resources` | count 1025 | `invalid_grant`, `Own cannot be denied`, grant 0 |
| 12 | `resources_scope_own` | count 1025 | `invalid_grant`, `Resources not allowed`, grant 0 |
| 13 | `denied_resources_bad_deny` | count 1025 | `invalid_set`, `Malformed JSON` |

### `notes`

Appended to the `notes` string of the file:

```
Round 3 (2026-12-04) is version 2: the scope 'own' takes no resources, a grant may be a denial
({"permission":...,"deny":true}), and a set that was valid in version 1 with resources under the
scope 'own' is now refused. In 'allows', 'owned' (absent is false) is what the owning service says
of the requirement's resource (Requirement.Owned in Go), and it changes nothing for a requirement
without a resource. 'denies' asks whether the set holds a denial that covers the requirement
(Denies in Go); wherever 'denied' is true, 'allows' of the same set and requirement is false.
'coverage' pins Set.Coverage in full: 'extent' is one of none, some, all, own, 'some or own', 'own
except', 'some or own except', 'all except' (Extent.String in Go); 'resources' is the listed IDs,
never one the set denies, and 'except' the denied IDs, both sorted bytewise and empty when the
extent has none; 'resources' (the group) stays as round 2 left it and holds only sets without own
or denials. 'denied' asks what the set denies of the permission of a text, whatever it grants
(Set.Denied in Go): 'all' true is the whole permission, and then 'resources' is empty; otherwise
'resources' is every ID the set denies under any list name of that permission, sorted bytewise; a
text that is not a permission gives 'all' true, so that a mistyped text never reads as nothing
denied. In 'check', a case's 'grant' may be a denial. In 'admit', the denials of the catalog's own
service are always in 'admitted' and never in 'refused'. The canonical form of a set sorts by
permission text and writes the grant before the denial of the same text; a denial is always an
object, its keys in the order permission, resources, deny, and 'deny' is never written as false.
New 'caps' kinds, written like the others: 'denied_resources' is one denial
{"permission":"atta:d.p.selected","resources":["0",...,"count-1"],"deny":true};
'merged_denied_resources' is 'merged_resources' with every grant a denial; 'grant_and_denial' is
two elements, the grant of 'resources' and the denial of 'denied_resources', each with count
resources; 'grants_and_denials' is count elements, element N the string "atta:d.pN" when N is even
and {"permission":"atta:d.pN","deny":true} when N is odd, N = 0..count-1; 'repeated_denials' is
count copies of {"permission":"atta:d.p","deny":true}; 'denied_scopes' is count denials
{"permission":"atta:d.p.sN","resources":["N"],"deny":true} for N = 0..count-1;
'own_denied_resources' is 'denied_resources' with the permission "atta:d.p.own";
'resources_scope_own' is 'resources_scope_all' with the permission "atta:d.p.own";
'denied_resources_bad_deny' is 'denied_resources' with the number 1 as the value of deny.
```
