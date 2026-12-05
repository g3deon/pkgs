# approvals, round 2: code and security review

Date: 2026-12-04. Reviewer: Claude Opus 5.5, as the independent review sub-agent (did not write the
code). Branch `feat/approvals`. Scope: the diff `92bfbd8..4da3d53` (commits `0932c5f`, `b923fb2`,
`b9cfedb`, `3d37a71`, `3056e8b`, `4da3d53`) against
`docs/superpowers/specs/2026-12-04-approvals-round2-design.md` (with its "Changes after review"), its
review, the base design, the pre-pilot security review and the round 2 section of
`docs/superpowers/handoff/approvals.md`. While this review ran, `8911f68` (blind tests for round 2, one
new test file, no code) landed on the branch; the code under review is unchanged by it, and the
mutation survivors were re-run with it (section 4).

This review changed no code, test or design document; this file is its only write. All mutation
testing ran in a scratch worktree outside the checkout, and fuzzing and benchmarks in two more, all
removed afterwards.

## 1. Verdict

**Ready.** No Blocker and no Important finding. Seven Minor items follow; none blocks the round. I
recommend landing R2-3 (one test) with the round. R2-1 and R2-2 can be scheduled before a second factor
type exists or before Host is written, whichever comes first.

What I checked and found sound:

- **M-1 (no oracle without a key).** Before the assertion is checked, `Verify` does nothing that depends
  on both `want` and the receipt. Steps 1 to 3 read only the call and `want`, and `ArgsHash` and
  `EvidenceHash` run unconditionally before the receipt is parsed. Steps 4 to 6 read only the receipt
  and `trust`. The challenge comes from the parsed statement alone (`verify.go:243`). A sender without
  a valid signature learns only parse reasons, the suite, and whether the key is listed, active and an
  approver, which the design accepts. `TestVerify_NoFieldOracleWithoutASignature` and
  `FuzzVerifyUnsigned` (3.9 million executions here) state that property. Reverting the order in either
  direction is caught (mutants V21 to V23).
- **D-2.** `Statement.challenge()` skips only the lifetime rule (`statement.go:187`), so step 9 still
  reports `Lifetime not positive` (V24 is killed). Every other rule of `validateFields` is already
  enforced by `ParseReceipt` and step 5, so that check is defense in depth there (S08 is equivalent).
- **Factors fail closed.** For nil, `[]FactorCheck{}`, an unknown type, a duplicate or a nil `Check`,
  step 1 returns `ErrInvalidCall`. `slices.Equal(s.Factors, wantTypes)` refuses both directions of a
  disagreement: wantTypes is nil for an empty declaration, and a parsed statement never holds a
  non-nil empty `Factors`. Step 10 indexes `r.Factors[i]` only after `ParseReceipt` made the proofs
  equal the statement's types, one for one. The fallback in `factorCheck` refuses: it cannot be reached,
  and V38 shows that it would hold if step 8 were weakened. The `Check`'s error is dropped
  (`verify.go:304`). The proof and the challenge are copies, and `Approval.Factors` is a copy that does
  not share an array with `Approval.Statement.Factors` (V41 is killed).
- **Freshness.** The trusted window is `issuedAt - ClockSkew <= now < issuedAt + MaxManifestAge`
  (`verify.go:331-334`), with both edges pinned by tests (V10, V13 and V17 are killed). There is no
  overflow risk: `issuedAt` is between 0 and 2^53-1 seconds (a negative value is refused at
  `manifest.go:421`, and a larger one or a float is refused by the reader), which `time.Time` holds
  with room to spare, and the setting adds at most 90 days. The check runs only in `Verify` (step 2) and
  `CheckFresh`. `OpenGenesis`, `Next`, `successor`, `Review` and `ReviewGenesis` take no clock.
  `TestNext_NeverJudgesTheAge` pins this.
- **One use and fixed uses.** `readKeys` refuses a key with both uses (`manifest.go:497`) after
  `Invalid uses` and before the duplicate checks, revoked keys included, so every reader
  (`OpenGenesis`, `Next`, `Review`, `ReviewGenesis`) applies the rule. `successor` refuses any change of
  uses, revoked or not, after `Key changed` and before `Key reactivated` (`manifest.go:284`). A key ID
  cannot be added again: keys are never removed, and `Duplicate key ID` and `Duplicate public key` make
  one credential appear under one ID only.
- **`Approval.Args`** is the very `canon` slice that `ArgsHash` hashed (`canonicalArgs`,
  `statement.go:95`). `jcs.CanonicalizeArgs` writes it into a fresh buffer
  (`jcs/canonical.go:37`), so it never aliases `want.Args`. Making it alias `want.Args` (V40b), or
  making it a copy of the raw bytes (V40c), is caught.
- **v1 bytes.** In the vectors diff, the three v1 statement vectors are byte-identical; only a factor
  statement is added. A statement without `factors` is written by the same code path as before
  (`statement.go:140` writes the member only when it is non-empty). Member order: `issuedAt` sorts
  between `deployment` and `keys`, `factors` between `expiresAt` and `host`, and `proof` before `type`.
- **Fault pairs.** `ErrManifestStale` carries `reason` and the head's `version`, never the setting or the
  age. `ErrFactor` carries `type`, from the closed list. The new `ErrMalformed` reasons are constants.
  No new pair holds a value, a proof, a code or key material.
- **`doc.go`** matches the behavior on every point I compared: the eleven checks and their order, the
  wire formats, the limits, the closed lists, the faults table, and the `Next` and `OpenGenesis`
  sentences.

## 2. Findings

### R2-1 (Minor): Verify reads the caller's `want.Factors` three times

`verify.go:204`, `:218`, `:300` and `:376-383`. `validFactorChecks` judges `want.Factors` in step 1.
`factorTypes` copies the types in step 3. In step 10, `factorCheck` looks each `Check` up again in the
caller's live slice: `want` is passed by value, but its slice shares the caller's array. Today this
cannot be exploited. There is one known type and duplicates are refused, so only one `Check` ever runs,
and it is looked up before it runs. Once a second type exists, a `Check` (or a caller goroutine racing
with `Verify`) that edits `want.Factors` can do two things. It can make step 10 call a `Check` that
step 1 never validated: a nil one panics, and a replaced one may accept. And because the proof and the
challenge are copied per call, the second Check's input stays clean only by those copies: mutants V35
and V36 are equivalent today only because there is one factor.

**Fix:** in step 1, snapshot the declaration (`factors := slices.Clone(want.Factors)`), and use that copy
for the validation, `factorTypes` and `factorCheck`. Add one sentence to `Expected.Factors`'s doc saying
that `Verify` uses the slice as it was when called. When a second type is added, add a test with two
factors whose first `Check` edits its `FactorInput` and the caller's slice.

### R2-2 (Minor): Host cannot compute the `CheckFresh` lead from a defaulted Config

`verify.go:345-348` and `config.go:62-70`. The doc tells Host to call `CheckFresh(trust,
now.Add(lead))`, with lead = min(7 days, MaxManifestAge / 4). The effective `MaxManifestAge` lives only
in the unexported `v.maxManifestAge`. A Host that keeps the default has `cfg.MaxManifestAge == 0`, so
following the doc literally gives `lead = min(7d, 0/4) = 0`. The early warning then fires only when
approvals already stop, which defeats requirement 9's alert-ahead design. This is availability, not
security: it fails closed.

**Fix (pick one):** add `func (v *Verifier) FreshnessLead() time.Duration`, or a `MaxManifestAge()`
accessor, computed from the effective setting. Alternatively, have `CheckFresh`'s doc say "the
effective MaxManifestAge: 720 h when the Config left it 0". The accessor is better, since the
arithmetic would then live in one place. If added, test it at 0, 24 h, 20 days and 90 days, with the
values that `TestCheckFresh` already uses.

### R2-3 (Minor, test gap): receipt `factors` read after `webauthn` is not pinned

`receipt.go:103-112`. The design (section 4, "`ParseReceipt`, the new rules, in this order") puts the
receipt's `factors` after `webauthn`. Mutant R11 moves the `webauthn` parse after `factors`, and it
survives both the round's tests and `8911f68`'s blind tests. **Test to add** in `factors_test.go`,
`TestParseReceipt_Factors`: a factor receipt with a broken `webauthn` (for example
`d["webauthn"].(map[string]any)["signature"] = "AA"`, two decoded bytes, which is `Wrong length`) and
receipt `factors` set to `[]`. Expected: `ErrMalformed part=webauthn reason=Wrong length`, not
`part=receipt reason=Invalid factors`.

Mutant V06 (the `want.Factors` call bug judged after the head's age) also survived the round's tests,
but `TestBlindR2StaleHeadBeforeReceipt` in `8911f68` kills it. Nothing to add there. If you want it pinned
in the round's own file as well, add a subtest "invalid want.Factors" to
`TestVerify_ManifestAgeIsJudgedBeforeTheReceipt` (a stale head, `want.Factors =
[]approvals.FactorCheck{{Type: approvals.FactorOTP}}`, expected `ErrInvalidCall argument=want.Factors`),
and the same for `want.Evidence = nil`.

### R2-4 (Minor): the parse position of the new statement rules is undocumented

`receipt.go:222-248`. A statement's `factors` is judged before every other statement member, and `Suite
and factors disagree` is judged after the text members and before `Wrong type`. The handoff records
this as deviation 2, but neither `ParseReceipt`'s doc nor the design says it. Reasons are part of the
contract, through the closed lists and the `refused` vectors, and a TypeScript reader must reproduce the
same first reason. **Fix:** one sentence in `ParseReceipt`'s doc and in design section 4. For example:
"a statement's "factors" is judged before its other members, and its agreement with the suite after the
text members and before "type"".

### R2-5 (Minor): FuzzVerifyUnsigned's oracle uses the lifetime-checking challenge

`tests/units/approvals/fuzz_test.go`, `FuzzVerifyUnsigned`. The "is it signed?" oracle builds the
challenge with `r.Statement.Challenge()`, which refuses `expiresAt <= issuedAt`. `Verify` builds it
without that rule (D-2). A validly signed receipt with a non-positive lifetime would therefore count as
unsigned, reach step 8 with the fuzzer's `want`, and fail the property for a reason that is not a
defect. The fuzzer cannot sign, and the one lifetime-0 seed is signed by `hostCred`, so this cannot
happen today; the oracle is imprecise. **Fix:** build the oracle's challenge independently, as SHA-256
of the tag and `fixture.Canonical` of the receipt's statement object. The test already uses
`fixture.Canonical` for its seeds. That form does not depend on the lifetime rule.

### R2-6 (Minor, style): import grouping and doc formatting

- `review.go:3-8`. The blank line between the standard library and `go.g3deon.com/pkgs/fault` was
  removed, and `"time"` now comes after `fault` in one group. gofmt accepts it, but goimports would
  regroup it, and every other file keeps the two groups. **Fix:** put `"time"` back with the standard
  library and restore the blank line.
- `doc.go:385-392` and `:416-423`. The `Expected` literals in the usage block keep the alignment of
  the removed `EvidenceHash:` (`Host:         "host_01"`), while `example_test.go:83-87` is formatted
  by gofmt (`Host:       "host_01"`). CONVENTIONS asks the two to read alike. **Fix:** align the
  comment block as in the test.
- `doc.go:121`, `:214`, `:231`, `:283`, `:309`, `faults.go:11`, `manifest.go:403`: lines of 110 to 124
  columns, where the rest of the package wraps near 100. **Fix:** rewrap.

### R2-7 (Minor, residual): what the round still leaves to the caller

These are not defects. I list them so that the pilot checklist carries them; each is documented:

- The second factor protects only as well as the caller's `Check` binds the proof to the challenge,
  the type and the signer (D-1). The package cannot tell a `Check` that returns nil without checking.
- A head older than `MaxManifestAge` stops every approval (residual risk 11), and Host's clock is the
  only judge of age (residual risk 8).
- `ErrKeyRevoked`, `ErrKeyNotAllowed` and `ErrSignature` still echo the receipt's `keyId`, which is
  the sender's own text for a key the manifest lists. This existed before the round and the design
  accepts it.

## 3. Validation

Go 1.27.4 windows/amd64, `GOTOOLCHAIN=local`, at `4da3d53` in a scratch worktree. `-race` was not
run: this machine has no C compiler.

| What | Result |
|---|---|
| `gofmt -l` on `approvals`, `tests/units/approvals`, `tests/bench/approvals` | empty for all three |
| `go vet ./...` on the same three | clean |
| `go test -count=1 ./...` in `tests/units/approvals`, default | pass (5 packages) |
| the same with `GOEXPERIMENT=nojsonv2` | pass (5 packages) |
| `go test -count=1 ./...` in `tests/bench/approvals` and `approvals` | pass; `approvals` has no test files |
| `go test -count=1 ./...` in `tests/units/approvals` with `8911f68`'s blind file added | pass |
| `FuzzVerify`, 5 min | pass; 10,610,892 executions, 303 corpus entries (10 new) |
| `FuzzVerifyUnsigned`, 5 min | pass; 3,888,303 executions, 454 corpus entries (211 new) |
| `FuzzParseReceipt`, 5 min | pass; 16,115,443 executions, 263 corpus entries (31 new) |
| `FuzzManifest`, 5 min | pass; 9,068,293 executions, 223 corpus entries (83 new) |

No fuzz run wrote a failing input into `testdata/fuzz`: the worktree stayed clean.

### Benchmarks

`go test -run XXX -bench . -benchtime 200ms -count 3 -benchmem ./...` in `tests/bench/approvals`. It
ran twice, alternating `92bfbd8` and `4da3d53` in two scratch worktrees, so each value is the median
of 6 runs on the same idle machine:

| Benchmark | `92bfbd8` | `4da3d53` | Change | B/op | allocs/op |
|---|---|---|---|---|---|
| `Verify` | 101,133 ns | 95,877 ns | -5.2% | 16,570 → 16,632 | 148 → 149 |
| `Next` | 516,289 ns | 529,974 ns | +2.7% | 323,841 → 323,938 | 1,950 → 1,952 |
| `Canonicalize4KiB` (code unchanged) | 81,446 ns | 75,444 ns | -7.4% | 82,088 | 721 |

**No hot-path regression over 10%.** `Canonicalize4KiB` runs code the round did not touch, yet it moved
7%, which shows the noise floor of this machine. The changes in `Verify` and `Next` sit inside that
noise. The extra allocation in `Verify` (62 bytes) and the two in `Next` (97 bytes) are real but
negligible. The signature check has moved ahead of the comparisons, but a receipt that gets as far as
the comparison is checked once either way, so the moved check costs nothing measurable here.

## 4. Mutation testing

94 mutants of the new and changed lines, each applied alone in a scratch worktree at `4da3d53`, each
run with `go test -count=1 ./...` in `tests/units/approvals`. Five did not compile at first (a variable
left unused). They were rewritten as `b` variants (counted among the 94), which leaves **89 valid
mutants: 77 killed, 12 survived** against the round's own tests. With `8911f68`'s blind tests added, V06
is also killed, giving **78 killed and 11 survived**: 10 equivalent and 1 test gap (R11, finding R2-3).
The score is 78/89 = 87.6% raw, and 78/79 = 98.7% of the non-equivalent mutants.

| ID | Mutant | Result | Killed by (first tests) / reason |
|---|---|---|---|
| V01 | nil `Evidence` no longer a call bug | killed | `TestVerify_NilEvidenceIsACallBug`, `TestVerify_InvalidCall` |
| V02 | `validFactorChecks` accepts a nil `Check` | killed | `TestVerify_FactorCallBugs` |
| V03 | `validFactorChecks` accepts duplicates | killed | `TestVerify_FactorCallBugs` |
| V04 | `validFactorChecks` accepts unknown types | killed | `TestVerify_FactorCallBugs`, `FuzzVerifyFields` |
| V05 | `want.Factors` never validated | killed | `TestVerify_FactorCallBugs`, `FuzzVerifyFields` |
| V06 | `want.Factors` validated after the head age | survived the round's tests; killed by `8911f68` | `TestBlindR2StaleHeadBeforeReceipt` (R2-3) |
| V07 | `validFactorChecks` length cap off by one | survived, **equivalent** | one known type with no repeats: at most 1 entry |
| V08 | head age never checked in `Verify` | killed | `TestVerify_ManifestTooOld`, `TestVerify_OnlyTheHeadsAgeCounts`, … |
| V09 | head age checked after the receipt parses | killed | `TestVerify_ManifestAgeIsJudgedBeforeTheReceipt` |
| V10 | future edge `>=` (issuedAt = now + skew refused) | killed | `TestVerify_ManifestIssuedInTheFuture`, `TestCheckFresh` |
| V11 | future check ignores `ClockSkew` | killed | same |
| V12 | future check removed | killed | same |
| V13 | too-old edge: now = issuedAt + age accepted | killed | `TestVerify_ManifestTooOld`, `TestCheckFresh`, … |
| V14 | too-old check removed | killed | `TestVerify_ARefreshRestoresApprovals`, … |
| V15 | future reason says `Too old` | killed | `TestVerify_ManifestIssuedInTheFuture` |
| V16 | stale fault loses `version` | killed | `TestCheckFresh`, … |
| V17 | too-old with `ClockSkew` slack | killed | `TestVerify_ManifestTooOld`, … |
| V18 | `CheckFresh` ignores the genesis | killed | `TestCheckFresh` |
| V19 | `CheckFresh` accepts a zero now | killed | `TestCheckFresh` |
| V20 | `CheckFresh` always nil | killed | `TestCheckFresh` |
| V21 | M-1 reverted: statement compared before the key | killed | `TestVerify_OrderOfChecks`, `TestVerify_NoFieldOracleWithoutASignature`, … |
| V22 | statement compared after the key, before the signature | killed | `TestVerify_NoFieldOracleWithoutASignature`, `FuzzVerifyUnsigned`, … |
| V23 | time judged before the signature | killed | `TestVerify_OrderOfChecks`, `TestBlindVerifyCheckOrder`, `FuzzVerifyUnsigned` |
| V24 | challenge built with the lifetime rule | killed | `TestVerify_Time`, `FuzzVerifyFields` |
| V25b | `factors` not compared | killed | `TestVerify_FactorRequiredAndIgnoredNeverVerifies`, `TestVerify_FactorRequiredByTheCallerOnly` |
| V26 | `factors` compared only when the caller declares some | killed | `TestVerify_FactorRequiredAndIgnoredNeverVerifies` |
| V27 | `factors` compared only when the statement requires some | killed | `TestVerify_FactorRequiredByTheCallerOnly` |
| V28b | `evidenceHash` not compared | killed | `TestVerify_EvidenceIsHashedByVerify`, … |
| V29 | evidence hashed as empty | killed | 44 tests |
| V30 | factor checks never run | killed | `TestVerify_FactorCheckRefusal`, … |
| V31 | `Check`'s error ignored | killed | `TestVerify_FactorCheckRefusal`, `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck` |
| V32 | `Check` gets an empty key ID | killed | `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck`, … |
| V33 | `Check` gets the nonce as challenge | killed | same |
| V34b | `Check` gets an empty proof | killed | `TestVerify_AProofIsNotSignedByThePasskey`, … |
| V35 | proof passed uncopied | survived, **equivalent today** | `r` is local and not returned; becomes real with a second type (R2-1) |
| V36 | challenge passed uncopied | survived, **equivalent today** | same |
| V37 | `factorCheck` fallback accepts | survived, **equivalent** | unreachable after step 8; V38 shows the pair |
| V38 | V26 + fallback accepts | killed | `TestVerify_FactorRequiredAndIgnoredNeverVerifies` |
| V39 | `ErrFactor` carries the `Check`'s error | killed | `TestVerify_FactorCheckRefusal` |
| V40b | `Approval.Args` aliases `want.Args` | killed | `TestVerify_ApprovalArgsAreTheCanonicalArguments` |
| V40c | `Approval.Args` a copy of the raw args | killed | same |
| V40d | `Approval.Args` a copy of the canonical bytes | survived, **equivalent** | same bytes, own array (control mutant) |
| V41 | `Approval.Factors` aliases `Statement.Factors` | killed | `TestVerify_FactorCheckReceivesTheProofTheChallengeAndTheKey` |
| V42 | `Approval.Factors` nil | killed | same |
| S01 | `validFactors` allows repeats | killed | `TestStatement_FactorsRules`, `TestParseReceipt_Factors` |
| S02 | `validFactors` allows `[]` | killed | `TestParseReceipt_Factors` |
| S03 | `validFactors` cap off by one | survived, **equivalent** | as V07 |
| S04 | `Bytes`: plain suite may carry factors | killed | `TestStatement_FactorsRules` |
| S05 | `Bytes`: factor suite may carry none | killed | `TestStatement_FactorsRules` |
| S06 | `factors` left out of the bytes | killed | `TestVectors`, … |
| S07 | `canonicalArgs` returns the raw args | killed | `TestVerify_ApprovalArgsAreTheCanonicalArguments` |
| S08 | `challenge()` skips `validateFields` | survived, **equivalent** | `ParseReceipt` and step 5 enforce every such rule first |
| S09 | `Bytes` accepts a non-positive lifetime | killed | `TestStatement_Refusals`, `TestBlindStatementBytesRefusals` |
| R01 | statement factors without proofs accepted | killed | `TestParseReceipt_Factors` |
| R02 | proofs without statement factors accepted | killed | `TestParseReceipt_Factors` |
| R03 | proof types not matched to statement types | survived, **equivalent** | one known type; both lists are checked to be `otp` |
| R04 | receipt `factors: []` accepted | killed | `TestParseReceipt_Factors`, `TestBlindParseReceiptRefusals` |
| R05 | empty proof accepted | killed | `TestParseReceipt_Factors` |
| R06 | 1025-byte proof accepted | killed | `TestParseReceipt_Factors` |
| R07 | unknown proof type accepted | killed | `TestParseReceipt_Factors` |
| R08 | plain suite with factors accepted | killed | `TestParseReceipt_Factors` |
| R09 | factor suite without factors accepted | killed | `TestParseReceipt_Factors` |
| R10 | statement factors reported under `part=receipt` | killed | `TestParseReceipt_Refusals`, … |
| R11 | receipt `factors` read before `webauthn` | **survived, test gap** | R2-3: the test to add |
| R12 | a proof object may carry a member named `x` | survived, **equivalent for the tests' purpose** | the extra-member test uses `extra`; the rule does not depend on the name |
| M01 | dual-use key accepted | killed | `TestOpenGenesis_RefusesAKeyWithApproveAndAdmin`, … |
| M02 | dual use refused only when active | killed | `TestOpenGenesis_RefusesARevokedKeyWithApproveAndAdmin`, … |
| M03 | dual use judged after the duplicates | killed | `TestManifest_ApproveAndAdminIsJudgedBeforeDuplicates` |
| M04 | uses change accepted | killed | `TestNext_RefusesAUsesChange` |
| M05 | uses change judged on the admin bit only | survived, **equivalent** | every listed key holds exactly one use |
| M06 | uses change refused only on active keys | killed | `TestNext_RefusesAUsesChange` |
| M07 | `Uses changed` before `Key changed` | killed | `TestNext_RefusesAUsesChange` |
| M08 | `Key reactivated` before `Uses changed` | killed | `TestNext_RefusesAUsesChange` |
| M09 | negative `issuedAt` accepted | killed | `TestManifest_InvalidIssueTime` |
| M10 | `issuedAt` 0 refused | killed | `TestManifest_InvalidIssueTime` |
| M11 | `issuedAt` optional | killed | `TestManifest_IssuedAtIsRequired` |
| M12 | `issuedAt` judged before `deployment` | killed | `TestManifest_InvalidIssueTime` |
| M13 | `issuedAt` judged after `keys` | killed | `TestManifest_InvalidIssueTime` |
| M14 | `issuedAt` stored in local time | killed | `TestManifest_IssuedAtIsReported`, … |
| M15 | `issuedAt` off by one second | killed | `TestManifest_IssuedAtIsReported`, … |
| C01 | `MaxManifestAge` of exactly 24 h refused | killed | `TestNewVerifier_MaxManifestAge` |
| C02 | `MaxManifestAge` of exactly 90 days refused | killed | `TestNewVerifier_MaxManifestAge` |
| C03 | default 721 h | killed | `TestVerify_ManifestTooOld`, … |
| C04 | negative reported as `Below the minimum` | killed | `TestNewVerifier_MaxManifestAge` |
| C05 | 0 not defaulted | killed | 136 tests |
| C06 | maximum check removed | killed | `TestNewVerifier_MaxManifestAge` |
| RV1 | `FromIssuedAt` not set | killed | `TestReview_ReportsIssueTimes`, … |
| RV2 | `ToIssuedAt` not set | killed | `TestReview_ReportsIssueTimes`, … |
| RV3b | already revoked keys listed again in `Revoked` | killed | `TestReview_DescribesTheChange`, … |

The five that did not compile as first written (V25, V28, V34, V40, RV3) are omitted; their `b`
rewrites are listed above.

## 5. Recommendation to the coordinator

Merge the round on its own merits. With it, land R2-3's test, and if you like, R2-4's sentence and
R2-6's style fixes, which change no behavior. File R2-1 and R2-2 as follow-ups: R2-1 before a second
factor type is added, R2-2 before Host's freshness alert is written. `-race` still has to run on a
machine with a C compiler.
