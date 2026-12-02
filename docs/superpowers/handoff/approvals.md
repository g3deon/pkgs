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

Commits on the branch (after the design and plan, `a7f70af` and `402f2f6`): `3f77845` module and
faults; `b4becb5` jcs; `a8f01cf` webauthn; `f866281` statement and vectors; `878738a` config, receipt,
`Verify`, `CheckCounter` (and `manifest.go`); `0cd7318` manifest tests; `8b51982` and `fd07324`
example and benchmarks; `6f1d9fb` nil-coordinate key fix and more tests; `3b46c70` usage examples for
`jcs` and `webauthn`; `f34a8d3` tests for the test doubles; plus the handoff commit.

## Results

2026-12-02, Go 1.26.0, Apple M5, all under `-race -count=1`.

Test counts (functions are top-level `Test*`, `Example*` and `Fuzz*`; "with subtests" counts every
`--- PASS` line, fuzz seeds included):

| Package | Functions | With subtests |
|---|---|---|
| `tests/units/approvals` (approvals) | 59 | 478 |
| `tests/units/approvals/jcs` | 22 | 255 |
| `tests/units/approvals/webauthn` | 12 | 127 |
| `tests/units/approvals/internal/authn` | 4 | 4 |
| `tests/units/approvals/internal/fixture` | 3 | 3 |

`go test -race -count=1 ./...` passes in `approvals` (no test files there), `tests/units/approvals` and
`tests/bench/approvals` (vet only for the benchmark module, as `just check` does; its three
benchmarks ran once to see them work). `just check`: see "just check" below.

Fuzzing, each target `-fuzztime=2m`, one at a time, 10 workers (`go test -run '^$' -fuzz '^<Name>$'`):

| Target | Package | Duration | Execs | Findings |
|---|---|---|---|---|
| `FuzzParse` | `jcs` | 2m0s | 46,613,854 | none |
| `FuzzCanonicalize` | `jcs` | 2m1s | 17,110,681 | none |
| `FuzzClientData` | `webauthn` | 2m1s | 6,008,308 | none |
| `FuzzAuthenticatorData` | `webauthn` | 2m0s | 9,683,318 | none |
| `FuzzParseReceipt` | `approvals` | 2m0s | not recorded | **one run FAILED with no reproducer** (see below); three reruns of 2m each passed (34.3 M execs in one) |
| `FuzzVerify` | `approvals` | 2m1s | 25,016,063 | none |
| `FuzzManifest` | `approvals` | 2m1s | 9,411,838 | none |

The first `FuzzParseReceipt` run ended `FAIL / exit status 1` after the full 120 s. I had piped it
through `tail -3`, so the message above the last three lines was lost, and `go test` saved no file in
`testdata/fuzz` (a crasher it found would have been written there). Three more runs of 2 minutes each,
with the whole output kept, passed. Cause unknown: either a flake of the fuzz engine at shutdown (a
worker killed mid-input, memory pressure with 10 workers), or an invariant of `FuzzParseReceipt` that
the seeds, which are signed at run time, hit rarely. **It should be repeated** (`go test -run '^$' -fuzz
'^FuzzParseReceipt$' -fuzztime=10m ./...` in `tests/units/approvals`, with the full output kept) before
Enmanuel's review. No corpus entry was added to the branch: no run found a crasher.

Benchmarks (`tests/bench/approvals`, one smoke run of 100 iterations, not the `-count 5` of
`just bench-readme`): `Verify` 46 µs, 16.6 KB, 148 allocs; `Canonicalize4KiB` 62 µs (53.7 MB/s), 82 KB,
721 allocs; `Next` with 2 signatures over 50 keys 319 µs, 436 KB, 3,066 allocs.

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
| `91901` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`json`, `receipt`, `statement`, `webauthn`), `reason` (a closed list, see `approvals/doc.go` and `jcs/doc.go`); never a piece of the input |
| `91902` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91903` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` (`deployment`, `host`, `proposal`, `capability`, `jobVersion`, `argsHash`, `evidenceHash`, `nonce`) |
| `91904` | `ErrExpired` | `PermissionDenied` | The approval has expired | |
| `91905` | `ErrNotYetValid` | `PermissionDenied` | The approval is not valid yet | |
| `91906` | `ErrTTLTooLong` | `PermissionDenied` | The approval's lifetime is too long | (none: the maximum is a setting, and a setting's value never goes in a fault) |
| `91907` | `ErrUnknownKey` | `PermissionDenied` | The approval key is not trusted | `keyId` |
| `91908` | `ErrKeyRevoked` | `PermissionDenied` | The approval key is revoked | `keyId` |
| `91909` | `ErrKeyNotAllowed` | `PermissionDenied` | The key may not sign this | `keyId`, `use` |
| `91910` | `ErrAssertion` | `PermissionDenied` | The passkey assertion is invalid | `check` (`clientData`, `type`, `challenge`, `origin`, `topOrigin`, `crossOrigin`, `authenticatorData`, `rpIdHash`, `userPresent`, `userVerified`, `attestedData`, `backupState`, `extensions`) |
| `91911` | `ErrSignature` | `PermissionDenied` | The approval signature is invalid | `keyId` (from `Verify`; `webauthn` alone does not know it) |
| `91912` | `ErrReplay` | `PermissionDenied` | The approval was already used | none; never returned by this package: the caller's record of consumed nonces returns it |
| `91913` | `ErrCounter` | `PermissionDenied` | The passkey's signature counter did not increase | |
| `91914` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason` (a closed list, see `approvals/doc.go`), `version` (when read) |
| `91915` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting`, `reason` (`Required`, `Invalid`, `Not a lowercase DNS name`, `Too many`, `Invalid origin`, `Negative`, `Above the maximum`); never the value |
| `91916` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` |
| `91917` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not acceptable JSON | `reason` (the strict reader's list, see `jcs/doc.go`, or `Not decodable` from `jcs.Decode`) |

No pair holds a signature, a public key, a challenge, a nonce, arguments, evidence or a setting's value;
a key ID is named, because the manifest publishes it. `jcs` returns `91901` (`part=json`) and `91917`;
`webauthn` returns `91910`, `91911` and `91916`; `fault.Is` matches either package's name for a code.
`91903` to `91909`, `91911` and `91913` reach a client as `PermissionDenied`; the app decides what to show.
```

## 5. justfile

Nothing: `just check` already runs every module with a `go.mod`, the benchmark module under vet only.

## 6. CLAUDE.md

**"State":** add one line (the founder's tag decision decides "Merged; tagged" or "not tagged yet"):

```markdown
`approvals` (21, 2026-12-02; design in `docs/superpowers/specs/2026-12-02-approvals-design.md`, plan in `docs/superpowers/plans/2026-12-02-approvals.md`, handoff in `docs/superpowers/handoff/approvals.md`) verifies that a person approved an action: a WebAuthn assertion (ES256, a passkey) over the SHA-256 of a canonical statement that names the deployment, the Host, the proposal, the capability, the arguments' hash, the evidence's hash and the job version, and the signed, versioned manifest of trusted keys. Hand-written protocol code on the standard library only (`crypto/ecdsa`, `crypto/sha256`, `crypto/subtle`; `encoding/json` only inside `jcs.Decode`): one module, three packages (`jcs`, `webauthn`, `approvals`), faults of module `919`. Built by a Sonnet agent, fuzzed (seven targets, 2 minutes each); **not reviewed by Enmanuel yet, not blind-tested yet, not tagged**: it must not protect anything before both.
```

**The packages table:** add a row (the number is the lead's: 21 here, after `currency` 20):

```markdown
| 21 | `approvals` | Person-signed approvals: WebAuthn ES256 assertions over a canonical statement, and the signed, versioned manifest of trusted keys. Hand-written protocol code | standard library |
```

**"Decisions taken with the founder":** nothing new until the founder rules on the open items.

**"Open, for the next session":** the founder's items below, plus: the blind round, Enmanuel's review,
repeating `FuzzParseReceipt`, the picture's five boxes, and the TypeScript port of the canonical form
and the statement (design item 2).

## What remains

- `just progress`, `just bench-readme` after merging (sections 2 and 3).
- The blind round, per `CLAUDE.md`: `go doc -all` of `approvals`, `approvals/jcs` and
  `approvals/webauthn` into `.superpowers/blind/`, an Opus tester that sees only those, `docs/ERRORS.md`
  and `docs/CONVENTIONS.md`, then a fixer.
- Enmanuel's security review against the design's checklist; repeat the long `FuzzParseReceipt` run.
- The founder's open items.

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

Rules stricter than the design (each: "when in doubt, refuse"):
- `jcs` refuses member names equal under **Unicode simple folding** (what `encoding/json` matches by,
  `bytes.EqualFold`), not only ASCII: `"k"` and U+212A (Kelvin sign), `"s"` and U+017F (long s) collide.
  A test shows `encoding/json` would read both into one struct field.
- `webauthn` caps the client data at 4096 bytes itself, and returns `ErrInvalidCall` for an empty
  challenge, RP ID or origin list, and for a key with a nil coordinate (found by the review: it panicked
  inside `crypto/ecdsa`).
- `webauthn` does **not** check the reserved flag bits (RFU1, RFU2): section 7.2 does not ask, and a later
  revision may give them a meaning. Say so if the founder prefers refusing them.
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
- Two tests use `ecdsa.GenerateKey` (key-count limit, a P-384 key) and the benchmark derives its keys by
  SHA-256 of a constant, instead of a `testKey...` constant each; none protects anything.
- Signed fuzz seeds come from `f.Add` at run time, not from `testdata/fuzz`: Go 1.26 ECDSA signatures are
  randomized. `testdata/fuzz` holds only the unsigned `jcs` seeds.

## Questions for the lead

1. The two test-double packages make five boxes in the picture instead of three (section 2). Keep, move,
   or skip `internal` in `tools/progress`?
2. `webauthn` ignores the RFU bits: refuse them?
3. Unicode simple folding in the strict reader instead of ASCII (above): confirm, since it also refuses
   a document whose names the design would have accepted.
4. Should `jcs.Parse` expose its reasons as exported constants (today they are fixed strings in
   `doc.go` and tests)?
5. `FuzzParseReceipt`'s unexplained failed run: who repeats it, and for how long?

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
