# approvals Implementation Plan

> **For agentic workers:** execute task by task, tests first (write the test, see it fail for the
> right reason, write the code, see it pass), and commit after each task on `feat/approvals`.

**Goal:** `go.g3deon.com/pkgs/approvals`: verification of person-signed approvals (WebAuthn ES256
assertions over a canonical statement) and of the signed, versioned manifest of trusted keys.

**Spec:** `docs/superpowers/specs/2026-12-02-approvals-design.md`. Read it whole first, with
`CLAUDE.md`, `docs/CONVENTIONS.md`, `docs/ERRORS.md` and `fault/doc.go`; copy the file style of
`password/` and `tests/units/password/`. Primary sources (cite them in comments where a rule comes
from them, never write from memory): `.superpowers/approvals/refs/webauthn-l3-extracts.txt` and
`.superpowers/approvals/refs/rfc8785.txt`.

**Architecture:** one module, three packages: `approvals/jcs` (strict reader, canonical form, strict
decoder), `approvals/webauthn` (one assertion), `approvals` (statement, receipt, `Verify`,
`CheckCounter`, manifest, config). Codes in `approvals/internal/codes`. Tests in
`tests/units/approvals` (its own module, packages `jcs_test`, `webauthn_test`, `approvals_test` in
directories `jcs/`, `webauthn/`, and the root), benchmarks in `tests/bench/approvals`.

## Global constraints

- Module `go.g3deon.com/pkgs/approvals`, `go 1.26.0`; requires `go.g3deon.com/pkgs/fault v0.1.0` with
  NO `replace`. Only the standard library otherwise. The test and bench modules keep `replace` lines to
  `../../../approvals` and `../../../fault` (copy `tests/units/password/go.mod`).
- Fault module **919**, codes exactly as the spec's table (numbers, vars, kinds, messages, pairs).
- No fault pair, error text or log holds a signature, public key, challenge, nonce, arguments,
  evidence or setting value. Key IDs may appear.
- Never `encoding/json` struct decoding on untrusted input (only inside `jcs.Decode`, after `Parse`
  accepted the bytes). Every size limit in the spec is enforced before allocation proportional to
  the input where possible.
- Constant-time comparison (`crypto/subtle`) for the challenge bytes; plain comparison elsewhere is
  fine.
- G3deon style: faults via `fault.Define` once; comments say why; `snake_case.go`; tests standard
  `testing`, tables `tests`/`tt`/`give*`/`want*`, `-race`; no README in the package; `doc.go` per
  package, with the threat-model warning in `approvals/doc.go` and the §7.2 step list in
  `webauthn/doc.go`.
- Test keys: `ecdsa.ParseRawPrivateKey(elliptic.P256(), <32-byte constant>)` with constants named
  `testKey...` and a comment "test key, never use elsewhere". No real secret anywhere.
- Do not edit `README.md`, `docs/progress.svg`, `docs/bench/`, `docs/ERRORS.md`, `CLAUDE.md` or the
  `justfile`: their pastes go in `docs/superpowers/handoff/approvals.md` (Task 8).
- Commit after each task; never push, never touch another branch.

## Task 1: module, codes, faults

Files: `approvals/go.mod`, `approvals/internal/codes/codes.go`, `approvals/faults.go`,
`jcs/faults.go`, `webauthn/faults.go`; tests `tests/units/approvals/go.mod`, `faults_test.go`.
- Test: every code's number, kind and message as the spec table; `fault.Is(err, jcs.ErrMalformed)`
  and `fault.Is(err, approvals.ErrMalformed)` agree.

## Task 2: `jcs`

Files: `jcs/reader.go`, `jcs/canonical.go`, `jcs/decode.go`, `jcs/doc.go`.
- `Parse(doc, maxBytes)`, `Canonicalize(doc, maxBytes)`, `Decode(doc, maxBytes, v)` as the spec.
- Tests first, each rule of "The reader" its own case: invalid UTF-8 (overlong, surrogate code points
  encoded in UTF-8, truncated), lone surrogate escapes (`"\ud800"`, `"\udc00x"`), a valid surrogate
  pair escape accepted and emitted as UTF-8, control characters, duplicate names (raw and after
  unescaping: `"a"` vs `"a"`), case-colliding names (`"amount"`/`"Amount"`, at depth), every
  refused number form (`1.0`, `1e2`, `-0`, `01`, `+1`, `9007199254740992`, `-9007199254740992`) and
  the extremes accepted (`9007199254740991`, `-9007199254740991`, `0`), depth 32 accepted and 33
  refused, size limit, trailing text, BOM refused, whitespace accepted.
- RFC 8785 vectors: escaping per §3.2.2.2 (`\b \t \n \f \r \" \\`, other controls as `\u00xx`
  lowercase, `/` and non-ASCII unescaped); the UTF-16 sort of §3.2.3 (copy its example names from the
  RFC text; it includes non-BMP and U+E000+ names); §3.2.2's example and Appendix B lines turned into
  refusal tests where they hold non-integers. Cite the section in each test.
- `Decode`: unknown field refused, numbers arrive as `json.Number` into `any`, case-collision refused
  before `encoding/json` sees it.
- Fuzz: `FuzzParse` (no panic; accepted → `Canonicalize` is a fixed point and `Parse` accepts it),
  `FuzzCanonicalize`. Seeds in `testdata/fuzz/<Name>/`.

## Task 3: `webauthn`

Files: `webauthn/assertion.go`, `webauthn/client_data.go`, `webauthn/authenticator_data.go`,
`webauthn/doc.go`.
- `VerifyAssertion` and the order of checks exactly as the spec, with `check` values as listed.
- Known vectors: §16.2 authentication (hex in the extracts file) verifies with the registration's
  public key (decode x, y from the COSE key inside `attestationObject` by hand once, in the test, and
  write them as hex constants with a comment showing the offsets); `RequireUV=true` → `userVerified`.
  §16.4 → `crossOrigin`; §16.5 → `topOrigin`. Take the §16.4/§16.5 authentication values from the
  extracts file (`sed -n` on it), their challenges as given there.
- A test helper in `tests/units/approvals/internal/authn/` (an "authenticator" that builds
  authenticator data from flags and counter, client data from fields, and signs with
  `ecdsa.SignASN1`). Negative tests: each `check` value, a signature over other bytes, a signature
  from another key, a truncated DER, a signature with a high-S counterpart `(r, n−s)` (accepted: ECDSA
  malleability is not a refusal here), client data with `crossOrigin:"false"` (string) refused,
  `challenge` with padding refused, BOM stripped, unknown client-data members accepted.
- Fuzz: `FuzzClientData`, `FuzzAuthenticatorData` (no panic, never accepted without a valid
  signature).

## Task 4: the statement

Files: `approvals/statement.go`, `approvals/doc.go`.
- `Statement`, `ArgsHash`, `EvidenceHash`, `Bytes`, `Challenge`, the text and base64url rules.
- Generate `tests/units/approvals/testdata/vectors.json` once with a small `go test -run
  TestWriteVectors -update` style flag (the flag writes, the default compares): arguments → canonical
  → `ArgsHash` hex; a statement → `Bytes` → `Challenge` hex; evidence → `EvidenceHash`. Commit the
  file; the default test run compares against it.

## Task 5: config, receipt, `Verify`, `CheckCounter`

Files: `approvals/config.go`, `approvals/receipt.go`, `approvals/verify.go`, `approvals/counter.go`.
- `NewVerifier` refusals as the spec (each setting and reason a test).
- `ParseReceipt` limits and refusals; `factors` refused.
- `Verify`'s order exactly as the spec's nine steps; every negative case in the spec's "Negative
  cases" list that concerns approvals, including the four **Host's credential alone** cases and the
  replay cases (same `Nonce` for the same receipt and for its `(r, n−s)` twin).
- `CheckCounter`: both zero accepted, equal/lower refused, unknown accepted.
- Fuzz: `FuzzParseReceipt`, `FuzzVerify` (seeded with a valid receipt; an accepted mutation must keep
  statement, key ID and WebAuthn bytes equal to a seed's).

## Task 6: the manifest

Files: `approvals/manifest.go`.
- `OpenGenesis`, `Next`, `Version`, `Digest`; the rules of the spec, each `reason` a fixed string from
  a closed list declared in one place and documented in `doc.go`.
- Every manifest negative case in the spec, each its own test. A helper in the units module builds
  and signs manifests with the test authenticator.
- Fuzz: `FuzzManifest`.

## Task 7: example, benchmarks

- `tests/units/approvals/example_test.go`: `Example` (Atta builds a statement and its challenge, the
  test authenticator signs, Host verifies, records the nonce) with `// Output:`; the same block in
  `approvals/doc.go`.
- `tests/bench/approvals` (copy `tests/bench/password`'s shape): `BenchmarkVerify`,
  `BenchmarkCanonicalize4KiB`, `BenchmarkNext`.

## Task 8: fuzzing runs, check, handoff

- Run each fuzz target with `-fuzz=<Name> -fuzztime=2m` (one at a time), commit any new corpus entry
  that found a bug together with its fix, and record targets, durations and findings.
- Run, from the repository root, the same steps `just check` runs for the three new modules (gofmt,
  vet, `go test -race -count=1 ./...`), and `just check` itself.
- Write `docs/superpowers/handoff/approvals.md` (copy the shape of `docs/superpowers/handoff/currency.md`):
  what was built, the test and fuzz results, the pastes for `docs/ERRORS.md` (the 919 section), the
  README table row, `CLAUDE.md` lines, and what remains (`just progress`, `just bench-readme`, the
  blind round, Enmanuel's review, the founder's open items).
