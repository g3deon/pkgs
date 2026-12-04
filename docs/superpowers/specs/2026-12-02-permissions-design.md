# permissions: design

Status: **decided** (founder, 2026-12-04; Linear DEVOPS-511). The founder ruled on every item that
was open, and asked for two things the package did not have: the scope `own` and explicit denials.
What `main` holds is round 2. **Round 3** is this document's `own`, denials, the eight answers of
`Coverage`, `Denies`, the generic wording of the docs and the speed of an ordinary set; its plan is
`docs/superpowers/plans/2026-12-04-permissions-round3.md`, and every paragraph marked *(round 3)*
describes what that plan builds, not what is built today.

Earlier rounds: round 1 is the package (2026-12-02); round 2 (2026-12-03, plan
`docs/superpowers/plans/2026-12-03-permissions-round2.md`) added `Set.Coverage`, `Catalog.Admit`,
`Format` and `LogValue` after the security review.

## Who uses it

`pkgs` is released as open source, and this package is a library for any program, not for one
company's services (founder, 2026-12-04). It knows three roles and nothing about who plays them:

| Role | What it does with the package |
|---|---|
| a **service** | declares the permissions it understands (a `Catalog`) and asks `Allows` before it acts |
| an **issuer** | assigns grants and denials to a subject and checks them against a catalog (`Check`, `CheckSet`) |
| an **enforcer** | loads a subject's set (`ParseSet`, `Catalog.Admit`) and passes it to `Allows`; often the service itself |

A **subject** is whoever a set belongs to (a user, a service account). A **tenant** is whatever
bounds a subject's set in a program that serves several customers (an organization, a workspace,
an account); the package knows no tenant.

G3deon's own integration is the running example and only that: Atta and GodEye are services, Com
is the issuer, "Host" is the enforcer's role, organizations are the tenants, GodEye's Rust is the
second implementation the vectors exist for. `2026-12-03-permissions-limited-scopes.md` describes
that integration end to end. Nothing in the package or in its `go doc` assumes it; the example
texts keep the service name `atta` because a text needs some name.

## Decided

The nineteen items that were "Open for the founder", each with its ruling. "Kept" means the
default was accepted as it stood (rulings, item 10).

1. **What the third segment is.** A scope. *(round 3, ruling 2)* Three kinds: `all` (every
   resource of the kind the permission acts on), `own` (the resources the caller owns) and a
   **list** (any other name, `selected` by convention; its grant carries the resource IDs). A
   permission without a scope is an action that is not about one resource.
2. **How a list is expressed.** Kept: resource IDs carried by the grant beside the permission
   text, never inside it. *(round 3)* The extension path is now a rule: **a scope's kind is its
   word.** `all` and `own` are the two words with a kind of their own; every other word is a list.
   `Allows` reads no catalog, so the kind must be readable from the grant alone, and a kind
   declared per scope in a catalog would have to travel in every set for the check to see it. A
   later kind (a filter) takes a new reserved word, and the vectors' version moves when it does,
   because a word that was a list name stops being one. An implementation that does not know a
   word's kind refuses the set (`own` without resources is `No resources` to round 2's reader), so
   an unknown kind never allows.
3. **Explicit denials.** *(round 3, ruling 3; replaces "none")* A set may hold denials, of a whole
   permission or of resources, and **a denial always wins**, over `all` included. See "Denials".
4. **Groups (roles).** Kept: none in this package. An issuer expands its roles into a flat set.
5. **Local and qualified names.** Kept: a catalog names its permissions locally (`agents.edit`);
   grants, requirements and the vectors use the qualified text (`atta:agents.edit.all`).
6. **Character set.** Kept: segments are `[a-z][a-z0-9_]*`, 1 to 31 bytes; no folding or trimming.
7. **`all` is reserved** as a service, a domain or an action. Kept. *(round 3)* `own` is a word
   only as a scope: `own:own.own` is a valid permission without a scope.
8. **No "any scope" check.** Kept: a requirement without a scope matches only a grant without a
   scope; a list handler asks `Set.Coverage`.
9. **Caps.** Kept: 1,024 grants per set, 1,024 resources per grant, 1 MiB per document, 1,024
   permissions per catalog, 32 scopes per permission, resource IDs of 1 to 64 bytes of
   `[A-Za-z0-9_-]`, descriptions of 1 to 256 bytes. *(round 3)* A denial is an entry like any
   grant: it counts toward the 1,024 and lists at most 1,024 resources.
10. **Repeated grants are merged.** Kept. *(round 3)* Denials merge with denials; a grant and a
    denial of the same text are both kept.
11. **A grant in JSON is a string or an object.** Kept. *(round 3)* A denial is always an object.
12. **Fault module `918`.** Kept.
13. **Resource IDs are compared as exact text** (ruling 7): any text ID of the character set, a
    Snowflake in decimal or a lowercase UUID alike; the package never reads an ID as a number.
14. **An enforcer passes a set through the catalog when it loads it** (`Catalog.Admit`). Kept.
15. **The vectors live in the module**, versioned by `"version"`. Kept. *(round 3)* Version 2.
16. **A set is looked up, not carried in a token.** Kept, and it is the integration's decision,
    not the package's: the package reads a document wherever it came from.
17. **`Set.Coverage` answers a list handler.** Kept. *(round 3)* Eight answers instead of three.
18. **`Catalog.Admit` keeps what the catalog admits and lists what it refuses.** Kept.
    *(round 3)* It keeps every denial.
19. **No value prints a resource ID.** Kept.

### Decisions the designer took within the rulings *(round 3)*

The rulings left these to the designer. Each is built as written here; the last column says what
overturning it costs. The founder confirmed (2026-12-04) the four that depart from a ruling or a
recommendation: D5 (a denial is held to the catalog on assignment, never dropped on load), `own`
cannot be denied, the room of a build (all of it up to 128 entries, small past that) and vectors
version 2; and, in the analysis, the revocation floor with an outbox in Com.

| # | Decision | Why | To overturn |
|---|---|---|---|
| D1 | `own` is a reserved scope word and its grant takes no resources | item 2: the kind is the word | another word, or a catalog key and a key in every grant |
| D2 | An `own` grant answers a requirement of **any** resource scope of its permission, when the requirement says the caller owns the resource | the ruling's "listed OR owned" in one call; `own`, like `all`, is about the permission's resources, not about one list's name | `own` answers only under its own name, and a handler asks twice |
| D3 | A denial of `s:d.a.all` denies every scope of the permission; a denial of resources denies those IDs under every scope; and a requirement of scope `all` is refused by any denial of its permission | the founder's two recommendations; "all except these" is not "all" | narrower denials, more states in `Coverage` |
| D4 | `own` cannot be denied (`Own cannot be denied`) | such a denial would depend on what the service says at the check, so it would fail open whenever a handler forgot to say it; every other denial is decided from the set alone | a ninth and tenth extent ("all except own") |
| D5 | `Catalog.Admit` keeps every denial, but `Catalog.Check` and `CheckSet` hold a denial to the catalog | the founder recommended "always admitted" for both. On load that is right: dropping a denial adds access. On assignment a denial of `atta:agnets.edit.all` (a typo) would be accepted, deny nothing and look like a protection | `Check` accepts any denial: one `if` |
| D6 | `Coverage` answers with one of eight extents, never with flags | a handler written for round 2's three extents falls to its `default` on the new ones and answers nothing; a flag it does not read (`Except`) would answer too much | flags |
| D7 | `Denies(set, requirement)` and `Set.Denied(permission)` are exported | a handler that accepts either of two requirements must ask the first before it joins two answers, and a list that joins two coverages must subtract the second, or a denial does not win across the two (see "Two requirements") | none: without them the rule cannot be kept |
| D8 | `"deny": false` is accepted and is the same as no key | an issuer that writes a struct with a boolean field writes it | `Malformed JSON` for `false` |
| D9 | The vectors are version 2 | a set valid in version 1 (resources under `own`) is refused and one refused (`deny`) is valid, tagged or not | keep 1 until the first tag, as round 2 said |
| D10 | A list of at most 128 grants gets a map with room for all of them (ruling 4) | measured: see "Performance" | another bound |
| D11 | The limit of what one permission denies is the caps of the set, with no cap of its own | the index of denials is built in one pass, so it is bounded by the document | a cap on the joined list |

## Intent

Programs that share permissions need one rule for their text, for who may assign what, and for
the check. `permissions` is that rule, once, in Go, with vectors that another implementation
passes too.

**Goals:** one grammar for a permission's text; a catalog per service; a set of grants and
denials per subject, from JSON; one pure function `Allows(granted, required)` that denies by
default; the same results in every implementation, pinned by shared vectors.
**Non-goals:** storing grants, roles or subjects (the issuer); authentication (the enforcer);
carrying, caching or revoking a set; deciding who owns a resource, or resolving a hierarchy such
as a team's agents (the service that owns the resources); attribute or policy engines.
**Anti-goals:** wildcards; a more specific grant satisfying a more general requirement; a denial
that depends on anything but the set; anything `Allows` decides from data it was not given (no
catalog lookup, no I/O, no clock).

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
*(round 3)* `Parse` does not change: `own` is an ordinary segment to it, and a word only where a
scope is read (a grant, a requirement, `Coverage`).

## Scopes *(round 3)*

| Scope | Kind | A grant of it | A requirement of it |
|---|---|---|---|
| none (`atta:jobs.retry`) | no scope | takes no resources | takes no resource |
| `all` | all | takes no resources | takes no resource |
| `own` | own | takes no resources | needs the one resource the call acts on |
| any other word (`selected`) | list | lists 1 to 1,024 resources | needs the one resource the call acts on |

A scope that needs a resource in a requirement (own or a list) is a **resource scope**.

**Every scope of one permission selects the same kind of resource**, the one its domain names
(`agents.edit.selected` and `agents.edit.own` both select agents). That is why `all` covers them
all, why an `own` grant answers under any of them, and why a denied ID is denied under any of
them. A different kind of resource is a different permission (`teams.edit.selected`), never a
scope; a catalog cannot check this, so its doc says it.

**What "own" means is the service's rule.** The package cannot know who owns a resource: the
service that holds it says so at the check (`Requirement.Owned`). It may be "created by the
caller", "assigned to the caller" or anything else, as long as it is one rule: the same one in the
check of a single resource and in the query of a list (`Coverage`), or the two disagree.

## Grants, denials and sets

A **grant** is a permission plus, for a list, the resources it covers:

| Scope | Resources | Example |
|---|---|---|
| none | none allowed | `atta:jobs.retry` |
| `all` | none allowed | `atta:agents.edit.all` |
| `own` *(round 3)* | none allowed | `atta:agents.edit.own` |
| a list | 1 to 1,024 | `atta:agents.edit.selected` + `["12","7"]` |

`NewGrant(permission, resources...)` and the JSON form check, after the permission text: resources
given (in JSON, the key present, even `[]`) with no scope, with `all` or with `own`:
`Resources not allowed`; a list with none: `No resources`; more than 1,024 as written:
`Too many resources`; the first resource, left to right, that is not a resource:
`Invalid resource` with pair `resourceIndex` (its zero-based index). Repeated resources are kept
once. In Go, `NewGrant(p)` and `NewGrant(p, []string{}...)` are the same call (no resources); only
JSON can say `"resources": []`, and JSON refuses it on a grant that takes none.

### Denials *(round 3)*

A **denial** is a grant marked as one: the same permission text and the same resources, taking
access away instead of giving it.

```go
func NewDenial(permission string, resources ...string) (Grant, error)
func (g Grant) IsDenial() bool
```

**Resource IDs are exact text, and that cuts both ways** (round 3 review, N3): in round 2 a spelling
that did not match lost a grant, which refuses; now it loses a denial, which allows. A denial
protects only if its issuer writes the ID exactly as the service passes it to `On`: a denial of
`"007"` does not touch the resource the service calls `"7"`, and an `all` grant allows it. `NewDenial`'s
comment and `doc.go` say so, with the canonical form of the ID (D13).

| A denial of | Denies |
|---|---|
| `s:d.a` (no scope) | the requirement `s:d.a` |
| `s:d.a.all` | the whole permission: the requirement `s:d.a.all` and every requirement of a resource scope of `s:d.a`, on any resource, owned or not |
| `s:d.a.X` (a list) with resources | those IDs, under every scope of `s:d.a`: listed under `X` or another list, owned, or reached through `all`. And the requirement `s:d.a.all`, which asks for every resource |
| `s:d.a.own` | nothing: it is refused, `Own cannot be denied` (D4) |

It denies nothing else: not another action, not another service, and a denial of `s:d.a.all` does
not touch the permission `s:d.a` without a scope (they are different permissions, and a catalog
lets a permission have only one of the two shapes).

`NewDenial` checks as `NewGrant` does, with one check added after the permission text and before
the resources: the scope `own` is `Own cannot be denied`. So `{"permission":"atta:a.b.own",
"resources":["1"],"deny":true}` is `Own cannot be denied`, not `Resources not allowed`. The name
of the list in a denial of resources (`selected`) decides nothing in `Allows`; it is the text the
catalog is asked about (see "Catalog").

A denial takes nothing away from the set: the grant it overrides stays in it, in `Grants` and in
the document, so removing the denial gives back exactly what was there.

### Sets

A **set** is the grants and denials of one subject, any number of services. `NewSet(grants...)`
and `ParseSet` merge entries with the same permission text **and the same kind** (grants with
grants, denials with denials; resources joined). More than 1,024 entries as written:
`Too many grants`. The resource cap holds **after merging** too: the entry whose merge takes a
grant, or a denial, over 1,024 distinct resources is refused with `Too many resources` and its own
`grant` index (the later entry, the one that crossed), so every set `ParseSet` returns marshals to
a document `ParseSet` accepts. A zero `Grant` passed to `NewSet` is `ErrInvalidGrant` with reason
`Zero grant`.

`Set.Grants()` returns grants and denials in canonical order (below) and `Set.Len()` is their
number. Denials are among the grants: a caller that rebuilds a set with `NewGrant` over them turns
each denial into a grant, and checks `IsDenial` and calls `NewDenial` for those. A set is the same whatever order its entries were given in.

`Grant`, `Set`, `Permission` and `Requirement` are structs with unexported fields; their zero values
are valid and deny everything (a zero `Set` is empty, a zero `Requirement` is never allowed), and
every constructor returns the zero value with its error. `Set` is not a map or a pointer, so an HTTP
edge that takes any struct for a caller takes it even when it is empty: see "Behind an HTTP edge".

Merging costs no more than the entries themselves. `merge` first counts the resources the new
entry adds (one pass over two sorted lists, nothing allocated); none, it returns; over the cap, it
refuses; otherwise the list grows, copied once into a list of its own with room for twice its
length when it was a `Grant`'s or another `Set`'s, and merged in place from the back after that. A
`Grant` and a finished `Set` are never written to. The map the entries are built into, and the
index of denials, are in "Performance".

### JSON

```json
["atta:jobs.retry",
 {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]},
 {"permission": "atta:agents.edit.selected", "resources": ["12"], "deny": true},
 {"permission": "atta:billing.view.all", "deny": true}]
```

`ParseSet` reads in this order:

1. more than 1 MiB: `Too large`;
2. the structure of the whole document: `Malformed JSON` for invalid JSON, invalid UTF-8, a byte
   order mark, a `\u` escape of a lone surrogate (Go's decoder would turn it into U+FFFD, serde
   refuses it, so Go checks by hand), trailing data, a top level that is not an array, an element
   that is neither a string nor an object, a key other than `permission`, `resources` and `deny`
   (case-sensitive), a repeated key, a missing `permission`, a value of the wrong JSON type
   (`null` included: a Rust `Option<Vec<_>>` with `#[serde(default)]` would accept
   `"resources": null`, so it must not be written that way). Keys are compared after unescaping
   (a key spelled with an escape is the key, and a repeat spelled with an escape is a repeat;
   serde's derived structs also accept a JSON array in field order, which must be refused). One
   reason for all of them, so two JSON libraries never disagree on which structural problem they
   saw first.
   *(round 3)* The value of `deny` is the literal `true` or `false` and nothing else: `null`,
   `1`, `0`, `"true"`, `True`, an array and an object are all `Malformed JSON` (serde's `bool`
   refuses them too; an `Option<bool>` would accept `null` and must not be used). `"deny": false`
   is the same as no key (D8);
3. more than 1,024 elements: `Too many grants`. The reader still scans the whole structure (so
   `Malformed JSON` outranks every cap) but keeps no more than cap + 1 elements of any list, so a
   hostile 1 MiB document the caps cut off allocates at most four times its size. A valid one
   allocates up to about twenty times its size in all, as `memory_test.go` measures it (the
   growth of `TotalAlloc`): 13.4 times with every grant full of decimal IDs, 19.0 times with
   one-byte resources, and repeated grants add nothing to it. *(round 3)* Denials add under one:
   measured as the suite does, 19.2 times for 1 MiB of denials of 1,024 one-byte IDs and 19.8 for
   512 list names of 36 shared IDs (101 KiB), so the figure is **about twenty, denials included**,
   inside the 24 times the tests allow (the prototype's 19.1 times for 1,024 denials of 100
   resources each was not the worst shape; the review's first figures, 20.2 and 20.9, converted the
   document inside the measured call);
4. each entry left to right, as `NewGrant` or `NewDenial` checks it; the fault is that entry's own
   (`ErrInvalidPermission` or `ErrInvalidGrant`) with the pair `grant` (zero-based index).

`MarshalJSON` writes the canonical form: entries sorted by permission text (bytewise) and, for one
text, the grant before the denial; resources sorted bytewise and unique; a grant without resources
as a plain string; an object's keys in the order `permission`, `resources`, `deny`; `deny` written
only as `true`, so a denial is always an object (`{"permission":"atta:jobs.retry","deny":true}`);
no whitespace, no escapes (every valid text and resource is ASCII that JSON writes as it is). The
vectors pin it. Canonical output is never longer than the `ParseSet` input it came from, so it
stays under 1 MiB; a `Set` built with `NewSet` may be larger, and `MarshalJSON` writes it anyway.

## Requirements, ownership and `Allows`

A **requirement** is what a call needs: a permission and, for a resource scope, the one resource
the call acts on. `NewRequirement(permission, resource)` (resource `""` for none):

| Requirement | Resource |
|---|---|
| `s:d.a` | none (one given: `Resource without a scope`) |
| `s:d.a.all` | none (one given: `Resource with scope all`) |
| `s:d.a.own`, `s:d.a.X` | required (`Scope needs a resource`; bad: `Invalid resource`) |

`NewRequirement` checks the permission text first (`ErrInvalidPermission`), then the resource
rules in the table's order. For package-level constants, `MustRequire(permission)` panics on an
invalid text only; given a text of a resource scope it returns a requirement with no resource,
which `Allows` denies, and `Requirement.On(resource) (Requirement, error)` returns a copy for one
resource, checked as `NewRequirement` checks it (`On` on an unscoped or `all` requirement is
`Resource without a scope` or `Resource with scope all`).

### Ownership *(round 3)*

```go
// Owned returns a copy of the requirement that says whether the caller owns the resource it is
// on. The package believes it: the service that holds the resource is the only one that knows.
// A requirement with no resource is returned as it is, so there is nothing to own.
func (r Requirement) Owned(owned bool) Requirement

// IsOwned is what Owned was last told; false until then.
func (r Requirement) IsOwned() bool
```

The service loads the resource (it does so anyway, within the caller's tenant), reads who owns it
by its own rule and tells the package:

```go
var editAgent = permissions.MustRequire("atta:agents.edit.selected")

onAgent, err := editAgent.On(agent.ID)                 // the resource the call acts on
allowed := permissions.Allows(caller.Granted, onAgent.Owned(agent.CreatedBy == caller.ID))
```

Three rules keep it from failing open:

- **Ownership is of one resource.** `On` returns a requirement that is not owned, whatever the
  one it was called on said, so `editAgent.On(a).Owned(true)` never leaks into `.On(b)`; and
  `Owned` on a requirement without a resource changes nothing, so a package-level constant cannot
  be made "owned".
- **Not saying is "not owned".** A handler that forgets `Owned` loses the `own` grants and nothing
  else.
- **`Owned(true)` adds, never takes.** It can only turn a refusal into an allowance, and only
  through an `own` grant.

### `Allows`

```go
func Allows(granted Set, required Requirement) bool
func Denies(granted Set, required Requirement) bool
```

`Allows` is true exactly when **no denial covers the requirement and a grant satisfies it**:

| Requirement | Denied by | Satisfied by |
|---|---|---|
| `s:d.a` | a denial of `s:d.a` | a grant `s:d.a` |
| `s:d.a.all` | a denial of `s:d.a.all`, or any denial of resources of `s:d.a` | a grant `s:d.a.all` |
| `s:d.a.X` on `r` (X a list) | a denial of `s:d.a.all`, or a denial of resources of `s:d.a`, under any list name, that holds `r` | a grant `s:d.a.all`; or a grant `s:d.a.X` whose resources hold `r`; or a grant `s:d.a.own` when the requirement is owned |
| `s:d.a.own` on `r` | the same | a grant `s:d.a.all`; or a grant `s:d.a.own` when the requirement is owned |

The precedence, in the order `Allows` applies it: **denied** (a denial wins over everything, `all`
and ownership included), then `all`, then **listed or owned**. Everything else is refused: an empty
set, the zero `Requirement`, a resource scope without a resource, another service, another list's
name. Comparison is bytewise on the exact text. The rules mean:

- a list or an `own` grant never satisfies `all` nor a requirement without a scope;
- a grant without a scope never satisfies a scoped requirement, and `all` never satisfies a
  requirement without a scope;
- a list's resources answer only under its own name, so a `selected` grant never answers a `teams`
  requirement; an `own` grant answers under every resource scope (D2), and never without `Owned`;
- a list never answers an `own` requirement, even for a resource it lists;
- adding a grant that is not a denial never turns an allowed requirement into a refused one, and
  adding a denial never turns a refused one into an allowed one (see "Properties").

`Denies` is the first column alone, said as what it is for: **it is true exactly when no grant
added to the set could make `Allows` true.** So it is true when a denial covers the requirement;
and it is true for a requirement nothing can satisfy, the zero `Requirement` and a resource scope
without a resource, so that a handler that ignored an error of `On` and holds a zero requirement
is refused by the veto and not waved through. For every other requirement of a set without
denials it is false. Wherever `Denies` is true, `Allows` is false, for the same requirement owned
or not.

`Allows` reads no catalog. A grant of a list, or of a permission without a scope, can only satisfy
a requirement with exactly its own text, so one the catalog would refuse is harmless. Two grants
reach past their text, `s:d.a.all` and `s:d.a.own`, which answer every resource scope of the
permission. So a set is checked against the catalog when the issuer assigns it (`Catalog.Check`,
`Catalog.CheckSet`) **and** passed through it when the enforcer loads it (`Catalog.Admit`, items
14 and 18).

**No allocation.** A `Requirement` keeps the texts `Allows` looks up (its own and, for a resource
scope, the permission's `all` and `own` texts), and a `Set` keeps, beside its grants, an index of
what it denies per permission, built once when the set is. `Allows` is at most four map lookups
and two binary searches, and allocates nothing; a set without denials pays one length check for
them. Measured on a prototype (Apple M5, three runs): 6 to 17 ns where round 2 takes 5 to 16.

### Two requirements *(round 3)*

A denial wins inside one `Allows`. A handler that accepts **either** of two requirements (an
agent's own grant, or its team's: the hierarchy of the limited-scopes analysis) joins two answers,
and `a || b` lets a grant of the second permission through a denial of the first. Such a handler
asks `Denies` first:

```go
if permissions.Denies(set, onAgent) || permissions.Denies(set, onTeam) {
	return refused
}
if !permissions.Allows(set, onAgent) && !permissions.Allows(set, onTeam) {
	return refused
}
```

The package cannot do it for the handler: which requirements are alternatives is the service's
knowledge. `doc.go` states the rule.

**A list has the same problem, and `Coverage` alone does not solve it.** A list of agents that
joins two coverages (the agents `agents.read` covers, or the agents of the teams
`teams.read_agents` covers) must leave out what either permission denies, and `Coverage` says what
a set denies only where it matters to its own extent: a set that denies agent 12 and grants no
agent at all has `ExtentNone` and an empty `Except`, and the team's coverage would show agent 12.
What a set denies of a permission, **whatever it grants**, is its own question:

```go
// Denied is what a set denies of one permission, whatever it grants: the answer of Set.Denied.
// Its zero value denies nothing: the one zero value of the package that is permissive.
type Denied struct{ /* unexported: the whole permission, or the sorted IDs */ }

func (s Set) Denied(permission string) Denied
func (d Denied) All() bool            // the whole permission is denied
func (d Denied) Resources() []string  // the IDs denied, sorted bytewise, a copy; nil when All
func (d Denied) Covers(resource string) bool
```

`Resources()` is nil both when `All()` is true and when nothing is denied, so a handler tests
`All()` **first** and never reads a nil list as "nothing denied" (round 3 review, N1): a list that
writes `AND id NOT IN (:denied)` from `Resources()` alone lists every agent of a permission that is
denied whole. The API stays as D7 decided it.

`Set.Denied` takes a permission's text. For one with a scope, whatever the scope's word, `All()`
is true when the set denies `s:d.a.all`, and otherwise `Resources()` is every ID it denies under
any list name of `s:d.a` (what `Coverage.Except()` holds, when that extent has one). For one
without a scope, `All()` is whether the set denies it, and there are no resources. **A text that is
not a permission gives `All()` true**: a mistyped constant must not read as "nothing denied".
`d.Covers(r)` is `Denies(set, requirement on r)` for the requirement of a resource scope of that
permission, and allocates nothing. *(round 3 re-check, R5)* For a string that is no resource ID it
is true only when `All()` is true, since no denial can name it: "not among the denied", as
`Coverage.Covers`'s false is "not covered". `Denies` of such a string is true for another reason,
that `On` refuses it and nothing can satisfy the requirement; that is not a denial of the set.

The handler that joins two coverages answers an empty list when either `Denied` is `All()`, and
otherwise adds to its query `AND id NOT IN (:deniedByTheFirst) AND parent_id NOT IN
(:deniedByTheSecond)`, around the two coverages' filters joined by `OR`. A handler with one
requirement and one coverage needs none of this: `Allows` and `Coverage` already took the denials
out.

### `Can`

`Set.Can(permission string) bool` is `Allows` for a requirement with no resource, false when the
text is not a valid requirement, so a `Set` fits an HTTP edge's principal
(`Require("atta:jobs.retry")`). It parses its text on each call (cheap: no allocation); a text of a
resource scope always gives false, since it needs a resource: a route checks one inside its handler
with `Allows`, after loading the resource within the caller's tenant (see "Behind an HTTP edge").
*(round 3)* A denial is honoured as in `Allows`.

## `Coverage`

`Set.Coverage(permission string) Coverage` is the filter a "list what I may see" handler needs. It
is asked with the text of a resource scope, the one the route's requirement has.

```go
type Extent uint8

const (
	ExtentNone            Extent = iota // nothing
	ExtentSome                          // the resources listed
	ExtentAll                           // every resource
	ExtentOwn                           // the resources the caller owns
	ExtentSomeOrOwn                     // listed, or owned
	ExtentOwnExcept                     // owned, except the ones denied
	ExtentSomeOrOwnExcept               // listed, or owned and not denied
	ExtentAllExcept                     // every resource except the ones denied
)

func (e Extent) String() string // "none", "some", "all", "own", "some or own", "own except",
                                // "some or own except", "all except"; any other value is "none"

func (s Set) Coverage(permission string) Coverage
func (c Coverage) Extent() Extent
func (c Coverage) Resources() []string // the listed IDs; never one the set denies
func (c Coverage) Except() []string    // the denied IDs
func (c Coverage) Covers(resource string, owned bool) bool
```

`ExtentNone`, `ExtentSome` and `ExtentAll` keep round 2's values and meaning. *(round 3)* The
other five are new. For a text `s:d.a.X` of a resource scope, with **W** the set denying
`s:d.a.all`, **A** the set granting it, **D** the IDs it denies under any list name of `s:d.a`,
**L** the IDs it lists under `X` that are not in D (none when `X` is `own`), and **O** the set
granting `s:d.a.own`:

| When | `Extent()` | `Resources()` | `Except()` | The handler's filter, inside its other bounds |
|---|---|---|---|---|
| W; or none of A, L, O; or the text is invalid, has no scope or has scope `all` | `ExtentNone` | nil | nil | answers an empty list and runs no query |
| A, D empty | `ExtentAll` | nil | nil | none by resource |
| A, D not empty | `ExtentAllExcept` | nil | D | `id NOT IN (:except)` |
| not A, O, L empty, D empty | `ExtentOwn` | nil | nil | `owner = :caller` |
| not A, O, L empty, D not empty | `ExtentOwnExcept` | nil | D | `owner = :caller AND id NOT IN (:except)` |
| not A, O, L not empty, D empty | `ExtentSomeOrOwn` | L | nil | `(id IN (:resources) OR owner = :caller)` |
| not A, O, L not empty, D not empty | `ExtentSomeOrOwnExcept` | L | D | `(id IN (:resources) OR (owner = :caller AND id NOT IN (:except)))` |
| not A, not O, L not empty | `ExtentSome` | L | nil | `id IN (:resources)` |

- Each filter is **one term**, joined to the service's other bounds with `AND`. The parentheses of the
  two with `OR` belong to the filter: without them SQL reads `org_id = :org AND id IN (…) OR owner_id
  = :caller` as every row the caller owns in every tenant (found by the round 3 review, B1).
- `Resources()` is not nil exactly for the three extents with "some" in their name, and `Except()`
  exactly for the three with "except". Both are sorted bytewise and are new copies on every call.
  `Resources()` never holds a denied ID, so `ExtentSome` needs no "except": a list that the
  denials empty is `ExtentNone`.
- `Except()` joins the denials of every list name of the permission, so it can hold more than
  1,024 IDs: at most 1,024 for each list name the set denies under, and `Catalog.Check` admits
  only the names the catalog declares.
- `owner = :caller` stands for the service's own rule of ownership, the **same** rule it passes to
  `Requirement.Owned` (see "Scopes").
- "Its other bounds" are the tenant first: `ExtentAll` means every resource the caller's tenant
  holds, never every row of the table.
- A handler that turns the IDs into another type skips the ones that do not convert; an ID of
  `Resources()` that does not convert names no resource, and one of `Except()` denies none.
- `ExtentNone` is the zero value of `Extent`, and of `Coverage`, so a value nobody set covers
  nothing.

**Why eight values and not flags (D6).** A handler branches on `Extent()` with a `switch` whose
`default` answers nothing. One written for round 2 knows three extents; on a set with `own` or a
denial it reaches `default` and shows less than it could, never more. Had `ExtentAll` come with a
separate "except" list, the same handler would have shown the denied rows. A service writes the
eight cases once, in the function that turns a `Coverage` into its query.

A list that joins **two** coverages also asks `Set.Denied` of each ("Two requirements").

**`Covers`** is the same answer for one resource: `c.Covers(r, owned)` is true exactly when
`Allows(set, requirement.On(r).Owned(owned))` is, for the requirement of the text `Coverage` was
asked with. For a string that is not a resource ID (an empty one, a URN: `On` refuses it, so no
requirement exists) it is false, and so it equals `Allows` of what `On` returned for every string.
It is for a handler that already holds the rows (a short list, a batch) and filters them in
memory, and it is what ties `Coverage` to `Allows` in the properties. No allocation.

`Coverage` of the text `s:d.a.own` is how a permission that declares only `all` and `own` is
listed: its answers are `ExtentNone`, `ExtentOwn`, `ExtentOwnExcept`, `ExtentAll` and
`ExtentAllExcept`.

## Catalog

```json
{"service": "atta", "permissions": [
  {"name": "jobs.retry", "description": "Retry a failed job"},
  {"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "own", "selected"]}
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
description, then its scope count (over 32: `Too many scopes`), then its scopes left to right. A
service or a scope is a lone segment (Grammar). A name: empty `Empty`, over 63 bytes
`Too long`, a byte outside `a-z 0-9 _ .` `Invalid character`, not exactly two pieces split on `.`
`Not domain.action`, each segment as above, `Reserved word`, `Repeated name`.

*(round 3)* **`own` is declared like any scope**, in `scopes`; a permission that does not list it
does not take it. **A catalog declares no denials** and has no key for them (`deny` in a catalog
is `Malformed JSON`, as any unknown key): what may be denied follows from what may be granted.

`Repeated name` names the later occurrence's `index`. A zero `Catalog` (no service: a failed load
that was ignored) refuses everything: `Check`, `CheckSet` and `Admit` return `ErrInvalidCatalog`
with reason `Zero catalog`, so an enforcer cannot skip item 14 by accident.

`Catalog.Check(grant)` says whether an issuer may assign the grant: another service
`Other service`, an undeclared name `Unknown permission`, a scope on an unscoped permission
`Scope not allowed`, no scope on a scoped one `Scope required`, a scope not declared
`Scope not admitted`. The order is that one.

*(round 3)* **`Check` holds a denial to the same rules, with one exception** (D5): the denial of
`s:d.a.all` needs the permission to declare scopes, not to declare `all`, because it is the only
way to deny a whole scoped permission. So for a permission declared with `["own", "selected"]`:
the denial of `…all` is admitted, the denial of `…selected` with resources is admitted, the denial
of `…teams` with resources is `Scope not admitted`; and a denial of a name the catalog does not
have is `Unknown permission`, which is what catches a mistyped denial before it protects nothing.
A permission must declare a list to have resources denied: the list's name is where the IDs are
written.

`Catalog.CheckSet(set)` checks the set's entries of the catalog's own service, grants and denials,
in canonical order, and returns the first failure with pair `permission`; entries of other services
are not its business.

`Catalog.Admit(set) (admitted Set, refused []Refused, err error)` is what an enforcer calls on a
set it loaded. `CheckSet` refuses the whole set over one grant, so a catalog that drops a scope
would lock out every subject who still holds it, and the easy way out is to skip the check;
`Admit` drops the grant and keeps the caller. It walks the entries in canonical order: an entry of
another service is in neither result (it is not this catalog's to admit); a grant `Check` accepts
is in `admitted`, with its resources; a grant it refuses is one `Refused{Permission, Reason}`, the
text of a permission that parsed and `Check`'s reason, so `refused` is in canonical order and is
safe to log. `err` is only the zero catalog's `ErrInvalidCatalog`, `Zero catalog`, with the zero
`Set`.

*(round 3)* **`Admit` keeps every denial of the catalog's service**, declared or not, and never
lists one as refused: a denial can only take access away, and dropping one a catalog no longer
declares would give back what it took. So `admitted` never allows what `set` does not, and denies,
for the catalog's service, exactly what `set` denies. `CheckSet(set)` is nil exactly when `Check`
accepts every entry of the service; when it is nil, `Admit` refuses nothing, and the grants `Admit`
refuses are exactly the grants `Check` refuses. An enforcer passes to `Allows` only what `Admit`
returned. An enforcer that serves two services admits with each catalog and joins the two sets; a
denial only ever touches requirements of its own service, so nothing is lost between them.

## Printing

A resource ID is not a secret, but it is not for a log either: no fault carries one, and no value
of this package prints one. `Set`, `Grant`, `Requirement`, `Coverage` and *(round 3)* `Denied` have `Format`, which
writes the same text for every verb and flag, and `LogValue`, which is that text. The texts of
round 2 do not change; *(round 3)* the ones in italics are new:

| Value | Text |
|---|---|
| a `Set` | `permissions.Set{grants: 3}`; *with denials, `permissions.Set{grants: 3, denials: 1}`* |
| a `Grant` | `permissions.Grant{atta:jobs.retry}`, `permissions.Grant{atta:agents.edit.selected, resources: 2}`, `permissions.Grant{}`; *a denial, `permissions.Grant{deny atta:jobs.retry}`, `permissions.Grant{deny atta:agents.edit.selected, resources: 2}`* |
| a `Requirement` | `permissions.Requirement{atta:jobs.retry}`, `permissions.Requirement{atta:agents.edit.selected, on one resource}`, `permissions.Requirement{}`; *owned, `permissions.Requirement{atta:agents.edit.selected, on one resource, owned}`* |
| a `Coverage` | `permissions.Coverage{none}`, `permissions.Coverage{some, resources: 2}`, `permissions.Coverage{all}`; *`permissions.Coverage{own}`, `permissions.Coverage{some or own, resources: 2}`, `permissions.Coverage{own except, except: 1}`, `permissions.Coverage{some or own except, resources: 2, except: 1}`, `permissions.Coverage{all except, except: 3}`* |
| *a `Denied`* | *`permissions.Denied{none}`, `permissions.Denied{resources: 2}`, `permissions.Denied{all}`* |

`grants` and `denials` are the numbers of each; a `Coverage` writes its extent's name, then
`resources:` and `except:` with their counts when it has them. `Set.MarshalJSON` is the document
and writes the IDs. Three cases stay with the caller, and the doc says so (no code changes for
them):

- a struct that holds one of these in an **unexported** field and is printed whole shows what is
  inside, because `fmt` cannot call a method through an unexported field;
- `fmt` handles `%p`, `%T` and `%w` before it looks for a `Formatter`, so `%p`, or `%w` (in
  `fmt.Sprintf`, or in `fmt.Errorf`, which wraps only an error) on a `Set`, `Grant`, `Requirement`,
  `Coverage` or `Denied` prints the raw fields, IDs included; `go vet` flags `%w` when the format is a constant,
  but not `%p`, which it accepts on any type with a `Format` method (`%T`, which prints the type, is
  harmless);
- a `Set` **nested inside another value** (a slice, a map, an exported field) given to `slog`'s JSON
  handler is written through `MarshalJSON`, as its document, IDs included.

So an enforcer's principal has a `LogValue` of its own, and nothing prints a Set with `%p` or `%w`.

## Behind an HTTP edge

`Set.Can` fits the principal of `pkgs`' `httpserver` (and of any edge that asks a caller
`Can(permission)`), and the enforcer's principal is its own struct around the set `Admit` returned
(it needs the subject's ID and the tenant's anyway: the handler's rules below). Three rules are
the authenticator's, and `doc.go` states them:

- **No credential is `nil, nil`.** An edge that takes any struct for a caller takes a zero `Set`
  too, so returning one lets an "authenticated" guard pass a caller nobody identified.
- **Each caller's set is read into a new value.**
- **This package's faults are wrapped.** They are all `InvalidArgument` and would reach the client
  as a 400. A set that came with the credential is the caller's bad credential: the enforcer's own
  `Unauthenticated`. A set the issuer sent is the issuer's bug: its own `Internal`. The issuer did
  not answer: its own `Unavailable`, never an empty set, which would answer 403 and hide the
  outage.

Three rules are the handler's, and `doc.go` states them too:

- **`Allows` and `Can` know no tenant.** A grant of scope `all`, or of a permission without a
  scope, names no resource, so it reaches as far as the service lets it. A handler loads what the
  call acts on within the caller's tenant first (a resource of another tenant is not found) and
  only then asks `Allows`; a route guarded by `Require` does the same with whatever its action
  touches; a list keeps its filter by tenant whatever `Coverage` says. A set is one subject's in
  one tenant.
- *(round 3)* **Ownership is said per resource, from the resource the handler loaded**, never
  from the request; and it is the same rule in the check and in the list.
- *(round 3)* **A handler that accepts either of two requirements asks `Denies` of each first,
  and a list that joins two coverages subtracts what `Set.Denied` gives for each** ("Two
  requirements").

## Faults (module 918)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91801` | `ErrInvalidPermission` | `InvalidArgument` | Invalid permission | `reason` (Grammar); `grant` inside a set; never the text |
| `91802` | `ErrInvalidGrant` | `InvalidArgument` | Invalid grant | `permission`, `reason` (`Resources not allowed`, `No resources`, `Too many resources`, `Invalid resource`, `Zero grant`, *(round 3)* `Own cannot be denied`), `resourceIndex` (with `Invalid resource`); `grant` inside a set |
| `91803` | `ErrInvalidSet` | `InvalidArgument` | Invalid permission set | `reason`: `Too large`, `Malformed JSON`, `Too many grants` |
| `91804` | `ErrInvalidRequirement` | `InvalidArgument` | Invalid permission requirement | `permission`, `reason`: `Resource without a scope`, `Resource with scope all`, `Scope needs a resource`, `Invalid resource` |
| `91805` | `ErrInvalidCatalog` | `InvalidArgument` | Invalid permission catalog | `field`, `index`, `reason`; `name` once the name is valid |
| `91806` | `ErrNotInCatalog` | `InvalidArgument` | The permission is not in the catalog | `permission`, `reason` |

A permission text is named in a pair only once it parsed (it is then a catalog word, not personal
data); a refused text and a resource ID never appear. A requirement's text problems are
`ErrInvalidPermission`. All six are the caller's to fix; a refusal by `Allows` is not a fault (it
is a bool), and the HTTP edge answers it with its own "permission denied".

*(round 3)* No code is added. One reason is new, `Own cannot be denied` (`91802`, with
`permission`, and `grant` inside a set). A bad value of `deny` is `Malformed JSON` (`91803`), as
every structural problem. A denial that `Check` refuses is `91806` with the reasons a grant gets.
A denial and a grant of one text fail with the same pairs: a fault does not say which the entry
was, since the reason does not depend on it except for `Own cannot be denied`.

## Properties *(round 3)*

Round 2's "adding a grant never takes a permission away" was the whole of monotonicity. With
denials it is two halves and a decomposition, and these are what the property tests and the fuzzer
assert, for every set `s`, entry `e` and requirement `r` (owned or not):

1. **Grants only add.** If `e` is not a denial and `Allows(s, r)`, then `Allows(s + e, r)`.
2. **Denials only take.** If `e` is a denial and not `Allows(s, r)`, then not `Allows(s + e, r)`.
3. **A denial wins.** If `Denies(s, r)`, then not `Allows(s + e, r)` for any `e`.
4. **A set is its grants minus its denials.** `Allows(s, r)` is `Allows(grants(s), r)` and not
   `Denies(s, r)`; and for a requirement something could satisfy (not the zero one, not a resource
   scope without a resource), `Denies(grants(s), r)` is false.
5. **Ownership only adds.** `Allows(s, r.Owned(false))` implies `Allows(s, r.Owned(true))`; and for
   a set with no `own` grant the two are equal.
6. **Round 2 is the rule without the new words.** For a set with no denial and no `own` grant, and
   a requirement that is not owned and not of scope `own`, `Allows` answers as round 2's did.
7. **`Coverage` is `Allows`.** For a text `t` of a resource scope, every resource `x` and both
   values of `o`: `s.Coverage(t).Covers(x, o)` is `Allows(s, t on x, owned o)`. `Resources()` is not
   empty exactly for the "some" extents and `Except()` exactly for the "except" ones; the two share
   no ID.
8. **`Denied` is `Denies`.** For a text `t` of a resource scope and every resource `x`:
   `s.Denied(t).Covers(x)` is `Denies(s, t on x)` for every resource ID `x`, and for a string that
   is no resource ID it is true only when `All()` (no denial can name it); where `s.Coverage(t)` has an `Except()`, it is
   `s.Denied(t).Resources()`; and `s.Denied(t).All()` implies `ExtentNone`.
9. **Order does not matter.** Any order of the same entries builds the same set, and its canonical
   document is a fixed point of `ParseSet` and `MarshalJSON`.
10. **`Admit` never adds.** `Allows(admitted, r)` implies `Allows(s, r)`; for a requirement of the
   catalog's service, `Denies(admitted, r)` is `Denies(s, r)`; `Admit(admitted)` gives `admitted`
   back and refuses nothing.
11. Round 2's others hold as they were: an empty set refuses everything; no grant widens to another
    service, action or list name; `Can` is `Allows` without a resource.

## Test vectors

`permissions/vectors.json`, written with this design and before the code, so the implementation is
measured against them and not the other way round. Groups: `permission` (text → valid, or `error`
and `reason`), `grant`, `set` (document → valid and `canonical`, or `error`, `reason`, `grant`),
`requirement`, `allows` (set, permission, resource → `allowed`), `resources`, `catalog`, `check`,
`check_set`, `admit` and `caps` (documents too large to write out, described by a generator the
`notes` field defines). A `grant` vector is run by wrapping its `json` in a one-element array and
parsing it as a set (`grant` index 0 on failure). `error` is a name (`invalid_permission`,
`invalid_grant`, `invalid_set`, `invalid_requirement`, `invalid_catalog`, `not_in_catalog`), so a
renumbering never breaks another implementation. Inputs that are not valid JSON are written as
strings in a `raw` field. The Go unit suite runs all of them; a vector is changed only with the
design.

Round 2 added 49 vectors and the group `admit` (the array a serde struct would accept, escapes in
every string, repeats counted as written, the order between caps), and two more `caps` kinds after
its review.

*(round 3)* **Version 2** (D9): 239 vectors (267 with the cases of `check`, `check_set` and
`admit` counted one by one) and three groups are added, by the script
`.superpowers/apply_vectors_round3.py` (every vector and the hash of the result are in the plan). No
vector of version 1 changes; the version moves because the contract does, in both directions: a
document that was valid (resources under the scope `own`) is refused, and one that was refused
(the key `deny`) is valid. From here on the number moves whenever a document's outcome changes or
a group changes its shape, tagged or not. What is new:

- `permission`, `requirement`: `own` is a segment like any other to `Parse`, and a scope that
  needs a resource in a requirement;
- `grant`, `set`: the `own` grant without resources; denials of every shape; `deny` as `false`;
  every wrong value and spelling of `deny` (`null`, numbers, strings, capitals, a truncated
  literal, a repeated key, the key through an escape); the array a serde struct of three fields
  would accept; the canonical order of a grant and a denial of one text; the order of the checks
  (`Malformed JSON`, the text, `Own cannot be denied`, the resources);
- `allows`: the field `owned` (absent is false); `own` alone, with a list, under `all`, across
  services and actions; a denial of each shape against each kind of grant;
- `denies` (new): `Denies`, including the denial of resources that refuses the requirement of
  scope `all`;
- `coverage` (new): the eight extents with `resources` and `except`. `resources` stays as round 2
  left it (its fourteen sets hold no `own` and no denial, so their answers are unchanged);
- `denied` (new): `Set.Denied`, with the set that denies an ID and grants nothing, the join over
  list names, the whole permission, and the text that is not a permission;
- `catalog`, `check`, `check_set`, `admit`: `own` declared; `deny` refused as a catalog key;
  denials held to the catalog by `Check` and kept by `Admit`;
- `caps`: nine generated kinds: the caps of a denial alone, merged, beside a grant of the same
  text, among 1,024 entries, repeated; 1,024 list names denied under one permission; and three
  orders (`Own cannot be denied` and `Resources not allowed` before the count of resources,
  `Malformed JSON` for a bad `deny` before it).

The serde traps of the new fields, for a second implementation: `deny` must be a `bool`, never an
`Option<bool>` (which accepts `null`); the struct must refuse unknown fields and repeated keys
(`deny_unknown_fields` does the first only); an `own` grant with `"resources": []` is refused, so
an empty `Vec` and an absent one must be told apart; and the entry must not be readable as an
array of three.

The vectors are written into the file by a script, never typed, and the plan gives the SHA-256 of
the result: an escape typed by hand or through a tool can arrive already decoded.

## Tests

Table tests per rule; the vectors; fuzzing (`FuzzParse`: no panic, valid texts round-trip, refused
ones match a reference regexp; `FuzzParseSet`: no panic, valid documents re-marshal to a fixed
point; `FuzzAllows`: the properties); properties over generated sets; a committed seed corpus under
`testdata/fuzz`; examples in `example_test.go` with `doc.go`'s block copied from them; blind rounds.

Round 2: memory tests for repeats and for a full valid document; a test under `-race` that merging
never writes to a `Grant` or a finished `Set`; print tests that put a marked resource ID through
every verb, both `slog` handlers, slices, maps, pointers and exported fields; a second blind round
(`TestBlindRound2*`).

*(round 3)* An oracle of "Requirements, ownership and `Allows`" written the slowest way, from
`Set.Grants()` alone, against `Allows` and `Denies` over random sets with denials and `own`; the
eleven properties above, with a check that the random sets reach all eight extents; `Allows`,
`Denies`, `On`, `Owned` and `Covers` without allocation; the memory of the index of denials; the
print tests with a marked ID inside a denial and an `Except`; a third blind round
(`TestBlindRound3*`) on what is new. Long fuzzing runs on the linked laptop, never locally.

## Performance

`tests/bench/permissions`: `Parse`, `ParseSet` at 10 and 100 grants, `Allows` hit and miss on a set
of 100 grants, `Can`, `Coverage`, `Admit` on 100 grants, `ParseSet` of 1,024 repeated grants,
`NewSet` of 1,024 distinct, equal and merging grants. No library to choose.

*(round 3, ruling 4)* **The map of a build.** Round 2's last fix (`080a344`) made the map of
`NewSet` and `ParseSet` follow the distinct permissions instead of the grants given, so that a
thousand copies of one grant allocate what two do; it cost an ordinary set of 10 to 100 grants
10 to 13% of its time, because the map then grew step by step. Both are kept by one rule on the
length of the list, which is known before any grant is read:

- **at most 128 entries** (`presizeMax`): the map is made with room for all of them, in one
  allocation, as before `080a344`. This is the ordinary set. The most it wastes is the room of 128
  permissions for a list of 128 copies of one, 10,968 bytes as measured;
- **more than 128**: the map starts without room; when it holds 8 permissions it is rebuilt with
  room for 128, and when it holds 128, with room for every entry given. So a thousand copies of one
  grant allocate what two do, and a longer list never holds room for more than 128 permissions or
  sixteen times the distinct ones it has, whichever is larger.

A repeated grant allocates nothing under either: the room is made before, or by a new permission,
never by a repeat. Rejected: the room of `min(entries, bound)` for every list (the founder's
suggestion, tried): any bound over 8 gives a thousand copies of one grant a larger map than two
copies get, which is the property the tests of round 2 pin; and a bound of 32 left `ParseSet` of
100 grants at 1.10 of the old time. Rejected: looking at the first grants to guess whether the list
repeats: it met every number, and a list built to defeat it (eight distinct grants, then repeats)
gets the room of the whole list.

Measured on a prototype of round 3 (denials and `own` in place; Apple M5, medians of ten
interleaved runs against the code before `080a344`, the `encoding/json` control beside each): the
figures and the bound the build must meet are in the plan, "Task 7".

**The index of denials.** A set without denials builds no index and allocates nothing for one. A
set with denials builds, once, a map from a permission to what the set denies of it: the whole, or
a sorted list of IDs. A permission denied under one list name shares that list with the denial,
copying nothing; under several names the lists are counted, copied into one list of their total,
sorted and compacted, once per permission, so the cost follows the document and never the square
of the number of names. Denials are kept in a map of their own, with the same merge rule and the
same bookkeeping of owned lists as the grants.

## Files

`permissions/`: `doc.go`, `faults.go`, `limits.go`, `permission.go`, `grant.go`, `set.go`,
`json.go`, `requirement.go`, `catalog.go`, `coverage.go` (with `Denied`), `print.go`,
`vectors.json`, `go.mod`.
`tests/units/permissions/`, `tests/bench/permissions/`. `docs/ERRORS.md` holds the `918` section
(the blind tester reads it); `README.md`, `CLAUDE.md`, `docs/progress.svg` and `docs/bench` go
through `docs/superpowers/handoff/permissions.md`.

## Calls made by the lead engineer

- Structural JSON problems share one reason, so Go's decoder and serde agree by construction; the
  Go side checks the whole document's structure before any grant (UTF-8 and duplicate keys by hand,
  since `encoding/json` folds key case and keeps the last duplicate).
- `Allows` takes a `Requirement`, not a string, so the resource rule is checked once where the
  requirement is built (usually a route constant).
- The text cap is 127 bytes, exactly the longest valid text, so `Too long` is cheap and never
  refuses a valid permission.
- *(round 3)* A denial is a `Grant` with a mark, not a type of its own: the document writes it as
  the same object with one more key, `NewSet` and `Set.Grants` keep their signatures, and the
  catalog asks of it what it asks of the grant.
- *(round 3)* Ownership travels on the `Requirement`, not as a third argument of `Allows`: the
  signature every caller has does not change, and a call that says nothing is "not owned".
