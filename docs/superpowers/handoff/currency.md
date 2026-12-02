# currency: handoff

What the founder does after merging `feat/currency`. The branch touches none of the shared files
(`README.md`, `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`, `CLAUDE.md`, `justfile`) because
five packages were built on parallel branches; the text to paste is below, verbatim.

Design: `docs/superpowers/specs/2026-12-01-currency-design.md`. Plan:
`docs/superpowers/plans/2026-12-01-currency.md`.

## 1. README.md: a row in the packages table

Under the `ids` row, in the same format:

```markdown
| `currency` | ISO 4217 currencies as a database stores them: numeric code in the column, alphabetic code on the wire |
```

Also change the sentence at the end of README's "Install" section (`README.md`, line 352 on this
branch). It reads today:

```markdown
Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); the first fourteen are at `v0.1.0` today and `ids` gets its tag when it is merged.
```

With `currency` it should read:

```markdown
Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); the first fourteen are at `v0.1.0` today, and `ids` and `currency` get their tags when they are merged.
```

Other packages built in parallel may change the same sentence: when merging, join the lists (add
`currency` to whatever names the others add) instead of taking either side whole, and once a package
is tagged, count it in the "first N" and drop it from the list.

## 2. The progress picture

After merging, on a machine with cgo:

```sh
just progress
```

Commit `docs/progress.svg`.

## 3. The benchmark tables

After merging, with nothing else running on the machine:

```sh
just bench-readme
```

Commit `README.md` and `docs/bench/raw.txt`. The new module `tests/bench/currency` runs with the
others (go-money is fetched from the module cache, no server needed).

## 4. docs/ERRORS.md: the body of `### 903 currency`

Replace "To be filled." with this text:

```markdown
| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90301` | `ErrUnknownCurrency` | `InvalidArgument` | Unknown currency | `reason`: `Empty`, `Not three uppercase letters`, `Out of range`, `Not assigned`; `numericCode` (from `FromNumeric` only, the number given); never the text given |
| `90302` | `ErrInvalidValue` | `Internal` | The currency value is not a known currency | `numericCode` (`0` for the zero value) |
| `90303` | `ErrInvalidStored` | `Internal` | The stored currency is invalid | `reason`: `NULL`, `Not an integer`, `Out of range`, `Not assigned`, `Unsupported type`; `numericCode` (with `Out of range` and `Not assigned`); `type` (with `Unsupported type`, as `%T` gives it) |

`90301` keeps prima's number, kind and message, and reaches clients as it is. It comes from:

- `Parse` and `UnmarshalText`: `Empty`, `Not three uppercase letters`, `Not assigned`;
- `FromNumeric`: `Out of range` (below 1 or above 999), `Not assigned`.

`90302` is a program bug: encoding a zero or unassigned value. `90303` is a row the table does not
know. Both are of kind `Internal` and reach a client as `12`. Prima used `90301` for a bad row too;
splitting them keeps a corrupt row from being answered as the client's `400`.
```

## 5. justfile: two recipes

Add them after `bench-readme`'s helper or anywhere among the recipes, in the file's style:

```just
# The generator reads the table it replaces and refuses an update that leaves a numeric code
# unassigned, reassigns it or drops a constant; name such codes in allow ("ANG,CUC") only after reading why.
# Regenerate currency/table.go from the committed ISO 4217 lists (allow: codes the update may drop or reassign).
currency-table allow="":
    cd tools && go run ./cmd/currencytable -one currencytable/iso4217/list-one.xml -three currencytable/iso4217/list-three.xml -previous ../currency/table.go -out ../currency/table.go -allow "{{allow}}"

# Their path really spells "currrency". Afterwards run currency-table and check, and commit the XML
# and table.go together.
# Download SIX's ISO 4217 lists over the committed files, then run currency-table and check.
currency-download:
    curl -fsSL -o tools/currencytable/iso4217/list-one.xml https://www.six-group.com/dam/download/financial-information/data-center/iso-currrency/lists/list-one.xml
    curl -fsSL -o tools/currencytable/iso4217/list-three.xml https://www.six-group.com/dam/download/financial-information/data-center/iso-currrency/lists/list-three.xml
```

When an update adds, withdraws or reassigns codes, `just check` fails until the data tests follow
(a data update, not a contradiction of the design). After `just currency-table` and before
`just check`, update the counts in `tests/units/currency/table_test.go` and
`tests/units/tools/currencytable_test.go`, and the rows of `blindTable` in
`tests/units/currency/blind_test.go`, for each code added, withdrawn or reassigned. Also update the
two publication dates in `currencytable_test.go`'s `TestGenerate_Shape` and in `currency/doc.go` (a
test checks `doc.go` against the XML).

## 6. CLAUDE.md

**"State":** add one line, **once the tag of section 7 is made** (the line says it is tagged; if you
do not tag yet, paste it with "Built, not merged or tagged yet." instead, or "Merged, not tagged yet."):

```markdown
`currency` (20, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-currency-design.md`) is a `uint16` numeric code over a table generated from SIX's ISO 4217 lists one (2026-09-17) and three (2026-01-01), with faults of module `903`; go-money failed the gates. Merged; tagged `currency/v0.1.0`.
```

**The packages table:** replace row 20 with (the column lists candidates; the choice is in the State
line):

```markdown
| 20 | `currency` | ISO 4217 currencies as a database stores them (numeric code), from ISO's published lists | standard library, `Rhymond/go-money` |
```

**"Open, for the next session":** add the five items below until the founder rules on them (each
builds on its default; changing one changes only what it names):

```markdown
- `currency`, identity only or amounts too: built as (a), the currency's identity only in v0.1; an
  `Amount` type (`int64` minor units plus a `Currency`) comes in a second design, with the name and
  fault numbers `90304` onward kept free. Prima's code calls `Add`, `Split`, `Compare` on go-money's
  `*money.Money`, so programs need amounts. Alternatives: (b) identity and `Amount` now, (c) amounts
  in their own `money` module.
- `currency`, withdrawn currencies: built as (a), list one plus the 79 withdrawn currencies of list
  three whose numeric code no current currency uses, each `Withdrawn()`, every lookup accepts them
  (with the generator's `-previous` guard). Alternatives: (b) list one only, (c) `Parse` refuses
  withdrawn codes while `FromNumeric` and `Scan` accept them.
- `currency`, minor units of a withdrawn currency: built as (a), none (`0, false`), since list three
  gives none. Alternative: (b) the generator carries them over from the previous table when a code
  leaves list one (from the next update on; BGN is already gone).
- `currency`, case in `Parse`: built as (a), exactly three ASCII uppercase letters. Alternative: (b)
  lowercase accepted and folded (go-money accepts `"usd"`).
- `currency`, a numeric code ISO reassigned: built as (a), the current holder wins (532 is XCG, no
  longer ANG; the release notes name any such change). Alternative: (b) freeze it on its old holder,
  which contradicts ISO's list.
```

## 7. The tag

`currency/v0.1.0` after the merge. `fault` is already at v0.1.0 and `currency/go.mod` requires it
with no `replace`, so there is nothing to remove first. Then `go get
go.g3deon.com/pkgs/currency@v0.1.0` from an empty module is the check.

## The benchmark verdict

Measured 2026-12-01, `just bench currency`, three runs one after another, Apple M5 (darwin/arm64,
10 CPUs), Go 1.26.0, go-money v1.0.15 (the latest; nothing newer exists). The decision rule was
written before any number and not changed.

- **go-money fails both gates, so it is disqualified:**
  - `iso_list_one`: 42 lookups find nothing (21 list-one codes, among them BOV, CHE, CHW, COU, MXV,
    each missed by alphabetic and by numeric code), 3 or 4 answers disagree (XAG, XAU and XDR give 0 minor
    units where ISO says `N.A.`; 532 too when go-money's map returns ANG, not XCG), and it answers for GGP, IMP and JEP,
    which are in neither list.
  - `numeric_deterministic`: numeric code 532 varies (its map holds ANG and XCG, and iteration order
    decides: 2000 calls gave ANG 632 times and XCG 1368).
  - This package passes both, and answers 178 of 178 list-one codes by each form.
- **Timings** (median of `-count 5`), run 1: `NumericHit` pkgs 3.50 ns against go-money 606.8 ns;
  `AlphaHit` pkgs 2.98 ns against 12.79 ns; all 0 B, 0 allocs.
- **Scores** (geometric mean) and ratio pkgs ÷ go-money: run 1 3.231 / 88.10 = 0.0367; run 2 21.56 /
  93.50 = 0.2306 (the machine was probably busy; kept, since no reason to set it aside was written
  before its numbers were read); run 3 3.623 / 84.36 = 0.0430. The median ratio is **0.0430**, far
  below the limit of 1.10 (the rule of `snowflake`).
- **Verdict:** the standard library wins, by the gates and by the timings.
- **More candidates** (2026-12-01, at the founder's request; three more runs, one after another; the
  README's table labels them `currency/pkgs`, `currency/gomoney`, `currency/xtext` and
  `currency/cgo`, from the directories; the design's Results has the lines and tables):
  - `golang.org/x/text/currency` v0.44.0 fails `iso_list_one` by construction (it holds no numeric
    codes, so 186 lookups find nothing, 170 answers disagree, and 19 codes it answers are in neither
    list); its `NumericHit` measures a miss.
  - `cgo` (the same dense arrays held in C, one Go to C call per lookup, filled from the committed
    list) passes both gates, but is about six times slower than `go.g3deon.com/pkgs/currency`:
    median ratio **0.1665** (runs 0.1806, 0.1524, 0.1665; scores 3.094 / 2.693 / 2.606 against
    17.13 / 17.67 / 15.65). It also needs a C compiler.
  - go-money again, in this set of runs: median ratio **0.0279**.
  - Against `golang.org/x/text/currency`, ratio 0.4317, although it is disqualified.
  - **Memory:** heap at start, against a baseline binary with no library: this package and x/text
    about 0 (within a noise of about 5 KiB), cgo +9.6 KiB (its 43,152 bytes of C arrays are outside
    Go's heap), go-money **+39,224 bytes and 977 objects** (its map is built at initialization).
    Binary size, `-s -w`, one lookup of each kind, against 1,454,626 bytes for a program with none:
    `go.g3deon.com/pkgs/currency` +408,464 (of which 306,672 is `fault` with `fmt`, `reflect` and
    `log/slog`, linked by every G3deon program; the package adds 101,792: its tables `infos` 40,000
    and `byAlpha` 35,152 bytes, and 26,640 of code, names and metadata), go-money +85,136, x/text
    +421,712, cgo +7,952 (its arrays are `bss`). Hits allocate nothing in any of them.
  - Verdict by the same rule: the standard library wins.
- **The encodings** (findings, once, `-count 5`, idle machine not checked): `Scan(int64)` 2.30 ns,
  `UnmarshalText` 2.20 ns, both 0 allocs; `Value` 6.25 ns, 1 alloc (boxing an `int64`, exempt);
  `MarshalText` 9.67 ns, 1 alloc (a new slice, exempt); a JSON round trip of one field 235.0 ns,
  6 allocs.

## Open for the founder

The design's five questions; the build uses each default.

1. **Identity only, or amounts too.** Default **(a)**: identity only in v0.1; `Amount` comes in a
   second design added to this module.
2. **Withdrawn currencies.** Default **(a)**: list one plus the 79 withdrawn codes of list three
   whose numeric code no current currency uses; every lookup accepts them, `Withdrawn()` marks them.
3. **Minor units of a withdrawn currency.** Default **(a)**: none (`0, false`).
4. **Case in `Parse`.** Default **(a)**: exactly three ASCII uppercase letters.
5. **A numeric code ISO reassigned.** Default **(a)**: the current holder wins (532 is XCG).

## Blind round and final review

**Reviews.** An Opus reviewer read every task and a fresh one read the whole branch; a Sonnet agent
fixed each finding. No blocker was found at any stage.

| Stage | Findings | Resolved in |
|---|---|---|
| Task 1 (generator, table) | 1 important: the guard's numeric-code loop was untested. 5 minor: a control character in an ISO name could inject code into `table.go`; two refusals untested; a raw U+00A0 byte; `main` logic untested; test field names | `29b1002` |
| Task 2 (`Parse`, `FromNumeric`, accessors) | 1 important: `Parse`'s boundary bytes (`@`, `[`, `` ` ``, `z`) were untested, so three mutants that panic on client input survived. 2 minor: the no-leak test missed `Not assigned`; accessors copied the 40-byte row | `ca3c86f` (cases, `FuzzParse`, `FuzzFromNumeric`, mutants killed) |
| Task 3 (benchmark) | 3 minor: miss inputs not checked against the lists; go-money's `NumericHit` includes its 21 misses; wording | `7c9e126` |
| Task 4 (text, JSON, SQL) | 2 minor: the generic `parse`'s comment gave the wrong reason; the JSON `null` test started from zero | `6034ff3` |
| Final (whole branch) | 3 minor, all in documents: the design's file list; this handoff's State line and the README sentence | `c4f68d2` |
| Second final review | 4 minor: the handoff's recipe comments (`just --list` shows only the last line); `TestBlindNoAllocationOnHit`'s post-loop check failed a subtest run alone; the update procedure lacked a step for the data tests; row 20's Candidates column named a decision | the test in `8b2d75f`; the three document findings in `2732abe` |
| Third final review | 3 minor: the ISO publication dates in `doc.go` and in `TestGenerate_Shape` were not named by the update procedure, and `doc.go`'s had no test; "4 answers disagree" was 3 or 4 by the order of go-money's map; the second review's row named no commit for its document findings | the test in `2e4b651`; the documents in `b801963` |
| Fourth final review | 1 minor: the count of 52 top-level functions included the 3 examples | the commit that adds this row |

The final reviewer recomputed the table from the XML with an independent script (257 rows, 257
`byAlpha` entries), regenerated `table.go` byte for byte, confirmed 0 allocations on every hit path
under `-race`, and found the package's `init` does only the three `fault.Define`.

**Blind round.** An Opus tester that saw only `go doc -all` of `currency` and `fault`,
`docs/ERRORS.md` and `docs/CONVENTIONS.md` wrote `tests/units/currency/blind_test.go`: 23
`TestBlind*` and 3 `FuzzBlind*` functions, 426 cases with subtests and seeds. All passed on the
first run, so no fixer was needed. One gap it named: the documentation says which codes are funds
only through `IsFund`, so the blind tests cannot check that a valid non-fund code answers `false`
(the unit tests do, from the XML).

**Test counts** (2026-12-01, all passing under `-race`): `tests/units/currency` 52 top-level
functions (42 tests, 7 fuzz targets, 3 examples), 816 with subtests (426 of them blind); `tests/units/tools`'
`currencytable_test.go` 10 top-level, 67 with subtests.
