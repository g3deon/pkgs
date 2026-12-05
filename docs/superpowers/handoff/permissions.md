# permissions: handoff

What to do after merging `feat/permissions` (Linear DEVOPS-511). The branch adds the module
`permissions`, its unit tests (`tests/units/permissions`), its benchmarks (`tests/bench/permissions`),
the design, the plan, this handoff and the `918` section of `docs/ERRORS.md`. It does not touch
`README.md`, `CLAUDE.md`, `docs/progress.svg` or `docs/bench/`, because other packages are built on
parallel branches; the text to paste is below. Paste by merging into what `main` holds then, not by
replacing a file.

**Done:** rounds 1-2 were merged to `main` 2026-12-03 and round 3 (`own`, denials) 2026-12-04, each with
the pastes below (README, CLAUDE.md, the progress picture, the benchmark tables). Tagged
`permissions/v0.1.0` 2026-12-04 (at `a79c65f`); GodEye copies the vectors from it (section 6).

Design: `docs/superpowers/specs/2026-12-02-permissions-design.md` (status **decided**: the founder ruled
on every open item on 2026-12-04). Plan:
`docs/superpowers/plans/2026-12-02-permissions.md`. Shared vectors: `permissions/vectors.json`.

## 1. docs/ERRORS.md (already on the branch)

The registry row `918 permissions`, the "next free number" sentence (`919` onward) and the section
`### 918 permissions` are committed. `feat/approvals` (built in parallel) adds module `919` to the
same table and sentence: when both are merged, keep both rows and make the sentence say `920`
onward.

## 2. README.md: a row in the packages table

Under the last package row, in the same format:

```markdown
| `permissions` | Service permissions as text (`atta:agents.edit.selected`): grammar, catalogs, grant sets from JSON with the scopes `all`, `own` and resource lists and explicit denials, and a pure `Allows` that denies by default; vectors shared with Rust |
```

The "Versions are tagged" sentence at the end of "Install" lists the untagged modules; since the tag
`permissions/v0.1.0` (2026-12-04) `permissions` is no longer one of them.

## 3. The progress picture

After merging, on a machine with cgo: `just progress`, then commit `docs/progress.svg`.
`permissions` is one box with every test of `tests/units/permissions` (241 `Test` functions, 260
top-level results with the examples and the fuzz seeds, 1,917 with subtests after round 3;
98 of the top-level functions are `TestBlind*`: 49 from round 1, 24 `TestBlindRound2*` and 25
`TestBlindRound3*`).

## 4. The benchmark tables

After merging, with nothing else running: `just bench-readme`, then commit `README.md` and
`docs/bench/raw.txt`. `tests/bench/permissions` needs no server.

## 5. CLAUDE.md

A row in "The packages" (after `currency`):

```markdown
| 21 | `permissions` | Service permissions `service:domain.action[.scope]`: catalogs per service, grant sets, `Allows` (deny by default, no wildcards; scopes `all`, `own` and resource lists; explicit denials that always win), vectors for GodEye's Rust | standard library |
```

A paragraph in "State": the one `CLAUDE.md` holds since round 3 was merged (2026-12-04), which
replaced round 2's. Under "Open, for the next session", only the tag is left: the founder
decided every item on 2026-12-04.

## 6. GodEye

GodEye's Rust implementation copies `permissions/vectors.json` at the tag and runs every group (the
`notes` field defines the generated `caps` vectors and how `grant` vectors are run). The design's
"Grants and sets" section names the serde traps (`Option` with `default` accepting `null`,
arrays accepted for structs, lone surrogates).

## 7. Host (round 2)

A set is one user's in one organization (the analysis's item 7): the cache key, the event and the
principal carry the organization. Host loads a caller's set with `ParseSet` and then `Catalog.Admit` (one catalog per service it serves,
the admitted sets joined), never `CheckSet`: a grant the catalog refuses is dropped and reported by its
reason, and the caller keeps the rest. Only the admitted set reaches `Allows`. A handler that lists what a
caller may see asks `Set.Coverage` and answers each state apart (`ExtentNone` is an empty answer with no
query, never "no filter"). The authenticator rules (no credential is `nil, nil`, wrapped faults) are in
`doc.go`, "Behind httpserver", with the handler's rule: `Allows` and `Can` know no organization, so a
handler loads what it acts on within the caller's organization before it asks, and a list keeps its
organization filter even for `ExtentAll`.
