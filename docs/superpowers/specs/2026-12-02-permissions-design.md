# permissions: design

Status: **proposed** (2026-12-02, Linear DEVOPS-511), not yet approved by the founder. The build
follows every default below; each item of "Open for the founder" is a default the founder may
overturn, and the code keeps each one in a single place so overturning it is a small change.

## Open for the founder

The format `service:domain.permission[.scope]` and the founder's examples (`atta:jobs.retry`,
`agentes.edit.all`) are all this design was given. What the scope means beyond `all` is **not
confirmed**; the reading below is the lead engineer's.

1. **What the third segment is.** Default: an optional *scope*. `all` means every resource of the
   kind the permission acts on; any other scope name (`selected` by convention) is a *limited
   scope* whose grant carries the list of resource IDs it covers. A permission without a scope
   (`atta:jobs.retry`) is an action that is not about one resource. Recommendation: keep it.
2. **How a limited scope is expressed.** Default: a list of resource IDs carried by the grant next
   to the permission text (`{"permission":"atta:agents.edit.selected","resources":["12","7"]}`),
   never inside the text. Rejected: IDs in the text (`atta:agents.edit[12,7]`: the text grows
   without bound and stops being a catalog entry); filters (`region=eu`: needs a query language
   and resource attributes the checker does not have). Extension path: v1 has two scope kinds,
   `all` and *list*; a later kind (a filter, "own") is declared per scope in the catalog and
   matched by its own rule, and until a kind is known `Allows` denies it. Recommendation: lists
   now, filters only when a service needs one.
3. **Explicit denials.** Default: none. A set only grants; `Allows` is monotone (adding a grant
   never takes a permission away), which is what makes the rule checkable by properties and
   identical in Go and Rust. Recommendation: no denials; if one is needed, remove the grant in Com.
4. **Groups (roles).** Default: none in this package. Com owns roles and expands them into a flat
   set of grants before it hands the set to Host; Host never sees a role. Recommendation: keep
   roles in Com; a catalog may later declare named bundles if two services need the same ones.
5. **Local and qualified names.** `agentes.edit.all` has no service. Default: a catalog names its
   permissions locally (`agents.edit`, the service is the catalog's), while grants, requirements,
   tokens and the vectors always use the qualified text (`atta:agents.edit.all`).
6. **Character set.** Default: segments are `[a-z][a-z0-9_]*`, 1 to 31 bytes: lowercase ASCII,
   digits, underscore; no hyphen, capitals or accents (`agentes` is fine, `acción` is not). No
   case folding or trimming anywhere, so Go and Rust cannot disagree on a normalization.
7. **`all` is reserved** as a domain or an action (`atta:all.read`, `atta:agents.all` are
   refused), so nothing reads like a wildcard. `*` is not a character of the grammar at all.
8. **No "any scope" check.** A requirement without a scope matches only a grant without a scope;
   a handler that lists what a caller may see asks `Set.Resources` instead (see below).
9. **Caps:** 1,024 grants per set, 1,024 resources per grant, 1 MiB per JSON document,
   1,024 permissions per catalog, resource IDs of 1 to 64 bytes of `[A-Za-z0-9_-]`, descriptions
   of 1 to 256 bytes. Constants in `limits.go`.
10. **Repeated grants are merged**, not refused: Com's role expansion produces repeats naturally.
11. **A grant in JSON is a string or an object** (`"atta:jobs.retry"` or
    `{"permission":"...","resources":[...]}`), so a token stays short when it holds no lists.
12. **Fault module `918`**, the next free number on `main`. `feat/approvals` is built in parallel
    and may claim it too; whoever merges second renumbers (see the handoff).
13. **The vectors live in the module** (`permissions/vectors.json`, versioned by `"version"`), and
    GodEye copies them at a tag. They assert reasons and error names, never fault numbers.

## Intent

Each G3deon service (Atta, GodEye) declares the permissions it understands; Com assigns them to
users; Host enforces them on every call. Today nothing shares the format, so each would parse and
match by its own rule. `permissions` is that rule, once, in Go, with vectors that GodEye (Rust)
passes too.

**Goals:** one grammar for a permission's text; a catalog per service; a set of grants per user,
from JSON; one pure function `Allows(granted, required)` that denies by default; the same results
in Go and Rust, pinned by shared vectors.
**Non-goals:** storing grants, roles, users (Com); authentication (Host, `httpserver`); attribute
or policy engines.
**Anti-goals:** wildcards; denials; a more specific grant satisfying a more general requirement;
anything `Allows` decides from data it was not given (no catalog lookup, no I/O, no clock).

## Module

`go.g3deon.com/pkgs/permissions`: standard library and `go.g3deon.com/pkgs/fault` only. No logger:
the package is pure and returns faults; the caller logs. No configuration: the caps are constants
(item 9). Tests in `tests/units/permissions`, benchmarks in `tests/bench/permissions`.

## Grammar

```
permission = service ":" domain "." action [ "." scope ]
segment    = [a-z] [a-z0-9_]{0,30}          ; service, domain, action, scope
resource   = [A-Za-z0-9_-]{1,64}
```

`Parse` checks in this order and the first failure decides `reason`:

1. empty text: `Empty`;
2. more than 127 bytes: `Too long` (four segments of 31 bytes, a colon and two dots);
3. any byte outside `a-z 0-9 _ . :`: `Invalid character` (the whole text is scanned first, so
   capitals, `*`, spaces and non-ASCII all land here);
4. no `:`: `No service`; more than one: `Too many colons`;
5. the service segment (rules in 7);
6. the part after `:` split on `.`: fewer than 2 pieces `Too few segments`, more than 3
   `Too many segments`;
7. each segment left to right (service, domain, action, scope): empty `Empty segment`, over 31
   bytes `Segment too long`, first byte not `a-z` `Segment must start with a letter`;
8. domain or action equal to `all`: `Reserved word`.

`String` gives back the exact text; a valid text has one spelling, so parse and print round-trip.

## Grants and sets

A **grant** is a permission plus, for a limited scope, the resources it covers:

| Scope | Resources | Example |
|---|---|---|
| none | none allowed | `atta:jobs.retry` |
| `all` | none allowed | `atta:agents.edit.all` |
| any other name (limited) | 1 to 1,024 | `atta:agents.edit.selected` + `["12","7"]` |

`NewGrant(permission, resources...)` and the JSON form check, after the permission text: resources
given (in JSON, the key present, even `[]`) with no scope or with `all`: `Resources not allowed`;
a limited scope with none: `No resources`; more than 1,024 as written: `Too many resources`; the
first resource, left to right, that is not a resource: `Invalid resource` with pair `resource`
(its zero-based index). Repeated resources are kept once.

A **set** is the grants of one user, any number of services. `NewSet(grants...)` and `ParseSet`
merge grants with the same permission text (resources joined). More than 1,024 grants as written:
`Too many grants`.

### JSON

```json
["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]
```

`ParseSet` reads in this order:

1. more than 1 MiB: `Too large`;
2. the structure of the whole document: `Malformed JSON` for invalid JSON, invalid UTF-8, trailing
   data, a top level that is not an array, an element that is neither a string nor an object, a
   key other than `permission` and `resources` (case-sensitive), a repeated key, a missing
   `permission`, a value of the wrong JSON type (`null` included). One reason for all of them, so
   two JSON libraries never disagree on which structural problem they saw first;
3. more than 1,024 elements: `Too many grants`;
4. each grant left to right, as `NewGrant` checks it; the fault is that grant's own
   (`ErrInvalidPermission` or `ErrInvalidGrant`) with the pair `grant` (zero-based index).

`MarshalJSON` writes the canonical form: grants sorted by permission text (bytewise), resources
sorted bytewise and unique, a grant without resources as a plain string. The vectors pin it.

## Requirements and `Allows`

A **requirement** is what a call needs: a permission and, for a limited scope, the one resource
the call acts on. `NewRequirement(permission, resource)` (resource `""` for none):

| Requirement | Resource | Satisfied by |
|---|---|---|
| `s:d.a` | none (one given: `Resource without a scope`) | a grant `s:d.a` |
| `s:d.a.all` | none (one given: `Resource with scope all`) | a grant `s:d.a.all` |
| `s:d.a.X` (X limited) | required (`Scope needs a resource`; bad: `Invalid resource`) | a grant `s:d.a.all`, or a grant `s:d.a.X` whose resources hold it |

```go
func Allows(granted Set, required Requirement) bool
```

Everything else is denied: an empty set, the zero `Requirement`, another service, another scope
name. Comparison is bytewise on the exact text. The rules mean:

- a limited grant never satisfies `all` nor a requirement without a scope;
- a grant without a scope never satisfies a scoped requirement, and `all` never satisfies a
  requirement without a scope (they are different permissions; the catalog lets a permission have
  only one of the two shapes);
- `X` covers the resource kind its name says, so `selected` never answers for `teams`;
- adding a grant never turns an allowed requirement into a denied one.

`Allows` reads no catalog: a set is checked against the catalog when Com assigns it, and Host may
check it again on load, but `Allows` stays safe on a set nobody checked, because a grant the
catalog would refuse can only satisfy a requirement with exactly its own text.

`Set.Can(permission string) bool` is `Allows` for a requirement with no resource, false when the
text is not a valid requirement, so a `Set` fits `httpserver.Principal` (`Require("atta:jobs.retry")`).
`Set.Resources(permission string) (all bool, resources []string)` answers, for a limited
`s:d.a.X`, whether the set holds `s:d.a.all` and otherwise the sorted IDs of `s:d.a.X`: the list
filter a "list what I may see" handler needs. `MustRequire(permission)` panics on a bad text, for
route constants.

## Catalog

```json
{"service": "atta", "permissions": [
  {"name": "jobs.retry", "description": "Retry a failed job"},
  {"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "selected"]}
]}
```

`NewCatalog(service, definitions...)` and `ParseCatalog(data)` refuse, with pairs `field`
(`service`, `permissions`, `name`, `description`, `scopes`), `index` (the permission's, when there
is one) and `reason`: the structural problems of the JSON as `Malformed JSON` (same strictness as
sets) and `Too large` over 1 MiB; a service that is not a segment (the segment's reason); no
permissions `No permissions`; over 1,024 `Too many permissions`; a name that is not two segments
`Not domain.action`, a bad segment (its reason), `Reserved word`, a name twice `Repeated name`; a
description empty `Empty`, over 256 bytes `Too long`, with a control character
(U+0000-U+001F, U+007F) `Control character`; a scope that is not a segment (its reason), a scope
twice `Repeated scope`. An absent or empty `scopes` is a permission without scope.

The order is pinned for the vectors: `Too large`; `Malformed JSON` (the whole document: a top level
that is not an object, keys other than `service`/`permissions` and `name`/`description`/`scopes`,
a missing `service`, `permissions`, `name` or `description`, wrong types, `null`); the service;
`No permissions` / `Too many permissions`; then each permission in order, its name, then its
description, then its scopes left to right. A lone segment (service, scope) is checked as: empty
`Empty segment`, over 31 bytes `Segment too long`, a byte outside `a-z 0-9 _` `Invalid character`,
a first byte not `a-z` `Segment must start with a letter`. A name: empty `Empty`, over 63 bytes
`Too long`, a byte outside `a-z 0-9 _ .` `Invalid character`, not exactly two pieces split on `.`
`Not domain.action`, each segment as above, `Reserved word`, `Repeated name`.

`Catalog.Check(grant)` says whether Com may assign the grant: another service `Other service`,
an undeclared name `Unknown permission`, a scope on an unscoped permission `Scope not allowed`, no
scope on a scoped one `Scope required`, a scope not declared `Scope not admitted`. The order is
that one.

## Faults (module 918)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91801` | `ErrInvalidPermission` | `InvalidArgument` | Invalid permission | `reason` (Grammar); `grant` inside a set; never the text |
| `91802` | `ErrInvalidGrant` | `InvalidArgument` | Invalid grant | `permission`, `reason`, `resource` (index, with `Invalid resource`); `grant` inside a set |
| `91803` | `ErrInvalidSet` | `InvalidArgument` | Invalid permission set | `reason`: `Too large`, `Malformed JSON`, `Too many grants` |
| `91804` | `ErrInvalidRequirement` | `InvalidArgument` | Invalid permission requirement | `permission`, `reason`: `Resource without a scope`, `Resource with scope all`, `Scope needs a resource`, `Invalid resource` |
| `91805` | `ErrInvalidCatalog` | `InvalidArgument` | Invalid permission catalog | `field`, `index`, `reason`; `name` once the name is valid |
| `91806` | `ErrNotInCatalog` | `InvalidArgument` | The permission is not in the catalog | `permission`, `reason` |

A permission text is named in a pair only once it parsed (it is then a catalog word, not personal
data); a refused text and a resource ID never appear. A requirement's text problems are
`ErrInvalidPermission`. All six are the caller's to fix; a denial is not a fault (`Allows` is a
bool), and the HTTP edge answers it with `httpserver.ErrPermissionDenied`.

## Test vectors

`permissions/vectors.json`, written with this design and before the code, so the implementation is
measured against them and not the other way round. Groups: `permission` (text → valid, or `error`
and `reason`), `grant`, `set` (document → valid and `canonical`, or `error`, `reason`, `grant`),
`requirement`, `allows` (set, permission, resource → `allowed`), `resources`, `catalog` and
`check`. `error` is a name (`invalid_permission`, `invalid_grant`, `invalid_set`,
`invalid_requirement`, `invalid_catalog`, `not_in_catalog`), so a renumbering never breaks GodEye.
Inputs that are not valid JSON are written as strings in a `raw` field. The Go unit suite runs all
of them; a vector is changed only with the design.

## Tests

Table tests per rule; the vectors; fuzzing (`FuzzParse`: no panic, valid texts round-trip, refused
ones match a reference regexp; `FuzzParseSet`: no panic, valid documents re-marshal to a fixed
point; `FuzzAllows`: the properties); properties over generated sets (empty denies, monotone, no
widening, service and scope isolation, `Can` equals `Allows`); a committed seed corpus under
`testdata/fuzz`; examples in `example_test.go` with `doc.go`'s block copied from them; a blind round.

## Benchmarks

`tests/bench/permissions`: `Parse`, `ParseSet` at 10 and 100 grants, `Allows` hit and miss on a set
of 100 grants (a map lookup, no allocation), `Can`. No library to choose.

## Files

`permissions/`: `doc.go`, `faults.go`, `limits.go`, `permission.go`, `grant.go`, `set.go`,
`json.go`, `requirement.go`, `catalog.go`, `vectors.json`, `go.mod`.
`tests/units/permissions/`, `tests/bench/permissions/`. `docs/ERRORS.md` gets the `918` section and
registry row on the branch (the blind tester reads it); `README.md`, `CLAUDE.md`, `docs/progress.svg`
and `docs/bench` go through `docs/superpowers/handoff/permissions.md`.

## Calls made by the lead engineer

- Structural JSON problems share one reason, so Go's decoder and serde agree by construction; the
  Go side checks the whole document's structure before any grant (UTF-8 and duplicate keys by hand,
  since `encoding/json` folds key case and keeps the last duplicate).
- `Allows` takes a `Requirement`, not a string, so the resource rule is checked once where the
  requirement is built (usually a route constant).
- The text cap is 127 bytes, exactly the longest valid text, so `Too long` is cheap and never
  refuses a valid permission.
