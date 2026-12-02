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
`permissions` is one box with every test of `tests/units/permissions` (145 top-level functions,
1,206 with subtests at the time of the handoff, 49 of them `TestBlind*`).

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
`all` covers every scope of its permission, so Host must run `Catalog.CheckSet` when it loads a set. Strict
JSON reader (keys after unescaping, duplicates, surrogates, BOM all `Malformed JSON`) so serde and Go agree;
`permissions/vectors.json` is the contract GodEye passes too. Faults of module `918`. Designed and coordinated
by Opus, built by Sonnet with TDD, design and code reviewed by Opus (two rounds), blind-tested (49 tests, all
passing; one edited after the zero-catalog rule changed). Not merged or tagged; the design's 15 open items stand
on their defaults until the founder rules.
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
