# ids: design

Status: approved by the founder, 2026-11-30, as proposed (one function, the element rule of
`snowflake.Parse`, faults of module `917`).

## Intent

Programs receive lists of IDs as text: `GET /users?ids=12,7,99`, a CSV column, a setting. Each one
today splits, trims and parses by hand, and each gets a different rule (signs, spaces, zero,
repeats, no cap). `ids` reads such a list once, strictly, with a cap, and answers a fault the HTTP
edge sends to the client as it is.

**Goals:** one call turns a comma-separated list into `[]int64`, refusing anything that is not
exactly a list of canonical positive IDs; a cap the caller chooses, enforced before the list is read
item by item, so a 1 MiB query string costs one scan; an ID valid alone (`snowflake.Parse`) is valid
in a list and the other way round.
**Non-goals:** generating IDs (`snowflake`); IDs that are not positive integers (UUIDs, tokens);
lists in JSON bodies (a JSON array of `snowflake.ID` already does it).
**Anti-goals:** a fault pair holding the text given (it is a client's input); depending on
`snowflake` (the domain keeps `int64`, and `ids` must not pull a generator in); a default cap.

## The API

Module `go.g3deon.com/pkgs/ids`; standard library and `go.g3deon.com/pkgs/fault`.

```go
// ParseList reads a comma-separated list of 1 to max positive IDs and returns them in the order
// they first appear, repeats dropped.
func ParseList(raw string, max int) ([]int64, error)
```

### Rules

- **Items** are split on `,` only. Each item is the canonical decimal text of a positive `int64`:
  ASCII digits only, no sign, no leading zero, no spaces, from `1` to `9223372036854775807`. This is
  `snowflake.Parse`'s rule (design `2026-11-30-snowflake-design.md`), copied, not imported.
- **Empty input** (`""`) is `ErrInvalidList` with `reason=Empty`. An empty item (`"1,,2"`, `"1,"`,
  `",1"`) is `reason=Empty item`.
- **The cap counts raw items**, repeats included, and is checked first: the number of items is one
  more than the number of commas, so `ParseList` counts commas and refuses with `ErrTooManyIDs`
  before it parses anything. `"1,1,1"` with `max=2` is refused.
- **`max < 1`** is a programming error: `ParseList` panics with a plain message (the cap is a
  constant in the caller, never input).
- **Repeats** are dropped after the first; the result keeps first-appearance order. The result is
  never empty when the error is nil.
- **The first bad item decides** the fault: items are checked left to right, and `index` is its
  zero-based position among the raw items.

### Faults (module 917)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91701` | `ErrInvalidList` | `InvalidArgument` | Invalid ID list | `reason`: `Empty`, `Empty item`, `Not a decimal number`, `Out of range`; `index` (not with `Empty`); never the text given |
| `91702` | `ErrTooManyIDs` | `InvalidArgument` | Too many IDs | `count`, `max` |

`Out of range` is a number above `9223372036854775807` or `0`; a leading zero (`007`) is
`Not a decimal number`, exactly as `snowflake.Parse` reports them. Both reach clients as they are
(`400 {"code":91701,...}`).

## Benchmarks

`ids` has no library to choose, so `tests/bench/ids` measures `ParseList` at 1, 10, 100 and 1000
items, a list of repeats and a refused list at the cap; the results are in the root README
(founder, 2026-11-30: every package's benchmark results go in the README, not only in its design).

## Calls made by the lead engineer

- The cap is checked by counting commas before splitting, so the refusal of an oversized list
  allocates only the fault.
- `ParseList` scans the string by hand (no `strings.Split`): one pass, one allocation for the
  result and one for the set of seen IDs when there is more than one item.
- `max < 1` panics instead of returning a fault: the cap is the caller's constant, so a bad one is
  a programming error found by the first test that calls it, never a client's mistake.
- `0` is `Out of range` and `007` is `Not a decimal number`, as `snowflake.Parse` reports them (the
  first draft of this design said `Not a decimal number` for `0`; aligned with the published
  package while building).
- The unit test module requires `snowflake` (with `replace`) so a fuzz test can compare the item
  rule with `snowflake.Parse`; `ids` itself does not import it. The founder may overturn this.
