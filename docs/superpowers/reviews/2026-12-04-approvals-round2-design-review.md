# approvals, round 2: independent review of the design addendum

Date: 2026-12-04. Reviewer: Claude Opus 5.5, as the design review sub-agent. Did not write the design.
Branch `feat/approvals`, head `92bfbd8`. Under review:
`docs/superpowers/specs/2026-12-04-approvals-round2-design.md` (the "addendum"), for DEVOPS-561, 562, 564
and 575. Read against: the base design `docs/superpowers/specs/2026-12-02-approvals-design.md`, the
security review `docs/superpowers/reviews/2026-12-04-approvals-security-review.md`, the handoff
`docs/superpowers/handoff/approvals.md` (founder decisions of 2026-12-04), the code in `approvals/` and
the tests in `tests/units/approvals`.

This file is the review's only write. No spec, code, test or other document was changed. Every
experiment ran in a scratch copy of `approvals/`, `fault/`, `tests/units/approvals` and
`tests/bench/approvals` outside the repository (Go 1.27.4, `GOTOOLCHAIN=local`, no `-race`: there is no
C compiler on this machine), and the scratch copy was deleted afterwards.

## Verdict

**Approve with required changes.**

The four tickets are designed together in the right way. Three claims I could test held exactly:

- the 561 fixture list is complete;
- the 562 time-window fixture list is complete, and no blind test moves;
- the M-1 reorder removes the field oracle.

The 575 extension point is fail-closed in every row I walked, and v1 statement bytes do not change.

One Blocker and four Important findings must be fixed in the spec before implementation starts:

- **D-1 (Blocker):** the `FactorCheck` contract binds a proof to the challenge but not to the person who
  signed. A thief of one approver's passkey can therefore pass the OTP with a code sent to any other
  person. That defeats the threat row the addendum adds for 575.
- **D-2 (Important):** after the M-1 reorder, `Statement.Challenge` refuses a statement whose lifetime
  is not positive before step 9 can judge it. Verify then returns `Wrong type`, and the
  `FuzzVerifyFields` property the addendum says "holds unchanged" fails.
- **D-3 (Important):** the default of item 30 (a key's use may switch across versions) lets one
  credential be an approver and an administrator at once, which is what decision 25 forbids.
- **D-4 (Important):** the rewritten M-3 row and the procedure leave out two ways to defeat the age
  limit: Host's clock, and successors signed ahead of time with future issue times.
- **D-5 (Important):** the age limit changes what losing the threshold costs. Today it blocks
  changes; after round 2 it also stops every approval within `MaxManifestAge`. The design does not
  say so.

## Experiments

Each experiment is a prototype of the addendum's change in the scratch copy, followed by a run of the
whole unit module (blind tests included) and the bench module.

| # | Prototype | Result |
|---|---|---|
| E1 | 561: in `readKeys`, `admin && approve` refused after `readUses` | Before the world's fixture changes, almost every test fails (the world's genesis holds `k_both`). After `k_both` becomes admin-only, the failures are exactly the ones the addendum lists: `TestBlindManifestGenesisRefusals`, `TestBlindManifestNext`, `TestVectors`, `TestNext_Valid` (the subtest at `manifest_test.go:516`), `TestReview_DescribesTheChange`, `TestReview_AKeyGainingOnlyApproveIsAUsesChange`, `TestReview_ChangeCases` (the `k_both2` and `k_both` cases), `TestVerify_Key` (the subtest "a key with both uses"), `TestReview_AcceptsWhatNextAccepts` ("an approver who becomes an admin"). The bench gives no key both uses (`approvals_bench_test.go:95` uses `"approve"` only) |
| E2 | 562: every manifest treated as issued at 1764613480 (the addendum's `ManifestIssuedAt`), with `Verify` refusing outside `[issuedAt − ClockSkew, issuedAt + 30 days)` before the arguments are read | Exactly two failures, the two the addendum lists: `TestVerify_Mismatch/times_left_unset_are_not_compared` (`verify_test.go:197`) and `.../a_receipt_shifted_30_days...` (`:210`). Every blind test, `Example`, every fuzz seed and the bench pass, so the claims about blind `now` values and about `example_test.go` hold |
| E3 | M-1: `verify.go` steps 7 and 8 (key, assertion) moved before step 5 (comparison), nothing else changed | Four failures. Two are listed (`TestVerify_OrderOfChecks`, and `TestBlindVerifyCheckOrder` case "time before key"). Two are **not** listed: `TestVerify_Time` "expiresAt equal to/before issuedAt is malformed whatever the clock says" now gives `ErrMalformed part=statement reason=Wrong type` instead of `Lifetime not positive`, and `FuzzVerifyFields/seed#48` (the audit's issuedAt shifted 30 days) gives `Wrong type` instead of `ErrMismatch field=issuedAt` (D-2) |
| E4 | E3, plus the challenge computed without the lifetime rule (the fix of D-2) | Only the two listed tests fail |
| E5 | M-1 oracle test: three unsigned receipts (a junk assertion under `k_p1`, a bad signature under `k_p1`, `k_nobody`) against six `want` variants (right, other host, proposal, args, evidence, jobVersion), each at two values of `now` | On today's code, 31 of the 33 non-first faults differ from the first, which is the M-1 oracle. On E4, every fault is identical within a receipt: `ErrAssertion check=clientData`, `ErrAssertion check=rpIdHash`, `ErrUnknownKey` |
| E6 | `Approval.Args`: `jcs.CanonicalizeArgs` of arguments with whitespace, reordered members, escapes, `\/`, an astral character, nested objects and arrays, then `jcs.Decode` of the original and of the canonical bytes into one struct | Same hash and identical decoded values. `CanonicalizeArgs` returns a fresh slice (`canonical.go:37`, `make`), and `Decode` already decodes `root.Canonical()` (`decode.go:188`), so decoding the canonical bytes is idempotent by construction |
| E7 | 561 plus use switching, on the E1 world: (a) a no-change successor; (b) `k_p1` switched from `approve` to `admin` in v2; (c) `k_a1` switched from `admin` to `approve` in v2 | (a) accepted. (b) `k_p1`'s receipt verifies with v1 as trust, and `k_p1` co-signs v3 on v2 as an administrator. (c) `k_a1` and `k_a2` sign a fork of v1 that adds an admin key, and `Next` on v1 accepts it (D-3) |

## Findings

### D-1. Blocker. A factor proof is bound to the approval but not to the person who signed it (575)

**Evidence.** Three passages say what binds a proof:

- the `FactorCheck` doc (addendum section 4, "API"): "Check must verify that the proof is bound to
  FactorInput.Challenge (for example a MAC or signature by the system that checked the code, over the
  challenge and the type)";
- the new threat row: "a proof bound to that challenge";
- `doc.go`: "must check that it is bound to the challenge it is given".

None of them binds the proof to the person whose passkey signed. The statement does not name an
approver, because any `approve` key may approve any action (security review G4). So the system that
sends the code cannot know from the statement whose phone to use. In practice it sends the code to
whoever is using the app for that challenge.

**Attack** (the actor of the addendum's own new row: a thief of approver A's passkey, without A's
phone):

1. The thief is, or controls, any account that can receive a code (approver B, or any app user if the
   calling system lets the app user receive one).
2. The thief requests the code for challenge C and receives it on B's channel.
3. The calling system mints `proof = MAC(C, "otp")`.
4. The thief signs C with A's passkey and submits a receipt with `keyId = k_A` and that proof.
5. Every check passes. `FactorInput.KeyID` is given to `Check`, but nothing tells the implementer to use
   it.

The factor adds nothing against the row's actor, which is the only actor it exists for.

**Required change in the spec.**

- `FactorCheck`'s doc says that Check must verify the proof is bound to `FactorInput.Challenge`,
  `FactorInput.Type` **and the person who holds `FactorInput.KeyID`**: the code was sent to that
  person's own channel, and the proof names that person or that key ID. Add: "a proof that does not name
  the signer lets the holder of any one passkey pass the factor with a code sent to someone else".
- The same words go in `doc.go` ("# The statement" and "# Verify and what the caller records"), in
  "What stays the caller's job" (the mapping from key ID to person and channel is the caller's), and in
  the defense cell of the new G-row ("a proof bound to that challenge **and to the signer's key ID**").
- Add a test, `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck`. A reference `Check` (HMAC
  over challenge, type and key ID, in the test file) accepts the proof for `k_p1` and refuses the same
  proof under `k_p2`. It documents the pattern and pins that `KeyID` reaches `Check`.
- Keep `FactorInput` as designed (question 5).

### D-2. Important. After the reorder, step 7 judges the lifetime before step 9 can (564 M-1)

**Evidence.** E3. `verify.go:182-186` computes the challenge with `s.Challenge()`, which calls
`Bytes()` and so `validate()`, and `validate` refuses `!ExpiresAt.After(IssuedAt)`
(`statement.go:159-161`). Today that line is unreachable for such a statement, because step 6 returns
`Lifetime not positive` first. After the reorder it is reached, and `Verify` returns its "unreachable"
fallback, `ErrMalformed part=statement reason=Wrong type`. That reason is false.

As a result:

- step 9's first check ("expiresAt after issuedAt (else ErrMalformed)") can never fire;
- `TestVerify_Time`'s two lifetime subtests fail;
- the addendum's statement that `FuzzVerifyFields`' property "holds unchanged" is wrong: seed #48
  fails (E3).

**Required change in the spec.** Say that step 7 computes the challenge of the parsed statement without
the lifetime rule. For example, split `Bytes` into `validate` and an unexported writer, and give
`Verify` an unexported `challenge()` that skips only the lifetime check. This is safe because
`ParseReceipt` already enforces every other rule `validate` applies: text, non-zero hashes, nonce
length, non-negative times, and the suite at step 5. With that change, E4 shows that only the two listed
tests change. Add `TestVerify_Time`'s lifetime subtests to the "must still pass unchanged" list, and add
`Lifetime not positive` to `FuzzVerifyUnsigned`'s forbidden faults (D-10).

The other way out would be to move the lifetime check into `ParseReceipt`. Do not take it: it changes
`TestParseReceipt_LeavesSuiteAndLifetimeToVerify` and the vectors' contract for the twin.

### D-3. Important. Switching a key's use across versions is a dual-use key in time (561, item 30)

**Evidence.** E7. The founder's ruling is "a passkey used every day for approvals should not also sign a
manifest" (handoff item 25). Under the addendum's default for item 30, that still happens in three ways:

- **Promotion (`approve` → `admin` in v2).** A Host whose head is still v1 (delivery is slow, or a
  revocation is withheld, which D-4 bounds only by `MaxManifestAge`) accepts the key's approvals, while
  the same credential already co-signs successors of v2 as an administrator. For up to the age window,
  one credential holds both uses. Worse, the credential that now signs manifests is the one that went
  through every daily approval ceremony, with all the exposure the ruling was about.
- **Demotion (`admin` → `approve` in v2).** The key keeps its admin power over every older head, because
  signers come from the head being extended (`manifest.go:281-287`, residual risk 9). So an everyday
  approval credential stays a manifest signer for any fork of v1. E7(c): `k_a1` and `k_a2` sign a fork
  of v1 that adds an admin key, and `Next(v1)` accepts it.
- The rule in `readKeys` is complete within one manifest. "Duplicate public key"
  (`manifest.go:470`) and "keys are never removed" (`manifest.go:263-267`) mean one credential can never
  be listed under two IDs, so the only bypass is across versions.

The stricter option costs one new enrollment per promotion, with its fingerprint confirmed. The
procedure of item 24 already requires that confirmation for every added key.

**Required change in the spec.**

- Make the stricter reading the default of item 30. `successor` refuses a change of `uses` on a listed
  key, revoked or not. I recommend a reason of its own, `Uses changed`, after `Key changed` in the
  closed list, so that an administrator who reads a refusal knows which rule broke.
- Keep "allowed" as the founder's alternative.
- Consequences to write down:
  - `Change.UsesChanged` and `UsesChange` are removed. The package is untagged, so the API can still
    change.
  - `TestReview_AKeySwitchingUsesIsAUsesChange` becomes `TestNext_RefusesAUsesChange`, in both
    directions, from `Next` and `Review`.
  - `TestNext_AnApproverBecomesAnAdminByLosingApprove` becomes "an approver is promoted by adding a new
    admin key".
  - The `FuzzManifestReview` seed at `fuzz_test.go:182` refuses for the new reason.
  - The `blind_test.go:1749-1756` change becomes "the promoted key is a new key".
  - The `doc.go` uses sentence says "fixed for the key's life".
  - Section 1's paragraph on the equivalent mutant in `review.go` goes away with the code.
- If the founder keeps "allowed", the spec must at least state the two windows above in the threat
  model (the promoted key approves on lagging Hosts, and the demoted key keeps signing forks of older
  heads). Today it presents the switch as harmless.

### D-4. Important. The M-3 row and the procedure miss two ways around the age limit (562)

**Evidence.**

1. **Host's clock is part of the bound.** `now` is "the verifier's own clock" (`doc.go:72`).
   - A Host whose clock is held back keeps a stale head fresh with no limit. That can be an
     unauthenticated NTP that an attacker spoofs, a restored VM snapshot whose clock is not resynced
     (G5), or an operator.
   - The row says withholding "ends in a refusal and an alert, never in trust for ever". That is true
     only while Host's clock is honest.
   - Residual risk 8 covers a clock stepping back for nonces, not for the manifest head.
2. **Successors signed ahead of time.** `Next` takes no clock and accepts any `issuedAt` (by design,
   and rightly). So nothing in the package stops administrators from signing, in one ceremony, a chain
   v6..v17 of refreshes dated one month apart. It is the obvious shortcut for a team tired of monthly
   ceremonies.
   - Whoever holds that chain delivers one link per month. Host trusts the v6 key set for a year, and a
     revocation in a real v7 can be withheld for that year: the deliverer sends the pre-signed v7' to
     v17' instead, which are valid successors of v6.
   - The addendum's only defense is step 3 of the procedure ("ToIssuedAt is the present time by the
     administrator's own clock"). The row does not name the bypass, and the tool is not told to refuse.
   - The same holds for a fork signed by since-revoked administrators. The row mentions those forks but
     not that they can carry any `issuedAt`.

**Required change in the spec.**

- The M-3 row's "What the age limit does not buy" adds two sentences:
  - "The age is measured by Host's own clock: a clock held or set back keeps a stale head trusted
    (residual risk 8 applies to the head too; Host takes its time from an authenticated source and
    refuses to run while its clock is behind the highest issuedAt or statement time it has seen)."
  - "A successor signed ahead of time with a future issuedAt is trusted when its time comes: the age
    limit holds only if every body is signed when it is dated (procedure requirement 9)."
- Requirement 9 of the procedure adds: "Never sign a body dated in the future, and never sign refreshes
  in advance: the administrators' tool refuses to build or show for signing a body whose issuedAt is
  more than a few minutes from the device's clock."
- Residual risk 8 names the manifest head.

### D-5. Important. Losing the threshold now stops approvals within `MaxManifestAge`; not stated (562)

**Evidence.** Today, losing the threshold of live admin keys freezes the key set, and approvals go on.
After 562 a refresh needs the threshold (`checkSigners`, `manifest.go:293`). So the same loss ends every
approval within at most 30 days, and only a new genesis, reinstalled on every Host, recovers. That is a
real change to the availability model. The founder rules on items 26 and 27 without being told it.

**Required change in the spec.**

- Residual risk 9, or a new residual risk: "Since round 2, losing the threshold of live administrator
  keys stops every approval within `MaxManifestAge`; keep at least threshold + 1 active administrators
  (as `Change.ToActiveAdmins` advises), and treat an administrator's lost passkey as urgent: revoke and
  replace it in the next refresh."
- Item 26's text mentions it.

### D-6. Minor. The early warning does not fit the minimum age (562)

`CheckFresh(trust, now.Add(7*24*time.Hour))` fails all the time when `MaxManifestAge` is 7 days or
less, and the range allows 1 day. `CheckFresh` also has no stated behavior for `v == nil`.

Change: say that the lead is a fraction of the setting (for example a quarter of `MaxManifestAge`, or 7
days, whichever is smaller), and that `v == nil` is `ErrInvalidCall argument=v`, as in `Verify`. Add
both to `TestCheckFresh`.

### D-7. Minor. The kind of `ErrManifestStale` (562)

`docs/ERRORS.md` defines `FailedPrecondition` as `Expected: yes`, meaning the caller caused the
failure. `httpserver` sends the code, message and fields of an expected fault to the client
(`httpserver/answer.go:89-93`, status 422). A stale head is not the sender's doing, and the addendum's
own words describe `Unavailable` (503, not expected): "it is the verifier's state that is out of date",
"approvals are paused". `Unavailable` also keeps the code out of client answers by default.

Change: choose `Unavailable`, or keep `FailedPrecondition` and justify it against the `Expected` column.
There is no number clash either way: `91918` and `91919` are free (`internal/codes/codes.go` ends at
`91917`), and the paste's column header "Pairs" matches the other sections of `docs/ERRORS.md`.

### D-8. Minor. What M-1 still reveals, worded precisely (564)

The addendum says the key faults reveal only "what the manifest already says to anyone who holds it".
A sender usually does not hold the manifest.

- `ErrUnknownKey`, `ErrKeyRevoked` and `ErrKeyNotAllowed use=approve` let a sender enumerate key IDs and
  find which ones are administrators. That is a target list for phishing administrator keys.
- The pairs echo only the sender's own text, so nothing secret leaks, and I accept this as residual.

Change: reword to "whether a key ID the sender names is listed, active and an approver (and so which
listed IDs are administrators), which the manifest says to whoever holds it". Keep the recommendation
that Host and Atta answer a sender with one refusal.

The other oracles I looked for are absent (E5):

- `ErrInvalidArgs` and `ErrManifestStale` depend on `want` and the head alone, not on the receipt.
- Parse errors depend on the receipt alone.
- Timing before the signature depends on the receipt alone, as long as `EvidenceHash(want.Evidence)` is
  computed at step 3 or at step 8, never conditionally on the receipt.

### D-9. Minor. A pre-575 verifier refuses at the receipt, not at the statement (575)

Section 4 says an old verifier refuses a factor statement as `part=statement reason=Unknown member`.
`ParseReceipt` checks the receipt's own members first (`receipt.go:66`), and a factor receipt carries a
receipt-level `factors`. So the fault is `part=receipt reason=Unknown member`. It is fail-closed either
way.

Change: correct the sentence.

### D-10. Minor. Fuzz and test gaps

- `FuzzVerifyUnsigned` checks a list of forbidden faults. Make its property the M-1 property itself,
  as E5 tests it: for a receipt whose assertion is not valid, `Verify` gives the identical fault (code
  and pairs) for the fuzzer's `want` and for the world's `want`, at two values of `now`. Also forbid
  `ErrMalformed reason=Lifetime not positive` (D-2).
- "Fixed junk" never reaches `ErrSignature`. Add seeds with valid client data and a signature by
  another key, and with a listed approver and a well-formed but wrong signature.
- `FuzzVerifyFields`, selector 6 on the `want` side: the seed today is `orig.evidence`, the hash
  (`fuzz_test.go:241, 256`). With `Expected.Evidence` the equal case needs the evidence bytes
  (`w.evidence`) as the seed, or the fuzzer never exercises acceptance on that side.
- Name `approvals/internal/codes/codes.go` (where `91918` and `91919` are defined) and the comment in
  `approvals/faults.go` (pairs of the new codes) in the commits that add them.
- Section 2 should cite the existing proof that a no-change successor is legal:
  `manifest_test.go:503` already accepts a version 3 with v2's keys (`m2keys`, "a version 3 that changes
  nothing").

### D-11. Minor. Smaller text gaps

- `review.go:39` (`AddedKey.Uses`, "admin and approve in that order") and `:52` (`UsesChange`) describe
  two uses. Update or drop them with D-3.
- `Expected.Evidence` makes Host hold the whole evidence in memory, where before it could hash a large
  file as a stream. Say so in the field's doc. Also say that the evidence must come from Host's own
  records, never from Atta's message (as G7 says for capabilities): otherwise the comparison is Atta's
  word against Atta's word again.
- 561's procedure side: separate credentials can still live in one sync account. Item 24's procedure
  should say that an administrator key is never in the same passkey provider account as that person's
  approver key (M-6 extended).
- The paste's `ErrInvalidCall` arguments list `want.Evidence`; make sure `want.EvidenceHash` is removed
  from every list that names it, `doc.go`'s `# Faults` included.

## Answers

### 1. DEVOPS-561

- **Is the rule complete?** **Yes within a manifest** (E1, D-3): the body rule, "Duplicate public key"
  and "keys are never removed" together mean one credential cannot hold two uses in one key set.
- **Is switching across versions a bypass?** **Yes.** It is a bypass of the rule's intent, with two
  attack sequences in D-3 and E7. The spec should default item 30 to "use fixed for life".
- **Is applying the rule to revoked keys right?** **Yes.** It is the right call: one status-free rule,
  nothing lost (`revoked` is terminal), and it closes the meaningless rewrite of a revoked key's uses.
- The ordering ("Invalid uses", then "Approve and admin", then duplicates) matches `readKeys`. The
  fixture and blind lists are complete (E1). The equivalent-mutant note on `review.go:100` is right
  under the addendum's default, and moot under D-3's.

### 2. DEVOPS-562

- **Replay never touches freshness:** **Yes.** `OpenGenesis` (`manifest.go:158`), `Next` (`:224`),
  `successor` (`:248`), `checkSigners` (`:281`), `Review` and `ReviewGenesis` take no clock. In E2 every
  `Next` and `OpenGenesis` test passed with the check present in `Verify` alone.
- **A no-change successor is legal today:** **Yes.** `successor`, `manifest.go:253-273`, requires:
  - a greater version (`:254`) at most 1000 above (`:257`);
  - `previous` equal to the head's digest (`:260`);
  - for each old key (`:263-273`): still listed (`:267`), the same public key (`:268`), and not
    reactivated (`:270`).

  No rule requires a change. A new version gives different bytes anyway. Proven by
  `manifest_test.go:503` and E7(a).
- **A stale head can be refreshed without bricking:** **Yes**, as long as the threshold of the stale
  head's active administrators can still sign (`checkSigners` has no clock). A body dated in the future
  by a broken tool is recovered by the next successor, because monotonic times are not enforced. The
  one new brick is the loss of the threshold (D-5).
- **The skew rule and non-monotonic times:** **Sound.**
  - A far-past `issuedAt` is only staler.
  - A far-future one is refused until its time, then lasts `MaxManifestAge`, so the window never grows
    beyond `MaxManifestAge` from the signed date.
  - Enforcing monotonic times would make one mis-dated body permanent.
  - Reusing `ClockSkew` (at most 2 minutes) only pauses approvals when the tool's clock runs ahead.
  - Two ways to extend the trust window remain, and neither is a signed time on its own: Host's clock
    held back, and bodies signed ahead of time (D-4).
  - Ranges: `time.Unix(2^53-1, 0)` plus 90 days does not overflow in Go. A TypeScript tool that turns
    seconds into a `Date` must handle values past `Date`'s range, as it already must for statement
    times. `g3deon/pkgs-ts` holds no code yet (`c8eb944`).
- **The M-3 row is honest:** **Yes, about rollback inside the window, and about forks.** Chain linkage
  also means a deliverer cannot hand over later refreshes without the revocation they build on, which
  the row could mention as a strength. It omits Host's clock and pre-signed successors (D-4).

### 3. DEVOPS-564, M-1

- **Is there still an oracle without a valid signature?** **No**, after the reorder with D-2's fix (E5:
  identical faults across six `want` variants and two clocks).
- **Timing:** no `want`-dependent work runs before the signature, apart from `ArgsHash(want.Args)`,
  which is the same for every receipt.
- **`ErrUnknownKey`, `ErrKeyRevoked`, `ErrKeyNotAllowed`:** they reveal key IDs and which are
  administrators. Acceptable, with the rewording of D-8.
- **`ErrInvalidArgs`:** depends on the caller's arguments only. Atta refuses such arguments at issuance,
  so it is not an oracle.
- **Order of parse errors:** depends on the receipt only.
- **DoS:** the cost (one ECDSA verification for any receipt that names a listed approver) is stated
  correctly. An attacker can compute the right challenge for a forged statement, so the verification
  cannot be avoided.

### 4. DEVOPS-564, M-2

- **Is `Expected.Evidence` a clean API change?** **Yes.** Callers break at compile time (the field is
  removed), never silently. A forgotten field is still `ErrInvalidCall`. `EvidenceHash(nil)` equals
  `EvidenceHash([]byte{})` (`statement.go:70`), so "no evidence" has one meaning. The hash-copy hazard
  fails closed (the hash bytes hashed again never match).
- **What breaks for callers:**
  - every `Expected` literal;
  - streaming the hash of large evidence (D-11);
  - `FuzzVerifyFields`' `want`-side seed (D-10).
- **Is `Approval.Args` a copy of exactly the bytes hashed?** **Yes**, if it is the `canon` slice inside
  `ArgsHash`, which `CanonicalizeArgs` allocates fresh (`canonical.go:37`). E6 shows the same hash and
  identical decoded values. The implementation must return that `canon`, not run `CanonicalizeArgs`
  again with another limit, and must not alias `want.Args`. `TestVerify_ApprovalArgsAreTheCanonicalArguments`
  pins both.

### 5. DEVOPS-575

- **The table's rows, and the extra cases:** all fail closed.

  | Case | Outcome | Where |
  |---|---|---|
  | none / none | as today | |
  | `otp` / none | `ErrMismatch factors` | after the signature |
  | none / `otp` | `ErrMismatch factors` | |
  | `otp` / `otp` with a Check, proof missing | `ErrMalformed Factors disagree` | at parse |
  | `otp` / `otp` with a Check, the Check refuses | `ErrFactor` | |
  | nil Check | `ErrInvalidCall` | before the receipt |
  | proofs with no statement factors | `Factors disagree` | |
  | factors under `webauthn-es256` | `Suite and factors disagree` (an unknown suite with factors is still `ErrUnsupportedSuite`) | |
  | a pre-575 verifier | `Unknown member` | at the receipt level (D-9) |
  | factor order | statement sorted; receipt in the statement's order; Checks matched by type, so `want`'s order does not matter | |
  | duplicated `FactorCheck` types | `ErrInvalidCall` | |

  Stripping or adding proofs, which are outside the signature, only produces refusals.
- **Is the proof correctly outside the passkey's signature?** **Yes.**
- **Is binding through the challenge enough?** **For the action, yes.** The challenge commits to every
  statement field, `factors` included. **For the person, no** (D-1).
- **Should `FactorInput` carry the deployment, Host or proposal?** **No.** They are all inside the
  challenge, and adding them invites weaker bindings by field. `KeyID` is already there and must be
  required by the contract (D-1).
- **Does the extension leak OTP-sending concerns into the package?** **No.** The package defines a type
  name, an opaque proof of 1 to 1024 bytes and a callback, and has no API for sending, storing or rate
  limiting. The channel words in `FactorOTP`'s doc are only description.
- **Is v1 byte-compatible?** **Yes.** The current writer (`statement.go:84-110`) does not change for an
  empty `Factors`, the challenge is the same, and the three statement vectors stay. v1 receipts parse
  the same; only the refusal reason of a receipt carrying `factors` changes (listed in the addendum).

### 6. Order and vectors

- **Is the 11-step order consistent?** **No, as written** (D-2). With D-2's fix, the narrative in
  section 3, the doc comment and the table in section 6 agree.
- **Is the four-commit plan feasible?** **Yes.** Each commit can be green: E1, E2 and E4 are those
  commits' prototypes.
- **Merge 561 and 562?** **Do not merge them.** The twin syncs once from the file at the end of the
  round. `g3deon/pkgs-ts` has no code yet, so an intermediate vector file in commit 1 costs nothing.
  Two small reviewable commits are better than one.
- **Is the fault table consistent?** **Yes.** `91918` and `91919` are free, the column header is "Pairs"
  as in the other sections, and the messages are sentence-case without a period, as in `codes.go`. One
  question on `ErrManifestStale`'s kind (D-7).

### 7. Missing pieces

- **Fuzz targets:** D-10.
- **Blind tests:**
  - 561: `TestBlindManifestGenesisRefusals` and `TestBlindManifestNext`, confirmed by E1.
  - 562: none, confirmed by E2.
  - M-1: `TestBlindVerifyCheckOrder`, "time before key" only, confirmed by E3 and E4.
  - M-2 and 575: API and reasons only, as listed.
- **`doc.go` text:** add D-1's binding, D-2's challenge note in the `Verify` doc, D-4's clock and
  pre-signing sentences, D-5's threshold sentence and D-3's "fixed for life".
- **Founder items 26 to 35:**

  | Item | Is the default the safer reading? |
  |---|---|
  | 26 (refresh cadence) | Yes. Add D-5 and D-4's ban on signing ahead |
  | 27 (range of `MaxManifestAge`) | Yes. Fix D-6 |
  | 28 (times may go back) | Yes |
  | 29 (`ClockSkew` for issue times) | Yes |
  | 30 (a key's use may change) | **No**: flip it (D-3) |
  | 31 (who delivers manifests) | The recommendation is right. Add Host's clock source (D-4) |
  | 32 (`Expected.Evidence` bytes) | Yes |
  | 33 (`Approval.Args`) | Yes |
  | 34 (factor list and naming) | Yes |
  | 35 (the proof checked by the caller's function inside `Verify`) | Yes, with the KeyID binding (D-1) |
