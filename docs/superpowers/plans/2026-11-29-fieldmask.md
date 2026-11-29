# fieldmask Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `go.g3deon.com/pkgs/fieldmask`: a mask of dot-separated JSON field paths, checked against a struct type, asked what it covers, and applied to a value so only the named fields survive.

**Architecture:** One Go module at `fieldmask/` (standard library and `fault`), one test module at `tests/units/fieldmask/` and one benchmark module at `tests/bench/fieldmask/`, each requiring siblings through `replace`. A `Mask` holds its normalized paths and a tree of segments built once; a struct type's nameable fields are described one level at a time and cached per type; `Check` and `Keep` walk the tree and the type (or value) together, so the walk is bounded by the mask and needs no cycle check.

**Tech Stack:** Go 1.26 standard library (`reflect`, `strings`, `sync`), `go.g3deon.com/pkgs/fault`, standard `testing`; the benchmark also requires `go.g3deon.com/fieldmask v1.0.0` as the baseline.

**Spec:** `docs/superpowers/specs/2026-11-29-fieldmask-design.md` (and `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md` for the layout, `docs/superpowers/specs/2026-11-29-fault-design.md` for the error API).

**Precondition:** `fault` Tasks 1–2 are committed (`fault.Define`, `New`, `Wrap`, `Is`, `Fields`, `FieldsOf`; commit `6e475e9`). Nothing here needs `fault`'s `LogValue`.

## Global Constraints

- `fieldmask/go.mod`: `module go.g3deon.com/pkgs/fieldmask`, `go 1.26.0`, no `toolchain` line, `require go.g3deon.com/pkgs/fault v0.0.0`, `replace go.g3deon.com/pkgs/fault => ../fault`.
- `tests/units/fieldmask/go.mod`: `module go.g3deon.com/pkgs/tests/units/fieldmask`, `go 1.26.0`, no `toolchain` line, `require` both `go.g3deon.com/pkgs/fieldmask v0.0.0` and `go.g3deon.com/pkgs/fault v0.0.0`, with `replace go.g3deon.com/pkgs/fieldmask => ../../../fieldmask` and `replace go.g3deon.com/pkgs/fault => ../../../fault` (Go ignores `fieldmask`'s own `replace`). No `go.work`.
- The package imports only the standard library and `fault`. No fx, no OpenTelemetry, no other module.
- Tests never live in `fieldmask/`; all are in `tests/units/fieldmask/`, `package fieldmask_test`, standard `testing` only (no testify, no mocks).
- Table tests use `tests`, `tt`, `give*`, `want*`, each case in `t.Run`; no table when cases need branching assertions.
- Files `snake_case.go`; comments say why, never what; English; no README outside the root and `docs/`.
- Never `fmt.Errorf` or `errors.New` for an error that leaves a function: every error is `fault.New`/`fault.Wrap` of `ErrInvalidMask` (`91601`, `fault.InvalidArgument`, "The field mask is invalid"), `ErrNotStruct` (`91602`, `fault.Internal`, "The value is not a struct or a pointer to one") or `ErrUnsupportedType` (`91603`, `fault.Internal`, "The struct type cannot be masked").
- Field problems are exactly `"Malformed path"` and `"Unknown field"`, keyed by the path as the caller gave it after trimming. Fault context carries type and field names, never field values.
- Every test run uses `-race`. `just check` (from the repository root) must pass at the end of each task.

## Review Focus

- Two sibling fields of one struct type (`Ship`, `Work address`) and a recursive type (`node.Next *node`): both are accepted and walked correctly; v1 refused both as "circular" (Task 2 `TestCheck_RecursiveType_Works`, Task 3 `TestKeep_SiblingsOfSameType_EachMasked`, `TestKeep_RecursiveValue_FollowsMaskOnly`).
- Many goroutines using a type for the first time at once: no data race, every call succeeds (Task 2 `TestCheck_ConcurrentFirstUse_NoRace`).
- A sub-path through a pointer, and into a struct that is a type's first field: non-nil pointers are descended into and nil stays nil without a panic (v1 panicked), a first-field struct is masked like any other (v1 skipped it) (Task 3 `TestKeep_ZeroesUnnamedFields`, `TestKeep_NilPointerOnPath_StaysNil`, `TestKeep_FirstFieldStruct_Masked`).
- One unknown path among good ones: the fault lists it and the value is not touched at all (Task 3 `TestKeep_UnknownPath_LeavesValueUnchanged`).
- A path that uses the Go name of a tagged field (`Name` for `json:"name"`), `json:"-"`, or an unexported field: unknown, never changed (Task 2 `TestCheck_UnknownPaths_ListsEveryOne`, Task 3 `TestKeep_ZeroesUnnamedFields`).

---

### Task 1: The mask

**Files:**
- Create: `fieldmask/go.mod`, `fieldmask/doc.go`, `fieldmask/faults.go`, `fieldmask/mask.go`
- Create: `tests/units/fieldmask/go.mod`, `tests/units/fieldmask/mask_test.go`
- Modify: `docs/ERRORS.md` (module table and codes)

**Interfaces:**
- Consumes: `fault.Define`, `fault.New`, `fault.Wrap`, `fault.Fields`, `fault.InvalidArgument`, `fault.Internal`.
- Produces: `var ErrInvalidMask, ErrNotStruct, ErrUnsupportedType fault.Code`; `type Mask struct` (unexported fields: `paths []string` and a root tree node; the zero value is the empty mask); `func New(paths ...string) (Mask, error)`; `func Parse(list string) (Mask, error)`; methods `Paths() []string`, `String() string`, `IsEmpty() bool`, `Covers(path string) bool`, `Touches(path string) bool`. The tree node (unexported) maps a segment to its child node and marks a node "named whole" when a path ends there; Tasks 2–3 walk it.

- [ ] **Step 1: Create both `go.mod` files** exactly as in Global Constraints, `fieldmask/doc.go` (what a mask is, that paths are JSON names, the PATCH use in two or three sentences) and `fieldmask/faults.go` with the three codes as in Global Constraints and a comment `// fieldmask is module 916.`

- [ ] **Step 2: Write the failing tests in `tests/units/fieldmask/mask_test.go`**

```go
func TestNew_Normalizes(t *testing.T)
// table givePaths []string → wantPaths []string (reflect.DeepEqual with m.Paths()), err == nil:
//   {"name", "", "  ", "ship.city", "name"} → {"name", "ship.city"}
//   {" name ", "ship.city "}                 → {"name", "ship.city"}
//   {"ship", "ship.city"}                    → {"ship", "ship.city"}   (redundant paths kept)
//   {}                                       → nil
//   {"", " "}                                → nil

func TestNew_Malformed_ListsEveryBadPath(t *testing.T)
// m, err := fieldmask.New("a..b", ".a", "ok", "a.", "x,y")
// fault.Is(err, fieldmask.ErrInvalidMask); fault.Is(err, fault.InvalidArgument)
// fault.FieldsOf(err) deep-equals fault.Fields{"a..b": "Malformed path", ".a": "Malformed path",
//   "a.": "Malformed path", "x,y": "Malformed path"}
// m.IsEmpty()

func TestParse(t *testing.T)
// table giveList → wantPaths (err == nil):
//   "name,ship.city"         → {"name", "ship.city"}
//   " name , ship.city ,"    → {"name", "ship.city"}
//   "*,a b"                  → {"*", "a b"}   (not malformed; Check refuses them later)
//   ""                       → nil
//   ",,"                     → nil

func TestParse_Malformed_Fails(t *testing.T)
// _, err := fieldmask.Parse("name,ship..city")
// fault.FieldsOf(err) deep-equals fault.Fields{"ship..city": "Malformed path"}

func TestMask_String_RoundTrips(t *testing.T)
// m, _ := fieldmask.New("name", "ship.city"); m.String() == "name,ship.city"
// back, err := fieldmask.Parse(m.String()); err == nil; back.Paths() deep-equals m.Paths()
// fieldmask.Mask{}.String() == ""

func TestMask_Paths_ReturnsCopy(t *testing.T)
// m, _ := fieldmask.New("name", "ship.city"); p := m.Paths(); p[0] = "x"; m.Paths()[0] == "name"

func TestMask_Zero_IsEmpty(t *testing.T)
// var m fieldmask.Mask: m.IsEmpty(); m.Paths() == nil; !m.Covers("name"); !m.Touches("name")

func TestMask_Covers(t *testing.T)
// m, _ := fieldmask.New("name", "ship", "bill.city"); table givePath → want:
//   "name" true; "ship" true; "ship.city" true; "ship.city.x" true; "bill.city" true;
//   "bill" false; "bill.zip" false; "na" false; "names" false; "shipping" false; "" false

func TestMask_Touches(t *testing.T)
// same mask; table givePath → want:
//   "name" true; "ship" true; "ship.city" true; "bill" true; "bill.city" true;
//   "bill.zip" false; "na" false; "other" false; "" false
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/fieldmask && go test -race ./...`
Expected: FAIL (undefined `fieldmask.New`, ...).

- [ ] **Step 4: Implement `fieldmask/mask.go`**

`New` trims each path, skips blank ones and duplicates (first wins), collects every path containing `,` or an empty segment into one `fault.Fields` and returns `Mask{}, fault.Wrap(fields, ErrInvalidMask)` when any; otherwise builds the tree. `Parse` is `New(strings.Split(list, ",")...)`. An empty `path` is neither covered nor touched. `Covers` walks the tree segment by segment and is true as soon as it reaches a node named whole (at the path's last segment or above it); `Touches` is `Covers` or the walk reaches an existing node. Neither allocates (iterate segments with `strings.Cut`, not `Split`). `String` is `strings.Join(paths, ",")`.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/fieldmask && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 6: Register module 916 in `docs/ERRORS.md`**

Add `916` `fieldmask` to the module table (leave the next-free-number line alone: other packages are registering their own numbers), and a "### 916 fieldmask" section in "Codes" with the three codes as a table (number, var, kind, message) and one line each on their details: `91601` carries `Fields` keyed by path (`"Malformed path"`, `"Unknown field"`) and is sent to clients; `91602` and `91603` are bugs (`Internal`) and are never sent.

- [ ] **Step 7: `just check` from the repository root passes; commit**

```bash
git add fieldmask tests/units/fieldmask docs/ERRORS.md
git commit -m "feat(fieldmask): masks of dot-separated paths, Covers and Touches"
```

---

### Task 2: Field names and Check

**Files:**
- Create: `fieldmask/descriptor.go`, `fieldmask/keep.go` (with `Check` only; Task 3 adds `Keep`)
- Create: `tests/units/fieldmask/types_test.go`, `tests/units/fieldmask/check_test.go`

**Interfaces:**
- Consumes: `Mask` and its tree, the three codes (Task 1).
- Produces: `func (m Mask) Check(v any) error`; an unexported, concurrency-safe cache from `reflect.Type` (a struct type) to its description: for each nameable field its name, its index, and whether a path may pass through it (struct or `*struct`); or the `91603` fault when the type embeds a struct without a `json` name or has two fields with one name (cached too). Task 3 uses the same description.

- [ ] **Step 1: Write the shared test types in `types_test.go`**

```go
type address struct {
	City string `json:"city"`
	Zip  string `json:"zip,omitempty"`
}

type order struct {
	Name     string            `json:"name"`
	Note     string            // untagged: named "Note"
	Count    int               `json:",omitempty"` // no name in the tag: named "Count"
	Ship     address           `json:"ship"`
	Work     address           `json:"work"` // a sibling of Ship with the same type
	Bill     *address          `json:"bill"`
	Tags     []string          `json:"tags"`
	Attrs    map[string]string `json:"attrs"`
	Secret   string            `json:"-"`
	internal string
}

// fullOrder sets every field, so a test sees which ones Keep cleared.
func fullOrder() order // Name "n", Note "note", Count 3, Ship {"sc","sz"}, Work {"wc","wz"},
                       // Bill &address{"bc","bz"}, Tags {"t"}, Attrs {"k":"v"}, Secret "s", internal "i"

type node struct {
	Name string `json:"name"`
	Next *node  `json:"next"`
}

type Base struct {
	ID int64 `json:"id"`
}
type base struct {
	ID int64 `json:"id"`
}
type Label string

type withEmbedded struct {
	Base
	Name string `json:"name"`
}
type withEmbeddedPointer struct {
	*Base
	Name string `json:"name"`
}
type withUnexportedEmbedded struct {
	base
	Name string `json:"name"`
}
type withNamedEmbedded struct {
	Base `json:"base"`
	Name string `json:"name"`
}
type withEmbeddedLabel struct {
	Label
}
type withDuplicateName struct {
	A string `json:"a"`
	B string `json:"a"`
}

// shipFirst has a struct at offset 0, where v1's visited-address check skipped it.
type shipFirst struct {
	Ship address `json:"ship"`
	Name string  `json:"name"`
}
```

- [ ] **Step 2: Write the failing tests in `check_test.go`**

```go
func TestCheck_KnownPaths_Nil(t *testing.T)
// table givePath → each must give nil for all three of order{}, &order{}, (*order)(nil):
//   "name", "Note", "Count", "ship", "ship.city", "work.zip", "bill", "bill.zip", "tags", "attrs"

func TestCheck_UnknownPaths_ListsEveryOne(t *testing.T)
// m, _ := fieldmask.New("name", "nme", "Name", "ship.town", "name.first", "tags.x", "attrs.k",
//   "Secret", "-", "internal", "*")
// err := m.Check(order{})
// fault.Is(err, fieldmask.ErrInvalidMask); fault.Is(err, fault.InvalidArgument)
// fault.FieldsOf(err) deep-equals fault.Fields{"nme", "Name", "ship.town", "name.first", "tags.x",
//   "attrs.k", "Secret", "-", "internal", "*": each "Unknown field"}   ("name" is not in it)
// strings.Contains(err.Error(), "type=fieldmask_test.order")

func TestCheck_NotStruct_Fails(t *testing.T)
// table giveValue → fault.Is(err, fieldmask.ErrNotStruct) && fault.Is(err, fault.Internal)
//   && !fault.Is(err, fault.InvalidArgument), with mask New("name"):
//   nil; 42; "x"; []order{}; (*int)(nil); (**order)(nil); map[string]any{}

func TestCheck_EmptyMask_ChecksValue(t *testing.T)
// fieldmask.Mask{}.Check(order{}) == nil; fault.Is(fieldmask.Mask{}.Check(42), fieldmask.ErrNotStruct)

func TestCheck_RecursiveType_Works(t *testing.T)
// New("name", "next.next.name").Check(&node{}) == nil
// New("next.nme").Check(&node{}) → fault.FieldsOf == fault.Fields{"next.nme": "Unknown field"}

func TestCheck_EmbeddedStructWithoutName_Unsupported(t *testing.T)
// table giveValue: withEmbedded{}, withEmbeddedPointer{}, withUnexportedEmbedded{}; mask New("name"):
//   fault.Is(err, fieldmask.ErrUnsupportedType); fault.Is(err, fault.Internal);
//   strings.Contains(err.Error(), "field=Base") || strings.Contains(err.Error(), "field=base")

func TestCheck_NamedEmbedded_IsAField(t *testing.T)
// New("base.id", "name").Check(withNamedEmbedded{}) == nil
// New("id").Check(withNamedEmbedded{}) → FieldsOf == fault.Fields{"id": "Unknown field"}
// New("Label").Check(withEmbeddedLabel{}) == nil

func TestCheck_ConcurrentFirstUse_NoRace(t *testing.T)
// a struct type declared inside this test (used by no other test); 32 goroutines, each
// New("a", "b.c") then Check(&thatType{}); a sync.WaitGroup; every err == nil (collect, assert after Wait)

func TestCheck_DuplicateName_Unsupported(t *testing.T)
// err := New("a").Check(withDuplicateName{}); fault.Is(err, fieldmask.ErrUnsupportedType);
// strings.Contains(err.Error(), "field=B")
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/fieldmask && go test -race -run Check ./...`
Expected: FAIL (undefined `Mask.Check`).

- [ ] **Step 4: Implement `fieldmask/descriptor.go` and `Check` in `fieldmask/keep.go`**

The description of one struct type is built from `reflect.Type.Field(i)` for its own fields only (never recursing), following the spec's naming rules in order: `json:"-"` exactly → skip; an anonymous field whose type (after one pointer) is a struct and whose tag has no name → `91603` with pairs `type`, `field` (exported or not); unexported → skip; otherwise the tag's name before `,`, or the Go name; a name already taken in this struct → `91603` naming the later field. Cache it in a `sync.Map` keyed by the struct's `reflect.Type` (concurrent first use may build twice; `LoadOrStore` keeps one). `Check` resolves `v`'s type (a struct, or one pointer to a struct; anything else `91602` with pair `type`, `fmt.Sprintf("%T", v)` or `"<nil>"`), then walks the mask's tree against descriptions, descending only through fields that may be passed through, collecting every unknown path into one `fault.Fields`, and returns `fault.Wrap(fields, ErrInvalidMask, "type", structType.String())` when any. An empty mask returns nil right after the `91602` check, without describing the type.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/fieldmask && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 6: `just check` passes; commit**

```bash
git add fieldmask tests/units/fieldmask
git commit -m "feat(fieldmask): paths checked against a struct's json names"
```

---

### Task 3: Keep and examples

**Files:**
- Modify: `fieldmask/keep.go` (add `Keep`)
- Create: `tests/units/fieldmask/keep_test.go`, `tests/units/fieldmask/example_test.go`

**Interfaces:**
- Consumes: `Mask`, its tree, `Check`, the type descriptions (Tasks 1–2).
- Produces: `func (m Mask) Keep(v any) error`.

- [ ] **Step 1: Write the failing tests in `keep_test.go`**

```go
func TestKeep_ZeroesUnnamedFields(t *testing.T)
// o := fullOrder(); bill := o.Bill
// m, _ := fieldmask.New("name", "ship.city", "bill.zip"); m.Keep(&o) == nil
// o.Name == "n"; o.Note == ""; o.Count == 0; o.Ship == address{City: "sc"}; o.Work == address{}
// o.Bill == bill (same pointer) && *o.Bill == address{Zip: "bz"}   (descends through a non-nil pointer)
// o.Tags == nil; o.Attrs == nil; o.Secret == "s"; o.internal == "i"   (json:"-" and unexported untouched)

func TestKeep_WholeStructNamed_KeptWhole(t *testing.T)
// o := fullOrder(); New("ship", "ship.city").Keep(&o) == nil
// o.Ship == address{"sc", "sz"}; o.Name == ""; o.Bill == nil

func TestKeep_NilPointerOnPath_StaysNil(t *testing.T)
// o := fullOrder(); o.Bill = nil; New("bill.city").Keep(&o) == nil; o.Bill == nil

func TestKeep_SiblingsOfSameType_EachMasked(t *testing.T)
// o := fullOrder(); New("ship.city", "work.zip").Keep(&o) == nil
// o.Ship == address{City: "sc"}; o.Work == address{Zip: "wz"}

func TestKeep_RecursiveValue_FollowsMaskOnly(t *testing.T)
// n := &node{Name: "a", Next: &node{Name: "b", Next: &node{Name: "c"}}}
// New("next.name").Keep(n) == nil
// n.Name == ""; n.Next.Name == "b"; n.Next.Next == nil

func TestKeep_PointerCycle_Terminates(t *testing.T)
// n := &node{Name: "a"}; n.Next = n; New("next.next.name").Keep(n) == nil (the test returning is the assertion)

func TestKeep_UnknownPath_LeavesValueUnchanged(t *testing.T)
// o := fullOrder(); New("name", "nme").Keep(&o)
// fault.Is(err, fieldmask.ErrInvalidMask); fault.FieldsOf(err) deep-equals fault.Fields{"nme": "Unknown field"}
// reflect.DeepEqual(o, fullOrder())

func TestKeep_NotPointerToStruct_Fails(t *testing.T)
// table giveValue, mask New("name") → fault.Is(err, fieldmask.ErrNotStruct):
//   order{} (not a pointer); (*order)(nil); nil; new(int)

func TestKeep_FirstFieldStruct_Masked(t *testing.T)
// v := shipFirst{Ship: address{"sc", "sz"}, Name: "n"}; New("ship.city").Keep(&v) == nil
// v.Ship == address{City: "sc"}; v.Name == ""

func TestKeep_EmptyMask_KeepsEverything(t *testing.T)
// o := fullOrder(); fieldmask.Mask{}.Keep(&o) == nil; reflect.DeepEqual(o, fullOrder())
// fault.Is(fieldmask.Mask{}.Keep(nil), fieldmask.ErrNotStruct)

func TestKeep_EmbeddedStructWithoutName_ChangesNothing(t *testing.T)
// v := withEmbedded{Base: Base{ID: 1}, Name: "n"}; err := New("name").Keep(&v)
// fault.Is(err, fieldmask.ErrUnsupportedType); v.ID == 1; v.Name == "n"

func TestKeep_Concurrent_SameMask(t *testing.T)
// one m, _ := New("name", "ship.city"); 32 goroutines each Keep(&own fullOrder()) and then check
// own.Name == "n" && own.Note == "" && own.Ship == address{City: "sc"}; collect failures, assert after Wait
```

- [ ] **Step 2: Run and see them fail**

Run: `cd tests/units/fieldmask && go test -race -run Keep ./...`
Expected: FAIL (undefined `Mask.Keep`).

- [ ] **Step 3: Implement `Keep` in `fieldmask/keep.go`**

`v` must be a non-nil pointer to a struct (else `91602`, pair `type`); then `Check` (return its fault, nothing changed); an empty mask then returns nil without walking. Walk the tree and the value together: at each struct, for each nameable field of its description, a field whose node is named whole is left; a field with no node is `SetZero`; a field with a node that is not named whole is descended into (`Elem()` of a non-nil pointer; a nil pointer is left nil). Fields the description skips (`json:"-"`, unexported) are never visited. No allocation once the type is cached: no path splitting, no maps built per call.

- [ ] **Step 4: Run and see them pass**

Run: `cd tests/units/fieldmask && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 5: Write `example_test.go`**

Runnable examples with `// Output:` lines, using a local `type updateOrder struct { Name string \`json:"name"\`; Note string \`json:"note"\`; Ship address \`json:"ship"\` }`:
- `Example`: the PATCH flow. `m, _ := fieldmask.Parse("name,ship.city")`; a decoded body `updateOrder{Name: "", Note: "x", Ship: address{City: "Lima", Zip: "1"}}`; `m.Keep(&body)`; print `body` with `%+v` and `m.Covers("name")`, `m.Covers("note")` → `{Name: Note: Ship:{City:Lima Zip:}}`, `true`, `false` (the empty `Name` is a clear, because it is covered).
- `Example_unknownPath`: `m, _ := fieldmask.Parse("nmae")`; `err := m.Check(updateOrder{})`; print `fault.FieldsOf(err)["nmae"]`, `fault.Is(err, fault.InvalidArgument)` → `Unknown field`, `true`.

- [ ] **Step 6: Run the examples; `just check` passes; commit**

Run: `cd tests/units/fieldmask && go test -race -count=1 -run Example ./...` → PASS.

```bash
git add fieldmask tests/units/fieldmask
git commit -m "feat(fieldmask): Keep zeroes what a mask does not name; examples"
```

---

### Task 4: The benchmark against v1.0.0

**Files:**
- Create: `tests/bench/fieldmask/go.mod`, `tests/bench/fieldmask/go.sum`, `tests/bench/fieldmask/keep_bench_test.go`
- Modify: `docs/superpowers/specs/2026-11-29-fieldmask-design.md` (the "Benchmark" section: results)

**Interfaces:**
- Consumes: `fieldmask.New`, `Parse`, `Check`, `Keep` (Tasks 1–3); v1's `fieldmask.New(paths ...string) *FieldMask` and `(*FieldMask).Apply(any) error`, imported as `v1 "go.g3deon.com/fieldmask"`.
- Produces: nothing other modules use.

- [ ] **Step 1: Create `tests/bench/fieldmask/go.mod`**

`module go.g3deon.com/pkgs/tests/bench/fieldmask`, `go 1.26.0`, no `toolchain` line; `require` `go.g3deon.com/pkgs/fieldmask v0.0.0`, `go.g3deon.com/pkgs/fault v0.0.0`, `go.g3deon.com/fieldmask v1.0.0`; `replace` the two `pkgs` modules to `../../../fieldmask` and `../../../fault`. Run `go mod tidy` there to write `go.sum`.

- [ ] **Step 2: Write `keep_bench_test.go`** (package `fieldmask_test`)

Types: `flat` (four fields with `json` names `a`–`d`: string, int, bool, float64, as v1's own benchmark) and `nested` (json names `name`, `note` (strings), `ship` (a struct with `city`, `zip`) and `bill` (a second struct type with the same fields)). Value structs only, none at offset 0, and no two fields of one struct type, because v1 panics on a sub-path through a pointer, skips a struct that is the first field and refuses sibling fields of one type. Each benchmark resets the value from a prepared full copy each iteration (`*v = full`), uses `b.ReportAllocs()` and `for b.Loop()`, and warms the type once before the loop.

```go
func BenchmarkKeep_Flat(b *testing.B)    // sub-benchmarks "v1" (Apply) and "pkgs" (Keep), paths "a","b","c"
func BenchmarkKeep_Nested(b *testing.B)  // "v1" and "pkgs", paths "name","ship.city","bill.zip"
func BenchmarkKeep_Parallel(b *testing.B) // pkgs only, nested, b.RunParallel, each goroutine its own value
func BenchmarkParse(b *testing.B)         // fieldmask.Parse("name,ship.city,bill.zip")
func BenchmarkCheck(b *testing.B)         // a parsed mask, Check((*nested)(nil))
```

- [ ] **Step 3: Run it**

Run: `cd tests/bench/fieldmask && go test -run '^$' -bench . -benchmem -count 5`
Expected: every benchmark runs. Target (the spec's): `pkgs` `Keep` 0 allocs/op on `Flat` and `Nested`, and ns/op no higher than `v1`'s on the same case. If missed, fix the implementation without changing the API; if it still misses, record the numbers and say so in the report.

- [ ] **Step 4: Record the results** in the spec's "Benchmark" section: the machine (`cpu:` line), one row per benchmark (median of the 5 runs: ns/op, B/op, allocs/op), and whether the target was met.

- [ ] **Step 5: `just check` passes (it vets and tests the bench module too; benchmarks do not run without `-bench`); commit**

```bash
git add tests/bench/fieldmask docs/superpowers/specs/2026-11-29-fieldmask-design.md
git commit -m "test(fieldmask): benchmark against v1.0.0"
```
