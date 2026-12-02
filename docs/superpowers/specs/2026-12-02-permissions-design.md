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
7. **`all` is reserved** as a service, a domain or an action (`all:jobs.retry`, `atta:all.read`,
   `atta:agents.all` are refused), so nothing reads like a wildcard. `*` is not a character of the
   grammar at all. As a scope, `all` covers every limited scope of its permission, declared or not
   (see "Requirements and `Allows`").
8. **No "any scope" check.** A requirement without a scope matches only a grant without a scope;
   a handler that lists what a caller may see asks `Set.Resources` instead (see below).
9. **Caps:** 1,024 grants per set, 1,024 resources per grant, 1 MiB per JSON document,
   1,024 permissions per catalog, 32 scopes per permission, resource IDs of 1 to 64 bytes of `[A-Za-z0-9_-]`, descriptions
   of 1 to 256 bytes. Constants in `limits.go`.
10. **Repeated grants are merged**, not refused: Com's role expansion produces repeats naturally.
11. **A grant in JSON is a string or an object** (`"atta:jobs.retry"` or
    `{"permission":"...","resources":[...]}`), so a token stays short when it holds no lists.
12. **Fault module `918`**, the next free number on `main`. `feat/approvals`, built in parallel,
    already took `919` and names `918` as this package's.
13. **Resource IDs are compared as exact text.** `"7"`, `"007"` and `"-7"` are three resources;
    callers use the canonical form (snowflake decimal, lowercase UUID). The character set
    `[A-Za-z0-9_-]` leaves out URNs and emails on purpose.
14. **Host must check a set against the catalog when it loads it** (`Catalog.CheckSet`), because
    `.all` is the one grant shape that reaches past its own text: a token minted before a catalog
    dropped `all` would otherwise keep every resource.
15. **The vectors live in the module** (`permissions/vectors.json`, versioned by `"version"`), and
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
5. the service, as a lone segment (below): a `.` in it is `Invalid character`;
6. the part after `:` split on `.`: fewer than 2 pieces `Too few segments`, more than 3
   `Too many segments`;
7. each segment left to right (service, domain, action, scope): empty `Empty segment`, over 31
   bytes `Segment too long`, first byte not `a-z` `Segment must start with a letter`;
8. service, domain or action equal to `all`: `Reserved word`. It is the last check, so
   `all:jobs` is `Too few segments` and `:jobs.retry` is `Empty segment` (not `No service`).

A **lone segment** (a catalog's service or scope) is checked in the same order: empty
`Empty segment`, a byte outside `a-z 0-9 _` `Invalid character`, over 31 bytes `Segment too long`,
a first byte not `a-z` `Segment must start with a letter`, then (a service) `all` `Reserved word`.
One helper serves both, so the two orders cannot drift.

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
first resource, left to right, that is not a resource: `Invalid resource` with pair
`resourceIndex` (its zero-based index). Repeated resources are kept once. In Go,
`NewGrant(p)` and `NewGrant(p, []string{}...)` are the same call (no resources); only JSON can say
`"resources": []`, and JSON refuses it on a grant that takes none.

A **set** is the grants of one user, any number of services. `NewSet(grants...)` and `ParseSet`
merge grants with the same permission text (resources joined). More than 1,024 grants as written:
`Too many grants`. The resource cap holds **after merging** too: the grant whose merge takes a
permission over 1,024 distinct resources is refused with `Too many resources` and its own `grant`
index (the later grant, the one that crossed), so every set `ParseSet` returns marshals to a document `ParseSet` accepts. A zero `Grant`
passed to `NewSet` is `ErrInvalidGrant` with reason `Zero grant`.

`Grant`, `Set`, `Permission` and `Requirement` are structs with unexported fields; their zero values
are valid and deny everything (a zero `Set` is empty, a zero `Requirement` is never allowed), and
every constructor returns the zero value with its error. `Set` is not a map or a pointer, so
`httpserver`'s nil check never mistakes it for an anonymous caller.

### JSON

```json
["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]
```

`ParseSet` reads in this order:

1. more than 1 MiB: `Too large`;
2. the structure of the whole document: `Malformed JSON` for invalid JSON, invalid UTF-8, a byte
   order mark, a `\u` escape of a lone surrogate (Go's decoder would turn it into U+FFFD, serde
   refuses it, so Go checks by hand), trailing data, a top level that is not an array, an element that is neither a string nor an object, a
   key other than `permission` and `resources` (case-sensitive), a repeated key, a missing
   `permission`, a value of the wrong JSON type (`null` included: a Rust `Option<Vec<_>>` with
   `#[serde(default)]` would accept `"resources": null`, so it must not be written that way). Keys
   are compared after unescaping (`"permission"` is `permission`, and a repeat spelled with an
   escape is a repeat; serde's derived structs also accept a JSON array in field order, which
   must be refused). One reason for all of them, so two JSON libraries never disagree on which
   structural problem they saw first;
3. more than 1,024 elements: `Too many grants`. The reader still scans the whole structure (so
   `Malformed JSON` outranks every cap) but keeps no more than cap + 1 elements of any list, so a
   hostile 1 MiB document the caps cut off costs a few times its size in memory (a valid one
   with every grant full peaks at about seven times);
4. each grant left to right, as `NewGrant` checks it; the fault is that grant's own
   (`ErrInvalidPermission` or `ErrInvalidGrant`) with the pair `grant` (zero-based index).

`MarshalJSON` writes the canonical form: grants sorted by permission text (bytewise), resources
sorted bytewise and unique, a grant without resources as a plain string, an object's keys in the
order `permission`, `resources`, no whitespace, no escapes (every valid text and resource is ASCII
that JSON writes as it is). The vectors pin it. Canonical output is never longer than the
`ParseSet` input it came from, so it stays under 1 MiB; a `Set` built with `NewSet` may be larger,
and `MarshalJSON` writes it anyway.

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
- a limited grant's resources answer only under its own scope name, so a `selected` grant never
  answers a `teams` requirement;
- adding a grant never turns an allowed requirement into a denied one.

**Every scope of one permission selects the same kind of resource**, the one its domain names
(`agents.edit.selected` and a future `agents.edit.own` both select agents). That is why `all`
covers them all. A different kind of resource is a different permission (`teams.edit.selected`),
never a scope; a catalog cannot check this, so its doc says it.

`Allows` reads no catalog. Every grant shape but one can only satisfy a requirement with exactly its
own text, so a grant the catalog would refuse is harmless; the exception is `s:d.a.all`, which
covers every `s:d.a.X`. So a set is checked against the catalog when Com assigns it **and** when
Host loads it (`Catalog.CheckSet`, item 14). `Requirement` precomputes its lookup keys (its text and,
for a limited scope, the `s:d.a.all` text), so `Allows` is two map lookups and allocates nothing.

`NewRequirement` checks the permission text first (`ErrInvalidPermission`), then the resource rules
in the table's order.

`Set.Can(permission string) bool` is `Allows` for a requirement with no resource, false when the
text is not a valid requirement, so a `Set` fits `httpserver.Principal` (`Require("atta:jobs.retry")`).
It parses its text on each call (cheap: no allocation); a limited text such as
`atta:agents.edit.selected` always gives false, since it needs a resource: a route checks a limited
scope inside its handler with `Allows`. For package-level constants, `MustRequire(permission)`
panics on an invalid text only; given a limited text it returns a requirement with no resource,
which `Allows` denies, and `Requirement.On(resource) (Requirement, error)` returns a copy for one
resource, checked as `NewRequirement` checks it (`On` on an unscoped or `all` requirement is
`Resource without a scope` or `Resource with scope all`).
`Set.Resources(permission string) (all bool, resources []string)` answers, for a limited
`s:d.a.X`, whether the set holds `s:d.a.all` and otherwise the sorted IDs of `s:d.a.X`: the list
filter a "list what I may see" handler needs; with `all` true the list is nil. For an unscoped,
`all` or invalid text it gives
`false, nil`. **`false` with no resources means "nothing"**, never "no filter": a handler must
answer an empty list, not run a query with an empty `IN`.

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
(Unicode category Cc: U+0000-U+001F and U+007F-U+009F, what Rust's `char::is_control`
gives) `Control character`; a scope that is not a segment (its reason), a scope
twice `Repeated scope`. An absent or empty `scopes` is a permission without scope.

The order is pinned for the vectors: `Too large`; `Malformed JSON` (the whole document: a top level
that is not an object, keys other than `service`/`permissions` and `name`/`description`/`scopes`,
a missing `service`, `permissions`, `name` or `description`, wrong types, `null`); the service;
`No permissions` / `Too many permissions`; then each permission in order, its name, then its
description, then its scope count (over 32: `Too many scopes`), then its scopes left to right. A service or a scope is a lone segment (Grammar). A
name: empty `Empty`, over 63 bytes
`Too long`, a byte outside `a-z 0-9 _ .` `Invalid character`, not exactly two pieces split on `.`
`Not domain.action`, each segment as above, `Reserved word`, `Repeated name`.

`Repeated name` names the later occurrence's `index`. A zero `Catalog` (no service: a failed load
that was ignored) refuses everything: `Check` and `CheckSet` return `ErrInvalidCatalog` with reason
`Zero catalog`, so Host cannot skip item 14 by accident. `Catalog.CheckSet(set)` checks the set's
grants of the catalog's own service in canonical order and returns the first failure with pair
`permission`; grants of other services are not its business. `Catalog.Check(grant)` says whether
Com may assign the grant: another service `Other service`,
an undeclared name `Unknown permission`, a scope on an unscoped permission `Scope not allowed`, no
scope on a scoped one `Scope required`, a scope not declared `Scope not admitted`. The order is
that one.

## Faults (module 918)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91801` | `ErrInvalidPermission` | `InvalidArgument` | Invalid permission | `reason` (Grammar); `grant` inside a set; never the text |
| `91802` | `ErrInvalidGrant` | `InvalidArgument` | Invalid grant | `permission`, `reason` (`Resources not allowed`, `No resources`, `Too many resources`, `Invalid resource`, `Zero grant`), `resourceIndex` (with `Invalid resource`); `grant` inside a set |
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
`requirement`, `allows` (set, permission, resource → `allowed`), `resources`, `catalog`, `check`
and `caps` (documents too large to write out, described by a generator the `notes` field defines).
A `grant` vector is run by wrapping its `json` in a one-element array and parsing it as a set
(`grant` index 0 on failure). `error` is a name (`invalid_permission`, `invalid_grant`, `invalid_set`,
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
