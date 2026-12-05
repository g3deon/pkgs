# permissions Implementation Plan

**Goal:** Build `go.g3deon.com/pkgs/permissions` as
`docs/superpowers/specs/2026-12-02-permissions-design.md` says, passing every vector of
`permissions/vectors.json` (written with the design; the implementer never edits it, and a vector
that looks wrong is reported to the coordinator instead).

**Roles** (DEVOPS-511): the coordinator (Opus) designs and plans; one implementer (Sonnet, high
effort) builds with TDD; Opus agents review the design, review the code and run the blind round. No
agent validates its own work.

## Tasks

1. **Module skeleton.** `permissions/go.mod` (`go 1.26.0`, requires `go.g3deon.com/pkgs/fault
   v0.1.0`, no `replace`), `faults.go` (module 918, the six codes), `limits.go` (the caps as
   exported constants), `doc.go`. `tests/units/permissions/go.mod` with `replace` to `../../../fault`
   and `../../../permissions`. `docs/ERRORS.md`: registry row `918 permissions` and the `### 918
   permissions` section, copied from the design.
2. **Permission (TDD).** `permission.go`: `type Permission`, `Parse`, `String`, `Service`, `Name`
   (`domain.action`), `Scope`; the check order of the design's Grammar. Tests first: tables per
   reason, then the `permission` vectors.
3. **Grant and set (TDD).** `grant.go`, `set.go`, `json.go`: `NewGrant`, `NewSet`, `ParseSet`,
   `MarshalJSON` (canonical), `UnmarshalJSON` on `*Set` delegating to `ParseSet`; strict structural
   decoding (UTF-8, exact keys, duplicates, types, trailing data) before any grant is checked; merging.
   Then the `grant` and `set` vectors (a `grant` vector's `json` is wrapped in a one-element array
   and must fail with `grant` 0 or succeed).
4. **Requirement and Allows (TDD).** `requirement.go`: `Requirement`, `NewRequirement`,
   `MustRequire`, `Allows`, `Set.Can`, `Set.Resources`. `Allows` is a map lookup with no allocation.
   Then the `requirement`, `allows` and `resources` vectors.
5. **Catalog (TDD).** `catalog.go`: `Definition`, `Catalog`, `NewCatalog`, `ParseCatalog`,
   `Catalog.Check`, accessors. Then the `catalog` and `check` vectors.
6. **Properties and fuzzing.** `tests/units/permissions/property_test.go` (generated sets: empty
   denies; monotone; a limited grant never satisfies `all` or unscoped; service and scope isolation;
   `Can` equals `Allows`; canonical JSON is a fixed point), `fuzz_test.go` (`FuzzParse` against a
   reference `regexp`, `FuzzParseSet`, `FuzzAllows`, `FuzzParseCatalog`), a seed corpus under
   `tests/units/permissions/testdata/fuzz`, and a bounded run of each (`-fuzztime 30s`) reported.
7. **Examples and benchmarks.** `example_test.go` (`Example`, `ExampleAllows`, `ExampleCatalog_Check`,
   with `// Output:`) and `doc.go`'s block copied from `Example`; `tests/bench/permissions` (design's
   Benchmarks; `go.mod` with `replace`).
8. **Checks.** `just check` passes; `go vet`; each commit on `feat/permissions` only.

After the build: an Opus code review, the blind round (`go doc -all` into
`.superpowers/blind/permissions.txt`, an Opus tester writes `tests/units/permissions/blind_test.go`,
a fixer if needed, re-reviewed), then `docs/superpowers/handoff/permissions.md`.
