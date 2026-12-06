# approvals: handoff

**Closed 2026-12-05:** merged to `main` (PR #10, `da6c36f`, then PR #11, `6a4e7f9`) and tagged
`approvals/v0.1.0`; sections 1, 4 and 6 are pasted (`approvals` is row **23**: `database/libsql` took 22),
sections 2 and 3 are redrawn (`just bench-readme` on 2026-12-05). Enmanuel's review (DEVOPS-504) was replaced
by a Fable review on 2026-12-06 (founder's decision; section "Gate review (Fable, 2026-12-06)" at the end): fit to
protect production once its five conditions hold, which are the callers' and the procedure's. The rest of this file is the record as it was written.

What the founder (or the lead) does after `feat/approvals` is reviewed and merged. The branch touches
none of the shared files (`README.md`, `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`,
`CLAUDE.md`, `justfile`) because other packages are built on parallel branches; the text to paste is
below, verbatim. Paste by merging into what is there, not by replacing a file.

Design: `docs/superpowers/specs/2026-12-02-approvals-design.md`. Plan:
`docs/superpowers/plans/2026-12-02-approvals.md`. **This is hand-written cryptographic protocol code:
Enmanuel's review against the design's "Security review" checklist comes before any use, and the
founder's open items (end of this file) are built on their defaults.**

## What was built

`go.g3deon.com/pkgs/approvals`, one module (standard library and `fault` v0.1.0, no `replace`), three
packages:

- `approvals/jcs`: the strict JSON reader (`Parse`), RFC 8785 canonical form restricted to integers
  (`Canonicalize`), `CanonicalizeArgs` (the same for the caller's arguments, `ErrInvalidArgs`), and the
  strict decoder (`Decode`).
- `approvals/webauthn`: `VerifyAssertion`, one WebAuthn Level 3 section 7.2 assertion, ES256 on P-256.
- `approvals`: `Statement` (`Bytes`, `Challenge`), `ArgsHash`, `EvidenceHash`, `Config`, `NewVerifier`,
  `ParseReceipt`, `Verify`, `CheckCounter`, the manifest (`OpenGenesis`, `Next`, `Review`, `Version`,
  `Digest`; `Review` and its `Change` types came with the security review's I-2, below).
- Faults of module **919** defined once in `approvals/internal/codes`, exposed under the same values by
  the three packages.
- Tests in `tests/units/approvals` (own module; packages `approvals_test`, `jcs_test`, `webauthn_test`,
  and the test doubles `internal/authn` and `internal/fixture`), benchmarks in `tests/bench/approvals`.

Fix round 1 commits (after the first build below): `27d6f3d` manifest, receipt, config and verify
fixes; `e65f7c1` `jcs` (`Decode`, noncharacters); `16e6897` docs and the UV and empty-argument tests;
`2aa1645` (`ArgsHash` refuses null, `Decode` reads types with their own decoder); plus the handoff commits.

Fix round 2 commits (task list `.superpowers/approvals/fix-round-2.md`): `a1b9ce1` manifest version step and
genesis binding (items 1, 5); `ff8bb3f` `jcs.Decode` target refusals (items 2, 3); `3f32cfa` zero hashes and
config (items 4, 6); `1e55108` docs, the design's "Changes after review" and the `Approval.Nonce` copy
(items 7 to 10); plus the handoff commit.

Commits of the first build (after the design and plan, `a7f70af` and `402f2f6`): `3f77845` module and
faults; `b4becb5` jcs; `a8f01cf` webauthn; `f866281` statement and vectors; `878738a` config, receipt,
`Verify`, `CheckCounter` (and `manifest.go`); `0cd7318` manifest tests; `8b51982` and `fd07324`
example and benchmarks; `6f1d9fb` nil-coordinate key fix and more tests; `3b46c70` usage examples for
`jcs` and `webauthn`; `f34a8d3` tests for the test doubles; plus the handoff commit.

## Results

2026-12-02, Go 1.26.0, Apple M5, all under `-race -count=1`.

Test counts as of fix round 2, from `go test -race -count=1 -v` (the first build had 59 and 22 functions;
the blind tests came after it): (functions are top-level `Test*`, `Example*` and `Fuzz*`; "with subtests"
counts every `--- PASS` line, fuzz seeds included):

| Package | Functions | With subtests |
|---|---|---|
| `tests/units/approvals` (approvals) | 105 (38 of them blind tests) | 564 |
| `tests/units/approvals/jcs` | 23 | 283 |
| `tests/units/approvals/webauthn` | 12 | 127 |
| `tests/units/approvals/internal/authn` | 4 | 4 |
| `tests/units/approvals/internal/fixture` | 3 | 3 |

`go test -race -count=1 ./...` passes in `approvals` (no test files there), `tests/units/approvals` and
`tests/bench/approvals` (vet only for the benchmark module, as `just check` does; its three
benchmarks ran once to see them work), after fix round 2 as well. `just check`: see "just check" below
(not rerun after round 2: only the three `approvals` modules were run, with gofmt, vet and `-race`).

Fuzzing after fix round 2 (on the final code, commit `1e55108`), each target `-fuzztime 2m`, one at a time
from a bash script (`go test -run '^$' -fuzz '^<Name>$' -fuzztime 2m <pkg>`, 10 workers, the whole output of each
target kept in its own file and its exit status recorded, nothing piped through `tail`). Every target exited 0
(`PASS`), no `FAIL` line in any log, and no file appeared under `testdata/fuzz` (`git status` clean apart from
the handoff). Execs are the last `fuzz: elapsed` line of each log (the 1-minute rows of fix round 1 are
replaced):

| Target | Package | Duration | Execs | Findings |
|---|---|---|---|---|
| `FuzzParseReceipt` | `approvals` | 2m1s | 34,457,406 | none |
| `FuzzVerify` | `approvals` | 2m1s | 29,636,584 | none |
| `FuzzManifest` | `approvals` | 2m1s | 20,648,294 | none |
| `FuzzParse` | `jcs` | 2m0s | 48,739,112 | none |
| `FuzzCanonicalize` | `jcs` | 2m0s | 35,699,436 | none |
| `FuzzClientData` | `webauthn` | 2m1s | 15,900,437 | none with coverage guidance; unguided it failed in seconds (security review S2-2, fixed in `c6e8f08`) |
| `FuzzAuthenticatorData` | `webauthn` | 2m0s | 15,390,387 | none |

The seeds and invariants of the targets needed no change for round 2: `FuzzParseReceipt` checks that an
accepted statement has canonical `Bytes` (so the reader and `Statement.Bytes` agree on zero hashes),
`FuzzManifest` accepts only the version 2 and genesis digests it was seeded with.

The lead's own run of `FuzzParseReceipt` on the pre-fix code: 10 minutes, 29.6 M execs, no finding.

Fuzzing of the first build, each target `-fuzztime=2m`, one at a time, 10 workers (`go test -run '^$' -fuzz '^<Name>$'`):

| Target | Package | Duration | Execs | Findings |
|---|---|---|---|---|
| `FuzzParse` | `jcs` | 2m0s | 46,613,854 | none |
| `FuzzCanonicalize` | `jcs` | 2m1s | 17,110,681 | none |
| `FuzzClientData` | `webauthn` | 2m1s | 6,008,308 | none with coverage guidance (see S2-2 in "Security review (Fable, 2026-12-05)") |
| `FuzzAuthenticatorData` | `webauthn` | 2m0s | 9,683,318 | none |
| `FuzzParseReceipt` | `approvals` | 2m0s | not recorded | **one run FAILED with no reproducer** (see below); three reruns of 2m each passed (34.3 M execs in one) |
| `FuzzVerify` | `approvals` | 2m1s | 25,016,063 | none |
| `FuzzManifest` | `approvals` | 2m1s | 9,411,838 | none |

The first `FuzzParseReceipt` run of the first build ended `FAIL / exit status 1` after the full 120 s; its
output had been piped through `tail -3`, so the message was lost, and no file appeared in `testdata/fuzz`
(a crasher would have been written there). Three reruns of 2 minutes, the lead's 10-minute run (29.6 M
execs), fix round 1's 1-minute run (20.6 M execs) and fix round 2's 2-minute run (34.5 M execs, table
above) all passed: it is explained as machine load (the machine's load average was in the dozens from other
sessions), unreproduced. No corpus entry was added to the branch.

Benchmarks (`tests/bench/approvals`, one smoke run of 100 iterations after fix round 2, not the `-count 5` of
`just bench-readme`): `Verify` 122 µs, 16.6 KB, 149 allocs (one more than before: the `Approval.Nonce`
copy); `Canonicalize4KiB` 60 µs (55.6 MB/s), 82 KB, 721 allocs; `Next` with 2 signatures over 50 keys 305 µs,
324 KB, 1,952 allocs. The times are not comparable with the first build's (46 µs, 62 µs, 319 µs): the machine
was shared (load average 23 falling to 5 while a rerun of `Verify` and `Next` with `-benchtime 100x -count 5`
ran: `Verify` 99, 74, 74, 61 and 58 µs, median 74 µs; `Next` 200 to 233 µs, median 208 µs, same bytes and
allocations in every run). Only the allocations are a fair comparison; `just bench-readme` on an idle
machine gives the real figures.

Mutation check (by hand, during the build): about twenty one-line mutants of `Verify`, the manifest
rules, `webauthn`, `jcs` and `config` were applied one at a time; every one was killed by a test after
the manifest tests were added.

### just check

Run from the repository root at the end of the build, twice. The first run stopped at
`tests/units/password` (`TestBlindMaxConcurrent`, `TestPasswordLimit_DoesNotWaitForASlot`,
`TestCap_ContextEndsWhileWaiting`: "the slots were not all held within 30 s"), a timing failure under a
machine whose load average was 43 (other sessions); `just check` stops at the first failure, so the
modules after it did not run. That module passed alone (54.8 s) and the second full run of `just check`
exited 0. The three `approvals` modules passed in both runs (gofmt, vet, `go test -race -count=1`; the
benchmark module vet only).

### Method, as it really went

Task 1 and 2 were written test-first (red for the right reason before the code). **From Task 3 on the
code was written before its tests**, and the mutation check above stood in for the red phase. Task 5's
commit (`878738a`) contains `manifest.go`, because `Verify`'s `trust` argument needs its type; the
manifest tests came in `0cd7318`.

### A tool pitfall worth knowing

The file-writing tool of the build environment turns `\uXXXX` escapes for printable characters into the
characters themselves when it writes a file (and so do shell heredocs). Test sources therefore spell
JSON escapes as `~u` and turn them back at run time (`u()`), and spell raw non-ASCII bytes as `\xNN`.
Anyone editing these tests through a similar tool: check with
`git grep -nP '[^\x00-\x7F]' -- 'tests/units/approvals/*.go'` that a test still tests what it says. In
documents, write a code point as `U+212A`, never as a backslash escape: a decoded one turns into a
letter that looks like `K`.

## 1. README.md: a row in the packages table

Under the last package row, in the same format:

```markdown
| `approvals` | Verification of person-signed approvals (WebAuthn passkey assertions over a canonical statement) and of the signed, versioned manifest of trusted keys; standard library only |
```

The Install sentence about tags: `approvals` gets its tag when it is merged; add it to the list of
packages "that get their tag when merged", and recount the tags with `git ls-remote --tags origin`.

## 2. The progress picture

After merging, on a machine with cgo: `just progress`, and commit `docs/progress.svg`.

`tools/progress` fails with `ErrNoTests` for a package that "ran no test", and `go test -json` reports
a package with no test files that way. `tests/units/approvals/internal/authn` and `.../fixture` are
test doubles, so each has a small test file (the doubles must themselves be right) to keep the recipe
from failing. **The picture will therefore have five boxes for this module**, named `approvals`,
`approvals/jcs`, `approvals/webauthn`, `approvals/internal/authn` and `approvals/internal/fixture`, not
the three the design says. If the founder wants three, the options are to move the doubles out of
`tests/units/approvals` into their own support module (the benchmark module has its own small signer
for the same reason) or to teach `tools/progress` to skip `internal` packages.

## 3. The benchmark tables

After merging, with nothing else running: `just bench-readme`. `tests/bench/approvals` is picked up by
the same loop as the others (no server needed); it runs `BenchmarkVerify`, `BenchmarkCanonicalize4KiB`
and `BenchmarkNext`. Commit `README.md` and `docs/bench/raw.txt`. Check that `tools/benchtable` labels
the module `approvals/pkgs` or similar as the others and does not stop on a benchmark with no
competitor.

## 4. docs/ERRORS.md

In the modules table, a row (918 belongs to `feat/permissions`; take the order in the file):

```markdown
| `919` | `approvals` | | | |
```

(or fill the next free cell of the two-column table). Then a section (after round 2: the same text as the round 2 design's section 8):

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

## 5. justfile

Nothing: `just check` already runs every module with a `go.mod`, the benchmark module under vet only.

## 6. CLAUDE.md

Updated after round 2 (re-check R2F-3). On `main`, row 21 is now `permissions` (tagged
`permissions/v0.1.0` on 2026-12-04), so `approvals` takes **22**; check the table again when merging.

**"State":** add one line (the founder's tag decision decides "Merged; tagged" or "not tagged yet"):

```markdown
`approvals` (22, 2026-12-02, round 2 on 2026-12-04; designs in `docs/superpowers/specs/2026-12-02-approvals-design.md` and `docs/superpowers/specs/2026-12-04-approvals-round2-design.md`, plan in `docs/superpowers/plans/2026-12-02-approvals.md`, handoff in `docs/superpowers/handoff/approvals.md`) verifies that a person approved an action: a WebAuthn assertion (ES256, a passkey) over the SHA-256 of a canonical statement that names the deployment, the Host, the proposal, the capability, the arguments' hash, the evidence's hash and the job version, and the signed, versioned manifest of trusted keys. Round 2 (DEVOPS-561, 562, 564, 575, the founder's decisions of 2026-12-04): a key holds one use for life (`approve` or `admin`); every manifest carries a signed `issuedAt` and `Verify` refuses a head older than `MaxManifestAge` (30 days by default, 1 to 90) with `ErrManifestStale`; `Verify` checks the signature before comparing the statement (no oracle), takes the evidence bytes and returns the canonical arguments; a statement may require a second factor (`otp`, suite `webauthn-es256+factors`), fail-closed, whose proof the caller checks (`ErrFactor`); the package never sends or stores codes. Hand-written protocol code on the standard library only (`crypto/ecdsa`, `crypto/sha256`, `crypto/subtle`; `encoding/json` only inside `jcs.Decode`): one module, three packages (`jcs`, `webauthn`, `approvals`), faults of module `919`. Built by Sonnet agents, fuzzed (13 targets; ten of them one hour each on an idle Linux VM on 2026-12-04, the round 2 targets 2 to 5 minutes each on Go 1.27, no finding), blind-tested (64 tests: 38, then 26 in round 2) and fixed after Opus review rounds (three before round 2; for round 2 a design review, a code and security review with mutation testing and a re-check); security-reviewed by Fable on 2026-12-05 (8 findings, none Critical or High, all fixed); CI runs every module on Go 1.27 default (json v2) and on `GOEXPERIMENT=nojsonv2`. **Not reviewed by Enmanuel yet, not tagged**: it must not protect anything before both.
```

**The packages table:** add a row (22, after `permissions` 21):

```markdown
| 22 | `approvals` | Person-signed approvals: WebAuthn ES256 assertions over a canonical statement, the signed, versioned and dated manifest of trusted keys, and a fail-closed point for a second factor the caller checks. Hand-written protocol code | standard library |
```

**"Decisions taken with the founder":** the founder's decisions of 2026-12-04 (see "Founder decisions"
below): a dedicated RP ID and origin for approvals; `g3deon/pkgs-ts` for the TypeScript twins; one use
per key; the second factor as an extension point; 30 days of manifest age.

**"Open, for the next session":** the founder's items below (24 and 26 to 35), plus: Enmanuel's review
(DEVOPS-504), the picture's boxes, and the TypeScript twin in `g3deon/pkgs-ts` (round 2's vectors).

## What remains

- `just progress`, `just bench-readme` after merging (sections 2 and 3).
- The blind round has been run once (38 tests, all passing; `tests/units/approvals/blind_test.go`); its
  gaps were in the docs and are closed by fix round 1. Regenerate `.superpowers/blind/approvals/godoc.txt`
  (the lead's job) and, if wanted, run the round again on the new `go doc`.
- Enmanuel's security review against the design's checklist.
- The founder's open items.

## Fix round 1 (after the Opus review and the blind round)

Task list and rulings: `.superpowers/approvals/fix-round-1.md`. Each FIX was written test-first (the new
test seen failing, then the fix). What each item became:

1. `readBody` refuses a threshold above 16 (`maxSignatures`) as `Invalid threshold`; a version 2 with
   threshold 17 (and a genesis of 17 admins with threshold 17) is refused, 16 is accepted.
2. `jcs.Decode`: the target type is walked first (pointers, structs, slices, maps; a field tagged
   `json:"-"` is skipped; a recursive type is walked once) and a Go array is `ErrInvalidCall` with
   `argument=v reason=Array target`, a map keyed by a non-string kind `reason=Map key not a string`;
   `null` anywhere in the document is `ErrInvalidArgs` `Null`; the document is decoded into a fresh
   zero value copied into `*v` only on success (so a preset value in `*v` is no default).
3. Manifest read order. `OpenGenesis`: envelope, then the pin on the raw body bytes, then the body (once),
   then the genesis rules, then the signatures. `Next`: envelope, then every signature over the raw body
   and the threshold of the current manifest, then the body (once), then the chain rules. The canonical
   form is compared from the parsed `Value` (new `jcs.Value.Canonical`), so the body is never parsed
   twice. Every reason stays reachable. **Two observable changes, both tests updated:** `Genesis digest
   mismatch` and the signature reasons of `Next` (`Signer not admin`, `Invalid signature`, `Below
   threshold`) no longer carry the `version` pair (the version is not read when they are raised), and a
   `Next` whose body is bad **and** whose signatures are bad now reports the signatures.
4. `jcs` refuses noncharacters (U+FDD0 to U+FDEF, U+xxFFFE, U+xxFFFF), raw or escaped, in values and
   names: reason `Noncharacter`. Two existing sort tests used U+FFFF and U+10FFFF as names; they now use
   U+FFFD and U+10FFFD, which keep the property they test (a supplementary name sorting before U+E000 to
   U+FFFF).
5. The origin port is ASCII digits only (`:+8443` refused).
6. `ErrUnknownKey` carries no `keyId`. `ErrSignature` keeps it: `Verify` raises it only for a key the
   manifest lists (the unknown-key check is step 7, before the signature at step 8), so there was no
   "unknown" case to drop.
7. and 8. Documented (RFU bits ignored, client data members read by the strict reader); typo fixed.
9. Test fixes: the "revoked key signs" case now has a genesis subtest with a **revoked admin**
   (`TestOpenGenesis_Refusals`; `TestNext_RevokedAdminCannotSign` already covered `Next`) and the old row
   is named for what it is, a revoked approver; the "version lower" row of `TestNext_Refusals` is removed
   (from a version 1 head nothing valid is lower: version 0 is `Invalid version`) and
   `TestNext_VersionLower`, which goes down from a version 3 head, is the test of it; `rawSHA256` is a
   plain `sha256.Sum256`.
10. to 12. `approvals/doc.go` now holds the manifest envelope and body formats, the challenge and digest
   tags (all five), every limit with its number, the fault table and the closed reason lists.
13. Documented, and tested: every manifest signature needs UV (`TestNext_SignaturesRequireUserVerification`
   next to the genesis test); empty `Args` is `ErrInvalidArgs`, a zero `EvidenceHash` is
   `ErrMismatch field=evidenceHash`.
14. `bytesOf` decodes before judging the length: any non-canonical base64url is `Invalid base64url`
   (padding in a 32-byte field was `Wrong length`); tests for `argsHash`, `evidenceHash` and the nonce.

Blind tests edited (the only edits to `blind_test.go`), each because the lead's ruling changed the design
they asserted: `TestBlindVerifyKeys` no longer expects `keyId=` on `ErrUnknownKey` (two rows; item 6),
and `TestBlindManifestVersionPair` pins the body it opens (item 3: the pin is now checked before the body
rules, so an unpinned body is `Genesis digest mismatch`). All other blind tests pass unchanged.

## Fix round 2 (after the second Opus review)

Task list and rulings: `.superpowers/approvals/fix-round-2.md`. Each FIX was written test-first (the new
test seen failing for the right reason, then the fix). What each item became:

1. `Next` refuses a successor more than 1000 above the head (`Version jump too large`, new in the closed
   list, with the `version` pair; judged after `Version not greater` and before `Previous mismatch`).
   Tests: +1000 accepted and +1001 refused from version 1 and from a later head, and a version 2^53-1 from
   version 1 refused. Documented with the reason (a version at the ceiling would forbid every later
   revocation).
2. `jcs.Decode` refuses a `float32`, `complex64` or `complex128` anywhere in the target
   (`argument=v reason=Inexact number target`); `{"F":16777217}` into a `float32` field is refused, float64
   stays.
3. It also refuses a struct field with the `,string` option (`String option target`; every field with the
   option, whatever its kind, and `json:"-,string"` too, which names a field called `-`) and a `json.Number`
   target (`Number target`, matched by exact type: an `any` still receives `json.Number`). `[]byte` fields are
   documented as one reading per document (standard base64 of the hashed text; not one document per value).
4. A zero `Expected.EvidenceHash` is `ErrInvalidCall` (**`argument=want.EvidenceHash`**, see the questions) in
   step 1, before the receipt is read; `Statement.Bytes` refuses a zero `ArgsHash` or `EvidenceHash`
   (`Statement.ArgsHash`, `Statement.EvidenceHash`); `ParseReceipt` refuses either as `ErrMalformed` part
   `statement` reason `Zero hash` (after the length check). This reverses round 1's item 13 for
   `EvidenceHash`; the doc comment of `Expected.EvidenceHash` and the package doc are fixed.
5. A `Manifest` records the genesis digest of the verifier that opened it (set in the body rules, so a
   result of `OpenGenesis` and of `Next` both carry it); `Verify` refuses another genesis as `ErrInvalidCall`
   `argument=trust`, `Next` as `argument=m`. A second verifier of the same `Config` (the replay at start) is
   unaffected.
6. `NewVerifier` refuses a well-formed RP ID of one label and an https origin host of one label as `Single
   label` (a malformed name keeps its old reason; the port is judged before the label count), and a `MaxTTL`
   under 10 seconds as **`Below the minimum`** (0 still takes the default; negative stays `Negative`).
7. `OpenGenesis` and `Next` document the envelope cost (a 512 KiB envelope parsed before any signature is checked; **measured later at 103 MiB
   allocated and 62 to 70 MiB peak, not "about 40 times its size"**, see "Pre-pilot security audit (Fable)"; the caller bounds size and concurrency);
   `doc.go` says the body is at most about 384 KiB (512 KiB x 3/4, less the signatures) in "The manifest" and
   "Limits" (the two places that gave a body limit). The 40x figure is the lead's, not measured here.
8. `Next` documents that it keeps no state and must not be called twice on one predecessor with different
   successors; the design's residual risk 9 says the same.
9. `ArgsHash` and the fault list of `doc.go` say `Null` is refused by `ArgsHash` and `CanonicalizeArgs` too;
   `Approval.Nonce` is now a **copy** (`slices.Clone`) of `Statement.Nonce` (tested), one more small allocation
   per `Verify`.
10. The design is brought in line (five tags, Unicode simple folding, noncharacters, threshold cap 16, version
    step, dropped pairs, null, `Decode`'s refusals, `MaxTTL` minimum, single label, genesis binding, zero
    hashes) in the edited sentences and a "Changes after review" section at its end; "Open for the founder" is
    unchanged (`git diff` shows no changed line in it; item 10 there still says "Maximum TTL 5 minutes by
    default, at most 15", the minimum is in "Changes after review").

Blind tests edited (the only edit to `blind_test.go` in this round): `TestBlindNewVerifierRefusals` asserted
that `https://localhost` is an acceptable origin ("a lone ASCII host"); item 6 reverses that, so it now
asserts `ErrInvalidConfig reason=Single label` for it (the `:8443` origin it was paired with stays valid).
`TestBlindVerifyCallBugs`'s zero-`EvidenceHash` case accepts `ErrInvalidCall` or `ErrMismatch` and needed no edit.

## Verification of fix round 2 (third Opus review) and the lead's last fix

A fresh Opus verified every item of both ruling files: each one fixed, documented, and caught by a test
(34 one-line reverts, every one failing a test); no blocker or important finding left. Two minor ones:
- **A decoder promoted from an embedded field** (`struct{ Base; Amount int64 }` with `Base` having an
  `UnmarshalJSON`) made `encoding/json` call `Base`'s decoder for the whole struct and leave `Amount`
  zero with no error. Fixed by the lead: `Decode` refuses such a target (`ErrInvalidCall`, reason
  `Promoted decoder`), with a test seen failing first.
- **`Decode` matched names regardless of case** (`{"NAME":"x"}` filled `json:"name"`). Superseded by
  security review I-1: `Decode` now refuses a member whose name is not byte-equal to its struct field's
  JSON name (`ErrInvalidArgs`, reason `Name not exact`; a member that matches no field stays `Not
  decodable`), by walking the parsed document beside the target type before `encoding/json` reads it.
  Tests in `tests/units/approvals/jcs/decode_names_test.go` (seen failing first), `FuzzDecodeExactNames`.
  Two existing tests (`decode_readings_test.go`) had relied on the folding and now name their fields.
  Round 1 left a residual note here, "a name the check cannot place is refused, never filled"; it was
  **false on Go 1.27**, where `encoding/json` runs on json v2 in v1 mode and read some tags another way
  (an invalid tag name, a name with a currency symbol or a combining mark, `,embed` on a struct or a map,
  an embedded `UnmarshalJSONFrom`), so the same document filled another field there than on Go 1.26. The
  rule now, round 2 (security review I-1, validator's findings): the field set is computed the way
  `encoding/json` v1 computes it, and `Decode` refuses at the type level (`ErrInvalidCall`, `argument=v`)
  every tag the two readings could part over, so v1 and v2 were meant to have the same
  fields under the same names for every accepted type (claimed too strongly: see round 3 below): a tag name that is not a valid v1 tag name is `Tag name`; a tag option
  other than `omitempty` and `omitzero` is `Tag option` (`,string` keeps `String option target`; the tag
  `-` and the name `-` given by `-,` are fine); a type with a method named `UnmarshalJSONFrom`, anywhere
  in the target and with no exception, is `Streaming decoder` (Go 1.26 never calls it, Go 1.27 does).
  A member's name is compared after unescaping (`{"\u0061mountMinor":1}` is `amountMinor`). Tests in
  `decode_tags_test.go` (each reproduction, the option list, dominance deciding which type is walked, one
  type embedded twice at one level, a recursive embedded pointer with a timeout guard) and
  `decode_differential_test.go` (4,000 types generated with `reflect.StructOf`; every name `Decode`
  accepts fills the field `encoding/json` writes under that name, and every name it writes is accepted),
  all run on both `GOEXPERIMENT` settings. Mutation check in a scratch copy: the four mutants that
  survived round 1 and one per new refusal, all killed.
  **Round 3** (security review I-1, validator's findings on round 2, which failed). The sentence "for
  every type `Decode` accepts, v1 and v2 have the same fields under the same names" was **false** and
  is withdrawn here and in `decode.go`, `jcs/doc.go`, the design and the review's Follow-up. Findings:
  **B1**, an unexported embedded struct with a tag name (``struct{ inner `json:"in"`; In Other }``) is
  dropped by json v2 when its type has any marshal or unmarshal method (`MarshalJSON`, `MarshalText`,
  one promoted from its own embed, a pointer receiver) or `IsZero` with `omitzero`, so `{"in":{"X":7}}`
  filled `inner.X` on Go 1.26 and `In.X` on 1.27; **m1**, an unexported embedded pointer to a struct
  (``struct{ *innerP `json:"in"` }``, or a tagged pointer to itself) panics in `Decode` on both settings
  (reflect `Set` on an unexported field; untagged, it is an error on both); **I1**, `struct{ T time.Time }` with `"2024-01-01T00:00:00` plus
  backslash-u005a plus `"` was accepted on 1.27 (v2 unescapes before it parses a time) and refused on
  1.26 (`time.Time.UnmarshalJSON` parses the raw bytes), so a signed document could fail on an executor
  of the other toolchain; **I2**, mutants survived (`checkTag` skipped for anonymous or for unexported
  embeds, the streaming check limited to struct kinds, `json:"-"` fields not skipped, an unexported
  non-struct embed kept in the name set); **m4**, the docs' claim above. The differential test could not
  see B1 (`reflect.StructOf` builds no unexported embed and no method). Fixes (lead's rulings): an
  unexported embedded field whose tag has a name is `ErrInvalidCall` `reason=Unexported embed tag`, and
  an unexported embedded pointer to a struct, tagged or not, is `Unexported embed pointer`; a panic
  while decoding is recovered as `reason=Decoder panic` (never the panic's text); `encoding/json` is
  handed the **canonical bytes** of the parsed document (the ones `ArgsHash` hashes), so a document has
  one byte form whatever its spelling, and a `json.RawMessage` or a custom `UnmarshalJSON` receives the
  canonical bytes of its member (`{"b":1,"a":2}` arrives as `{"a":2,"b":1}`; docs that said "the bytes
  of that member" are corrected; the `[]byte` case still holds: the canonical form keeps an escaped line
  feed as the escape, `encoding/json` unescapes it and the base64 decoder skips it). Tests:
  `decode_embeds_test.go` (every B1 variant with declared types, the pointers, the panic, one test per
  I2 mutant), `decode_canonical_input_test.go` (the time cases on both settings, `RawMessage` and custom
  decoders) and `decode_golden_test.go` (a table of declared named types, each with generated documents,
  checked against by-hand expectations that both settings must meet: it cannot compare two settings in
  one binary, so the expectation is the golden value). Before the fix 7 test functions failed on the
  default setting and 8 on `GOEXPERIMENT=nojsonv2` (the time cases fail only there, where `Decode`
  read the raw bytes the way 1.26 does); after it all pass on both. Mutation check in a scratch copy
  (nine mutants: each of the I2 ones, the two new refusals, the recover, raw bytes instead of
  canonical), all killed on both settings. **Scope of the guarantee**: Go 1.27 default and
  `GOEXPERIMENT=nojsonv2`, for the types and spellings the tests declare and generate; Go 1.26 is assumed
  equal to `nojsonv2` and is verified by the coordinator with `-race`; types decoded by another
  package's own methods are their author's.
  `FuzzDecodeAgreement` is unchanged, but `Decode` now reads the canonical bytes, so it ran for 10 minutes on
  Go 1.27 default after the fix: 47,187,587 executions, no finding (log kept outside the repository).

`just check` (whole repository) exited 0 after fix round 2.

A fourth Opus review of the lead's own commits (`2aa1645`, `e33362e`, `817d3ef`) found nothing blocking
or important: the "Promoted decoder" refusal holds for every embedding it tried (value and pointer
receivers, interfaces, two levels, generics, unexported, cancelling pairs). Its minor findings, fixed by
the lead with a test seen failing first: a map key type with its own `UnmarshalText` could read two members
as one key (`{"k":1,"k ":2}` → one entry), now refused (`Map key decoder`); `Decode`'s doc now lists the
promoted-decoder rule and says a custom decoder that calls `encoding/json` itself loses every guarantee.

## Deviations from the design and plan, and why

Method:
- Code before tests from Task 3 on (above); `manifest.go` in Task 5's commit.

API additions or changes:
- `jcs.CanonicalizeArgs` is extra: `ArgsHash` must return `ErrInvalidArgs` with the reader's reason, and
  `fault` offers no way to read a pair back from `jcs.Canonicalize`'s `ErrMalformed`.
- `jcs.Decode` returns `ErrInvalidCall` (not exposed by `jcs`) for a target that is not a non-nil pointer.
- `jcs.Value` has the accessors `Kind`, `Bool`, `Int`, `String`, `Items`, `Members`, `Lookup`, and
  `Kind` constants, which the design left as "kind and payload".
- `Statement.Bytes` returns `ErrUnsupportedSuite` for another suite and `ErrInvalidCall` (pair
  `argument`, `Statement.<Field>`) for any other broken field; the design did not name the codes.

Departures from the letter of the fix-round rulings (all stated, none hidden):
- Item 9: the "version lower" row of `TestNext_Refusals` was **removed**, not made lower (nothing valid is
  lower than a version 1 head); `TestNext_VersionLower` covers it from a version 3 head. The "a signature
  by a revoked key" row of `TestNext_Refusals` still names a revoked **approver**; the revoked **admin**
  is its own subtest of `TestOpenGenesis_Refusals` and `TestNext_RevokedAdminCannotSign`.
- Item 3 changes an observable: the `version` pair is gone from `Genesis digest mismatch` and from
  `Next`'s signature reasons. The lead should confirm this is wanted.
- Item 6: the `ErrSignature` half was a no-op (step 7 comes before step 8, so the key is always listed).
- `jcs.Value.Canonical` is a new export, added for item 3.

Rules stricter than the design (each: "when in doubt, refuse"):
- `jcs` refuses member names equal under **Unicode simple folding** (what `encoding/json` matches by,
  `bytes.EqualFold`), not only ASCII: `"k"` and U+212A (Kelvin sign), `"s"` and U+017F (long s) collide.
  A test shows `encoding/json` would read both into one struct field.
- `webauthn` caps the client data at 4096 bytes itself, and returns `ErrInvalidCall` for an empty
  challenge, RP ID or origin list, and for a key with a nil coordinate (found by the review: it panicked
  inside `crypto/ecdsa`).
- `webauthn` does **not** check the reserved flag bits (RFU1, RFU2): section 7.2 does not ask, and a later
  revision may give them a meaning. Documented in `webauthn`'s doc. Say so if the founder prefers refusing
  them.
- `jcs.Decode` refuses what the design did not name: arrays and non-string map keys in the target, `null`
  in the document, and it does not merge into a preset `*v`. `jcs.Value.Canonical` is a new exported
  method. The reader also refuses noncharacters (RFC 7493 section 2.1), which fails closed a client data
  that carries one.
- Fix round 2: `Verify`'s zero-`EvidenceHash` argument is `want.EvidenceHash` (the ruling wrote
  `EvidenceHash`; step 1's other arguments are `want.Host`... so this follows them), and the config reason for
  a `MaxTTL` under 10 seconds is `Below the minimum` (the ruling wrote lower case; the list's `Above the
  maximum` is capitalized).
- Fix round 2: `Approval.Nonce` is copied (the ruling allowed either that or documenting the sharing).
- Fix round 3, item 1 (lead's ruling, a design change): `Expected`'s Atta binding is all or none. `Nonce`,
  `IssuedAt` and `ExpiresAt` are all set or all unset; a partial `want` is `ErrInvalidCall` in step 1, before
  the receipt is read, with `argument` the first unset one in the order `want.Nonce`, `want.IssuedAt`,
  `want.ExpiresAt`. This answers question 5 of the audit round. Tests: `TestVerify_AttaBindingIsAllOrNone`
  (none and all three accepted; nonce only, nonce + issuedAt, times only, each time alone, nonce +
  expiresAt refused with the argument above; refused before the receipt is read and after the other input
  checks). The two subtests of `TestVerify_Mismatch` that bound `expiresAt` alone and `issuedAt` alone became
  those refusals; the stretched-lifetime scenario is kept with all three set (`ErrMismatch field=expiresAt`);
  every existing test that set a `Nonce` alone now sets the three (`attaBind`). `blind_test.go` changed: the
  three cases that set `want.Nonce` alone (two mismatches and the accepted one) now set the nonce and the
  times of `blindStatement` (`blindBind`), asserting the same results. `FuzzVerifyFields` expects
  `ErrInvalidCall` when the fuzzed `want.IssuedAt` or `want.ExpiresAt` is `time.Unix(-62135596800, 0)`, the
  zero `time.Time`, which `Verify` reads as unset (item 2; two committed seeds that failed before).
- `ErrTTLTooLong` has **no** `maxTTL` pair (the design's table lists one; the hard rule that no pair holds a
  setting's value wins).
- `Verify` returns `ErrInvalidCall` for a nil verifier, a zero `now`, and a `trust` manifest of another
  deployment; step 6 checks `expiresAt > issuedAt` (`ErrMalformed`, part `statement`, reason `Lifetime not
  positive`) **first**, so that case does not depend on the clock; an empty non-nil `want.Nonce` is a
  mismatch, not "unset".
- `NewVerifier` also refuses an origin with the default port (`https://host:443`, which a browser never
  writes), an RP ID or origin host whose last label is all digits (an IP address), and an Android hash that
  is not canonical base64url.
- Manifest: the reason list is mine (the plan said to fix one); a key's `uses` may change between
  versions (ID, algorithm and public key may not); a signature from any key that is not an active admin of
  the signing set refuses the whole manifest.

Tests:
- Three tests use `ecdsa.GenerateKey` (key-count limit, the 17-administrator threshold test, a P-384 key) and the benchmark derives its keys by
  SHA-256 of a constant, instead of a `testKey...` constant each; none protects anything.
- Signed fuzz seeds come from `f.Add` at run time, not from `testdata/fuzz`: Go 1.26 ECDSA signatures are
  randomized. `testdata/fuzz` holds only the unsigned `jcs` seeds.

## Questions for the lead

1. The two test-double packages make five boxes in the picture instead of three (section 2). Keep, move,
   or skip `internal` in `tools/progress`?
2. `webauthn` ignores the RFU bits (now documented): refuse them?
3. Unicode simple folding in the strict reader instead of ASCII (above): confirm, since it also refuses
   a document whose names the design would have accepted.
4. Should `jcs.Parse` expose its reasons as exported constants (today they are fixed strings in
   `doc.go` and tests)?
5. `FuzzParseReceipt`'s unexplained failed run: the lead's 10-minute rerun was clean (see Fuzzing); anything
   more?
6. (Resolved in `2aa1645`: `ArgsHash` and `CanonicalizeArgs` refuse `null` like `Decode`.)
7. (Resolved in `2aa1645`: `Decode` does not look inside a type with its own `UnmarshalJSON` or
   `UnmarshalText`, such as `uuid.UUID`; its own decoder reads it and is its author's to make faithful. Round 2
   keeps that order: a type with its own decoder is skipped first, so a float32-kind type with its own
   `UnmarshalJSON` is not refused; `json.Number` is refused because it has no decoder of its own. Only the
   `,string` tag is judged before the field's type is walked, so it is refused whatever the field's type.)
8. Fix round 2, item 4: the argument of the zero-`EvidenceHash` refusal is `want.EvidenceHash`, not the
   ruling's `EvidenceHash`, to match `want.Host` and the others. Say if the bare name was meant.
9. Fix round 2, item 6: the new `MaxTTL` reason is `Below the minimum` (the ruling's `below the minimum`,
   capitalized like the rest of the list).
10. Fix round 2, item 6: `localhost` is no longer an RP ID or an origin host, so a developer needs a
    two-label name (`app.localhost`, a hosts entry); the design already refused `http://localhost`. Intended?
11. Fix round 2, item 3: `,string` is refused on every field that carries it, including kinds where
    `encoding/json` ignores it (a `[]string` field, say), the stricter reading; and complex kinds are refused
    although `encoding/json` cannot decode into them at all (they would fail as `Not decodable`).

### The lead's rulings on these questions (2026-12-02)

1. Five boxes stay: the test doubles' own tests are tests. `tools/progress` and the `justfile` are shared
   files this branch does not touch; whoever merges may teach `tools/progress` to skip `internal`.
2. RFU bits stay ignored: §7.2 checks none of them, and §6.1 only tells authenticators to send zero.
3. Unicode simple folding confirmed: it is what Go 1.26's `encoding/json` folds (round 2 enumerated
   all 1487 pairs), and refusing more fails closed.
4. No exported reason constants in v1; the reasons are a closed list in `go doc`.
5. The first failed `FuzzParseReceipt` run stays unexplained. Machine load is a hypothesis, not a
   finding; since then it ran clean for 10 minutes (29.6 M execs) and twice for 2 minutes.
6, 7. Resolved (above).
8, 9, 11. Accepted as done.
10. Moved to the founder (item 16 below).

After the third review the lead also checked `vectors.json` with RFC 8785's Appendix A ECMAScript
canonicalizer under Node 24 (9 vectors: canonical forms, `ArgsHash`, statement bytes and challenges, no
mismatch) and the Go canonical form against §3.2.3's sorting example (same order as the RFC).

## Pre-pilot security audit (Fable)

A read-only audit by Claude Fable 5.2 (2026-12-03; its actions and the lead's rulings are in
`.superpowers/approvals/security-audit-fable.md`) found no false approval and no second reading: 135
single-line mutants (10 survivors, 6 real boundary gaps), 20,000 random member sets ordered as
`utf16.Encode` does, and 49,645 random documents equal to an independent JavaScript canonicalizer. What
blocks the pilot is outside the code: the founder's ruling on residual risk 1 (D1, items 20 below), the
app's TypeScript port (D2), and the caller-side records in Atta and Host (D3, D4), unbuilt and
unreviewed. Done on this branch, tests first, one commit per action:

| Action | Commit | What it became |
|---|---|---|
| S1 | `ce3ec12` | `Expected.IssuedAt` and `Expected.ExpiresAt` (`time.Time`, zero is unset; Host leaves them zero). Step 5 compares each when set, in whole seconds, after the nonce: `ErrMismatch` `field=issuedAt`, then `field=expiresAt`. Tests (`TestVerify_Mismatch`): a receipt shifted 30 days is refused on `issuedAt`; a lifetime stretched from 2 to 5 minutes on `expiresAt` alone; each field set alone (both superseded by fix round 3, item 1: the binding is all or none); equal times and sub-second differences accepted; unset behaves as before. Docs: `Expected`, `Verify`, `doc.go` (the `field` list), design step 5 and "Changes after review", the ERRORS paste in section 4 (the `91903` row). |
| S8 | `2583e7f` | An https origin whose host is neither the RP ID nor ends in `"." + RPID` is refused with `ErrInvalidConfig` `reason=Invalid origin` (no new reason: the closed list and the ERRORS paste do not change). The label count is judged first, so `https://localhost` stays `Single label`. Android origins are exempt. Tests: `https://evil.example.net` and `https://notexample.org` (RP ID `example.org`) refused; `https://app.example.org`, `https://example.org`, a deeper subdomain with a port accepted. Four existing `config_test.go` fixtures had an origin outside their RP ID and were moved inside it (`a.b:3000` with RP ID `a.b`, the 16 origins and the 17 under `.mejia.example`, the hyphen-and-digits RP ID); `blind_test.go` is unchanged. Founder item 22 below. |
| S9 | `bd82a48`, fix `0993b4f` | `FuzzVerifyFields` (`tests/units/approvals/fuzz_test.go`): one field of the statement or of `Expected` replaced (deployment, host, proposal, capability, jobVersion, argsHash, evidenceHash, nonce, issuedAt, expiresAt, suite), the receipt re-signed by the test authenticator with the right key, refusal exactly when the field differs (the named `ErrMismatch`, `ErrUnsupportedSuite`, `ErrInvalidCall` or `ErrMalformed`), acceptance when equal; nonce and times are bound in `want`, as Atta binds them. Each of the ten comparisons and the suite check, dropped in a scratch copy, makes its seeds fail (11 mutants, 11 killed). `jcs.FuzzDecodeAgreement` (Decode into `any`, re-marshal with `encoding/json`, canonicalize, equal to `Canonicalize(doc)`) and `jcs.FuzzCompareUTF16` (canonical member order against `utf16.Encode`; a byte-order comparison in a scratch copy fails two seeds). Seeds are `f.Add` in the files. Runs below. |
| S6 | `3b434d8` | Tests only. Mutants of the six audited lines, in a scratch copy (`.superpowers/approvals/s6-mutants-before.txt` and `-after.txt`): before, 11 of 16 variants survived; after, 15 are killed and one is equivalent (below). Inputs: `9223372036854775808`, `18446744073709551617` and `-9223372036854775808` (`Number out of range`); `\ud800\udbff`, `\ud800`, `\udc00`, `\udfff`, `\udbff`, `퟿\udc00` (`Lone surrogate`), and accepted pairs `𐀀`, `𐏿`, `􏰀`, `퟿`; `"uses":["admin","admin"]` (`Invalid uses`); an RP ID of 253 bytes accepted and of 254 refused; `MaxTTL` 10 s − 1 ns `Below the minimum`. |
| S4 | `35c6f25` | `vectors.json` gains a `refused` section (`{name, doc or docHex, maxBytes, reason}`: 34 documents, every reason of the reader's closed list and `Null` at least once; non-ASCII documents, the BOM and invalid UTF-8 as hex) and a third statement whose text fields hold `/ < > & ~ !`. The generator refuses to write a reason the package does not give; `TestVectors_RefusedAreRefusedWithTheirReason` checks every document read back from the file against `jcs.Parse` and `jcs.CanonicalizeArgs`, and `TestVectors_RefusedCoverEveryReason` fails when a reason has no vector. After `-update` the diff is additions plus the description line. |
| S5 | `857921b` | "About 40 times its size in transient memory" was wrong. `tests/bench/approvals/memory_test.go` (`TestEnvelopeMemory`, skipped under `-race`) parses a 512 KiB envelope of one value per two bytes through `jcs.Parse`, `OpenGenesis` and `Next`: total allocation (`runtime.MemStats.TotalAlloc` delta) 102.9 MiB for `[1,1,...]` (206 times) and 65.2 MiB for `[[],...]` and `[{},...]` (130 times); peak heap (highest `/memory/classes/heap/objects:bytes` seen by a sampler goroutine every 50 µs, minus the heap before the call after a forced GC, best of five) 61.7 to 70.2 MiB for `[1,1,...]` (about 120 to 140 times) and 32.6 to 49.2 MiB for the others over several runs. Go 1.26.0, GOMAXPROCS 10, GOGC default. The three sentences in `manifest.go` (twice) and `doc.go` say so. |
| S2, S3, S7 | `f7f8ccc` | Docs and two pinning tests. S2: residual risk 1 and the "compromised Atta" row now cover manifests (design and `doc.go` "The manifest"). S3: risk 9 and `Next`'s comment say a since-revoked admin key can still sign a successor of an older manifest; `TestNext_ARevokedAdminCanStillSignASuccessorOfAnOlderManifest` reproduces the audit (real version 2 revokes `k_a2` and `k_a3`; the forged version 2 adding `k_evil` is refused at the real head, accepted on the genesis, and `k_evil`'s approval verifies). S7: `Approval.NonceRetention` and `Verify` (margin or refuse when the clock is behind; compare-and-set; `now` is the verifier's own), `doc.go` "Verify and what the caller records", and `jcs.Decode` (`[]byte` has several documents per value, `json.RawMessage` loses the guarantees; `decode_readings_test.go` pins both). |

### Fuzz runs (S9)

Each target ran alone from a `git archive` snapshot (so edits in the worktree never reached a run), from
`.superpowers/approvals/run-fuzz.sh`, one `go test -run '^$' -fuzz '^<Target>$'` at a time; the full engine
output of each is `.superpowers/approvals/fuzz-<Target>.log` and the exec counts below are the last
`execs:` line of each log. Apple M5, 10 workers.

| Target | Snapshot | Duration | Execs | Findings |
|---|---|---|---|---|
| `FuzzVerifyFields` | `bd82a48` | 10 min | 46,773,823 | none (555 corpus entries). It ran while S6's mutants and S5's measurement used the machine. |
| `FuzzDecodeAgreement` | `bd82a48` | 2 min 8 s | not read: stopped by its own failure | 1 finding, **a bug in the target, not in the package**: `encoding/json` writes six bytes (`\u003e`) for each of `< > &`, so a 2,900-byte string re-marshals past the 16 KiB limit the target reused, and `Canonicalize` refused it. Log: `fuzz-FuzzDecodeAgreement-run1-failed.log`; input kept in `fuzz-found-FuzzDecodeAgreement-run1/`. Fixed in `0993b4f` (re-canonicalize with `8*limit`) with a 3,000-byte seed that fails before and passes after. |
| `FuzzDecodeAgreement` | `0993b4f` | 10 min | 280,727,353 | none |
| `FuzzCompareUTF16` | `bd82a48` | stopped at 7 min 0 s by a restart of the T3 server | 114,395,230 | none before it stopped (`fuzz-FuzzCompareUTF16-run1-interrupted.log`) |
| `FuzzCompareUTF16` | `0993b4f` | 10 min | 243,351,644 | none |
| `FuzzParseReceipt` | `0993b4f` | 30 min | 572,097,929 | none |
| `FuzzDecodeExactNames` | `65fb186` | 10 min | 20,926,456 | none (security review I-1; run on a Windows machine, Go 1.27.4, while another job used it, so the rate is lower than the rows above). With the check disabled in a scratch copy, 11 of the 14 new `TestDecodeNames_*` tests and 7 of its 12 seeds fail (the rest accept exact names). |
| `FuzzManifestReview` | `7dda188` | 10 min | 1,580,948 | none (security review I-2; a `git archive` snapshot on the same Windows machine, Go 1.27.4 default, 8 workers, while mutants ran beside it; the rate is low because every input is signed twice by the test authenticator, so the figure is executions of a signed `Next` and a `Review` each. 160 corpus entries in the cache, none written to `testdata/fuzz/`; log kept outside the repository) |

After the findings above, the last run of each of the four targets passed with no finding and no new
corpus file under `testdata/fuzz/`. The engine's early failure of the first `FuzzParseReceipt` run
(question 5) did not recur in any of these runs. A detail of the first script: it recorded `exit=0` for
the failing `FuzzDecodeAgreement` run (it read `$?` after a command substitution); the logs, not that
column, are the record, and the script was fixed for the second round.

### One-hour fuzz runs (2026-12-04)

The auditor's recommendation, done. Snapshot `1a64844` (`git archive` of `approvals`, `fault` and
`tests/units/approvals`) on an otherwise idle Linux VM (instance-20261130-2315: Oracle Cloud, 2 arm64 CPUs,
10 GB, Go 1.26.0 linux/arm64, so 2 fuzz workers). The script ran the unit tests first (all passing on
Linux), then each target alone, `go test -run '^$' -fuzz '^<Target>$' -fuzztime 1h`, in series from
2026-12-03 22:09 to 2026-12-04 08:09 UTC. Full logs, `summary.tsv` and the script are in
`.superpowers/approvals/fuzz-1h/`; execs are the last `fuzz: elapsed` line of each log.

| Target | Package | Execs | New corpus entries | Exit | Findings |
|---|---|---|---|---|---|
| `FuzzParseReceipt` | `approvals` | 114,755,779 | 308 | 0 | none |
| `FuzzVerify` | `approvals` | 99,896,448 | 298 | 0 | none |
| `FuzzManifest` | `approvals` | 82,814,688 | 272 | 0 | none |
| `FuzzVerifyFields` | `approvals` | 28,473,342 | 480 | 0 | none |
| `FuzzParse` | `jcs` | 166,909,766 | 316 | 0 | none |
| `FuzzCanonicalize` | `jcs` | 154,378,808 | 499 | 0 | none |
| `FuzzDecodeAgreement` | `jcs` | 161,398,474 | 459 | 0 | none |
| `FuzzCompareUTF16` | `jcs` | 128,755,241 | 288 | 0 | none |
| `FuzzClientData` | `webauthn` | 40,497,092 | 298 | 0 | none with coverage guidance; a run without guidance failed in seconds (security review S2-2, fixed in `c6e8f08`) |
| `FuzzAuthenticatorData` | `webauthn` | 36,917,337 | 9 | 0 | none |

Every log ends `PASS` / `ok`; no log has a `FAIL` line; no file was written under any `testdata/fuzz/`
during the run (the script copied the two existing `jcs` seed directories as `found-*`; they are the
committed seeds, byte-identical). The early engine failure of the first build's `FuzzParseReceipt` did not
recur. Exec rates are lower than the Apple M5 runs (2 workers against 10); `FuzzManifest` spent its first
seconds at a few execs per second (baseline signing) before reaching tens of thousands per second.

### Test counts after the audit

From `go test -race -count=1 -v` on 2026-12-03 (Go 1.26.0), all passing: `tests/units/approvals` 110
functions, 667 with subtests (three `FuzzVerifyFields` seeds skip on purpose: a want-side hash or nonce of
a length the call refuses); `tests/units/approvals/jcs` 27, 326; `.../webauthn` 12, 127; `.../internal/authn`
4, 4; `.../internal/fixture` 3, 3. `tests/bench/approvals` passes (`TestEnvelopeMemory` skips under
`-race`; run without it for the figures). `just check` from the worktree root passes
(`.superpowers/approvals/just-check-4.log`). The "Results" table at the top of this file is as of fix round 2.

### Test counts after the security review's I-2 (2026-12-04)

From `go test -count=1 -v ./...` on Go 1.27.4 windows/amd64, default setting, all passing (the same
counts on `GOEXPERIMENT=nojsonv2`, which passes too): `tests/units/approvals` 120 functions, 764 with
subtests (nine new: eight `TestReview_*` and `FuzzManifestReview`; 38 of the functions are blind tests,
and three seeds skip on purpose); `tests/units/approvals/jcs` 73, 538; `.../webauthn` 12, 127;
`.../internal/authn` 4, 4; `.../internal/fixture` 3, 3. The "Test counts after the audit" above are as
of 2026-12-03 and the `jcs` rows grew with security review I-1.

### Security review follow-up: I-2, I-3, M-5, M-6, M-7 (2026-12-04)

Ruled by the lead after the pre-pilot security review (`docs/superpowers/reviews/2026-12-04-approvals-security-review.md`).
Tests first, then code, then docs; commits `e55024c` (tests, red: the units module did not compile),
`7dda188` (code) and the docs commit that follows them.

**Code (I-2): `Manifest.Review`.** The package stays verify-only.

```go
func (m *Manifest) Review(body []byte) (Change, error)

type Change struct {
	FromVersion, ToVersion     uint64
	FromThreshold, ToThreshold int
	Added       []AddedKey   // ID, Uses (["admin","approve"] subset, that order), Fingerprint, Revoked
	Revoked     []string     // keys active in the head and revoked in the body
	UsesChanged []UsesChange // ID, From, To
	Challenge   [32]byte     // SHA-256("g3deon.approvals.v1.manifest\x00" || body), what Next verifies
}
```

`Review` parses an unsigned successor body with the same reader and applies every body rule `Next`
applies (deployment, canonical form, version greater and at most 1000 above, `previous` the head's
digest, threshold, no key removed, reactivated or changed, no public key reused, at least two active
administrators, a threshold within them, uses), and checks no signature. `Next` was refactored so both
call one function, `(*Manifest).successor`: `Next` = envelope, signatures, `successor`; `Review` =
`successor` plus the description. `readBody` and `bodyRules`, which were methods of `Verifier` only to
reach its deployment and genesis, are now plain functions of those two values, which a `Manifest`
already holds. The challenge is `bodyChallenge`, the function `checkSigners` uses; nothing is
duplicated. Faults are `Next`'s, same `reason` and `version` pairs; `m` nil is `ErrInvalidCall`
(`argument=m`).

Deviations from the ruling, each stated:
- **`UsesChanged` is in `Change`**, which the ruling did not list. A body may change a listed key's uses
  (the code and a `TestNext_Valid` subtest allow it), so an approver can become an administrator
  without being "added", and the review's own recommended action names "uses changed". Without it a
  `Change` would not describe the body exactly.
- **`AddedKey.Revoked`** says a key is listed already revoked (allowed, harmless); it is then in
  `Added`, not in `Revoked`.
- **A body of 0 bytes or over 512 KiB is `Invalid body encoding`** from `Review`, with no version pair,
  as the envelope that carried it would be (`Next`: `bytesOf` 1 to 512 KiB). A body over about 384 KiB
  cannot travel inside a 512 KiB envelope at all, where `Next` says `Too long`; the fuzz target keeps
  inputs at or under 64 KiB, so that difference is outside its comparison and documented here.
- **The genesis is not covered**: it has no head. The design's genesis ceremony compares digests and
  fingerprints by voice instead. A `ReviewGenesis` could be added if the founder wants one.
- **Fingerprint**: the plain SHA-256 of the 65-byte uncompressed point, lowercase hex, with no domain
  tag (what a person can recompute with any tool); it is a display value, not signed.

Tests (`tests/units/approvals/manifest_review_test.go`, `FuzzManifestReview` in `fuzz_test.go`):
- A valid successor gives the exact `Change` (two keys added with fingerprints, a revocation, a uses
  change, threshold 2 to 3, version 1 to 5), and signatures over `Change.Challenge` are accepted by
  `Next`, which returns the version the `Change` named; signatures over another body's challenge are not.
- A table of 42 bodies that `Next` refuses for a body reason (the rules of `TestManifest_BodyRules` and
  `TestNext_Refusals`, plus version jump, threshold 1 and 17, an empty body): `Review` returns the same
  fault, and `Next` on the same body with valid signatures returns the same text. A table of accepted
  bodies runs through both. Change cases: nothing changed, a revocation, an already revoked key not
  reported, a key added revoked, uses order, admin stripped, a later head; a nil manifest; no signature
  needed; faults hold no key, fingerprint or body bytes.
- `FuzzManifestReview`: a mutated body, signed by the test authenticator with the head's two
  administrators; `Review` and `Next` must both accept or both refuse with the same fault, and an
  accepted body's `Change` names `Next`'s version and the challenge of the body. Seeds by `f.Add`.
  **10 minutes on the default setting, 1,580,948 executions, no finding** (table above).
- Before the code, the units module did not compile (`Review`, `Change`, `AddedKey` and `UsesChange`
  undefined); after it, all the tests pass on Go 1.27.4 default and `GOEXPERIMENT=nojsonv2`.
- **Mutation check** in a scratch copy of the committed code, one body rule dropped at a time from the
  shared function, the `Review` tests and the `Next` tests (`TestNext*`, `TestManifest*`,
  `TestOpenGenesis*`) run for each: 11 mutants (version not greater, version jump, `previous`, key
  removed, key changed, key reactivated, threshold above the admins, the minimum threshold, duplicate
  public key, wrong deployment, canonical body), **all 11 killed by both suites** (the `Review` suite by
  `TestReview_RefusesWhatNextRefuses` in every case, and by `TestReview_OnALaterHead` and
  `TestReview_ErrorsNeverHoldTheSecrets` in two). The first run of two mutants did not compile (an unused
  variable), so they were redone in a form that compiles and then killed.

**Design (I-2, I-3, M-5, M-6, M-7)**, in `docs/superpowers/specs/2026-12-02-approvals-design.md`:
a new section "Manifest signing and enrollment" (eight requirements, the genesis ceremony and the
procedure for each later manifest); the threat table's rows **G1** (who builds a body or enrolls a key)
and **G3** (the device and the passkey account) added, **G2** (who serves the app's code) added with the
boundary stated in the threat model and in residual risk 2, and the "one administrator's lost passkey"
row corrected (keys are not people, M-6); the port's display requirement (M-5) in residual risk 2;
"Open for the founder" now lists 25 items (M-7: 14 to 22 copied from this file, 23 to 25 new). `doc.go`'s
"The manifest" documents `Review` and the procedure.

Questions for the lead:
1. `UsesChanged` and `AddedKey.Revoked` are additions to the ruled `Change`; keep or drop?
2. Is a `ReviewGenesis` wanted? Today the genesis ceremony relies on digest and fingerprint comparison
   by voice and on each administrator listing the body's keys with the tool.
3. Item 25 would be a one-line body rule if the founder accepts the reviewer's recommendation; it
   would be shared by `Review` and `Next` by construction.

### Caller requirements and founder items from the audit (D1 to D4, copied)

- **D1, founder:** login-challenge confusion covers manifests. Rule before the pilot. Recommendation: a
  dedicated RP ID for approvals and manifest signing, on an origin that never runs a login ceremony and
  is not served by Atta; at minimum, dedicated admin credentials that never log in. (Item 20 below.)
- **D2, the app (TypeScript port, required before the pilot):** its own strict reader, not `JSON.parse`
  (`vectors.json`'s `refused` section is what fails one); display and hash from the same parsed tree; show
  the canonical document; refuse a ceremony whose `issuedAt` is far from the device clock or whose
  lifetime exceeds `MaxTTL`. Observed on Node v24.19.0: a long-lived process mis-parsed `"\\n"` keys after
  a prior parse, 14 of 49,645 mismatches, none in fresh processes; browsers unverified. The executor and
  the display read member names exactly, never folded: Go's `jcs.Decode` now refuses a name that differs
  from its field's only in case (security review I-1), so a port that matched names without regard to
  case would read what Go refuses. Added by the security review: the display **escapes control, format and
  bidirectional characters visibly, in values and in names** (M-5: a right-to-left override or a NUL is
  valid, hashed as it is and would display as something else), and **the app's code is built and served
  independently of Atta** (I-3: from an origin Atta does not serve, no third-party script, a strict
  Content Security Policy; or a native app with its own release path), because a port served by the
  attacker defends nothing (founder item 23).
- **D3, Atta and Host records:** nonce set-if-absent and counter compare-and-set in one transaction with
  the decision to act; decide what a failed execution does to a consumed nonce; unique Host and
  deployment IDs per RP ID; the executor decodes exactly `Expected.Args` with `jcs.Decode`; counter rule:
  refuse, with per-key serialization in the caller (§6.1.1 names out-of-order processing). Also from S7:
  keep the nonce record past `NonceRetention` by a margin, or refuse while the clock is behind the highest
  time seen; `now` is the verifier's own clock.
- **D4, Host manifest head:** persist the head (version, digest); never call `Next` on an older manifest;
  pass the head as `trust`; pin a head checkpoint out of band beside the genesis and refuse to run until
  the replayed chain reaches it; keep at least threshold + 1 active admins. Founder: manifests have no
  expiry; decide a maximum staleness for the pilot (item 21 below). Added by the security review (I-2,
  M-6): the manifest tool each administrator uses calls `Manifest.Review` on their own device against
  their own copy of the head and shows the `Change` before anything is signed; the administrators' keys
  are one per person, on separate accounts or hardware keys (the design's "Manifest signing and
  enrollment", founder item 24).

### Pending

- Done 2026-12-04: one hour per fuzz target on an idle machine ("One-hour fuzz runs" below).
- The unexplained early `FAIL` of the first `FuzzParseReceipt` run (question 5 above) ends in the engine
  without a corpus file; the paths that do that are `worker.go` lines 141, 145, 168 and 176 and
  `fuzz.go` line 249 of the Go standard library's `internal/fuzz`. If it recurs, read those paths first: a failure with no `testdata/fuzz/<Target>/` file is the engine's, not the target's.
- **CI must run the `approvals` units module on Go 1.27 default and on `GOEXPERIMENT=nojsonv2`**
  (security review I-1, rounds 2 and 3, pending): CI runs Go 1.26 (json v1), so it never exercises json v2
  in v1 mode, which is what Go 1.27 does by default, and the guarantee of `jcs.Decode` is asserted by the
  tests only on those two settings. The module's directive is `go 1.26.0`; the tests pass here on Go
  1.27.4 on both settings. Two jobs (1.27 default and 1.27 with `GOEXPERIMENT=nojsonv2`, besides the
  existing 1.26 one) keep the golden table, the differential test and the refusals honest, and a new Go
  release needs the same two runs. Done (DEVOPS-565), and superseded: the modules now require `go 1.27.0`, the `check` job runs Go 1.27 (json v2) and the `approvals-go127` job became `check-nojsonv2`, `just check` on every module with json v1; both passed on PRs #10 and #11 (2026-12-05).
- `just progress` and `just bench-readme` (the shared files are not touched on this branch): the pictures'
  counts changed (new tests and fuzz targets) and `tests/bench/approvals` gained a memory test.

### Questions for the lead (from this round)

1. S6's ruled input `"\ud800"` for `reader.go:452` ends at line 444 (a lone high surrogate never reaches the
   low-range check), so it cannot kill a mutant at 452. I added the pairs that sit on that line's edges
   (`\ud800\udbff`, `\ud800` refused; `𐀀`, `𐏿` accepted), which kill all four
   mutants of 452. One mutant of line 460 survives and is equivalent: `u >= 0xDBFF` instead of `0xDC00`,
   because the earlier `case` already takes every `u` up to `0xDBFF`.
2. S6's `reader.go:214` also needed a number that wraps: `9223372036854775808` kills a guard loosened to 19
   digits, `18446744073709551617` (wraps to 1) one loosened to 20.
3. S8 uses `Invalid origin`, not a new reason, so the closed list, the ERRORS paste and the `go doc` header
   stay as they were. Say if `Outside the RP ID` reads better to a caller.
4. S4's `/ < > & ~ !` vector: `validText` admits printable ASCII except `"` and `\`, so all six characters
   are legal in a statement's text fields; the canonical bytes keep `< > &` raw, as the RFC says.
5. S1 leaves each time optional, as the nonce is. A caller that sets `Nonce` but not the times still has a
   statement whose lifetime the verifier does not bind; the doc says Atta sets all three. Should `Verify`
   refuse a want with `Nonce` set and the times zero? (Not done: Host's calls have none of the three.)
   **Ruled and done in fix round 3, item 1:** yes, the three are all or none (see Deviations).

## Open for the founder

As in the design's "Open for the founder", every item built on its default:

1. Login-challenge confusion: accepted risk (default), or a separate RP ID / credentials for approvals.
2. What the person sees: the app must recompute the challenge from what it displays; a TypeScript port of the
   canonical form and the statement is needed before the pilot (`tests/units/approvals/testdata/vectors.json`
   is what it is tested against).
3. Numbers in arguments: canonical integers within plus or minus (2^53-1) only; no floats.
4. Approvals inside a cross-origin iframe: refused.
5. "No roles": keys carry uses (`approve`, `admin`); one key may hold both (see item 25).
6. Android native origins (`android:apk-key-hash:`) accepted when configured.
7. `http://localhost` origins for development: refused.
8. The second factor: `factors` and the suite are reserved and refused.
9. The raw key format: a 65-byte uncompressed point (default), or also SPKI DER.
10. Maximum TTL 5 minutes by default, at most 15; clock skew 30 seconds, at most 2 minutes.
11. One Host per approval.
12. A signature counter that does not increase is refused (default), or only reported.
13. Module number 919.
14. Arguments never contain `null` (refused by `ArgsHash` and `Decode`): absent means absent. This
    constrains every capability's argument schema.
15. A manifest version may step by at most 1000 (so a version at the ceiling cannot freeze revocations).
16. Single-label hosts are refused as RP ID and origin (`localhost` included); development uses a
    two-label name such as `app.localhost`.
17. Replay and counter are the caller's: `Verify` is pure, so Atta and Host must each record the nonce
    (until `NonceRetention`) and the counter atomically with the decision to act. `Verify` alone accepts a
    replayed receipt. This is the design, not a default, and it is the first thing to check in each
    caller.
18. Fixed, not configurable (the task asked for configurable pending decisions): the second factor
    (reserved and refused), integers only, cross-origin refused, `localhost` refused. Each is a check a
    per-deployment setting could loosen, so v1 keeps them fixed; say which should become settings.
19. Superseded: `Decode` now refuses names that are not exact (security review I-1). It used to match member
    names regardless of case with the default "one reading still holds"; a member whose name differs from
    its struct field's JSON name only in case is now `ErrInvalidArgs` reason `Name not exact`. The app
    still shows the canonical arguments, and must look names up exactly (D2).
20. **Login-challenge confusion covers manifest signing** (audit D1, residual risk 1). A manifest signature
    is checked with the same RP ID, origins and `webauthn.get` as a login, so whoever issues login
    challenges for that RP ID can have two administrators sign a manifest that adds its own `approve` key
    (permanent control of a Host). Rule before the pilot. Default: accepted risk. Recommendation: a
    dedicated RP ID for approvals and manifest signing, on an origin that never runs a login ceremony and
    is not served by Atta; at minimum, dedicated admin credentials that never log in. This extends item 1.
21. **A maximum staleness for manifests** (audit D4). Manifests have no expiry, so a Host that stops
    receiving them trusts the last one for ever. Decide a maximum age for the pilot (the package has no
    clock rule for it; Host would refuse to run past it). Built on no default.
22. **Related origins are not supported in v1** (audit S8). An https origin outside the RP ID's scope
    (neither the RP ID nor a subdomain of it) is refused with `Invalid origin`; before S8 it was accepted.
    The stricter reading is the default; WebAuthn §5.11 related origins could loosen it if a deployment
    needs one, and the founder may.
23. **Open for the founder: who builds and serves the approval app's code** (security review I-3). The
    defense of residual risk 2 is code in the app, so it defends nothing if Atta, or infrastructure
    deployed with it, serves the ceremony's page (WebAuthn L3 section 13.4.8: malicious code on any origin
    in scope can invalidate every guarantee). Lead's default and recommendation: a dedicated origin
    under a dedicated RP ID (item 1), built and deployed separately from Atta, with a strict Content
    Security Policy and no third-party script; or a native app with its own release path. A gate with
    the TypeScript port (item 2).
24. **Open for the founder: the manifest signing and enrollment procedure** (security review I-2, M-6).
    Lead's default and recommendation: the design's new section "Manifest signing and enrollment" as
    written (the tool is protocol code run where Atta does not serve; each administrator runs
    `Manifest.Review` on their own device and reads the `Change`; every added key's fingerprint is
    confirmed out of band; one administrator key per person on separate accounts or hardware keys;
    threshold + 1 administrators; the genesis ceremony step by step). A gate for the first genesis.
25. **Open for the founder: one key holding both `approve` and `admin`** (security review section 6;
    extends item 5). Today allowed, and the code stays as it is. Lead's default: allowed. Reviewer's
    recommendation, recorded: refuse it for the pilot, since a passkey used every day for approvals
    should not also sign a manifest. The procedure of item 24 can enforce it (the tool refuses to
    list such a key); a code change would be one more body rule, shared by `Review` and `Next`.

The design's "Open for the founder" lists the same 25 items (security review M-7).

### After the validation of I-2 and I-3 (2026-12-04)

An Opus validator passed `084a62f`: 400,000 signed cases gave the same result and fault from the old
and new `Next`, 20,000 from `OpenGenesis`; `Review` matched `Next` on every body and an independent oracle
on every `Change`; 32 mutants, 31 killed by the unit tests. The lead closed its four minor points: a
test for a key gaining only `approve` (the surviving mutant), `Review`'s doc on size faults (the same
fault for any body an envelope can carry), the fingerprint's encoding and full comparison in the
design, and `ReviewGenesis(deployment, body)` with `Change.Digest`, `FromActiveAdmins` and
`ToActiveAdmins`, so the genesis ceremony uses the package instead of its own reader.

### Founder decisions (2026-12-04)

Daniel ruled on the open items on 2026-12-04. Where a ruling needs code, the item stays on its default
in this branch until that work lands (listed as pending in the handoff).

- **1, 20 and 23 (login-challenge confusion; who serves the app):** a dedicated RP ID and origin used
  only to approve actions and sign manifests, where no login ceremony ever runs, built and deployed
  separately from Atta, with a strict Content Security Policy and no third-party script. Atta serves
  no code of the ceremony. No code change in this package (the RP ID and origins are per-deployment
  configuration); a deployment requirement.
- **2 (the TypeScript side):** a public repository, `g3deon/pkgs-ts`, holds the TypeScript twins of
  `pkgs` packages (approvals first, permissions later), each passing its Go twin's vectors.
- **5 and 25 (one key with both `approve` and `admin`):** refused in the code: a body rule shared by
  `Review`, `Next` and `OpenGenesis`. Pending.
- **8 (second factor):** a one-time code (OTP) sent by email or WhatsApp. Sending and checking the code
  is the calling system's job: `approvals` is a general, public, self-contained package and never
  sends messages or stores codes. What the package must give is the extension point (the reserved
  `factors` and suite) so a statement can say that a second factor was required and a receipt can
  carry the caller's proof that it was checked. Pending design.
- **21 (maximum staleness of a manifest):** 30 days by default, configurable per deployment: past it,
  Host refuses to approve and alerts. Manifests carry no time today, so this needs a signed issue time
  in the body and a setting on the verifier. Pending.
- **Accepted as built:** 3, 4, 6, 7, 9, 10, 11, 12, 13, 14, 15, 16, 18 and 22.
- **Not yet ruled:** 24 (the manifest signing and enrollment procedure, built on the written default).
  17 is the design, not a choice; 19 is superseded.

**Status after round 2 (2026-12-04, re-check R2F-3):** 5 and 25 are built (DEVOPS-561: `Approve and
admin`, and a key's uses fixed for life, `Uses changed`); 8 is built as the extension point
(DEVOPS-575); 21 is built (DEVOPS-562: `issuedAt`, `MaxManifestAge`, `ErrManifestStale`,
`CheckFresh`). The word "Pending" above is historical.

### Open for the founder, items 26 to 35 (round 2)

Each is built on its default; the full text is in the round 2 design, section 10.

26. Administrators re-sign (refresh) at least once per `MaxManifestAge`; default a refresh every 20 days
    and Host alerts a week ahead (lead from `Verifier.MaxManifestAge()`). Losing the threshold now stops
    approvals within the window (design review D-5); only a new genesis on every Host recovers.
27. The range of `MaxManifestAge`: 30 days by default, 1 to 90.
28. Issue times may go backwards across versions: not refused.
29. A manifest's future issue time is judged with the existing `ClockSkew`.
30. A key's uses are fixed for life (default, `Uses changed`); the alternative, "allowed", reopens dual
    use on Hosts still on an older head (design review D-3).
31. Who delivers manifests to Host; recommendation: not Atta alone (the channel is a trust boundary).
32. `Expected.Evidence` bytes instead of the hash (public API change): done.
33. `Approval.Args`, the canonical arguments: done.
34. Factor naming: only `otp`, the suite `webauthn-es256+factors`, at most 4 factors, proofs of 1 to 1024
    bytes.
35. The proof is opaque and checked by the caller's `FactorCheck`, which must bind it to the challenge,
    the factor type and the key ID (design review D-1).

### Rulings on every open item (2026-12-05, the lead engineer on the founder's delegation)

The founder asked the lead engineer to rule on what was still open and close it. Every ruling below keeps
what the code already does, so no code changes; the deployment duties are the pilot's checklist.

- **24 (DEVOPS-574), the manifest signing and enrollment procedure:** accepted as written in the design's
  "Manifest signing and enrollment": the tool runs where Atta does not serve; each administrator runs
  `Manifest.Review` on their own device and reads the `Change`; every added key's fingerprint is confirmed
  out of band; one administrator key per person, on separate accounts or hardware keys; threshold + 1
  administrators; the genesis ceremony step by step. It gates the first genesis, not the merge.
- **26:** a refresh every 20 days for the 30-day default, Host alerting a week ahead (`CheckFresh` with
  `now` plus 7 days); at least threshold + 1 active administrators, so a lost key never stops approvals.
- **27:** `MaxManifestAge` 30 days by default, 1 to 90 days.
- **28:** issue times going back across versions are not refused (both directions fail closed; refusing
  would make a mis-dated body permanent).
- **29:** a future issue time is judged with `ClockSkew`; no setting of its own.
- **30:** a key's uses are fixed for life (`Uses changed`); a promotion or a demotion is a new key.
- **31:** Host pulls manifests from a store Atta does not write (written only by the administrators'
  tool), with Atta as a second source, and keeps the highest valid version; it takes its time from an
  authenticated source and refuses to run while its clock is behind the highest issue time it has seen;
  the administrators confirm each new head's digest with every Host's operator. A deployment requirement.
- **32:** `Expected.Evidence` bytes (the public API change stays; the package is `v0.x`).
- **33:** `Approval.Args` stays.
- **34:** one factor type, `otp`, the suite `webauthn-es256+factors`, at most 4 factors, proofs of 1 to
  1024 bytes.
- **35:** the proof is opaque and checked by the caller's `FactorCheck` inside `Verify` (fail-closed).
- **The lead's own calls, confirmed:** 561 applies to revoked keys; `ErrManifestStale` is
  `FailedPrecondition`; M-1 is solved by the order of `Verify`.

Nothing in the package is left "Open for the founder". What stays before DEVOPS-566 is not a decision:
Enmanuel's security review (DEVOPS-504), the CI of DEVOPS-565 running on the PR, and the merge of
`ci/go-1.27` first.

## Round 2 (2026-12-04): DEVOPS-561, 562, 564 and 575

Built on `feat/approvals` from `2a57ce5`, test first, one commit per ticket, to the design in
`docs/superpowers/specs/2026-12-04-approvals-round2-design.md` as amended by the coordinator's rulings
D-1 to D-11 (its "Changes after review" table). Nothing was pushed to `main`, merged, tagged or opened as
a pull request.

| Commit | Ticket | What it does |
|---|---|---|
| `0932c5f` | (design) | the design after its review |
| `b923fb2` | 561 | a key holds one use, revoked keys included (`Approve and admin`), and a key's uses are fixed for its life (`Uses changed`); `Change.UsesChanged` and `UsesChange` removed |
| `b9cfedb` | 562 | a required, signed `issuedAt` in every body (`Invalid issue time`); `Config.MaxManifestAge` (30 days, 1 to 90); `Verify` step 2 and `Verifier.CheckFresh`; `Manifest.IssuedAt`, `Change.FromIssuedAt`/`ToIssuedAt`; `ErrManifestStale` 91918 |
| `3d37a71` | 564 | the key and the signature are checked before the statement is compared with `want` (M-1; the challenge is built without the lifetime rule, D-2); `Expected.Evidence` bytes replace `Expected.EvidenceHash` (M-2a); `Approval.Args` (M-2b); the counter texts (M-4); `FuzzVerifyUnsigned` |
| `3056e8b` | 575 | the second-factor extension point: suite `webauthn-es256+factors`, signed `factors`, receipt proofs, `Expected.Factors`, `FactorCheck`, `FactorInput`, `Approval.Factors`, `ErrFactor` 91919, `Verify` step 10 |

`Verify` now runs eleven checks: the call; the head's age; the arguments; the receipt; the suite; the key;
the assertion; the statement against `want` (with `factors`); the time; each factor's `Check`; the
`Approval`. `doc.go`, the base design (`2026-12-02-approvals-design.md`: threat rows, residual risks 4, 6,
8, 9 and 11, procedure requirement 9, the `Verify` order, the structs, the faults table, founder items 8
and 21) and the godoc follow each commit.

### Validation, every commit

On Go 1.27.4 windows/amd64 with `GOTOOLCHAIN=local`, both the default setting and `GOEXPERIMENT=nojsonv2`:
`gofmt -l` over the three modules empty; `go vet ./...` in `approvals`, `tests/units/approvals` and
`tests/bench/approvals`; `go test -count=1 ./...` in `approvals` (no test files) and `tests/units/approvals`;
`go test -run XXX -bench . -benchtime 1x ./...` in the bench module. All green after each of the four
commits. **`-race` was not run**: this machine has no C compiler (`gcc`), so the coordinator or CI runs it.

### Fuzz runs, 2 minutes each (`-fuzz '^Target$' -fuzztime 2m`)

Nothing failed and no corpus file was added in any run (a corpus file is committed only for a real failure
that was fixed).

| Commit | Target | Wall time | Result |
|---|---|---|---|
| 561 | `FuzzManifest` | 127 s | pass |
| 561 | `FuzzManifestReview` | 124 s | pass |
| 562 | `FuzzManifest` | 126 s | pass |
| 562 | `FuzzManifestReview` | 123 s | pass |
| 562 | `FuzzVerify` | 123 s | pass |
| 564 | `FuzzVerify` | 126 s | pass |
| 564 | `FuzzVerifyFields` | 123 s | pass |
| 564 | `FuzzVerifyUnsigned` (new) | 122 s | pass (4.86 million executions) |
| 575 | `FuzzParseReceipt` | 126 s | pass |
| 575 | `FuzzVerify` | 123 s | pass |
| 575 | `FuzzVerifyFields` (selector 11, `factors`) | 123 s | pass |
| 575 | `FuzzVerifyUnsigned` | 124 s | pass |

### Test counts after round 2

From `go test -count=1 -v` on Go 1.27.4 windows/amd64, default setting, all passing (the same on
`nojsonv2`): `tests/units/approvals` 167 functions, 979 with subtests (it was 120 and 764 before the
round; ten seeds skip on purpose: two of `FuzzVerifyFields` whose want-side value is a length the call
refuses, and eight of `FuzzVerifyUnsigned`, the validly signed seeds that only start the mutator);
`.../jcs` 73, 538; `.../webauthn` 12, 127; `.../internal/authn` 4, 4; `.../internal/fixture` 3, 3.

New test files: `manifest_uses_test.go` (561), `manifest_age_test.go` (562),
`verify_signature_first_test.go` (564) and `factors_test.go` (575).

### Vectors (`tests/units/approvals/testdata/vectors.json`)

Regenerated with `go test -run 'TestVectors$' -update .` in commits 561, 562 and 575: the manifests (the
dual-use key is now `k_a4`, every body has `"issuedAt":1764613480`, and a third manifest is a no-change
refresh of version 2 dated 20 days later), and one statement (the base statement requiring `otp`, suite
`webauthn-es256+factors`). The three v1 statement vectors are byte for byte as before. `g3deon/pkgs-ts`
has not been synced: it syncs once from the file at the end of the round (design section 7).

### `blind_test.go`

Only the tests the design lists changed, each with a one-line comment: `blindBody` (the `issuedAt`),
the dual-use acceptance block and its promoted key (561), `TestBlindVerifyCheckOrder`'s "time before
key" becoming "key before time" and the `Evidence` API (564), and the `{"factors":[]}` case of
`TestBlindParseReceiptRefusals` becoming `Invalid factors` (575).

### Deviations from the design, and why

1. **`FuzzVerifyUnsigned` skips validly signed inputs** by an independent oracle
   (`webauthn.VerifyAssertion` under the manifest's key), because the property ("never a comparison or
   time fault") is about unsigned receipts and the valid seeds legitimately reach `ErrExpired` at a late `now`.
2. **Parse order of the new factor rules.** A statement's `factors` is read before its other members, so a
   statement with several faults reports `Invalid factors` first; `Suite and factors disagree` is judged
   after the text members and before `Wrong type`. The design fixes the rules, not their order against
   the other members.
3. **`faults.go`'s `ErrInvalidCall` pair comment** (design section 11, "minor") was aligned in the 575
   commit, not 564 (it names `reason` from `jcs.Decode`). Comment only.
4. **`jcs`'s `Decode` godoc** says the executor decodes `Approval.Args` (564); the design lists `doc.go`
   and the base design but not this doc comment.
5. **`factors` proofs are validated as `otp` only**: the one known type, as in the design; a second type
   is one value in `validFactors`, `validFactorChecks` and the proof reader.

### Left for the coordinator

- `-race` on a machine with a C compiler (Mac or CI), for the four commits.
- The `docs/ERRORS.md` 919 section: the paste is section 8 of the design and was not applied (the file is
  outside this branch's scope by the brief); it matches the code (91918 and 91919 added).
- The TypeScript twin (`g3deon/pkgs-ts`): sync the vectors once and add the body rules `Approve and admin`,
  `Uses changed` and `Invalid issue time` (if it reads bodies), the statement's `factors` member and suite
  coupling with the refusals of `Statement.Bytes`, and, in the app, refuse a ceremony for a factor
  statement until the code has been checked.
- The founder items 26 to 35 of the design (administrators re-sign every 20 days, the age range, issue
  times going back, the future issue time and `ClockSkew`, uses fixed for life, who delivers manifests and
  where Host takes its time from, `Evidence` bytes, `Approval.Args`, the factor list, the opaque proof),
  each built on its default.
- `README.md`, `docs/progress.svg`, `docs/bench/`, `.github/` and `docs/ERRORS.md` were not touched.

### Pilot checklist: what round 2 still leaves to the caller (code review R2-7)

Not defects; each is documented. Check them before the pilot starts.

- [ ] The second factor protects only as well as the caller's `Check` binds the proof to the challenge,
  the type and the signer (D-1). The package cannot tell a `Check` that returns nil without checking.
- [ ] A head older than `MaxManifestAge` stops every approval (residual risk 11), and Host's clock is
  the only judge of age (residual risk 8). Host alerts with `CheckFresh(trust, now.Add(lead))`, where
  `lead := min(7*24*time.Hour, verifier.MaxManifestAge()/4)`.
- [ ] `ErrKeyRevoked`, `ErrKeyNotAllowed` and `ErrSignature` still echo the receipt's `keyId`, which is
  the sender's own text for a key the manifest lists. This existed before the round and the design
  accepts it.

## Round 2 fixes (after the round 2 code review and the blind round)

Commit `644bd38`, on `feat/approvals`, test first, from the coordinator's rulings. Nothing was pushed to
`main`, merged, tagged or opened as a pull request.

| Ruling | Change | Tests |
|---|---|---|
| R2-1 | `Verify` judges `want.Factors` once at step 1 and keeps one private copy (`slices.Clone`); steps 8 and 10 use only it. `Expected.Factors`'s doc says so. | `TestVerify_UsesTheFactorDeclarationAsItWasWhenCalled`: a `Check` edits the caller's slice and a second alias of its array, accepting and refusing; the result and `Approval` do not change. With one known type the `Check` was already looked up before it ran, so this test passed before the fix: it pins the rule for the second type (the change itself is not testable red today). |
| R2-2 | `func (v *Verifier) MaxManifestAge() time.Duration`: the effective setting (720 h for a Config that left 0; 0 for a nil verifier). `CheckFresh`'s doc and the design name it as the base for the lead. | `TestVerifier_MaxManifestAge` (0, 24 h, 20 days, 90 days, nil) and `TestVerifier_MaxManifestAgeGivesTheCheckFreshLead`: red first (did not compile). |
| R2-3 | none | `TestParseReceipt_FactorsAreReadAfterWebAuthn`: a short `webauthn.signature` with `factors: []` is `part=webauthn reason=Wrong length`. |
| R2-4 | `ParseReceipt`'s doc and design section 4 give the parse order as the code has it (the order is unchanged). | `TestParseReceipt_FirstReasonWins`: 17 rows, one per position, each breaking two members. |
| R2-5 | `FuzzVerifyUnsigned`'s oracle hashes the tag and the canonical bytes of the receipt's own statement object (no lifetime rule), as step 7 does. Two signed seeds: `expiresAt == issuedAt` and `expiresAt` before `issuedAt`. | Red first: the old oracle with the new seeds failed `seed#32` to `seed#35`. |
| R2-6 | `review.go` imports regrouped; `doc.go`'s usage block aligned with `example_test.go`; lines over 100 columns wrapped in the package's sources. | gofmt, vet. |
| R2-7 | The residual risks are the "Pilot checklist" above. | text only |
| Blind finding | The code was right and the doc wrong: a missing `issuedAt` is `Missing member`, like every member of a body. Fixed in `doc.go` (manifest section) and `Review`'s doc (and the design's sample text). The subtest `TestBlindR2InvalidIssueTime/missing` lost its `t.Skip` and expects `Missing member`, with the comment `// edited: ...`. This is the only edit to a blind test. | the subtest passes |
| The four ambiguities | Written into `ParseReceipt`'s doc and design section 4 as the code does them (below). | `TestParseReceipt_ProofRulesTakePrecedence`, `TestParseReceipt_TimeAbove2To53IsTheReaders` |

The four ambiguities, as the code settles them: a proof that is not canonical base64url is `Invalid
factors` (the factor rule comes before the general base64url rule); so is a proof over 1024 bytes (or
empty); a proof of an **unknown** type is `Invalid factors`; and an `issuedAt` or `expiresAt` above 2^53-1
never reaches the statement rules (the reader says `Number out of range`, `part=json`). **Ambiguity 3,
checked:** the code does give `Invalid factors` for an unknown proof type. `Factors disagree` for a
**known** type that differs from the statement's cannot happen today: there is one known type (`otp`), so
the only reachable `Factors disagree` is a difference in number (mutant R03 of the review is equivalent
for this reason). The type branch becomes reachable with a second type. The docs say so.

**Not wrapped** (left over 100 columns): `internal/codes/codes.go`'s aligned `fault.Define` table, the
struct tag of `Config.MaxManifestAge`, and code lines in test files (only the comments of the test files
touched were rewrapped). `blind_round2_test.go`'s mandated one-line comment is also long.

### Validation, Go 1.27.4 windows/amd64, `GOTOOLCHAIN=local`

Default and `GOEXPERIMENT=nojsonv2` gave the same results:

| What | Default | `nojsonv2` |
|---|---|---|
| `gofmt -l` on `approvals`, `tests/units/approvals`, `tests/bench/approvals` | empty | empty |
| `go vet ./...` on the same three | clean | clean |
| `go test -count=1 ./...` in `approvals` | pass (no test files) | pass |
| `go test -count=1 ./...` in `tests/units/approvals` | pass, 5 packages | pass, 5 packages |
| `go test -run XXX -bench . -benchtime 1x ./...` in the bench module | pass | pass |
| `FuzzVerifyUnsigned`, `-fuzztime 3m` | pass, 3,355,241 execs, 493 corpus entries (35 new) | pass, 4,765,112 execs, 523 corpus entries (30 new) |
| `FuzzVerify`, `-fuzztime 3m` | pass, 7,781,626 execs, 310 corpus entries (7 new) | pass, 10,045,636 execs, 315 corpus entries (5 new) |

No fuzz run wrote a file into `testdata/fuzz`. `-race` was not run (no C compiler).

Test counts (`go test -count=1 -v`, functions and with subtests): `tests/units/approvals` 200 and 1182, 1190 after the eight parse-order rows of `5e328be` (it
was 167 and 979), 14 skips (the validly signed seeds of `FuzzVerifyUnsigned`, now 12, and two of
`FuzzVerifyFields`; `TestBlindR2InvalidIssueTime/missing` no longer skips); `.../jcs` 73, 538;
`.../webauthn` 12, 127; `.../internal/authn` 4, 4; `.../internal/fixture` 3, 3.

## Ready for DEVOPS-566 (closing), after the re-check (2026-12-04)

The re-check of the round 2 fixes (`docs/superpowers/reviews/2026-12-04-approvals-round2-code-review.md`,
"Re-check of the fixes") closed R2-1 to R2-7 and the blind finding; its three Minor items are done:
R2F-1 (eight rows in `TestParseReceipt_FirstReasonWins` pin the order inside each parse step), R2F-2
(section 4's paste is the round 2 design's section 8), R2F-3 (section 6 and the founder items 26 to 35).

Gates before the merge: the security review (DEVOPS-504) was done by Fable on 2026-12-05 and its findings are
fixed ("Security review (Fable, 2026-12-05)" below); Enmanuel's own review is still to come. The founder's item 24
(DEVOPS-574) and items 26 to 35 were ruled on 2026-12-05 (above). The CI jobs of DEVOPS-565 (Go 1.27 default and
`GOEXPERIMENT=nojsonv2`) pass on PRs #10 and #11. What remains is the merge itself (PR #10 first, then #11).

The closing itself, on `main` after the merge: `docs/ERRORS.md` (section 4), `README.md` (section 1),
`CLAUDE.md` (section 6, row 22), `just progress` (section 2) and `just bench-readme` (section 3), then the
tag `approvals/v0.1.0`.

## Go 1.27 and Unicode 17 (founder, 2026-12-05)

Both `pkgs` and `pkgs-ts` build with the latest Go, go1.27.4 (Unicode 17.0.0). `jcs` refuses member names
that match ignoring case through the toolchain's `unicode.SimpleFold`, so the Unicode version is part of the
rule (17.0.0 added pairs such as U+1C89/U+1C8A; on Go 1.26, Unicode 15, the TypeScript twin's differential
found 84 differences per 100k inputs). So:

- `approvals`, `tests/units/approvals` and `tests/bench/approvals` require `go 1.27.0`.
- `TestUnicodeVersion` (`tests/units/approvals/jcs`) pins `unicode.Version` = 17.0.0: when a Go release
  moves Unicode it fails, and the constant and the twin's folding table move together.
- `testdata/vectors.json` regenerated with go1.27.4 is byte-identical (sha256
  `799e169df2b855a5f50bbb5760d41fc5b75fffac839e233fb869842459766164`): no vector depends on the
  Unicode version, so `pkgs-ts` has nothing to copy again.
- **Before the merge:** CI's main `check` job is still Go 1.26 on `main`, which cannot build these modules
  on Unicode 17. Moving it to 1.27 breaks two packages already on `main`, `currency`
  (`TestBlindAmtUnmarshalJSONFieldPath`, `TestAmount_JSON_Unmarshal`) and `messaging`
  (`TestBlindJSONRefusals`): with json v2 underneath, `encoding/json`'s errors no longer carry the field
  path those tests expect. That move is its own change on a branch from `main` (DEVOPS-565), to land first.
- **Done on `ci/go-1.27`** (from `main` at `c8729cc`, 2026-12-05; not merged, no PR; head `c9ebb9d`):
  `d0dce8f` moves the `check` job to `go-version: "1.27"`; `currency`'s tests and comments follow json v2;
  `messaging` and `httpserver` decode once and, on json v2, name no field for a wrong type (`messaging`'s
  `ErrDecode` has no `field` pair, `httpserver`'s `Fields` key is `body`), because json v2's `Field` is not a
  reliable path: five review rounds each found a case where rebuilding it named a wrong field (J-1 to JZ-6),
  so the lead engineer ruled that no field is guessed (`89c8c8a`, `272109c`, tests `c9ebb9d`). json v1
  (`GOEXPERIMENT=nojsonv2`) is unchanged and still names the full path; the exported API is unchanged.
  `just check` passes on go1.27.4 with `-race` and cgo on every module (80), and `currency`, `messaging`
  and `httpserver` also with `nojsonv2 -race`. The reviews, ending with the "No-field re-check" (ship), are
  in `docs/superpowers/reviews/2026-12-05-go127-json-v2-review.md` on that branch.
- **Merge order:** `main` already has an earlier state of `ci/go-1.27` (`ad259c1`, squashed as PR #9,
  `ec46717`, whose json v2 walker the later rounds found naming wrong fields). The rest is
  `fix/go127-json-v2-no-field` (from `main`, the nine later commits cherry-picked, plus the
  `check-nojsonv2` job): it lands first, then `feat/approvals` (`main` merged in, 2026-12-05). The
  `approvals-go127` job became `check-nojsonv2`, `just check` on every module with json v1; the `check`
  job covers json v2.
- **Decided (lead engineer, on the founder's delegation, 2026-12-05):** on json v2 a wrong type names no field in `messaging` or `httpserver`, for any
  type (`currency.Amount`'s `premium.amountMinor` included); json v1 still does. Getting names back means
  either staying as is, or a closed list of type shapes, built only after a fuzz oracle that plants the
  fault and so knows the true path; ruled: stay as is until a client needs a name. `httpserver`'s
  client-visible key changes from v0.1.0 on json v2 (a field name becomes `body`), so `httpserver` and
  `messaging` are tagged `v0.2.0` from `ci/go-1.27` (a behaviour change in `v0.x`); `currency` changed
  only tests and comments. The `m4well` token keeps its scopes (least privilege): `.github/` changes are
  pushed from the Mac. `417a37d`'s message is left as it is (no rewrite of a pushed branch). `just check`
  now refuses a module that is not tidy (`go mod tidy -diff`, `716f73a`).

## Security review (Fable, 2026-12-05) and its fixes

The review is `docs/superpowers/reviews/2026-12-05-approvals-security-review.md` (`e38b80f`, reviewed at
`638ae4d`): no way to forge an approval, replay one past the caller's nonce record, read one statement two
ways, pass a manifest below its threshold, roll a key set back, or skip a required factor; 8 findings (1
Medium, 4 Low, 3 Info); 76 valid mutants of the round 2 code, 72 killed, the 4 survivors equivalent or weak.
Every finding is closed, the review file is left as written:

| # | Severity | Fix | Commit | Tests |
|---|---|---|---|---|
| S2-1 | Medium | `FactorCheck`, `doc.go` (twice) and the round 2 design say the proofs are not signed and `Verify` keeps no state, so one assertion may carry any number of proofs; a proof is a MAC or signature of at least 128 bits by the system that checked the code under its own attempt limit, compared in constant time; a `Check` that judges a guessable value counts attempts. Ruling 34 (proofs of 1 to 1024 bytes) is kept: no minimum length | `56068d9` | `TestVerify_OneAssertionCanCarryManyProofs` (pins the hazard) |
| S2-2 | Low | `checkClientData` refuses a member whose name folds (`strings.EqualFold`, Unicode simple folding, what `encoding/json` matches on both settings; no `_`/`-` folding, checked) to `type`, `challenge`, `origin`, `crossOrigin` or `topOrigin` without being it; after the Opus re-check, also with `_` and `-` dropped first (json/v2's `MatchCaseInsensitiveNames` and `case:ignore` skip them) | `c6e8f08`, re-check below | `TestVerifyAssertion_ClientDataRefusesFoldedMemberNames`; `CrossOrigIn` and `TopOrigin` seeds in `FuzzClientData` |
| S2-3 | Low | `doc.go` states the cost of a junk receipt against 256 KiB of arguments (about 52 MiB and 26 ms, before the receipt is read) and asks callers to bound concurrent `Verify` calls; `Verify`'s order is unchanged (pinned by `TestBlindVerifyCheckOrder`) | `7d99602` | none |
| S2-4 | Low | `ReviewGenesis` applies `Config.Deployment`'s rule (`ErrInvalidCall`, argument `deployment`); `Review` on a `Manifest` no `Verifier` opened is `ErrInvalidCall`, argument `m` | `924d29a` | `TestReviewGenesis_RefusesADeploymentNoVerifierCanHave`, `TestReview_RefusesAManifestNoVerifierOpened` |
| S2-5 | Low | `Format` and `LogValue` (value receivers) on `Approval`, `Expected`, `Receipt`, `FactorProof`, `FactorInput` and `Statement`: IDs, factor types and lengths, never arguments, evidence, nonce, proofs, challenge or hashes; the limits (`%p`, a value nested in another struct given to slog, `webauthn.Assertion`) are documented | `5f065dc` | `tests/units/approvals/print_test.go` (five tests) |
| S2-6 | Info | The usage example (`doc.go`, `example_test.go`) keeps the stored count, checks against it and stores the new one | `54461a7` | `TestExample_TheCounterCheckUsesAStoredCount` |
| S2-7 | Info | `doc.go` and the enrollment step: a credential is enrolled in one deployment's manifest, or deployments do not share an RP ID | `7d99602` | none |
| S2-8 | Info | `ci.yml` pins its three actions by commit (tag in a comment) and sets `permissions: contents: read` (on `fix/go127-json-v2-no-field`, merged here) | `7afefd7` | CI on PRs #10 and #11 |

Also from the review (section 5.3): the consumed-nonce set belongs to a Host ID, shared by every replica that
answers to it (`7d99602`).

Fuzz runs after the fix (Go 1.27.4 windows/amd64, 8 workers): `FuzzClientData` 10 minutes **without** coverage
guidance on json v2 (19,714,796 executions) and `nojsonv2` (20,230,259), and 10 minutes guided on each (20,713,806
and 24,505,580), all passing; `FuzzManifestReview` 5 minutes guided (1,194,524), passing. A guided run alone did
not find S2-2 (the rows above of 2 minutes and one hour): a flipped letter in a member name reaches no new code.
Run a target that compares two readers without guidance as well (`go test -c`, then `-test.fuzz`).

**Re-check (Opus, 2026-12-05) of S2-2 and S2-5: ship.** It found no way past either fix: every case spelling of the
five names (22,828 documents, built from each letter's `unicode.SimpleFold` set), 300k random documents against
`encoding/json` on both settings, every `fmt` verb and flag (value, pointer, slices, nested, `%#v`) and `slog` (JSON,
text, groups, `With`, `ReplaceAttr`) with canaries. Its three small items, done by the lead in
`5cf63f5`: a json/v2 reader with `MatchCaseInsensitiveNames` or `case:ignore` reads `cross_origin` as `crossOrigin`, so
`_` and `-` are dropped before the fold comparison (four new rows; 90 s unguided `FuzzClientData` per setting,
passing); `print.go` claimed "no value of this package prints one" while `webauthn.Assertion` and `webauthn.Options`
do (narrowed, and the two named); a nil pointer given to `slog` writes "LogValue panicked" with a stack, no byte of
the value (documented). Its test gaps (no test of `slog.Group`, `With`, the documented limits or a nil pointer under
`slog`) are left as they are.

`docs/progress.svg` is not redrawn on this branch (a shared file): the new tests change its counts, so `just
progress` runs on `main` after the merge (section 2).

## Gate review (Fable, 2026-12-06), in place of DEVOPS-504

The founder replaced Enmanuel's review with a Fable review on 2026-12-06. Read-only, on `approvals/`
byte-identical to `approvals/v0.1.0`, against the design's "Security review" checklist. The reviewer notes
that both earlier audits ran on the same model, so this is not the independent read a human review would be.

**Verdict:** no Critical or High defect in the package; fit to protect production once these five
conditions hold:

1. The callers' records in Host and Atta are built and reviewed: nonce set-if-absent, counter
   compare-and-set and the decision to act in one transaction; the head persisted, `Next` never on an
   older manifest; the verifier's own authenticated clock. Nothing imports the package yet.
2. A head checkpoint is enforced (M-1) before any Host is installed or replays after an admin key is
   revoked.
3. The TypeScript twin (`pkgs-ts/approvals`) is reviewed and passes the vectors, on the dedicated RP ID.
4. The manifest tool and the enrollment procedure are reviewed to this standard before the first genesis.
5. Each `FactorCheck` is reviewed wherever a capability requires `otp`.

**What ran:** `go test -race` on json v2 and `nojsonv2`; 13 fuzz targets 45 s each and three unguided
for 60 s per json setting (12 to 64 million executions each), no finding; 94 mutants of the security
checks, 93 killed (the survivor is equivalent, I-3); probes of the factor matrix, every flag byte, time
and head-age boundaries, 19 manifest attacks and 30 `jcs.Decode` cases. The checklist: 14 of 15 pass, item
12 (residual risks) is partial because 8 and 9 rest on caller code that does not exist yet.

**Findings** (none fixed yet; the next round, `approvals/v0.2.0`):

- **M-1. No API for the head checkpoint.** Administrators whose keys were revoked, holding `threshold`
  old admin keys, can sign a fork on the genesis dated today; a Host pinned only to the genesis takes it
  and then refuses the real chain. Fix: an optional `Config` checkpoint (version and digest) that `Next`,
  `Verify` and `CheckFresh` enforce, and "update it on every Host when an admin key is revoked" in the
  procedure.
- **L-1.** Work that depends on `want` runs before the receipt is read: a 2-byte junk receipt costs 29 ms
  and 64 MiB against 64 MiB of evidence (`EvidenceHash` copies it). Fix: hash the evidence with
  `sha256.New()`, canonicalize after the signature, document the cost.
- **L-2.** `webauthn.Options.RequireUV` defaults to false in the exported sub-package (`approvals` always
  sets it). Fix: invert the field or make the package internal.
- **L-3.** The exact 919 code reaches a client through `httpserver` (kinds 2, 5, 6 are expected), telling
  which key IDs are listed, revoked or admin. Fix: callers map every 919 fault to one outward code, or the
  package exports a helper; correct ERRORS.md's sentence.
- **Info:** I-1 an expired receipt still answers the field comparison (closed with L-3); I-2 docs call Go
  1.26 the module's directive (`go.mod` says 1.27); I-3 the proof/type agreement is untested until a
  second factor type; I-4 zero values fail closed by accident, nil `*Manifest` methods panic; I-5
  `ParseReceipt`'s doc overstates (a non-positive lifetime parses); I-6 a chain holds 1024 keys for life;
  I-7 the one-hour fuzz runs predate round 2: rerun an hour per target on the tag.
