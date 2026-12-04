# permissions: handoff

What to do after merging `feat/permissions` (Linear DEVOPS-511). The branch adds the module
`permissions`, its unit tests (`tests/units/permissions`), its benchmarks (`tests/bench/permissions`),
the design, the plan, this handoff and the `918` section of `docs/ERRORS.md`. It does not touch
`README.md`, `CLAUDE.md`, `docs/progress.svg` or `docs/bench/`, because other packages are built on
parallel branches; the text to paste is below. Paste by merging into what `main` holds then, not by
replacing a file. Nothing is pushed or tagged.

Design: `docs/superpowers/specs/2026-12-02-permissions-design.md` (status **proposed**: its "Open
for the founder" items stand on their defaults until the founder rules). Plan:
`docs/superpowers/plans/2026-12-02-permissions.md`. Shared vectors: `permissions/vectors.json`.

## 1. docs/ERRORS.md (already on the branch)

The registry row `918 permissions`, the "next free number" sentence (`919` onward) and the section
`### 918 permissions` are committed. `feat/approvals` (built in parallel) adds module `919` to the
same table and sentence: when both are merged, keep both rows and make the sentence say `920`
onward.

## 2. README.md: a row in the packages table

Under the last package row, in the same format:

```markdown
| `permissions` | Service permissions as text (`atta:agents.edit.selected`): grammar, catalogs, grant sets from JSON, and a pure `Allows` that denies by default; vectors shared with Rust |
```

The "Versions are tagged" sentence at the end of "Install" lists the untagged modules: add
`permissions` to that list (as of `3459ce9` it names `ids` and `currency`).

## 3. The progress picture

After merging, on a machine with cgo: `just progress`, then commit `docs/progress.svg`.
`permissions` is one box with every test of `tests/units/permissions` (173 `Test` functions, 188
top-level results with the examples and the fuzz seeds, 1,353 with subtests at the time of the handoff;
73 of the top-level functions are `TestBlind*`: 49 from round 1 and 24 `TestBlindRound2*`).

## 4. The benchmark tables

After merging, with nothing else running: `just bench-readme`, then commit `README.md` and
`docs/bench/raw.txt`. `tests/bench/permissions` needs no server.

## 5. CLAUDE.md

A row in "The packages" (after `currency`):

```markdown
| 21 | `permissions` | Service permissions `service:domain.action[.scope]`: catalogs per service, grant sets, `Allows` (deny by default, no wildcards, no denials), vectors for GodEye's Rust | standard library |
```

A paragraph in "State":

```markdown
`permissions` (21, 2026-12-02, DEVOPS-511; design in `docs/superpowers/specs/2026-12-02-permissions-design.md`,
handoff in `docs/superpowers/handoff/permissions.md`): Atta and GodEye declare catalogs, Com assigns grants,
Host enforces them with `Allows(set, requirement)`, a pure check with no allocation. A scope is `all` or a
limited scope whose grant carries resource IDs (`{"permission":"atta:agents.edit.selected","resources":["12"]}`);
`all` covers every scope of its permission, so Host loads a set with `Catalog.Admit`, which keeps what the catalog admits and lists what it refuses
(`Catalog.CheckSet`, which refuses a whole set over one grant, is Com's). Strict
JSON reader (keys after unescaping, duplicates, surrogates, BOM all `Malformed JSON`) so serde and Go agree;
`permissions/vectors.json` is the contract GodEye passes too. Faults of module `918`. Designed and coordinated
by Opus, built by Sonnet with TDD, design and code reviewed by Opus (two rounds), blind-tested in two rounds (73 tests, all
passing; round 2 found that building a set sized its map by the number of grants given, fixed; the
coordinator made three edits, over five blind tests, each after the design changed: the zero
catalog, `Coverage`, and `%w`). Round 2 (2026-12-03; analysis in
`docs/superpowers/specs/2026-12-03-permissions-limited-scopes.md`, plan in
`docs/superpowers/plans/2026-12-03-permissions-round2.md`) answers how limited scopes work in practice and
fixes the security review's findings: `Set.Coverage` (three states: none, some with the IDs, all) replaces
`Set.Resources`, `Catalog.Admit` is how Host loads a set, `Format` and `LogValue` make `Set`, `Grant`,
`Requirement` and `Coverage` print counts and never a resource ID (`%p`, `%w` and a `Set` nested in another value
given to slog's JSON handler stay the caller's), merging repeats costs no more than the grants, and tokens
carry identity only: a set is one user's in one organization, looked up in Com and cached, not carried in
a header, and a handler loads what it acts on within the caller's organization before `Allows`. The analysis keeps 17
items open for the founder (storage in Com, cache time, deleted and created resources, hierarchies...), and
the design's 19 open items, 4 of them round 2's, stand on their defaults until the founder rules. Not merged
or tagged.
```

And under "Open, for the next session", the founder's items: the design's "Open for the founder"
list (meaning of the scope, lists vs filters, no denials, roles in Com, local names in catalogs,
character set, `all` reserved, no "any scope" check, caps, merging, string-or-object grants, module
918, exact-text resource IDs, Host checks on load, vectors in the module).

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
