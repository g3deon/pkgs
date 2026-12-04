# currency: handoff

**Done (2026-12-04):** both rounds are merged to `main` and tagged `currency/v0.1.0` (at `ad41173`);
the `CLAUDE.md` "State" line of section 6 is pasted. The rest of this file is the record of the handoff.

What the founder does after merging `feat/currency-amount`. Round 1 (`feat/currency`) is already
merged to main as `449ed44` and is not tagged; this branch adds round 2 on top of it: the founder's
rulings of 2026-12-01 (an `Amount` now, lowercase accepted, compact tables, withdrawn codes included
with no minor units, 532 follows ISO), the compact tables (23,084 bytes of arrays against 75,152), the
`Amount` type with its JSON fast path, faults `90304`-`90306` and the renamed reason `Not three
letters`. The branch touches none of the shared files (`README.md`, `docs/progress.svg`,
`docs/bench/`, `docs/ERRORS.md`, `CLAUDE.md`, `justfile`) because other packages are built on
parallel branches; the text to paste is below, verbatim. As of `origin/main` at `745c722` (checked
2026-12-02 with `git fetch` and `git diff 449ed44 origin/main`), none of `currency`'s text has been pasted: `docs/ERRORS.md`
still says "To be filled." under `### 903 currency`, `justfile` has no `currency-` recipe, and
`CLAUDE.md` still has round 1's row 20 and no `currency` State line. Round 1's handoff was never
applied, so this document replaces it: paste only this one. `main` has moved since `449ed44` (the
`kvstore`, `messaging`, `notify` and `objectstore` handoffs changed README.md, docs/ERRORS.md,
docs/progress.svg, CLAUDE.md and justfile, not each of them every file), so paste by merging into what is there, not
by replacing a file.

Designs: `docs/superpowers/specs/2026-12-01-currency-design.md` (round 1) and
`docs/superpowers/specs/2026-12-01-currency-amount-design.md` (round 2, with its Results). Plans:
`docs/superpowers/plans/2026-12-01-currency.md` and `docs/superpowers/plans/2026-12-01-currency-amount.md`.

## 1. README.md: a row in the packages table

Under the last package row (`objectstore/s3` on `origin/main` at `745c722`, `ids` on this branch), in the same format:

```markdown
| `currency` | ISO 4217 currencies as a database stores them, and amounts in minor units: numeric code in the column, alphabetic code on the wire |
```

The sentence at the end of README's "Install" section is unchanged by round 2 and by the other
handoffs. It reads, on `origin/main` at `745c722` (line 362):

```markdown
Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); the first fourteen are at `v0.1.0` today and `ids` gets its tag when it is merged.
```

That count is already stale on `main`: as of `745c722`, origin holds 24 `v0.1.0` tags (the first
fourteen plus `kvstore`, `kvstore/redis`, `messaging`, `messaging/rabbitmq`, `notify`,
`notify/email`, `notify/whatsapp`, `objectstore`, `objectstore/local` and `objectstore/s3`), and
`ids` is still untagged. Recount the tags when pasting (`git ls-remote --tags origin`) rather than
copying a number; with `currency` added to the untagged list it reads, as of `745c722`:

```markdown
Versions are tagged per package (`fault/v0.1.0`, `httpserver/v0.1.0`); twenty-four are at `v0.1.0` today, and `ids` and `currency` get their tags when they are merged.
```

Other packages built in parallel may change the same sentence: when merging, join the lists (add
`currency` to whatever names the others add) instead of taking either side whole, and once a package
is tagged, count it in the "first N" and drop it from the list.

## 2. The progress picture

After merging, on a machine with cgo:

```sh
just progress
```

Commit `docs/progress.svg`. `currency` is one box with every test of `tests/units/currency` (129
top-level functions, 1,716 with subtests today; see "Test counts").

## 3. The benchmark tables

After merging, with nothing else running on the machine:

```sh
just bench-readme
```

Commit `README.md` and `docs/bench/raw.txt`. The module `tests/bench/currency` runs with the others
(go-money is fetched from the module cache, no server needed). Round 2 added to it the Amount
benchmarks, with the same names in `pkgs/` and `gomoney/` so `tools/benchtable` lines them up
(`AmountNew`, `AmountAdd`, `AmountSub`, `AmountCompare`, `AmountSplit3`, `AmountFormat`,
`AmountParse`, `AmountJSONRoundTrip`) and `TestAmountMemory`. The tables label our candidate from its
directory, `currency/pkgs`.

## 4. docs/ERRORS.md: the body of `### 903 currency`

Replace "To be filled." with this text:

```markdown
| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90301` | `ErrUnknownCurrency` | `InvalidArgument` | Unknown currency | `reason`: `Empty`, `Not three letters`, `Out of range`, `Not assigned`; `numericCode` (from `FromNumeric` only, the number given); never the text given |
| `90302` | `ErrInvalidValue` | `Internal` | The currency value is not a known currency | `numericCode` (`0` for the zero value) |
| `90303` | `ErrInvalidStored` | `Internal` | The stored currency is invalid | `reason`: `NULL`, `Not an integer`, `Out of range`, `Not assigned`, `Unsupported type`; `numericCode` (with `Out of range` and `Not assigned`); `type` (with `Unsupported type`, as `%T` gives it) |
| `90304` | `ErrCurrencyMismatch` | `InvalidArgument` | The amounts are in different currencies | `currency`, `otherCurrency` (alphabetic codes from the table, never text given) |
| `90305` | `ErrOverflow` | `InvalidArgument` | The amount is out of range | `operation`: `Add`, `Sub` |
| `90306` | `ErrInvalidAmount` | `InvalidArgument` | Invalid amount | `reason`: `Empty`, `Not a decimal number`, `Too many decimals`, `Out of range`, `No minor units` (from `ParseAmount`); `Missing amountMinor`, `Missing currency` (from `UnmarshalJSON`); `minorUnits` (with `Too many decimals`); never the text given |

`90301` keeps prima's number, kind and message, and reaches clients as it is. It comes from:

- `Parse` and `UnmarshalText` (and so a JSON `Currency`, a map key and a JSON `Amount`'s `currency`):
  `Empty`, `Not three letters`, `Not assigned`. `Parse` reads three ASCII letters in any case and
  folds them to uppercase;
- `FromNumeric`: `Out of range` (below 1 or above 999), `Not assigned`.

`90302` is a program bug, and comes from:

- encoding a zero or unassigned `Currency`;
- `NewAmount` and `ParseAmount` given an invalid `Currency`;
- `Add`, `Sub` and `Compare` with a zero `Amount` operand (a required amount nobody set);
- `MarshalJSON` of the zero `Amount`.

`90303` is a row the table does not know. Both are of kind `Internal` and reach a client as `12`.
Prima used `90301` for a bad row too; splitting them keeps a corrupt row from being answered as the
client's `400`.

`90304`, `90305` and `90306` reach clients as they are: the amounts usually come from a request
(a premium in USD for a total in DOP, minor units near 2^63, a decimal text). A use case that combines
stored amounts checks `SameCurrency` first, or wraps the fault in an `Internal` code of its own.
`UnmarshalJSON`'s type errors and unknown members are `encoding/json`'s own errors, returned as they
are, and `httpserver` answers them as `90102`.
```

## 5. justfile: two recipes

The generator's flags did not change in round 2 (`-one`, `-three`, `-previous`, `-out`, `-allow`:
`tools/currencytable/command.go` is untouched), and the recipes were checked against the new layout:
with `-previous ../currency/table.go` and the committed lists they write the committed `table.go` byte
for byte. Add them after `bench-readme`'s helper or anywhere among the recipes, in the file's style:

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

The guard reads each code and its numeric code from the `<CODE> Currency = <n>` constants, so it works
on round 1's flat `table.go` and on the compact one alike. The generator also refuses lists whose
codes use more than 255 distinct first-two-letter prefixes (today 193).

When an update adds, withdraws or reassigns codes, `just check` fails until the data tests follow
(a data update, not a contradiction of the design). After `just currency-table` and before
`just check`, update the counts in `tests/units/currency/table_test.go` and
`tests/units/tools/currencytable_test.go` (the constants, `len(infos)` and the prefix count among them),
and the rows of `blindTable` in `tests/units/currency/blind_test.go`, for each code added, withdrawn
or reassigned. Also update the two publication dates in `currencytable_test.go`'s `TestGenerate_Shape`
and in `currency/doc.go` (a test checks `doc.go` against the XML).

## 6. CLAUDE.md

**"State":** add one line (say "Merged; tagged `currency/v0.1.0`." instead of "Merged, not tagged
yet." once the tag of section 7 is made):

```markdown
`currency` (20, 2026-12-01; designs in `docs/superpowers/specs/2026-12-01-currency-design.md` and `2026-12-01-currency-amount-design.md`) is a `uint16` numeric code over a compact table (258 dense rows, a numeric index and a two-level alphabetic index: 23,084 bytes of arrays against 75,152 flat, accepted by the 1 ns rule) generated from SIX's ISO 4217 lists one (2026-09-17) and three (2026-01-01), `Parse` in any case, and an `Amount` (`int64` minor units and a `Currency`, checked arithmetic, `Split`, JSON `{"amountMinor","currency"}`), with faults `90301`-`90306`; go-money failed the gates. Merged, not tagged yet.
```

**The packages table:** replace row 20 with (the column lists candidates; the choice is in the State
line):

```markdown
| 20 | `currency` | ISO 4217 currencies as a database stores them (numeric code), from ISO's published lists, and amounts in minor units | standard library, `Rhymond/go-money` |
```

**"Decisions taken with the founder":** add this line:

```markdown
- **`currency`** (founder, 2026-12-01): an `Amount` lives in `currency`, before `v0.1.0`; `Parse` accepts lowercase, and the design also accepts mixed case (any three ASCII letters, folded to uppercase, no Unicode folding); withdrawn codes stay in the table, marked `Withdrawn()`, with no minor units; 532 is XCG, as ISO lists it; the tables are compacted to about 45 KB with no API change, but only if a hit costs under 1 ns more, and it did (layout (a), 23,084 bytes, medians +0.345 ns on `NumericHit` and +0.105 ns on `AlphaHit` over ten kept pairs).
```

**"Open, for the next session":** add the five items below until the founder rules on them (each
builds on its default; changing one changes only what it names):

```markdown
- `currency`, JSON member names: built as (a), `{"amountMinor":150025,"currency":"DOP"}`, the names
  prima's DTOs, events and G3deon's architecture guide (`events.md`) already use, so no prima client or
  consumer changes. Alternative: (b) `{"minor":150025,"currency":"DOP"}`, shorter, but every prima
  contract and event changes.
- `currency`, `amountMinor` above 2^53: built as (a), a JSON number over the whole `int64` range
  (prima's contract today; a JavaScript client loses precision only above 90,071,992,547,409.91 with
  two digits). Alternatives: (b) a JSON string, exact everywhere, every client changes; (c) a number,
  with `Amount` refusing |minor| above 2^53 - 1 everywhere, which narrows the type below `int64`.
- `currency`, `IsZero`: built as (a), no `IsZero` method, so `omitzero` leaves out only the zero
  `Amount` (no currency) and a DOP 0.00 tax is still written; "the amount is 0" is `Sign() == 0`, and
  a go-money `IsZero` call ported as it is fails to compile. A test pins it. Alternatives: (b)
  `IsZero` means `minor == 0`, as in go-money (then `omitzero` drops a DOP 0.00 field); (c) `IsZero`
  means "no currency", as in `time.Time`.
- `currency`, table layout: built as (a), dense rows and a two-level alphabetic index (23,084 bytes
  against 75,152), which passed the 1 ns rule. Alternatives: (b) the founder's sketch, dense rows and
  a flat alphabetic index (47,472 bytes, 46.4 KiB, above "about 45 KB"), the fallback if `AlphaHit` had
  failed; (c) (a) with 6-byte rows and one string for the names and one for the codes (14,312 bytes),
  not built, since 8.8 KB is not worth that code.
- `currency`, which operations: built as (a), `Add`, `Sub`, `Compare`, `Sign`, `SameCurrency` and
  `Split` (prima calls only `Add` once and `SameCurrency` twice; `Sub`, `Compare` and `Split` have no
  caller today). Alternatives: (b) also `Neg`, `Abs` and `Mul(n int64)`, checked for overflow; (c)
  without `Split` until a program needs it. Each of `Neg`, `Abs`, `Mul` and `Allocate` can be added
  later without breaking anything; a rate needs a rounding rule, and that is the domain's.
```

## 7. The tag

`currency/v0.1.0` after this branch merges (round 1 is merged and was not tagged). `fault` is already
at v0.1.0 and `currency/go.mod` requires it with no `replace`, so there is nothing to remove first.
Then `go get go.g3deon.com/pkgs/currency@v0.1.0` from an empty module is the check.

## The benchmark verdicts

All on an Apple M5 (darwin/arm64, 10 CPUs), Go 1.26.0, go-money v1.0.15 (the latest; nothing newer
exists), `golang.org/x/text/currency` v0.44.0 (the latest). Our candidate is
`go.g3deon.com/pkgs/currency`. The decision rules were written before any number and not changed.

### Round 1: the lookups, against go-money, x/text and cgo (2026-12-01)

These were measured on round 1's flat layout (`infos [1000]info` and `byAlpha [17576]uint16`, 75,152
bytes); the compact layout's lookups are in "Round 2" below.

- **go-money fails both gates, so it is disqualified:**
  - `iso_list_one`: 42 lookups find nothing (21 list-one codes, among them BOV, CHE, CHW, COU, MXV,
    each missed by alphabetic and by numeric code), 3 or 4 answers disagree (XAG, XAU and XDR give 0
    minor units where ISO says `N.A.`; 532 too when go-money's map returns ANG, not XCG), and it
    answers for GGP, IMP and JEP, which are in neither list.
  - `numeric_deterministic`: numeric code 532 varies (its map holds ANG and XCG, and iteration order
    decides: 2000 calls gave ANG 632 times and XCG 1368).
  - This package passes both, and answers 178 of 178 list-one codes by each form.
- **Timings** (median of `-count 5`), run 1: `NumericHit` 3.50 ns against go-money 606.8 ns;
  `AlphaHit` 2.98 ns against 12.79 ns; all 0 B, 0 allocs.
- **Scores** (geometric mean) and ratio `go.g3deon.com/pkgs/currency` ÷ go-money: run 1 3.231 / 88.10
  = 0.0367; run 2 21.56 / 93.50 = 0.2306 (the machine was probably busy; kept, since no reason to set
  it aside was written before its numbers were read); run 3 3.623 / 84.36 = 0.0430. The median ratio
  is **0.0430**, far below the limit of 1.10 (the rule of `snowflake`).
- **Verdict:** the standard library wins, by the gates and by the timings.
- **More candidates** (three more runs, one after another; the README's table labels them
  `currency/pkgs`, `currency/gomoney`, `currency/xtext` and `currency/cgo`, from the directories; the
  round 1 design's Results has the lines and tables):
  - `golang.org/x/text/currency` fails `iso_list_one` by construction (it holds no numeric codes, so
    186 lookups find nothing, 170 answers disagree, and 19 codes it answers are in neither list); its
    `NumericHit` measures a miss.
  - `cgo` (the same dense arrays held in C, one Go to C call per lookup, filled from the committed
    list) passes both gates, but is about six times slower than `go.g3deon.com/pkgs/currency`: median
    ratio **0.1665** (runs 0.1806, 0.1524, 0.1665; scores 3.094 / 2.693 / 2.606 against 17.13 / 17.67
    / 15.65). It also needs a C compiler.
  - go-money again, in this set of runs: median ratio **0.0279**.
  - Against `golang.org/x/text/currency`, ratio 0.4317, although it is disqualified.
  - **Memory:** heap at start, against a baseline binary with no library: this package and x/text
    about 0 (within a noise of about 5 KiB), cgo +9.6 KiB (its 43,152 bytes of C arrays are outside
    Go's heap), go-money **+39,224 bytes and 977 objects** (its map is built at initialization).
    Binary size, `-s -w`, one lookup of each kind, against 1,454,626 bytes for a program with none:
    `go.g3deon.com/pkgs/currency` +408,464 (of which 306,672 is `fault` with `fmt`, `reflect` and
    `log/slog`, linked by every G3deon program; the package added 101,792: its flat tables, 75,152
    bytes, and 26,640 of code, names and metadata), go-money +85,136, x/text +421,712, cgo +7,952
    (its arrays are `bss`). Hits allocate nothing in any of them.
  - Verdict by the same rule: the standard library wins.
- **The encodings** (findings, once, `-count 5`, idle machine not checked): `Scan(int64)` 2.30 ns,
  `UnmarshalText` 2.20 ns, both 0 allocs; `Value` 6.25 ns, 1 alloc (boxing an `int64`, exempt);
  `MarshalText` 9.67 ns, 1 alloc (a new slice, exempt); a JSON round trip of one `Currency` field
  235.0 ns, 6 allocs.

### Round 2: the compact-table rule (2026-12-01)

The rule, written before any number: the new layout is accepted only if the median over ten kept
pairs of (new - today) is below 1.00 ns for both `NumericHit` and `AlphaHit`, with `allocs/op` 0 in
every new run; "today" is `449ed44` copied outside the worktree and measured beside the new code, in
alternating order.

- **Pairs:** 15 were run and 5 set aside by `ps` before their numbers were read (pairs 1 to 3 for
  `password.test`, pairs 7 and 13 for `database.test`), so ten were kept (4, 5, 6, 8, 9, 10, 11, 12, 14,
  15). The machine was the founder's Mac with other sessions running; the design's Results has every
  pair and how the loop waited for a quiet moment.
- **Medians of the ten differences:** `NumericHit` **+0.345 ns** (about 2.6 ns today, 2.95 new, 13%
  slower: one more dependent load, `byNumeric`); `AlphaHit` **+0.105 ns** (about 2.33 today, 2.43
  new). Every new run made 0 allocations.
- **Verdict: passes.** Built: layout (a), `byNumeric [1000]uint16` (2,000 bytes), `infos [258]info`
  (10,320), `byPrefix [676]uint8` (676) and `byAlpha [194][26]uint16` (10,088): **23,084 bytes
  against 75,152**, so 31% of the old size and under the founder's 45 KB. The fallback to layout (b)
  (47,472 bytes) was not needed.

### Round 2: Amount against go-money (2026-12-01)

Findings, not scored: `Amount` lives in this package by the founder's ruling, so nothing was
chosen. One `just bench currency` run (`-count 5`) after the JSON fast path, and three runs of
`TestAmountMemory`; the machine was not idle (load average about 3.1, Discord and `coreaudiod` the
busiest processes, no `go`, `just` or `*.test` process seen, nothing set aside). Medians:

| Benchmark | `go.g3deon.com/pkgs/currency` | go-money | Like for like? |
|---|---|---|---|
| `AmountNew` | 1.64 ns, 0 B, 0 allocs | 16.13 ns, 16 B, 1 alloc | yes; go-money allocates |
| `AmountAdd` | 2.03 ns, 0 B, 0 allocs | 26.72 ns, 32 B, 2 allocs | yes |
| `AmountSub` | 1.94 ns, 0 B, 0 allocs | 26.82 ns, 32 B, 2 allocs | yes (`Subtract`) |
| `AmountCompare` | 1.86 ns, 0 B, 0 allocs | 1.65 ns, 0 B, 0 allocs | yes |
| `AmountSplit3` | 10.60 ns, 48 B, 1 alloc | 39.89 ns, 72 B, 4 allocs | yes |
| `AmountFormat` | 8.92 ns, 0 B, 0 allocs | 91.40 ns, 56 B, 5 allocs | no: `Display` adds the symbol and grouping |
| `AmountParse` | 6.01 ns, 0 B, 0 allocs | 23.80 ns, 16 B, 1 alloc | no: go-money has no text parser, and `NewFromFloat` goes through a float |
| `AmountJSONRoundTrip` | 496.2 ns, 376 B, 8 allocs | 938.0 ns, 1,017 B, 25 allocs | shape differs (`amountMinor` as `int64` against `amount` read through `float64`) |

- **Against go-money:** `AmountNew` 9.9 times faster, `AmountAdd` 13.2, `AmountSub` 13.8,
  `AmountSplit3` 3.8, `AmountJSONRoundTrip` 1.9 (8 allocations against 25). `AmountCompare` is the
  one row where go-money is faster, by 0.20 ns (1.86 against 1.65; the ranges do not touch), and
  ours also checks for the zero Amount. Both are under the 2 ns target.
- **The JSON fast path** (`f4964a3`): a first run, with only an `encoding/json` decoder inside
  `UnmarshalJSON`, gave a round trip of 940 ns, 1,369 B and 18 allocations, a tie with go-money's best
  of five (993 ns). `UnmarshalJSON` now reads the canonical body (`amountMinor` and `currency` only,
  case-sensitive, each once, an integer and a code `Parse` accepts) by hand in about 21 ns and 0
  allocations, and hands everything else, every refusal included, to the decoder, so `encoding/json`'s
  errors and field paths stay the contract (`httpserver` names the field from them). A refused
  currency builds its fault twice (14 allocations against 12), accepted.
- **Memory** (median of three runs): `amount_size` 16 bytes in both; a million amounts are 16.0 MB
  and a few objects in a `[]currency.Amount` against 24.0 MB and 1,000,025 objects in a
  `[]*money.Money`: 1.5 times the heap, and a million things for the collector to trace.
- **Targets** (findings, not gates): `Add` about 2 ns, met (2.03; on the line); `Sub`, met (1.94);
  `Compare`, met (1.86); `ParseAmount` and `AppendMajor` at most about 20 ns, met (6.01 and 8.92).
- **The lookups after the compact table and the lowercase mask** (finding, same run): `NumericHit`
  2.92 ns, `AlphaHit` 2.48 ns, both 0 allocs (the mask costs about 0.05 ns on `AlphaHit`);
  `NumericMiss` 77.41 ns (4 allocs), `AlphaMiss` 39.09 ns (2 allocs), which build a fault.

## Open for the founder

Round 2's five questions; the build uses each default (the design: "Open for the founder"). Round
1's five were ruled on 2026-12-01 and are recorded in section 6's decision line.

1. **JSON member names.** Default **(a)**: `{"amountMinor":150025,"currency":"DOP"}`, prima's names.
   Alternative: (b) `{"minor":...}`.
2. **`amountMinor` above 2^53.** Default **(a)**: a JSON number, the whole `int64` range.
   Alternatives: (b) a JSON string; (c) a number with `Amount` refusing |minor| above 2^53 - 1.
3. **`IsZero`.** Default **(a)**: none, so `omitzero` leaves out only the zero `Amount`.
   Alternatives: (b) `minor == 0`, as go-money; (c) "no currency", as `time.Time`.
4. **Table layout.** Default **(a)**: dense rows and a two-level alphabetic index, 23,084 bytes (built,
   passed the rule). Alternatives: (b) flat alphabetic index, 47,472 bytes; (c) 6-byte rows,
   14,312 bytes (not built).
5. **Which operations.** Default **(a)**: `Add`, `Sub`, `Compare`, `Sign`, `SameCurrency`, `Split`.
   Alternatives: (b) also `Neg`, `Abs`, `Mul`; (c) without `Split`.

## Blind round and final review

### Round 1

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
| Fourth final review | 1 minor: the count of 52 top-level functions included the 3 examples | `b41a86c` |

The final reviewer recomputed the table from the XML with an independent script (257 rows, 257
`byAlpha` entries), regenerated `table.go` byte for byte, confirmed 0 allocations on every hit path
under `-race`, and found the package's `init` does only the three `fault.Define`.

**Blind round (round 1).** An Opus tester that saw only `go doc -all` of `currency` and `fault`,
`docs/ERRORS.md` and `docs/CONVENTIONS.md` wrote `tests/units/currency/blind_test.go`: 23
`TestBlind*` and 3 `FuzzBlind*` functions, 426 cases with subtests and seeds (430 after `226de2a`
in round 2). All passed on the
first run, so no fixer was needed. One gap it named: the documentation says which codes are funds
only through `IsFund`, so the blind tests cannot check that a valid non-fund code answers `false`
(the unit tests do, from the XML).

### Round 2

Round 2 was built task by task (plan `2026-12-01-currency-amount.md`). The commits of each stage, grouped
by subject and order in `git log` (an approximate grouping, not a record the branch kept); the findings of each review, and who made each fix, are for the orchestrator to
record:

| Stage | Commits |
|---|---|
| Design and plan | `e6d645a`, `c45d5e5` |
| Task 1 (compact table) | `5183c6a`, `0f4b689` (the guard refuses a previous table with two constants on one numeric code) |
| Task 2 (the 1 ns rule) | `695da04`, `b21bbff` |
| Task 3 (lowercase) | `325e176`, `226de2a` |
| Task 4 (`Amount`) | `37ab1db`, `f30ce6a` |
| Task 5 (text and JSON) | `4da078c`, `1790251`, `214cad1`, `4843ccb` |
| Task 6 (benchmark) | `c167839`, `1d1c519`, `f7b93ff` |
| The JSON fast path, a finding of Task 6's first run (it changes `currency/amount_text.go` and its tests) | `f4964a3`, `52bbcfd` |
| Task 7 (examples, `doc.go`, this handoff) | `d2f3794`, `a6a6722` |
| Blind round (Amount) | `e3f36f2` (only the test file) |
| Final review (Opus) | 3 minor: `UnmarshalJSON`'s `null` check trimmed non-JSON whitespace, so a body with such whitespace around `null` was a no-op instead of refused (fixed in `2aae7ea`); this handoff's counts and blind round were stale after `e3f36f2` and `2aae7ea`; `main` had moved on (`745c722`), so its paste instructions were stale. The last two are fixed in the commit that adds this row |

**Blind round (Amount).** An Opus tester that saw only `go doc -all` of `currency` and `fault`,
`docs/ERRORS.md` and `docs/CONVENTIONS.md` wrote `tests/units/currency/blind_amount_test.go`
(`TestBlindAmt*`, `FuzzBlindAmt*`; prefix `blind`, fault module `399`): 48 functions (41 `TestBlindAmt*`
and 7 `FuzzBlindAmt*`), 481 cases with subtests and seeds. All passed on the first run, so no fixer was
needed, and only the test file changed (`e3f36f2`). Blind totals with round 1's 26 functions (430
cases): 74 functions, 911 cases.

Final review: a full Opus review of `449ed44..HEAD` (row above, fixed in `2aae7ea` and `56bcd90`),
then a closing Opus review that verified those fixes, every count and SHA in this handoff, the
903 text against `faults.go`, and a clean merge with `origin/main` at `745c722`. It found no code
defect and 4 minor wording issues in this handoff (the last README row is `objectstore/s3`; which
shared files each handoff touched; the stale tag count in README's Install sentence; 426 against
430 round-1 blind cases), all fixed in the commit that adds this paragraph. `just check` exits 0.

## Test counts

2026-12-02, after the blind round for `Amount` (`e3f36f2`) and `2aae7ea`, all passing under `-race`
(`go test -race -count=1 -json`; the plan's `=== RUN` count gives the same totals):

- `tests/units/currency`: **129 top-level functions** (102 tests, 21 fuzz targets, 6 examples),
  **1,716 with subtests** (911 of them in the 74 blind functions: round 1's 23 `TestBlind*` and 3
  `FuzzBlind*`, 430 cases, and round 2's 41 `TestBlindAmt*` and 7 `FuzzBlindAmt*`, 481 cases). Round 1
  had 52 and 816.
- `tests/units/tools`' `currencytable_test.go`: **12 top-level, 76 with subtests** (round 1: 10 and
  67).
- The examples are `Example`, `ExampleCurrency_Withdrawn`, `ExampleCurrency_Scan`, `ExampleAmount`,
  `ExampleParseAmount` and `ExampleNewAmount`; `doc.go`'s usage block is still a copy of `Example`,
  and its "Amounts" section carries `ExampleNewAmount`'s four lines.
