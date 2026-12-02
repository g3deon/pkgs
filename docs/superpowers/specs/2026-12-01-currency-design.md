# currency: design

Status: Founder's rulings 2026-12-01 recorded; round 2 (Amount, lowercase, compact tables) proposed,
built on the defaults below.

## Founder's rulings (2026-12-01)

The founder ruled on the five items below on 2026-12-01. Round 2's design records them, with
round 2's own open items: `docs/superpowers/specs/2026-12-01-currency-amount-design.md`.

1. Amounts: **(b)**. An `Amount` type (`int64` minor units plus a `Currency`) is in this package
   now, before `v0.1.0` is tagged, with faults from `90304`.
2. Withdrawn currencies: **(a)**, unchanged.
3. Minor units of a withdrawn currency: **(a)**, none, unchanged.
4. Case in `Parse`: **(b)**. Lowercase is accepted, and so is mixed case (round 2's call): any three
   ASCII letters, folded to uppercase. Text written is always uppercase.
5. A reassigned numeric code: **(a)**, ISO's current holder (532 is XCG), unchanged.

The founder also asked for the tables to be compacted to about 45 KB, with no API change, if a hit
costs less than 1 ns more. Round 2 has the layout and the rule.

The text below is round 1's design. Where round 2 changed it, the change is marked "(round 2)".
The options as they were put to the founder:

1. **Identity only, or amounts too.** Prima's `New(minor, numericCode)` returned a go-money
   `*money.Money`, and prima's code calls `Add`, `Split`, `Compare`, `IsZero` and `Amount` on it,
   so programs need amounts.
   - (a) **The currency's identity only in v0.1** (`Currency`: numeric code, alphabetic code, name,
     minor units). Amounts come in a second design, added to this module as an `Amount` type
     (`int64` minor units plus a `Currency`). The addition does not break anything: the name `Amount`
     and fault numbers `90304` onward stay free for it.
   - (b) Identity and `Amount` (construction, `Add`, `Split`, comparison) now, in one design.
   - (c) Amounts in their own module (`money`).
   **Default: (a).** Arithmetic needs rules of its own: rounding in `Split`, currency mismatch,
   overflow. It should not delay the type every table needs today.
2. **Withdrawn currencies.** List one holds only current codes. A stored row may hold a numeric
   code ISO has since withdrawn. Among the codes go-money (prima's library) still carries, those are
   975 BGN (withdrawn 2026-01), 931 CUC, 191 HRK, 694 SLL, 937 VEF, 716 ZWD and 932 ZWL.
   - (a) **List one, plus every withdrawn currency from list three whose numeric code no current
     currency uses**: 79 codes today, each marked `Withdrawn()`. Every lookup accepts them. Together
     with the generator's `-previous` guard, a table update cannot make a stored row unreadable
     without a person allowing it.
   - (b) List one only. A row holding BGN fails to scan after this release, and any later update
     can do the same to another code.
   - (c) As (a), but `Parse` refuses withdrawn codes, so new input names only current currencies;
     `FromNumeric` and `Scan` still accept them.
   **Default: (a).** A use case that must refuse a withdrawn currency checks `c.Withdrawn()`.
3. **Minor units of a withdrawn currency.** List three gives no minor units, so the package does
   not know BGN's.
   - (a) **Report none** (`MinorUnits` returns `0, false`), as for list one's `N.A.` codes.
   - (b) When a code leaves list one, the generator carries over its minor units from the table
     committed before. This applies from the next update onward; BGN is already gone.
   **Default: (a).** Option (b) can be added to the generator later without changing the API.
4. **Case in `Parse`.** go-money accepts `"usd"`; ISO 4217 writes codes in uppercase.
   - (a) **Exactly three ASCII uppercase letters**, so one currency has one spelling, in cache keys
     and in logs alike.
   - (b) ASCII lowercase accepted as well, and folded to uppercase.
   **Default: (a).**
5. **A numeric code ISO reassigned.** ISO moved 532 from ANG (withdrawn 2025-03) to XCG. A program
   that stored 532 meaning ANG reads XCG from this package: ISO replaced ANG with XCG at par. Today
   532 is the only numeric code that list three withdraws and list one reuses within the last
   twenty years.
   - (a) **Follow ISO: the current holder of a numeric code wins.**
   - (b) Freeze such numeric codes on their old holder. This would contradict ISO's list.
   **Default: (a).** When an update reassigns a numeric code, the release notes name it.

## Intent

A G3deon database stores a currency as its ISO 4217 numeric code in an `INTEGER` column (prima's
migrations: `"currency" INTEGER NOT NULL`). An API carries the alphabetic code (`"DOP"`). Code needs
the minor units to read an amount kept as an integer. Every project built this on go-money:
- go-money's numeric table is out of date.
- It looks a currency up by scanning a map.
- Its global table can be changed by any importer.

`currency` replaces it with ISO's own published list, compiled into dense arrays.

**Goals:**
- One 2-byte value type, `Currency`, that stores itself as its numeric code and travels as its
  alphabetic code.
- Lookups by numeric code and by alphabetic code that never allocate on a hit.
- A table generated from the maintenance agency's XML and tested against it, so the two cannot drift.
- A table update that never makes a stored row unreadable (default of item 2).

**Non-goals:**
- Amounts (item 1). (round 2) The founder ruled them in: `Amount` is designed in
  `2026-12-01-currency-amount-design.md`.
- Formatting for display: symbols, separators and locales belong to the frontend.
- Exchange rates.
- Countries.
- Codes ISO does not publish (crypto-currencies, GGP, IMP, JEP).

**Anti-goals:**
- A table typed by hand or from memory.
- A package variable another importer can change (go-money's `AddCurrency`).
- A lookup that scans.
- A fault pair holding a client's text.
- A zero `Currency` silently written to a row or to JSON.

## The API

Module `go.g3deon.com/pkgs/currency`; standard library and `go.g3deon.com/pkgs/fault`. No logger:
nothing is logged, and nothing starts or stops.

```go
// Currency is an ISO 4217 currency, held as its numeric code (DOP is 214). The zero Currency is no
// currency: numeric code 0 is never assigned. A Currency compares with ==, works as a map key and
// is 2 bytes.
type Currency uint16

// One constant per currency the table holds, current and withdrawn, generated with the table:
//   const ( ...; DOP Currency = 214; ...; USD Currency = 840; ... )

// Parse reads an alphabetic code: exactly three ASCII uppercase letters that name a currency in the
// table. Anything else is ErrUnknownCurrency. (round 2: any three ASCII letters, folded to uppercase.)
func Parse(code string) (Currency, error)

// FromNumeric reads a numeric code, 1 to 999, that names a currency in the table; anything else is
// ErrUnknownCurrency. A database column's int64 goes through Scan instead.
func FromNumeric(code int) (Currency, error)

func (c Currency) Valid() bool              // c names a currency in the table; false for zero
func (c Currency) Numeric() int             // 214; the int, even for an invalid c
func (c Currency) Code() string             // "DOP"; "" when !c.Valid()
func (c Currency) String() string           // Code(), or "Currency(<n>)" when !c.Valid(), so a log shows the bug
func (c Currency) Name() string             // ISO's English name, "Dominican Peso"; "" when !c.Valid()
func (c Currency) MinorUnits() (int, bool)  // 2, true for DOP; 0, false for N.A. codes (XAU, XDR...), withdrawn codes and invalid values
func (c Currency) IsFund() bool             // ISO's fund codes (BOV, CLF, USN...)
func (c Currency) Withdrawn() bool          // the code is from list three: it can be read, but ISO no longer assigns it

// Text and JSON carry the alphabetic code: {"currency":"DOP"}.
func (c Currency) AppendText(b []byte) ([]byte, error) // ErrInvalidValue when !c.Valid()
func (c Currency) MarshalText() ([]byte, error)        // AppendText(nil)
func (c *Currency) UnmarshalText(b []byte) error       // Parse; *c unchanged on failure

// database/sql stores the numeric code as an integer.
func (c Currency) Value() (driver.Value, error) // int64(c); ErrInvalidValue when !c.Valid()
func (c *Currency) Scan(src any) error          // int64, or []byte/string of 1-3 ASCII digits; ErrInvalidStored otherwise
```

### Rules

- **The zero value is no currency.** It is not valid, and encoding it fails: `Value` and
  `MarshalText` return `ErrInvalidValue`. A required currency that was forgotten therefore fails the
  insert or the response, and never writes `0` or `""`. A nullable column is `sql.Null[Currency]`.
  `Null.Value` returns `nil` without calling `V.Value` when `!Valid`, and `Null.Scan(nil)` leaves
  `Valid` false (verified with Go 1.26). An optional JSON field is `omitzero` or `*Currency`.
  Without `omitzero`, a zero field fails to marshal.
- **JSON reads only a string.** A JSON number (`{"currency":214}`) is a `*json.UnmarshalTypeError`
  (verified). `httpserver/decode.go` answers it as `400 90102` with
  `Fields{"currency": "Wrong type"}`. JSON `null` does not call `UnmarshalText` and leaves the field
  unchanged (verified), so a field of a new struct stays zero and the domain refuses the zero value,
  as it refuses a missing field. A string
  that does not parse returns `90301` unwrapped (verified for `snowflake`). `decode.go` returns a
  fault as it is before it looks for a type error. A zero field marshaled without `omitzero` fails
  with an error that `errors.Is` finds through json's wrapper; with `omitzero` it is left out (both
  verified).
- **Map keys** work as text, in both directions: `map[currency.Currency]int` marshals to
  `{"DOP":1}`.
- **`Parse` is strict** (item 4): length 3, bytes `A`-`Z` only. No spaces, no lowercase, no
  non-ASCII. (round 2) The founder ruled that lowercase is accepted: length 3, bytes `A`-`Z` or
  `a`-`z`, folded to uppercase; still no spaces and no non-ASCII. See round 2's "Lowercase codes".
- **`Scan`** accepts these:
  - an `int64`, which is what SQLite, Turso and PostgreSQL return for an `INTEGER` column;
  - a `[]byte` or `string` of 1 to 3 ASCII digits, which is what a text protocol returns.
    Leading zeros are read (`"008"` is ALL), and `"0"` is `Out of range`.

  `nil` is refused (`reason=NULL`): a nullable column scans into `sql.Null[Currency]`. Every refusal
  is `ErrInvalidStored`, of kind `Internal`: the row is the program's own data, never a client's
  mistake.
- **No pair holds text a caller gave.** This is the same rule as `ids` and `snowflake`. It also has
  a measured cost: when `UnmarshalText` passes `string(b)` to a function that keeps the string in a
  fault, the conversion allocates on every call, hits included (probe, 2026-12-01: 1 allocation
  against 0). `FromNumeric`'s pair `numericCode` is the `int` given, a number of bounded size.
- **Allocation-free on a hit:** `Parse`, `FromNumeric`, `UnmarshalText`, `Scan(int64)`, `AppendText`
  into a buffer with room, and every accessor. A miss builds a fault, which allocates. That path is
  exempt, as is `MarshalText`, which must return a new slice. `Value` is exempt too: boxing an
  `int64` above 255 into a `driver.Value` allocates (probe: 1 allocation). A row write costs far more
  than that.
- **Concurrency:** the tables are never written after package initialization, so everything is
  safe for concurrent use. There is no `init()` and no mutable package variable.

### Which codes are in

The source is SIX Group (the ISO 4217 maintenance agency), fetched 2026-12-01:

| List | URL | `Pblshd` | SHA-256 |
|---|---|---|---|
| One (current) | `https://www.six-group.com/dam/download/financial-information/data-center/iso-currrency/lists/list-one.xml` | `2026-09-17` | `33139b438657d1cee116ba737807ea71d19d6de4b90f799a09c56f0cc6a1b0ff` |
| Three (historic) | `https://www.six-group.com/dam/download/financial-information/data-center/iso-currrency/lists/list-three.xml` | `2026-01-01` | `98fde2423cdb916dd59dcf5fe96222edad8fa198d865c1c83dbc464b9cc52387` |

(The path really spells `iso-currrency`, with three r's.)

What the lists hold, read by a script on 2026-12-01:

- **List one** has 280 entries, one per country and currency, and 178 distinct codes:
  - Three entries have no code (Antarctica, Palestine, South Georgia).
  - No two codes share a numeric code.
  - The entries of one code always agree on number, name and minor units.
  - Minor units: 139 codes have 2, 17 have 0, 7 have 3 and 2 have 4. Thirteen are `N.A.`: XAG,
    XAU, XBA, XBB, XBC, XBD, XDR, XPD, XPT, XSU, XTS, XUA and XXX.
  - Ten codes are funds (`IsFund="true"` on `CcyNm`): BOV, CHE, CHW, CLF, COU, MXV, USN, UYI, UYW
    and XAD.
- **List three** has 169 entries:
  - It also lists codes that are still current (EUR, IDR, TRY...), for an older country or name.
  - It repeats codes (VEF three times).
  - Three entries have no numeric code (XFO, XFU, XRE).
  - Most dates are `YYYY-MM`, but some are not: `1978 to 1981`, `1989 to 1990`, `1989-1990` and
    `1990-07 to 1990-09`.

**The table** is list one, plus the withdrawn currencies of item 2 (a), 257 codes today:

- **Every code in list one** is in, including the funds (`IsFund`), the `N.A.` codes (no minor
  unit) and XTS (testing) and XXX (no currency, 999), all as ISO lists them. XXX is a real
  currency value, distinct from the zero `Currency`.
- **Withdrawn codes** come from list three. An entry is skipped when:
  - its code is in list one;
  - it has no numeric code;
  - its numeric code is in list one.

  When more than one remaining entry has the same numeric code, the generator keeps the one with
  the latest withdrawal date. The date key is the greatest `YYYY` or `YYYY-MM` found in the date
  text, and a bare year sorts as `YYYY-12`; a tie keeps the smallest code. Today this keeps 79
  codes: 891 goes to CSD (withdrawn 2006-10) rather than YUM (withdrawn 2003-07). A withdrawn code
  left without a numeric code, such as YUM or ANG, is not in the table: `Parse("ANG")` is
  `Not assigned`.
- **Names** have spaces trimmed (list one has `"Comorian Franc "`), and a no-break space becomes a
  space (list three has `"Zimbabwe Dollar"`). They are otherwise kept as written, UTF-8
  included (`"Pa’anga"`).

### The data and how it stays current

- **Committed XML:** `tools/currencytable/iso4217/list-one.xml` and `list-three.xml`, the files as
  downloaded, byte for byte. They live in the `tools` module, which no consumer downloads. Inside
  `currency/` they would ship in every consumer's module zip.
- **The generator:** `tools/currencytable` (package) and `tools/cmd/currencytable` (command). It
  reads both lists with `encoding/xml`, applies the rules above, and writes `currency/table.go`
  through `go/format`. The file starts with
  `// Code generated by tools/cmd/currencytable from ISO 4217 list one (published <date>) and list three (published <date>). DO NOT EDIT.`
  With `-previous`, it applies the guard described below. In every case, the generator
  refuses, with an error naming the entry:
  - a code that is not three letters `A`-`Z`;
  - a numeric code that is not three digits;
  - minor units that are neither digits nor `N.A.`;
  - two list-one codes with one numeric code;
  - one code whose entries disagree;
  - a withdrawn code left with two numeric codes.
- **`table.go` holds the following**, all unexported apart from the constants:
  - the two publication dates;
  - one exported constant per code;
  - (round 2) The two arrays below are round 1's layout. Round 2 replaces them with a dense table
    (`byNumeric`, `infos [258]info`, `byPrefix`, `byAlpha [194][26]uint16`, 23,084 bytes instead of
    75,152), if it passes the rule in round 2's "Compact tables".
  - `var infos [1000]info`, indexed by numeric code. `info` is declared by hand in
    `currency/currency.go` as `struct{ code, name string; minor int8; fund, withdrawn bool }`, with
    minor `-1` for none. An entry with `code == ""` is not assigned.
  - `var byAlpha [26 * 26 * 26]uint16`, indexed by `(a-'A')*676 + (b-'A')*26 + (c-'A')`, holding the
    numeric code; 0 means not assigned.

  Both arrays are dense: a hit is one bounds check and one load, no hashing, no scan, no map. They
  take about 40 KiB (`infos`) and 34 KiB (`byAlpha`) in every binary that imports the package; a
  switch on a packed key or a binary search would save that space at some speed. (round 2: the
  founder asked for about 45 KB; see round 2's "Compact tables".)
- **Two tests keep data and code together:**
  - `tests/units/tools` regenerates from the committed XML and compares the result byte for byte
    with the committed `currency/table.go`, which catches a hand edit and a generator change made
    without regenerating.
  - `tests/units/currency` reads the committed list one with its own small `encoding/xml` reader,
    a second implementation independent of the generator. Through the public API it checks:
    - every list-one code: numeric code, name, minor units, fund flag, and that it is not
      withdrawn;
    - every other valid numeric code from 1 to 999: withdrawn, and present in list three with that
      code;
    - the total of 257 for the committed lists;
    - that the dates in `table.go`'s header equal both files' `Pblshd`.
- **Nothing stored is lost silently.** The two lists are not published together: list one is dated
  2026-09-17 and list three 2026-01-01. A code may therefore leave list one before list three
  records it, so the generator does not trust them to agree. It also reads the `currency/table.go`
  it is about to replace (`-previous`) and refuses an update that does any of these:
  - leaves a numeric code of the old table unassigned;
  - gives a numeric code another alphabetic code;
  - removes a constant.

  Each refusal names the codes. The update goes through only with `-allow <CODE>,...`, given by a
  person who has read why: a removed constant breaks every program that names it, and a dropped
  numeric code makes stored rows unreadable. The first generation has no previous file.
- **Versions.** An update that only adds codes, or moves a code from current to withdrawn (its
  number and constant stay), is the next minor version. An update that needed `-allow` changes
  behavior or removes a constant. While `currency` is `v0.x` that is the next minor version, with
  the change written in the release notes. After `v1.0.0` it is a decision for the founder,
  because a new major version of a leaf package is costly. In twenty years ISO has done this once:
  532 moved from ANG to XCG.
- **Updating** goes like this:
  1. Download both lists over the committed files.
  2. Run `just currency-table` (a recipe the handoff gives).
  3. Run `just check`. It fails until the data tests follow: update the counts in
     `tests/units/currency/table_test.go` and `tests/units/tools/currencytable_test.go`, and the
     rows of `blindTable` in `tests/units/currency/blind_test.go`, for each code added, withdrawn or
     reassigned (a data update, not a contradiction of the design), and the two publication dates in
     `currencytable_test.go`'s `TestGenerate_Shape` and in `currency/doc.go` (a test checks `doc.go`
     against the XML), then run it again.
  4. Commit the XML, `table.go` and the tests together.
  5. Tag the version the rule above gives. The release notes name every code added, withdrawn,
     reassigned or allowed.

  SIX publishes a few times a year; the founder decides whether a monthly check of the `Pblshd` date
  is worth automating (not built).

### Faults (module 903)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90301` | `ErrUnknownCurrency` | `InvalidArgument` | Unknown currency | `reason`: `Empty`, `Not three uppercase letters` (round 2: `Not three letters`), `Out of range`, `Not assigned`; `numericCode` (from `FromNumeric` only, the number given); never the text given |
| `90302` | `ErrInvalidValue` | `Internal` | The currency value is not a known currency | `numericCode` (`0` for the zero value) |
| `90303` | `ErrInvalidStored` | `Internal` | The stored currency is invalid | `reason`: `NULL`, `Not an integer`, `Out of range`, `Not assigned`, `Unsupported type`; `numericCode` (with `Out of range` and `Not assigned`); `type` (with `Unsupported type`, as `%T` gives it) |

`90301` keeps prima's number, kind and message, and reaches clients as it is. It comes from:

- `Parse` and `UnmarshalText`: `Empty`, `Not three uppercase letters` (round 2: `Not three letters`),
  `Not assigned`;
- `FromNumeric`: `Out of range` (below 1 or above 999), `Not assigned`.

`90302` is a program bug: encoding a zero or unassigned value. `90303` is a row the table does not
know. Both are of kind `Internal` and reach a client as `12`. Prima used `90301` for a bad row too;
splitting them keeps a corrupt row from being answered as the client's `400`.

(round 2) `90304`-`90306` belong to `Amount`, and `90302` gains sources there. The table is in
round 2's "Faults (module 903, continued)".

## Library: the benchmark

The rule below was written on 2026-12-01, before any number existed.

**Candidates:**

- **The standard library:** this package as the plan builds it. The benchmark imports the module
  itself.
- **`github.com/Rhymond/go-money` v1.0.15.** It is the latest version (`go list -m -versions` ends
  at v1.0.15, dated 2025-04-30), it has a `go 1.13` module, and it uses only the standard library.
  Read from its source on 2026-12-01:
  - `currencies` is a package-level `map[string]*Currency`, and `AddCurrency` writes to it. Any
    importer can change it, with no lock.
  - `GetCurrency` calls `strings.ToUpper` and then a map lookup, so `"usd"` is accepted.
  - `GetCurrencyByNumericCode` ranges over the whole map comparing strings, so a hit costs a scan
    and the numeric code must be a three-digit string (`"008"`).
  - `Currency.Scan` and `Value` store the alphabetic code as text.
  - Its errors are `fmt.Errorf`.

**Gates** (a candidate must pass all; each prints `gate <candidate> <name>: pass|FAIL <why>` from
`TestGates`, which never fails the run):

1. `iso_list_one`: for every code in the committed list one, the candidate's alphabetic and numeric
   lookups find it and agree on the numeric code and the minor units (`N.A.` reported as none). No
   numeric code and no alphabetic code that is in neither list one nor list three answers.
   Withdrawn codes may answer. A probe on 2026-12-01 found that go-money v1.0.15:
   - lacks 21 codes of list one, among them VED, ZWG, XAD, the funds, XTS and XXX;
   - answers for GGP, IMP and JEP, which are in neither list (grepped). Its other 17 codes outside
     list one are withdrawn codes that list three holds, and the gate allows those.
   - gives XAU, XAG and XDR 0 minor units where ISO says `N.A.`.

   **go-money fails.**
2. `numeric_deterministic`: 1000 lookups of each assigned numeric code return the same currency
   every time. go-money holds both ANG and XCG under `"532"`, and its map's order decides which one
   comes back: 2000 calls returned ANG 632 times and XCG 1368 times. **go-money fails.**

**Scored** (median `ns/op` of `-count 5`):

- `NumericHit`: rotates through a slice of every list-one numeric code, with a sink. go-money gets
  its fastest correct input, a three-digit string taken from a table built outside the timer.
- `AlphaHit`: rotates through every list-one alphabetic code, with a sink.

**Recorded, not scored:**

- `NumericMiss` (numeric 1) and `AlphaMiss` (`"AAA"`); neither is in either list (checked against
  the XML).
- For go-money, `NumericHitSprintf`, prima's own `fmt.Sprintf("%03d")` path.
- For this package, `Scan`, `Value`, `MarshalText`, `UnmarshalText` and a JSON round trip of a
  struct with one `Currency`.
- Every benchmark reports allocations.

**The winner** is the gate-passing candidate with the lowest geometric mean of `NumericHit` and
`AlphaHit`. The standard library wins when the median of pkgs ÷ go-money, over three runs one after
another, is at most 1.10 (the founder's rule for `snowflake`, 2026-11-30). A gate failure
disqualifies. A run is set aside only for a reason written down before its numbers are read
(another heavy process, a full disk), and the set-aside run is recorded anyway.

**Known before running:** go-money v1.0.15 fails both gates, from its source and a probe, so the
standard library is chosen by the gates. The timings are still measured and recorded in a "Results"
section, so that a later go-money that passes can be judged by the same rule.

**If go-money ever won:** `Currency`, `Parse`, the encodings and the faults would stay this
package's own code. Only the two lookups would call go-money, behind a check against our table. Its
mutable global table and its case folding would remain, so the gates would have to pass first.

### Results

Measured 2026-12-01 with `just bench currency` (module `tests/bench/currency`), three runs one after
another, on an Apple M5 (darwin/arm64, 10 CPUs), Go 1.26.0, go-money v1.0.15. `go list -m -versions`
ends at v1.0.15; nothing newer exists. The rule above was not changed. No run was set aside: no
reason was written down before the numbers were read. The raw output of the three runs is in
`.superpowers/currency/bench-run-{1,2,3}.txt`, which git ignores.

**Gates** (run 1; each line is `gate <candidate> <name>`):

```text
gate gomoney iso_list_one: FAIL 42 lookups find nothing (BOV by alpha, BOV by numeric, CHE by alpha, CHE by numeric, CHW by alpha, CHW by numeric, COU by alpha, COU by numeric, MXV by alpha, MXV by numeric); 4 answers disagree (XAG minor units 0, want none, XAU minor units 0, want none, 532 is ANG, want XCG, XDR minor units 0, want none); 3 answers for a code in neither list (alpha GGP, alpha IMP, alpha JEP)
gate gomoney numeric_deterministic: FAIL 1 numeric codes vary: 532
finding gomoney list_one_answered: 157 of 178 by numeric code, 157 of 178 by alphabetic code
gate pkgs iso_list_one: pass
gate pkgs numeric_deterministic: pass
finding pkgs list_one_answered: 178 of 178 by numeric code, 178 of 178 by alphabetic code
```

- Runs 2 and 3 print the same lines. The only difference is that go-money's `iso_list_one` names
  "532 is ANG, want XCG" in run 2 but not in run 3, because its map's order decides which of ANG and
  XCG answers for 532 (the same cause as `numeric_deterministic`).
- 42 lookups are 21 list-one codes, each missed by alphabetic and by numeric code: the probe's 21.

**Medians of run 1** (`-count 5`):

| Benchmark | Candidate | ns/op | B/op | allocs/op | |
|---|---|---|---|---|---|
| `NumericHit` | pkgs | 3.50 | 0 | 0 | scored |
| `NumericHit` | go-money | 606.8 | 0 | 0 | scored |
| `AlphaHit` | pkgs | 2.98 | 0 | 0 | scored |
| `AlphaHit` | go-money | 12.79 | 0 | 0 | scored |
| `NumericMiss` | pkgs | 88.71 | 240 | 4 | finding |
| `NumericMiss` | go-money | 1146 | 0 | 0 | finding |
| `AlphaMiss` | pkgs | 46.48 | 112 | 2 | finding |
| `AlphaMiss` | go-money | 11.05 | 0 | 0 | finding |
| `NumericHitSprintf` | go-money | 723.2 | 13 | 1 | finding |

A miss in this package builds a fault, so it allocates (exempt, as above); go-money's `AlphaMiss` is
faster only because it returns `nil` with no error.

go-money's scored `NumericHit` rotation includes its 21 misses (about 12% of the inputs, each a full
map scan of about 1.1 µs), so a real go-money hit costs about 535 ns, from
(178 × 606.8 − 21 × 1146) / 157. The ratio stays about 0.04.

**Scored medians, three runs** (`ns/op`; every scored benchmark made 0 B and 0 allocs in every run):

| Run | pkgs `NumericHit` | pkgs `AlphaHit` | go-money `NumericHit` | go-money `AlphaHit` |
|---|---|---|---|---|
| 1 | 3.50 | 2.98 | 606.8 | 12.79 |
| 2 | 24.09 | 19.30 | 589.1 | 14.84 |
| 3 | 4.91 | 2.67 | 600.6 | 11.85 |

**Scores** (geometric mean of the two medians) and the ratio pkgs ÷ go-money:

| Run | pkgs | go-money | pkgs ÷ go-money |
|---|---|---|---|
| 1 | 3.231 | 88.10 | 0.0367 |
| 2 | 21.56 | 93.50 | 0.2306 |
| 3 | 3.623 | 84.36 | 0.0430 |

The median of the ratios is **0.0430**, below the limit of 1.10.

Run 2 stands out: this package's hits took about seven times as long as in the other runs, and go-money's
`NumericHitSprintf` took 5416 ns against about 700, so something else was probably using the
machine. It stays in the table, because no reason to set it aside was written before its numbers
were read. The verdict does not depend on it: without it the ratios are 0.0367 and 0.0430, and even
run 2's 0.2306 is far below 1.10.

**Verdict.** go-money v1.0.15 fails both gates, so it is disqualified, as the design expected, and
the standard library wins. It would have won the timings as well: its numeric hit scans the map and
costs about 600 ns against about 3.5 ns for an array load, and its alphabetic hit costs about 12 ns
(`strings.ToUpper` and a map lookup) against about 3 ns. The decision rule gave the result the
design foresaw.

**The encodings** (findings, this package only; go-money has nothing to compare with). Measured
2026-12-01 on the same machine and Go version, once, `-count 5` of these five benchmarks alone (not
the three-run protocol, which scores the lookups), with no check that the machine was idle. Medians:

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `Scan` (`int64(214)`) | 2.30 | 0 | 0 |
| `UnmarshalText` (`[]byte("DOP")`) | 2.20 | 0 | 0 |
| `Value` (USD) | 6.25 | 8 | 1 |
| `MarshalText` | 9.67 | 8 | 1 |
| `JSONRoundTrip` (one `Currency` field, `json.Marshal` then `json.Unmarshal`) | 235.0 | 248 | 6 |

The hits the design promises to be allocation-free are. `Value` allocates once because it boxes
an `int64` into a `driver.Value`, and `MarshalText` because it returns a new slice, both exempt.
`Value` is measured with USD (840): the runtime boxes an integer below 256 without allocating, so
DOP (214) would show 0 allocations and hide the cost of the other numeric codes.

#### More candidates (2026-12-01, at the founder's request)

Two candidates were added to `tests/bench/currency`, and our candidate is now labelled by its import
path, `go.g3deon.com/pkgs/currency`, in the gate lines. Its directory stays `pkgs/` (the convention
of `tests/bench/snowflake` and `sqlite`), and `tools/benchtable` labels its tables from the
directory, so the README's table reads `currency/pkgs`, `currency/gomoney`, `currency/xtext` and
`currency/cgo`. The rule above is unchanged and applies to each candidate in turn: a gate failure
disqualifies, and the standard library wins against a gate-passing candidate when the median of
pkgs ÷ candidate over three runs is at most 1.10.

**Candidates.** Same machine and Go as above (Apple M5, darwin/arm64, Go 1.26.0), `-count 5`, three
runs one after another (`just bench currency`), the whole of each run saved in
`.superpowers/currency/bench-candidates-run-{1,2,3}.txt` (git ignores it). The machine was not
verified idle: other sessions were working on it (one `go test -race` was running just before run 2
started), and no run was set aside.

- `go.g3deon.com/pkgs/currency`: this package.
- `github.com/Rhymond/go-money` v1.0.15, as above.
- `golang.org/x/text/currency` v0.44.0, the latest (`go list -m -versions` ends there). The adapter
  answers `ByAlpha` with `currency.ParseISO` and `0, true` when it finds a currency, because x/text
  holds no numeric codes, and `ByNumeric` never finds anything, because it has no lookup by number.
  No numeric path was invented for it. It fails the numeric gate by construction, and its
  `NumericHit` measures a miss: a closure that returns at once.
- `cgo` (directory `cgo/`), the best case for C: the same dense arrays as this package (`infos` by
  numeric code, a table by packed alphabetic code), held in C `static` arrays, one Go to C call per
  lookup. Its tables are filled once at start, outside any timer, from list one as `benchkit` reads
  it, so it holds no currency fact of its own, and it leaves withdrawn codes out (the gates allow
  that). Strings are passed with `unsafe.StringData` and the code returned points into the C table,
  so a lookup allocates nothing. It is a bound for what C could do, not a third-party library: its
  gates pass because its data is the test's. It builds only with cgo (`//go:build cgo`), and its
  tests skip without it, so `just check` passes with `CGO_ENABLED=0` too.

**Gates** (run 1; each line is `gate <candidate> <name>`):

```text
gate go.g3deon.com/pkgs/currency iso_list_one: pass
gate go.g3deon.com/pkgs/currency numeric_deterministic: pass
finding go.g3deon.com/pkgs/currency list_one_answered: 178 of 178 by numeric code, 178 of 178 by alphabetic code
gate gomoney iso_list_one: FAIL 42 lookups find nothing (BOV by alpha, BOV by numeric, CHE by alpha, CHE by numeric, CHW by alpha, CHW by numeric, COU by alpha, COU by numeric, MXV by alpha, MXV by numeric); 3 answers disagree (XAG minor units 0, want none, XAU minor units 0, want none, XDR minor units 0, want none); 3 answers for a code in neither list (alpha GGP, alpha IMP, alpha JEP)
gate gomoney numeric_deterministic: FAIL 1 numeric codes vary: 532
finding gomoney list_one_answered: 157 of 178 by numeric code, 157 of 178 by alphabetic code
gate golang.org/x/text/currency iso_list_one: FAIL 186 lookups find nothing (AED by numeric, AFN by numeric, ALL by numeric, AMD by numeric, AOA by numeric, ARS by numeric, AUD by numeric, AWG by numeric, AZN by numeric, BAM by numeric); 170 answers disagree (AED numeric 0, want 784, AFN numeric 0, want 971, ALL numeric 0, want 8, AMD numeric 0, want 51, AOA numeric 0, want 973, ARS numeric 0, want 32, AUD numeric 0, want 36, AWG numeric 0, want 533, AZN numeric 0, want 944, BAM numeric 0, want 977); 19 answers for a code in neither list (alpha ARL, alpha ARM, alpha BAN, alpha BGM, alpha BGO, alpha BOL, alpha BRZ, alpha CLE, alpha CNH, alpha CNX)
gate golang.org/x/text/currency numeric_deterministic: pass
finding golang.org/x/text/currency list_one_answered: 0 of 178 by numeric code, 170 of 178 by alphabetic code
gate cgo iso_list_one: pass
gate cgo numeric_deterministic: pass
finding cgo list_one_answered: 178 of 178 by numeric code, 178 of 178 by alphabetic code
```

- Runs 2 and 3 print the same lines, except that go-money's `iso_list_one` in run 2 also names
  "532 is ANG, want XCG" (its map's order, as in the first Results).
- x/text's `numeric_deterministic` passes only because nothing answers by number. Its 186 lookups are
  178 numeric ones and 8 alphabetic ones: it holds 170 of list one's 178 codes, and 19 codes that are
  in neither list.

**Medians of run 1** (`-count 5`; every row `ns/op`, `B/op`, `allocs/op`):

| Benchmark | `go.g3deon.com/pkgs/currency` | go-money | `golang.org/x/text/currency` | cgo |
|---|---|---|---|---|
| `NumericHit` (scored) | 3.15, 0 B, 0 | 783.7, 0 B, 0 | 1.87, 0 B, 0 (misses) | 16.44, 0 B, 0 |
| `AlphaHit` (scored) | 3.04, 0 B, 0 | 16.68, 0 B, 0 | 20.87, 0 B, 0 | 17.84, 0 B, 0 |
| `NumericMiss` | 94.95, 240 B, 4 | 1063, 0 B, 0 | 1.66, 0 B, 0 | 16.28, 0 B, 0 |
| `AlphaMiss` | 39.66, 112 B, 2 | 7.18, 0 B, 0 | 14.37, 0 B, 0 | 18.66, 0 B, 0 |

go-money's `NumericHitSprintf` was 657.9 ns, 13 B, 1 alloc in this run. A miss in this package builds a
fault, which allocates (exempt, as above). The other candidates return a bool, so their misses cost
nothing; in `AlphaHit`, x/text's rotation includes its 8 misses.

**Scored medians, three runs** (`ns/op`; every scored benchmark made 0 B and 0 allocs in every run):

| Run | pkgs `NumericHit` / `AlphaHit` | go-money | x/text | cgo |
|---|---|---|---|---|
| 1 | 3.15 / 3.04 | 783.7 / 16.68 | 1.87 / 20.87 | 16.44 / 17.84 |
| 2 | 2.87 / 2.52 | 716.8 / 12.99 | 1.86 / 20.90 | 15.30 / 20.41 |
| 3 | 2.75 / 2.47 | 557.8 / 11.47 | 1.90 / 20.92 | 15.20 / 16.11 |

**Scores** (geometric mean of the two medians) and the ratio pkgs ÷ candidate:

| Run | pkgs | go-money | pkgs ÷ go-money | x/text | pkgs ÷ x/text | cgo | pkgs ÷ cgo |
|---|---|---|---|---|---|---|---|
| 1 | 3.094 | 114.3 | 0.0271 | 6.254 | 0.4947 | 17.13 | 0.1806 |
| 2 | 2.693 | 96.50 | 0.0279 | 6.238 | 0.4317 | 17.67 | 0.1524 |
| 3 | 2.606 | 79.99 | 0.0326 | 6.300 | 0.4136 | 15.65 | 0.1665 |
| **median ratio** | | | **0.0279** | | **0.4317** | | **0.1665** |

These ratios differ from the first Results (0.0430 for go-money) because this is a separate set of
three runs; the machine's noise moves go-money's numeric hit between 558 and 784 ns.
x/text's score is not a comparison: it is disqualified, and its `NumericHit` is a miss.

**Verdict.** go-money and x/text fail the gates and are disqualified, as the design expected for
go-money and as the adapter makes certain for x/text. The two candidates that pass the gates are this
package and cgo, and this package is faster, with a median ratio of 0.1665 against a limit of 1.10:
a lookup through a Go to C call costs about 15 ns here, six times a lookup that stays in Go. The standard library wins. Against
x/text the ratio is 0.4317 even without the gate, because its alphabetic parse is 20.9 ns.

**Memory** (findings; Apple M5, Go 1.26.0, measured once after the timing runs, no timing running).

*Heap at start.* `TestMemory` runs `runtime.GC()` twice, reads `runtime.MemStats` (`HeapAlloc`,
`HeapObjects`), does one lookup by numeric code and one by alphabetic code, and reads it again. Each
candidate is its own test binary, so the numbers include its package initialization; `baseline/` is
the same binary with no currency library, so the difference is what a library costs. Three runs
(`.superpowers/currency/memory-runs.txt`), median, from this command in `tests/bench/currency`:
`for i in 1 2 3; do go test -count=1 -v -run TestMemory ./... 2>&1 | grep memory; done`. `RunMemory`
also forgets the XML lists before it measures, so the numbers do not change when `TestGates` runs
first in the same binary (checked: the starts of `-run 'TestGates|TestMemory'` are within about
7 KiB of a `TestMemory`-only run). The difference from the baseline moved by about
5 KiB between runs of the same candidate, so differences of that size are noise:

| Candidate | `HeapAlloc` at start | `HeapObjects` | after one lookup of each | difference from baseline at start |
|---|---|---|---|---|
| baseline (no library) | 263,176 | 347 | 263,192 | 0 |
| `go.g3deon.com/pkgs/currency` | 258,432 | 349 | 258,448 | about 0 (noise: -4.6 KiB) |
| go-money | 302,400 | 1,324 | 302,432 | +39,224 bytes, +977 objects |
| `golang.org/x/text/currency` | 265,736 | 356 | 265,912 | about 0 (+2.5 KiB) |
| cgo | 273,016 | 380 | 273,144 | +9,840 bytes (not the C arrays, which are not on this heap) |

- go-money builds its `currencies` map, about a thousand objects, at package initialization, so its
  cost is on the heap in every program that imports it.
- This package's two arrays are initialized data in the binary, not heap, and no lookup builds
  anything: nothing is lazy. The same holds for x/text's tables.
- cgo's arrays are C `static` memory (zero-filled `bss`), outside Go's heap, so `MemStats` does not
  see them. They are `infos` 1000 × 4 B, `has_info` 1000 × 4 B and the alphabetic table 17,576 × 2 B:
  **43,152 bytes** (`sizeof`, printed by `TestMemory`).
- `Sys` (what the runtime has asked the system for) was 8.8 to 14.0 MB in every candidate and varied
  between runs of the same candidate more than between candidates, so it is not a finding.

*Static size.* `tests/bench/currency/probe/<candidate>/main.go` makes one lookup by numeric code and one
by alphabetic code (x/text only the second) and prints the result with `println`. `baseline` prints
the argument count and nothing else. Built with `go build -trimpath -ldflags="-s -w"`, cgo on:

| Binary | Bytes | Delta from baseline |
|---|---|---|
| baseline | 1,454,626 | 0 |
| `go.g3deon.com/pkgs/currency` | 1,863,090 | +408,464 |
| go-money | 1,539,762 | +85,136 |
| `golang.org/x/text/currency` | 1,876,338 | +421,712 |
| cgo | 1,462,578 | +7,952 |

- **Most of this package's delta is not its tables.** `probe/fault` defines one fault code and makes
  one fault with `fault.New`, as this package's miss path does, which pulls in `fmt`, `reflect` and
  `log/slog`. It is 1,761,298 bytes, +306,672 over the baseline, and `fault` is what any G3deon
  program already links. The package itself adds 101,792 bytes over that: its two tables, 75,152
  bytes, and 26,640 bytes of code, the 257 names and linker metadata, which were not split further.
- Its tables, as `go tool nm -size -sort size` reports them in the unstripped probe:
  `currency.infos` **40,000 bytes** (1000 entries of 40 bytes) and `currency.byAlpha` **35,152 bytes**
  (17,576 entries of 2 bytes), 75,152 bytes together, both in initialized data (`D`). They are the
  "about 40 KiB and 34 KiB" the design estimated.
- cgo's file delta is small because its probe fills one currency, and its arrays are `bss`, which a
  file does not hold: the same 43,152 bytes exist in memory (in `nm`: `_infos` 4,000, `_has_info`
  4,000, `_by_alpha_table` 35,152). A C library with the data compiled in would carry about the
  size of this package's tables.
- x/text is the largest of the four. This was not investigated further.

*Per call.* `B/op` and `allocs/op` are in the run-1 table above: a hit allocates nothing in any
candidate; this package's misses allocate (a fault), the others' do not.

## Files

```text
currency/go.mod             module go.g3deon.com/pkgs/currency, go 1.26.0; require go.g3deon.com/pkgs/fault v0.1.0, no replace
currency/go.sum             its checksums
currency/doc.go             package doc, the 903 table, the usage block copied from Example
currency/faults.go          the three codes
currency/currency.go        Currency, info, Parse, FromNumeric, accessors
currency/encoding.go        AppendText, MarshalText, UnmarshalText, Value, Scan
currency/table.go           generated; never edited by hand
tools/currencytable/        the generator package: command.go (Command: the flags -one, -three, -previous,
                            -allow, -out), read.go, table.go, render.go; iso4217/list-one.xml, iso4217/list-three.xml
tools/cmd/currencytable/    main.go: calls currencytable.Command
tests/units/tools/          currencytable_test.go (+ testdata/currencytable/ fixtures)
tests/units/currency/       go.mod, currency_test.go, table_test.go, encoding_test.go, allocs_test.go, fuzz_test.go, example_test.go
tests/bench/currency/       go.mod, go.sum, benchkit/, pkgs/, gomoney/
docs/superpowers/handoff/currency.md  what the founder adds after merging
```

No integration module (no server), no fx or OpenTelemetry module (nothing to wire).

(round 2) Round 2 adds `currency/amount.go` and `currency/amount_text.go`, and changes others. Its
"Files" section lists them.

## Calls made by the lead engineer

- **`Currency` is a named `uint16` holding the numeric code**, not a struct: 2 bytes, comparable,
  and the column's value is the type's value. Every attribute comes from the table by index.
- **The alphabetic code is the wire form**, not the numeric one. API clients, payment providers and
  people read `"DOP"`, and prima's `AmountInput` already took the alphabetic code. The numeric code
  is the storage form, because the column is an integer.
- **Dense arrays**, not maps or `switch`: no `init()`, no hashing, a hit is a load.
- **Three faults instead of prima's one.** `90301` stays the client's. Encoding an invalid value
  (`90302`) and reading an unknown row (`90303`) are the program's, so they are `Internal`.
- **The zero value is refused by every encoder.** `sql.Null[Currency]` and `omitzero` carry
  absence.
- **`String()` shows `Currency(<n>)` for an invalid value**, so a log line exposes the bug instead
  of printing nothing.
- **Generated constants for every code** (`currency.DOP`), so tests and code never write `214`. A
  code that ISO withdraws keeps its constant. Only a reassignment or a code gone from both lists
  removes a constant, and the generator refuses that without `-allow`.
- **The allocation test does not call `t.Parallel()`.** `testing.AllocsPerRun` counts every
  goroutine's allocations, and a top-level test that is not parallel runs while every parallel test
  is paused. Under `-race` the hits still allocate nothing (probe, Go 1.26.0, darwin/arm64), so the
  test runs with `-race` as everything else does. If a later Go adds allocations under `-race`, the
  test module gets a `race`-tagged constant that skips it, and the benchmark's `allocs/op` remains
  the check.
- **The XML is committed in `tools/`**, and the generator is a `tools` command run by a `just`
  recipe. It is not `go generate`: `go run` from inside `currency/` cannot reach another module's
  command.
