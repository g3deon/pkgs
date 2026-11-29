# fieldmask: design

Status: approved by the founder, 2026-11-29. No `Copy`; embedded structs are refused (founder).

## Intent

A `PATCH` names the fields it changes in `?updateMask=name,ship.city` (AIP-134; G3deon's HTTP guide,
`references/http.md`): masked fields take the body's value or clear, fields the mask does not name
are left alone, and a missing or unknown mask is `400`. `fieldmask` is the part of that which knows
nothing about HTTP: a mask of dot-separated paths over a struct's JSON names, checked against a type,
asked which fields it names, and applied to a value so that only the named fields survive.

It is a rewrite from scratch, in pkgs' style, of G3deon's `go.g3deon.com/fieldmask` v1.0.0, keeping
what it does (the table below says what is kept, changed and dropped, and why). Its errors are faults
of module `916`. `httpserver`, built after it, is its first caller.

**Goals:** a typo in a mask is a `400` that names the bad path, never a silent clear; paths are the
names a client sees in the JSON; no allocation per request once a type has been seen.
**Non-goals:** HTTP (reading `updateMask`, the "missing mask" answer: `httpserver`); copying the
named fields from one value into another (see the questions); paths through slices or maps, `*`
wildcards, back-quoted segments (AIP-161's escaping); protobuf `FieldMask`.
**Anti-goals:** a mask that silently ignores a path it cannot resolve; a mask whose paths disagree
with the JSON a client sends; a cycle check that refuses ordinary types.

## The old library

Learned by reading `go.g3deon.com/fieldmask@v1.0.0` and running it (its suite, its benchmark and
probes on a copy). "Observed" marks what a probe showed rather than what its docs claim.

| Behaviour of v1.0.0 | Here | Why |
|---|---|---|
| Paths are dot-separated; a segment is the field's `json` name (the part before `,`), or the Go field name when the tag has no name; `json:"-"` and unexported fields cannot be named; matching is exact and case-sensitive | **Kept** | The client's names. Case-insensitive matching (as `encoding/json` decodes) would let two spellings mean one field |
| `Apply` zeroes every field the mask does not name, descends into a struct field named by a sub-path, leaves unexported and `json:"-"` fields alone | **Kept**, as `Keep` | The operation itself |
| `New` drops empty and blank paths and duplicates, keeping the order | **Kept**, and each path is trimmed (v1 kept `" name"` as given) | A list built by a client (`a, ,b`) is still a list |
| An empty mask: `Apply` does nothing, even to a nil value | **Kept**, except that the value is still checked (`91602`) | No mask is not "keep nothing"; a bad value is a bug whether or not a mask came |
| Type descriptions cached per type, safe for concurrent use | **Kept** | Reflection once per type |
| A nil, non-pointer or non-struct value is an error | **Kept**, as fault `91602` (`Internal`) | A caller's bug, not a client's |
| A path that names nothing is ignored (observed: `nonexistent` zeroes every field and returns nil) | **Changed**: `91601` (`InvalidArgument`) listing every bad path; the value is left unchanged | On a `PATCH`, ignoring a typo clears the fields the client meant to set |
| A path through a scalar (`name.x`) is ignored and `name` is zeroed (observed) | **Changed**: an unknown path | Same reason |
| A sub-path through a `*struct` field (`home.city`) panics, nil or not (observed: `reflect: call of reflect.Value.Field on ptr Value`); a sub-path into a struct that is the first field (`ship.city` with `Ship` at offset 0) is never applied, because the visited-address check takes the field for its parent (observed) | **Changed**: it descends through a non-nil pointer, a nil pointer stays nil, wherever the field sits | Bugs, not behaviour |
| Cycle protection: a recursive type (`Next *Node`) is refused at first use; two sibling fields of the same struct type (`Home, Work Address`) are also refused as "circular" (observed) | **Changed**: no cycle check at all | A type is described one level at a time and a walk follows the mask's paths, which are finite; recursive types and pointer cycles in a value just work |
| `HasPath(p)`: `p` or a path under it is named | **Changed**: `Touches(p)` (`p`, a path under it, or a path above it is named) and `Covers(p)` (`p` or a path above it is named) | An update needs `Covers`: with mask `ship`, `ship.city` takes the body's value, which `HasPath` answered "no" |
| An embedded struct is a field named after its type (`Base.ID`) | **Changed**: refused with `91603` (`Internal`) unless it is exported and has a `json` name | `encoding/json` promotes its fields (`ID`), so v1's paths disagreed with the JSON; refusing is loud, guessing is not (question 2) |
| Exported `Paths` field with a `json` tag, `Normalize`, `GetPaths` | **Changed**: an immutable `Mask` value, `Paths()` returns a copy, `New` normalizes | One way to make a mask; nobody edits one in place |
| `RemovePaths` | **Dropped** | The request type is the allow-list: a field a client may not change is not in it, so `Check` refuses its path |
| `HashAny` | **Dropped** | A misspelt loop over `HasPath` |
| `IsUnexpectedKindError`, `IsCircularReferenceError`, `IsFieldProcessingError`, sentinel errors | **Dropped** | Faults and `fault.Is` |
| A cache of zero values | **Dropped** | `reflect.Value.SetZero` allocates nothing |
| `String()` as `FieldMask{Paths: a, b}` | **Changed**: `a,b`, the form `Parse` reads | A mask prints as it travels |

Baseline (v1.0.0's own benchmark, Apple M5): `Apply` of 3 paths on a 4-field struct, 291 ns/op,
400 B/op, 6 allocs/op; it splits the paths on every call.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| A `Mask` holding its paths as a tree, built once by `New`/`Parse`; one-level type descriptions cached per type; `Keep` walks the tree and the value together | A walk is bounded by the mask, so no cycle check; nothing allocated per call once the type is cached; the mask is type-free, so `httpserver` parses before it knows the body's type | **Recommended** |
| v1's shape: paths as strings split on every call, a whole-type description built recursively with a cycle check | Simple to port; allocates per call; the cycle check refuses sibling fields of one type and recursive types | Rejected |
| A mask compiled for one type (`fieldmask.For[T](paths)`, precomputed field indexes) | The fastest walk, `Keep(*T)` typed; but parsing needs the type, and the API doubles (a typed and an untyped mask) | Rejected: more API for a walk the benchmark should show is already cheap |

## The API

Module `go.g3deon.com/pkgs/fieldmask`; standard library and `fault`. No fx or OpenTelemetry module:
nothing in it needs them.

```go
type Mask struct{ /* the normalized paths and their tree: unexported, immutable */ }

func New(paths ...string) (Mask, error) // trims each path, drops blank ones and duplicates (first wins)
func Parse(list string) (Mask, error)   // a comma-separated list, as in ?updateMask=name,ship.city

func (m Mask) Paths() []string          // a copy, in the order given; nil when empty
func (m Mask) String() string           // "name,ship.city"; "" when empty; Parse(m.String()) has the same paths
func (m Mask) IsEmpty() bool

func (m Mask) Covers(path string) bool  // path, or a path above it, is named: its value comes from the mask's source
func (m Mask) Touches(path string) bool // path, a path under it, or a path above it is named: something in it changes

func (m Mask) Check(v any) error        // every path names a field of v's type; v is a struct or a pointer to one (nil allowed)
func (m Mask) Keep(v any) error         // Check, then zero every field of *v the mask does not name
```

The zero `Mask` is the empty mask. A `Mask` is safe for concurrent use.

### Paths

- A path is one or more segments joined by `.`. A path with an empty segment (`a..b`, `.a`, `a.`) or
  a `,` is malformed: `New` and `Parse` fail with `91601`, `Fields{<path>: "Malformed path"}`, every
  malformed path at once. Nothing else is refused by syntax: `*` and `a b` are names, which `Check`
  then refuses when no field has them.
- `Parse` splits on `,` and hands the pieces to `New`, so `" name , ship.city ,"` is two paths.
- Redundant paths are kept as given (`ship`, `ship.city`); `ship` covers `ship.city`.
- `Covers` and `Touches` match whole segments: `name` covers neither `na` nor `names`. An empty mask
  covers and touches nothing.

### Naming a field

For each struct type a path passes through:

- An exported field is named by its `json` tag's name (the part before the first `,`), or by its Go
  name when the tag is absent or has no name (`json:",omitempty"`).
- A field tagged exactly `json:"-"` and every unexported field that is not an embedded struct cannot
  be named and are never changed.
- An exported embedded field with a `json` name is a field like any other; an exported embedded field
  of a non-struct type with no `json` name is named after its type (`encoding/json` does the same).
  An embedded struct or `*struct` with no `json` name, exported or not, makes the type unsupported
  (`encoding/json` would promote its fields). So does an unexported embedded struct or `*struct`
  even with a `json` name (reflect cannot set it, so `Keep` could neither clear it whole nor make
  the struct a `*struct` points to). Both are `91603`, at the first `Check` or `Keep` with a
  non-empty mask whose path walks into the type, whether or not a path names that field. A type is
  described only where a path walks into it: a path that stops at a field (`inner`) does not
  describe the field's type, `inner.name` does. When a mask walks into several unsupported types,
  the one reported is the first by path in sorted order, so the answer does not change between runs.
- Two nameable fields with the same name in one struct (`A` tagged `json:"a"` and `B` tagged
  `json:"a"`; or an untagged `Name` beside one tagged `json:"Name"`) make the type unsupported too
  (`91603`, naming the second): `encoding/json` drops both when both are tagged and keeps the tagged
  one otherwise, and a path could not say which field it means.
- A path goes on past a segment only when that field is a struct or a pointer to a struct; anything
  else (slice, map, interface, scalar, `**struct`) ends it, and a further segment is unknown.

### Check and Keep

- `Check` looks only at types: `Check((*T)(nil))` and `Check(T{})` both work, so a mask can be
  checked before there is a value. Every path that names nothing (no such field, or a segment after a
  field that cannot be passed through) is in one `91601` fault, `Fields{<path>: "Unknown field"}`,
  with the context pair `type` (the struct's `reflect.Type` string, `fieldmask_test.order`). `v` not
  a struct or pointer to one (`nil`, `42`, `[]T{}`, `**T`): `91602` with the pair `type`.
- `Keep` needs a non-nil pointer to a struct (else `91602`). It runs `Check` first and changes
  nothing when that fails. Then, at each struct along the walk: a field the mask names whole is kept;
  a field with no path in or under it is set to its zero value (a pointer to `nil`, a slice or map to
  `nil`); a field named only by sub-paths is walked into, through a pointer when it is one, and a nil
  pointer stays nil. An empty mask keeps everything; only the value's kind is checked (`91602`).
- `Keep` changes what `v` points to, through pointers too: it is meant for a value the caller owns,
  such as a request body just decoded.
- `Check` allocates nothing once the types are cached when the mask is valid (`Keep` runs it on every
  request); only a failure builds path strings.
- Fault context carries type and field names only, never field values.

### What httpserver calls

`httpserver.UpdateMask(c, &req)` (named in `references/http.md`; designed with `httpserver`) is
expected to be:

1. `fieldmask.Parse(c.Query("updateMask"))`, returning its fault unchanged;
2. when the mask `IsEmpty()` (absent, empty, or only commas and blanks such as `?updateMask=,`),
   `httpserver`'s own `901xx` `InvalidArgument` fault with `Fields{"updateMask": "Required"}`
   (`fieldmask` does not know the parameter's name, and an empty mask on a `PATCH` would change
   nothing in silence);
3. `mask.Keep(&req)` on the strictly decoded body, returning its fault unchanged (unknown paths are
   `400` with the paths in `fields`; a `91602`/`91603` is a bug and answers `500`);
4. return the `Mask`, from which the handler (or the use case, given it in its input) asks
   `Covers("ship.city")` for each field it may change: covered means "take the body's value, even
   when it is zero" (the clear), not covered means "leave it".

`91601` reaches the client as it is (number `91601`, message, `fields` keyed by path): it is an
expected fault and the client fixes the request. `Check` is there for a read mask (validate before
doing the work) and for tests.

## Fault codes

Module `916`, added to `docs/ERRORS.md` (module table and a "916 fieldmask" section).

| Code | Var | Kind | Message | Details |
|---|---|---|---|---|
| `91601` | `ErrInvalidMask` | `InvalidArgument` | The field mask is invalid | `Fields{<path>: "Malformed path" \| "Unknown field"}`; pair `type` from `Check`/`Keep` |
| `91602` | `ErrNotStruct` | `Internal` | The value is not a struct or a pointer to one | pair `type` |
| `91603` | `ErrUnsupportedType` | `Internal` | The struct type cannot be masked | pairs `type`, `field` (an embedded struct without a `json` name, an unexported embedded struct, or a second field with a name already taken) |

## Files

```text
fieldmask/go.mod             module go.g3deon.com/pkgs/fieldmask, go 1.26.0; requires fault (replace ../fault until tagged)
fieldmask/doc.go             the package's doc comment
fieldmask/faults.go          ErrInvalidMask, ErrNotStruct, ErrUnsupportedType
fieldmask/mask.go            Mask, New, Parse, Paths, String, IsEmpty, Covers, Touches, the path tree
fieldmask/descriptor.go      a struct type's nameable fields, one level, cached per type
fieldmask/keep.go            Check, Keep
tests/units/fieldmask/       its own module (package fieldmask_test): types_test.go, mask_test.go,
                             check_test.go, keep_test.go, example_test.go
tests/bench/fieldmask/       its own module: keep_bench_test.go, against v1.0.0 as the baseline
docs/ERRORS.md               module 916 and its codes
```

## Benchmark

The package has no candidate libraries (standard library only), so the benchmark is a baseline
rather than a choice: `Keep` (and v1's `Apply`) on a flat tagged struct and on a nested one,
`Keep` in parallel, `Parse` and `Check`, with `-benchmem`. **Target:** `Keep` on a cached type
allocates nothing and is no slower than v1's `Apply` on the same struct and paths. The results go in
this section when the benchmark task runs; a miss is reported with its numbers, never fixed by
changing the API.

### Results

`tests/bench/fieldmask` (its own module; v1 is imported as `go.g3deon.com/fieldmask` v1.0.0). Run:
`go test -run '^$' -bench . -benchmem -count 5`. Machine: `cpu: Apple M5`, darwin/arm64, Go 1.26.0,
10 threads. Each row is the median of 5 runs. Every iteration resets the value from a full copy and
the type is warmed before the loop. The structs are value-only, with no struct as the first field and
no two fields of one struct type, because v1 panics, skips or refuses otherwise.

| Benchmark | Paths | ns/op | B/op | allocs/op |
|---|---|---|---|---|
| `Keep_Flat/v1` (`Apply`) | `a,b,c` on 4 fields | 206.0 | 400 | 6 |
| `Keep_Flat/pkgs` (`Keep`) | `a,b,c` on 4 fields | 72.4 | 0 | 0 |
| `Keep_Nested/v1` (`Apply`) | `name,ship.city,bill.zip` | 586.0 | 1456 | 17 |
| `Keep_Nested/pkgs` (`Keep`) | `name,ship.city,bill.zip` | 172.4 | 0 | 0 |
| `Keep_Parallel` (`Keep`, 10 goroutines) | `name,ship.city,bill.zip` | 30.7 (per op, wall) | 0 | 0 |
| `Parse` | `name,ship.city,bill.zip` | 651.2 | 1360 | 21 |
| `Check` (cached type) | `name,ship.city,bill.zip` | 87.3 | 0 | 0 |

**Target met.** `Keep` allocates nothing on `Flat` and `Nested`, and is about 2.8x (`Flat`) and 3.4x
(`Nested`) faster than v1's `Apply`; the parallel run also allocates nothing and scales with the
threads. `Parse` allocates because it builds the mask's tree once per request; it is the only call
that allocates on the happy path. (v1's `Flat` read 291 ns/op in its own benchmark above and 206 here: that
one uses untagged fields and a zero value, so the two are not the same case; only the rows above are
compared with each other.)

## Calls made by the lead engineer

Unknown and malformed paths are `InvalidArgument` (`91601`) listing every bad path, never ignored;
`Fields` keyed by the path and sent to the client as they are; `httpserver` owns "missing mask"; no
cycle check (descent bounded by the mask); `Covers`/`Touches` replacing `HasPath`; an empty mask keeps
everything and covers nothing; `json:"-"` and unexported fields never changed; embedded structs
without a `json` name and duplicate names refused; `RemovePaths`, `HashAny`, JSON tags on the mask and the zero-value
cache dropped; no `*`, no paths through slices or maps; module number `916`; the benchmark compares
against v1.0.0, run with `go test -bench` (no `just bench` recipe yet).

## Questions for the founder

1. **Copy, or only keep?** The package table says "keep or apply only the fields a mask names". v1
   only keeps; "apply" can be read as a second operation, `mask.Copy(dst, src)`, setting on `dst` the
   fields the mask names from `src`. At a `PATCH` nothing holds two values of one JSON-tagged type
   (entities carry no tags; the handler has only the body), so the update reads `Covers` instead.
   Recommended: no `Copy` until a project holds two such values.
2. **Embedded structs:** refuse them (`91603`, as above) or promote their fields as `encoding/json`
   does (its depth and tag rules, more code and tests)? Recommended: refuse until a request type
   needs one.

## Left to the builder

Internal names, the tree's and the descriptor's shapes, test names beyond those the plan gives.
