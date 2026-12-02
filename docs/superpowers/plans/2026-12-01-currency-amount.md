# currency, round 2: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Carry out the founder's rulings of 2026-12-01 on `go.g3deon.com/pkgs/currency`, before
`v0.1.0` is tagged:
- compact the tables, but only if a hit costs less than 1 ns more;
- let `Parse` accept lowercase and mixed case;
- add an `Amount` type (`int64` minor units plus a `Currency`) with checked arithmetic, `Split`,
  major-unit text and JSON, and faults `90304`–`90306`;
- record its cost against go-money.

**Architecture:**
- **Compact tables:** the generator writes a dense table of 258 rows (`infos`), a `[1000]uint16`
  index into it by numeric code (`byNumeric`), and a two-level alphabetic index (`byPrefix [676]uint8`
  into `byAlpha [194][26]uint16`). The `-previous` guard reads the `Currency` constants, which every
  layout declares.
- **Lowercase:** one byte mask in `parse`.
- **`Amount`:** a 16-byte value with unexported fields, in `currency/amount.go` (arithmetic) and
  `currency/amount_text.go` (text and JSON). There is no SQL type: a repository scans two columns
  and calls `NewAmount`.

**Tech Stack:** the Go 1.26 standard library, `go.g3deon.com/pkgs/fault` v0.1.0, and in the bench
module only, `github.com/Rhymond/go-money` v1.0.15.

**Spec:** `docs/superpowers/specs/2026-12-01-currency-amount-design.md` (round 2), which amends
`docs/superpowers/specs/2026-12-01-currency-design.md` (round 1). Read both first, with `CLAUDE.md`,
`docs/CONVENTIONS.md`, `docs/ERRORS.md` and `fault/doc.go`. Build the defaults of round 2's "Open for
the founder". Round 1's plan, `docs/superpowers/plans/2026-12-01-currency.md`, shows what exists and
how it was tested.

## Global Constraints

### Where you work
- **Working directory:** the worktree `/Users/eliasrosario/.t3/worktrees/pkgs/feat-currency-00c09ee17b8eeea4`,
  branch `feat/currency-amount`. Use absolute paths.
- **Never read, run or write in `/Users/eliasrosario/Dev/g3deon/pkgs`**, the founder's checkout,
  even where an older document says so.
- Never `git stash` (the stash is shared with other worktrees) and never make a second worktree.

### Modules
- Nothing new: `currency/go.mod` keeps `require go.g3deon.com/pkgs/fault v0.1.0` and **no
  `replace`**. The test and bench modules keep their `replace` lines. No `go.work`.

### Data
- **The committed XML is the only source of currency facts.** Never type a code, number, name or
  minor unit from memory. These were checked against `tools/currencytable/iso4217/*.xml` on
  2026-12-01: DOP 214 with 2 digits, USD 840 with 2, JPY 392 with 0, BHD 048 with 3, CLF 990 with 4
  (a fund), XAU 959 `N.A.`, XXX 999 `N.A.`, BGN 975 (withdrawn), `AAA` and numeric `1` unassigned.
  Grep the XML for any new literal first.
- Do not download new lists. The counts (178, 79, 257, 10, 13, 193 prefixes) belong to the committed
  files.

### Faults
- Exactly round 2's table:
  - `90304 ErrCurrencyMismatch InvalidArgument "The amounts are in different currencies"`, with
    pairs `currency` and `otherCurrency`;
  - `90305 ErrOverflow InvalidArgument "The amount is out of range"`, with pair `operation`
    (`Add`, `Sub`);
  - `90306 ErrInvalidAmount InvalidArgument "Invalid amount"`, with pair `reason` (`Empty`,
    `Not a decimal number`, `Too many decimals`, `Out of range`, `No minor units`,
    `Missing amountMinor`, `Missing currency`) and pair `minorUnits` (with `Too many decimals`).
- `90302 ErrInvalidValue` (pair `numericCode`) is reused for an invalid `Currency` given to
  `NewAmount` and `ParseAmount`, a zero operand of `Add`, `Sub` and `Compare`, and `MarshalJSON` of
  the zero Amount.
- `90301`'s reason `Not three uppercase letters` becomes `Not three letters` (Task 3).
- No pair ever holds text a caller gave. Never `fmt.Errorf` or `errors.New` for an error that leaves
  `currency`. Exception: `UnmarshalJSON` returns `encoding/json`'s own type and unknown-field
  errors as they are (round 2, "JSON").

### Shared files you must not edit
- Do not edit `README.md`, `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`, `CLAUDE.md`,
  `justfile`, `fault/`, or any other package module. Task 7 writes what the founder pastes into
  them in `docs/superpowers/handoff/currency.md`.
- **Lifted from round 1:** in `tools/currencytable/` and `tests/units/tools/currencytable_test.go`,
  you may change existing files (Task 1, and Task 2's fallback). Other files under `tools/` and
  `tests/units/tools/` stay as they are. `tests/units/tools/testdata/currencytable/` may get new
  fixtures.
- **Blind tests** (`tests/units/currency/blind_test.go`): edit only cases that the founder's
  lowercase ruling contradicts, as Task 3 lists them. A blind test that fails for any other reason
  is a bug in the code: stop and report.

### Commands
- `just check` from the worktree must exit 0 before every commit.
  `tests/units/password` has a timing test that can flake under load, unrelated to `currency`. If it
  alone fails, rerun it alone (`cd tests/units/password && go test -race -count=1 ./...`). Record
  that you did, and go on only if it passes.
- Do not run `just progress` or `just bench-readme`. `just bench currency` and the commands in Tasks
  2 and 6 are allowed, on a machine left otherwise idle.

### Git
- Commit only on `feat/currency-amount`. Never push, tag or merge.
- Never `git add` anything under `.superpowers/`. It is ignored, and it holds raw benchmark output.
- Commit messages are Conventional Commits and end with
  `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`.

### Style
- Faults are defined once in `faults.go`. Comments say why. Files are `snake_case.go`. No README.
- `doc.go`'s usage block is copied from `Example` in `tests/units/currency/example_test.go`
  (`docs/CONVENTIONS.md`). Change both in the same commit.
- Tests use standard `testing`, with no testify and no mocks:
  - only in `tests/`, `package currency_test`, public API only;
  - tables `tests`/`tt`/`give*`/`want*`, with a `name` field passed to `t.Run`;
  - `t.Parallel()` where nothing is shared, **except in `allocs_test.go`**;
  - faults checked with `fault.Is`, and the text checked with `err.Error()` where the plan gives it;
  - `-race` always.
- Apply `.claude/skills/golang-*` and the `g3deon-architecture` rules. Where they conflict, G3deon's
  rules win.
- Write tests first, and see them fail for the right reason before writing code.

## Review Focus

- **The 1 ns rule** (Task 2) was written in the design before any number. It is applied as written:
  ten interleaved pairs, the median of (new − today), sets aside only for reasons written before
  reading. Every run is recorded, and the fallback is followed.
- **The guard across layouts** (Task 1): regenerating from the committed XML with the round-1
  `table.go` as `-previous` passes, and an old-layout previous that loses a code is still refused.
- **No Unicode folding** (Task 3): `"K"` (Kelvin sign) and `"ſD"` are refused. `` ` ``,
  `{`, `@` and `[` at each position are refused. Every hit is still allocation-free.
- **Checked arithmetic** (Task 4): no wrapped result at `math.MaxInt64`/`math.MinInt64`. A fuzz test
  compares `Add` and `Sub` with `math/big`. `Split`'s parts always sum to the original, differ by at
  most 1, and put the remainder first.
- **The zero Amount** (Tasks 4 and 5): every row of round 2's "The zero Amount" table has a test.
- **No text in faults** (Task 5): `ParseAmount`'s refused text never appears in `err.Error()` or in
  a `slog` JSON line.
- **`omitzero`** (Task 5): a DOP 0.00 field with `omitzero` is written, and the zero Amount is left
  out.

---

### Task 1: The compact table (layout (a))

Round 2, "Compact tables". The API does not change, and `tests/units/currency` must pass unchanged.

**Files:**
- Modify: `tools/currencytable/render.go` (the four arrays), `tools/currencytable/read.go`
  (`readPrevious` builds code ↔ numeric code from the constants), `tools/currencytable/table.go`
  (refuse more than 255 prefixes).
- Modify: `tests/units/tools/currencytable_test.go`. `ctParse`, the counts and the shape checks read
  the new layout.
- Create: `tests/units/tools/testdata/currencytable/previous-flat.go.txt`, a small round-1-layout
  `table.go` (constants, `infos [1000]info`, `byAlpha [17576]uint16`), built from the existing guard
  fixtures.
- Modify: `currency/currency.go` (`info()`, `parse`, `FromNumeric`), `currency/encoding.go`
  (`fromStored`), and `currency/table.go` (regenerated, never edited by hand).

**Interfaces:**
- The generated file holds, in order:
  - the header line, `package currency`, and the two date constants, unchanged;
  - the constants, unchanged;
  - `var byNumeric = [1000]uint16{ <numeric>: <row>, // <CODE> ... }`, sorted by numeric code;
  - `var infos = [258]info{ <row>: {code: ..., name: ..., minor: ...}, // <numeric as decimal> ... }`.
    Rows run from 1 in numeric-code order. Row 0 is not written, so it is the empty row. The length
    is `len(rows)+1`, written as a number.
  - `var byPrefix = [676]uint8{ <(a-'A')*26+(b-'A')>: <block>, // <AB> ... }`. Blocks are numbered
    from 1 in prefix order.
  - `var byAlpha = [<blocks+1>][26]uint16{ <block>: {<c-'A'>: <numeric>, ...}, // <AB> ... }`. Block
    0 is not written, so it is all zeros.
- `info` and `Currency` are not generated, as today.
- `readPrevious(src)` returns `codes` (numeric → code) and `constants` (code → numeric). Both come
  from the `<CODE> Currency = <n>` constants, so it reads round 1's flat file and round 2's file
  alike. A file with no `Currency` constant is refused: "not a generated table".
- `Generate` refuses lists whose codes use more than 255 distinct first-two-letter prefixes, naming
  the count.

- [ ] **Step 1: Write the failing tests** in `tests/units/tools/currencytable_test.go`.
  - Rewrite `ctParse` to read `byNumeric`, `infos`, `byPrefix` and `byAlpha` with `go/parser`, never
    regexps. Rebuild a `[]ctRow` with `numeric` taken from `byNumeric`, so the existing tests keep
    their meaning.
  - `TestGenerate_CommittedListsCounts`: 257 constants, 178 current and 79 withdrawn, 10 funds,
    13 list-one rows with `minor: -1`, `len(infos) == 258`, 193 prefixes, and
    `len(byAlpha) == 194`.
  - `TestGenerate_Shape`:
    - rows are sorted by numeric code;
    - `byNumeric` maps each of the 257 numeric codes to a distinct row from 1 to 257;
    - every constant's numeric code points to a row with that constant's code;
    - `byPrefix` uses blocks 1 to 193, each exactly once;
    - for every row, `byAlpha[byPrefix[p]][c]` is its numeric code;
    - no other entry of `byAlpha` is set;
    - the dates are unchanged.
  - `TestGenerate_PreviousFlatLayout`:
    - `Generate` with `previous-flat.go.txt` and the same lists succeeds;
    - with lists that drop one of its codes, it is refused, naming that code;
    - with that code in `allow`, it is accepted.
  - `TestGenerate_TooManyPrefixes`: list one built in the test with 256 codes of distinct prefixes
    (`AAA`, `ABA`, … numbered 001 to 256) is refused with an error that names 256. With 255 codes,
    it is accepted.
  - The existing `TestGenerate_CommittedFileIsUpToDate`, `TestGenerate_Rules`,
    `TestGenerate_Refusals`, `TestGenerate_PreviousGuard` and `TestCurrencytableCommand_*` keep
    their cases. Adapt only how they read the output.

- [ ] **Step 2: Run them and see them fail:**
  `cd /Users/eliasrosario/.t3/worktrees/pkgs/feat-currency-00c09ee17b8eeea4/tests/units/tools && go test -race -count=1 ./...`.
  Expected: FAIL, because the generated file still has the flat layout.

- [ ] **Step 3: Implement the generator.** Write `render.go`, `read.go` and `table.go` as in
  Interfaces. The output is deterministic: sorted, with no map order.

- [ ] **Step 4: Regenerate** from `tools/`:
  `go run ./cmd/currencytable -one currencytable/iso4217/list-one.xml -three currencytable/iso4217/list-three.xml -previous ../currency/table.go -out ../currency/table.go`.
  The previous file is round 1's flat layout. The guard must pass without `-allow`. If it refuses,
  stop and report.

- [ ] **Step 5: Implement the package side:**
  - `parse`: `numeric := byAlpha[byPrefix[int(a-'A')*26+int(b-'A')]][c-'A']`, where `a`, `b` and `c`
    are today's checked bytes. Task 3 adds case folding.
  - `FromNumeric` and `fromStored`: `byNumeric[n] == 0` is `Not assigned`.
  - `info()`: `&infos[0]` when `c >= 1000`, else `&infos[byNumeric[c]]`. Update its comment: row 0
    is empty because the generator never writes it.

- [ ] **Step 6: Run everything:**
  - `go test -race -count=1 ./...` in `tests/units/tools` and in `tests/units/currency` (unchanged,
    blind tests included);
  - `go vet ./...` in `tools`, `currency`, `tests/units/tools` and `tests/units/currency`;
  - `gofmt -l` on the changed files;
  - `just check`.

  Then check the sizes: `cd tests/bench/currency && go build -o /tmp/probe-pkgs ./probe/pkgs && go tool nm -size -sort size /tmp/probe-pkgs | grep -E 'currency\.(byNumeric|infos|byPrefix|byAlpha)'`.
  The sizes should be 2,000, 10,320, 676 and 10,088. Note them for Task 2.

- [ ] **Step 7: Commit** `perf(currency): dense table of 258 rows and a two-level alphabetic index`
  (`git add tools/currencytable tests/units/tools currency/currency.go currency/encoding.go currency/table.go`).
  Write the commit's SHA in your report: Task 2 may revert it.

---

### Task 2: The 1 ns rule, measured and recorded

The rule is round 2's "Compact tables", written before any number. **Do not change it after seeing
results.** Leave the machine idle. Do not run anything else.

**Files:**
- Modify: `docs/superpowers/specs/2026-12-01-currency-amount-design.md` ("Results", and Open item 4
  if the fallback is taken).
- Raw output only in `.superpowers/currency/ab/` (ignored; never `git add`).

- [ ] **Step 1: Copy today's layout outside the worktree.** `just check` would visit a `go.mod`
  under `.superpowers/`, so the copy goes elsewhere:
  ```sh
  cd /Users/eliasrosario/.t3/worktrees/pkgs/feat-currency-00c09ee17b8eeea4
  old=$(mktemp -d /tmp/currency-ab.XXXXXX)
  git archive 449ed44 currency fault tests/bench/currency tools/currencytable/iso4217 | tar -x -C "$old"
  mkdir -p .superpowers/currency/ab
  echo "$old" > .superpowers/currency/ab/old-path.txt
  ```
  The bench module's `replace ../../../currency` and the XML path in `benchkit` are relative, so the
  copy benches 449ed44's package. Check with
  `(cd "$old/tests/bench/currency" && go test -count=1 -run TestGates ./pkgs/)`, which must print two
  `pass` lines.

- [ ] **Step 2: Run the ten pairs.** For each pair `i` from 1 to 10:
  - Before it, run `ps -Ao pid,pcpu,comm | sort -k2 -nr | head -5`. Append the output and your
    decision, "keep" or "set aside: <reason>", to `.superpowers/currency/ab/notes.txt` **before**
    running the pair. Set aside only when another `go`, `just`, compiler or benchmark process is
    using the CPU.
  - Odd `i`: today's layout first, then the new one. Even `i`: the new one first.
  - Each run is
    `go test -run '^$' -bench 'NumericHit|AlphaHit' -benchmem -count 1 ./pkgs/ > .superpowers/currency/ab/<i>-<old|new>.txt`,
    in `"$old/tests/bench/currency"` or in the worktree's `tests/bench/currency`.
  - A set-aside pair is kept on disk and replaced by another, up to 15 pairs in all. With fewer than
    10 kept pairs: stop, record "not measured", and report.

- [ ] **Step 3: Compute.** For `NumericHit` and `AlphaHit`, take each kept pair's `ns/op` and the
  difference new − old, then the median of the ten differences. Check that `allocs/op` is 0 in every
  new run. The rule passes when both medians are below 1.00 ns and every allocation count is 0.

- [ ] **Step 4: Act on the result.**
  - **Pass:** keep Task 1.
  - **`AlphaHit` fails and `NumericHit` passes:** build layout (b). In `render.go`, `byAlpha`
    becomes today's flat `[17576]uint16` by packed index, with no `byPrefix`. `parse` reads
    `byAlpha[int(a-'A')*676+int(b-'A')*26+int(c-'A')]`. Update `ctParse` and the counts, drop the
    255-prefix refusal and its test, regenerate, run Task 1's Step 6, and commit
    `perf(currency): dense table of 258 rows, flat alphabetic index`. Then measure (b) against 449ed44
    with Steps 2 and 3 again, in a new directory `.superpowers/currency/ab-b/`. If (b) fails too,
    `git revert` both commits.
  - **`NumericHit` fails:** `git revert <Task 1's SHA>` (Conventional message,
    `revert: keep round 1's table layout`, with the Sonnet trailer).
  - Whatever happens, `just check` must pass.

- [ ] **Step 5: Record "Results" in the amount design**, under a heading "The compact-table rule":
  - date, machine (`sysctl -n machdep.cpu.brand_string`, `go version`);
  - the sizes from Task 1, Step 6;
  - a table of every pair (kept and set aside): `ns/op` old and new for both benchmarks, and the
    difference;
  - the two medians, the verdict, and what was built. If a fallback was taken, also rewrite Open
    item 4's "Built" marker to the layout that stayed, and round 1 design's "(round 2)" note on
    `table.go` to match.

  Then `rm -rf "$(cat .superpowers/currency/ab/old-path.txt)"`.

- [ ] **Step 6: Commit** `bench(currency): the compact table against round 1's, by the 1 ns rule`
  (only the design file).

---

### Task 3: `Parse` accepts lowercase and mixed case

Round 2, "Lowercase codes".

**Files:**
- Modify: `currency/currency.go` (`parse`, `Parse`'s comment), `currency/encoding.go`
  (`UnmarshalText`'s comment), and `currency/doc.go`:
  - the sentence on `Parse`;
  - the 903 table's reason;
  - the usage block, copied from the new `Example`.
- Modify: `tests/units/currency/currency_test.go`, `encoding_test.go`, `fuzz_test.go`,
  `example_test.go`, `allocs_test.go`, and `blind_test.go` (the listed cases only).

**Interfaces:** `Parse`'s and `UnmarshalText`'s signatures do not change. For each byte `x`,
`u := x &^ 0x20`. It is refused unless `'A' <= u && u <= 'Z'`. The index comes from the three `u`s.
The reason `Not three uppercase letters` becomes `Not three letters`.

- [ ] **Step 1: Write the failing tests.**
  - `currency_test.go`:
    - `TestParse_Valid` gains `"usd"`, `"Usd"`, `"uSD"` and `"dop"`, each the same `Currency` as the
      uppercase code, with `Code()` uppercase.
    - `TestParse_Invalid`:
      - Move `"usd"`, `"Usd"` and `"ZZz"` out of the invalid cases. `"ZZz"` becomes a
        `Not assigned` case: check with `grep -c '<Ccy>ZZZ<' tools/currencytable/iso4217/*.xml`
        that ZZZ is in neither list.
      - Rename the wanted reason to `Not three letters`.
      - Add `` "`SD" ``, `"{SD"`, `` "U`D" ``, `"US{"`, `"@SD"`, `"US["`, `"K"` (three bytes),
        `"ſD"` (three bytes) and `"us\x00"`, all `Not three letters`.
  - `encoding_test.go`:
    - `UnmarshalText` of `"usd"` sets USD.
    - `{"currency":"dop"}` gives DOP and a nil error; the "not a code" case uses `"d0p"` instead.
    - A map `{"dop":1}` reads as `map[DOP:1]` and marshals back as `{"DOP":1}`.
    - The remaining refusals expect `Not three letters`.
    - `TestEncoding_NeverHoldTheText` replaces `"usd"` with `"us1"`.
  - `fuzz_test.go`, `FuzzParse`:
    - accepted means length 3 and every byte in `A`–`Z` or `a`–`z`;
    - `got.Code() == strings.ToUpper(give)`, which is ASCII-only once the bytes are checked;
    - `Parse(strings.ToLower(give))` gives the same `Currency`.

    Add seeds `"K"`, `"ſD"`, `` "``A" `` and `"{{{"`.
  - `allocs_test.go`: add `Parse("dop")` and `UnmarshalText([]byte("dop"))`, both 0 allocations.
  - `example_test.go`, `Example`:
    - replace the last two lines with `c, _ = currency.Parse("usd")` and `fmt.Println(c)`, giving
      `USD`;
    - then `_, err = currency.Parse("US")` and `fmt.Println(err)`, giving
      `90301 Unknown currency reason=Not three letters`.
  - `blind_test.go`. **Permitted, as a category:** an assertion that ruling 4 contradicts. These
    are assertions:
    - that a text of three ASCII letters in another case is refused;
    - that an accepted text is byte-equal to its `Code()`;
    - that look a text up in a table keyed by the uppercase code;
    - that name the old reason `Not three uppercase letters`.

    The lines known today are these:
    - `FuzzBlindParse` (around line 1366). Its seed `"usd"` is now accepted, but the body looks `s`
      up as written and wants `c.Code() == s`. Look up the ASCII-uppercased `s` (by hand or
      `strings.ToUpper`, as `s` was checked to be ASCII letters) and want `c.Code()` to equal it.
      Its allowed reasons list (around line 1371) takes the new reason.
    - Cases that now succeed: the `"lowercase"` and `"mixed case"` rows of the `Parse` table (around
      line 685) move to the accepted side, as USD. The `strings.ToLower` loop (around line 783) now
      wants the same `Currency`. The `UnmarshalText` row `[]byte("usd")` (around line 977) wants
      USD. The "unmarshal refused text keeps value" subtest (around line 1055) uses `"us1"` in
      place of `"usd"`. The map key `{"dop":1}` (around line 1117) now succeeds and gives DOP.
    - The reason literal `Not three uppercase letters` becomes `Not three letters` everywhere in the
      file, including `blindUnknownReasons`.
    - The copy of `doc.go`'s example output (around line 415) follows the new `Example`.
    - No other line changes. A blind test that fails for a reason outside the category: stop and
      report.

- [ ] **Step 2: Run them and see them fail:** `cd tests/units/currency && go test -race -count=1 ./...`.
  Expected: the new valid cases and the reason text fail.

- [ ] **Step 3: Implement** the mask in `parse`. Never use `strings.ToUpper`, `strings.EqualFold`,
  `unicode` or `bytes.ToUpper` in the package. Update the comments:
  - `Parse`: "three ASCII letters in any case, folded to uppercase, so one currency has one spelling
    in what is written";
  - `UnmarshalText`;
  - `doc.go`'s sentence ("Parse accepts exactly three ASCII uppercase letters") and its 903 table.

  Copy `Example`'s body into `doc.go`'s usage block.

- [ ] **Step 4: Run** `go test -race -count=1 ./...` in `tests/units/currency`, then `go vet` and
  `gofmt -l`, then `just check`. Also run `cd tests/units/currency && go test -run '^$' -fuzz FuzzParse -fuzztime 30s`.

- [ ] **Step 5: Commit** `feat(currency): Parse reads codes in any case and writes them in uppercase`.

---

### Task 4: `Amount`: construction, arithmetic, comparison, `Split`, faults

Round 2, "Amount": "The API", "The zero Amount", "Arithmetic", "Faults".

**Files:**
- Create: `currency/amount.go` and `tests/units/currency/amount_test.go`.
- Modify: `currency/faults.go` (90304–90306, all three now, as round 1 defined every code at
  once), `tests/units/currency/allocs_test.go`, `tests/units/currency/fuzz_test.go`, and
  `tests/units/currency/currency_test.go`'s `TestCodes`.

**Interfaces:**
```go
type Amount struct {
	minor int64
	cur   Currency
}

func NewAmount(minor int64, c Currency) (Amount, error) // ErrInvalidValue (numericCode) when !c.Valid()
func (a Amount) Minor() int64
func (a Amount) Currency() Currency
func (a Amount) Valid() bool
func (a Amount) Sign() int
func (a Amount) SameCurrency(b Amount) bool
func (a Amount) Add(b Amount) (Amount, error)
func (a Amount) Sub(b Amount) (Amount, error)
func (a Amount) Compare(b Amount) (int, error)
func (a Amount) Split(n int) []Amount // panics when n < 1

var (
	ErrCurrencyMismatch = fault.Define(90304, fault.InvalidArgument, "The amounts are in different currencies")
	ErrOverflow         = fault.Define(90305, fault.InvalidArgument, "The amount is out of range")
	ErrInvalidAmount    = fault.Define(90306, fault.InvalidArgument, "Invalid amount")
)
```
- **Checks, in order:**
  1. either operand zero: `fault.New(ErrInvalidValue, "numericCode", 0)`;
  2. currencies differ: `fault.New(ErrCurrencyMismatch, "currency", a.cur.Code(), "otherCurrency", b.cur.Code())`;
  3. overflow: `fault.New(ErrOverflow, "operation", "Add")`, or `"Sub"`.
- **Overflow tests**, with no `math/big` in the package:
  - `Add`: `s := a + b`, overflow when `(s > a) != (b > 0)`;
  - `Sub`: `d := a - b`, overflow when `(d > a) != (b < 0)`.
- **`Split`:** `q, r := a.minor/int64(n), a.minor%int64(n)`. Every part is `q`. The first `|r|`
  parts get `+1` when `a.minor > 0` and `-1` when it is negative. The panic message is
  `"currency: Split needs n of at least 1"`.

- [ ] **Step 1: Write the failing tests** in `amount_test.go`. Every amount is built with
  `NewAmount` and the generated constants.
  - `TestNewAmount`:
    - `(150025, DOP)` gives `Minor() == 150025`, `Currency() == DOP` and `Valid()`;
    - `math.MinInt64` and `math.MaxInt64` are accepted;
    - BGN (withdrawn) and XAU (no minor units) are accepted;
    - `Currency(0)` gives `"90302 The currency value is not a known currency numericCode=0"`, and
      `Currency(1)` gives `numericCode=1`. Both return `Amount{}`.
  - `TestAmount_Zero`, one subtest per row of round 2's "The zero Amount" table, `MarshalJSON`,
    `AppendMajor` and `String` excepted (Task 5):
    - `Valid()`, `Minor()`, `Sign()` and `Currency()`;
    - `SameCurrency` against `Amount{}` and against DOP 1;
    - `Add`, `Sub` and `Compare` with the zero Amount on either side give `ErrInvalidValue` with
      `numericCode=0`;
    - `Split(3)` gives three `Amount{}`;
    - `Amount{} == currency.Amount{}`.
  - `TestAmount_Equality`:
    - DOP 5 `==` DOP 5;
    - DOP 5 `!=` USD 5;
    - DOP 0 `!=` `Amount{}`.
  - `TestAmount_Sign`: -3 gives -1, 0 gives 0, 7 gives 1.
  - `TestAmount_AddSub` (table):
    - DOP 150 + DOP 25 = DOP 175, and DOP 150 − DOP 175 = DOP −25;
    - `MaxInt64 + 1` and `MinInt64 + (−1)` give `"90305 The amount is out of range operation=Add"`;
    - `MinInt64 − 1`, `0 − MinInt64` and `MaxInt64 − (−1)` give `operation=Sub`;
    - `MaxInt64 + MinInt64` gives −1 and `MinInt64 − MinInt64` gives 0, neither an error;
    - DOP + USD gives
      `"90304 The amounts are in different currencies currency=DOP otherCurrency=USD"`, checked
      before overflow: DOP `MaxInt64` + USD 1 is a mismatch.
  - `TestAmount_Compare`:
    - DOP 5 against DOP 7 is −1, against DOP 5 is 0, against DOP 3 is +1;
    - against USD 5 it is `ErrCurrencyMismatch`;
    - `MinInt64` against `MaxInt64` is −1.
  - `TestAmount_SameCurrency`: DOP/DOP true, DOP/USD false, DOP/zero false.
  - `TestAmount_Split` (table `giveMinor`/`giveN`/`wantMinors`):
    - 100 in 3 gives `[34 33 33]`, and −100 in 3 gives `[-34 -33 -33]`;
    - 2 in 3 gives `[1 1 0]`, and 0 in 2 gives `[0 0]`;
    - 7 in 1 gives `[7]`;
    - `MaxInt64` in 2 gives `[4611686018427387904 4611686018427387903]`;
    - `MinInt64` in 2 gives `[-4611686018427387904 -4611686018427387904]`;
    - `MinInt64` in 3: the sum is checked as a `big.Int` in the test.

    Every part keeps the currency.
  - `TestAmount_SplitPanics`: `n` of 0 and of −1 panic with the message above (`recover`).
  - `TestCodes` gains the three new codes' `Number()`, `Kind()` and `Message()`.
  - `fuzz_test.go`:
    - `FuzzAmountAddSub(a, b int64)`: compute with `math/big`. When the exact result fits in `int64`,
      the method returns it. Otherwise it returns `ErrOverflow` and `Amount{}`.
    - `FuzzAmountSplit(m int64, n uint8)`, with `n` from 1 to 255:
      - the parts sum exactly to `m` (as a `big.Int`);
      - `max − min ≤ 1`;
      - no part is larger in absolute value than an earlier one;
      - every part has `m`'s sign or is 0.
  - `allocs_test.go`, 0 allocations each: `NewAmount`, `Minor`, `Currency`, `Valid`, `Sign`,
    `SameCurrency`, `Add`, `Sub` and `Compare`, all on DOP. `Split` is exempt, so leave it out.

- [ ] **Step 2: Run them and see them fail.** Expected: `undefined: currency.Amount`.

- [ ] **Step 3: Implement** `amount.go` and the three faults. Comments say why:
  - why the fields are unexported (the only invalid Amount is the zero one);
  - why the zero operand is `90302`;
  - why the mismatch comes before overflow;
  - the remainder order in `Split`.

  `faults.go`'s comment says which codes reach clients.

- [ ] **Step 4: Run** `go test -race -count=1 ./...`, both fuzz targets for 30 s each, `go vet`,
  `gofmt -l`, and `just check`.

- [ ] **Step 5: Commit** `feat(currency): Amount with checked arithmetic, comparison and Split`.

---

### Task 5: `Amount` as text and JSON

Round 2, "Text" and "JSON".

**Files:**
- Create: `currency/amount_text.go` and `tests/units/currency/amount_text_test.go`.
- Modify: `tests/units/currency/allocs_test.go` and `fuzz_test.go`.

**Interfaces:**
```go
func ParseAmount(major string, c Currency) (Amount, error)
func (a Amount) AppendMajor(b []byte) ([]byte, bool)
func (a Amount) String() string
func (a Amount) MarshalJSON() ([]byte, error)
func (a *Amount) UnmarshalJSON(b []byte) error
```
- **`ParseAmount`** checks in this order:
  1. `!c.Valid()`: `ErrInvalidValue`;
  2. no minor units: `ErrInvalidAmount`, `reason=No minor units`;
  3. `""`: `Empty`;
  4. the shape `-?[0-9]+(\.[0-9]+)?`, checked by hand, with no `regexp` and no `strconv` on the text:
     `Not a decimal number`;
  5. more fraction digits than `d`: `Too many decimals`, with `minorUnits=<d>`;
  6. a value outside `int64`: `Out of range`.

  Accumulate a `uint64` magnitude, and refuse past `MaxInt64`, or `MaxInt64+1` when negative. Stop
  at the first digit that overflows, so a long text is not read to its end.
- **`AppendMajor`** formats a `uint64` magnitude, so `MinInt64` works. It pads the fraction with
  zeros to exactly `d` digits, and writes no `.` when `d == 0`.
- **`String`**: `AppendMajor` + `" "` + `Code()`. When `AppendMajor` is false, it is
  `strconv.FormatInt(minor) + " minor units of " + a.cur.String()`.
- **`MarshalJSON`**: append `{"amountMinor":`, `strconv.AppendInt`, `,"currency":"`, the code, and
  `"}`. The zero Amount is `ErrInvalidValue`.
- **`UnmarshalJSON`**:
  - `null` is a no-op;
  - otherwise use an inner `json.NewDecoder(bytes.NewReader(b))` with `DisallowUnknownFields()`,
    into `struct{ AmountMinor *int64 \`json:"amountMinor"\`; Currency *Currency \`json:"currency"\` }`;
  - return the decoder's error as it is;
  - then a nil `AmountMinor` gives `Missing amountMinor`, and a nil `Currency` gives
    `Missing currency`;
  - then set `*a`.
- **No `IsZero` method on `Amount`** (Open item 3, default (a)).

- [ ] **Step 1: Write the failing tests** in `amount_text_test.go`.
  - `TestParseAmount_Valid` (table `giveText`/`giveCurrency`/`wantMinor`):
    - DOP: `"1500.25"` → 150025, `"1500.2"` → 150020, `"1500"` → 150000, `"0.05"` → 5,
      `"-0.05"` → −5, `"007.50"` → 750, `"92233720368547758.07"` → `MaxInt64`,
      `"-92233720368547758.08"` → `MinInt64`;
    - JPY: `"1500"` → 1500;
    - BHD: `"1.234"` → 1234;
    - CLF: `"1.2345"` → 12345.
  - `TestParseAmount_Invalid` (table `giveText`/`giveCurrency`/`wantText`):
    - `""` → `reason=Empty`;
    - `"1500."`, `".5"`, `"+1"`, `"1e3"`, `" 1"`, `"1 "`, `"1,500"`, `"-"`, `"--1"`, `"1.2.3"` and
      `"１"` (a full-width digit) → `reason=Not a decimal number`;
    - DOP `"1.234"` and JPY `"1.5"` → `reason=Too many decimals minorUnits=2` or `minorUnits=0`;
    - DOP `"92233720368547758.08"`, DOP `"-92233720368547758.09"`, and 1 MiB of `"9"` →
      `reason=Out of range`;
    - XAU `"1"` and BGN `"1"` → `reason=No minor units`;
    - `Currency(0)` → `90302`.

    The kind is `InvalidArgument` for all `90306`. The text never appears in `err.Error()` nor in the
    `slog` JSON line: check with the givens `"s3cr3t"` and `"1234.5678"` on DOP.
  - `TestAmount_AppendMajor`:
    - DOP 150025 → `"1500.25"`, DOP −5 → `"-0.05"`, DOP 0 → `"0.00"`;
    - JPY 1500 → `"1500"`, BHD 1234 → `"1.234"`;
    - DOP `MinInt64` → `"-92233720368547758.08"`, DOP `MaxInt64` → `"92233720368547758.07"`;
    - XAU 5, BGN 5 and `Amount{}` → `false`, with `b` unchanged;
    - appending to `[]byte("x:")` keeps the prefix.
  - `TestAmount_String`:
    - DOP 150025 → `"1500.25 DOP"`, JPY 1500 → `"1500 JPY"`;
    - BGN 150025 → `"150025 minor units of BGN"`;
    - `Amount{}` → `"0 minor units of Currency(0)"`.
  - `TestAmount_JSON`, one subtest per row of round 2's JSON table, decoding into
    `struct{ Premium currency.Amount \`json:"premium"\` }`. It checks:
    - the type error's `Field` is `premium.amountMinor`, or `premium` for a non-object;
    - the unknown-member error, as `encoding/json` gives it;
    - the two `Missing` reasons and `{}`;
    - `90301` unwrapped for `"XYZ"`;
    - `"dop"` reads as DOP;
    - `AMOUNTMINOR` is accepted;
    - `null` leaves a preset value unchanged;
    - after every failure, the target keeps its earlier value.

    Marshalling:
    - DOP 150025 marshals as `{"amountMinor":150025,"currency":"DOP"}`;
    - `MaxInt64` and `MinInt64` round-trip exactly;
    - a zero field without `omitzero` fails with `ErrInvalidValue` in the chain;
    - **`omitzero` pins Open item 3:** a DOP 0 field with `json:"tax,omitzero"` is written as
      `"tax":{"amountMinor":0,"currency":"DOP"}`, and an `Amount{}` field is left out.
  - `TestAmount_NoIsZero`: `_, ok := any(currency.Amount{}).(interface{ IsZero() bool })` is false.
    The comment cites Open item 3.
  - `fuzz_test.go`, `FuzzParseAmount(text string)` on DOP:
    - no panic;
    - a failure is `90306` with an empty `Amount`;
    - a success's `AppendMajor` parses back to the same `Amount`.
  - `allocs_test.go`, 0 allocations: `ParseAmount("1500.25", DOP)`, and `AppendMajor(buf[:0])` with
    `buf := make([]byte, 0, 32)`.

- [ ] **Step 2: Run them and see them fail.**

- [ ] **Step 3: Implement** `amount_text.go`. Comments say why:
  - no float and no rounding;
  - why `UnmarshalJSON` returns `encoding/json`'s errors as they are (`httpserver` names the field
    from them);
  - why `null` is a no-op;
  - why there is no `IsZero`.

- [ ] **Step 4: Run** the tests, `FuzzParseAmount` for 30 s, `go vet`, `gofmt -l`, and `just check`.

- [ ] **Step 5: Commit** `feat(currency): Amount as major-unit text and as JSON`.

---

### Task 6: The Amount benchmark against go-money

Round 2, "The benchmark". These are findings, measured, not scored. Leave the machine idle.

**Files:**
- Modify: `tests/bench/currency/pkgs/pkgs_test.go` and `tests/bench/currency/gomoney/gomoney_test.go`.
  Add the same benchmark names to each, and `TestAmountMemory`.
- Modify: `docs/superpowers/specs/2026-12-01-currency-amount-design.md`, "Results".

- [ ] **Step 1: Write the benchmarks.**
  - Use the names in the design's table: `AmountNew`, `AmountAdd`, `AmountCompare`, `AmountSplit3`,
    `AmountFormat`, `AmountParse` and `AmountJSONRoundTrip`.
  - Each calls `b.ReportAllocs()` and `b.Loop()`, and sinks results into package variables.
  - Inputs are built before the loop. An error stops the benchmark (`b.Fatal`) after the loop, as the
    existing ones do.
  - go-money uses `money.New(150025, money.DOP)` and `money.New(2500, money.DOP)`. It never calls
    `AddCurrency`.
  - For `AmountFormat` and `AmountParse`, a comment says the comparison is not like for like:
    `Display` adds a symbol and grouping, and `NewFromFloat` goes through a `float64`.
  - `TestAmountMemory` prints `memory <candidate> amount_size <n> bytes` and
    `memory <candidate> amounts_1e6 heap <bytes> objects <n>`. The second is the `HeapAlloc` and
    `HeapObjects` growth, after `runtime.GC()` twice, of a slice of 1,000,000 amounts kept alive with
    `runtime.KeepAlive`: `[]currency.Amount` for pkgs, `[]*money.Money` from `money.New` for go-money.
    It never fails.

- [ ] **Step 2: Run** `just check`, then `just bench currency` once, saved to
  `.superpowers/currency/amount-bench.txt`. Then
  `cd tests/bench/currency && for i in 1 2 3; do go test -count=1 -v -run TestAmountMemory ./pkgs/ ./gomoney/ | grep memory; done`,
  saved to `.superpowers/currency/amount-memory.txt`.

- [ ] **Step 3: Record "Results"** under "The Amount benchmark":
  - date, machine and Go version;
  - the medians of `-count 5` (`ns/op`, `B/op`, `allocs/op`) for both candidates, with the "like for
    like" column from the design;
  - the memory lines (median of the three runs);
  - whether the targets were met (Add, Sub and Compare at most about 2 ns; ParseAmount and
    AppendMajor at most about 20 ns);
  - the new lookup numbers of `pkgs` from the same run, as a finding after Task 3's lowercase change
    (not a rule).

- [ ] **Step 4: Commit** `bench(currency): Amount against go-money, speed and memory`.

---

### Task 7: Examples, `doc.go` and the handoff

**Files:**
- Modify: `tests/units/currency/example_test.go`, `currency/doc.go` and
  `docs/superpowers/handoff/currency.md`.

- [ ] **Step 1: Examples.** Run them once and paste their real output:
  - `ExampleAmount`:
    - `NewAmount(150025, currency.DOP)`, then `Add` of DOP 2500, then print `String()`;
    - print `json.Marshal` of `struct{ Total currency.Amount \`json:"total"\` }`;
    - print `Split(3)` of DOP 100;
    - print the error of adding USD 1 to DOP 1.
  - `ExampleParseAmount`: `ParseAmount("1500.25", currency.DOP)`, then `Minor()`, then the error
    for `"1500.255"`.
  - `ExampleNewAmount`: scan `int64(150025)` and `int64(214)` as a repository would, with
    `var minor int64 = 150025` and `cur.Scan(int64(214))`, then `NewAmount(minor, cur)`. Print it.

- [ ] **Step 2: `doc.go`.**
  - Add an "Amounts" paragraph:
    - what an Amount is and its zero value;
    - checked arithmetic;
    - `Split`'s order;
    - the JSON shape;
    - two columns in SQL, with the four lines of `ExampleNewAmount`.
  - The 903 table gains 90304–90306, and 90302's new sources, in the format of `docs/ERRORS.md`.
  - The usage block stays a copy of `Example`.
  - Check that `doc.go` and `example_test.go` read alike.

- [ ] **Step 3: The handoff.** Rewrite `docs/superpowers/handoff/currency.md` for the branch
  `feat/currency-amount`. Keep its sections and update their text:
  1. **README row:** `currency` — "ISO 4217 currencies as a database stores them, and amounts in
     minor units: numeric code in the column, alphabetic code on the wire". The sentence about tags
     is unchanged.
  2. **Progress picture** and 3. **Benchmark tables:** as before. The bench module now has the
     Amount benchmarks.
  4. **ERRORS.md**, the full body of `### 903 currency`:
     - rows 90301–90306, with 90301's reason `Not three letters`;
     - 90302's sources, round 1's and `Amount`'s;
     - the paragraph saying 90301, 90304, 90305 and 90306 reach clients as they are, and 90302 and
       90303 reach them as `12`.

     Copy the rows from the amount design and from round 1's table, verbatim.
  5. **justfile:** the two recipes, unchanged.
  6. **CLAUDE.md:**
     - The State line:

       ```markdown
       `currency` (20, 2026-12-01; designs in `docs/superpowers/specs/2026-12-01-currency-design.md` and `2026-12-01-currency-amount-design.md`) is a `uint16` numeric code over a table generated from SIX's ISO 4217 lists one (2026-09-17) and three (2026-01-01), `Parse` in any case, and an `Amount` (`int64` minor units and a `Currency`, checked arithmetic, `Split`, JSON `{"amountMinor","currency"}`), with faults `90301`-`90306`; go-money failed the gates. Merged, not tagged yet.
       ```

       Write the layout Task 2 kept and its size into that line.
     - Row 20: `| 20 | \`currency\` | ISO 4217 currencies as a database stores them (numeric code), from ISO's published lists, and amounts in minor units | standard library, \`Rhymond/go-money\` |`.
     - "Open, for the next session": replace round 1's five items with round 2's five items. Each
       gives the default it was built on and its alternatives, in the style of round 1's handoff.
     - A line under "Decisions taken with the founder" recording the 2026-12-01 rulings:
       - Amount in `currency`;
       - lowercase and mixed case accepted;
       - withdrawn codes kept with no minor units;
       - 532 is XCG;
       - tables compacted under the 1 ns rule, with Task 2's outcome.
  7. **The tag:** `currency/v0.1.0` after the merge, as before.

  Also:
  - Add the round-2 benchmark verdicts: the compact-table rule (pairs, medians, outcome) and the
    Amount findings.
  - Replace "Open for the founder" with round 2's five items.
  - Leave round 1's review table and add a row per round-2 review stage, filled in by the
    orchestrator.
  - Update the test counts:
    `go test -count=1 -v ./... 2>&1 | grep -c '^=== RUN'` in `tests/units/currency`, and the number
    of top-level `func Test`/`Fuzz`/`Example`.

- [ ] **Step 4: Run** `go test -race -count=1 ./...` in `tests/units/currency` and
  `tests/units/tools`, then `just check`.

- [ ] **Step 5: Commit** `docs(currency): Amount's examples and usage, and the round-2 handoff`.

---

### After the tasks (the orchestrator, not these tasks)

- **A blind round for the new API** (`CLAUDE.md`, "Blind tests"):
  1. `cd currency && go doc -all . > .superpowers/blind/currency-amount.txt`.
  2. A tester who sees only that file, `fault`'s header, `docs/ERRORS.md` and
     `docs/CONVENTIONS.md` adds `TestBlindAmount*` to a new `tests/units/currency/blind_amount_test.go`
     (prefix `blind`, fault module `399`).
  3. A fixer runs only if a test fails.
- **An Opus review** of the whole diff against both designs and this plan's Review Focus.
