# permissions: limited scopes in practice, in one integration

Status: **decided** (founder, 2026-12-04; Linear DEVOPS-511). This is the example of **one
integration, G3deon's**: Com assigns, Atta and GodEye declare catalogs, a process in the role of
"Host" enforces, and organizations are the tenants. `permissions` is a generic library (design,
"Who uses it") and assumes none of this; another program may carry sets in tokens, keep no roles
or have no tenants, and the package is the same. Nothing here is built except what the package
holds: Com, Host and the services build the rest, and it is written here so that the package is
shaped for it.

The question (founder, 2026-12-03): a limited scope (`atta:agents.edit.selected`) carries a list of
resource IDs in the grant. Is that a good model, how is it stored in a relational database, how
does it work end to end, and how does it fit the other packages of this repository?

Round 3 (2026-12-04) added the founder's rulings and two things the package gained with them: the
scope `own` and denials. What they change here is marked *(round 3)*.

## What this document assumes

No document in this repository describes Com or Host, so each of these is an assumption:

- **Com** is the only writer of grants and has its own SQL database. PostgreSQL is assumed; every
  size below was measured on `postgres:18.7-alpine`, the image `just integration-postgres` uses.
- **Host** is whatever process authenticates a call and enforces it: a Go service on `httpserver`
  (Atta) or GodEye in Rust. It is a role, not one program.
- **Resources have text IDs** (ruling 7): the package takes any ID of `[A-Za-z0-9_-]{1,64}` and
  compares it as exact text. G3deon's are Snowflake IDs (`snowflake`: 64-bit, never reused, decimal
  text on the wire); a lowercase UUID fits as well. The only thing every ID must be is **never
  reused**.
- Each service has its own `kvstore`; the services share one `messaging` broker. The topic and
  queue names below are examples that follow `messaging`'s own (`<thing>.<verb>ed`,
  `<service>.<purpose>`); nothing was published or consumed to write this.
- **A user may belong to several organizations** (ruling 1), and each request acts in one.

## Decided

The seventeen items that were open, each with its ruling. "Kept" is the default accepted as it
stood (rulings, item 10).

1. **Where a caller's set comes from.** Kept: a lookup. A token carries who the caller is and
   nothing else; Host asks Com for the set and caches it.
2. **How Com stores a list.** Kept: a role bound to a user **on a list of resources** (`binding` +
   `binding_resource`, one row per resource).
3. **How long a removed grant may keep working.** *(ruling 5)* **Revocation is guaranteed**: once
   the event of a change is handled, no older set is served, even when the event and a lookup race.
   Host keeps a version floor in `kvstore` beside the cache ("Revocation", which also says why
   the floor is compared for equality). An event that never arrives is closed by an **outbox in
   Com** (founder, 2026-12-04): the event is written in the transaction of the change and
   published from there, so it can be late but not lost; the 60-second TTL stays as a backstop.
4. **Com is unreachable and the cache has no entry.** *(ruling 6)* Host refuses the call with its
   own `Unavailable` fault (503).
5. **Hierarchies (a team's agents).** Kept: not in the package; the service that owns the
   resources resolves them. *(round 3)* With denials it asks `Denies` first ("Hierarchies").
6. **Who may act on a resource they just created.** *(round 3, ruling 2)* The scope `own`: a role
   that holds `atta:agents.edit.own` lets its users act on the agents they own, and Atta says
   whether the caller owns the agent at the check. Com adds nothing when an agent is created. What
   "own" covers beyond "created by" is each service's rule.
7. **Tenancy.** *(ruling 1)* A user may belong to several organizations. A set is always **one
   user's in one organization**: Com builds it from that organization's bindings only, the
   principal carries the organization the request acts in, and the cache key, the floor and the
   event name both. The package knows no organization; the service applies it, to every query and
   to every row an action touches.
8. **Resource IDs in SQL.** *(ruling 7)* **Text** is the general case (`resource_id text`), because
   the package takes any text ID. A consumer whose IDs are all Snowflake may store `bigint`
   instead and save what "Measured" shows (text costs 15% more table and 24% more primary key).
   Either way an ID that a service ever reuses must never be a resource: the old grant would open
   the new resource.
9. **Caps.** Kept: 1,024 resources per grant; Com refuses any change after which the user's set
   would no longer build or whose document for one service passes 512 KiB. *(round 3)* A denial
   counts like a grant.
10. **One set per service.** Kept: Com answers with the grants of the service that asks.
11. **Deleted resources.** Kept: the owning service publishes the deletion and Com removes the
    rows.
12. **History.** *(ruling 9)* An append-only table, written in the same transaction as the change.
13. **`Set.Coverage`** (package). Kept. *(round 3)* It answers with eight extents (design,
    "`Coverage`").
14. **`Catalog.Admit`** (package). Kept. *(round 3)* It keeps every denial.
15. **Printing** (package). Kept.
16. **No module that joins `permissions` and `httpserver`.** Kept, until a second service needs
    the same guard.
17. **A role that holds `all` and is bound on a list.** *(ruling 8)* Com refuses it, both ways.

*(round 3)* Four things follow from `own` and denials that no ruling names; the founder accepted
each default (2026-12-04):

- **N1. A role that holds `own` and is bound on a list.** `own` has no list either, so the binding
  would show two agents and grant every agent the user owns. Default: Com refuses it as it refuses
  `all` (item 17), unless the role also holds a list permission of that kind, which is what the
  list is for.
- **N2. Where a denial is stored.** Default: a role may hold a permission as denied
  (`role_permission.deny`), so "Restricted" is a role like any other, bound to a user, on a list
  when the denied permission is a list. Alternative: a table of denials per user.
- **N3. Who may deny.** Default: whoever may assign. A denial cannot be used to gain anything, but
  a role edit that adds one changes every user of the role, so it is checked and announced like
  any other role edit.
- **N4. Ownership is not Com's.** Default: Com stores no owner and expands no `own`; the audit of
  "who can edit agent 12" asks Atta who owns it.

## The coordinator's first reading, judged

| Claim | Verdict |
|---|---|
| The package model is fine | Yes, as the model of the *check*. It is not the storage model (section 2), and its API had two traps (`Resources`, `CheckSet` on load) that round 2 closed. |
| Lists in a token are not | Yes. Computed below: one full grant is 30 KB of header. |
| Tokens carry identity; Host fetches the set from Com | Yes. |
| Cached in `kvstore`, keyed by user **and version**, short TTL | Keyed by service, organization and user (item 7), never by version: `kvstore` has no scan, so an entry under an old version could not be dropped. The version goes in the value, and the floor beside it (item 3). |
| Com publishes a `messaging` event on change to drop the entry | Yes, and it works only because the cache is the shared `kvstore`: replicas of a service compete for one queue, so one replica gets the event. A cache inside each process could not be dropped this way, so Host keeps none. |
| `resource_grant(user_id, permission_id smallint, resource_id bigint)`, PK on the three, index on `(permission_id, resource_id)` | The indexes are right and measured below. The table stores the expansion of a role, not the fact; see section 2. `smallint` saves nothing over `integer` here (measured: the same bytes), and `resource_id` is `text` in the general case (item 8). |
| IDs are `bigint` in SQL and canonical decimal text on the wire | For a consumer whose IDs are all Snowflake, yes. The general case is text in both places (item 8). |
| Hierarchies are not in the package | Yes; section 3 says how the owning service checks them. |
| `Resources` returning `(false, nil)` invites a bug; three states | Yes (`Set.Coverage`). |

## 1. Is a list of resource IDs under a `selected` grant a good model?

Yes, for what the package uses it for: deciding one call. A grant that says "these agents" is the
simplest thing that can be checked without I/O, it reads the same in Go and Rust, and a person can
audit it by reading it.

It stops being enough in five places, and none of them is a reason to change the list:

| Limit | What happens | Where it is solved |
|---|---|---|
| 1,024 resources per grant | a larger selection cannot be written | a parent kind (item 5); the cap stays |
| The list is a copy | a removed grant lives as long as the copy | a lookup with a short cache and a floor (section 3) |
| The list is per permission | "edit agents 12 and 7" and "read agents 12 and 7" are two lists that can drift | Com stores one list per binding (section 2) |
| A new resource is in no list | its creator cannot open it | *(round 3)* the scope `own` (item 6) |
| A deleted resource stays listed | dead rows, counted against the cap | item 11 |

So the list is the right **wire and check** format, and a projection of what Com stores, never
the stored form.

*(round 3)* `own` and denials are the two things a list cannot say. "What I created" is not a
list anyone can keep up to date, so it is a scope of its own that the service answers. "Everything
but agent 12" is a list of every other agent, so it is `all` and a denial of one. With them a role
reads as it is spoken: *edits the agents they own, and these two; never agent 12*.

## 2. How Com stores it

A grant on a list is one business fact: *this user has this role on these resources*. Stored that
way, a resource is one row however many permissions the role holds.

```sql
-- The kind a list selects: the permission's service and domain (atta, agents).
CREATE TABLE resource_kind (
  id integer PRIMARY KEY, service text NOT NULL, domain text NOT NULL, UNIQUE (service, domain)
);
-- One row per permission text of every catalog Com has loaded (atta:agents.edit.selected).
CREATE TABLE permission (
  id         integer PRIMARY KEY,
  service    text    NOT NULL,
  name       text    NOT NULL,              -- domain.action
  scope      text    NOT NULL DEFAULT '',   -- '', 'all', 'own' or a list's name
  kind_id    integer REFERENCES resource_kind (id),  -- set for a list only: all and own have none
  retired_at timestamptz,                   -- dropped from its catalog; kept so history reads
  UNIQUE (service, name, scope)
);

CREATE TABLE role (
  id bigint PRIMARY KEY, org_id bigint NOT NULL, name text NOT NULL, version bigint NOT NULL,
  UNIQUE (org_id, name),
  UNIQUE (org_id, id)                       -- the target of binding's organization key
);
CREATE TABLE role_permission (
  role_id bigint NOT NULL REFERENCES role (id) ON DELETE CASCADE,
  permission_id integer NOT NULL REFERENCES permission (id),
  deny boolean NOT NULL DEFAULT false,      -- round 3: the role denies it instead of granting it
  PRIMARY KEY (role_id, permission_id)      -- so one role never grants and denies one permission
);

-- A user has a role. For a role with only unscoped, all and own permissions this is the whole grant.
CREATE TABLE binding (
  id         bigint PRIMARY KEY,            -- Com's own ID
  org_id     bigint NOT NULL,
  user_id    bigint NOT NULL,
  role_id    bigint NOT NULL,                  -- its role, through the organization key below
  created_by bigint NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (org_id, user_id, role_id, id),    -- the set of one user in one organization, from the index alone
  FOREIGN KEY (org_id, role_id) REFERENCES role (org_id, id)  -- a binding never uses another organization's role
);
CREATE INDEX binding_by_role ON binding (role_id);   -- who is touched when a role changes

-- The resources the binding's list permissions cover, or deny, one row each.
CREATE TABLE binding_resource (
  binding_id  bigint  NOT NULL REFERENCES binding (id) ON DELETE CASCADE,
  kind_id     integer NOT NULL REFERENCES resource_kind (id),
  resource_id text    NOT NULL,             -- owned by another service: no foreign key; any text ID
  PRIMARY KEY (binding_id, kind_id, resource_id)
);
CREATE INDEX binding_resource_by_resource ON binding_resource (kind_id, resource_id);

-- Bumped in the transaction of every change that touches the user's set.
CREATE TABLE user_grant_version (org_id bigint, user_id bigint, version bigint NOT NULL,
  PRIMARY KEY (org_id, user_id));
```

Com's own keys (`org_id`, `user_id`, `binding.id`) are whatever Com's IDs are; only
`resource_id`, which another service owns, has to take any text. A consumer whose resources are
all Snowflake IDs may declare it `bigint` (item 8); the queries are the same.

"Read on fifty agents, edit on five of them" is two bindings (a reader role on fifty, an editor
role on five), which is also how a person would say it. *(round 3)* "Edits what they own" is a
binding with no resources of a role that holds `agents.edit.own`. "Never agent 12" is a binding,
on agent 12, of a role that holds `agents.edit.selected` as denied; "never billing" is a binding
with no resources of a role that holds `billing.view.all` as denied.

**The set of one user in one organization for one service** is one statement, then the package:

```sql
SELECT p.service, p.name, p.scope, rp.deny, br.resource_id
FROM binding b
JOIN role_permission rp ON rp.role_id = b.role_id
JOIN permission p ON p.id = rp.permission_id AND p.service = :service AND p.retired_at IS NULL
LEFT JOIN binding_resource br ON br.binding_id = b.id AND br.kind_id = p.kind_id
WHERE b.user_id = :user_id AND b.org_id = :org_id;
```

Com groups the rows by permission text and by `deny`, builds each entry with
`permissions.NewGrant` or `permissions.NewDenial`, joins them with `permissions.NewSet` (two
bindings that give the same permission are the repeats the design's item 10 merges), checks the
result with `Catalog.CheckSet` and writes it with `MarshalJSON`. A list permission whose binding
lists no resource of its kind gives no entry at all: a list with no resources does not exist,
granted or denied. Because merging can cross the cap (two bindings of 600 agents each), Com builds
the set **when the binding is written**, inside the transaction, and refuses the change if
`NewSet` does (item 9), and a role edit is checked the same way (section "What the business asks
of it", Roles). A set can still fail to build at read time: a binding and a role edit committed
concurrently, each checked alone, or a cap lowered later. Then the read path never fails whole: Com
leaves out the one **grant** whose list crosses the cap, or, when the document passes 512 KiB, the
grants with the longest lists until it fits, answers the rest and raises an alarm. *(round 3)* It
never leaves out a denial: one whose list does not build is answered as the denial of the whole
permission, so the degraded answer allows less, never more. Com serializes the checks: each
transaction first updates the `user_grant_version` rows of every user it touches, before it reads
and rebuilds their sets. An `UPDATE` blocks a concurrent one on the same rows in `READ COMMITTED`
and `REPEATABLE READ` alike (measured on PostgreSQL 18.7; a lock read with `SELECT ... FOR UPDATE`
would not be enough under `REPEATABLE READ`), so the concurrent case is prevented, and the
read-path rule only catches what remains.

*(round 3)* Com refuses, when a role is edited: a denial of a scope `own` (`NewDenial` refuses it:
`Own cannot be denied`); and a denial the catalog does not hold (`Catalog.Check`: a mistyped
denial would protect nothing).

### Measured

PostgreSQL 18.7 in Docker (2 CPUs, 4 GiB), after `VACUUM (ANALYZE)`, one run, on 2026-12-03. The
example is 20,000 users, each limited to 50 agents by a role with six list permissions. The
coordinator's table is `resource_grant(user_id bigint, permission_id smallint, resource_id bigint)`
with its primary key on the three and its index on `(permission_id, resource_id)`. Every figure
below was measured **with `resource_id bigint`**, before `binding` took `org_id` first in its unique
index and the queries filtered by it, and before `role_permission` had `deny`; they show the orders
of size, not the final numbers. Nothing was measured again for round 3.

| | Coordinator's table (per permission) | Bindings (per role) |
|---|---|---|
| Rows | 6,000,000 | 1,000,000, and 20,000 bindings |
| Table | 313,073,664 bytes (52.2 a row) | 52,183,040 bytes (52.2 a row) |
| Primary key | 246,865,920 bytes | 50,061,312 bytes |
| Index by resource | 61,759,488 bytes (10.3 a row) | 10,313,728 bytes (10.3 a row) |
| `binding` and its indexes | | 2,809,856 bytes |
| Total, as PostgreSQL reports it | 621,813,760 bytes (593 MiB) | 115,441,664 bytes (110 MiB) |
| A permission is added to the role | 1,000,000 rows inserted | 1 row |
| The set of one user | 5 buffers, from the index alone | 9 buffers |
| Who can do X on resource R | 16 buffers | 45 buffers (three joins) |
| Resource R was deleted | 53 buffers (the index starts with the permission) | 13 buffers |

Every question is a few buffers either way; the difference that matters is the number of rows and
what a role change costs. A row of `(bigint, integer, bigint)` is the same size as one of `(bigint,
smallint, bigint)`: 52,183,040 bytes of table and 50,339,840 of primary key for a million rows,
either way.

**Text against `bigint`** (item 8), the same million rows of `binding_resource`:

| `resource_id` | Table | Primary key |
|---|---|---|
| `bigint` | 52,183,040 bytes | 50,339,840 bytes |
| `text` | 60,235,776 bytes (15% more) | 62,513,152 bytes (24% more) |

That is the price of the general case for IDs of that length: 60.2 bytes a row is what a text of
about nineteen digits makes, a Snowflake in decimal. A 36-byte UUID as text costs more and was
not measured; neither was the index by resource with text.

### What the business asks of it

- **Revoke.** Delete the binding (its resources go with it) or one `binding_resource` row; bump
  `user_grant_version`; publish the event of section 3. One transaction. *(round 3)* Or bind a
  role that denies, when what must stop is one permission out of several a role gives.
- **Audit, "who can edit agent 12".** The users bound through `binding_resource_by_resource`
  whose role holds `agents.edit.selected`, plus the users whose role holds `agents.edit.all`:

  ```sql
  SELECT b.user_id FROM permission p
  JOIN binding_resource br ON br.kind_id = p.kind_id AND br.resource_id = '12'
  JOIN binding b ON b.id = br.binding_id
  JOIN role_permission rp ON rp.role_id = b.role_id AND rp.permission_id = p.id AND NOT rp.deny
  WHERE p.service = 'atta' AND p.name = 'agents.edit' AND p.scope = 'selected'
    AND b.org_id = :org_id AND p.retired_at IS NULL  -- the requirement's own scope, as Allows
  UNION
  SELECT b.user_id FROM permission p
  JOIN role_permission rp ON rp.permission_id = p.id AND NOT rp.deny
  JOIN binding b ON b.role_id = rp.role_id
  WHERE p.service = 'atta' AND p.name = 'agents.edit' AND p.scope = 'all'
    AND b.org_id = :org_id AND p.retired_at IS NULL;
  -- :org_id, in both halves, is the auditor's own organization, the one their credential gives
  -- (Com does not know agent 12's; the caller, Atta's console, passes it and never takes it from
  -- the request): no binding reaches further
  ```

  The second half is why the audit lives in Com: only Com knows who holds `all`. *(round 3)* Two
  things change the answer. **Denials take users out:** the same two queries with `rp.deny` (a
  denial of `agents.edit.all`, or of a list of agents, under any list name, that holds 12) give
  the users to subtract; a denial wins whatever grants them. **`own` adds one user Com cannot
  name:** whoever holds `agents.edit.own` and owns agent 12, and only Atta knows who owns it (N4).
  So "who can edit agent 12" in full is Com's two lists, minus Com's denied, plus, from Atta, the
  owner if they hold `own` and are not denied, and the holders of `teams.edit_agents` on agent
  12's team (item 5).
- **Large customers.** Rows grow with bindings times resources, not with permissions. A user who
  needs more than 1,024 resources of one kind gets a parent (item 5).
- **Roles.** A role is rows of `role_permission`; changing it touches no grant row. Every user of
  the role gets a new `user_grant_version` and an event (`binding_by_role` finds them). Because a
  role edit changes the set of every user bound to it, it is checked like a binding (item 9): in
  its transaction Com rebuilds the set of each of those users with `NewSet` and refuses the edit
  if any one would not build (adding `agents.read.selected` to a role bound on 600 agents, for a
  user who already reads 600 others, would make 1,200). For the example's 20,000 users that is
  20,000 reads of a few buffers and 20,000 builds of microseconds, once per edit, not per call.
- **A role holding `all`, or only `own`, bound on a list** is refused (item 17, N1).
- **History** (item 12, ruling 9): `binding_event(id, at, actor_id, org_id, binding_id, user_id,
  role_id, action, kind_id, resource_id)`, append-only, written in the transaction of the change.
  *(round 3)* A role edit is history too (`role_event`, with the permission and whether it was
  granted or denied): "who could last month" depends on what the role held then.

## 3. End to end

### Token or lookup

Computed from the canonical JSON `MarshalJSON` writes (a Snowflake resource is 22 bytes with its
quotes and comma; a UUID would be 39) and its base64url form, which is what a token header
carries:

| Set | JSON | In a token |
|---|---|---|
| 20 permissions without lists | 461 B | 615 B |
| 6 grants of 10 agents | 1,663 B | 2,218 B |
| 6 grants of 50 agents | 6,943 B | 9,258 B |
| 1 grant of 1,024 agents | 22,586 B | 30,115 B |
| 2 grants of 1,024 agents | 45,171 B | 60,228 B |
| 3 grants of 1,024 agents | 67,756 B | 90,342 B |

`httpserver` reads at most 64 KiB of headers for a request (`maxHeaderBytes` in
`httpserver/engine.go`, which also records that fasthttp's own default is 4 KiB). Two full grants
leave 5,308 bytes for everything else in the request, three do not fit, and a set as small as six
grants of fifty agents is already twice fasthttp's default. And a token cannot be taken back: a
removed grant, a scope `all` its catalog dropped, *(round 3)* or a denial added a minute ago, does
nothing until the token expires. Short tokens only move the lookup to the refresh. So the token
says who, and the set is looked up.

### The flow

1. **Assign.** An administrator binds a role to a user on some agents. Com checks every permission
   of the role against the service's catalog (`Catalog.Check`, granted or denied), builds the
   user's new set to see that it still builds (item 9), writes the rows, bumps
   `user_grant_version` and, after the commit, publishes `permissions.changed` with the
   organization, the user and the version.
2. **Authenticate.** Host's authenticator reads the credential. None: it returns `nil, nil`. A bad
   one: its own `Unauthenticated` fault. A good one gives a user ID and the organization the
   request acts in, which is one the user belongs to (ruling 1: Host checks it, or Com's answer
   does).
3. **Load.** Host reads the floor and the entry from its `kvstore` ("Revocation" says how the two
   are used). On a miss it asks Com (`GET` the set of this user in this organization for this
   service; the answer is `{"version": "...", "grants": [...]}`, the grants being a set document),
   stores the answer with a TTL of 60 seconds, and goes on. The value is at most 512 KiB (item 9),
   under `kvstore`'s 1 MiB. Com unreachable and no entry: 503 (ruling 6).
4. **Admit.** Every time, from the cache or from Com: `ParseSet`, then `Catalog.Admit` with the
   service's own catalog. The admitted set goes into the principal; refused grants are logged
   once per user and version (their permission texts and reasons, never a resource), not on every
   request, which could be up to 1,024 lines a call until Com removes them. Admitting on every
   load, and not once before caching, is what makes a new deployment's catalog apply at once.
   *(round 3)* `Admit` keeps every denial, so a catalog that dropped a permission never gives back
   what a denial took.
5. **Enforce.** A route without a resource uses `httpserver.Require("atta:jobs.retry")`. The
   permission says the caller may retry jobs, not which ones: the handler loads whatever the
   action touches within the caller's organization, as the next route does. A route
   on one resource checks in its handler (section 4): it loads the resource **within the caller's
   organization** first (a resource of another organization is "not found"), *(round 3)* reads
   from the row whether the caller owns it, and then asks `Allows`. `all` has no IDs, so without
   that first step `agents.edit.all` in A would pass `Allows` for an agent of B wherever a service
   keeps several organizations' rows together. A list asks `Set.Coverage` and always keeps its
   filter by organization.
6. **Change.** Com's event reaches one replica of each service (they share a queue), whose handler
   moves the floor and deletes the entry. The next call loads the new set.

Measured on this machine (Apple M5, one run of `tests/bench/permissions`, round 2's code):
`ParseSet` takes 1.3 µs for 10 grants and 12.3 µs for 100; `Allows` takes 4 to 16 ns. That is
small beside a call to a store over the network, so Host keeps no parsed copy between requests for
sets of that size. At item 9's cap (about 512 KiB of Snowflake IDs) `ParseSet` and `Admit` take
about 1.3 ms and allocate 2.4 MB per request; a service whose users carry sets that large keeps a
parsed copy in process keyed by service, organization, user and the version the value carries, and
drops it when the version or the floor changes.

### Revocation *(round 3, ruling 5)*

The guarantee: **once Host has handled the event of a change, it serves no set that was looked up
before it**, whatever order events and lookups ran in. Two keys per user, in the service's
`kvstore`:

| Key | Value | TTL |
|---|---|---|
| `perm:<service>:<orgID>:<userID>` | Com's answer (`version`, `grants`) and the floor Host read **before it asked Com** | 60 s |
| `perm:floor:<service>:<orgID>:<userID>` | the greatest version of the events handled for this user, and a nonce the handler makes each time | 10 minutes |

- **The event's handler** reads the floor, writes it again with the greater of its version and the
  event's and with a new nonce, and deletes the entry.
- **A request** reads the floor, then the entry. The entry is used only if the floor it recorded
  **is the floor now**, version and nonce; otherwise it is deleted and the set is looked up again.
- **A lookup** reads the floor first, asks Com, and stores the answer with the floor it read. If
  Com's answer is older than the floor's version, it is not stored: Host asks once more and, still
  older, refuses with 503.

Why the floor is compared for equality, and carries a nonce. The ruling's floor is a version below
which a set is discarded. Alone, that is not a guarantee with what `kvstore` and `messaging` give:
`kvstore` has no compare-and-set and `messaging` delivers two events of one user in any order and
more than once, so a floor that must only go up cannot be kept (two handlers can write the smaller
version last), and a set looked up between two changes would pass the lowered floor. A floor that
only has to **change** needs no order. An entry remembers what the floor was when its lookup
began; every event handled since then gave the floor a value it never had before, whichever event
it was and however often it came; so an entry from before any handled event never matches again.
A lookup that began after the handler ran asks a Com that has already committed the change. The
version stays in the floor for the one thing equality cannot see, a Com that answers from a copy
that lags.

So the guarantee rests on two things outside Host: Com answers a lookup from what it has
committed, and the floor's TTL is longer than an entry's plus a lookup's timeout (ten minutes
against about one), so that an expired floor never meets an entry that recorded "no floor". When
the floor's key expires, the entries that recorded it are looked up once more, which costs a
lookup and nothing else.

What it costs: one more `kvstore` read on every request (the floor), and a lookup for every entry
alive when a floor moves or expires.

What it does not cover, and what does: an event that **never arrives** (Com crashed between its
commit and the publish). Then the 60-second TTL is the bound. Com closes that by writing the event
in the transaction of the change and publishing it from there (an outbox), so that an event can be
late but not lost. The founder ruled for it (2026-12-04): Com builds the outbox.

### What can go wrong

| Case | What happens |
|---|---|
| An event arrives while a lookup is in flight | the lookup stores its answer with the old floor; the next request sees the floor moved, discards it and looks up again |
| Two events for one user are handled out of order, or at once | the floor changes each time, so every earlier entry is discarded; its version is the greater one unless the two handlers wrote at the same instant, and then only the check of a lagging Com is weaker, until the next event |
| The event is lost, or Com crashed after the commit | cannot happen with Com's outbox (ruled 2026-12-04): the event is late, not lost; the TTL (60 s) is the backstop |
| An event is delivered twice | the floor changes twice; an entry stored between the two is looked up once more |
| `kvstore` is down | Host asks Com on every call; slower, still correct |
| Com is down, entry present and its floor current | the entry is used until it expires |
| Com is down, no usable entry | Host refuses with `Unavailable`, 503 (ruling 6). Never an empty set: that would answer 403 and hide the outage |
| Com answers older than the floor, twice | 503: Com is behind its own event |
| Com sends a document Host cannot read | Host's own `Internal` fault, and an alarm: it is Com's bug, not the caller's |
| A role with 20,000 users changes | 20,000 small events, or none and the TTL does it; Com's choice |
| The service deploys a catalog that dropped a scope | `Admit` refuses the stale grants on the next request and keeps the denials; Com removes both when it loads the catalog |
| An agent changes owner | nothing to revoke: ownership is read from the row at each check, so the old owner loses `own` on it at once |

### Deleted and created resources

A grant on a deleted agent allows nothing, because there is no agent to act on, and stays harmless
only because **an ID is never reused** (item 8). The owning service publishes the deletion
(`agent.deleted`, with the ID); Com deletes `binding_resource` rows by `(kind_id,
resource_id)`, bumps the versions of the users it touched and publishes their events. `messaging`
delivers at least once and the delete is idempotent. *(round 3)* The same rows carry a denial's
resources, so a deleted agent leaves the denials too.

*(round 3)* A created agent is in nobody's list, and needs to be in none: its creator acts on it
through the scope `own`, if their role holds it (item 6). Atta stores who owns the agent
(`created_by`, or an `owner_id` that can change) and Com is not told. A product that wants the
creator to keep an agent after giving it away adds it to a list, as before.

### Hierarchies

A scope never selects another kind of resource (design, "Scopes"), so "the agents of team 3" is a
permission on teams: `atta:teams.edit_agents.selected` with resource `3`. Atta owns both agents
and teams, has already loaded agent 12 within the caller's organization to act on it, and asks
about both when the agent has a team. *(round 3)* It asks `Denies` first: a denial wins inside one
`Allows`, and `a || b` alone would let the team's grant through a denial of agent 12. An agent
with no team has no team requirement: `On("")` fails, and the zero requirement it would leave is
refused and vetoed by design, so a handler that kept it would answer 403 to everyone, a holder of
`agents.edit.all` included. It asks about the team only when there is one.

```go
onAgent, _ := editAgent.On(agent.ID)                    // atta:agents.edit.selected
onAgent = onAgent.Owned(agent.OwnerID == caller.UserID)
granted := caller.Granted
required := []permissions.Requirement{onAgent}
if agent.TeamID != "" { // an agent without a team has no team requirement
	onTeam, err := editTeamAgents.On(agent.TeamID) // atta:teams.edit_agents.selected
	if err != nil { /* 500: a team ID that is not a resource is bad data */ }
	required = append(required, onTeam)
}
for _, r := range required {
	if permissions.Denies(granted, r) { /* 403 */ }
}
allowed := false
for _, r := range required {
	allowed = allowed || permissions.Allows(granted, r)
}
if !allowed { /* 403 */ }
```

A list of agents is the union of two coverages, in one query: the agents `agents.read` covers, or
the agents of the teams `teams.read_agents` covers. *(round 3)* It must leave out what either
permission denies, and `Coverage` does not say that by itself: a user who is denied agent 12 and
granted no agent has a coverage of nothing, with no `Except`, and would see agent 12 through its
team. So the list asks `Set.Denied` of both permissions, which answers whatever the set grants:

```go
noAgent := granted.Denied("atta:agents.read.selected")      // what is denied of agents.read
noTeam := granted.Denied("atta:teams.read_agents.selected") // and of teams.read_agents
if noAgent.All() {
	return nothing // the route on one agent would refuse every one of them
}
// WHERE org_id = :org
//   AND (<the filter of agents.read's coverage>
//        OR (team_id IS NOT NULL AND <the filter of teams.read_agents' coverage, on team_id>))
//   AND id NOT IN (noAgent.Resources())
//   AND (team_id IS NULL OR team_id NOT IN (noTeam.Resources()))   // noTeam not All
//   AND team_id IS NULL                                            // instead, when noTeam.All()
```

The team branch asks `team_id IS NOT NULL` first: for a coverage of extent `all` the table says "no
filter by resource", and without that term `<agent filter> OR TRUE` would list every agent of the
tenant, those with no team included, which the route refuses unless `agents.read` covers them.
*(round 3 re-check, R1)* The second exclusion keeps the rows with no team: `team_id NOT IN (…)` is
NULL, not true, for a NULL `team_id`, and the row would vanish from the list once any team is denied
while the route, which has no team requirement for it, still allows it. When `teams.read_agents` is
denied whole (`noTeam.All()`) the list is not empty: the route does not ask about the team of an
agent that has none, so the list keeps exactly the agents with no team, which `agents.read` covers
(R2). Only `noAgent.All()` returns nothing.

That is the same answer the route on one agent gives with `Denies`, row by row.
Com never expands a team into agent IDs: it does not own membership, the list would be stale the
moment an agent moves, and it would hit the cap. The package stays out of it: it has no I/O.

## 4. With the other packages

| Package | Use |
|---|---|
| `httpserver` | The principal is Host's own struct (user ID, organization ID and the admitted `Set`), with `Can` passing to `Set.Can`, and its own `LogValue`. The authenticator returns `nil, nil` without a credential, never a zero `Set`: any non-nil struct counts as a caller. A fault of this package inside the authenticator is wrapped: the set came with the credential, Host's `Unauthenticated`; it came from Com, Host's `Internal`; Com did not answer, Host's `Unavailable`. Unwrapped, it would reach the client as a 400. |
| `kvstore` | The cache and the floor ("Revocation"): two keys per user; a request reads both, a lookup writes the entry, an event's handler reads and writes the floor and deletes the entry. No scan and no compare-and-set are needed, and neither exists. |
| `messaging` | The topic `permissions.changed` (`{"orgID": "...", "userID": "...", "version": "..."}`, `Message.ID` a Snowflake) consumed by each service on its queue, say `atta.dropPermissions`; the topic `agent.deleted` consumed by Com on `com.forgetResource`. Both handlers are idempotent and need no order. |
| `snowflake` | In G3deon a resource is `snowflake.ID.String()`. Going back, each ID of a coverage is read with `snowflake.Parse` and one that does not parse is skipped: in `Resources` it names no resource, in `Except` it denies none. |
| `ids` | A bulk call (`?ids=12,7`) is read with `ids.ParseList`; the rows are loaded within the caller's organization (an ID of another organization is not found) and each is then checked with `Allows`, or with `Coverage.Covers` and the row's owner. It is not for a coverage's list, where one bad ID must not fail the rest. |
| `database`, `qb` | Com's tables are `qb.NewTable` values and its joins `qb.Raw`; the binding and its version are written in one `DB.InTx`. A list filtered by a coverage is hand-written with `qb.Raw`, which has no builder for a list of IDs; how they are bound is the engine's and was not tried here. |
| `fault` | The package returns its six faults and never a refusal. Host answers a refusal with `httpserver.ErrPermissionDenied` and the pair `permission`, never the resource, and never whether it was a denial or a missing grant. |

A route on one resource, and a list:

```go
var (
	editAgent = permissions.MustRequire("atta:agents.edit.selected")
	readAgent = "atta:agents.read.selected"
)

agent, err := agents.Get(ctx, caller.OrgID, id) // another organization's is not found
if err != nil {
	return err
}
required, err := editAgent.On(agent.ID)
if err != nil {
	return err
}
required = required.Owned(agent.OwnerID == caller.UserID) // Atta's rule of ownership
if !permissions.Allows(caller.Granted, required) {
	return fault.New(httpserver.ErrPermissionDenied, "permission", required.Permission())
}

// The list: org_id = caller.OrgID stays in every case; owner_id = caller.UserID is the same rule.
switch c := caller.Granted.Coverage(readAgent); c.Extent() {
case permissions.ExtentAll:             // no filter by ID
case permissions.ExtentAllExcept:       // id NOT IN (c.Except())
case permissions.ExtentSome:            // id IN (c.Resources())
case permissions.ExtentOwn:             // owner_id = caller.UserID
case permissions.ExtentOwnExcept:       // owner_id = caller.UserID AND id NOT IN (c.Except())
case permissions.ExtentSomeOrOwn:       // (id IN (c.Resources()) OR owner_id = caller.UserID)
case permissions.ExtentSomeOrOwnExcept: // (id IN (c.Resources()) OR (owner_id = caller.UserID AND id NOT IN (c.Except())))
default:                                // nothing: the empty list, without a query
}
```

Atta writes that `switch` once, in the function that turns a `Coverage` into a `WHERE`, and every
list uses it. A handler that still has round 2's three cases shows less on a set with `own` or a
denial, never more: the new extents fall to its `default`.

## 5. What the package must and must not do

It must, since round 2: answer a list in states that cannot be read as "no filter"
(`Set.Coverage`); let Host keep the grants a catalog admits and drop the rest (`Catalog.Admit`);
never print a resource ID; say in its doc how it sits behind an HTTP edge; and pin with vectors
every shape a second implementation could read differently.

*(round 3)* It must also: take ownership from the service, per resource, and fail closed when it
is not said; let a denial win over every grant, and never lose one on load; say whether a set
denies a requirement (`Denies`) and what it denies of a permission (`Set.Denied`), for the handler
and the list that accept either of two; and answer a list with the eight extents that `own` and
denials make.

It must not: read a database, a cache or a clock; know about tokens, users, roles, owners or
organizations; resolve a hierarchy; import `httpserver`, `kvstore`, `messaging` or `snowflake`.
`Allows` stays a pure function of the two values it is given.
