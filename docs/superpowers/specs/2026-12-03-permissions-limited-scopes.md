# permissions: limited scopes in practice

Status: **proposed** (2026-12-03, Linear DEVOPS-511, round 2), not yet approved by the founder.
Nothing here is built. What changes in the package is in
`docs/superpowers/plans/2026-12-03-permissions-round2.md` and in the design
(`2026-12-02-permissions-design.md`); everything else is for Com, Host and the services that own
resources to build, and is written here so that the package is shaped for it.

The question (founder, 2026-12-03): a limited scope (`atta:agents.edit.selected`) carries a list of
resource IDs in the grant. Is that a good model, how is it stored in a relational database, how
does it work end to end, and how does it fit the other packages of this repository?

## What this document assumes

No document in this repository describes Com or Host, so each of these is an assumption, and four
of them are open items below:

- **Com** is the only writer of grants and has its own SQL database. PostgreSQL is assumed; every
  size below was measured on `postgres:18.7-alpine`, the image `just integration-postgres` uses.
- **Host** is whatever process authenticates a call and enforces it: a Go service on `httpserver`
  (Atta) or GodEye in Rust. It is a role, not one program.
- **Resources are Snowflake IDs** (`snowflake`): 64-bit, never reused, decimal text on the wire.
- Each service has its own `kvstore`; the services share one `messaging` broker. The topic and
  queue names below are examples that follow `messaging`'s own (`<thing>.<verb>ed`,
  `<service>.<purpose>`); nothing was published or consumed to write this.
- Whether a user belongs to one organization or several is not known (item 7).

## Open for the founder

Each item has a default, which is what the plan and this document follow, and a recommendation.

1. **Where a caller's set comes from.** Default: a lookup. A token carries who the caller is and
   nothing else; Host asks Com for the set and caches it. Rejected: the set inside the token (it
   does not fit and it cannot be revoked, see "Token or lookup"). Recommendation: the default.
2. **How Com stores a limited grant.** Default: a role bound to a user **on a list of resources**
   (`binding` + `binding_resource`, one row per resource). Alternative: the coordinator's table,
   one row per user, permission and resource. Recommendation: the default; it is a fifth of the
   size in the measured example and a role can change without rewriting rows.
3. **How long a removed grant may keep working.** Default: at most 60 seconds (the cache's TTL),
   and usually under a second (an event drops the entry). Recommendation: the default; a shorter
   TTL costs Com one lookup per active user per TTL.
4. **Com is unreachable and the cache has no entry.** Default: Host refuses the call with its own
   `Unavailable` fault (503). Alternative: serve an older copy for some minutes, which keeps the
   product up and keeps removed grants alive for as long. Recommendation: refuse.
5. **Hierarchies (a team's agents).** Default: not in the package. A team is another kind of
   resource, so another permission (`atta:teams.edit_agents.selected`), and the service that owns
   agents checks the agent's own grant or its team's. Recommendation: the default.
6. **Who may act on a resource they just created.** Default: the service that created it asks Com
   to add it to the creator's binding. A scope `own` decided by the owning service is the design's
   extension path (its item 2) and is not built. Recommendation: wait until a product needs `own`.
7. **Tenancy.** Default: `binding` carries an `org_id`, and a set is always **one user's in one
   organization**: Com builds it from that organization's bindings only, the principal carries the
   organization the request acts in, and the cache key and the event name both. A Snowflake ID
   being unique across organizations keeps a limited grant inside its organization, but `all` and
   unscoped grants have no IDs: their bound is the organization, and the owning service applies
   it, to every query and to every row an action touches. A service's query for `ExtentAll`
   drops its filter by ID and keeps its filter by organization. Without this, a user
   who administers organization A and only reads in B would carry A's `all` into B. Open because
   nothing here says what an organization is in Com, or whether a user may belong to several;
   the default holds either way.
8. **Resource IDs in SQL.** Default: `bigint`, so only Snowflake IDs can be resources; text IDs
   (UUIDs) cost 15% more table and 24% more primary key, measured. An ID that a service ever
   reuses must never be a resource: the old grant would open the new resource.
9. **Caps.** Default: 1,024 resources per grant stays. Com refuses, when a grant is assigned or a
   role is edited, any change after which the user's set would no longer build (over 1,024 distinct resources for one
   permission once bindings are merged) or whose document for one service passes 512 KiB.
   Recommendation: the default; a selection that large is a team, not a list (item 5).
10. **One set per service.** Default: Com answers with the grants of the service that asks, not the
    user's whole set. Recommendation: the default.
11. **Deleted resources.** Default: the owning service publishes the deletion and Com removes the
    rows. Without it nothing breaks (an ID is never reused) but the rows stay, count against the
    cap and show in audits.
12. **History.** Default: Com writes one row to an append-only table for every change of a
    binding, in the same transaction. "Who can edit agent 12" is answered from the current tables;
    "who could last month, and who gave it" only from history.
13. **`Set.Resources` becomes `Set.Coverage`** (package). Default: a three-state answer, and
    `Resources` is removed, since the package is untagged and has no caller. Recommendation: remove
    it; keeping both keeps the trap.
14. **`Catalog.Admit`** (package). Default: it returns the grants of the catalog's own service
    that the catalog admits and lists the ones it refuses; grants of other services are in neither.
    `CheckSet` stays for Com.
15. **Printing** (package). Default: `Set`, `Grant`, `Requirement` and `Coverage` print counts,
    never resource IDs, through every `fmt` verb and `log/slog`. Their layout does not change, so
    a caller's struct that holds one in an unexported field still shows it when printed whole.
16. **No module that joins `permissions` and `httpserver`.** Default: Host writes the ten lines of
    its own guard. Recommendation: wait for the second service before sharing them.
17. **A role that holds `all` and is bound on a list.** `all` has no list, so "Editor on agents 12
    and 7", where Editor holds `atta:agents.edit.all`, would grant every agent of the organization
    while the binding shows two. Default: Com refuses it both ways, in the transaction: a binding
    with resources of a kind for which its role holds the `all` scope of a permission on that kind
    (`atta:agents.edit.all` beside a list of agents), and a role edit
    that adds `all` to a role whose bindings list resources of that kind. Alternative: allow it and
    show the binding as "all" in the console. Recommendation: refuse; what the screen shows is
    what the user gets.

## The coordinator's first reading, judged

| Claim | Verdict |
|---|---|
| The package model is fine | Yes, as the model of the *check*. It is not the storage model (section 2), and its API has two traps (`Resources`, `CheckSet` on load) that round 2 closes. |
| Lists in a token are not | Yes. Computed below: one full grant is 30 KB of header. |
| Tokens carry identity; Host fetches the set from Com | Yes. |
| Cached in `kvstore`, keyed by user **and version**, short TTL | Keyed by service, organization and user (item 7), never by version. Host has no fresher source for the current version than the cache itself, so a version in the key never finds a newer entry, and it makes "drop the entry" impossible: `kvstore` has no scan. The version goes in the value. |
| Com publishes a `messaging` event on change to drop the entry | Yes, and it works only because the cache is the shared `kvstore`: replicas of a service compete for one queue, so one replica gets the event. A cache inside each process could not be dropped this way, so Host keeps none. |
| `resource_grant(user_id, permission_id smallint, resource_id bigint)`, PK on the three, index on `(permission_id, resource_id)` | The types and indexes are right and measured below. The table stores the expansion of a role, not the fact; see section 2. If the founder chooses it (item 2), it takes an `org_id` too, first in its key, for item 7. `smallint` saves nothing over `integer` here (measured: the same bytes). |
| IDs are `bigint` in SQL and canonical decimal text on the wire | Yes; it is what `snowflake` already does. |
| Hierarchies are not in the package | Yes; section 3 says how the owning service checks them. |
| `Resources` returning `(false, nil)` invites a bug; three states | Yes (`Set.Coverage`, plan task 3). |

## 1. Is a list of resource IDs under a `selected` grant a good model?

Yes, for what the package uses it for: deciding one call. A grant that says "these agents" is the
simplest thing that can be checked without I/O, it only grants (so `Allows` stays monotone), it
reads the same in Go and Rust, and a person can audit it by reading it.

It stops being enough in five places, and none of them is a reason to change the package:

| Limit | What happens | Where it is solved |
|---|---|---|
| 1,024 resources per grant | a larger selection cannot be written | a parent kind (item 5); the cap stays |
| The list is a copy | a removed grant lives as long as the copy | a lookup with a short cache (section 3) |
| The list is per permission | "edit agents 12 and 7" and "read agents 12 and 7" are two lists that can drift | Com stores one list per binding (section 2) |
| A new resource is in no list | its creator cannot open it | item 6 |
| A deleted resource stays listed | dead rows, counted against the cap | item 11 |

So the list is the right **wire and check** format, and a projection of what Com stores, never
the stored form.

## 2. How Com stores it

A limited grant is one business fact: *this user has this role on these resources*. Stored that
way, a resource is one row however many permissions the role holds.

```sql
-- The kind a limited scope selects: the permission's service and domain (atta, agents).
CREATE TABLE resource_kind (
  id integer PRIMARY KEY, service text NOT NULL, domain text NOT NULL, UNIQUE (service, domain)
);
-- One row per permission text of every catalog Com has loaded (atta:agents.edit.selected).
CREATE TABLE permission (
  id         integer PRIMARY KEY,
  service    text    NOT NULL,
  name       text    NOT NULL,              -- domain.action
  scope      text    NOT NULL DEFAULT '',   -- '', 'all' or a limited scope
  kind_id    integer REFERENCES resource_kind (id),  -- set for a limited scope only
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
  PRIMARY KEY (role_id, permission_id)
);

-- A user has a role. For a role with only unscoped and all permissions this is the whole grant.
CREATE TABLE binding (
  id         bigint PRIMARY KEY,            -- a Snowflake ID
  org_id     bigint NOT NULL,
  user_id    bigint NOT NULL,
  role_id    bigint NOT NULL,                  -- its role, through the organization key below
  created_by bigint NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (org_id, user_id, role_id, id),    -- the set of one user in one organization, from the index alone
  FOREIGN KEY (org_id, role_id) REFERENCES role (org_id, id)  -- a binding never uses another organization's role
);
CREATE INDEX binding_by_role ON binding (role_id);   -- who is touched when a role changes

-- The resources the binding's limited permissions cover, one row each.
CREATE TABLE binding_resource (
  binding_id  bigint  NOT NULL REFERENCES binding (id) ON DELETE CASCADE,
  kind_id     integer NOT NULL REFERENCES resource_kind (id),
  resource_id bigint  NOT NULL,             -- owned by another service: no foreign key
  PRIMARY KEY (binding_id, kind_id, resource_id)
);
CREATE INDEX binding_resource_by_resource ON binding_resource (kind_id, resource_id);

-- Bumped in the transaction of every change that touches the user's set.
CREATE TABLE user_grant_version (org_id bigint, user_id bigint, version bigint NOT NULL,
  PRIMARY KEY (org_id, user_id));
```

"Read on fifty agents, edit on five of them" is two bindings (a reader role on fifty, an editor
role on five), which is also how a person would say it.

**The set of one user in one organization for one service** is one statement, then the package:

```sql
SELECT p.service, p.name, p.scope, br.resource_id
FROM binding b
JOIN role_permission rp ON rp.role_id = b.role_id
JOIN permission p ON p.id = rp.permission_id AND p.service = :service AND p.retired_at IS NULL
LEFT JOIN binding_resource br ON br.binding_id = b.id AND br.kind_id = p.kind_id
WHERE b.user_id = :user_id AND b.org_id = :org_id;
```

Com groups the rows by permission text, builds each grant with `permissions.NewGrant`, joins them
with `permissions.NewSet` (two bindings that give the same permission are the repeats the design's
item 10 merges), checks the result with `Catalog.CheckSet` and writes it with `MarshalJSON`. A
limited permission whose binding lists no resource of its kind gives no grant at all: a limited
grant with no resources does not exist. Because merging can cross the cap (two bindings of 600
agents each), Com builds the set **when the binding is written**, inside the transaction, and
refuses the change if `NewSet` does (item 9), and a role edit is checked the same way (section
"What the business asks of it", Roles). A set can still fail to build at read time: a binding
and a role edit committed concurrently, each checked alone, or a cap lowered later. Then the read
path never fails whole: Com leaves out the one permission whose list crosses the cap, or, when the
document passes 512 KiB, the limited grants with the longest lists until it fits, answers the rest
and raises an alarm. Com serializes the checks: each transaction first updates the `user_grant_version`
rows of every user it touches, before it reads and rebuilds their sets. An `UPDATE` blocks a
concurrent one on the same rows in `READ COMMITTED` and `REPEATABLE READ` alike (measured on
PostgreSQL 18.7; a lock read with `SELECT ... FOR UPDATE` would not be enough under `REPEATABLE
READ`), so the concurrent case is prevented, and the read-path rule only catches what remains.

### Measured

PostgreSQL 18.7 in Docker (2 CPUs, 4 GiB), after `VACUUM (ANALYZE)`, one run. The example is
20,000 users, each limited to 50 agents by a role with six limited permissions. The coordinator's
table is `resource_grant(user_id bigint, permission_id smallint, resource_id bigint)` with its
primary key on the three and its index on `(permission_id, resource_id)`. Every figure below was measured
before `binding` took `org_id` first in its unique index and the queries filtered by it; they
show the orders of size, not the final numbers.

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
either way. With `resource_id text` the same million rows are 60,235,776 and 62,513,152.

### What the business asks of it

- **Revoke.** Delete the binding (its resources go with it) or one `binding_resource` row; bump
  `user_grant_version`; publish the event of section 3. One transaction.
- **Audit, "who can edit agent 12".** The users bound through `binding_resource_by_resource`
  whose role holds `agents.edit.selected`, plus the users whose role holds `agents.edit.all`:

  ```sql
  SELECT b.user_id FROM permission p
  JOIN binding_resource br ON br.kind_id = p.kind_id AND br.resource_id = 12
  JOIN binding b ON b.id = br.binding_id
  JOIN role_permission rp ON rp.role_id = b.role_id AND rp.permission_id = p.id
  WHERE p.service = 'atta' AND p.name = 'agents.edit' AND p.scope = 'selected'
    AND b.org_id = :org_id AND p.retired_at IS NULL  -- the requirement's own scope, as Allows
  UNION
  SELECT b.user_id FROM permission p
  JOIN role_permission rp ON rp.permission_id = p.id
  JOIN binding b ON b.role_id = rp.role_id
  WHERE p.service = 'atta' AND p.name = 'agents.edit' AND p.scope = 'all'
    AND b.org_id = :org_id AND p.retired_at IS NULL;
  -- :org_id, in both halves, is the auditor's own organization, the one their credential gives
  -- (Com does not know agent 12's; the caller, Atta's console, passes it and never takes it from
  -- the request): no binding reaches further
  ```

  The second half is why the audit lives in Com: only Com knows who holds `all`. It is the
  answer from grants alone: access that comes through a parent (a team's agents, item 5) depends
  on membership only the owning service knows, so "who can edit agent 12" in full is Com's list
  plus, from Atta, the holders of `teams.edit_agents` on agent 12's team.
- **Large customers.** Rows grow with bindings times resources, not with permissions. A user who
  needs more than 1,024 resources of one kind gets a parent (item 5).
- **Roles.** A role is rows of `role_permission`; changing it touches no grant row. Every user of
  the role gets a new `user_grant_version` and an event (`binding_by_role` finds them). Because a
  role edit changes the set of every user bound to it, it is checked like a binding (item 9): in
  its transaction Com rebuilds the set of each of those users with `NewSet` and refuses the edit
  if any one would not build (adding `agents.read.selected` to a role bound on 600 agents, for a
  user who already reads 600 others, would make 1,200). For the example's 20,000 users that is
  20,000 reads of a few buffers and 20,000 builds of microseconds, once per edit, not per call. And the read path
  never fails whole: if a set still does not build when Host asks (a cap lowered, rows written
  around Com), Com leaves out the one permission that does not build, answers the rest and raises
  an alarm, instead of locking the user out of everything.
- **A role holding `all` bound on a list** is refused (item 17).
- **History** (item 12): `binding_event(id, at, actor_id, org_id, binding_id, user_id, role_id, action,
  kind_id, resource_id)`, append-only, written with the change.

## 3. End to end

### Token or lookup

Computed from the canonical JSON `MarshalJSON` writes (a Snowflake resource is 22 bytes with its
quotes and comma) and its base64url form, which is what a token header carries:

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
removed grant, or a scope `all` its catalog dropped, works until the token expires. Short tokens
only move the lookup to the refresh. So the token says who, and the set is looked up.

### The flow

1. **Assign.** An administrator binds a role to a user on some agents. Com checks every permission
   of the role against the service's catalog (`Catalog.Check`), builds the user's new set to see
   that it still builds (item 9), writes the rows, bumps `user_grant_version` and, after the
   commit, publishes `permissions.changed` with the organization, the user and the version.
2. **Authenticate.** Host's authenticator reads the credential. None: it returns `nil, nil`. A bad
   one: its own `Unauthenticated` fault. A good one gives a user ID and the organization the request acts in.
3. **Load.** Host reads `perm:<service>:<orgID>:<userID>` from its `kvstore`. On a miss it asks Com
   (`GET` the set of this user in this organization for this service; the answer is `{"version": "...", "grants":
   [...]}`, the grants being a set document), stores the answer as received with a TTL of 60
   seconds, and goes on. The value is at most 512 KiB (item 9), under `kvstore`'s 1 MiB.
4. **Admit.** Every time, from the cache or from Com: `ParseSet`, then `Catalog.Admit` with the
   service's own catalog. The admitted set goes into the principal; refused grants are logged
   once per user and version (their permission texts and reasons, never a resource), not on every
   request, which could be up to 1,024 lines a call until Com removes them. Admitting on every load, and not once
   before caching, is what makes a new deployment's catalog apply at once.
5. **Enforce.** A route without a resource uses `httpserver.Require("atta:jobs.retry")`. The
   permission says the caller may retry jobs, not which ones: the handler loads whatever the
   action touches within the caller's organization, as the next route does. A route
   on one resource checks in its handler (section 4): it loads the resource **within the caller's
   organization** first (a resource of another organization is "not found"), then asks `Allows`.
   `all` has no IDs, so without that first step `agents.edit.all` in A would pass `Allows` for an
   agent of B wherever a service keeps several organizations' rows together. A list asks
   `Set.Coverage` and always keeps its filter by organization.
6. **Change.** Com's event reaches one replica of each service (they share a queue), whose handler
   deletes `perm:<service>:<orgID>:<userID>`. The next call loads the new set.

Measured on this machine (Apple M5, one run of `tests/bench/permissions`): `ParseSet` takes 1.3 µs
for 10 grants and 12.3 µs for 100; `Allows` takes 4 to 16 ns. That is small beside a call to a
store over the network, so Host keeps no parsed copy between requests for sets of that size. At
item 9's cap (about 512 KiB of Snowflake IDs) `ParseSet` and `Admit` take about 1.3 ms and
allocate 2.4 MB per request; a service whose users carry sets that large keeps a parsed copy in
process keyed by service, organization, user and the version the value carries, and drops it
when the version changes.

### What can go wrong

| Case | What happens |
|---|---|
| The event is lost, or Com crashed after the commit | the entry expires within the TTL: the TTL is the guarantee, the event the usual case |
| An event arrives while a lookup is in flight | the older answer may be stored after the delete; it expires within the TTL. If the founder needs the event to be a guarantee, the handler also stores the version as a floor (`perm:floor:<service>:<orgID>:<userID>`, same TTL) and Host discards an answer below it |
| `kvstore` is down | Host asks Com on every call; slower, still correct |
| Com is down, entry present | the entry is used until it expires |
| Com is down, no entry | Host refuses with `Unavailable` (item 4). Never an empty set: that would answer 403 and hide the outage |
| Com sends a document Host cannot read | Host's own `Internal` fault, and an alarm: it is Com's bug, not the caller's |
| A role with 20,000 users changes | 20,000 small events, or none and the TTL does it; Com's choice |
| The service deploys a catalog that dropped a scope | `Admit` refuses the stale grants on the next request; Com removes them when it loads the catalog |

### Deleted and created resources

A grant on a deleted agent allows nothing, because there is no agent to act on, and stays harmless
only because **an ID is never reused** (item 8). The owning service publishes the deletion
(`agent.deleted`, with the ID); Com deletes `binding_resource` rows by `(kind_id,
resource_id)`, bumps the versions of the users it touched and publishes their events. `messaging`
delivers at least once and the delete is idempotent.

A created agent is in nobody's list. The service that created it calls Com to add it to the
creator's binding before it answers (item 6); a creator whose role holds `agents.edit.all` needs
nothing.

### Hierarchies

A scope never selects another kind of resource (design, "Requirements and `Allows`"), so "the
agents of team 3" is a permission on teams: `atta:teams.edit_agents.selected` with resource `3`.
Atta owns both agents and teams, has already loaded agent 12 within the caller's organization to
act on it, and asks twice:

```go
onAgent, _ := editAgent.On(agent.ID.String())           // atta:agents.edit.selected
onTeam, _ := editTeamAgents.On(agent.TeamID.String())   // atta:teams.edit_agents.selected
if !permissions.Allows(caller.Granted, onAgent) && !permissions.Allows(caller.Granted, onTeam) { /* 403 */ }
```

A list of agents is the union of two coverages: the agents listed, or the agents of the teams
listed, in one query.
Com never expands a team into agent IDs: it does not own membership, the list would be stale the
moment an agent moves, and it would hit the cap. The package stays out of it: it has no I/O.

## 4. With the other packages

| Package | Use |
|---|---|
| `httpserver` | The principal is Host's own struct (user ID, organization ID and the admitted `Set`), with `Can` passing to `Set.Can`, and its own `LogValue`. The authenticator returns `nil, nil` without a credential, never a zero `Set`: any non-nil struct counts as a caller. A fault of this package inside the authenticator is wrapped: the set came with the credential, Host's `Unauthenticated`; it came from Com, Host's `Internal`; Com did not answer, Host's `Unavailable`. Unwrapped, it would reach the client as a 400. |
| `kvstore` | The cache: key `perm:<service>:<orgID>:<userID>`, value Com's answer, TTL 60 s, `Delete` on the event. No scan is needed and none exists. |
| `messaging` | The topic `permissions.changed` (`{"orgID": "...", "userID": "...", "version": "..."}`, `Message.ID` a Snowflake) consumed by each service on its queue, say `atta.dropPermissions`; the topic `agent.deleted` consumed by Com on `com.forgetResource`. Both handlers are idempotent. |
| `snowflake` | A resource is `snowflake.ID.String()`. Going back, each ID of a coverage is read with `snowflake.Parse` and one that does not parse is skipped: it names no resource. |
| `ids` | A bulk call (`?ids=12,7`) is read with `ids.ParseList`; the rows are loaded within the caller's organization (an ID of another organization is not found) and each is then checked with `Allows`. It is not for a coverage's list, where one bad ID must not fail the rest. |
| `database`, `qb` | Com's tables are `qb.NewTable` values and its joins `qb.Raw`; the binding and its version are written in one `DB.InTx`. A list filtered by a coverage is hand-written with `qb.Raw`, which has no builder for a list of IDs; how they are bound is the engine's and was not tried here. |
| `fault` | The package returns its six faults and never a denial. Host answers a denial with `httpserver.ErrPermissionDenied` and the pair `permission`, never the resource. |

A route on one resource, and a list:

```go
var editAgent = permissions.MustRequire("atta:agents.edit.selected")

agent, err := agents.Get(ctx, caller.OrgID, id) // id: the path's snowflake.ID; another org's is not found
if err != nil {
	return err
}
required, err := editAgent.On(agent.ID.String())
if err != nil {
	return err
}
if !permissions.Allows(caller.Granted, required) {
	return fault.New(httpserver.ErrPermissionDenied, "permission", required.Permission())
}

switch coverage := caller.Granted.Coverage("atta:agents.read.selected"); coverage.Extent() {
case permissions.ExtentAll:   // no filter by ID; WHERE org_id = caller.OrgID stays
case permissions.ExtentSome:  // org_id = caller.OrgID and only coverage.Resources(); if none parses, nothing
default:                      // nothing: the empty list, without a query
}
```

## 5. What the package must and must not do

It must, in round 2: answer a list in three states that cannot be read as "no filter"
(`Set.Coverage`); let Host keep the grants a catalog admits and drop the rest (`Catalog.Admit`);
never print a resource ID; say in its doc how it sits behind `httpserver`; and pin with vectors
every shape GodEye could read differently.

It must not: read a database, a cache or a clock; know about tokens, users, roles or
organizations; resolve a hierarchy; import `httpserver`, `kvstore`, `messaging` or `snowflake`.
`Allows` stays a pure function of the two values it is given.
