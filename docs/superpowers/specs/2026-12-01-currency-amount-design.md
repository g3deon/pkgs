# currency, round 2: Amount, lowercase codes, compact tables

Status: Proposed 2026-12-01, built on the defaults below, pending the founder's approval. It records
the founder's rulings of 2026-12-01 on round 1's open items. Round 1 is
`docs/superpowers/specs/2026-12-01-currency-design.md`, and this document changes it only where it
says so. Plan: `docs/superpowers/plans/2026-12-01-currency-amount.md`.

## The founder's rulings (2026-12-01)

These settle round 1's "Open for the founder". Round 1's design now points here.

1. **Amounts: an `Amount` type inside `currency`, now, before `v0.1.0` is tagged.** It holds minor
   units as an `int64` plus a `Currency`. Its fault codes start at `90304`. (Round 1's item 1 is
   settled as (b).)
2. **Withdrawn codes:** in the table, marked `Withdrawn()`. This was the default; nothing changes.
3. **Minor units of withdrawn codes:** none. This was the default; nothing changes.
4. **`Parse` accepts lowercase.** `"usd"` reads as USD, and the text written is always uppercase.
   The zero-allocation hit must stay. The founder left mixed case (`"Usd"`) to the design, which
   accepts it: any three ASCII letters, folded to uppercase. See "Lowercase codes".
5. **532 follows ISO (XCG).** This was the default; nothing changes.
6. **Compact the tables to about 45 KB**, with no API change. The founder's sketch is a small
   numeric index into a dense table of the 257 rows, "or the best layout you find for ~45 KB or
   less". It is accepted only if the benchmark shows that a hit costs less than 1 ns more than
   today's. If it fails that rule, today's layout stays and the reason is recorded. See "Compact
   tables".

## Open for the founder

The build proceeds on each default. Changing one changes only what its item names.

1. **JSON member names.** The brief proposed `{"minor":150025,"currency":"DOP"}`. Prima's code uses
   another name. Its HTTP DTOs (`amountBody`, `moneyBody`, `moneyResponse` in quotes, policies,
   payments, orders and integrations) and its event payloads (`broker_publisher.go`: `money{AmountMinor,
   Currency}`) all write `amountMinor`. So does G3deon's architecture guide (`events.md`: "money as
   `{"amountMinor": 150000, "currency": "USD"}`").
   - (a) **`{"amountMinor":150025,"currency":"DOP"}`**: prima's clients and consumers need no change.
   - (b) `{"minor":150025,"currency":"DOP"}`: shorter, but every prima contract and event changes.

   **Default: (a).**
2. **`amountMinor` above 2^53.** A JavaScript client reads a JSON number as a float64, so it is
   exact only up to 2^53 − 1 = 9,007,199,254,740,991. That is 90,071,992,547,409.91 in a currency
   with two digits and 900,719,925,474.0991 in one with four (CLF). Go reads and writes the whole
   `int64` exactly.
   - (a) **A JSON number, the whole `int64` range.** This is prima's contract today. An amount above
     2^53 is out of any realistic range for these programs, and a JS client loses precision only
     there. (go-money's own JSON is worse: it reads `amount` through a `float64` even in Go.)
   - (b) A JSON string (`"amountMinor":"150025"`), as IDs travel (`http.md`: IDs leave as strings).
     It is exact everywhere, but every client changes.
   - (c) A number, with `Amount` refusing |minor| > 2^53 − 1 everywhere: in `NewAmount`, in
     arithmetic, in JSON. This narrows the type below `int64`, unlike the brief's "overflow of
     int64". A stored row written by another program above the limit would then fail to read.

   **Default: (a).**
3. **`IsZero`.** `encoding/json`'s `omitzero` calls a type's `IsZero() bool` when it has one, and
   otherwise compares with the zero value. go-money's `IsZero` means "the amount is 0".
   - (a) **No `IsZero` method.** `omitzero` then leaves out only the zero `Amount` (no currency), so
     a DOP 0.00 tax is still written. "The amount is 0" is `a.Sign() == 0`. A go-money `IsZero` call
     ported as it is fails to compile, so its meaning cannot change silently.
   - (b) `IsZero` means `minor == 0`, as in go-money. Then `omitzero` drops a DOP 0.00 field from
     every response.
   - (c) `IsZero` means "no currency", as in `time.Time`. A ported go-money call then compiles with
     the other meaning.

   **Default: (a).** A test pins it (plan, Task 5).
4. **Table layout.** Sizes are the arrays' bytes, as `go tool nm -size` reports them; names and
   codes are string data in every layout.

   | Layout | Arrays | Bytes |
   |---|---|---|
   | Today | `infos [1000]info` + `byAlpha [17576]uint16` | 40,000 + 35,152 = **75,152** |
   | (a) **Built:** dense rows, two-level alphabetic index | `byNumeric [1000]uint16` + `infos [258]info` + `byPrefix [676]uint8` + `byAlpha [194][26]uint16` | 2,000 + 10,320 + 676 + 10,088 = **23,084** |
   | (b) The founder's sketch: dense rows, flat alphabetic index | `byNumeric [1000]uint16` + `infos [258]info` + `byAlpha [17576]uint16` | 2,000 + 10,320 + 35,152 = **47,472** |
   | (c) (a) with 6-byte rows, names and codes in one string each | `byNumeric` + `[258]` rows of 6 bytes + `byPrefix` + `byAlpha` | 2,000 + 1,548 + 676 + 10,088 = **14,312** |

   - (b) is 46.4 KiB, above "about 45 KB" (the founder's estimate). `byAlpha` alone is 74% of it, so
     getting below 45 KB means compacting `byAlpha` too. (a) does that. Today's codes use 193
     distinct first two letters, so the second level needs 193 blocks of 26 entries plus an empty
     block 0, and `Parse` makes one more dependent load.
   - (c) saves another 8.8 KB. `Code` and `Name` would then slice a string, and the generator would
     write offsets. Not built: 8.8 KB is not worth that code.

   **Default: (a)**, if it passes the rule. If only `AlphaHit` fails the rule, the build falls back
   to (b). If `NumericHit` fails, it keeps today's layout. Either way the result is recorded (see
   "Compact tables").
5. **Which operations.** Built: `Add`, `Sub`, `Compare`, `Sign`, `SameCurrency` and `Split`. Of
   these, prima calls only `Add` (once) and `SameCurrency` (twice) on money, plus `Equals` (`==`
   here). `Sub`, `Compare` and `Split` have no caller in prima today (grepped, below). They are in
   because the brief asks for them and they are small.
   - (a) **These six.** `Neg`, `Abs`, `Mul` by an integer and `Allocate` by ratios can each be added
     later without breaking anything. Prima's tax and premium arithmetic uses `big.Rat` with its own
     rounding (`integrations/domain/amount.go`), which belongs to the domain.
   - (b) Also `Neg`, `Abs` and `Mul(n int64)`, all checked for overflow.
   - (c) Without `Split` (and its panic), until a program needs it.

   **Default: (a).**

## What prima does with amounts

Evidence for the API, read-only (`/Users/eliasrosario/Dev/prima/deployables/api/internal`, grepped
2026-12-01, `_test.go` files excluded). The brief's counts are on the left, "Found" counts the calls
on a go-money value, and "Raw" counts every match of the method's name.

The brief's figures match the raw name counts. Those include `strings.Split`, `time.Time.IsZero`,
atomic counters' `Add` and `cmp.Compare`, which are not money. The design keeps `Split`, which the
brief asks for, though prima does not call it today.

| go-money call | Brief | Found | Raw | Where |
|---|---|---|---|---|
| `Amount()` | 19 | 18 | 18 | DTOs, events, repositories, `list_quotes.go`'s sort |
| `IsZero` | 15 | 0 | 19 | every `IsZero` found is on `time.Time` or a domain struct |
| `Add` | 11 | 1 | 10 | `quotes/domain/quote.go:148`: premium + tax must equal total |
| `Split` | 4 | 0 | 4 | all four are `strings.Split` |
| `Compare` | 3 | 0 | 5 | `list_quotes.go` compares `Amount()` with `cmp.Compare` |
| `SameCurrency` | 2 | 2 | 2 | `quote.go:234`, `quote_sql_repository.go:303` |
| `Equals` | 1 | 1 | 1 | `quote.go:149` (and 3 integration tests) |
| `Allocate`, `Multiply`, `Subtract`, `Display`, `AsMajorUnits`, `NewFromFloat` | — | 0 | | |

- **Storage:** two columns. One is `<name>_minor INTEGER` and the other is `currency INTEGER`, the
  numeric code. Several amounts of one row share one currency column: a quote's `total_minor`,
  `premium_minor` and `tax_minor` (the last two nullable) use one `currency`, and the repository
  refuses mixed currencies (`quoteCurrency`).
- **Clients send** `{amountMinor, currency}` with the alphabetic code (`AmountInput`, `amountBody`).
  The domain refuses an unknown currency, a negative amount and, for a total, zero (`parseAmount`).
- **Major-unit text** appears once: `integrations/domain/engine_case.go`'s `unitsText` writes
  `125000050` with 2 digits as `1250000.50` for an insurer's engine. Reading an insurer's decimals
  (`minorFromText`) rounds half away from zero through `big.Rat`. That is a domain rule, and it stays
  there.

## Lowercase codes

`Parse` and `UnmarshalText` (and so JSON, and map keys) accept any three ASCII letters, in any case,
and fold them to uppercase. `"usd"`, `"Usd"` and `"uSD"` read as USD. `Code`, `String`, `AppendText`
and `MarshalText` always write uppercase.

- **The check** is one mask and one range test per byte: `u := b &^ 0x20`, then `'A' <= u && u <= 'Z'`.
  Clearing bit 5 maps exactly `A`–`Z` and `a`–`z` into `A`–`Z`. Every other byte lands outside that
  range: `` ` `` becomes `@`, `{` becomes `[`, and digits and bytes above `0x7F` stay outside. The
  index is computed from `u`. Nothing new is allocated, and the hit stays allocation-free.
- **No Unicode folding.** `strings.ToUpper`, `strings.EqualFold` and `unicode` are never used:
  `EqualFold` folds U+212A KELVIN SIGN (`"K"`, three bytes) to `k`, and U+017F LATIN SMALL
  LETTER LONG S to `s`. Both are refused by the byte check above.
- **The reason** `Not three uppercase letters` becomes `Not three letters`. `currency` is untagged
  (`v0`), so nothing published changes. It is a change for any test that reads the text.
- **A JSON map** with both `"usd"` and `"USD"` as keys holds one key: `encoding/json` stores the later
  value, as it does for any repeated key. This is recorded, not refused.

## Compact tables

**The rule, written 2026-12-01 before any number of the new layout exists:**

- **What is compared.** Today's layout is the tree at commit `449ed44`. The new one is the
  candidate layout. Both are measured with `tests/bench/currency`'s `pkgs` candidate:
  `NumericHit`, which looks the row up three times (`FromNumeric`, `MinorUnits`, `Code`), and
  `AlphaHit`, which is `Parse` and `Numeric` and never reads a row.
- **How.** One session on one machine. Ten pairs. Each pair runs
  `go test -run '^$' -bench 'NumericHit|AlphaHit' -benchmem -count 1 ./pkgs/` once in a copy of
  `449ed44` and once in the worktree. Odd pairs start with today's layout and even pairs with the
  new one, so order does not favour either. The recorded medians of round 1 are not used: identical
  code measured 2.75 to 3.50 ns, and once 24 ns, between sessions (round 1's Results). That spread
  would decide a 1 ns rule by itself. This refines the brief's "today's numbers" to "today's code,
  measured beside the new code".
- **The statistic.** For each benchmark, the median over the ten pairs of (new − today) in `ns/op`.
- **It passes** when both medians are below **1.00 ns**, and the new layout's `allocs/op` is 0 in
  every run.
- **Setting aside.** A pair is set aside only for a reason written down before its numbers are read.
  Before each pair, `ps` shows another `go`, `just` or benchmark process, for example. A set-aside
  pair is recorded anyway, and another pair replaces it, up to 15 pairs in all. With fewer than ten
  kept pairs, the result is "not measured": stop and report.
- **If it fails.** If `AlphaHit` fails and `NumericHit` passes, layout (b) is built (dense rows, flat
  `byAlpha`, so `Parse` is today's code) and measured by the same rule. If `NumericHit` fails, the
  dense rows themselves cost too much: today's layout stays, Task 1's commit is reverted, and the
  numbers are recorded. In every case the outcome is written in "Results" below.

The lowercase change also moves `AlphaHit`, so the compaction is measured before it (plan, Task 2,
before Task 3).

**Layout (a), as generated in `currency/table.go`:**

```go
// byNumeric holds the row of each numeric code; 0 is no currency.
var byNumeric = [1000]uint16{8: 1, /* ALL */ ...}

// infos holds one row per currency, sorted by numeric code; row 0 is empty.
var infos = [258]info{
	1: {code: "ALL", name: "Lek", minor: 2}, // 008
	...
}

// byPrefix holds the block of each first two letters, at (a-'A')*26 + (b-'A'); 0 is no code.
var byPrefix = [676]uint8{...}

// byAlpha holds the numeric code of each code, at [block][c-'A']; block 0 is empty.
var byAlpha = [194][26]uint16{...}
```

- **Lookups.**
  - `Parse`: `byAlpha[byPrefix[i]][c]`. A prefix that no code uses reads block 0, which is all
    zeros, so a miss needs no extra branch.
  - `FromNumeric` and `Scan`: `byNumeric[n] != 0`.
  - The accessors: `&infos[byNumeric[c]]` for `c < 1000`, and `&infos[0]` otherwise.
- **The type `info` does not change.** `table.go` holds `info` rows, as it does today, so the
  accessors and `currency.go` change only in `info()` and the two lookups.
- **The generator** refuses a table with more than 255 prefixes, which `uint8` cannot index. Today
  there are 193, and the most possible is 676. It also sizes `infos` and `byAlpha` from the data, so
  a new code grows them.
- **The `-previous` guard** reads code ↔ numeric code from the `<CODE> Currency = <n>` constants
  instead of `infos`. Both layouts declare one constant for every row. So the first regeneration
  can read today's flat `table.go`, and every later one the new file. A generated file has always
  declared exactly the constants of its rows, so the guard's meaning does not change.
- **The cgo candidate** in `tests/bench/currency` keeps the flat arrays. It is a bound for C, not a
  copy of this package.

## Amount

### The API

```go
// Amount is a sum of money: a whole number of the currency's minor units (cents for DOP) and the
// Currency. It is a 16-byte value. Two Amounts are equal with == when they hold the same minor units
// in the same currency. The zero Amount has no currency: it is not valid. Add, Sub, Compare and every
// encoder refuse it, and Split gives n zero Amounts.
type Amount struct {
	minor int64
	cur   Currency
}

// NewAmount is minor units of c. Any int64 is accepted, negative ones included: the sign is the
// domain's rule. c must be valid (ErrInvalidValue otherwise), so an Amount is either valid or zero.
// Withdrawn currencies and those without minor units are accepted, so every stored row reads.
func NewAmount(minor int64, c Currency) (Amount, error)

// ParseAmount reads major units as decimal text, such as "1500.25" for DOP: an optional "-", one
// or more ASCII digits, then optionally "." and 1 to MinorUnits digits. There is no float, no
// rounding, no exponent, no "+", no spaces and no grouping. ErrInvalidAmount otherwise, never
// holding the text. A currency without minor units is refused ("No minor units").
func ParseAmount(major string, c Currency) (Amount, error)

func (a Amount) Minor() int64        // the minor units; 0 for the zero Amount
func (a Amount) Currency() Currency  // the currency; Currency(0) for the zero Amount
func (a Amount) Valid() bool         // a has a currency: it is not the zero Amount
func (a Amount) Sign() int           // -1, 0 or +1 by minor units; 0 for the zero Amount
func (a Amount) SameCurrency(b Amount) bool // both valid and in one currency

// Add and Sub return a ± b. Different currencies: ErrCurrencyMismatch. A zero operand:
// ErrInvalidValue. A result outside int64: ErrOverflow, never a wrapped value.
func (a Amount) Add(b Amount) (Amount, error)
func (a Amount) Sub(b Amount) (Amount, error)

// Compare is -1, 0 or +1 as a is less than, equal to or greater than b. It fails as Add does.
func (a Amount) Compare(b Amount) (int, error)

// Split divides a into n parts that sum exactly to a. Each part is a/n truncated toward zero. The
// remainder's |a mod n| minor units are added one each, with a's sign, to the first parts. So the
// parts differ by at most one minor unit, and the first ones are the largest in absolute value:
// DOP 1.00 in 3 is 0.34, 0.33, 0.33, and -1.00 is -0.34, -0.33, -0.33. The zero Amount splits into
// n zero Amounts. It panics when n < 1: n is the caller's constant, never input (as ids.ParseList's
// max).
func (a Amount) Split(n int) []Amount

// AppendMajor appends the major units as decimal text, with exactly MinorUnits digits after the
// point ("1500.25", "-0.05", "1500" for JPY). It is false, and b is unchanged, when a is zero or its
// currency has no minor units (XAU, a withdrawn code).
func (a Amount) AppendMajor(b []byte) ([]byte, bool)

// String is for logs: "1500.25 DOP", and "150025 minor units of BGN" when AppendMajor is false.
// For the zero Amount it is "0 minor units of Currency(0)", which shows the bug.
func (a Amount) String() string

// JSON is {"amountMinor":150025,"currency":"DOP"}.
func (a Amount) MarshalJSON() ([]byte, error)  // ErrInvalidValue for the zero Amount
func (a *Amount) UnmarshalJSON(b []byte) error // see "JSON"; *a unchanged on failure
```

There is no `IsZero` (Open item 3), no `Equal` (`==` is exact), no `MarshalText` (a JSON object, not
a string) and no `Scan` or `Value` (an Amount spans two columns: see "database/sql").

### The zero Amount

Fields are unexported, so the only invalid `Amount` is `Amount{}`. Every constructor, `NewAmount`,
`ParseAmount` and `UnmarshalJSON`, refuses an invalid currency.

| Call | With `Amount{}` |
|---|---|
| `Valid()` | `false` |
| `Minor()`, `Sign()` | `0` |
| `Currency()` | `Currency(0)` |
| `SameCurrency(x)` | `false`, for every `x`, `Amount{}` included |
| `Add`, `Sub`, `Compare` (either side zero) | `ErrInvalidValue`, `numericCode=0` |
| `Split(n)` | `n` zero Amounts |
| `AppendMajor(b)` | `b, false` |
| `String()` | `"0 minor units of Currency(0)"` |
| `MarshalJSON()` | `ErrInvalidValue`. With `omitzero`, the field is left out without calling it |
| `a == currency.Amount{}` | `true`: this is how a program asks "absent?" |

A zero operand is the program's bug (a required amount nobody set), so it is `90302`, `Internal`,
the same code as encoding a zero `Currency`. It is never a client's `400`.

### Currencies without minor units, and withdrawn ones

`NewAmount`, arithmetic, `Split` and JSON accept them, because a stored BGN row must still read
(ruling 3 gives BGN no minor units). Only the major-unit text forms need the digits: `ParseAmount`
refuses (`No minor units`), and `AppendMajor` returns false. A use case that must refuse such
currencies checks `c.Withdrawn()` or `c.MinorUnits()`.

### Arithmetic

- **Overflow is checked, never wrapped.** `Add`: `s := a + b`, then overflow when
  `(s > a) != (b > 0)`. `Sub` is the same check on `a - b` with `b < 0`. That is one compare and one
  branch, which the benchmark records. `math/bits` is not needed for `int64`.
- **Mismatch before overflow:** the order of checks is zero operand, then currency, then range.
- **Split** cannot overflow. With `n = 1` the one part is `a`. With `n ≥ 2` a part is `a/n` or one
  minor unit further from zero, at most `|a|/2 + 1` in magnitude, which fits in `int64` (even for
  `math.MinInt64`). It allocates its slice, and `n` parts cost `16·n` bytes. A caller splitting into a number taken from
  input bounds it first, as `ids.ParseList` makes its caller do.
- **No division, no rates, no rounding.** A rate needs a rounding rule, and that rule is the domain's
  (prima's `roundHalfAway`).

### Text

- **Major text, written:** `AppendMajor` writes the sign, the integer part, `.`, and exactly
  `MinorUnits` digits, with no grouping and no symbol. It uses a `uint64` magnitude so that
  `math.MinInt64` formats correctly. For `d = 0` there is no point.
- **Major text, read:** `ParseAmount` is strict.
  - It accepts `-?[0-9]+(\.[0-9]{1,d})?`, where `d` is `MinorUnits`. Fewer digits than `d` are
    padded: `"1500.2"` DOP is 150020 minor units and `"1500"` is 150000. Leading zeros are read.
  - It refuses more digits than `d` (`Too many decimals`, with pair `minorUnits`): rounding is a
    domain rule. It refuses `"1500."`, `".5"`, `"+1"`, `"1e3"`, `" 1"`, `"1,500"` and `"-"` (all
    `Not a decimal number`), the empty string (`Empty`), anything outside `int64` (`Out of range`,
    found while accumulating, so a long text stops early) and a currency without minor units
    (`No minor units`).
  - An invalid `c` is `ErrInvalidValue`: the currency is the program's to supply.
- **Locale formatting is out of scope:** symbols, grouping and decimal commas are the frontend's
  (round 1's non-goal). `String` is for logs. `AppendMajor` is for a machine that wants a decimal
  (prima's `unitsText`).

### JSON

`{"amountMinor":150025,"currency":"DOP"}`: the integer as a JSON number (Open items 1 and 2), the
currency as `Currency` writes it.

- **`MarshalJSON`** appends `{"amountMinor":`, the integer, `,"currency":"`, the code and `"}`
  into one new slice (exempt: it must return one).
  - The zero Amount is `ErrInvalidValue`. `encoding/json` wraps it ("json: error calling
    MarshalJSON for type …"), and `fault.Is` finds it through the wrapper (probed).
  - An optional amount is `omitzero` (or a pointer). With `omitzero`, a DOP 0 field is written as
    `{"amountMinor":0,"currency":"DOP"}` and an `Amount{}` field is left out, although `Amount` has
    a `MarshalJSON` (probed).
- **`UnmarshalJSON`** has two paths, and a body takes the first that fits.
  - **The canonical fast path** reads the body by hand (`readCanonicalAmount`): an object whose only
    members are `amountMinor` and `currency`, spelled so (case-sensitive) and each once, in either
    order; the first an integer in `int64` (no fraction, no exponent, no leading zero); the second a
    string of printable ASCII with no escape that `Parse` accepts (so `"dop"` is canonical); JSON
    whitespace between the tokens and around the object. It does no `json.Valid` and builds no
    `Decoder`: it is allocation-free. It never decides a refusal: anything else, a refused currency
    included, is handed whole to the path below.
  - **The fallback** decodes with an inner `json.Decoder` with `DisallowUnknownFields`, into
    `struct{ AmountMinor *int64 \`json:"amountMinor"\`; Currency *Currency \`json:"currency"\` }`.
    Every refusal comes from here, unchanged, so every error keeps `encoding/json`'s type, field
    path and text. A body with a refused currency has been through `Parse` once on the fast path
    before it falls back, so its failure builds the fault twice: 14 allocations for
    `{"amountMinor":5,"currency":"XYZ"}` against 12 before the fast path (measured with
    `testing.AllocsPerRun`), 2 more on a path that already allocates (accepted).
  - **Why two paths.** The first version had only the decoder. A review measured it
    (`json.Valid` 58 ns; the inner `Decoder` 347 ns, 992 B and 10 allocations; about 410 ns in all)
    and the founder ranks performance first, so the canonical body, which is nearly every body, was
    given the hand-written path (about 21 ns, 0 allocations, called directly). The decoder stays for
    everything else because its errors are the contract (`httpserver` names the field from them).

  It sets `*a` only when both members are present and valid. Every row of this table was probed
  with Go 1.26.0 on 2026-12-01. The `Missing` rows were not: they are this package's own checks.
  Two probes were run. The first used a stand-in type, for `null`, the type errors and their
  `Field`, unknown members and case-insensitive names. The second used a stand-in `Amount` over the
  real `currency.Currency`, for `90301` unwrapped through the inner decoder, the zero Amount's
  marshal error, and `omitzero`:

  | Input | Result |
  |---|---|
  | `{"amountMinor":150025,"currency":"DOP"}` (or `"dop"`) | DOP 1500.25 |
  | `null` | `encoding/json` does call `UnmarshalJSON` for `null` (unlike `UnmarshalText`). By convention it is a no-op: `*a` is unchanged, a new struct's field stays zero, and the domain refuses it as missing |
  | `{"amountMinor":1.0,…}`, `1e3`, `"150025"`, `9223372036854775808` | the inner `*json.UnmarshalTypeError`, returned as it is. Under json v1 (Go 1.26, or Go 1.27 with `GOEXPERIMENT=nojsonv2`) `encoding/json` prefixes the outer path, so its `Field` is `premium.amountMinor` and `httpserver` answers `400 90102` with `Fields{"premium.amountMinor": "Wrong type"}`; under json v2 (Go 1.27 by default, the repository's Go since 2026-12-05) it does not, so the method's `Field` is `amountMinor`; `httpserver` and `messaging` name no field on json v2, for any type (the decoder's `Field` is not a reliable path; lead engineer, 2026-12-05, after the exact-rule check JZ-1 to JZ-10): there is no pair, `httpserver` answers `Fields{"body": "Wrong type"}` and `messaging` leaves out `field`, for an `Amount` and for every other type (json v1 keeps `premium.amountMinor`). Decided (lead engineer, on the founder's delegation, 2026-12-05): no pair on json v2. A pair that stops at the holder (`premium`) or keeps the full path on json v2 would need a decode the package controls, or a new exported method; neither is planned until a client needs the name |
  | `[1]`, `"x"`, `1` (not an object) | the same type error, with `Field` `premium` under json v1 and empty under json v2 (`httpserver` answers `body`) |
  | `{"amountMinor":5,"x":1}` | the inner `json: unknown field "x"` error, as it is. `httpserver` answers `Unknown field`, `field=x`, without the outer path |
  | `{"currency":"DOP"}`, `{"amountMinor":null,"currency":"DOP"}` | `ErrInvalidAmount`, `reason=Missing amountMinor` |
  | `{"amountMinor":5}` | `ErrInvalidAmount`, `reason=Missing currency` |
  | `{}` | `ErrInvalidAmount`, `reason=Missing amountMinor` (checked first) |
  | `{"amountMinor":5,"currency":"XYZ"}` | `90301` from `Currency`, unwrapped |
  | `{"AMOUNTMINOR":5,"currency":"DOP"}` | accepted: `encoding/json` matches member names case-insensitively, as it does for every body `httpserver` decodes |

  A fault passes through `httpserver/decode.go` as it is, so `90306` and `90301` reach the client
  without naming the field, as round 1's `90301` already does for a `Currency` field. A request DTO
  that wants a field-level message keeps `{amountMinor int64; currency string}` and builds the
  Amount in the domain, as prima's `parseAmount` does. Response DTOs and event payloads take
  `currency.Amount` directly, which replaces prima's five copies of `amountBody`.
- **Allocation:** `MarshalJSON` allocates its slice and is exempt. `UnmarshalJSON` of a canonical body
  is allocation-free (`allocs_test.go` asserts it, for the plain body and for the spaced one with the
  members reversed and a lowercase code); off the fast path it allocates, and is exempt there, as is
  every failure that builds a fault.

### database/sql

An Amount is two columns, so it is neither a `Scanner` nor a `Valuer`. The package adds nothing for
SQL. `Minor()`, `Currency()` (already a `Valuer` and `Scanner`) and `NewAmount` are enough, and no
step allocates (`Currency.Value` boxes an `int64` above 255, which round 1 exempts).

One amount, one currency column:

```go
// write: Currency.Value refuses Currency(0), so a zero Amount fails the insert (90302).
values := qb.M{"total_minor": order.Total.Minor(), "currency": order.Total.Currency()}

// read
var (
	minor int64
	cur   currency.Currency
)
if err := row.Scan(&order.ID, &minor, &cur); err != nil {
	return domain.Order{}, err // an unknown numeric code is 90303, Internal
}
if order.Total, err = currency.NewAmount(minor, cur); err != nil {
	return domain.Order{}, err // cannot fail after a successful Scan
}
```

Several amounts sharing one currency column, two of them nullable (prima's quote):

```go
// write: the domain has checked SameCurrency; a zero optional Amount writes NULL.
values := qb.M{
	"total_minor":   q.Total.Minor(),
	"premium_minor": sql.Null[int64]{V: q.Premium.Minor(), Valid: q.Premium.Valid()},
	"tax_minor":     sql.Null[int64]{V: q.Tax.Minor(), Valid: q.Tax.Valid()},
	"currency":      q.Total.Currency(),
}

// read
var (
	total        int64
	premium, tax sql.Null[int64]
	cur          currency.Currency
)
err = row.Scan(&total, &premium, &tax, &cur)
q.Total, err = currency.NewAmount(total, cur)
q.Premium, err = optionalAmount(premium, cur)
q.Tax, err = optionalAmount(tax, cur)

// optionalAmount is the repository's own three lines: NULL is the zero Amount.
func optionalAmount(minor sql.Null[int64], c currency.Currency) (currency.Amount, error) {
	if !minor.Valid {
		return currency.Amount{}, nil
	}
	return currency.NewAmount(minor.V, c)
}
```

- **A bad row** fails in `Currency.Scan` with `90303` (`Internal`). The minor column is a plain
  `int64`, which `database/sql` converts. `NewAmount` after a successful `Scan` cannot fail. Its
  error exists for the zero `Currency`, and it would be `90302`, `Internal` too. A bad row is never
  a client's `400`, which keeps round 1's split between `90301` and `90303`.
- **Why no helper type** (such as `AmountColumns{Minor, Currency}` with `Scan` targets): the
  shared-currency row does not fit a pair of columns, and the simple case is two `Scan` targets and
  one call.

### Faults (module 903, continued)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90304` | `ErrCurrencyMismatch` | `InvalidArgument` | The amounts are in different currencies | `currency`, `otherCurrency` (alphabetic codes from the table, never text given) |
| `90305` | `ErrOverflow` | `InvalidArgument` | The amount is out of range | `operation`: `Add`, `Sub` |
| `90306` | `ErrInvalidAmount` | `InvalidArgument` | Invalid amount | `reason`: `Empty`, `Not a decimal number`, `Too many decimals`, `Out of range`, `No minor units` (from `ParseAmount`); `Missing amountMinor`, `Missing currency` (from `UnmarshalJSON`); `minorUnits` (with `Too many decimals`); never the text given |

`90302` (`ErrInvalidValue`) gains these sources: `NewAmount` and `ParseAmount` given an invalid
`Currency`, `Add`, `Sub` and `Compare` with a zero operand, and `MarshalJSON` of the zero Amount.
Its pair stays `numericCode`. `90301`'s `Not three uppercase letters` becomes `Not three letters`.

- `90304`, `90305` and `90306` reach clients as they are. In both arithmetic faults the operands
  usually come from a request: a premium in USD for a total in DOP, or minor units near 2^63. A use
  case that combines stored amounts checks `SameCurrency` first, or wraps the fault in an
  `Internal` code of its own.
- `90302` and `90303` stay the program's (`Internal`, `12`).
- `UnmarshalJSON`'s type errors and unknown members are `encoding/json`'s own errors. `httpserver`
  answers them as `90102`.

### Allocation and speed

- **Allocation-free on success** (tested with `testing.AllocsPerRun`, under `-race`, in the
  non-parallel allocation test): `NewAmount`, `Minor`, `Currency`, `Valid`, `Sign`,
  `SameCurrency`, `Add`, `Sub`, `Compare`, `AppendMajor` into a buffer with room, `ParseAmount`, and
  `UnmarshalJSON` of a canonical body.
- **Exempt:**
  - `Split`: one allocation, its slice.
  - `String`: a new string.
  - `MarshalJSON`: one new slice.
  - `UnmarshalJSON` off the canonical fast path: the inner decoder. A canonical body is not exempt:
    it is on the allocation-free list.
  - Every failure, which builds a fault.
- **Targets** (findings, not gates; a miss is reported, not failed):
  - `Add`, `Sub` and `Compare` at most about 2 ns;
  - `ParseAmount` and `AppendMajor` of `"1500.25"` at most about 20 ns.
- **Size:** `unsafe.Sizeof(Amount{})` is 16 (probe), against go-money's `*Money`: an 8-byte pointer
  to a 16-byte heap `Money` (an `int64` and a `*Currency`), so one allocation per amount.

### The benchmark (findings, measured, not scored)

Amounts are not chosen between libraries: the founder ruled that `Amount` lives in this package.
The benchmark records the cost against go-money v1.0.15, which `tests/bench/currency` already
requires. It adds benchmarks to `pkgs/` and `gomoney/` with the same names, so `tools/benchtable`
lines them up. x/text and cgo have no amounts.

| Benchmark | pkgs | go-money | Like for like? |
|---|---|---|---|
| `AmountNew` | `NewAmount(150025, DOP)` | `money.New(150025, money.DOP)` | yes; go-money allocates |
| `AmountAdd` | `a.Add(b)` | `a.Add(b)` | yes |
| `AmountSub` | `a.Sub(b)` | `a.Subtract(b)` | yes |
| `AmountCompare` | `a.Compare(b)` | `a.Compare(b)` | yes |
| `AmountSplit3` | `a.Split(3)` | `a.Split(3)` | yes |
| `AmountFormat` | `AppendMajor(buf[:0])` | `Display()` | **no**: `Display` adds the symbol and grouping |
| `AmountParse` | `ParseAmount("1500.25", DOP)` | `NewFromFloat(1500.25, "DOP")` | **no**: go-money has no text parser, and this goes through a float |
| `AmountJSONRoundTrip` | one `Amount` field | one `*money.Money` field | shape differs (`amount`/`currency`, read through `float64`) |

`TestAmountMemory` in each candidate prints `unsafe.Sizeof` of one value, and the heap growth
(`runtime.MemStats.HeapAlloc`, after `runtime.GC()`) of a slice of 1,000,000 amounts: `[]Amount`
for pkgs, `[]*money.Money` made with `money.New` for go-money.

## Results

### The compact-table rule

- **Date and machine.** 2026-12-01, Apple M5 (10 cores), macOS (Darwin 27.0.0), Go 1.26.0 darwin/arm64.
  Today's layout is `449ed44`, copied to a directory outside the worktree; the new one is layout (a)
  as committed in `5183c6a`. The copy of `449ed44` passed `TestGates` before the pairs ran (the eight lines the run printed are in
  `gates-old.txt`; the full output was not kept).
- **Sizes** (ELF build, `GOOS=linux GOARCH=arm64`, `go tool nm -size`; macOS over-reports because it
  measures the gap to the next symbol): `byNumeric` 2,000, `infos` 10,320, `byPrefix` 676, `byAlpha`
  10,088, so 23,084 bytes against 75,152.
- **The machine was not idle.** It was the founder's Mac with other sessions running `go test` and
  `just check` (a `password.test` and a `database.test` appeared during the run). Load average 2.8 to
  4.3 throughout, and background apps (Discord, WindowServer) used CPU all the time. The first run
  of the loop set aside pairs 1 to 3 back to back, all for `password.test`, burning three of the
  fifteen pairs in 30 seconds. It was stopped after pair 4 and restarted with a wait: before each pair,
  the script waits until no `go`, `just`, compiler or `*.test` process uses more than 5% of a CPU for
  three checks 5 s apart, and only then writes `ps`'s top five and "keep" or "set aside" to the
  notes, and runs the pair. A process that starts during a pair is not seen, and pairs 7 and 13 were
  set aside for `database.test` that appeared just before. The decisions were made by the script
  from `ps` alone, before any number was read. Raw output and the notes: `.superpowers/currency/ab/`
  (ignored), with the two scripts that ran: `run-v1-pairs-1-4.sh` is the first loop, rewritten from
  the text the session wrote because the file itself was overwritten (it is `run-v2-pairs-5-on.sh`
  without the wait and the start variables), and `run-v2-pairs-5-on.sh` is the file that ran pairs 5
  to 15.
- **Every pair** (`ns/op`, `-count 1`; difference is new − today):

| Pair | Order | Decision | NumericHit today | NumericHit new | difference | AlphaHit today | AlphaHit new | difference |
|---|---|---|---|---|---|---|---|---|
| 1 | old first | set aside (password.test running) | 2.653 | 2.985 | +0.332 | 2.579 | 2.477 | -0.102 |
| 2 | new first | set aside (password.test running) | 3.172 | 4.389 | +1.217 | 3.494 | 3.154 | -0.340 |
| 3 | old first | set aside (password.test running) | 3.211 | 3.406 | +0.195 | 2.507 | 2.745 | +0.238 |
| 4 | new first | kept | 2.772 | 2.954 | +0.182 | 2.457 | 2.415 | -0.042 |
| 5 | old first | kept | 2.572 | 2.950 | +0.378 | 2.288 | 2.411 | +0.123 |
| 6 | new first | kept | 2.780 | 2.940 | +0.160 | 2.591 | 2.663 | +0.072 |
| 7 | old first | set aside (database.test running) | 2.577 | 2.973 | +0.396 | 2.370 | 2.434 | +0.064 |
| 8 | new first | kept | 2.717 | 3.034 | +0.317 | 2.310 | 2.502 | +0.192 |
| 9 | old first | kept | 2.579 | 2.973 | +0.394 | 2.320 | 2.407 | +0.087 |
| 10 | new first | kept | 2.818 | 2.952 | +0.134 | 2.275 | 2.444 | +0.169 |
| 11 | old first | kept | 2.591 | 2.942 | +0.351 | 2.346 | 2.408 | +0.062 |
| 12 | new first | kept | 2.615 | 2.955 | +0.340 | 2.496 | 2.830 | +0.334 |
| 13 | old first | set aside (database.test running) | 2.474 | 2.958 | +0.484 | 2.293 | 2.413 | +0.120 |
| 14 | new first | kept | 2.559 | 2.946 | +0.387 | 2.330 | 2.411 | +0.081 |
| 15 | old first | kept | 2.570 | 2.941 | +0.371 | 2.326 | 2.547 | +0.221 |

- **The medians of the ten kept pairs** (4, 5, 6, 8, 9, 10, 11, 12, 14, 15):
  - `NumericHit`: **+0.345 ns** (today about 2.6 ns, new about 2.95 ns), so about 13% slower, for the
    extra load of `byNumeric` before the row;
  - `AlphaHit`: **+0.105 ns** (today about 2.33 ns, new about 2.43 ns).
  - `allocs/op` is 0 in every new run.
- **Verdict: passes.** Both medians are below 1.00 ns and every allocation count is 0. The spread
  between pairs (+0.13 to +0.39 on `NumericHit`, -0.04 to +0.33 on `AlphaHit`) is well under the
  limit, and the set-aside pairs, which were not used, point the same way except pair 2 (+1.217),
  which ran under a `password.test` at 100% of a core, which is what the rule sets aside.
- **Built:** layout (a), as committed in `5183c6a`. Not measured: the variant with `byAlpha` declared as
  `[256][26]uint16` (which removes `parse`'s bounds check on the block, for +3,224 bytes). `AlphaHit`
  is 0.9 ns under its limit, so nothing justifies it. The fallback to layout (b) is not taken, and
  Open item 4 and round 1's "(round 2)" note on `table.go` already name layout (a).

### The Amount benchmark

Findings, measured, not scored. This is the second run, made after the canonical fast path of
`UnmarshalJSON` (`f4964a3`) and with `AmountSub` added. The first run (`c167839`) is described at the end
only for what it got wrong.

- **Date and machine.** 2026-12-01, Apple M5 (10 cores), macOS (Darwin 27.0.0), Go 1.26.0 darwin/arm64,
  go-money v1.0.15. One `just bench currency` run (`-count 5`), and three runs of `TestAmountMemory`.
  Raw output is in `.superpowers/currency/` (ignored): `amount-bench2.txt`, `amount-memory2.txt` and
  `amount-load2.txt`.
- **The machine was not idle, but it was not loaded by builds.** It was the founder's Mac with other
  sessions open. Before the run (23:55) the load average was 3.10 (1 minute), and after it (23:59) 3.12.
  The six busiest processes, each time:
  - before: Discord's renderer 32.7% of a core, `coreaudiod` 12.6%, `VTEncoderXPCService` 3.9%,
    `VTDecoderXPCService` 3.4%, the Wi-Fi driver 3.2%, `cliproxyapi` 2.8%;
  - after: Discord's renderer 29.3%, `coreaudiod` 12.2%, the Wi-Fi driver 3.3%, `VTEncoderXPCService`
    3.1%, `VTDecoderXPCService` 2.9%, `cliproxyapi` 2.4%.

  No `go`, `just`, compiler or `*.test` process was among them; I did not watch between the two. Nothing
  was set aside. Most rows moved by under 5% between the five runs; the exceptions are pkgs's `AmountAdd`
  (8.7%), `AmountSub` (7.6%) and `AmountFormat` (5.7%), and go-money's `AmountParse` (7.9%) and
  `AlphaHit` (6.0%). The ranges are in the raw file.
- **Medians of five runs** (`ns/op`, `B/op`, `allocs/op`). "pkgs" is
  `go.g3deon.com/pkgs/currency`.

| Benchmark | pkgs | go-money | Like for like? |
|---|---|---|---|
| `AmountNew` | 1.64 ns, 0 B, 0 allocs | 16.13 ns, 16 B, 1 alloc | yes; go-money allocates |
| `AmountAdd` | 2.03 ns, 0 B, 0 allocs | 26.72 ns, 32 B, 2 allocs | yes |
| `AmountSub` | 1.94 ns, 0 B, 0 allocs | 26.82 ns, 32 B, 2 allocs | yes (`Subtract`) |
| `AmountCompare` | 1.86 ns, 0 B, 0 allocs | 1.65 ns, 0 B, 0 allocs | yes |
| `AmountSplit3` | 10.60 ns, 48 B, 1 alloc | 39.89 ns, 72 B, 4 allocs | yes |
| `AmountFormat` | 8.92 ns, 0 B, 0 allocs | 91.40 ns, 56 B, 5 allocs | **no**: go-money's `Display` adds the symbol and grouping |
| `AmountParse` | 6.01 ns, 0 B, 0 allocs | 23.80 ns, 16 B, 1 alloc | **no**: go-money has no text parser, and `NewFromFloat` goes through a float |
| `AmountJSONRoundTrip` | 496.2 ns, 376 B, 8 allocs | 938.0 ns, 1,017 B, 25 allocs | shape differs (`amountMinor`/`amount`, read as `int64`/through `float64`) |

  Compared to go-money: `AmountNew` 9.9 times faster, `AmountAdd` 13.2 times, `AmountSub` 13.8 times,
  `AmountSplit3` 3.8 times, `AmountJSONRoundTrip` 1.9 times (with 8 allocations against 25).
  - **`AmountCompare`** is the one row where go-money is faster: 1.65 against 1.86 ns, so pkgs is 0.20 ns
    slower (0.10 ns in the first run). The ranges do not touch (1.653 to 1.658 against 1.855 to 1.866),
    so it is not noise. pkgs's `Compare` also checks that neither operand is the zero Amount, which
    go-money's does not. Both are under the 2 ns target.
  - **`AmountJSONRoundTrip`** is `json.Marshal` and `json.Unmarshal` of a struct with one field. The
    fast path took pkgs from 940 ns, 1,369 B and 18 allocations (first run) to 496 ns, 376 B and 8. What
    remains is `encoding/json`'s own work around the two methods (its own scan of the body and its
    buffers); it was not profiled. Called directly, `UnmarshalJSON` of a canonical body costs about
    21 ns and no allocation (`f4964a3`).
  - **go-money's round trip** was 938 ns here with a spread of 4.1%. The first run's 1,649 ns was load: its
    best of five was 993 ns and its worst 2,281 ns. So the speedup shown above (1.9 times) is the
    fast path's alone: in the first run, pkgs's 940 ns and go-money's best 993 ns were a tie.

- **Memory** (median of three runs of `TestAmountMemory`; unchanged by the fast path, and the same as the
  first run's):
  - `memory go.g3deon.com/pkgs/currency amount_size 16 bytes`
  - `memory go.g3deon.com/pkgs/currency amounts_1e6 heap 16007184 objects 2` (the three runs: 1, 2 and 8
    objects, the runtime's own)
  - `memory gomoney amount_size 16 bytes` (the `Money` behind the pointer; the slice also holds an
    8-byte pointer to each)
  - `memory gomoney amounts_1e6 heap 24024864 objects 1000025`

  A million amounts cost 16.0 MB and a few objects in a `[]currency.Amount`, against 24.0 MB and a
  million objects in a `[]*money.Money`: 1.5 times the heap, and a million things for the collector to
  trace.
- **Targets** (findings, not gates):
  - `Add` at most about 2 ns: **met**, 2.03 ns (1.91 to 2.09 over five runs; the first run's median was
    1.87). It is on the line, and "about" is what the target says.
  - `Sub` at most about 2 ns: **met**, 1.94 ns (1.91 to 2.05). `Sub` has `Add`'s exact shape (the same
    pair check, one checked operation, one new `Amount`), so the two should and do agree; the 0.09 ns
    between them is inside the spread of either.
  - `Compare` at most about 2 ns: **met**, 1.86 ns.
  - `ParseAmount` of `"1500.25"` at most about 20 ns: **met**, 6.01 ns. `AppendMajor` of the same
    amount: **met**, 8.92 ns.
- **The lookups of `pkgs`, after Task 3's lowercase change** (finding, not a rule; the same run, medians
  of five):

| Benchmark | Median ns/op | Range | Allocs/op | Compact table before the mask (Results above, new layout) |
|---|---|---|---|---|
| `NumericHit` | 2.92 | 2.92 to 2.98 | 0 | about 2.95 |
| `AlphaHit` | 2.48 | 2.47 to 2.48 | 0 | about 2.43 |
| `NumericMiss` | 77.41 | 77.17 to 77.88 | 4 (240 B) | not recorded there |
| `AlphaMiss` | 39.09 | 38.85 to 39.18 | 2 (112 B) | not recorded there |

  The mask costs about 0.05 ns on `AlphaHit` (2.48 against 2.43), and `NumericHit`, which does not read
  `Parse`, is where it was. These are two runs in two sessions, not a pair, so they show that nothing
  moved by more than a tenth of a nanosecond, not the size of the smaller move. The two misses build a
  fault, which is why they allocate; neither is in a hot path.
- **The first run** (`c167839`, before `f4964a3`, without `AmountSub`) is superseded, and several of its
  statements were wrong. Its load was 4.01 before and 3.30 after, and its busiest processes were not the
  same before and after: before, Discord's renderer 34.9%, `coreaudiod` 13.6%, `claude` 11.9%, Discord's
  helper 11.3%, WindowServer 8.9% and `t3` 8.2%; after, Discord's renderer 30.7%, `coreaudiod` 11.8%,
  Discord's helper 9.8%, WindowServer 6.7%, `eligibilityd` 5.3% and `cliproxyapi` 4.2%. It gave
  `Compare` as noise (it is 0.10 to 0.20 ns), it gave go-money's JSON median (1,649 ns) as if it were
  measured, and its lookups (`NumericHit` 3.25, `AlphaHit` 2.62) were higher than these, most likely from its
  higher load. It also said every other row varied by under 5%, which go-money's `AmountCompare` (5.8%) did not.

## Files (round 2)

```text
currency/currency.go          Parse folds case; info() and the lookups read the new arrays
currency/encoding.go          fromStored reads byNumeric
currency/amount.go            Amount, NewAmount, Minor, Currency, Valid, Sign, SameCurrency, Add, Sub, Compare, Split
currency/amount_text.go       ParseAmount, AppendMajor, String, MarshalJSON, UnmarshalJSON
currency/faults.go            90304-90306
currency/doc.go               Parse's case rule, the 903 table, Amount, the usage block
currency/table.go             regenerated: byNumeric, infos, byPrefix, byAlpha
tools/currencytable/          render.go (layout a), read.go (the guard reads constants), table.go (prefix limit)
tests/units/tools/currencytable_test.go  reads the new layout; old-layout previous; prefix limit
tests/units/currency/         amount_test.go, amount_text_test.go, and changes to currency_test.go, encoding_test.go,
                              blind_test.go (lowercase only), allocs_test.go, fuzz_test.go, example_test.go
tests/bench/currency/         pkgs/ and gomoney/: the Amount benchmarks and TestAmountMemory
docs/superpowers/handoff/currency.md  updated for round 2
```

## Calls made by the lead engineer

- **Unexported fields and a validating constructor**, so the only invalid Amount is the zero one.
  Every method then needs one check (`cur != 0`), not a table lookup.
- **`NewAmount` returns an error** rather than panicking or accepting anything. A `Currency` from
  `Parse`, `Scan` or a constant is always valid, so in practice the error is the zero `Currency`.
- **Any `int64`, any sign.** Prima refuses negatives in `parseAmount`, but that is its domain's rule.
  A refund or an adjustment is negative.
- **`==` for equality.** `Amount` is comparable, so a separate `Equal` would only repeat it. Different
  currencies are simply not equal, with no error. `Compare` fails on a mismatch, because "less than"
  across currencies has no answer.
- **The mismatch and the overflow are `InvalidArgument`.** See "Faults" for why, and for how a use
  case that combines stored amounts makes them `Internal`.
- **`Split` panics on `n < 1`** and returns no error: the zero Amount splits into zero Amounts, and
  nothing else can fail.
- **`AppendMajor` returns a bool**, like `MinorUnits`. "This currency has no minor units" is not a
  fault: on the server it is the program's choice of form, not anyone's mistake.
- **`String` puts the number first** (`"1500.25 DOP"`). It is for logs, as SI units are written.
- **No SQL helper type.** The shared-currency row shows why.
- **Lowercase is folded with a byte mask**, never `unicode`, so `Parse` stays a load and a few
  compares, and the Kelvin sign cannot read as `K`.
