# approvals: pre-pilot security review (standing in for Enmanuel's)

Date: 2026-12-04. Reviewer: Claude Fable 5.2, as the review sub-agent. Branch `feat/approvals`, head
`53b4710`. Scope: `approvals/`, `approvals/jcs/`, `approvals/webauthn/`, their tests under
`tests/units/approvals/`, the design `docs/superpowers/specs/2026-12-02-approvals-design.md` (the
15-item checklist at line 581, the threat model at line 45, "Open for the founder" at line 610) and,
read last, the handoff `docs/superpowers/handoff/approvals.md`.

This review stands in for Enmanuel's until he reads it. It changed no code, test or design document;
this file is its only write. Every reproduction ran in a scratch copy outside the repository, with keys
generated at run time.

## 1. Verdict for the pilot

**No-go today. Go once the five conditions below are met.**

The code is not what holds the pilot back. At `53b4710` I found no false approval, no way to move a
receipt to another action, Host, deployment or time, and no way to change the trusted keys without the
signing set's threshold. One second reading exists, in `jcs.Decode`, and it is the only code change I
ask for (finding I-1).

What must happen first:

1. **The founder rules on residual risk 1** (design items 1 and 20: whoever issues login challenges for
   the RP ID can obtain approvals and threshold-signed manifests). The default, "accepted risk", should
   not stand for manifest signing: it is permanent control of a Host. Recommended: a dedicated RP ID and
   origin for approvals and manifest signing, on which no login ever runs and whose code Atta does not
   serve.
2. **I-1 is closed or ruled on with the reproduction in hand**: `jcs.Decode` reads one member name two
   ways, depending on the target. Closing it is a change to the package, so that change needs this
   review again, as the design's warning says.
3. **The app's TypeScript port exists and passes `vectors.json`** (residual risk 2), and the design says
   who serves the app's code (I-3). Until then a compromised Atta can obtain a genuine approval for an
   action the person did not see.
4. **Atta's and Host's records are built and reviewed** (handoff D3 and D4): the consumed-nonce set, the
   counter compare-and-set, the persisted manifest head and its checkpoint. `Verify` alone accepts a
   replayed receipt, by design; nothing in this repository shows a caller doing its part.
5. **Manifest signing and enrollment get a written procedure** (I-2), and the founder sets a maximum
   staleness for manifests (handoff item 21).

Counts: 0 blockers, 3 important, 7 minor.

## 2. What was run

| What | Result |
|---|---|
| `go vet ./...` in `approvals`, `tests/units/approvals`, `tests/bench/approvals` | clean in all three |
| `go test -race -count=1 ./...` | not run: `-race` needs cgo and this Windows machine has no C compiler (`go: -race requires cgo`) |
| `go test -count=1 ./...` (no race detector) in the three modules | all pass: 5 test packages in the units module, 1 in the bench module; `approvals` itself has no test files, by the repository's layout |
| 59 single-line mutants of the security checks, in a scratch copy, against the unit tests | 59 killed, 0 survived (appendix B) |
| An independent implementation (Perl, no shared code) of the canonical form and the five tagged digests against `testdata/vectors.json` | 29 of 29 values reproduced |
| Nine reproduction tests, R1 to R9 (appendix A) | as described in each finding |

Go 1.27.4 windows/amd64, `GOTOOLCHAIN=local`. The modules declare `go 1.26.0` and the handoff's runs
were on 1.26.0; everything passes on 1.27.4 too. The race detector result is the handoff's word
(`go test -race` on 2026-12-03, and CI on Linux), not mine. Fuzzing was not repeated.

Primary sources, downloaded on 2026-12-04 and quoted in section 8: W3C Web Authentication Level 3
(Recommendation of 25 August 2026, `https://www.w3.org/TR/webauthn-3/`), RFC 8785, RFC 8259, RFC 7493.

## 3. The checklist

Verdicts are PASS, FAIL or NEEDS-FOUNDER. "PASS (package)" means the package does its part and the
rest is a caller's duty that no code in this repository performs yet.

| # | Item | Verdict | Evidence |
|---|---|---|---|
| 1 | The statement binds every field the executor uses, the Host included | PASS (package) | `statement.go:40-52` and `84-110` (twelve members, all in the challenge); `verify.go:136-155` compares deployment, host, proposal, capability, jobVersion, argsHash, evidenceHash, then Atta's nonce and times. `TestStatement_EveryFieldChangesTheChallenge`, `TestVerify_Mismatch`, `FuzzVerifyFields`. Mutants M16, M17, M51, M54, M55 (a comparison dropped) all killed. "Nothing the executor runs is outside it" is a property of Host's executor, which is not in this repository: see gap G7 |
| 2 | `ArgsHash` and `EvidenceHash` come from what will be executed, never from the receipt; the executor decodes with `jcs.Decode` | PASS, with I-1 and M-2 | `verify.go:121` recomputes `ArgsHash(want.Args)`; the receipt's hashes are only compared (`verify.go:145-146`). `TestVerify_ArgumentsAreHashedNotTrusted`. The evidence hash is supplied by the caller, not computed by `Verify` (M-2). The decode half holds for values and fails for names (I-1) |
| 3 | Domain separation: five tags plus `type` | PASS | `statement.go:21-28`. The five tags share 20 bytes and then differ (`args`, `evidence`, `approval`, `manifest-body`, `manifest`); `manifest\x00` and `manifest-body\x00` differ at the byte after `manifest`, so no tag is a prefix of another. `TestStatement_DomainSeparation`; mutant M42 (approval tag set to the manifest tag) killed by 82 tests |
| 4 | The strict reader | PASS | `jcs/reader.go:107-126` (size first, BOM), `184-228` (integers), `263-322` and `335-363` (duplicate and case-folded names), `367-469` (UTF-8, controls, surrogates, noncharacters), depth at `231` and `264`. R7: all 2,994 pairs of runes that Unicode simple folding makes equal are refused in one object. Mutants M43 to M47 and M59 killed. Compared with RFC 8259 sections 7 and 8, RFC 7493 sections 2.1 to 2.3 and RFC 8785 section 3.1 (section 8): the reader is equal or stricter on every point |
| 5 | The canonical form against RFC 8785; shared code; the port shares the vectors | PASS for Go; the port is NEEDS-FOUNDER | `jcs/canonical.go:45-80` (no whitespace, members sorted), `86-111` (string escapes of section 3.2.2.2), `118-139` (UTF-16 code unit order of section 3.2.3). `TestCanonicalize_RFC8785_Section323_SortOrder` holds the RFC's own example. My Perl implementation reproduces all 29 committed values. Mutant M52 (rune order instead of UTF-16 order) killed. Atta and Host call the same `ArgsHash` and `Statement.Bytes`. The TypeScript port does not exist (founder item 2) |
| 6 | WebAuthn section 7.2: each step implemented or listed as the app's | PASS | Step by step in section 3.1 below, against the text of section 7.2 |
| 7 | Origins exact, RP ID per deployment, both from configuration | PASS | `webauthn/client_data.go:63` and `86-93` (string equality with a configured list); `config.go:79-136`; an https origin must be the RP ID or under it, `config.go:204`. Mutants M09 and M49 killed. WebAuthn 13.4.9 allows exact matching; 13.4.8 warns about subdomains, which is why the list stays exact |
| 8 | UV and UP required; AT clear; ED handling; BS without BE | PASS | `webauthn/authenticator_data.go:46` (UP), `51` (UV), `56` (AT), `60` (BS without BE), `67` (ED and length). `RequireUV: true` for approvals (`verify.go:191`) and for manifest signatures (`manifest.go:272`). Mutants M01 to M05, M15 and M31 killed |
| 9 | `ecdsa.VerifyASN1` on P-256; the point checked when the manifest is read | PASS | `webauthn/assertion.go:69` (P-256 only) and `97`; `manifest.go:439` (`ecdsa.ParseUncompressedPublicKey`). R6: a hybrid prefix, a point off the curve, the zero point and a padded compressed point are each `Invalid public key`. Mutant M12 killed by 37 tests |
| 10 | Replay: the caller's atomic record of nonce and counter; never keyed on signature bytes | PASS (package) | `Verify` returns `Nonce` and `NonceRetention` (`verify.go:200-207`) and keeps no state. `TestVerify_ReplayIsKeyedOnTheNonce` and `TestBlindVerifyMalleatedSignatureSameNonce`: the `(r, n-s)` twin verifies and returns the same nonce. `counter.go:9-14`; mutant M39 killed. The record itself is Atta's and Host's and is unbuilt (condition 4) |
| 11 | The manifest | PASS (package) | Pin before the body is read, `manifest.go:167`; version 1 and no `previous`, `174-179`; signers are active admins of the signing set and every signature must verify, `270-286`; one signature per key ID, `343`; threshold from 2 to the active admins, `398-405`; `Next`: version, step, `previous`, removal, key change, reactivation, `243-262`; duplicate ID and public key, `455-462`. Mutants M22 to M38, M53, M57, M58 all killed. A fork by since-revoked admins and a stale prefix (R9) are accepted, as the design says: the defense is Host's record (condition 4) and a staleness rule (founder item 21) |
| 12 | Residual risks 1, 2, 3, 8, 9, 10 accepted or mitigated | NEEDS-FOUNDER | None is closed in code and none can be. Risk 1 needs a ruling, 2 and 3 need the port, 8 and 9 need the callers, 10 needs an installation procedure. Section 6 |
| 13 | Faults and logs carry no secret | PASS | The module has 50 `fault.New` sites; I read each. Pairs hold only fixed strings (`reason`, `field`, `check`, `argument`, `setting`, `use`, `part`), a key ID the manifest lists, or a body's version read after the pin or the signatures vouch for it. No `fmt`, `log`, `os` or `net` call anywhere in the module; `jcs.Decode` discards `encoding/json`'s error text. `TestVerify_ErrorsNeverHoldTheSecrets` and its siblings for the manifest, the receipt, the parser and the assertion |
| 14 | Fuzzing durations and findings | PASS, as recorded | Handoff, "One-hour fuzz runs (2026-12-04)": ten targets, one hour each, snapshot `1a64844`, 1.01 billion executions in all, no finding. `git diff --stat 1a64844 53b4710` shows only the handoff file, so the fuzzed code is the head's. The logs are under `.superpowers/`, which is not in the repository, so I could not read them. One early engine failure of `FuzzParseReceipt` is unexplained and never recurred |
| 15 | Time: the verifier's own clock, maximum TTL, skew bound | PASS (package) | `verify.go:158-169`; bounds in `config.go:114-126` (TTL 10 s to 15 min, skew at most 2 min). Mutants M18, M19, M20 (each boundary moved by one second) killed. R4: times at 0 and 2^53-1 give `ErrTTLTooLong`, `ErrNotYetValid` or `ErrExpired`, no overflow. `now` is a parameter, so "the verifier's own clock" is the caller's to keep |

### 3.1 Item 6, step by step

Against section 7.2 as downloaded (quoted in section 8).

| Section 7.2 step | Where |
|---|---|
| Options, `navigator.credentials.get()`, the response type, client extension results | The app's; listed in `webauthn/doc.go` |
| `allowCredentials` and `credential.id`; the user and the credential record; `userHandle` | The app's; listed. The key is found by the receipt's key ID in the manifest and bound by the signature (`verify.go:171-180`) |
| UTF-8 decode of `cData`, a leading BOM stripped | `client_data.go:21-24`; the hash is still over the bytes as received (`assertion.go:92`) |
| Parse `JSONtext` | `client_data.go:30`, the strict reader, unknown members kept (section 5.8.1) |
| `C.type` is `webauthn.get` | `client_data.go:50` |
| `C.challenge` equals the base64url of the challenge | `client_data.go:57-59`, as strings, constant time |
| `C.origin` is expected | `client_data.go:63` |
| `C.crossOrigin` true, `C.topOrigin` present | Both refused (`client_data.go:69-74`): the relying party never expects an iframe |
| `rpIdHash` | `authenticator_data.go:33-36` |
| UP set | `authenticator_data.go:46` |
| UV set when required | `authenticator_data.go:51`; always required by this module's callers |
| BS not set without BE | `authenticator_data.go:60` |
| BE and BS compared with the stored record | Not policy here; listed |
| Hash of `cData`; signature over `authData` and the hash | `assertion.go:92-99` |
| `signCount` | The caller's, with `CheckCounter`; listed |
| Extension outputs | Ignored, which the section allows; listed. The bytes are still signed |
| Update the credential record | The caller's; listed |

Beyond section 7.2 the code also applies section 6.1 (the AT flag must not be set in an assertion; the
length rule for ED).

## 4. Findings

### Blockers

None.

### Important

#### I-1. `jcs.Decode` reads one member name two ways

**Where.** `approvals/jcs/decode.go:76-100` (it delegates to `encoding/json` at lines 92-95); the claim
in its comment at lines 30-32; handoff, "Open for the founder", item 19.

**The defect.** The reader refuses two names in one object that are equal under case folding, so a
struct never receives two candidates for one field. It does not refuse a single name that differs from
the field's name only in case. `encoding/json` matches that name to the field. A target that is a
struct therefore reads the member; a target that is a map, or any reader that looks names up exactly,
does not see it under the expected name. Both go through `jcs.Decode`, the decoder the design tells
executors to use so that "the verifier and the executor read the same values".

**Reproduction (R1).** Arguments `{"AMOUNTMINOR":999999,"currency":"USD"}`. `ArgsHash` accepts them, a
passkey signs the statement and `Verify` returns an `Approval`. Then:

```go
var generic map[string]any
jcs.Decode(args, 1<<10, &generic)   // nil error
_, seen := generic["amountMinor"]   // false

type payment struct {
	AmountMinor int64  `json:"amountMinor"`
	Currency    string `json:"currency"`
}
var p payment
jcs.Decode(args, 1<<10, &p)         // nil error; p.AmountMinor == 999999
```

A member named U+212A followed by `ind` (the Kelvin sign, which renders as `K`) fills a field tagged
`kind` the same way. A name with an underscore (`amount_minor`) is refused as `Not decodable`, so the
fold is exactly Unicode simple case folding.

**A failure scenario.** A proposal's arguments come from Atta, where an agent writes them. A limit
check, an audit record or the app's summary reads the amount by its exact name and finds none; the
executor's struct runs 999999. The person did sign these bytes, so this is not a forged approval: it is
an approved document that two honest readers understand differently. It becomes a false approval in
effect as soon as the app shows a summary built from field names instead of the raw canonical document,
or as soon as any policy in Atta or Host inspects arguments as a map.

**Why important and not a blocker.** Exploiting it needs someone who chooses the arguments (a
compromised or misled Atta) and a second reader that matches names exactly. Neither the app nor any
policy code exists yet. It is a second reading through the package's own decoder all the same, which
the design lists as an anti-goal.

**Recommended action.** Make `jcs.Decode` refuse a member whose name is not byte-equal to the JSON name
of the struct field it fills (walk the parsed value beside the target type, as `checkTarget` already
walks the type), or use a decoder that matches names exactly. Add vectors to `vectors.json` for a name
that differs from a schema only in case, so the port agrees. If the founder keeps today's behaviour,
item 19 must say that it binds Host and Atta too, not only the app's display.

**Follow-up.** Fixed in c991cf0 (tests 7463d24 and 65fb186): `jcs.Decode` refuses a member whose name is not
byte-equal to its struct field's JSON name (`ErrInvalidArgs`, reason `Name not exact`), by walking the parsed
value beside the target type. Pending Opus validation.

**Follow-up.** Fixed in 283c381 (tests b120b62 and 3c9c84d), round 2, pending validation: on Go 1.27
`encoding/json` runs on json v2 in v1 mode, which read tags the v1 field set did not follow, so
`jcs.Decode` now refuses at the type level a tag name that is not a valid tag name (`Tag name`), a tag
option other than `omitempty` and `omitzero` (`Tag option`) and a type with an `UnmarshalJSONFrom` method
(`Streaming decoder`), and the tests run with and without `GOEXPERIMENT=nojsonv2`.

**Follow-up.** Fixed in c25af7d (tests 564cb58), round 3, pending validation: round 2 failed validation, and its
claim that for every type `Decode` accepts v1 and v2 have the same fields under the same names was false
(it is withdrawn in the code's docs, the design and the handoff). `jcs.Decode` now refuses an unexported
embedded field whose tag has a name (`Unexported embed tag`) and an unexported embedded pointer to a struct
(`Unexported embed pointer`), recovers a decoding panic as `Decoder panic`, and hands `encoding/json` the
canonical bytes of the document, so a time spelled with an escape is read alike on Go 1.26 and 1.27 and a
`json.RawMessage` or custom `UnmarshalJSON` receives the canonical bytes of its member. The tests add a golden
table of declared named types and a mutation test for every refusal reason. The guarantee holds as far as
those tests prove it, on Go 1.27 default and `GOEXPERIMENT=nojsonv2`; Go 1.26 is assumed equal to `nojsonv2`
and is verified by the coordinator with `-race`.

Follow-up (2026-12-04, validation of round 3, an Opus reviewer): **PASS**. A cross-setting differential of
8,500 generated named types and 454,500 documents gave 0 differences and 0 panics; 41 new mutants, 34
killed, 5 equivalent, 2 closed by the lead afterwards (a case variant behind `**T`, `[]**T` and
`map[string]**T`; a map key type with only `UnmarshalJSON`, refused on purpose and now documented as
conservative), with four doc corrections (the unexported-pointer panic depends on the tag, not the
toolchain; `Unexported embed tag` over-refuses non-struct kinds by design; "each refusal reason has a
test"). Noted, not changed: `big.Float` read through `UnmarshalText` rounds to 64 bits and accepts several
spellings for one value, the same on both settings, under the "its author's decoder" exception.

#### I-2. Nothing defends what an administrator signs, or which key is enrolled

**Where.** Design, "Threat model" (lines 45-57), the non-goals (lines 36-40: registering passkeys and
building manifests are left to the app and to a `g3` command "later"), residual risks 2 and 10.

**The defect.** A manifest signature is a passkey assertion over the SHA-256 of body bytes. An
administrator's passkey prompt shows the RP ID and nothing else. Residual risk 2 states this problem
for approvals and gives the app a duty (recompute the challenge from what is displayed). No sentence
states it for manifests, where the stake is higher, and no row covers enrollment: who takes a new
passkey's public key from the registration ceremony and puts it in the next body.

**A failure scenario.** Atta relays a new approver's public key from the registration ceremony, or the
tool that builds the body runs on a compromised workstation. The body lists the attacker's key with the
use `approve` (or `admin`). Two honest administrators run a genuine manifest ceremony, not a disguised
login, and sign it. `Next` accepts it: every rule holds. The outcome is the one residual risk 1
describes, permanent control of a Host, without needing login confusion. WebAuthn 13.4.4 names the same
substitution at registration.

**Recommended action.** Add a row to the threat table and requirements for the tool: each
administrator sees, on a device and in code that Atta does not serve, the difference between the
current head and the body about to be signed (keys added, revoked, uses changed, threshold) and the
challenge recomputed from it; a new key's fingerprint is confirmed out of band with its holder before
anyone signs; the genesis ceremony is written down. The manifest tool is protocol code and needs the
same review as this package.

**Follow-up.** Done, pending validation: `Manifest.Review(body) (Change, error)` (tests e55024c, code
7dda188, docs in the next commit on the branch) checks an unsigned successor body against the head with
the body rules `Next` applies, through one shared function, and returns the keys added (each with its
SHA-256 fingerprint), revoked and given other uses, the versions and thresholds and the challenge `Next`
verifies; the package stays verify-only. The design has a new section "Manifest signing and enrollment"
(requirements, the genesis ceremony step by step, the procedure for each later manifest: each
administrator runs `Review` on their own device against their own copy of the head, fingerprints are
confirmed out of band, registration output is never relayed through Atta unverified, one administrator
key per person on separate accounts or hardware keys with threshold + 1 administrators, the tool is
protocol code with the same review), threat rows G1 and G3 (and G2), the "lost passkey" row corrected
(M-6), and founder items 24 and 25 (item 25 records your recommendation to refuse a key with both uses
for the pilot; the code is unchanged). Not done: the manifest tool itself, and a review of a genesis
(`Review` needs a head). `FuzzManifestReview` ran 10 minutes (1,580,948 executions, no finding) and 11
body-rule mutants were killed by both the `Review` and the `Next` tests.

Follow-up (2026-12-04, validation of I-2 and I-3, an Opus reviewer): **PASS**, no blocker or important
finding. Its four minor points were closed by the lead: `ReviewGenesis` for the genesis ceremony,
`Change.Digest` and the active-administrator counts, the fingerprint's exact encoding and full comparison
in the design, a test for a key gaining only `approve`, and `Review`'s doc on size faults.

#### I-3. The app is the trust anchor of residual risk 2, and the design does not say who serves it

**Where.** Design, residual risk 2 (lines 72-83) and the threat table's "compromised Atta" row
(line 57); handoff D2.

**The defect.** The defense against a compromised Atta showing one action and signing another is code
in the app (the TypeScript port). The design calls the attacker "a compromised Atta (or app backend)"
and places the defense in "the app" without saying that the app's code must come from somewhere the
attacker does not control. If Atta, or infrastructure deployed with it, serves the page that runs the
ceremony, the port is served by the attacker and defends nothing. WebAuthn 13.4.8: "Any malicious code
executing on an origin within the scope of a Relying Party's public key credentials has the potential
to invalidate any and all security guarantees WebAuthn may provide."

**A failure scenario.** Atta is compromised. It serves an app build whose display shows "update a
contact's name" and whose ceremony signs the challenge for "delete all contacts". The receipt is
genuine and Host executes. The same holds for script injected into any of the configured origins (up
to 16), and for a third-party script on them.

**Recommended action.** State the boundary in the threat model: the approval origin's code is built and
served independently of Atta, with no third-party script and a strict Content Security Policy, or it is
a native app with its own release path. Decide it together with founder item 1: the dedicated RP ID
and origin recommended there are the natural place for it. Until it is stated, the port required
before the pilot may be built in the one place where it cannot help.

**Follow-up.** Written, pending the founder's ruling (docs in the commit after 7dda188): the design's
threat model and residual risk 2 now state the boundary (the approval ceremony's code, web or native, is
built and served independently of Atta, from an origin Atta does not serve, with no third-party script and
a strict Content Security Policy, or is a native app with its own release path), the threat table has row
G2 (whoever serves the app's code; script on any configured origin, with the §13.4.8 quotation), and it is
tied to founder item 1 and to the new item 23 (who builds and serves the approval app's code; default and
recommendation: a dedicated origin under a dedicated RP ID, built and deployed separately from Atta). The
port's requirements in the handoff's D2 and the design gain M-5 (the display escapes control, format and
bidirectional characters visibly, in values and names). No code changed for this finding: the boundary is
the founder's decision.

### Minor

**M-1. `Verify` tells a sender with no key which field of its guess is wrong.** `verify.go:136-155`
runs before the key is looked up and before any signature is checked. R2: a receipt with a junk
assertion and an unknown key ID gets `ErrMismatch field=argsHash` for a wrong guess of the arguments and
`ErrUnknownKey` for the right one; the fields answer in order (deployment, host, proposal, capability,
jobVersion, argsHash, evidenceHash). Whoever can submit receipts to a verifier and see its faults can
confirm low-entropy arguments or evidence of a pending action. Action: either verify the signature
before the comparison, or have Host and Atta return one opaque refusal to the sender and keep the fault
for their own logs; say which in `doc.go`.

**M-2. The evidence hash is the caller's word, and `Verify` does not hand back what to execute.**
`Expected.Args` is raw bytes that `Verify` hashes; `Expected.EvidenceHash` (`verify.go:18`) is a hash,
so `Verify` cannot tell a hash recomputed from the caller's own evidence from one copied out of the
receipt, which would make the check compare the receipt with itself. Only the zero value is caught.
Likewise the executor must remember to decode the very slice it passed as `want.Args`. Action: take the
evidence bytes (or document the copy hazard in `Expected`), and consider returning the canonical
arguments in `Approval` so the executor decodes what was verified by construction.

**M-3. The threat table promises more than the code gives for a stale manifest.** Design line 56: a
stale or rolled-back manifest must not "be accepted", defended by increasing versions and replay from
the genesis. A prefix of the chain is accepted. R9: with version 2 revoking an approver, a verifier
still holding version 1 approves with that key a year later. A withheld manifest, a truncated store or
a restored backup is enough; if Atta delivers manifests, the attacker of the main row controls
revocation. Residual risks 4 and 9 and founder item 21 say this; the table row does not. Action:
correct the row and name the delivery channel as a trust boundary.

**M-4. Signature counters see less than the design suggests.** Each verifier keeps its own count, so a
cloned authenticator used against a Host the original never talks to is never noticed. Manifest
signatures discard the counter (`manifest.go:278`), so a cloned administrator key is never noticed at
all. With synced passkeys the count is zero anyway (residual risk 6). Action: say so in the threat
model, so nobody counts the counter as a defense for administrator keys.

**M-5. Arguments may hold characters that display as something else.** R8: a right-to-left override
(U+202E), a NUL and other invisible characters in a string are accepted, hashed and decoded as they
are, which is correct for RFC 8785 (section 3.1: strings are preserved "as is"). The duty to show them
safely is the app's, and neither residual risk 2 nor D2 lists it. Action: add to the port's
requirements that the display escapes control, format and bidirectional characters visibly, in values
and in names.

**M-6. The threshold counts keys, not people or authenticators.** `manifest.go:282` and `392-405`. The
threat table's row for "one administrator's lost passkey" (line 55) assumes two keys are two holders.
Two administrator passkeys in one sync account, or two keys enrolled by one person, meet a threshold
of 2 with one compromise. No attestation is checked, so the manifest cannot show the difference.
Action: a written enrollment rule (one administrator key per person, in separate accounts or on
separate hardware keys), next to the existing advice to keep threshold + 1 administrators.

**M-7. The design's "Open for the founder" is out of date.** It lists 13 items; the handoff lists 22.
The checklist sends the reviewer to the design. Missing there: 14 (no `null`), 15 (version step),
16 (single-label hosts), 17 (`Verify` alone accepts a replay), 18 (fixed, not configurable) and 19
(name matching, I-1). Action: copy items 14 to 22 into the design or point the design at the handoff.

## 5. The threat model

The table at design line 45 has six attackers and one asset (writes to the client's system). What is
missing, most serious first:

| # | Missing | Why it matters |
|---|---|---|
| G1 | Whoever builds a manifest body or enrolls a key (the `g3` tool, the workstation, Atta at registration) | I-2: a genuine threshold signature over a body nobody read |
| G2 | Whoever serves the app's code; script on a configured origin | I-3: the defense of residual risk 2 lives there. WebAuthn 13.4.8 |
| G3 | The approver's or administrator's device, and the passkey provider or sync account behind it | Synced passkeys are accepted and no attestation is checked, so taking over one cloud account yields the key, with user verification on the attacker's own device. Residual risks 5 and 6 touch this; no row names the attacker or says what limits the damage (for approvals nothing but revocation; for manifests the threshold, see M-6) |
| G4 | A legitimate approver acting alone, or coerced | One `approve` key approves any proposal for any Host of the deployment. The statement does not name who must approve, and approvals have no threshold. That is the stated non-goal (roles are the app's), but the model should say that an approval is one person's word and that callers may require a given `Approval.KeyID` |
| G5 | Host's own state and clock as assets | A restored snapshot or backup rolls back the nonce set, the counters and the manifest head together. Residual risk 8 covers a clock stepping back, not storage stepping back. A receipt lives at most 15 minutes, so the window is small for approvals and unbounded for the manifest head (M-3) |
| G6 | The channel that delivers manifests to Host | M-3: revocation is only as strong as delivery |
| G7 | Who decides that an action needs an approval | The model protects writes. If Atta's word says whether a capability is a write, a compromised Atta skips the approval. Host must decide from its own table. The checklist's item 1 ("nothing the executor runs is outside it") cannot be checked until that code exists |
| G8 | Assets other than writes | Reads (a compromised Atta can exfiltrate through capabilities that need no approval); availability (an unauthenticated 512 KiB manifest costs about 103 MiB of allocation, as measured in the handoff); the receipts as the record of who approved what (nothing says who keeps them) |
| G9 | The shared RP ID across deployments | The design gives `g3deon.app` as the RP ID of G3deon-hosted deployments. The deployment field keeps receipts apart, but one compromised issuer of login challenges for that RP ID reaches every deployment at once. This widens residual risk 1 and argues for the dedicated RP ID |

The six rows that are there hold as written, with two corrections: the "stale or rolled-back manifest"
row (M-3) and the "one administrator's lost passkey" row (M-6).

## 6. Items needing the founder

In the order I would rule on them.

| Item | Default today | My recommendation |
|---|---|---|
| 1 and 20: login-challenge confusion, approvals and manifests | Accepted risk | A dedicated RP ID and origin for approvals and manifest signing, where no login runs and Atta serves nothing. Do not start the pilot on the default for manifest signing. A gate |
| 19: name matching in `jcs.Decode` | Kept; "the app must show the canonical arguments" | Close it in `Decode` (I-1). The handoff's note that "one reading still holds" is not what R1 shows |
| 2: the TypeScript port | Required before the pilot, not built | A gate, together with I-3 (who serves it) and M-5 (what it must escape) |
| 17: replay and counter are the caller's | By design | A gate: review Atta's and Host's records before either relies on `Verify` |
| 21: maximum staleness of a manifest | None | A gate for any pilot that revokes a key. A head checkpoint pinned out of band, as D4 says, plus an alarm when Host has seen no manifest for a set time |
| New: manifest signing and enrollment procedure | Unwritten | I-2 and M-6 |
| New: who decides which capabilities need approval | Unwritten | G7: Host, from its own table |
| 5: one key may hold `approve` and `admin` | Allowed | Refuse it for the pilot. A passkey used every day for approvals should not also be able to sign a manifest; with residual risk 1 open it doubles what one confused ceremony can do |
| 12: a counter that does not increase | Refused | Keep. Expect honest refusals when one person approves twice within minutes and the receipts arrive out of order (WebAuthn 6.1.1 names this case) |
| 3, 4, 6 to 11, 13 to 16, 18, 22 | As built | No objection. Each default is the stricter reading |

## 7. Overlap with the earlier audit

I formed the findings above from the code, the tests and the specifications, wrote them down, and only
then read the handoff. One caveat: the design itself summarizes the earlier audit's actions S1 to S9,
so I had seen that summary. The earlier audit's own file (`.superpowers/approvals/security-audit-fable.md`)
is not in the repository and I have not read it.

| Mine | Already known? | Note |
|---|---|---|
| I-1 | Yes, as founder item 19 | Known as a behaviour, ruled harmless ("one reading still holds"). I disagree: R1 is two readings through `jcs.Decode`. The audit's "no second reading" holds between the verifier's hash and the executor's values, not between two targets of the decoder |
| I-2 | No | Residual risk 2 and D2 are about approvals; residual risk 10 is about the pin, not about who builds what is pinned or signed |
| I-3 | In part | D1 asks for an origin "not served by Atta" for the RP ID question. Nothing says it for the app that carries the port |
| M-1 | No | |
| M-2 | No | |
| M-3 | In part | Residual risks 4 and 9, D4 and item 21 say it; the threat table still claims the opposite |
| M-4 | In part | Residual risk 6 and D3 cover synced passkeys and the compare-and-set, not per-verifier blindness or manifest signatures |
| M-5 | No | |
| M-6 | In part | D4 says keep threshold + 1 administrators; nothing says they must be different people or accounts |
| M-7 | No | |

The earlier rulings, one by one:

- **S1**, and the all-or-none binding that followed: agree. `partialBinding` (`verify.go:34-46`) is
  right, and mutants M50 and M51 are killed.
- **S2, S3** (risk 1 covers manifests; a since-revoked administrator can fork from an older manifest):
  agree with both and with leaving the defense to Host's record, since `Next` has no state. I would add
  that the design's rule "Host replays its chain from the genesis at start" is safe only if the stored
  chain cannot be rewritten or a checkpoint is pinned; D4 says the second half.
- **S4** (the `refused` vectors): agree. My independent check covers the accepted vectors.
- **S5** (memory figures): accepted as measured; not repeated.
- **S6** (boundary tests after surviving mutants): agree. My 59 mutants, chosen without knowing the
  audit's 135, were all killed.
- **S7** (retention margin, compare-and-set, `[]byte`, `json.RawMessage`): agree.
- **S8** (an https origin must be in the RP ID's scope): agree; `config.go:204`, mutant M49 killed.
- **S9** (three new fuzz targets): accepted as recorded.
- **Reserved flag bits ignored**: agree. Section 7.2 checks none of them.
- **Unicode simple folding for collisions**: agree with refusing them. It does not settle the single
  name (I-1).
- **The unexplained early failure of `FuzzParseReceipt`**: accepted. No corpus file was written and
  about 687 million later executions were clean. It stays unexplained.
- **D1**: agree with the recommendation, and more strongly than its default. **D2**: agree, plus I-3
  and M-5. **D3**: agree. **D4**: agree, plus M-3.
- **The audit's verdict** (nothing in the code blocks the pilot; the blockers are outside it): agree
  for false approvals and key control. I-1 is the one place where I ask for a code change first.

## 8. Primary sources relied on

W3C Web Authentication Level 3, Recommendation of 25 August 2026.

- Section 7.2: "Verify that the value of C.type is the string webauthn.get." "Verify that the value of
  C.challenge equals the base64url encoding of pkOptions.challenge." "Verify that the value of C.origin
  is an origin expected by the Relying Party." "If C.topOrigin is present: Verify that the Relying Party
  expects this credential to be used within an iframe that is not same-origin with its ancestors."
  "Verify that the rpIdHash in authData is the SHA-256 hash of the RP ID expected by the Relying Party."
  "Verify that the UP bit of the flags in authData is set." "If user verification was determined to be
  required, verify that the UV bit of the flags in authData is set." "If the BE bit of the flags in
  authData is not set, verify that the BS bit is not set." "Let hash be the result of computing a hash
  over the cData using SHA-256. Using credentialRecord.publicKey, verify that sig is a valid signature
  over the binary concatenation of authData and hash." "The Relying Party MAY ignore any or all
  extension outputs." And the note: "any leading byte order mark (BOM) must be stripped."
- Section 7.2, on the counter: "less than or equal to credentialRecord.signCount: This is a signal, but
  not proof, that the authenticator may be cloned. [...] A race condition exists where the Relying Party
  is processing assertion responses in an order other than the order they were generated at the
  authenticator. [...] Whether the Relying Party updates credentialRecord.signCount below in this case,
  or not, or fails the authentication ceremony or not, is Relying Party-specific."
- Section 6.1: "For assertion signatures, the AT flag MUST NOT be set and the attestedCredentialData
  MUST NOT be included." "If the AT and ED flags are not set, it is always 37 bytes long."
- Section 6.1.1: "Authenticators that do not implement a signature counter leave the signCount in the
  authenticator data constant at zero." "If either is non-zero, and the new signCount value is less than
  or equal to the stored value, a cloned authenticator may exist, or the authenticator may be
  malfunctioning, or a race condition might exist".
- Section 13.4.3: "the returned challenge value in the client's response MUST match what was generated.
  [...] Tolerating a mismatch will compromise the security of the protocol." "Challenges SHOULD therefore
  be at least 16 bytes long." The statement's nonce is 16 to 64 bytes and the challenge is 32.
- Section 13.4.4: "it is possible for a man-in-the-middle attacker to replace the PublicKeyCredential
  object, including the attestation statement and the credential public key to be registered".
- Section 13.4.8: quoted in I-3. Also: "the Relying Party by default SHOULD NOT allow a subdomain origin
  when verifying the assertion."
- Section 13.4.9: "The Relying Party MUST NOT accept unexpected values of origin". "Validation MAY be
  performed by exact string matching".

RFC 8785.

- Section 3.1: "JSON objects MUST NOT exhibit duplicate property names." And, on strings: "all
  components involved in a scheme depending on JCS MUST preserve Unicode string data "as is"."
- Section 3.2.1: "Whitespace between JSON tokens MUST NOT be emitted."
- Section 3.2.2.2, the two rules, verbatim:

  ```text
  *  If the Unicode value falls within the traditional ASCII control
     character range (U+0000 through U+001F), it MUST be serialized
     using lowercase hexadecimal Unicode notation (\uhhhh) unless it is
     in the set of predefined JSON control characters U+0008, U+0009,
     U+000A, U+000C, or U+000D, which MUST be serialized as \b, \t, \n,
     \f, and \r, respectively.

  *  If the Unicode value is outside of the ASCII control character
     range, it MUST be serialized "as is" unless it is equivalent to
     U+005C (\) or U+0022 ("), which MUST be serialized as \\ and \",
     respectively.
  ```

  And its note: "Since invalid Unicode data like "lone surrogates" (e.g., U+DEAD) may lead to
  interoperability issues including broken signatures, occurrences of such data MUST cause a compliant
  JCS implementation to terminate with an appropriate error."
- Section 3.2.2.3 is not implemented: the reader accepts integers only, so every number the canonical
  form writes is the decimal form ECMAScript gives an integer below 2^53. Non-integers are refused, not
  canonicalized, which is stricter than the RFC and fails closed.
- Section 3.2.3: "Property name strings to be sorted are formatted as arrays of UTF-16 [UNICODE] code
  units. The sorting is based on pure value comparisons, where code units are treated as unsigned
  integers, independent of locale settings."

RFC 7493, section 2.1: member names and strings "MUST NOT include code points that identify Surrogates
or Noncharacters"; section 2.2: an integer outside "[-(2**53)+1, (2**53)-1]" cannot be expected to be
exact; section 2.3: "Objects in I-JSON messages MUST NOT have members with duplicate names."
RFC 8259, section 8.1: text "MUST be encoded using UTF-8" and implementations "MUST NOT add a byte
order mark"; section 7 on the control characters that must be escaped.

## Appendix A. Reproductions

Scratch tests, outside the repository (`Downloads\approvals-review-scratch` on the review machine, not
committed), in a copy of `approvals`, `fault` and `tests/units/approvals`. All keys come from
`ecdsa.GenerateKey` at run time.

| # | What it shows | Result |
|---|---|---|
| R1 | One approved document, read by a map and by a struct through `jcs.Decode` | Two readings (I-1) |
| R2 | A receipt with no valid signature and an unknown key | `ErrMismatch field=argsHash` for a wrong guess, `ErrUnknownKey` for the right one (M-1) |
| R3 | Zero values of `Verifier` and `Manifest`, in six combinations | All refused. A zero verifier with a zero manifest gets past the trust check and fails at `field=deployment`, because no statement can carry an empty deployment |
| R4 | `issuedAt` and `expiresAt` at 0 and at 2^53-1; a clock at 2^60 seconds | `ErrTTLTooLong`, `ErrNotYetValid`, `ErrExpired`; no overflow |
| R5 | A receipt whose statement is spelled with escapes, another member order and whitespace | Verifies as the same statement: one reading |
| R6 | A hybrid-prefix key, a point off the curve, the zero point, a padded compressed point | Each `Invalid public key` |
| R7 | Every pair of runes equal under Unicode simple folding, as two names of one object | 2,994 pairs, all refused |
| R8 | Probes of `jcs.Decode`: two fields named `a` and `A`, `[104,105]` into `[]byte`, 2^53-1 into `float64` and `any`, a preset target, 300 into `int8`, a NUL, a bidirectional override | As documented; the override and the NUL are accepted (M-5) |
| R9 | A key revoked in version 2, verified against version 1 a year later | Approved (M-3) |

## Appendix B. Mutants

Each mutant is one edit in a scratch copy of `approvals/`, run against the unit tests
(`go test -count=1 . ./jcs ./webauthn` in the units module). All 59 compiled and all 59 were killed.

| Area | Mutants | What was removed or moved |
|---|---|---|
| `webauthn` authenticator data | M01 to M06 | UP, UV, AT, BS without BE, ED and length, `rpIdHash` |
| `webauthn` client data and signature | M07 to M12 | type, challenge, origin, `topOrigin`, `crossOrigin`, the signature itself |
| `Verify` | M13 to M21, M50, M51, M54 to M56 | revoked key, use, UV required, each field comparison, the three time boundaries by one second, the manifest's genesis binding, the all-or-none binding, the suite |
| Manifest | M22 to M38, M53, M57, M58 | revoked or non-admin signer, threshold, the genesis pin, version order and step, `previous`, key change, reactivation, UV for signers, deployment, threshold against admins, duplicate public key, canonical body, minimum threshold, duplicate signer, revoked admins counted, version 1 and no `previous` in a genesis |
| Counter, statement, receipt | M39 to M42, M60 | `>` to `>=`, canonical base64, the statement's `type`, the approval tag, the zero hash |
| `jcs` and config | M43 to M49, M52, M59 | case collision, integer range, depth, noncharacters, control characters, `null` in `Decode`, the origin's RP ID scope, UTF-16 order, trailing text |
