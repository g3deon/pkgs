# approvals, round 2: design addendum

Status: proposed by the Opus designer, 2026-12-04, for DEVOPS-561, DEVOPS-562, DEVOPS-564 and
DEVOPS-575, from the founder's decisions of 2026-12-04 (items 8, 21 and 25 of the base design) and the
security review's M-1 to M-4; amended the same day after its independent review
(`docs/superpowers/reviews/2026-12-04-approvals-round2-design-review.md`, findings D-1 to D-11, rulings
in "Changes after review"). The founder has not ruled on the open items yet. It amends
`docs/superpowers/specs/2026-12-02-approvals-design.md` (the "base design" below); where the two
disagree, this addendum wins once approved. Items marked **Open for the founder** are built on the
default stated and listed again in section 10.

## Changes after review

The review's verdict was "approve with required changes": one Blocker (D-1) and four Important
findings (D-2 to D-5), then six minor ones. The coordinator ruled on each; this is what changed and
where (the sections below are the amended text).

| Finding | Ruling | What changed |
|---|---|---|
| **D-1** (Blocker) a factor proof binds the approval, not the person | Accepted as written | Section 4: `FactorCheck`'s doc says `Check` must verify that the proof is bound to the challenge, the factor type **and the person who holds `FactorInput.KeyID`**; the same words in `doc.go`, in "What stays the caller's job" and in the defense cell of the threat row; new test `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck` with a reference HMAC check (a test constant, no real secret). `FactorInput` is kept as designed |
| **D-2** the reorder makes step 7 judge the lifetime | Accepted | Section 3: step 7 computes the challenge of the parsed statement without the lifetime rule (an unexported writer), so step 9's lifetime check stays reachable and keeps its true reason (`Lifetime not positive`); `TestVerify_Time`'s lifetime subtests and `FuzzVerifyFields`' property hold unchanged; `FuzzVerifyUnsigned` also forbids that reason |
| **D-3** switching a key's use across versions is a dual-use key in time | Accepted: **a key's uses are fixed for life is the default** | Section 1: `successor` refuses a change of `uses` on a listed key, revoked or not, as the new `ErrManifest` reason `Uses changed` (after `Key changed`); `Change.UsesChanged` and `UsesChange` are removed; tests, fixtures, blind tests, `doc.go` and item 30 follow. Item 30 is **Open for the founder**: default fixed; the alternative, allowed, with the two windows it opens described |
| **D-4** Host's clock and successors signed ahead of time bypass the age limit | Accepted as written | Section 2: two sentences in the M-3 row, requirement 9 gains "never sign a body dated in the future, never sign refreshes in advance", residual risk 8 names the manifest head |
| **D-5** losing the threshold now stops approvals | Accepted as written | Section 2: a new residual risk (11) and item 26's text |
| **D-6** the early warning does not fit a short `MaxManifestAge`; `CheckFresh` with nil `v` | Applied | Section 2: the lead is the smaller of 7 days and a quarter of `MaxManifestAge`; `v == nil` is `ErrInvalidCall argument=v`; both in `TestCheckFresh` |
| **D-7** the kind of `ErrManifestStale` | **`FailedPrecondition` kept.** `docs/ERRORS.md` does not require `Unavailable`: its kinds say who caused the failure only loosely, and the same file gives `FailedPrecondition` to deployment state that no caller caused (`91103 ErrNoConfigDir`, `91104 ErrMissingFile`, `90411 ErrMigrationChanged`, `91003 ErrClosed`). The risk the review names (an expected fault's code reaching a client through `httpserver`) is closed where the fault is raised: Host refuses the action and alerts its operators, it does not return this fault to the person (section 2, Faults) | Section 2: that reasoning is written into Faults |
| **D-8** what M-1 still reveals, worded precisely | Applied | Section 3 |
| **D-9** a pre-575 verifier refuses at the receipt level | Applied | Section 4: `part=receipt reason=Unknown member` |
| **D-10** fuzz and test gaps | Applied | Sections 3 and 9: `FuzzVerifyUnsigned` states the M-1 property itself and forbids `Lifetime not positive`; seeds with valid client data under another key's signature and with a listed approver and a well-formed wrong signature; `FuzzVerifyFields` selector 6 seeds the evidence bytes; the commits name `internal/codes/codes.go` and `faults.go`; section 2 cites `manifest_test.go:503` as the existing proof that a no-change successor is legal |
| **D-11** smaller text gaps | Applied | `AddedKey.Uses` text updated, `Expected.Evidence` memory and provenance sentences, administrator keys never in the same passkey provider account as the person's approver key (item 24's procedure), `want.EvidenceHash` removed from every list that names it |

## Changes after the round 2 code review

The review (`docs/superpowers/reviews/2026-12-04-approvals-round2-code-review.md`) found no Blocker and
no Important finding; its seven minor items were ruled and applied as follows.

| Finding | Change |
|---|---|
| R2-1 | `Verify` judges `want.Factors` once at step 1 and keeps one private copy; steps 8 and 10 use only that copy. `Expected.Factors`'s doc says so. |
| R2-2 | `func (v *Verifier) MaxManifestAge() time.Duration` returns the effective setting (720 h when the Config left it 0), the base for the `CheckFresh` lead `min(7 days, MaxManifestAge() / 4)`; `CheckFresh`'s doc and the handoff's alert example use it. |
| R2-3 | A test pins that `webauthn` is read before the receipt's `factors`. |
| R2-4 | The parse position of the new rules is written in section 4 and in `ParseReceipt`'s doc, with one test per position. |
| R2-5 | `FuzzVerifyUnsigned`'s oracle builds the challenge without the lifetime rule, and seeds a signed non-positive lifetime. |
| R2-6 | Import grouping restored in `review.go`, `doc.go`'s usage block aligned with `example_test.go`, long lines wrapped. |
| R2-7 | The residual risks are in the handoff's pilot checklist. |
| Blind finding | A body without `issuedAt` is `Missing member`, like every member of a body: the code was right, the doc text of `issuedAt` (here, in `doc.go` and in `Review`'s doc) said `Invalid issue time`. Fixed in the text; the one blind subtest was edited to expect `Missing member`. |

The four tickets are designed together because they share three things: the manifest body (561 adds a
key rule, 562 a member), `Verify` (562 adds a step, 564 reorders it and changes `Expected`, 575 adds a
field and a step) and the committed vectors (561 and 562 change the manifest vectors, 575 adds a
statement vector). The final shape of all three is fixed here once, so the TypeScript twin
(`g3deon/pkgs-ts`) follows one vector change, not four (section 7).

> The warning of the base design holds: this is hand-written protocol code, and every change below
> needs the security review again before the pilot.

## 0. What changes, at a glance

| Ticket | Body | `Verify` | API | Faults | Vectors |
|---|---|---|---|---|---|
| 561 | a key may not hold both `approve` and `admin`, revoked keys included; a listed key's uses never change | none (no listed key can hold both) | none (`Change.UsesChanged` and `UsesChange` are not added: the change is refused) | `ErrManifest` reasons `Approve and admin`, `Uses changed` | manifest bodies (the test world's `k_both`) |
| 562 | required member `issuedAt` (integer Unix seconds) | new step 2: the trust head's age | `Config.MaxManifestAge`, `Manifest.IssuedAt`, `Verifier.CheckFresh`, `Change.FromIssuedAt`/`ToIssuedAt` | new `91918 ErrManifestStale`; `ErrManifest` reason `Invalid issue time` | manifest bodies, plus a no-change refresh |
| 564 | none | key and signature before the field comparison (M-1) | `Expected.Evidence` replaces `Expected.EvidenceHash`; `Approval.Args` (M-2) | `ErrInvalidCall` argument `want.Evidence` | none |
| 575 | none | `factors` compared, then each factor's proof checked by the caller's function, last | `Statement.Factors`, `SuiteWebAuthnES256Factors`, `FactorOTP`, `Expected.Factors`, `FactorCheck`, `FactorInput`, `FactorProof`, `Receipt.Factors`, `Approval.Factors` | new `91919 ErrFactor`; `ErrMalformed` reasons `Invalid factors`, `Factors disagree`, `Suite and factors disagree`; `ErrMismatch` field `factors`; `ErrInvalidCall` arguments `want.Factors`, `Statement.Factors` | one statement vector with factors; the v1 statement vectors unchanged |

No deployment exists yet (the pilot has not started), so a body or receipt of the old format needs no
migration: a body without `issuedAt` is refused as `Missing member`, a body with a dual-use key as
`Approve and admin`. The domain tags and the `type` strings do not change.

## 1. DEVOPS-561: one key, one use (founder decision 25)

### Rule

A key whose `uses` holds both `approve` and `admin` is refused: `ErrManifest`, `reason=Approve and
admin`, with the `version` pair (the version has been read). It is a body rule, in `readKeys`, so it is
shared by every path that reads a body: `OpenGenesis`, `Next`, `Review` and `ReviewGenesis` (the founder's
ruling names the first three; `ReviewGenesis` reads the body with the same `readBody`, so it gives the
same fault, which is what the genesis ceremony needs).

**It applies to revoked keys too.** Decision and reasons:

1. One rule, with no dependence on status, is what a reviewer and the TypeScript twin can check at a
   glance; an exemption for revoked keys is one more branch that a port can get wrong.
2. Nothing is lost. A revoked key signs nothing, so a revoked key never needs two uses, and `revoked` is
   terminal (no reactivation), so it never needs them later either.
3. No chain holds such a key today. A chain that did would fail anyway, because a Host replays every
   manifest from the genesis and the body rules apply to each of them: the manifest where the key was
   active with both uses would be refused before the one that revoked it is reached.
4. Without it, a successor could rewrite a revoked key's uses to both, which means nothing and is one
   more line an administrator must read in a `Change`.

Order inside a key entry (the first broken rule wins, as today): `Invalid key ID`, `Invalid
algorithm`, `Invalid public key`, `Invalid status`, `Invalid uses`, **`Approve and admin`**, then
`Duplicate key ID` and `Duplicate public key` against the keys before it. A malformed `uses` array
(`["approve","approve"]`, three entries, an unknown use) stays `Invalid uses`: the new reason is only
for a well-formed array of both uses, in either order. The array form of `uses` stays (a later use is a
new value), so the wire format does not change.

**A key's uses are fixed for its life** (review D-3, ruled by the coordinator). `successor` refuses a
body in which a key the head lists has other uses than it had, whether the key is active or revoked:
`ErrManifest`, `reason=Uses changed`, with the `version` pair. A promotion or a demotion is a new key,
with its fingerprint confirmed out of band as the procedure of item 24 already requires for every added
key. Why, from the review (E7): if a key could switch from `approve` to `admin` between versions, a
Host whose head is still the older version (delivery is slow, or a revocation is withheld, which the age
limit bounds only to `MaxManifestAge`) would accept that credential's approvals while the same
credential already co-signs successors of the newer version as an administrator: one credential with
both uses for up to the age window, and it would be the one that went through every daily approval
ceremony. A key switched from `admin` to `approve` keeps its power to sign over every older head
(signers come from the head being extended, residual risk 9): an everyday approval credential would stay
a manifest signer for any fork of the older head. The body rule is complete within one manifest
(`Duplicate public key` and "keys are never removed" mean one credential is never listed under two IDs),
so the cross-version rule closes the only bypass left.

**Open for the founder** (item 30): default **fixed** (as above). The alternative is to allow a uses
change, with each manifest still listing one use per key (an approver becomes an administrator by
losing `approve`); it would need `Change.UsesChanged` back, and it opens both windows above: the
promoted key approves on lagging Hosts while it co-signs manifests, and the demoted key keeps signing
forks of older heads. Those two windows would then be part of the threat model, stated as such.

Order inside the key loop of `successor` (the first broken rule wins): `Key removed`, `Key changed`
(the public key), **`Uses changed`**, `Key reactivated`.

### API

`Change.UsesChanged` and the type `UsesChange` are removed (the change they described is refused; the
package is untagged, so the API can still change). `AddedKey.Uses` stays, a slice that now holds exactly
one use. `manifest.go` gains `mReasonApproveAdmin = "Approve and admin"` between `mReasonUses` and
`mReasonPrevious`, and `mReasonUsesChanged = "Uses changed"` after `mReasonKeyChanged`.

### Doc text

`approvals/doc.go`, section "The manifest", the sentence about uses, replace

> "uses", a non-empty array without repeats of "approve" (may sign approvals) and "admin" (may sign
> manifests).

with:

```go
// "uses", an array of exactly one of "approve" (may sign approvals) and "admin" (may sign manifests):
// a key that lists both is refused ("Approve and admin"), revoked or not, so a passkey used for
// approvals can never sign a manifest and an administrator's passkey can never approve. A key's
// uses are fixed for its life: a successor that changes the uses of a key it lists, active or
// revoked, is refused ("Uses changed"), so a promotion is a new key whose fingerprint its holder
// confirms out of band.
```

In the reason list of the same section, insert `"Approve and admin"` after `"Invalid uses"` and
`"Uses changed"` after `"Key changed"`.

`review.go`: the doc of `Change.UsesChanged` and the type `UsesChange` go with the code; the doc of
`AddedKey.Uses` ("admin and approve in that order, whichever order the body wrote them in") becomes
"the key's one use ("admin" or "approve")" (review D-11); `Review`'s doc drops "and uses" from the list
of what is judged and says "a key whose uses differ" among the refusals.

Base design: "The manifest" ("a key may hold both (**Open for the founder**, item 5 ...)") becomes "a key
holds exactly one of them, for life (founder, 2026-12-04, item 25; item 30 of the round 2 design)"; the
paragraph "What this does not do" drops its last sentence about dual-use keys; items 5 and 25 are marked
done.

### Tests (red first), `tests/units/approvals`

- `TestOpenGenesis_RefusesAKeyWithApproveAndAdmin`: `["approve","admin"]` and `["admin","approve"]`,
  each `ErrManifest reason=Approve and admin version=1`.
- `TestOpenGenesis_RefusesARevokedKeyWithApproveAndAdmin`: the decision above.
- `TestNext_RefusesAKeyWithApproveAndAdmin`: a new key with both; an approver given `admin` on top; an
  administrator given `approve` on top; each with `version=2`.
- `TestReview_RefusesAKeyWithApproveAndAdminAsNextDoes`: the same bodies, the same fault and pairs from
  `Review` and from `Next` (the shared function).
- `TestReviewGenesis_RefusesAKeyWithApproveAndAdmin`.
- `TestManifest_MalformedUsesStayInvalidUses`: `["approve","approve"]`, `["approve","admin","admin"]`,
  `[]`, `["sign"]` are `Invalid uses`, never the new reason.
- `TestManifest_ApproveAndAdminIsJudgedBeforeDuplicates`: a second entry with a duplicate ID and both
  uses is `Approve and admin`.
- `TestNext_AnApproverIsPromotedByAddingANewAdminKey`: replaces the subtest "a key's uses may change: an
  approver becomes an admin who can sign the next manifest" (`manifest_test.go:516`); a new admin key
  is added in version 2 and signs version 3.
- `TestNext_RefusesAUsesChange`: `approve` → `admin` and `admin` → `approve` on a listed key, on an
  active and on a revoked key, each `ErrManifest reason=Uses changed version=2`, from `Next` and from
  `Review` (same fault and pairs); judged after `Key changed` and before `Key reactivated`.
- `TestReview_AKeyGainingOnlyApproveIsAUsesChange` is deleted with `Change.UsesChanged`.
- `TestVerify_Key`, subtest "a key with both uses" (`verify_test.go:360`): deleted; the property it
  pinned no longer exists.

### Fixtures and vectors that hold a dual-use key and must change

- `tests/units/approvals/world_test.go`: `bothKey = authn.Key(6) // k_both` becomes `adm4 =
  authn.Key(6) // k_a4, admin`, and `genesisKeys()`'s entry becomes `fixture.KeyEntry("k_a4", adm4,
  "active", "admin")`. The scalar is the same, so the public key is the same; the world keeps four
  active administrators, so every threshold and admin count in the tests stays as it is.
- Every reference to `k_both`/`bothKey` follows the rename: `manifest_test.go:113-114` (the signer set
  "a key with both uses" is deleted, "all four admin keys" keeps `k_a4`), `manifest_test.go:578`,
  `manifest_review_test.go:134-138` (becomes "an administrator switched to approve", now a refusal
  as `Uses changed`), `manifest_review_test.go:245`, `manifest_review_genesis_test.go:40` (comment).
- Bodies built with both uses that expected acceptance: `manifest_test.go:517`,
  `manifest_review_test.go:30, 50, 59, 321` (k_p1 made an admin: becomes `["admin"]`),
  `manifest_review_test.go:128-131` (a key with both uses added: becomes a refusal case),
  `manifest_review_genesis_test.go:18-23` (replaced, above).
- `fuzz_test.go:182`, the `FuzzManifestReview` seed with k_p1 given both uses: kept, it is now a refusal
  seed for the new reason; a seed with k_p1 switched to `admin` alone is added (`Uses changed`).
- `testdata/vectors.json`, `manifests`: both bodies list `k_both` with both uses; regenerated (section
  7).
- `tests/bench/approvals/approvals_bench_test.go:88`: check that no bench key is given both uses.

### Blind tests that change (the design changed)

- `TestBlindManifestGenesisRefusals` (`blind_test.go:1559, 1622, 1647-1655`): the block "A key holding
  both uses counts as an admin and as an approver" expected the genesis accepted and the key approving.
  It becomes a refusal: the case `approveAdmin` joins the table with `reason: "Approve and admin"`, the
  `_ = approveAdmin` line and the acceptance block are removed.
- `TestBlindManifestNext` (`blind_test.go:1749-1756`): "an existing approver promoted to admin in v3"
  sets `promoted[3].uses = []string{"approve", "admin"}`; the promoted key becomes a new key (a new
  admin key added in v3, since a listed key's uses are fixed). The test's point (signers come from v2)
  is unchanged.

## 2. DEVOPS-562: the manifest's age (founder decision 21; closes the M-3 part of DEVOPS-564)

### Body

Every body, the genesis included, carries a required member **`issuedAt`**: the time the
administrators' tool built the body, an integer of Unix seconds from 0 to 2^53-1, as the statement's
times. It is inside the signed bytes, so it is the administrators' word, like every other member. The
canonical body (members in RFC 8785 order; `issuedAt` sorts between `deployment` and `keys`):

```json
{"deployment":"mejia-prod","issuedAt":1764613480,"keys":[
   {"alg":"ES256","id":"k_a1","publicKey":"<b64url>","status":"active","uses":["admin"]}, ...],
 "previous":"<b64url, absent in version 1>","threshold":2,"type":"g3deon.approvals.manifest","version":2}
```

Rules (body rules, shared by all four readers):

- absent: `Missing member` (the existing reason, no `version` pair: members are checked before the
  version is read);
- not an integer, or negative: `Invalid issue time`, with the `version` pair; it is judged after
  `deployment` and before `keys`. A float, an exponent or a number past 2^53-1 never reaches the rule:
  the reader refuses the body (`Malformed body`).

### Verify: freshness against the trust head

`Config` gains one setting:

```go
// MaxManifestAge is how long a manifest is trusted after its issuedAt: once the manifest passed to
// Verify as trust is older, Verify refuses every receipt (ErrManifestStale, reason "Too old"), so a
// Host that stops receiving manifests stops approving instead of trusting its last one for ever.
// From 1 day to 90 days; 0 takes 30 days. The administrators publish a successor (one that changes
// nothing but its version, previous and issuedAt, if nothing else is to change) before it runs out.
MaxManifestAge time.Duration `env:"APPROVALS_MAX_MANIFEST_AGE" yaml:"maxManifestAge" default:"720h"`
```

`NewVerifier`: 0 takes 720 hours; negative is `Negative`; below 24 hours `Below the minimum`; above 2160
hours (90 days) `Above the maximum`; `setting=MaxManifestAge`, never the value. Bounds, justified:

- **Minimum 1 day.** A refresh needs a threshold of administrators to review and sign, by the
  procedure of the base design (each on their own device, the head compared by voice); that is not an
  hourly job. Below a day a typo (`30m` meant as 30 days) bricks the deployment at once instead of
  being refused at start.
- **Maximum 90 days.** The setting is also the window in which a withheld revocation or a rolled-back
  head is still accepted (below). Past a quarter it stops being a control and approaches the "no
  expiry" the founder ruled out. A deployment that needs more is a founder decision, not a setting.
- **Default 30 days**: the founder's ruling. **Open for the founder** (item 27): the range.

There is no way to switch the check off (anti-goal: no default that skips a check).

The rule, at `Verify` time, on the head passed as `trust`, against the verifier's own `now`:

- `trust.IssuedAt() > now + ClockSkew` → `ErrManifestStale`, `reason=Issued in the future`;
- `now >= trust.IssuedAt() + MaxManifestAge` → `ErrManifestStale`, `reason=Too old`.

So a head is trusted while `IssuedAt - ClockSkew <= now < IssuedAt + MaxManifestAge`, the same shape as a
statement's lifetime (`issuedAt <= now + ClockSkew`, `now < expiresAt`). It is step 2 of `Verify`,
after the call checks and before anything else is read (section 6): a stale head refuses every receipt,
malformed or not, which is the condition Host alerts on.

**Never in `Next`, `OpenGenesis`, `Review` or `ReviewGenesis`**: they take no clock, and a Host that
replays its chain from the genesis at start must accept manifests that are years old. Only the head's
age matters, and only `Verify` (and `CheckFresh`) judge it.

**Skew for a future issue time.** The administrators' tool stamps `issuedAt` from its own clock, which
may be ahead of Host's. Up to `ClockSkew` (30 seconds by default, at most 2 minutes) is accepted; a time
further ahead refuses every approval until Host's clock catches up, or until a successor with a correct
time arrives. A time far in the future is refused rather than trusted because it would extend the
window by as much (an `issuedAt` in 2100 would make the head never stale). The tool must take its time
from a synchronized clock, and each administrator checks `Change.ToIssuedAt` against their own clock
before signing (procedure, below). **Open for the founder** (item 29): reusing `ClockSkew` rather than a
setting of its own.

**Issue times may go backwards across versions** (not enforced). Decision and reasons: the age is read
from the head alone, and both directions fail closed. A successor dated earlier than its predecessor is
only staler (it goes stale sooner); one dated in the future is refused by `Verify` until its time comes.
Requiring `issuedAt` to be non-decreasing would buy no security (the signers are the trusted threshold,
and an attacker cannot sign), and it would make a mistake permanent: one body dated in 2100 by a broken
tool would force every successor to carry 2100 or later, so the deployment would refuse every approval
until 2100 and only a new genesis, reinstalled on every Host, could recover. Without the rule, the next
successor simply carries the right time. `Review` reports both times so the tool can warn when the time
goes back. **Open for the founder** (item 28): default not enforced; the alternative is a body rule
`Issue time went back` in `successor`.

**A no-change successor is legal today and stays legal.** `successor` requires a greater version, the
right `previous`, and every key of the head unchanged except a revocation or a uses change; nothing
requires a change. A refresh is therefore: the head's keys and threshold as they are, `version` + 1,
`previous` the head's digest, a new `issuedAt`, signed by the threshold. Its `Change` lists nothing
added, revoked or changed, and the new times. Each refresh uses one version, so a deployment that
refreshes monthly uses 12 versions a year out of 2^53-1 (the jump cap of 1000 is not touched). Without
this, an unchanged deployment would brick after 30 days; the tests below pin it.

### API

```go
// IssuedAt is the time the manifest's body says it was issued (its "issuedAt", whole seconds, UTC).
func (m *Manifest) IssuedAt() time.Time

// CheckFresh reports whether Verify would accept trust as the head at now: nil while
// trust.IssuedAt() - ClockSkew <= now < trust.IssuedAt() + MaxManifestAge; otherwise ErrManifestStale
// with "reason" ("Too old" or "Issued in the future") and "version". trust nil or opened under another
// deployment or genesis is ErrInvalidCall (argument "trust"); a zero now is ErrInvalidCall ("now").
// Verify runs the same check as its step 2. v nil is ErrInvalidCall (argument "v"), as in Verify.
// Host calls it at start, after each Next, and on a timer, to alert before approvals are refused:
// CheckFresh(trust, now.Add(lead)) fails lead before the head goes stale. lead is the smaller of 7 days
// and a quarter of the effective setting, Verifier.MaxManifestAge (not Config.MaxManifestAge, which is
// 0 when left at the default): a week for the 30-day default, 6 hours for a 1-day setting. A lead as
// long as the setting would fail all the time.
func (v *Verifier) CheckFresh(trust *Manifest, now time.Time) error

// MaxManifestAge is the effective age limit of a trust head: the Config's setting, or 720 hours when
// the Config left it 0. It is the base for the CheckFresh alert lead, min(7 days, MaxManifestAge() / 4).
// A nil Verifier has no setting and returns 0.
func (v *Verifier) MaxManifestAge() time.Duration
```

`Manifest` gains a field `issuedAt time.Time`, read by `bodyRules`. `Change` gains:

```go
	// FromIssuedAt and ToIssuedAt are the head's and the body's issuedAt (whole seconds, UTC); for a
	// genesis FromIssuedAt is the zero time. Before signing, each administrator checks that ToIssuedAt
	// is the present time by their own device's clock (within minutes), and notices when it is earlier
	// than FromIssuedAt: the package does not refuse a time that goes back, but such a body goes stale
	// sooner than its predecessor would have.
	FromIssuedAt, ToIssuedAt time.Time
```

### Faults

New code **`91918 ErrManifestStale`**, kind `FailedPrecondition`, message "The trusted key manifest is
too old or dated in the future", pairs `reason` (`Too old`, `Issued in the future`) and `version` (the
head's version). No pair holds the setting or the age. Host can tell it apart, as the founder asked:
`fault.Is(err, approvals.ErrManifestStale)` is the alert, distinct from every refusal of a receipt (all
of which are `PermissionDenied` or `InvalidArgument`), and `CheckFresh` gives the same answer without a
receipt, ahead of time. It is not an `ErrManifest` reason, because the manifest is valid: it is the
verifier's state that is out of date, which is what `FailedPrecondition` means. It never reaches the
person who approved as such: Host refuses the action, alerts its operators, and shows the person that
approvals are paused.

**The kind was reviewed (D-7) and kept.** The review pointed out that `docs/ERRORS.md` marks
`FailedPrecondition` as `Expected: yes` and that `httpserver` sends the code and message of an expected
fault to the client, where `Unavailable` would keep the code out of client answers. The file does not
require `Unavailable` for a deployment's state: it gives `FailedPrecondition` to such states elsewhere
(`91103 ErrNoConfigDir`, `91104 ErrMissingFile`, `90411 ErrMigrationChanged`, `91003 ErrClosed`), and
the approvals codes are never mapped to a client status by this package (`91903` to `91909` already
reach a client as `PermissionDenied` only through the app's own choice). The leak the review fears
needs Host to return the fault to a sender, which the paragraph above and the paste's note rule out;
the code itself says nothing a sender could not see from "approvals are paused".

New `ErrManifest` reason `Invalid issue time`. New `ErrInvalidConfig` setting `MaxManifestAge`.

### The threat table row for a stale or rolled-back manifest (M-3), rewritten

Replaces the row "A stale or rolled-back manifest" of the base design's threat table, verbatim:

```markdown
| A stale or rolled-back manifest, and **the channel that delivers manifests to Host**, which is a trust boundary: Atta, any sync service, Host's own storage, a restored backup or snapshot | Withhold a newer manifest; deliver an older one; truncate Host's stored chain; restore an old snapshot of it. Never forge a manifest: it cannot sign one | Have a manifest accepted twice or backwards; have a revoked key trusted beyond the manifest age limit | `Next` accepts only a strictly greater version bound by `previous` to the head's digest, so a verifier that persists its head never goes back; Host replays its chain from the pinned genesis and persists the head (residual risk 9). Every body carries a signed `issuedAt`, and `Verify` refuses every receipt (`ErrManifestStale`) once the head passed as `trust` is older than `Config.MaxManifestAge` (30 days by default, 1 to 90), so withholding manifests ends in a refusal and an alert, never in trust for ever. **What the age limit does not buy:** within the window a rollback is still accepted. A Host that holds, or is handed, a head older than a revocation keeps approving with the revoked key until that head is `MaxManifestAge` old; a restored snapshot rolls the nonce set, the counters and the head back together (G5). The limit bounds how long a withheld revocation lasts; it does not make revocation immediate (residual risk 4), and it does nothing against a fork signed by since-revoked administrators (residual risk 9), which only the head record and the pinned checkpoint close. **The age is measured by Host's own clock:** a clock held or set back keeps a stale head trusted (residual risk 8 applies to the head too; Host takes its time from an authenticated source and refuses to run while its clock is behind the highest `issuedAt` or statement time it has seen). **A successor signed ahead of time with a future `issuedAt` is trusted when its time comes:** the age limit holds only if every body is signed when it is dated (procedure requirement 9). Whoever delivers manifests decides how soon a revocation lands, within that bound: it should not be Atta alone, nor the only source, and Host's clock source is part of the same decision (founder item 31) |
```

Residual risk 4 becomes: "**Stale manifest at Host.** A revocation reaches Host only when Host receives
the new manifest. Since round 2, a Host that receives none refuses every approval once its head is
`MaxManifestAge` old (`ErrManifestStale`), so the delay is bounded by the setting, not removed: within
it, a withheld or rolled-back head is accepted." In residual risk 9, the last sentence "Manifests have
no expiry: a Host that stops receiving them keeps trusting the last one (the founder's maximum
staleness, handoff item 21)." becomes "A Host that stops receiving manifests refuses every approval once
its head is `MaxManifestAge` old (founder item 21, round 2)."

Residual risk 8 (the caller's records), the sentence on the nonce record's clock, gains: "The same holds
for the manifest head: its age is measured by the verifier's own clock, so a clock held back (an
unauthenticated NTP an attacker spoofs, a restored VM snapshot whose clock is not resynchronized, an
operator) keeps a stale head fresh with no limit. Host takes its time from an authenticated source and
refuses to run while its clock is behind the highest `issuedAt` of any manifest, or the highest
statement time, it has seen." (D-4.)

New residual risk 11 (D-5): "**Losing the threshold now stops approvals.** Before round 2, losing the
threshold of live administrator keys froze the key set and approvals went on. Since round 2 a refresh
needs the threshold of the head's active administrators (`checkSigners`), so the same loss ends every
approval within at most `MaxManifestAge`, and only a new genesis, pinned and reinstalled on every Host,
recovers. Keep at least threshold + 1 active administrators (as `Change.ToActiveAdmins` advises) and
treat an administrator's lost passkey as urgent: revoke and replace it in the next refresh."

### The procedure (base design, "Manifest signing and enrollment")

Requirement 9, new: **"The administrators re-sign at least once per window.** Before the head is
`MaxManifestAge` old, the administrators publish a successor, a refresh with no other change when none
is due, through the successor procedure (head compared, `Review` read, threshold signs). Default
cadence: every 20 days for the 30-day default (two thirds of the window), so one missed date is not an
outage. Host alerts before the head goes stale (`CheckFresh` with `now` plus the lead, `min(7 days, Verifier.MaxManifestAge() / 4)`: a week for the
30-day default), and the administrators' tool shows the head's `IssuedAt` and how long remains.
**Never sign a body dated in the future, and never sign refreshes in advance:** the administrators' tool
refuses to build, or to show for signing, a body whose `issuedAt` is more than a few minutes from the
device's clock, because a chain of refreshes signed in one ceremony and dated a month apart lets whoever
holds it deliver one link a month, so Host trusts the key set of its first link for a year and a
revocation can be withheld for that year." Step 3 of "Every later manifest" adds: "and that
`ToIssuedAt` is the present time by the administrator's own clock". The procedure of item 24 also says
that an administrator key is never in the same passkey provider account as that person's approver key
(security review M-6, extended: round 2 splits the two uses into two credentials, and one sync account
holding both would give the split back; D-11). **Open for the founder** (item 26, which now also states
that losing the threshold stops approvals: residual risk 11).

### Doc text

`approvals/doc.go`, section "The manifest": the body example gains `"issuedAt":<unix seconds>` between
`"deployment"` and `"keys"`, and after the sentence on `"version"` add:

```go
// "issuedAt" is when the administrators' tool built the body, integer Unix seconds from 0 to
// 2^53-1, required in every version ("Missing member" when absent, like every member of a body;
// "Invalid issue time" when it is not an integer or is negative; a number above 2^53-1 or a float is
// refused by the strict reader as "Malformed body"). It is the administrators'
// word, signed with the rest, and only Verify reads it: Verify refuses every receipt with
// ErrManifestStale once the manifest passed as trust is Config.MaxManifestAge old ("Too old", 30
// days by default), or when its issuedAt is more than ClockSkew ahead of now ("Issued in the
// future"). OpenGenesis, Next, Review and ReviewGenesis never look at a clock, so a Host replays a
// chain of any age from the genesis; only the head's age counts. Issue times may go back from one
// version to the next (the package does not refuse it; such a head is only staler), and a
// successor that changes nothing but its version, previous and issuedAt is legal: it is how
// administrators keep an unchanged deployment trusted. They publish one at least once per
// MaxManifestAge; Host calls Verifier.CheckFresh at start, after each Next and on a timer, and
// alerts before the head goes stale, with a lead of min(7 days, Verifier.MaxManifestAge() / 4): the
// accessor gives the effective setting, which Config.MaxManifestAge does not when it was left at 0.
// Within the window, a withheld or rolled-back head is still
// accepted: the age bounds how long a revocation can be held back, it does not deliver it.
```

In the same section, the sentence "Manifests have no expiry." is deleted, and in the reason list insert
`"Invalid issue time"` after `"Invalid version"`. In "# Limits", Config paragraph, add: "MaxManifestAge
0 takes 30 days, and may be from 1 day to 90 days." In "# Faults", the table gains
`91918 ErrManifestStale  FailedPrecondition  The trusted key manifest is too old or dated in the future
reason, version`, and the closed lists gain "ErrManifestStale "reason" is "Too old" or "Issued in the
future"" and `MaxManifestAge` among the settings of `ErrInvalidConfig`.

`manifest.go`, `Next`'s doc, add after its first paragraph: "Next takes no clock and never judges the
body's issuedAt against one: a chain of any age replays. Verify judges the head's age." `OpenGenesis`'s
doc gets the same sentence.

### Tests (red first)

- `TestNewVerifier_MaxManifestAge`: 0 → 720 h (observable through `CheckFresh` at the edges); 24 h and
  2160 h accepted; 24 h − 1 s `Below the minimum`; 2160 h + 1 s `Above the maximum`; −1 `Negative`;
  the fault never holds the value.
- `TestManifest_IssuedAtIsRequired`: absent is `Missing member`, in a genesis and in a successor, from
  all four readers.
- `TestManifest_InvalidIssueTime`: `"1764613480"`, `-1`, `true`, `{}` are `Invalid issue time` with the
  `version` pair; `1.5`, `1e9`, `9007199254740992` are `Malformed body`; `0` and `9007199254740991` are
  accepted by the body rules.
- `TestManifest_IssuedAtIsReported`: `Manifest.IssuedAt()` is the body's value, UTC, whole seconds.
- `TestNext_ANoChangeSuccessorIsLegal`: same keys and threshold, version + 1, new `issuedAt`: accepted;
  its `Change` has no `Added` or `Revoked` and the two times. (`manifest_test.go:503` already accepts a
  version 3 with version 2's keys, `m2keys`, "a version 3 that changes nothing": the existing proof that
  a no-change successor is legal.)
- `TestNext_AnIssueTimeMayGoBack`: accepted by `Next` and `Review`; `Change.ToIssuedAt` before
  `FromIssuedAt`.
- `TestNext_NeverJudgesTheAge`: a genesis and a successor dated ten years before the test's `now`
  replay with `OpenGenesis` and `Next` (no clock is involved, so nothing can refuse them for age), and a
  body dated in 2100 is accepted by `Next` too.
- `TestVerify_ManifestTooOld`: head issued at `t`; `now = t + MaxManifestAge − 1 s` verifies; `now = t +
  MaxManifestAge` is `ErrManifestStale reason=Too old version=1`; a configured `MaxManifestAge` moves the
  edge.
- `TestVerify_ManifestIssuedInTheFuture`: `issuedAt = now + ClockSkew` verifies; `+ 1 s` is
  `ErrManifestStale reason=Issued in the future`; a configured `ClockSkew` moves the edge.
- `TestVerify_ManifestAgeIsJudgedBeforeTheReceipt`: a stale head with an empty receipt, a malformed
  receipt and invalid `want.Args` gives `ErrManifestStale` each time; a call bug (`trust` nil, a partial
  binding) still gives `ErrInvalidCall` first.
- `TestVerify_OnlyTheHeadsAgeCounts`: an old genesis and a fresh version 2 verify with version 2 as
  trust and are refused with the genesis as trust.
- `TestVerify_ARefreshRestoresApprovals`: stale head refused; after `Next` to a no-change refresh, the
  same receipt verifies.
- `TestCheckFresh`: the same edges and faults as `Verify`; a nil verifier (`argument=v`), nil trust, a
  trust of another genesis and a zero `now` are `ErrInvalidCall`; the early-warning call with `now` plus
  the lead (the smaller of 7 days and a quarter of `Verifier.MaxManifestAge()`: 7 days for the default, 6 hours for
  a 1-day setting, whose call at `now + 7 days` would fail all the time) fails while `Verify` at `now`
  passes.
- `TestReview_ReportsIssueTimes`, `TestReviewGenesis_ReportsIssueTime` (`FromIssuedAt` zero).
- `TestErrManifestStale_FaultTable` in `faults_test.go`: code, kind, message.

### Fixtures that change

- `internal/fixture`: `BodyDoc` sets `"issuedAt": ManifestIssuedAt`, a new constant `ManifestIssuedAt
  = 1764613480` (the test statement's `issuedAt` 1764699880 minus 24 hours, so a test `now` up to an
  hour before the statement is not "in the future" and a test `now` days after it is not "too old"); a
  test that needs another time sets the member on the `Doc`. No call of `BodyDoc` changes.
- `verify_test.go:195` ("times left unset are not compared") and `:209` ("a receipt shifted 30 days is
  refused when the issued times are bound") verify 30 days after the head is issued: their world is
  built with `MaxManifestAge: 60 * 24 * time.Hour`, so they keep the audit's 30-day shift and still
  test what they tested.
- `tests/units/approvals/example_test.go` (`installation()`) and the `doc.go` usage block: the genesis
  body gains `issuedAt` (the example's `now` is 1764699890).
- `tests/bench/approvals/approvals_bench_test.go:114`: the body gains `issuedAt` within 30 days of the
  bench's `now`.
- `testdata/vectors.json`: section 7.

### Blind tests that change (the design changed)

- `blindBody` (`blind_test.go:159-167`), the helper every blind manifest goes through: it writes
  `"issuedAt":1764613480` (blindIssued minus 24 hours) between `"deployment"` and `"keys"`. Every blind
  `Verify` call uses a `now` between `blindIssued − 1 h` and `blindIssued + 1 h` (checked: 33 calls at
  `blindNow()`, the others at `blindIssued`, `c.now` within an hour, and `s.IssuedAt − 2 s`/`− 3 s`), so
  no assertion changes. The tests that go through it: every `TestBlindVerify*`, `TestBlindReplayKeyedOnNonce`,
  `TestBlindManifest*`, `TestBlindNoPanicOnMutations`. If a blind test fails only for the manifest's
  age, it is this helper's time, not the test, that is adjusted.
- `TestBlindNewVerifierRefusals`: no change expected (it does not set the new setting); listed so the
  implementer checks it.

## 3. DEVOPS-564: M-1, M-2, M-4 (M-3 is in section 2)

### M-1: the signature is checked before the statement is compared

**Decision: check the key and the signature before the field comparison**, not an opaque refusal.
Reasons: an opaque refusal is a duty of every caller, Atta and every Host, forever, and the leak comes
back the first time one of them returns the fault to its sender; the reorder closes it in the one place
all callers share. The cost is one P-256 verification (tens of microseconds) for a receipt that names a
listed approver key, before the cheap comparisons: an unauthenticated sender can make a verifier do one
ECDSA verification per receipt of at most 16 KiB, which is the same order as today's cost of parsing it.

The new order (the full list, with 562 and 575, is section 6): call checks; the trust head's age;
the arguments; parse; suite; **the key** (listed, active, `approve`); **the assertion**; then the
statement compared with `want`; then the time; then the factor proofs.

What a sender without a valid signature can still learn: whether a key ID the sender names is listed,
active and an approver, and so which listed IDs are administrators (`ErrUnknownKey`, `ErrKeyRevoked`,
`ErrKeyNotAllowed`), which the manifest says to whoever holds it (a sender usually does not hold it, so
this is a target list for phishing administrator keys; the pairs echo only the sender's own text, so
nothing secret leaks, and it is accepted as residual); that the suite is unknown; that the receipt is
malformed. Nothing that depends on `want` (review D-8, E5). What a holder of a valid approver key can still learn: which field of a statement they signed
differs from a pending action, by signing guesses; that sender is trusted to approve any action of the
deployment (threat row G4 of the security review: an approval is one person's word), so it is stated,
not defended. Host and Atta should still answer a sender with one refusal and keep the fault for their
logs (recommended in `doc.go`, below), but the package no longer depends on it.

The time stays after the comparison: an expired statement for another action is reported as
`ErrMismatch`, as today, so `FuzzVerifyFields`' property (a bound `issuedAt` shifted by 30 days is a
mismatch on `issuedAt`, not `ErrNotYetValid`) holds unchanged. The lifetime's positivity
(`Lifetime not positive`) stays the first time check.

**Step 7 computes the challenge without the lifetime rule** (review D-2, ruled by the coordinator).
`Statement.Challenge` goes through `Bytes`, whose `validate` refuses `expiresAt <= issuedAt`; after the
reorder a parsed statement with such a lifetime would reach it at step 7 and `Verify` would return its
"unreachable" fallback (`Wrong type`), a false reason, with step 9's first check never firing and
`FuzzVerifyFields` seed #48 failing (review E3). `Statement.Bytes` is split into `validate` and an
unexported writer (`appendBytes`); `Verify` computes the challenge of the parsed statement with an
unexported `challenge()` that skips only the lifetime check. That is safe because `ParseReceipt` already
enforces every other rule `validate` applies (text, non-zero hashes, nonce length, non-negative times)
and step 5 the suite. `Statement.Bytes` and `Statement.Challenge` (the issuer's) keep refusing a
non-positive lifetime. With that, review E4 shows that only the two listed tests change, and
`TestVerify_Time`'s lifetime subtests ("expiresAt equal to/before issuedAt is malformed whatever the
clock says") must still pass unchanged.

`Verify`'s doc comment, the list of checks, verbatim (final form, after 575; commit 3 writes it without
`want.Factors`, `factors` and step 10, which commit 4 adds):

```go
// The checks run in this order and the first failure is returned:
//
//  1. the call: v is not nil; trust is a Manifest this verifier opened (its deployment and its
//     genesis digest); now is not the zero time; want's Host, Proposal, Capability and JobVersion are
//     set and its Evidence is not nil; its Nonce, IssuedAt and ExpiresAt are all set or all unset,
//     never some (argument want.<field>, the first unset of the three in that order); want.Factors
//     names known factors, each once, each with a Check (ErrInvalidCall, pair "argument");
//  2. the trust head's age: its issuedAt no later than now + ClockSkew and now before issuedAt +
//     MaxManifestAge (ErrManifestStale, pairs "reason" and "version"), before the receipt is read,
//     so a stale head refuses every receipt;
//  3. the arguments want.Args are acceptable JSON (ErrInvalidArgs);
//  4. the receipt parses (ErrMalformed);
//  5. its suite is "webauthn-es256" or "webauthn-es256+factors" (ErrUnsupportedSuite);
//  6. the key is listed in trust (ErrUnknownKey), active (ErrKeyRevoked) and has the use "approve"
//     (ErrKeyNotAllowed);
//  7. the WebAuthn assertion over the statement's challenge, user verification required
//     (ErrAssertion with "check", or ErrSignature);
//  8. the statement matches, field by field in this order: deployment, host, proposal, capability,
//     jobVersion, argsHash (recomputed from want.Args), evidenceHash (recomputed from want.Evidence),
//     factors (the types of want.Factors), then nonce, issuedAt and expiresAt, each only when the
//     caller set the binding in want (Atta; whole seconds) (ErrMismatch, pair "field");
//  9. the time: expiresAt after issuedAt (else ErrMalformed, "Lifetime not positive": step 7 builds
//     the challenge without this rule so that it is judged here), issuedAt no later than now +
//     ClockSkew (ErrNotYetValid), now before expiresAt (ErrExpired), a lifetime within MaxTTL
//     (ErrTTLTooLong);
// 10. each second factor the statement requires, in the statement's order: the matching
//     want.Factors Check, given the receipt's proof, the statement's challenge and the key ID, returns
//     nil (ErrFactor, pair "type"; the Check's own error is not kept);
// 11. the Approval.
//
// The signature is checked (7) before the statement is compared with want (8): a sender without an
// approver's passkey learns from a refusal only whether a key ID it names is listed, active and an
// approver (which the manifest says to whoever holds it), never which field of a guessed action is
// wrong, so the faults cannot be used to confirm the arguments or evidence of a pending action. Someone who holds an
// approver's passkey can still learn it by signing guesses: an approval is that person's word. A
// caller still answers its sender with one refusal and keeps the fault for its own logs.
```

### M-2: evidence bytes, and the canonical arguments in `Approval`

Both change the public API; both are **Open for the founder**, built on the default.

**(a) `Expected.Evidence []byte` replaces `Expected.EvidenceHash [32]byte`** (item 32; default: replace).
`Verify` computes `EvidenceHash(want.Evidence)` itself, as it computes `ArgsHash(want.Args)`. A hash in
`Expected` cannot be told apart from one copied out of the receipt's statement, which makes the check
compare the receipt with itself; bytes can only come from the caller's own evidence. The package is
untagged and has no caller yet, so this is the cheapest moment. `nil` is `ErrInvalidCall`
(`argument=want.Evidence`), as the zero hash was: the caller forgot it. An action with no evidence passes
`[]byte{}` (non-nil, empty), as an action with no arguments passes `{}`. No size limit is added: the
evidence's size is the caller's, and hashing is linear. `Statement.EvidenceHash` and the function
`EvidenceHash` do not change (Atta hashes when it issues). `Verify` hashes the evidence right after
`ArgsHash(want.Args)`, unconditionally and before the receipt is read, so the time the hash takes never
depends on the receipt (review D-8: no `want`-dependent work runs before the signature check that varies
with the receipt). Two costs of bytes, stated in the field's doc (D-11): Host holds the whole evidence in
memory, where before it could hash a large file as a stream; and the evidence must come from Host's own
records, never from Atta's message (as threat row G7 says for capabilities), or the comparison is Atta's
word against Atta's word again.

The rejected alternative, keeping the hash and documenting the hazard, is the founder's to choose; its
doc text would be: "EvidenceHash must be computed by the caller from the evidence it holds; a hash copied
from the receipt makes the comparison compare the receipt with itself."

```go
	// Evidence is the evidence the caller holds for this action, as bytes; Verify hashes it with
	// EvidenceHash and compares the result with the statement's evidenceHash. nil is ErrInvalidCall
	// (want.Evidence): the caller forgot it. An action with no evidence passes []byte{}. The evidence
	// is held in memory whole (Verify cannot hash a stream) and must come from the caller's own
	// records, never from Atta's message: evidence taken from the sender is the sender's word
	// compared with itself.
	Evidence []byte
```

**(b) `Approval.Args []byte`** (item 33; default: add, which breaks nothing). The canonical bytes of
`want.Args` (what `ArgsHash` hashed: `jcs.CanonicalizeArgs`), a fresh slice that shares nothing with
`want.Args`. The executor decodes `jcs.Decode(approval.Args, ...)`: what was verified is what is run, by
construction, rather than by the executor remembering to decode the very slice it passed. `Decode` of
the canonical bytes reads the same values as `Decode` of the original (it canonicalizes first), so
nothing changes for an executor that keeps decoding `want.Args`. Implementation: `Verify` must return
the very `canon` slice that `ArgsHash` hashed (an unexported helper returns the canonical bytes and
their hash together), never canonicalize again with another limit, and never alias `want.Args`
(`CanonicalizeArgs` allocates a fresh slice); `TestVerify_ApprovalArgsAreTheCanonicalArguments` pins it.

```go
	// Args is the canonical form of want.Args, the bytes ArgsHash hashed, in a slice of its own. The
	// executor decodes these with jcs.Decode and runs what it decoded: what was verified is what runs.
	Args []byte
```

`doc.go`, "# Verify and what the caller records", the sentence "The executor decodes the arguments it
runs with jcs.Decode, from the bytes it gave Verify, so verifier and executor read the same values."
becomes "The executor decodes the arguments it runs with jcs.Decode from Approval.Args, the canonical
bytes Verify hashed, so verifier and executor read the same values." The paragraph on `Expected.Args`
and `Expected.EvidenceHash` becomes:

```go
// Expected.Args must be acceptable JSON: empty (or blank) arguments are ErrInvalidArgs, before the
// receipt is read; an action with no arguments passes "{}". Expected.Evidence is the evidence itself,
// never a hash: Verify hashes it, so a hash copied from the receipt can never stand in for it. A nil
// Evidence is ErrInvalidCall, argument want.Evidence (the caller forgot it); an action with no
// evidence passes []byte{}. Statement.Bytes refuses a zero ArgsHash or EvidenceHash (ErrInvalidCall,
// argument Statement.ArgsHash or Statement.EvidenceHash) and the receipt reader refuses one
// (ErrMalformed, part statement, reason "Zero hash"): no honest statement carries one.
```

The caller-requirements paragraph's "the executor decodes exactly Expected.Args with jcs.Decode" becomes
"the executor decodes Approval.Args with jcs.Decode".

### M-4: what signature counters do not see

Base design, residual risk 6 becomes, verbatim:

> 6. **Counters see little.** Synced passkeys report a signature counter of 0, so the counter detects
>    clones only for authenticators that count. Each verifier keeps its own count for each key, so a
>    cloned authenticator used against a Host (or an Atta) that the original never talks to is never
>    noticed: the counter defends a verifier only against a clone that shares it with the original.
>    Manifest signatures carry no counter at all (`Next` and `OpenGenesis` discard it), so a cloned or
>    extracted administrator key is never noticed by its counter: what limits it is the threshold of
>    distinct holders and revocation by the other administrators (G3, M-6). Nobody counts the counter
>    as a defense for administrator keys (security review M-4).

Threat row G3 of the base design, "and counters detect nothing for them (security review M-4; a manifest
signature's counter is discarded)", becomes "and counters detect nothing for them: synced passkeys
count 0, each verifier counts alone, and a manifest signature's counter is discarded (residual risk 6,
security review M-4)".

`approvals/counter.go`, `CheckCounter`'s doc, add a last paragraph:

```go
// The counter is a weak signal. Synced passkeys count 0. Each verifier keeps its own count, so a
// clone used only against a verifier the original never reaches is never noticed. Manifest
// signatures are not counted at all, so nothing here watches administrator keys.
```

`doc.go`, "# The manifest", after "under Config's RPID and origins.", add: "A manifest signature's
signature counter is not checked or returned, so a cloned administrator key is never noticed by its
counter."

### Tests (red first)

M-1:
- `TestVerify_KeyBeforeTheStatementIsCompared`: an unknown key ID with a wrong host is `ErrUnknownKey`;
  a revoked key with a wrong `argsHash` is `ErrKeyRevoked`; an administrator key with a wrong proposal
  is `ErrKeyNotAllowed`.
- `TestVerify_SignatureBeforeTheStatementIsCompared`: a listed approver, a junk assertion, a wrong
  `argsHash` is `ErrAssertion`; the right key ID with Host's key's signature is `ErrSignature`.
- `TestVerify_NoFieldOracleWithoutASignature`: for a receipt whose assertion is not valid, the fault is
  identical (code and pairs) whether `want.Args` or `want.Evidence` equals the statement's or not, for
  every field of the comparison.
- `TestVerify_OrderOfChecks` (`verify_test.go:711`), rewritten for the new order: `bad` (unknown key,
  bad assertion, expired, other host) is `ErrUnknownKey` whatever `want` and `now`; under a listed key it
  is `ErrAssertion`; a valid signature for another host, expired, is `ErrMismatch field=host`; a valid
  signature, right action, expired, is `ErrExpired`.
- `TestVerify_TimeLifetimeSubtestsHoldUnchanged` is not a new test: `TestVerify_Time`'s two lifetime
  subtests (`expiresAt` equal to / before `issuedAt` is `ErrMalformed reason=Lifetime not positive`
  whatever the clock says) must pass unchanged after the reorder (review D-2).
- `FuzzVerifyUnsigned` (new), its property **is the M-1 property itself** (review D-10): for a receipt
  whose assertion is not valid, `Verify` returns the identical fault (code and pairs) for the fuzzer's
  `want` and for the world's `want`, at two values of `now`. It also forbids `ErrMalformed
  reason=Lifetime not positive` (D-2), `ErrMismatch`, `ErrExpired`, `ErrNotYetValid`, `ErrTTLTooLong`
  and `ErrFactor`. Its seeds include a receipt with valid client data and a signature by another key
  (reaching `ErrSignature`) and a listed approver with a well-formed but wrong signature, not only
  "fixed junk", which never gets past `ErrAssertion`.

M-2:
- `TestVerify_EvidenceIsHashedByVerify`: `want.Evidence` the evidence verifies; other bytes are
  `ErrMismatch field=evidenceHash`; the statement's own `evidenceHash` bytes passed as `Evidence` are
  refused (the copy hazard, closed).
- `TestVerify_NilEvidenceIsACallBug` (`argument=want.Evidence`, before the receipt is read) and
  `TestVerify_EmptyEvidenceIsEvidence` (`[]byte{}` against a statement over `EvidenceHash(nil)`).
- `TestVerify_ApprovalArgsAreTheCanonicalArguments`: `{"b":1, "a":2}` with whitespace gives
  `Approval.Args == {"a":2,"b":1}`; editing `want.Args` afterwards does not change it; `jcs.Decode` of
  it gives the same struct as of `want.Args`.
- `TestVerify_EmptyArgsAndZeroEvidenceHash` (`verify_test.go:786`) becomes
  `TestVerify_EmptyArgsAndNilEvidence`.

M-4: text only; no test.

### Fixtures, fuzz and blind tests that change

- `world_test.go`, `(w *world).want()`: `EvidenceHash: approvals.EvidenceHash(w.evidence)` becomes
  `Evidence: w.evidence`; every unit test that sets `want.EvidenceHash` follows (33 references outside
  the blind file, most through `want()`).
- `fuzz_test.go`, `FuzzVerifyFields`, selector 6 on the `want` side: `want.Evidence = b`, `differs =
  EvidenceHash(b) != orig hash`, and `invalid = b == nil`; its seed is the evidence bytes
  (`w.evidence`), not `orig.evidence`, the hash, or the fuzzer never exercises acceptance on that side
  (review D-10).
- `example_test.go` and the `doc.go` usage block: `EvidenceHash: approvals.EvidenceHash(evidence)` in
  both `Expected` literals becomes `Evidence: evidence` (CONVENTIONS: the two read alike).
- `tests/bench/approvals/approvals_bench_test.go:173`: `Evidence: []byte("evidence")`.
- Blind, the order changed: `TestBlindVerifyCheckOrder` (`blind_test.go:973`), case "time before key"
  (an expired statement under the unknown key `k_none`, expected `ErrExpired`) becomes "key before
  time", expected `ErrUnknownKey`. Its other four cases hold.
- Blind, the API changed: `blindExpected` (`blind_test.go:294`), `TestBlindVerifyMismatchFields`
  (`:548`: the modifier sets `e.Evidence = []byte("other evidence")`), `TestBlindVerifyCallBugs`
  (`:937-940`: `noEvidence.Evidence = nil`, expected `argument=want.Evidence`).

## 4. DEVOPS-575: the extension point for a second factor (founder decision 8)

### What the package does and does not do

The calling system sends a one-time code (email or WhatsApp), checks what the person types, and
produces a **proof** that it checked it, bound to one approval. `approvals` never sends a message,
never sees or stores a code, and never defines what a proof is. It gives three things:

1. a statement can **require** second factors: the signed member `factors`, inside the challenge, so
   the person's passkey signs "this approval is valid only with a one-time code checked";
2. a receipt can **carry** one opaque proof per required factor: the reserved member `factors`;
3. `Verify` **cannot be satisfied by a caller that ignores the requirement**: the caller declares, in
   `Expected.Factors`, the factors it requires and a function that checks each proof, and `Verify`
   refuses unless the statement's factors are exactly those and every check passes.

### Fail-closed, case by case

| Statement requires | Caller declares in `Expected.Factors` | Outcome |
|---|---|---|
| nothing (v1 statement) | nothing | as today |
| `otp` | nothing (a caller that ignores factors, or code written before 575) | `ErrMismatch field=factors`: never verifies |
| nothing | `otp` (Host's policy requires it; Atta issued without it) | `ErrMismatch field=factors`: a downgrade by the issuer is refused |
| `otp` | `otp` with a `Check` | verifies only if the receipt carries an `otp` proof and `Check` returns nil, else `ErrMalformed` (proof missing) or `ErrFactor` |
| `otp` | `otp` with a nil `Check` | `ErrInvalidCall argument=want.Factors`, before the receipt is read |

A verifier built before 575 refuses a factor receipt as `ErrMalformed part=receipt reason=Unknown member`
(the v1 reader checks the receipt's own members first, and a factor receipt carries a receipt-level
`factors`; review D-9), so an old Host fails closed too. Host decides which
factors a capability needs from its own table, never from the statement or from Atta (security review
G7): that is what makes the third row hold.

### Wire format

**Statement** (signed). An optional member `factors`: an array of 1 to 4 factor types, each from a
closed list, sorted by byte order, no repeats. The closed list of this round is one value, **`otp`**: a
one-time code checked by the calling system, whatever the channel (email, WhatsApp, SMS); the channel is
the caller's policy, not part of what the person signs. A later factor is a new value, as a later
algorithm is. The member is present exactly when the suite is the new **`webauthn-es256+factors`**:

```json
{"argsHash":"<b64url>","capability":"crm.contacts.update","deployment":"mejia-prod",
 "evidenceHash":"<b64url>","expiresAt":1764700000,"factors":["otp"],"host":"host_01",
 "issuedAt":1764699880,"jobVersion":"7","nonce":"<b64url>","proposal":"p_123",
 "suite":"webauthn-es256+factors","type":"g3deon.approvals.approval"}
```

`factors` sorts between `expiresAt` and `host`. The challenge is computed as before,
`SHA-256("g3deon.approvals.v1.approval\x00" || Bytes)`: the bytes differ from every v1 statement (the
member and the suite), so no tag changes. **A v1 statement's bytes do not change**: no `factors`
member, suite `webauthn-es256`; the three statement vectors stay byte for byte.

Why a new suite as well as the member: the suite names the whole proof a receipt carries (an assertion
plus factor proofs), so a reader that looks only at the suite (a log line, a display, an older twin)
cannot take a factor receipt for a plain one; it is also where the base design reserved the change.
The two are tied both ways so each meaning has one encoding: suite `webauthn-es256` with `factors`, or
the factor suite without it, is refused.

**Receipt**. The reserved member `factors`, present exactly when the statement has `factors`: an array
of 1 to 4 objects `{"proof":"<b64url, 1 to 1024 bytes>","type":"otp"}`, with exactly those two members,
in the statement's order, one per required type:

```json
{"factors":[{"proof":"<b64url>","type":"otp"}],"keyId":"k_9f2c","statement":{...},
 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"}}
```

The proofs are outside the passkey's signature: they are produced by the calling system after it
checks the code, possibly after the person signed. What binds a proof to this approval **and to the
person who signed it** is the proof itself, as the caller's `Check` verifies it against the challenge,
the factor type and the key ID it is given (below). The statement does not name an approver (any
`approve` key may approve any action, security review G4), so the system that sends the code cannot
learn from the statement whose phone to use: the mapping from the signing key ID to a person and a
channel is the caller's, and a proof that does not name the signer lets the holder of any one passkey
pass the factor with a code sent to someone else (review D-1). A v1 receipt (no `factors`) parses and
verifies exactly as today.

### API

```go
// SuiteWebAuthnES256Factors is a WebAuthn assertion, ES256 on P-256, over Statement.Challenge, plus a
// proof for each second factor Statement.Factors requires, which the caller checks (Expected.Factors).
const SuiteWebAuthnES256Factors = "webauthn-es256+factors"

// FactorOTP is a one-time code sent to the person by the calling system (by email, WhatsApp or any
// other channel) and checked by it. This package never sends, sees or stores the code.
const FactorOTP = "otp"
```

`Statement` gains, after `JobVersion`:

```go
	// Factors are the second factors this approval requires besides the passkey, sorted, each once,
	// 1 to 4 of the known types (FactorOTP); nil for none. Non-empty only with the suite
	// SuiteWebAuthnES256Factors, and empty only with SuiteWebAuthnES256. They are inside the challenge,
	// so the person's passkey signs that the approval needs them.
	Factors []string
```

`Receipt` gains `Factors []FactorProof`:

```go
// FactorProof is a receipt's proof for one second factor: its type and the bytes the calling system
// produced when it checked the factor. The proof is opaque to this package and is not covered by the
// passkey's signature; the caller's FactorCheck decides what it means.
type FactorProof struct {
	Type  string
	Proof []byte
}
```

`Expected` gains `Factors []FactorCheck`:

```go
	// Factors are the second factors the caller requires for this action, from its own policy for the
	// capability (never from the statement or from Atta), each with the function that checks its
	// proof. The statement must require exactly these types, no more and no fewer (ErrMismatch, field
	// "factors"), so a caller that declares none never accepts a statement that requires one, and a
	// statement that requires none is refused by a caller that declares one. Each type once, each a
	// known type, each with a Check (ErrInvalidCall, argument want.Factors).
	Factors []FactorCheck
```

```go
// FactorCheck is the caller's acknowledgement of one second factor and its check. Verify calls Check
// once, for an approval that passed every other check, with the receipt's proof for Type; nil accepts
// the factor. Any error refuses the approval as ErrFactor (pair "type"); the error itself is not kept,
// so it may hold what a fault must not. Check must verify that the proof is bound to
// FactorInput.Challenge, FactorInput.Type and the person who holds FactorInput.KeyID: the code was
// sent to that person's own channel, and the proof names that person or that key ID (for example a
// MAC or signature by the system that checked the code, over the challenge, the type and the key ID),
// so a proof made for one approval cannot serve another and a proof made for one signer cannot serve
// another. A proof that does not depend on the challenge makes the factor worthless, and a proof that
// does not name the signer lets the holder of any one passkey pass the factor with a code sent to
// someone else. Check should have no effect: replay is refused by the caller's nonce record, as for
// any approval.
type FactorCheck struct {
	Type  string
	Check func(FactorInput) error
}

// FactorInput is what Verify gives a FactorCheck: the factor's type, the receipt's proof for it (a
// copy), the statement's challenge (the WebAuthn challenge the passkey signed over, a copy) and the ID of the key
// that signed it.
type FactorInput struct {
	Type      string
	Proof     []byte
	Challenge []byte
	KeyID     string
}
```

`Approval` gains `Factors []string`, the factor types whose checks passed (the statement's `Factors`, a
copy; nil for a v1 statement).

`Statement.Bytes` (issuer): an unknown suite is `ErrUnsupportedSuite`, as today; `Factors` non-empty with
the plain suite, empty with the factor suite, unsorted, repeated, more than 4 or an unknown type is
`ErrInvalidCall` (`argument=Statement.Factors`).

`ParseReceipt`, the whole order as the code reads it, the new rules among the old ones. The first rule
broken is the reason given, and `ParseReceipt`'s doc says the same:

1. the document, by the strict reader (`part=json`: the reader's own reasons);
2. the receipt's members: an object, no unknown member (the optional `factors` is known), none of
   `keyId`, `statement`, `webauthn` missing (`part=receipt`: `Not an object`, `Unknown member`,
   `Missing member`);
3. `keyId` (`Not a string`, `Invalid key ID`);
4. the statement (`part=statement`), in this order: its members (the same three reasons); then its
   `factors`, when present, an array of 1 to 4 strings, each a known type, sorted, no repeats, else
   `Invalid factors` (so it is judged **before every other statement member's value**); then the text
   members `capability`, `deployment`, `host`, `jobVersion`, `proposal`, `suite`; then, when the suite is
   one of the two known ones, `factors` present with `webauthn-es256` or absent with
   `webauthn-es256+factors` is `Suite and factors disagree` (**after the text members, before
   `type`**); an unknown suite is still left to `Verify` (`ErrUnsupportedSuite`), as today; then `type`;
   then `argsHash`, `evidenceHash`, `nonce`, `issuedAt`, `expiresAt`;
5. `webauthn` (`part=webauthn`);
6. after `webauthn`, the receipt's `factors`, when present: an array of 1 to 4 objects with exactly
   `proof` (canonical base64url, 1 to 1024 bytes) and `type` (a known type), else `part=receipt
   reason=Invalid factors`. A broken assertion is therefore reported even when the receipt's own
   `factors` is also invalid;
7. the receipt's proofs and the statement's types must agree: both absent, or the same types in the
   same order, else `part=receipt reason=Factors disagree`.

How the rules meet, as the code does it (fixed here after the blind round's four ambiguities):

- A proof is judged by the factor rules alone. A proof that is not the canonical spelling of some bytes,
  one of 0 or more than 1024 bytes, and one whose `type` is not text or not a known type are all
  `Invalid factors`, never `Invalid base64url` or `Wrong length`: the factor rule takes precedence over
  the general base64url rule.
- A proof whose type differs from the statement's: an **unknown** type is `Invalid factors` (step 6);
  `Factors disagree` (step 7) is for well-formed proofs that differ from the statement's types, in
  number or in type. With one known type today, only a difference in number can reach step 7; a
  difference in type becomes reachable with the second type.
- An `issuedAt` or `expiresAt` above 2^53-1 cannot appear in a statement the package reads: the strict
  reader refuses the number first (`part=json reason=Number out of range`), so `Time out of range`
  means a negative time.

### Verify

Two additions, placed by section 6: in the comparison, the field `factors` after `evidenceHash` (the
statement's types against the sorted types of `want.Factors`); and, last, step 10: for each type of the
statement, in order, the matching `FactorCheck.Check` is called with the receipt's proof, a copy of the
challenge and the key ID; a non-nil result is `ErrFactor` with `type`. The checks run last so that the
caller's code runs only for an approval that is otherwise valid (signed, matching, in time), never for
a sender's junk. A panic in `Check` is not recovered: it is the caller's code.

### Faults

New **`91919 ErrFactor`**, kind `PermissionDenied`, message "A second factor of the approval is not
proven", pair `type`. It never wraps the caller's error. New `ErrMismatch` field `factors`; new
`ErrMalformed` reasons `Invalid factors`, `Factors disagree`, `Suite and factors disagree`; new
`ErrInvalidCall` arguments `want.Factors` and `Statement.Factors`.

### What stays the caller's job

Sending the code; choosing the channel; generating, storing, expiring and rate-limiting codes;
checking the code the person types; knowing which person and which channel belong to a key ID (the
mapping from `FactorInput.KeyID` to the person whose phone or mailbox gets the code); producing a proof
bound to the challenge, to the factor type and to the signer's key ID, and keeping the key that makes and
checks it; deciding which capabilities need which factors (Host's own table); and, in `Check`, verifying
the proof. The package does not specify any of it.

One rule is not left to taste (security review S2-1). The proofs are not signed and `Verify` keeps no
state, so one assertion may arrive with any number of proofs and `Check` runs for each. A proof must be
unguessable: a MAC or a signature of at least 128 bits, made by the system that checked the code, over the
challenge, the type and the key ID, and only after that system verified the code under its own limit of
attempts per challenge (a few tries, then the code is void). Never the code, and nothing derived from it
without a secret. It is compared in constant time (`hmac.Equal`). `Check` needs no effect when the proof is
such a MAC; a `Check` that itself judges a guessable value must count attempts per challenge and void the
code. Proofs stay 1 to 1024 bytes (ruling 34); there is no minimum length.

### Threat model addition

A row for the base design's table, verbatim:

```markdown
| **G4** A thief of an approver's passkey (a taken-over sync account, a cloned or extracted key) without the person's email or phone | Produce a valid assertion with UV for any statement | Approve an action whose capability requires a second factor | The statement says `factors: ["otp"]` inside the signed challenge, and `Verify` refuses it unless the caller declared the factor and its `Check` accepted a proof bound to that challenge **and to the signer's key ID** (575, review D-1: a proof that does not name the signer lets this thief pass the factor with a code sent to someone else). **Not covered:** the system that sends and checks the code (if Atta is that system, a compromised Atta makes proofs at will, so the factor adds nothing against residual risk 2's attacker); a takeover of the person's email account or phone number; capabilities the caller's table does not mark. The package checks that a proof was accepted, not how |
```

(The security review's G4, "a legitimate approver acting alone", keeps its own meaning there; this row
can take the next free letter when it is merged into the base design.)

### Doc text

`doc.go`, "# The statement", after the receipt example, replace "with every member required and none
unknown (so the "factors" of a future second factor is refused in v1)." with:

```go
// with every member but "factors" required and none unknown.
//
// A second factor (a one-time code sent by email or WhatsApp, say) is the calling system's: this
// package never sends a message, sees a code or defines a proof. What it gives is the place for one.
// A statement that requires second factors has the suite "webauthn-es256+factors" and a member
// "factors", a sorted array of 1 to 4 factor types without repeats (today only "otp"), between
// "expiresAt" and "host"; it is inside the challenge, so the passkey signs the requirement. Its receipt
// has a member "factors": one {"proof":"<b64url, 1 to 1024 bytes>","type":"otp"} per required type,
// in the statement's order. The proofs are not signed by the passkey; the caller's FactorCheck verifies
// each one, and must check that it is bound to the challenge it is given, to the factor's type and
// to the person who holds the signing key (FactorInput.KeyID): a proof that does not name the
// signer lets the holder of any one passkey pass the factor with a code sent to someone else. A
// statement without
// "factors" has the suite "webauthn-es256" and the bytes it had before factors existed.
```

`doc.go`, "# Verify and what the caller records", add a paragraph after the one on Atta's binding:

```go
// Expected.Factors is how a caller declares the second factors it requires for the action, from its
// own policy for the capability, and how it checks each proof. The statement must require exactly
// those types (ErrMismatch, field factors): a caller that declares none never accepts a statement
// that requires one, and an issuer that leaves out a factor the caller requires is refused. Each
// Check runs last, only for an approval that passed every other check, and any error it returns is
// ErrFactor (pair "type"), without the error itself. Check must verify that the proof is bound to
// the challenge, the type and the person who holds the signing key (FactorInput.KeyID): the
// statement names no approver, so a proof that does not name the signer lets the holder of any one
// passkey pass the factor with a code sent to someone else.
```

`receipt.go`, `ParseReceipt`'s doc: "with every member required and unknown members refused (so
"factors", reserved for a second factor, is refused in v1)" becomes "with every member required but
"factors" (present exactly when the statement requires factors: see Statement.Factors) and unknown
members refused".

`statement.go`, `SuiteWebAuthnES256`'s doc: "the only suite of v1" becomes "the suite of a statement
that requires no second factor"; "Any other suite is refused, so a receipt carrying another proof is
never half-checked" stays, with "other than these two".

"# Limits": "Statement factors: 1 to 4 types; a receipt's factor proof 1 to 1024 bytes." "# Faults":
the table gains `91919 ErrFactor  PermissionDenied  A second factor of the approval is not proven
type`, and the closed lists gain the reasons, field and arguments above.

Base design "Second factor (reserved)" is replaced by a pointer to this section; founder item 8 is
marked done; item 18's "the second factor (reserved and refused)" is struck.

### Tests (red first)

- `TestStatement_FactorsBytes`: the factor statement's bytes are exactly the layout above and equal
  `jcs.Canonicalize` of themselves; the v1 statement's bytes are unchanged (the vectors).
- `TestStatement_FactorsRules`: unknown type, `["otp","otp"]`, five types, factors with the plain
  suite, the factor suite with nil and with `[]string{}`: `ErrInvalidCall argument=Statement.Factors`.
- `TestParseReceipt_Factors`: a factor receipt round-trips; `Invalid factors` (statement: `[]`, `1`,
  `["sms"]`, unsorted, repeated; receipt: `[]`, missing `proof`, extra member, empty proof, 1025 bytes,
  padded base64url, unknown type); `Suite and factors disagree` both ways; `Factors disagree`
  (proofs without statement factors, statement factors without proofs, types in another order).
- `TestVerify_FactorRequiredAndIgnoredNeverVerifies`: the second row of the fail-closed table,
  `ErrMismatch field=factors`, with a correct signature.
- `TestVerify_FactorRequiredByTheCallerOnly`: the third row.
- `TestVerify_FactorCheckReceivesTheProofTheChallengeAndTheKey`: the `FactorInput` equals the receipt's
  proof, `Statement.Challenge()` and the key ID; mutating it inside `Check` changes nothing returned.
- `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck` (review D-1): a reference `Check` in the
  test file, an HMAC-SHA-256 over the challenge, the type and the key ID under a test constant key (no
  real secret), accepts the proof made for `k_p1` and refuses the same proof under `k_p2` (`ErrFactor
  type=otp`). It documents the pattern and pins that `KeyID` reaches `Check`.
- `TestVerify_FactorCheckRefusal`: `Check` returning an error whose text holds a code gives `ErrFactor
  type=otp`, and the text appears nowhere in the fault.
- `TestVerify_FactorCheckRunsLast`: `Check` is not called for an unknown key, a bad signature, a
  mismatch or an expired statement (a counter in the test's `Check` stays 0).
- `TestVerify_FactorCallBugs`: nil `Check`, an unknown type, the same type twice: `ErrInvalidCall
  argument=want.Factors`, before the receipt is read.
- `TestVerify_AProofIsNotSignedByThePasskey`: changing the proof's bytes keeps the signature valid and
  reaches `Check` with the new bytes (it is the check that binds it).
- `TestVerify_V1ReceiptsUnchanged`: a v1 receipt verifies with `Expected.Factors` nil, and its
  `Approval.Factors` is nil.

### Tests, fixtures and blind tests that change

- `verify_test.go:526` ("a factors member", `[{"type":"totp"}]`, expected `Unknown member`): now
  `part=receipt reason=Invalid factors`.
- `receipt_test.go:94` (`"factors": []`, expected `Unknown member`): `part=receipt reason=Invalid
  factors`; `receipt_test.go:105` (statement `factors: 1`, expected `Unknown member`): `part=statement
  reason=Invalid factors`.
- `fuzz_test.go:32-34`, the `receiptSeeds` seed `factors: []`: kept, now a refusal seed for `Invalid
  factors`; add a valid factor receipt seed.
- `verify_test.go:517` ("unknown suite" uses `webauthn-es256+totp`): still unsupported; kept.
- `internal/fixture`: a helper `SignFactorReceipt(statement, keyID, key, counter, proofs...)`.
- Blind: `TestBlindParseReceiptRefusals` (`blind_test.go:1149`): the case `{"factors":[]}` expected
  `part=receipt reason=Unknown member`; it becomes `reason=Invalid factors`.
  `TestBlindParseReceiptReasonsClosed` (`:1211`) holds a closed list of reasons; no single-byte mutation
  of its v1 receipt can produce the new reasons, so it is not expected to change, but if it does the
  three reasons are added to its list (the design changed). `TestBlindVerifyUnsupportedSuite` (`:1005`)
  keeps its four suites, none of which is the new one.

## 5. One implementation order, four commits

Each commit is test-first (the red tests of its section, then the code), leaves `go test ./...` and
`go vet` green in `tests/units/approvals` and `tests/bench/approvals` on Go 1.27 default and with
`GOEXPERIMENT=nojsonv2`, updates `doc.go`, the base design's text it touches and the vectors it
changes, and runs every fuzz target it touches for at least 2 minutes (durations in the handoff).

1. **561** `feat(approvals): refuse a key holding both approve and admin (DEVOPS-561)`. Rename
   `k_both` → `k_a4`; the body rule `Approve and admin` and the successor rule `Uses changed`;
   `Change.UsesChanged` and `UsesChange` removed; vectors regenerated (manifests only).
2. **562** `feat(approvals): signed manifest issue time and MaxManifestAge (DEVOPS-562)`. The body
   member, the setting, `Manifest.IssuedAt`, `CheckFresh`, `Change` times, `ErrManifestStale` (new code in
   `approvals/internal/codes/codes.go`, pairs in the comment of `approvals/faults.go`), step 2 of
   `Verify` (inserted before today's step 2); the M-3 threat row, residual risks 4, 8, 9 and 11;
   requirement 9 of the procedure; vectors regenerated (manifests, plus the refresh).
3. **564** `feat(approvals): signature before the statement comparison, evidence bytes, canonical arguments (DEVOPS-564)`.
   The reorder (M-1), `Expected.Evidence` and `Approval.Args` (M-2), the counter texts (M-4);
   `FuzzVerifyUnsigned`. No vector changes.
4. **575** `feat(approvals): second-factor extension point (DEVOPS-575)`. Constants, `Statement.Factors`,
   receipt `factors`, `Expected.Factors`, the comparison field and step 10, `ErrFactor` (new code in
   `approvals/internal/codes/codes.go`, pairs in the comment of `approvals/faults.go`), the G-row;
   one statement vector added.

The faults table of `docs/ERRORS.md` is not edited on this branch: section 8 is the paste for the
handoff, as before.

## 6. `Verify`, the whole order after the round

| # | Check | Fault | Commit |
|---|---|---|---|
| 1 | `v`, `trust` (this verifier's), `now`, `want` complete: Host, Proposal, Capability, JobVersion, `Evidence` non-nil, binding all or none, `Factors` well-formed | `ErrInvalidCall` | 564 (`Evidence`), 575 (`Factors`) |
| 2 | the trust head's age | `ErrManifestStale` | 562 |
| 3 | `want.Args` acceptable | `ErrInvalidArgs` | |
| 4 | the receipt parses | `ErrMalformed` | 575 (factor rules) |
| 5 | the suite is one of two | `ErrUnsupportedSuite` | 575 (second suite) |
| 6 | the key: listed, active, `approve` | `ErrUnknownKey`, `ErrKeyRevoked`, `ErrKeyNotAllowed` | 564 (moved up) |
| 7 | the assertion | `ErrAssertion`, `ErrSignature` | 564 (moved up) |
| 8 | the statement against `want`: deployment, host, proposal, capability, jobVersion, argsHash, evidenceHash, factors, nonce, issuedAt, expiresAt | `ErrMismatch` | 564 (moved down), 575 (`factors`) |
| 9 | the time: lifetime positive, not yet valid, expired, TTL | `ErrMalformed`, `ErrNotYetValid`, `ErrExpired`, `ErrTTLTooLong` | 564 (moved down) |
| 10 | each factor's `Check` | `ErrFactor` | 575 |
| 11 | the `Approval` (with `Args`, `Factors`) | | 564, 575 |

`doc.go`'s "Verify returns an Approval or the first failure of its nine checks" becomes "of its eleven
checks".

## 7. Vectors (`tests/units/approvals/testdata/vectors.json`)

Regenerated with `go test -run TestVectors -update` in the commits that change them (each commit's
tests must pass, so the file changes in commits 1, 2 and 4); `g3deon/pkgs-ts` syncs once, from the
file at the end of the round, against this table:

| Section | Change | Commit |
|---|---|---|
| `args`, `evidence`, `refused` | none | |
| `statements` | the three v1 vectors unchanged, byte for byte; one added: the base statement with `factors: ["otp"]` and suite `webauthn-es256+factors`. `statementVector` gains `Factors []string json:"factors,omitempty"`, so the three old entries serialize as before | 4 |
| `manifests` | both bodies regenerated: `k_both` becomes `k_a4` with `["admin"]` (commit 1), and every body gains `"issuedAt":1764613480` (commit 2); a third added: a no-change refresh of version 2 (version 3, same keys and threshold, `previous` version 2's digest, `issuedAt` 1764613480 + 20 days = 1766341480) | 1, 2 |
| `description` | names the factor statement and the refresh | 2, 4 |

`TestVectors_AreIndependentlyConsistent` gains: every manifest body has `issuedAt` and passes
`ReviewGenesis` or `Review` against the previous one; the factor statement's `bytes` parse back to its
fields and its challenge is recomputed. What the TypeScript twin must add, besides the new vectors: the
body rules `Approve and admin`, `Uses changed` (a listed key's uses never change) and `Invalid issue
time` if it reads bodies (the administrators' tool does); the statement's `factors` member and suite coupling in its statement builder, with the refusals of
`Statement.Bytes`; and, in the app, refusing a ceremony for a factor statement until the code has been
checked (the app is where the person types it).

## 8. `docs/ERRORS.md`, the 919 section after the round (paste for the handoff)

```markdown
### 919 approvals

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91901` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`json`, `receipt`, `statement`, `webauthn`), `reason` (a closed list, see `approvals/doc.go` and `jcs/doc.go`: `Noncharacter` among the reader's, `Zero hash` for an `argsHash` or `evidenceHash` of 32 zero bytes, and `Invalid factors`, `Factors disagree`, `Suite and factors disagree` for a second factor's members); never a piece of the input |
| `91902` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91903` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` (`deployment`, `host`, `proposal`, `capability`, `jobVersion`, `argsHash`, `evidenceHash`, `factors`, `nonce`, `issuedAt`, `expiresAt`; the last three only when the caller set them in `Expected`); only for a receipt whose signature has verified |
| `91904` | `ErrExpired` | `PermissionDenied` | The approval has expired | |
| `91905` | `ErrNotYetValid` | `PermissionDenied` | The approval is not valid yet | |
| `91906` | `ErrTTLTooLong` | `PermissionDenied` | The approval's lifetime is too long | (none: the maximum is a setting, and a setting's value never goes in a fault) |
| `91907` | `ErrUnknownKey` | `PermissionDenied` | The approval key is not trusted | (none: the key ID of a receipt for an unknown key is the sender's text, never one the manifest published) |
| `91908` | `ErrKeyRevoked` | `PermissionDenied` | The approval key is revoked | `keyId` |
| `91909` | `ErrKeyNotAllowed` | `PermissionDenied` | The key may not sign this | `keyId`, `use` |
| `91910` | `ErrAssertion` | `PermissionDenied` | The passkey assertion is invalid | `check` (`clientData`, `type`, `challenge`, `origin`, `topOrigin`, `crossOrigin`, `authenticatorData`, `rpIdHash`, `userPresent`, `userVerified`, `attestedData`, `backupState`, `extensions`) |
| `91911` | `ErrSignature` | `PermissionDenied` | The approval signature is invalid | `keyId` (from `Verify`; `webauthn` alone does not know it) |
| `91912` | `ErrReplay` | `PermissionDenied` | The approval was already used | none; never returned by this package: the caller's record of consumed nonces returns it |
| `91913` | `ErrCounter` | `PermissionDenied` | The passkey's signature counter did not increase | |
| `91914` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason` (a closed list, see `approvals/doc.go`; `Approve and admin`, `Uses changed` and `Invalid issue time` are the newest), `version` (when read: never for the envelope's reasons, `Genesis digest mismatch` or a refusal of `Next`'s signatures, which come before the body is read) |
| `91915` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting` (`Deployment`, `RPID`, `Origins`, `GenesisDigest`, `MaxTTL`, `ClockSkew`, `MaxManifestAge`), `reason` (`Required`, `Invalid`, `Not a lowercase DNS name`, `Single label`, `Too many`, `Invalid origin`, `Negative`, `Below the minimum`, `Above the maximum`); never the value |
| `91916` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` (among them `want.Evidence`, `want.Factors`, `want.Nonce`, `want.IssuedAt` and `want.ExpiresAt` for a binding with some of the three set, `Statement.ArgsHash`, `Statement.EvidenceHash`, `Statement.Factors`, `trust` and `m` for a manifest opened by a verifier of another genesis); `reason` (`Array target`, `Map key not a string`, `Map key decoder`, `Promoted decoder`, `Inexact number target`, `String option target`, `Number target`, `Tag name`, `Tag option`, `Streaming decoder`, `Unexported embed tag`, `Unexported embed pointer`, `Decoder panic`) from `jcs.Decode` for a target it cannot read faithfully |
| `91917` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not acceptable JSON | `reason` (the strict reader's list, see `jcs/doc.go`; `Null` from `ArgsHash`, `jcs.CanonicalizeArgs` and `jcs.Decode`; `Not decodable` and `Name not exact` from `jcs.Decode`) |
| `91918` | `ErrManifestStale` | `FailedPrecondition` | The trusted key manifest is too old or dated in the future | `reason` (`Too old`, `Issued in the future`), `version` (the head's); never the setting or the age |
| `91919` | `ErrFactor` | `PermissionDenied` | A second factor of the approval is not proven | `type` (`otp`); never the caller's error, a proof or a code |

No pair holds a signature, a public key, a challenge, a nonce, arguments, evidence, a factor's proof
or a setting's value; a key ID is named only when the manifest lists it (never for `ErrUnknownKey`).
`jcs` returns `91901` (`part=json`) and `91917`; `webauthn` returns `91910`, `91911` and `91916`;
`fault.Is` matches either package's name for a code. `91903` to `91909`, `91911`, `91913` and `91919`
reach a client as `PermissionDenied`; the app decides what to show. `91918` is the deployment's state,
not the sender's: Host alerts its operators on it (it is also what `Verifier.CheckFresh` returns ahead
of time) and tells the person that approvals are paused.
```

## 9. Fuzz targets

| Target | Change |
|---|---|
| `FuzzManifest` | seeds: a body with a dual-use key (active and revoked), a body without `issuedAt`, with `issuedAt` negative, a string, 2^53-1 |
| `FuzzManifestReview` | the same seeds plus a no-change refresh, a successor dated earlier and a key whose uses change (`Uses changed`); the property is unchanged (Review and Next agree) and gains: an accepted body's `Change.ToIssuedAt` equals `Next`'s `IssuedAt()` |
| `FuzzVerify` | the world's manifest carries `issuedAt` (fixture); seeds add a valid factor receipt (verified with a `Check` that accepts one fixed proof), so a mutation that still verifies must also keep that proof |
| `FuzzVerifyFields` | its property holds unchanged after the reorder (D-2); selector 6 on `want` sets `Evidence`, seeded with the evidence bytes; a new selector 11 `factors`: on the statement side the fuzzer's string becomes the `factors` array (with the matching suite), on the `want` side the declared types; refused exactly when the two differ (`ErrMismatch field=factors`), or `ErrMalformed`/`ErrInvalidCall` for an invalid list |
| `FuzzVerifyUnsigned` | new (M-1, review D-10): for a receipt whose assertion is not valid, the identical fault for the fuzzer's `want` and the world's, at two values of `now`; never a comparison, time, `Lifetime not positive` or factor fault; seeds reach `ErrAssertion` and `ErrSignature` |
| `FuzzParseReceipt` | seeds: a factor receipt, and one per new reason |
| `FuzzParse`, `FuzzCanonicalize`, `FuzzDecodeAgreement`, `FuzzCompareUTF16`, `FuzzDecodeExactNames`, `FuzzClientData`, `FuzzAuthenticatorData` | none |

## 10. Open for the founder

Each is built on its default until the founder rules. Numbered after the base design's 25.

**Ruled 2026-12-05** (the lead engineer, on the founder's delegation): every item below on its default,
item 31 on its recommendation; see the handoff, "Rulings on every open item".

26. **Administrators re-sign at least once per window** (562). Default: a refresh (no change but
    version, `previous` and `issuedAt`) every 20 days for the 30-day default, by the successor
    procedure, never signed in advance and never dated in the future; Host alerts before staleness
    (`CheckFresh` with `now` plus the lead, a week for the default). Without it, an unchanged deployment
    refuses every approval after 30 days. **Losing the threshold of live administrator keys now stops
    every approval within `MaxManifestAge`** (it used to freeze the key set and let approvals go on):
    only a new genesis, reinstalled on every Host, recovers, so keep at least threshold + 1 active
    administrators (residual risk 11). A duty on people, not code.
27. **The range of `MaxManifestAge`** (562). Default: 30 days, from 1 day to 90 days.
28. **Issue times may go backwards across versions** (562). Default: not enforced (both directions fail
    closed, and enforcing would make a mis-dated body permanent). Alternative: a body rule `Issue time
    went back`.
29. **A manifest's future issue time is judged with `ClockSkew`** (562). Default: the approvals' skew
    (30 s, at most 2 min); a tool clock further ahead pauses approvals until Host's clock catches up.
    Alternative: a setting of its own.
30. **Open for the founder: a key's uses are fixed for its life** (561, review D-3). Default: fixed; a
    successor that changes the uses of a key it lists, active or revoked, is refused (`Uses changed`),
    so a promotion or a demotion is a new key with its fingerprint confirmed. Alternative: **allowed**
    (approve → admin by losing approve, each manifest still one use per key), which needs
    `Change.UsesChanged` back and opens two windows: the promoted key approves on a Host whose head is
    still the older version while the same credential co-signs successors of the newer one as an
    administrator, up to `MaxManifestAge`; and the demoted key keeps its power to sign forks of any older
    head in which it was an administrator (residual risk 9).
31. **Who delivers manifests to Host, and where Host takes its time from** (562, M-3, review D-4). The
    age limit bounds a withheld revocation to `MaxManifestAge`; within it the deliverer decides, and the
    bound itself holds only on an honest Host clock. Recommendation: Host pulls manifests from a store
    that Atta does not control (or from two sources), takes its time from an authenticated source and
    refuses to run while its clock is behind the highest time it has seen, and the administrators
    confirm the new head's digest with each Host's operator. No code.
32. **`Expected.Evidence` bytes instead of `Expected.EvidenceHash`** (564, M-2a; public API). Default:
    bytes. Alternative: keep the hash and document the copy hazard (text in section 3).
33. **`Approval.Args`, the canonical arguments** (564, M-2b; public API, additive). Default: added.
34. **The factor list and naming** (575). Default: one type, `otp`, with no channel in the name; a new
    suite `webauthn-es256+factors` tied to the member; at most 4 factors; proofs of 1 to 1024 bytes.
35. **The proof is opaque and checked by the caller's function inside `Verify`** (575). Default: as
    designed; `ErrFactor` keeps nothing of the caller's error. Alternative: `Verify` returns the proofs
    and the caller checks them after, which is not fail-closed (a caller can skip it), so not
    recommended.

Decided here, not open: 561 applies to revoked keys (section 1); a key's uses are fixed for life unless
the founder rules otherwise (item 30); M-1 is solved by the order, not by an
opaque refusal (section 3); a no-change successor is legal (section 2); freshness is never checked in
`Next` or `OpenGenesis` (the ticket's constraint).

## 11. Contradictions with the tickets found in the code and docs

- **Manifests "have no expiry"**: `approvals/doc.go` ("Manifests have no expiry.") and the base
  design's residual risk 9 say so; 562 replaces both (section 2).
- **The test world holds a dual-use key**: `world_test.go`'s genesis lists `k_both` with both uses,
  `TestVerify_Key` and `TestBlindManifestGenesisRefusals` assert that such a key approves, and the
  committed manifest vectors (so the TypeScript twin's) contain it. 561 makes all of them refusals
  (section 1).
- **The founder's ruling names `Review`, `Next` and `OpenGenesis`**, not `ReviewGenesis`; the rule
  lives in `readBody`, which all four share, so `ReviewGenesis` refuses too, which the genesis
  ceremony needs.
- **M-3's threat row** still promises that a stale or rolled-back manifest is not accepted; rewritten
  (section 2), with the caveat that a rollback within the window is still accepted.
- **"Decided once, regenerated once"**: the vectors cannot change only once across four commits that
  each pass their tests (561 and 562 both change the manifest bodies). The design fixes their final
  shape once and the twin syncs once (section 7); if the lead wants a single regeneration, 561 and 562
  must land as one commit.
- **Minor, outside the tickets**: `approvals/faults.go`'s comment says `ErrInvalidCall` has the pair
  "argument", while `doc.go` and the ERRORS paste give it "argument, reason" (`jcs.Decode` adds
  `reason`). Worth aligning in commit 3, which touches `ErrInvalidCall`'s arguments anyway.
- **`-race` cannot run on this Windows machine** (no C compiler; below). `CLAUDE.md` requires it; the
  coordinator or CI (Linux) runs it for the four commits.

## 12. Preflight record (2026-12-04)

- `feat/approvals` fast-forwarded from `084a62f` to `2a57ce5` ("docs(approvals): the founder's
  decisions of 2026-12-04"); the checkout was clean before and after.
- `core.autocrlf`: local `false` (already), global unset, system `true`; set to `false` in the
  checkout's local config; no tracked file shows as modified afterwards; no `.gitattributes` added.
- `go test -race -count=1 ./...` in `tests/units/approvals` (Go 1.27.4, `GOTOOLCHAIN=local`): fails at
  once, "go: -race requires cgo; enable cgo by setting CGO_ENABLED=1"; with `CGO_ENABLED=1`: "cgo: C
  compiler "gcc" not found: exec: "gcc": executable file not found in %PATH%". There is no C compiler on
  the machine.
- `go test -count=1 ./...` in the same module: all five packages pass (`approvals`, `internal/authn`,
  `internal/fixture`, `jcs`, `webauthn`).
