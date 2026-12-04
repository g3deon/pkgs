# permissions, round 2: implementation plan

**Goal:** make `go.g3deon.com/pkgs/permissions` fit for limited scopes in practice
(`docs/superpowers/specs/2026-12-03-permissions-limited-scopes.md`) and close the eight findings of
the security review. The design (`docs/superpowers/specs/2026-12-02-permissions-design.md`) already
describes the result; where the two disagree, the design wins and the coordinator is told.

*Note (after the build):* the security review's B1 replaced the code comment this plan gives for
`ExtentAll` ("no filter"): `all` drops the filter by resource ID only, and the organization's
stays. The plan is kept as written, as the record of what was planned.

**Roles** (DEVOPS-511): the coordinator (Opus) owns the design, `permissions/vectors.json` and
`tests/units/permissions/blind_test.go`; one implementer (Sonnet, high effort) builds tasks 1 to 7
with TDD, stops, and builds task 8 after the coordinator's edit; Opus agents review the code and
run the blind round. No agent validates its own work.

## Rules for the implementer

- Branch `feat/permissions` only, one commit per task, each ending with the `Co-Authored-By` line of
  the model that wrote it. No push, pull request, merge or tag.
- Tests first: write the test, see it fail for the reason the task names, then write the code.
- **`permissions/vectors.json` changes only through the script of "Vectors" below**, run on the
  blocks of this file. Never type a vector, never edit one, never add one of your own. A vector
  that fails is reported to the coordinator with the output; it is not changed and the code is not
  bent to it without an answer. The script exists because an escape (a backslash, `u` and four hex
  digits) typed through a tool can arrive already decoded; the script copies bytes.
- **`tests/units/permissions/blind_test.go` is not yours to edit.** Task 8 says who edits it.
- A bound this plan gives (bytes allocated, a hash) that you cannot meet is reported, never
  loosened.
- Do not touch `README.md`, `CLAUDE.md`, `docs/progress.svg` or `docs/bench/`.
- Before task 1: `just check` passes on the branch as it is. If a timing test of another package
  fails (`password`, `objectstore/s3`), run it again before reading anything into it.

## What changes, in one table

| Finding | Change | Task |
|---|---|---|
| 1. Arrays for structs, full length | 4 vectors | 1 |
| 5. Repeats, precedence, escapes | 41 vectors, 6 generated kinds | 1 |
| 6. Merging allocates 18 MiB for a 60 KB document | `merge` counts first and grows what it owns | 2 |
| 4. `Resources` is one `if` from "no filter" (and A) | `Set.Coverage`, three states; `Set.Resources` removed | 3, 8 |
| 2. `CheckSet` refuses a whole set | `Catalog.Admit` | 4 |
| 7. `%v` and slog print resource IDs | `Format` and `LogValue` on four types | 5 |
| 3. A zero `Set` is a caller | doc | 6 |
| 8. A package fault from an authenticator is a 400 | doc | 6 |

No fault code is added. The vectors' `version` stays `1`: nothing is tagged and GodEye has not
copied the file, so round 2 is still the first version; from the first tag on, the number moves
whenever a published vector changes its outcome or a group changes its shape.

## Vectors

Save this as `.superpowers/apply_vectors.py` (the directory is ignored by git) and run it from the
repository's root with the groups a task names:

```python
#!/usr/bin/env python3
"""apply_vectors.py PLAN VECTORS GROUP... copies the vector blocks of the plan into vectors.json.

A block is the fenced json that follows the marker line of its group. A vector already in the file
is skipped, so running a group twice changes nothing. The file is written as it was first written:
one space of indent, no ASCII escaping, no newline at the end.
"""
import json
import sys

plan_path, vectors_path, groups = sys.argv[1], sys.argv[2], sys.argv[3:]
plan = open(plan_path, encoding="utf-8").read()
data = json.loads(open(vectors_path, encoding="utf-8").read())
fence = "`" * 3
for group in groups:
    marker = "<!-- vectors:" + group + " -->"
    at = plan.find(marker)
    if at < 0 or plan.find(marker, at + 1) >= 0:
        sys.exit("the plan must hold the marker of " + group + " exactly once")
    start = plan.index(fence + "json", at) + len(fence + "json")
    block = json.loads(plan[start:plan.index(fence, start)])
    if group == "notes":
        if not data["notes"].endswith(block):
            data["notes"] += block
        continue
    have = data.setdefault(group, [])
    have.extend(vector for vector in block if vector not in have)
open(vectors_path, "w", encoding="utf-8").write(json.dumps(data, indent=1, ensure_ascii=False))
```

```sh
python3 .superpowers/apply_vectors.py docs/superpowers/plans/2026-12-03-permissions-round2.md permissions/vectors.json set catalog caps notes
```

After task 4, when every group has been applied (`set catalog caps notes resources admit`, in any
order), the file must be exactly this, and task 8 checks it again:

```
shasum -a 256 permissions/vectors.json
a81df9991b2b531a77fab15392961aabf0e56ac651d0a401ffb6b938f412ac1a  permissions/vectors.json
```

The groups then hold: `permission` 52, `grant` 21, `set` 70, `requirement` 11, `allows` 36,
`resources` 14, `catalog` 59, `check` 1, `check_set` 1, `caps` 23, `admit` 1 (59,928 bytes in
all).

*After the build:* N1's two `caps` kinds (`.superpowers/apply_vectors_n1.py`) made `caps` 25 and the
file `23a00f41ae8ecd7933e7cbb220e4600c74f17bb7f2986124aea0e22ea8a815ce` (60,541 bytes).

The designer ran every vector below against the package at `a8e9dd7` with a runner of its own:
all of `set`, `catalog`, `caps` and `resources` pass with no change to the package, and the
`admit` cases match what `Catalog.Check` answers grant by grant. A document in the tables is shown
as the parser receives it; the blocks hold it as a JSON string, which is why every backslash is
doubled there.

### `set` (24)

| # | Document | Expected | What it pins |
|---|---|---|---|
| 1 | `[["atta:agents.edit.selected",["12"]]]` | `invalid_set`, `Malformed JSON` | a grant written as an array, both fields |
| 2 | `[["atta:agents.edit.all",null]]` | `invalid_set`, `Malformed JSON` | a grant as an array with null resources |
| 3 | `[["atta:jobs.retry",null]]` | `invalid_set`, `Malformed JSON` | an unscoped grant as an array with null resources |
| 4 | `[{"permission":"atta:a.b.selected","resources":["\u0031\u0032","7"]}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["12","7"]}]` | escaped digits in a resource are the digits |
| 5 | `[{"permission":"atta:a.b.selected","resources":["a\u002Db","A\u005Fb"]}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["A_b","a-b"]}]` | upper-case hex digits in an escape |
| 6 | `[{"permission":"atta:a.b.selected","resources":["\u006A","\u004a","j"]}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["J","j"]}]` | resources are compared after unescaping: j twice, J once |
| 7 | `["atta\u003Ajobs\u002Eretry"]` | valid; canonical `["atta:jobs.retry"]` | an escaped colon and dot in a permission, upper-case hex |
| 8 | `[{"permission":"atta:a.b.selected","resources":["1\/2"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | an escaped solidus is a solidus, which no resource holds |
| 9 | `["atta:jobs.retry\/"]` | `invalid_permission`, `Invalid character`, grant 0 | an escaped solidus in a permission |
| 10 | `[{"permission":"atta:a.b.selected","resources":["7\u0020"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | an escaped space in a resource |
| 11 | `[{"permission":"atta:a.b.selected","resources":["7","\u00e9"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 1 | an escaped non-ASCII letter in a resource |
| 12 | `[{"permission":"atta:a.b.selected","resources":["a\"b"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | an escaped quote in a resource |
| 13 | `[{"permission":"atta:a.b.selected","resources":["a\\b"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | an escaped backslash in a resource |
| 14 | `[{"permission":"atta:a.b.selected","resources":["\uD83D\uDE00"]}]` | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | a surrogate pair is one character: a bad resource, not bad JSON |
| 15 | `[{"permission":"atta:a.b.selected","resources":["\uD83D"]}]` | `invalid_set`, `Malformed JSON` | a lone high surrogate, upper-case hex |
| 16 | `[{"permission":"atta:a.b.selected","resources":["\uD83D\u0041"]}]` | `invalid_set`, `Malformed JSON` | a high surrogate followed by an escape that is not a low one |
| 17 | `[{"permission":"atta:a.b.selected","resources":["\uDE00\uD83D"]}]` | `invalid_set`, `Malformed JSON` | a low surrogate before a high one |
| 18 | `[{"permission":"atta:a.b.selected","resources":["\u00G0"]}]` | `invalid_set`, `Malformed JSON` | an escape with a digit that is not hex |
| 19 | `["a:b.c\U0041"]` | `invalid_set`, `Malformed JSON` | an upper-case U is not an escape |
| 20 | `[{"permission":"atta:a.b.selected","r\u0065sources":["7"]}]` | valid; canonical `[{"permission":"atta:a.b.selected","resources":["7"]}]` | the key resources spelled with an escape |
| 21 | `[{"permission":"atta:a.b.selected","resources":["7"],"r\u0065sources":["8"]}]` | `invalid_set`, `Malformed JSON` | the key resources repeated through an escape |
| 22 | `[{"permission":"atta:a.b.selected","resources":["7","7","12","7"]},"atta:a.b","atta:a.b"]` | valid; canonical `["atta:a.b",{"permission":"atta:a.b.selected","resources":["12","7"]}]` | repeats inside a grant and repeated grants are kept once |
| 23 | `[{"permission":"atta:a.b.all","resources":["*"]},"atta:jobs.*"]` | `invalid_grant`, `Resources not allowed`, grant 0 | a grant that takes no resources is refused before its resources are read, and before a later grant |
| 24 | `[{"permission":"atta:a.*","resources":["*"]}]` | `invalid_permission`, `Invalid character`, grant 0 | the permission text is checked before the resources |

<!-- vectors:set -->
```json
[
 {"raw": "[[\"atta:agents.edit.selected\",[\"12\"]]]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[[\"atta:agents.edit.all\",null]]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[[\"atta:jobs.retry\",null]]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\u0031\\u0032\",\"7\"]}]", "valid": true, "canonical": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"12\",\"7\"]}]"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"a\\u002Db\",\"A\\u005Fb\"]}]", "valid": true, "canonical": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"A_b\",\"a-b\"]}]"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\u006A\",\"\\u004a\",\"j\"]}]", "valid": true, "canonical": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"J\",\"j\"]}]"},
 {"raw": "[\"atta\\u003Ajobs\\u002Eretry\"]", "valid": true, "canonical": "[\"atta:jobs.retry\"]"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"1\\/2\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"raw": "[\"atta:jobs.retry\\/\"]", "valid": false, "error": "invalid_permission", "reason": "Invalid character", "grant": 0},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"7\\u0020\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"7\",\"\\u00e9\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 1},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"a\\\"b\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"a\\\\b\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\uD83D\\uDE00\"]}]", "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\uD83D\"]}]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\uD83D\\u0041\"]}]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\uDE00\\uD83D\"]}]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"\\u00G0\"]}]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[\"a:b.c\\U0041\"]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"r\\u0065sources\":[\"7\"]}]", "valid": true, "canonical": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"7\"]}]"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"7\"],\"r\\u0065sources\":[\"8\"]}]", "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"raw": "[{\"permission\":\"atta:a.b.selected\",\"resources\":[\"7\",\"7\",\"12\",\"7\"]},\"atta:a.b\",\"atta:a.b\"]", "valid": true, "canonical": "[\"atta:a.b\",{\"permission\":\"atta:a.b.selected\",\"resources\":[\"12\",\"7\"]}]"},
 {"raw": "[{\"permission\":\"atta:a.b.all\",\"resources\":[\"*\"]},\"atta:jobs.*\"]", "valid": false, "error": "invalid_grant", "reason": "Resources not allowed", "grant": 0},
 {"raw": "[{\"permission\":\"atta:a.*\",\"resources\":[\"*\"]}]", "valid": false, "error": "invalid_permission", "reason": "Invalid character", "grant": 0}
]
```

### `catalog` (9)

| # | Document | Expected | What it pins |
|---|---|---|---|
| 1 | `{"service":"atta","permissions":[["a.b","x",["all"]]]}` | `invalid_catalog`, `Malformed JSON` | a permission written as an array, all three fields |
| 2 | `{"service":"att\u0061","permissions":[{"name":"a\u002Eb","description":"x\/y","scopes":["\u0061ll","s\u0065lected"]}]}` | valid | escapes in the service, the name, the description and the scopes |
| 3 | `{"s\u0065rvice":"atta","permissions":[{"nam\u0065":"a.b","d\u0065scription":"x","scop\u0065s":["all"]}]}` | valid | every key spelled with an escape |
| 4 | `{"service":"atta","s\u0065rvice":"atta","permissions":[{"name":"a.b","description":"x"}]}` | `invalid_catalog`, `Malformed JSON` | the key service repeated through an escape |
| 5 | `{"service":"atta","permissions":[{"name":"a.b","description":"x","nam\u0065":"a.b"}]}` | `invalid_catalog`, `Malformed JSON` | the key name repeated through an escape |
| 6 | `{"service":"atta","permissions":[{"name":"a.b","description":"x","scopes":["all","\u0061ll"]}]}` | `invalid_catalog`, `Repeated scope`, field scopes, index 0 | a scope repeated through an escape |
| 7 | `{"service":"atta","permissions":[{"name":"a\/b","description":"x"}]}` | `invalid_catalog`, `Invalid character`, field name, index 0 | an escaped solidus in a name |
| 8 | `{"service":"atta","permissions":[{"name":"a.b","description":"x\u000Ay"}]}` | `invalid_catalog`, `Control character`, field description, index 0 | an escaped line feed in a description, upper-case hex |
| 9 | `{"service":"atta","permissions":[{"name":"a.b","description":"x\u0085y"}]}` | `invalid_catalog`, `Control character`, field description, index 0 | an escaped C1 control in a description |

<!-- vectors:catalog -->
```json
[
 {"raw": "{\"service\":\"atta\",\"permissions\":[[\"a.b\",\"x\",[\"all\"]]]}", "valid": false, "error": "invalid_catalog", "reason": "Malformed JSON"},
 {"raw": "{\"service\":\"att\\u0061\",\"permissions\":[{\"name\":\"a\\u002Eb\",\"description\":\"x\\/y\",\"scopes\":[\"\\u0061ll\",\"s\\u0065lected\"]}]}", "valid": true},
 {"raw": "{\"s\\u0065rvice\":\"atta\",\"permissions\":[{\"nam\\u0065\":\"a.b\",\"d\\u0065scription\":\"x\",\"scop\\u0065s\":[\"all\"]}]}", "valid": true},
 {"raw": "{\"service\":\"atta\",\"s\\u0065rvice\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"x\"}]}", "valid": false, "error": "invalid_catalog", "reason": "Malformed JSON"},
 {"raw": "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"x\",\"nam\\u0065\":\"a.b\"}]}", "valid": false, "error": "invalid_catalog", "reason": "Malformed JSON"},
 {"raw": "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"x\",\"scopes\":[\"all\",\"\\u0061ll\"]}]}", "valid": false, "error": "invalid_catalog", "field": "scopes", "index": 0, "reason": "Repeated scope"},
 {"raw": "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a\\/b\",\"description\":\"x\"}]}", "valid": false, "error": "invalid_catalog", "field": "name", "index": 0, "reason": "Invalid character"},
 {"raw": "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"x\\u000Ay\"}]}", "valid": false, "error": "invalid_catalog", "field": "description", "index": 0, "reason": "Control character"},
 {"raw": "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"x\\u0085y\"}]}", "valid": false, "error": "invalid_catalog", "field": "description", "index": 0, "reason": "Control character"}
]
```

### `caps` (12)

Six kinds are new; each is a generator the `notes` text defines and task 1 writes in Go.

| Kind | The document |
|---|---|
| `repeated_grants` | a set of `count` copies of the string `"atta:d.p"` |
| `repeated_resources` | one grant `{"permission":"atta:d.p.selected","resources":[...]}` with `count` copies of `"7"` |
| `grants_after_bad` | a set of `count` strings: `"atta:d.*"`, then `"atta:d.pN"` for N = 1..count-1 |
| `resources_after_bad` | one grant of `atta:d.p.selected` with `count` resources: `"*"`, then the decimal N for N = 1..count-1 |
| `grants_then_number` | the `count` strings `"atta:d.pN"` for N = 0..count-1, then one more element, the number `5` |
| `bytes_unclosed` | `[` followed by `size`-1 spaces |

All are written without whitespace and with one comma between elements, as the existing kinds.

| # | Kind | With | Expected | What it pins |
|---|---|---|---|---|
| 1 | `repeated_grants` | count 1,024 | valid; canonical `["atta:d.p"]` | 1,024 copies of one grant are within the cap and merge into one |
| 2 | `repeated_grants` | count 1,025 | `invalid_set`, `Too many grants` | grants are counted as written, before merging |
| 3 | `repeated_resources` | count 1,024 | valid; canonical `[{"permission":"atta:d.p.selected","resources":["7"]}]` | 1,024 copies of one resource are within the cap and are kept once |
| 4 | `repeated_resources` | count 1,025 | `invalid_grant`, `Too many resources`, grant 0 | resources are counted as written, before repeats are dropped |
| 5 | `grants_after_bad` | count 1,024 | `invalid_permission`, `Invalid character`, grant 0 | within the cap, the bad first grant decides |
| 6 | `grants_after_bad` | count 1,025 | `invalid_set`, `Too many grants` | Too many grants outranks every grant's own fault |
| 7 | `resources_after_bad` | count 1,024 | `invalid_grant`, `Invalid resource`, grant 0, resourceIndex 0 | within the cap, the bad first resource decides |
| 8 | `resources_after_bad` | count 1,025 | `invalid_grant`, `Too many resources`, grant 0 | Too many resources outranks Invalid resource in the same grant |
| 9 | `grants_then_number` | count 1,025 | `invalid_set`, `Malformed JSON` | Malformed JSON outranks Too many grants, wherever the bad element is |
| 10 | `bytes_unclosed` | size 1,048,576 | `invalid_set`, `Malformed JSON` | at the size cap, the structure decides |
| 11 | `bytes_unclosed` | size 1,048,577 | `invalid_set`, `Too large` | Too large outranks Malformed JSON |
| 12 | `merged_resources` | counts [1024, 1, 1] | `invalid_grant`, `Too many resources`, grant 1 | the first grant that crosses the cap is the one named |

<!-- vectors:caps -->
```json
[
 {"kind": "repeated_grants", "count": 1024, "valid": true, "canonical": "[\"atta:d.p\"]"},
 {"kind": "repeated_grants", "count": 1025, "valid": false, "error": "invalid_set", "reason": "Too many grants"},
 {"kind": "repeated_resources", "count": 1024, "valid": true, "canonical": "[{\"permission\":\"atta:d.p.selected\",\"resources\":[\"7\"]}]"},
 {"kind": "repeated_resources", "count": 1025, "valid": false, "error": "invalid_grant", "reason": "Too many resources", "grant": 0},
 {"kind": "grants_after_bad", "count": 1024, "valid": false, "error": "invalid_permission", "reason": "Invalid character", "grant": 0},
 {"kind": "grants_after_bad", "count": 1025, "valid": false, "error": "invalid_set", "reason": "Too many grants"},
 {"kind": "resources_after_bad", "count": 1024, "valid": false, "error": "invalid_grant", "reason": "Invalid resource", "grant": 0, "resourceIndex": 0},
 {"kind": "resources_after_bad", "count": 1025, "valid": false, "error": "invalid_grant", "reason": "Too many resources", "grant": 0},
 {"kind": "grants_then_number", "count": 1025, "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"kind": "bytes_unclosed", "size": 1048576, "valid": false, "error": "invalid_set", "reason": "Malformed JSON"},
 {"kind": "bytes_unclosed", "size": 1048577, "valid": false, "error": "invalid_set", "reason": "Too large"},
 {"kind": "merged_resources", "counts": [1024, 1, 1], "valid": false, "error": "invalid_grant", "reason": "Too many resources", "grant": 1}
]
```

### `notes`

The text is appended to the `notes` string of the file.

<!-- vectors:notes -->
```json
" Round 2 (2026-12-03) adds these 'caps' kinds, all written without whitespace and with one comma between elements: 'repeated_grants' is a set of count copies of the string \"atta:d.p\"; 'repeated_resources' is one grant {\"permission\":\"atta:d.p.selected\",\"resources\":[...]} holding count copies of \"7\"; 'grants_after_bad' is a set of count strings, the first \"atta:d.*\" and then \"atta:d.pN\" for N = 1..count-1; 'resources_after_bad' is one grant of \"atta:d.p.selected\" with count resources, the first \"*\" and then the decimal N for N = 1..count-1; 'grants_then_number' is the count strings \"atta:d.pN\" for N = 0..count-1 followed by one more element, the number 5; 'bytes_unclosed' is \"[\" followed by size-1 spaces. A valid 'caps' vector may give 'canonical', checked as in 'set'. 'resources' also pins the three-state answer (Set.Coverage in Go): 'all' true is the extent all; otherwise a non-empty 'resources' is the extent some with exactly those IDs in that order; otherwise it is the extent none. 'admit' runs Catalog.Admit: 'admitted' is the canonical JSON of the admitted set, and 'refused' lists, in canonical order (permission text, bytewise), the grants of the catalog's own service it refused, each with the reason Catalog.Check gives; grants of other services are in neither."
```

### `resources` (4, task 3)

The group keeps its shape; the `notes` text says how its two fields are the three states.

| # | Granted | Asked | Coverage | What it pins |
|---|---|---|---|---|
| 1 | `[{"permission": "atta:agents.read.selected", "resources": ["2"]}, {"permission": "atta:agents.read.selected", "resources": ["10", "1"]}]` | `atta:agents.read.selected` | some: `["1", "10", "2"]` | some: repeated grants are merged, in bytewise order |
| 2 | `["godeye:agents.read.all"]` | `atta:agents.read.selected` | none | none: scope all of another service |
| 3 | `["atta:agents.read.all"]` | `atta:agents.read.teams` | all | all: scope all covers a scope no grant names |
| 4 | `[{"permission": "atta:agents.read.selected", "resources": ["7"]}]` | `godeye:agents.read.selected` | none | none: the list of another service |

<!-- vectors:resources -->
```json
[
 {"granted": [{"permission": "atta:agents.read.selected", "resources": ["2"]}, {"permission": "atta:agents.read.selected", "resources": ["10", "1"]}], "permission": "atta:agents.read.selected", "all": false, "resources": ["1", "10", "2"]},
 {"granted": ["godeye:agents.read.all"], "permission": "atta:agents.read.selected", "all": false, "resources": []},
 {"granted": ["atta:agents.read.all"], "permission": "atta:agents.read.teams", "all": true, "resources": []},
 {"granted": [{"permission": "atta:agents.read.selected", "resources": ["7"]}], "permission": "godeye:agents.read.selected", "all": false, "resources": []}
]
```

### `admit` (1 catalog, 7 cases, task 4)

The catalog is the one `check` and `check_set` use: `jobs.retry` without scopes, `agents.edit`
with `all` and `selected`, `agents.read` with `selected`.

| # | Granted | Admitted | Refused | What it pins |
|---|---|---|---|---|
| 1 | `[]` | `[]` | none | an empty set |
| 2 | `["atta:jobs.retry", "atta:agents.edit.all", {"permission": "atta:agents.read.selected", "resources": ["2", "1"]}]` | `["atta:agents.edit.all",{"permission":"atta:agents.read.selected","resources":["1","2"]},"atta:jobs.retry"]` | none | every grant is declared |
| 3 | `["godeye:agents.read.all", "atta:jobs.retry", "com:users.edit", {"permission": "godeye:agents.read.selected", "resources": ["1"]}]` | `["atta:jobs.retry"]` | none | grants of other services are in neither list, scope all included |
| 4 | `["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["7"]}, "atta:jobs.retry"]` | `[{"permission":"atta:agents.read.selected","resources":["7"]},"atta:jobs.retry"]` | `atta:agents.read.all` Scope not admitted | a scope all the catalog no longer declares is refused and the rest is kept |
| 5 | `["atta:zzz.y", "atta:jobs.retry.all", "atta:agents.edit", {"permission": "atta:agents.edit.teams", "resources": ["1"]}, "atta:agents.read.all", "atta:agents.edit.all", "godeye:x.y.all"]` | `["atta:agents.edit.all"]` | `atta:agents.edit` Scope required; `atta:agents.edit.teams` Scope not admitted; `atta:agents.read.all` Scope not admitted; `atta:jobs.retry.all` Scope not allowed; `atta:zzz.y` Unknown permission | refusals come in canonical order, each with Check's reason |
| 6 | `["atta:agents.read.all"]` | `[]` | `atta:agents.read.all` Scope not admitted | nothing is left |
| 7 | `[{"permission": "atta:jobs.retry.selected", "resources": ["1"]}, {"permission": "atta:agents.edit.selected", "resources": ["2"]}, {"permission": "atta:agents.edit.selected", "resources": ["1", "2"]}]` | `[{"permission":"atta:agents.edit.selected","resources":["1","2"]}]` | `atta:jobs.retry.selected` Scope not allowed | repeated grants are merged before they are admitted |

<!-- vectors:admit -->
```json
[
 {"catalog": {"service": "atta", "permissions": [{"name": "jobs.retry", "description": "Retry a failed job"}, {"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "selected"]}, {"name": "agents.read", "description": "Read agents", "scopes": ["selected"]}]}, "cases": [
  {"granted": [], "admitted": "[]", "refused": []},
  {"granted": ["atta:jobs.retry", "atta:agents.edit.all", {"permission": "atta:agents.read.selected", "resources": ["2", "1"]}], "admitted": "[\"atta:agents.edit.all\",{\"permission\":\"atta:agents.read.selected\",\"resources\":[\"1\",\"2\"]},\"atta:jobs.retry\"]", "refused": []},
  {"granted": ["godeye:agents.read.all", "atta:jobs.retry", "com:users.edit", {"permission": "godeye:agents.read.selected", "resources": ["1"]}], "admitted": "[\"atta:jobs.retry\"]", "refused": []},
  {"granted": ["atta:agents.read.all", {"permission": "atta:agents.read.selected", "resources": ["7"]}, "atta:jobs.retry"], "admitted": "[{\"permission\":\"atta:agents.read.selected\",\"resources\":[\"7\"]},\"atta:jobs.retry\"]", "refused": [{"permission": "atta:agents.read.all", "reason": "Scope not admitted"}]},
  {"granted": ["atta:zzz.y", "atta:jobs.retry.all", "atta:agents.edit", {"permission": "atta:agents.edit.teams", "resources": ["1"]}, "atta:agents.read.all", "atta:agents.edit.all", "godeye:x.y.all"], "admitted": "[\"atta:agents.edit.all\"]", "refused": [{"permission": "atta:agents.edit", "reason": "Scope required"}, {"permission": "atta:agents.edit.teams", "reason": "Scope not admitted"}, {"permission": "atta:agents.read.all", "reason": "Scope not admitted"}, {"permission": "atta:jobs.retry.all", "reason": "Scope not allowed"}, {"permission": "atta:zzz.y", "reason": "Unknown permission"}]},
  {"granted": ["atta:agents.read.all"], "admitted": "[]", "refused": [{"permission": "atta:agents.read.all", "reason": "Scope not admitted"}]},
  {"granted": [{"permission": "atta:jobs.retry.selected", "resources": ["1"]}, {"permission": "atta:agents.edit.selected", "resources": ["2"]}, {"permission": "atta:agents.edit.selected", "resources": ["1", "2"]}], "admitted": "[{\"permission\":\"atta:agents.edit.selected\",\"resources\":[\"1\",\"2\"]}]", "refused": [{"permission": "atta:jobs.retry.selected", "reason": "Scope not allowed"}]}
 ]}
]
```

## Task 1: pin what the review found unpinned (findings 1 and 5)

**Files:** `permissions/vectors.json` (script: `set catalog caps notes`),
`tests/units/permissions/vectors_set_test.go`, `tests/units/permissions/vectors_catalog_test.go`.
No file of `permissions/` other than the vectors.

1. Run the script. `go test ./...` in `tests/units/permissions` now fails in
   `TestVectors_EveryGroupHasARunner` ("caps kind ... has no generator") and in
   `TestVectors_CapsSet`: that is the red.
2. `capsDocument` (in `vectors_set_test.go`) gets the six kinds of the table above, and the check
   that a `bytes` document has exactly `size` bytes also covers `bytes_unclosed`. The `kinds` map
   of `TestVectors_EveryGroupHasARunner` names them. The `vector` struct needs no field: `count`,
   `size`, `canonical`, `grant` and `resourceIndex` are there, and `checkSetOutcome` already
   compares `canonical` when a vector has one.
3. Everything passes **with no change to the package**. If a vector fails, stop and report: either
   the package has a bug the review did not see or the vector is wrong, and the coordinator decides
   which.
4. Three seeds for the fuzzer, under `tests/units/permissions/testdata/fuzz/FuzzParseSet/`
   (`round2-001` to `round2-003`), in the format of the files already there, holding the first
   three documents of the `set` table (they have no backslash, so they are safe to type).

## Task 2: merging repeats costs no more than the grants (finding 6)

Measured at `a8e9dd7` as `allocated` of `memory_test.go` measures (the growth of `TotalAlloc`
over one call, the document's bytes made before it), with `go run`; the race detector, which
`just check` uses, moves these by less than 5% except where a figure is given for it:

| Document | Bytes | Allocated today | The same grants under 1,024 different permissions |
|---|---|---|---|
| A: one grant of resources `0`..`1023`, then 1,023 grants of the resource `0` | 60,327 | 19,248,336 (319 times) | 392,048 (6.2 times) |
| B: 1,024 grants of one resource each, `0`..`1023` | 56,235 | 9,192,192 (163 times) | 310,736 (5.2 times) |

Every grant is `{"permission":"atta:d.p.selected","resources":[...]}`, no whitespace. Each repeat
allocates a whole new list; an early return when a grant adds nothing fixes A and leaves B.

**Tests first** (`tests/units/permissions/memory_test.go`, none of them parallel):

- `TestParseSet_RepeatsCostNoMoreThanTheirGrants`: documents A and B. Each parses to one grant of
  1,024 resources, and `allocated` is at most `10 * len(doc)`. A prototype of the rule below
  measured 6.5 and 6.2 times (6.7 and 6.5 under `-race`).
- `TestNewSet_RepeatsCostNoMoreThanTheirGrants`: the same two shapes as 1,024 `Grant` values built
  with `NewGrant`; `NewSet` allocates at most 262,144 bytes (today 18,954,608 and 8,979,888; the
  prototype 98,432 and 135,648, the same under `-race`).
- `TestParseSet_AValidDocumentCostsAtMostTwentyFourTimesItsSize`: two documents under
  `MaxDocumentBytes`, both valid, `allocated` at most `24 * len(doc)`. C: 171 grants
  `{"permission":"a:b.cN.d","resources":["0",...,"1023"]}` for N = 0..170 (1,042,991 bytes;
  measured 13.4 times, 15.5 under `-race`). D: 253 grants `{"permission":"a:b.cN.d","resources":[...]}` for N = 0..252,
  each with 1,024 copies of `"7"` (1,046,805 bytes; measured 19.0 times). These pass today and say
  what the design now states.
- `TestNewSet_MergingNeverWritesToAGrant` (in `set_test.go`, parallel, and it must pass under
  `-race`): build `s1` from grants that merge (`atta:a.b.selected` with `1`,`3`, then with `2`);
  from eight goroutines build `NewSet(append(s1.Grants(), extra)...)`, where `extra` adds resource
  `0`; afterwards `s1` marshals to what it marshalled before, `Allows(s1, ... on "0")` is false,
  and each original `Grant.Resources()` is unchanged.

**Code** (`permissions/set.go`, and the two callers in `set.go` and `json.go`): `merge` follows
one rule.

1. Count the resources of the new grant that the list does not hold (one pass over two sorted
   lists, no allocation). None: return, nothing allocated.
2. More than `MaxResources` in all: the same `Too many resources` as today, with the same `grant`
   index. Nothing allocated.
3. Otherwise the list grows. A list this build did not allocate (it is a `Grant`'s own array, or
   another `Set`'s) is copied once into a new one with room for at least twice its length, at most
   `MaxResources`; a list this build owns and that has room is merged in place, from the back.
   Which lists a build owns is kept beside the map while `NewSet` or `ParseSet` runs and is not
   part of the `Set`.

The order of faults does not change (the vectors and
`TestNewSet_MergeOneOverTheCapNamesTheLaterGrant` hold it). If the bounds cannot be met with this rule, report the numbers.

**Docs:** `ParseSet`'s comment, point 3, and `mergeSorted`'s (or its successor's): "a valid
document of MaxDocumentBytes allocates up to about twenty times its size in all (measured: 13.4
times with every grant full of decimal IDs, 19.0 times with one-byte resources), and repeated
grants add nothing to it". The design already says so.

## Task 3: `Set.Coverage` (finding 4, and the analysis)

**API** (new file `permissions/coverage.go`):

```go
// Extent says how much of a permission's resources a set covers. Its zero value is ExtentNone, so
// a value nobody set covers nothing.
type Extent uint8

const (
	ExtentNone Extent = iota // nothing: answer an empty list and run no query
	ExtentSome               // only the resources Coverage.Resources lists
	ExtentAll                // every resource of the kind: no filter
)

// String is "none", "some" or "all"; any other value is "none".
func (e Extent) String() string

// Coverage is what a set covers of one limited permission: the answer of Set.Coverage. Its zero
// value covers nothing.
type Coverage struct{ /* unexported: the extent and the sorted resources */ }

func (s Set) Coverage(permission string) Coverage
func (c Coverage) Extent() Extent
func (c Coverage) Resources() []string
```

**Rule.** For a limited `service:domain.action.scope`: the set holds `service:domain.action.all`,
`ExtentAll` and no resources, even when it also holds a list; otherwise it holds a grant of that
exact text, `ExtentSome` and its resources, sorted bytewise; otherwise `ExtentNone`. A text that
is invalid, has no scope or has the scope `all` gives `ExtentNone`. `Resources` returns a new copy
on every call and nil unless the extent is `ExtentSome`, so `Extent() == ExtentSome` exactly when
`len(Resources()) > 0`.

`Set.Resources` stays until task 8 so the suite keeps compiling; its doc gets
`// Deprecated: use Coverage. It is removed before the first tag.` now.

**Tests first:**

- `tests/units/permissions/coverage_test.go`: `TestSet_Coverage` with the cases of
  `TestSet_Resources` restated as extents (the listed IDs sorted: some; all wins over the list:
  all; all covers a scope nobody listed: all; nothing granted, a scope with no list, an unscoped
  text, a text with scope all, an invalid text, an empty text: none);
  `TestSet_Coverage_AllHasNoResources`; `TestSet_Coverage_ResourcesIsACopy`;
  `TestCoverage_ZeroValue` (`Coverage{}` is `ExtentNone`, nil resources); `TestExtent_String`
  (`none`, `some`, `all`, and `Extent(7)` is `none`).
- `TestVectors_Resources` (`vectors_requirement_test.go`) asserts the coverage: `all` true is
  `ExtentAll`; a non-empty `resources` is `ExtentSome` with exactly that list; otherwise
  `ExtentNone` with nil. Then run the script with `resources`.
- `property_test.go`: `TestProperty_CoverageAgreesWithAllows` beside
  `TestProperty_ResourcesAgreesWithAllows`: for every limited text and resource of the vocabulary,
  `Allows` is true exactly when the extent is all, or some and the list holds the resource; the
  list is sorted; some is never empty. `FuzzAllows` asserts the same.
- `example_test.go`: `ExampleSet_Coverage`, a `switch` over the three extents for a list handler,
  with `// Output:`.

**Docs:** `doc.go`'s sentence on `Set.Resources` becomes: "For a handler that lists what a caller
may see, Set.Coverage answers in three states, none, some (with the IDs) or all, so that nothing
can never be read as no filter."

## Task 4: `Catalog.Admit` (finding 2)

**API** (`permissions/catalog.go`):

```go
// Refused is a grant a catalog did not admit: its permission text, which parsed and is a catalog
// word, and the reason Check gives (Unknown permission, Scope not allowed, Scope required or
// Scope not admitted).
type Refused struct {
	Permission string
	Reason     string
}

func (c Catalog) Admit(s Set) (admitted Set, refused []Refused, err error)
```

**Rule.** The grants of the set are walked in canonical order. A grant of another service is in
neither result: it is not this catalog's to admit. A grant `Check` accepts is in `admitted` with
its resources. Any other is one `Refused`, so `refused` is in canonical order and nil when there
is none. `err` is only `ErrInvalidCatalog` with the reason `Zero catalog` (and no other pair), on
the zero `Catalog`, with the zero `Set` and nil. `CheckSet` is unchanged.

**Tests first:**

- `TestVectors_Admit` (`vectors_catalog_test.go`): `vectorCase` gains `Admitted *string` and
  `Refused []struct{ Permission, Reason string }` (json `admitted`, `refused`); a case compares the
  canonical JSON of `admitted` and the list, where an empty `refused` in the vector means nil.
  `TestVectors_EveryGroupHasARunner` covers `admit`. Then run the script with `admit`, and check
  the hash of "Vectors".
- `catalog_test.go`: `TestCatalog_Admit_ZeroCatalog` (an empty set, a set with grants, the zero
  `Set`: always the zero `Set`, nil and `Zero catalog`); `TestCatalog_Admit_KeepsResources`.
- `property_test.go`, over random sets and the test catalogs: `CheckSet(s) == nil` exactly when
  nothing is refused, and otherwise its fault names `refused[0]`'s permission and reason;
  `Admit(admitted)` gives `admitted` back and refuses nothing; `CheckSet(admitted)` is nil; every
  requirement `admitted` allows, `s` allows too; `admitted.Len() + len(refused)` is the number of
  grants of the catalog's service in `s`.
- `example_test.go`: `ExampleCatalog_Admit`, a set with a scope `all` the catalog no longer
  declares: the rest is admitted and the refusal printed.

**Docs.** No comment may still send Host to `CheckSet`, or the blind tester reads a doc that
contradicts itself:

- `catalog.go`, `CheckSet`: its second paragraph (Host on load) goes, and it says "Com checks a
  whole set with it; Host, which must not refuse a caller over one stale grant, uses Admit".
- `catalog.go`, the `Catalog` type: "so Host cannot skip CheckSet by accident: Check and CheckSet
  return" becomes "so Host cannot skip the catalog by accident: Check, CheckSet and Admit return".
- `requirement.go`, `Allows`: "which is why Host checks a set against the catalog when it loads it
  (Catalog.CheckSet)" becomes "which is why Host passes a set through the catalog when it loads it
  (Catalog.Admit)".
- `json.go`, `ParseSet`: "A set is checked against the catalog separately (Catalog.CheckSet)."
  becomes "A set meets the catalog separately: Catalog.CheckSet when Com assigns it, Catalog.Admit
  when Host loads it."
- `example_test.go`, `ExampleCatalog_CheckSet`: its comment becomes "A set built when the catalog
  still declared all: CheckSet refuses it whole, which is what Com wants."
- `doc.go`, "Catalogs": "Allows reads no catalog, and scope all is the one grant that reaches past
  its own text, so Host passes to Allows only the set Catalog.Admit returned: a scope all the
  catalog has dropped is refused there and the caller keeps the rest."
- **Check:** `grep -n "CheckSet" permissions/*.go` shows no sentence in which Host calls it.

## Task 5: nothing prints a resource ID (finding 7)

**API** (new file `permissions/print.go`; value receivers, on `Set`, `Grant`, `Requirement` and
`Coverage`):

```go
func (s Set) Format(f fmt.State, verb rune)
func (s Set) LogValue() slog.Value
```

`Format` writes the same text for every verb and flag; `LogValue` is that text as a string value.

| Value | Text |
|---|---|
| a `Set` of three grants, and the zero `Set` | `permissions.Set{grants: 3}`, `permissions.Set{grants: 0}` |
| a `Grant` without resources | `permissions.Grant{atta:jobs.retry}` |
| a `Grant` of a limited scope | `permissions.Grant{atta:agents.edit.selected, resources: 2}` |
| the zero `Grant` | `permissions.Grant{}` |
| a `Requirement` with a resource | `permissions.Requirement{atta:agents.edit.selected, on one resource}` |
| a `Requirement` without one | `permissions.Requirement{atta:jobs.retry}` |
| the zero `Requirement` | `permissions.Requirement{}` |
| a `Coverage` | `permissions.Coverage{none}`, `permissions.Coverage{some, resources: 2}`, `permissions.Coverage{all}` |

`Set.MarshalJSON` is unchanged: it is the document. `Permission` and `Refused` hold only catalog
words and need nothing.

**Tests first** (`tests/units/permissions/print_test.go`): every value above, built with the
resource `zzmark77`, through `%v`, `%+v`, `%#v`, `%s`, `%q`, `%x`, `%d`, `fmt.Sprint` and
`fmt.Sprintln`, gives exactly its text; the same values as an attribute of `slog`'s text and JSON
handlers, as elements of a slice, as values of a map, behind a pointer, and as an **exported**
field of a struct printed with `%+v`, never show `zzmark77`.

**Docs** (`doc.go`, a section "Printing"): "Set, Grant, Requirement and Coverage print how many
resources they hold, never which, through every fmt verb and through log/slog. Two things are the
caller's: a struct that holds one of them in an unexported field and is printed whole shows what
is inside, because fmt cannot call a method through an unexported field; and a Set in an exported
field is written by slog's JSON handler as its document, IDs included. So Host's principal has a
LogValue of its own."

## Task 6: behind `httpserver` (findings 3 and 8)

Doc only. `doc.go` gets the section "Behind httpserver":

> A Set's Can fits httpserver's Principal, and Host's principal is its own struct around the set
> Admit returned. Three rules are the authenticator's. Without a credential it returns nil, nil:
> httpserver takes any struct for a caller, a zero Set included, so returning one lets
> Authenticated pass a caller nobody identified. It reads each caller's set into a new value. And
> it wraps this package's faults, which are all InvalidArgument and would reach the client as a 400:
> a set that came with the credential is the caller's bad credential, so Host's own Unauthenticated;
> a set Com sent is Com's bug, so Host's own Internal; and when Com did not answer, Host's own
> Unavailable, never an empty set.

The comment of `Set` replaces "so httpserver's nil check never mistakes it for an anonymous
caller" with "so httpserver takes it for a caller even when it is empty: an authenticator returns
nil, never a zero Set, when there is no credential". `Set.Can`'s comment keeps the rest.

A set no longer travels in a token (design, item 16), so two comments of `json.go` change:
`ParseSet`'s "so a token stays short when it holds no lists" becomes "so a document stays short
when it holds no lists", and `UnmarshalJSON`'s "a Set field of a token or a document" becomes "a
Set field of a larger document". **Check:** `grep -n "token" permissions/*.go
tests/units/permissions/example_test.go` shows only the scanner's "a NUL is never a valid token
start".

## Task 7: benchmarks and the remaining docs

- `tests/bench/permissions`: `BenchmarkCoverage` (none; some of 10 resources; all),
  `BenchmarkAdmit` (a set of 100 grants, all admitted; the same with ten refused) and
  `BenchmarkParseSet/1024_repeats` (document B of task 2). `go vet` and one run of each.
- `docs/ERRORS.md`, section `918`: one sentence after the table: "`Catalog.Admit` reports a refused
  grant as text (the permission and one of `91806`'s reasons) and returns only `91805` with `Zero
  catalog`." No code changes.
- `.superpowers/blind/permissions.txt`: `go doc -all` of the package again, for the blind tester.

Then stop and report to the coordinator: the commits, `just check`, the fuzz runs
(`-fuzztime 30s` of each of the four targets) and the hash of `vectors.json`.

## Task 8: `Set.Resources` goes (after the coordinator's edit)

**The coordinator** edits `tests/units/permissions/blind_test.go`, because a blind test is edited
only when it contradicts the design, and the design now says `Coverage`. Three places, the cases
unchanged:

1. `TestBlindZeroSet`: the check `if all, ids := set.Resources("atta:agents.edit.selected"); all ||
   len(ids) != 0` becomes `if c := set.Coverage("atta:agents.edit.selected"); c.Extent() !=
   permissions.ExtentNone || c.Resources() != nil`, and its message prints `c.Extent()` and
   `c.Resources()`.
2. `TestBlindSetConcurrentUse`: `_, ids := s.Resources("atta:agents.edit.selected")` becomes
   `ids := s.Coverage("atta:agents.edit.selected").Resources()`.
3. `TestBlindSetResources` becomes `TestBlindSetCoverage`: the table's `all bool` is an `extent
   permissions.Extent` (`ExtentSome` for the first case, `ExtentNone` for the other seven); each
   case compares `c.Extent()` and `fmt.Sprint(c.Resources())`; the loop over the unscoped, scope-all
   and invalid texts checks `c.Resources() == nil`; the loop over `atta:teams.edit.selected` and
   `atta:teams.edit.own` checks `ExtentAll`; the copy check changes `Resources()[0]` and reads it
   again. The comment above the loop quotes the new doc sentence.

The commit says why: "the blind tests follow Coverage, which replaced Set.Resources in the design
of 2026-12-03".

**The implementer**, after that commit: remove `Set.Resources`; remove `TestSet_Resources`,
`TestSet_Resources_AllTrueHasNoList`, `TestSet_Resources_ReturnsACopy`,
`TestProperty_ResourcesAgreesWithAllows` and `ExampleSet_Resources` (their cases live in the
coverage tests since task 3); `FuzzAllows` keeps only the coverage assertion. Nothing in the
repository names `Set.Resources` afterwards (`grep -rn 'Resources("' permissions tests` finds
nothing).

**Final checks:** `just check`; the four fuzz targets for 30 seconds each; the hash of "Vectors";
`go doc -all` into `.superpowers/blind/permissions.txt` once more.

## After the build

1. An Opus code review of the round's diff, with this plan, the design and the analysis.
2. A blind round on what is new: an Opus tester that sees only the new `go doc -all`,
   `docs/ERRORS.md` and `docs/CONVENTIONS.md` writes `TestBlindRound2*` in `blind_test.go`
   (`Coverage`, `Admit`, printing, the cost of repeats as the doc states it); a fixer if needed.
3. The coordinator updates `docs/superpowers/handoff/permissions.md`: the test counts, and the
   paragraph for `CLAUDE.md` (`Catalog.Admit` where it says `Catalog.CheckSet`, `Set.Coverage`,
   the lookup instead of a token).
