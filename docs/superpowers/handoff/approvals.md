# approvals: handoff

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
  `ParseReceipt`, `Verify`, `CheckCounter`, the manifest (`OpenGenesis`, `Next`, `Version`, `Digest`).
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
| `FuzzClientData` | `webauthn` | 2m1s | 15,900,437 | none |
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
| `FuzzClientData` | `webauthn` | 2m1s | 6,008,308 | none |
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

(or fill the next free cell of the two-column table). Then a section:

```markdown
### 919 approvals

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91901` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`json`, `receipt`, `statement`, `webauthn`), `reason` (a closed list, see `approvals/doc.go` and `jcs/doc.go`: `Noncharacter` among the reader's, and `Zero hash` for an `argsHash` or `evidenceHash` of 32 zero bytes); never a piece of the input |
| `91902` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91903` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` (`deployment`, `host`, `proposal`, `capability`, `jobVersion`, `argsHash`, `evidenceHash`, `nonce`, `issuedAt`, `expiresAt`; the last three only when the caller set them in `Expected`) |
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
| `91914` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason` (a closed list, see `approvals/doc.go`; `Version jump too large` is the newest), `version` (when read: never for the envelope's reasons, `Genesis digest mismatch` or a refusal of `Next`'s signatures, which come before the body is read) |
| `91915` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting`, `reason` (`Required`, `Invalid`, `Not a lowercase DNS name`, `Single label`, `Too many`, `Invalid origin`, `Negative`, `Below the minimum`, `Above the maximum`); never the value |
| `91916` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` (among them `want.EvidenceHash`, `Statement.ArgsHash`, `Statement.EvidenceHash`, `trust` and `m` for a manifest opened by a verifier of another genesis); `reason` (`Array target`, `Map key not a string`, `Inexact number target`, `String option target`, `Number target`) from `jcs.Decode` for a target it cannot read faithfully |
| `91917` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not acceptable JSON | `reason` (the strict reader's list, see `jcs/doc.go`; `Null` from `ArgsHash`, `jcs.CanonicalizeArgs` and `jcs.Decode`; `Not decodable` from `jcs.Decode`) |

No pair holds a signature, a public key, a challenge, a nonce, arguments, evidence or a setting's value;
a key ID is named only when the manifest lists it (never for `ErrUnknownKey`). `jcs` returns `91901` (`part=json`) and `91917`;
`webauthn` returns `91910`, `91911` and `91916`; `fault.Is` matches either package's name for a code.
`91903` to `91909`, `91911` and `91913` reach a client as `PermissionDenied`; the app decides what to show.
```

## 5. justfile

Nothing: `just check` already runs every module with a `go.mod`, the benchmark module under vet only.

## 6. CLAUDE.md

**"State":** add one line (the founder's tag decision decides "Merged; tagged" or "not tagged yet"):

```markdown
`approvals` (21, 2026-12-02; design in `docs/superpowers/specs/2026-12-02-approvals-design.md`, plan in `docs/superpowers/plans/2026-12-02-approvals.md`, handoff in `docs/superpowers/handoff/approvals.md`) verifies that a person approved an action: a WebAuthn assertion (ES256, a passkey) over the SHA-256 of a canonical statement that names the deployment, the Host, the proposal, the capability, the arguments' hash, the evidence's hash and the job version, and the signed, versioned manifest of trusted keys. Hand-written protocol code on the standard library only (`crypto/ecdsa`, `crypto/sha256`, `crypto/subtle`; `encoding/json` only inside `jcs.Decode`): one module, three packages (`jcs`, `webauthn`, `approvals`), faults of module `919`. Built by a Sonnet agent, fuzzed (seven targets: 2 minutes each on the first build and again after the second review round, 1 minute each after the first), blind-tested (38 tests) and fixed after two Opus review rounds; **not reviewed by Enmanuel yet, not tagged**: it must not protect anything before both.
```

**The packages table:** add a row (the number is the lead's: 21 here, after `currency` 20):

```markdown
| 21 | `approvals` | Person-signed approvals: WebAuthn ES256 assertions over a canonical statement, and the signed, versioned manifest of trusted keys. Hand-written protocol code | standard library |
```

**"Decisions taken with the founder":** nothing new until the founder rules on the open items.

**"Open, for the next session":** the founder's items below, plus: Enmanuel's review, the picture's five
boxes, and the TypeScript port of the canonical form
and the statement (design item 2).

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
   documented as one reading (standard base64 of the hashed text).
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
7. `OpenGenesis` and `Next` document the envelope cost (a 512 KiB envelope parsed, up to about 40 times its
   size in transient memory, before any signature is checked; the caller bounds size and concurrency);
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
- **`Decode` matches names regardless of case** (`{"NAME":"x"}` fills `json:"name"`). One reading per
  document still holds (folding names are refused). Documented in `jcs`'s doc: whatever shows the
  arguments to the person must show the canonical document, not a lookup by exact key. Add to
  Enmanuel's checklist next to residual risk 2.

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

## Open for the founder

As in the design's "Open for the founder", every item built on its default:

1. Login-challenge confusion: accepted risk (default), or a separate RP ID / credentials for approvals.
2. What the person sees: the app must recompute the challenge from what it displays; a TypeScript port of the
   canonical form and the statement is needed before the pilot (`tests/units/approvals/testdata/vectors.json`
   is what it is tested against).
3. Numbers in arguments: canonical integers within plus or minus (2^53-1) only; no floats.
4. Approvals inside a cross-origin iframe: refused.
5. "No roles": keys carry uses (`approve`, `admin`); one key may hold both.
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
19. `jcs.Decode` matches member names regardless of case (one reading still holds); the app must show the
    canonical arguments, not look them up by exact key.
