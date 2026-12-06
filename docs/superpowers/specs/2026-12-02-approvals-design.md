# approvals: design

Status: proposed by the lead engineer, 2026-12-02 (Linear DEVOPS-501), from the founder's decisions
of 2026-12-02; revised after an Opus design review the same day (two blockers, ten important points,
all taken). Items marked **Open for the founder** are built on the default stated and listed again at
the end. Not approved yet.

> **Warning: this package is hand-written cryptographic protocol code.** It uses only the standard
> library's primitives (`crypto/ecdsa`, `crypto/sha256`), but the protocol around them (what is
> signed, how it is encoded, what is checked and in what order) is ours, and that is where such code
> fails. It must be reviewed by Enmanuel (security) against the checklist in "Security review" before
> the pilot (replaced by a Fable review on 2026-12-06, the founder's decision; see the handoff), and any change to it after that review needs the same review again.

## Intent

Atta (the agent engine) and Host (the program on the client's machine) never write to a client's
system without a valid approval from a person. An approval is a passkey (WebAuthn, ES256 on P-256)
signature over a one-use challenge that Atta issued for one exact action. `approvals` verifies that
receipt, as a library both Atta and Host call: a pure function of the receipt, the trusted keys, the
action about to be executed and the current time. It also verifies the manifest that says which keys
are trusted.

**Goals:**
- `Verify` says yes only to a receipt signed, with user verification, by a passkey that the current
  manifest lists as active for approvals, over a statement that names this deployment, this Host,
  this proposal, this capability, these exact arguments, this evidence and this job version, within
  its short lifetime.
- The statement and its challenge are built by the same code in Atta (which issues it) and in Host
  (which checks it): `Statement.Challenge` is deterministic and has no effects.
- The trusted keys are a versioned manifest, signed by a threshold of administrators that the previous
  manifest already trusted; a version is never accepted twice or backwards; a revoked key never comes
  back.
- Every parser (receipt, manifest, client data, authenticator data, arguments) is strict, bounded and
  fuzzed.

**Non-goals:** signing anything (the person's passkey signs; the app runs the WebAuthn ceremony);
issuing or storing challenges, consumed nonces or counters (Atta and Host keep their own; the package
returns what they must record); registering passkeys and extracting their keys (the app, at
enrollment); building and signing manifests (a `g3` command in G3deon's tools repository, later,
under the requirements of "Manifest signing and enrollment"; the package's part is `Manifest.Review`,
which checks and describes an unsigned body); users, roles, permissions (the app and Host); a second factor (an extension point, below); attestation.
**Anti-goals:** an external cryptography or CBOR dependency; a default that skips a check; a fault,
log or error text that carries a signature, a public key, a challenge, a nonce, arguments or
evidence; a decoder that accepts two readings of one document; any state or I/O inside the package.

## Threat model

Assets: the client's system. What must not happen: a write that no person approved, or a write other
than the one the person approved.

| Attacker | Can | Must not be able to | Defense |
|---|---|---|---|
| A compromised Host credential (the machine's own key) | Sign anything with an ordinary ECDSA key, including fake authenticator data with UV set | Approve | Only keys the manifest lists with use `approve` can approve; the manifest is signed by administrators' passkeys and Host's key is never one; a signature with no WebAuthn envelope is malformed |
| A network attacker between Atta, the app and Host | Replay, reorder, delay, swap receipts between proposals or Hosts | Reuse a receipt, or move it to another action or Host | One-use nonce recorded by each verifier, short lifetime checked against the verifier's clock with a maximum TTL of its own, every action field and the Host bound in the challenge |
| A phishing site | Run a WebAuthn ceremony on its own origin | Obtain an assertion valid for our RP ID | The authenticator scopes the credential to the RP ID; the verifier checks `rpIdHash` and an exact origin list |
| One administrator key lost or compromised (a key is not a person) | Sign one manifest | Change the manifest alone | A manifest needs `threshold` (≥ 2) distinct active admin keys of the previous manifest. The manifest counts keys, not people or authenticators, and no attestation is checked: two administrator passkeys in one sync account, or two keys enrolled by one person, meet a threshold of 2 with one compromise (security review M-6). What makes two keys two holders is the enrollment rule of "Manifest signing and enrollment": one administrator key per person, on separate accounts or separate hardware keys, and threshold + 1 administrators kept |
| A stale or rolled-back manifest | Re-trust a revoked key | Be accepted | Version strictly increasing, each manifest bound to its predecessor's digest; Host replays its chain from the pinned genesis. Every body carries a signed `issuedAt` and `Verify` refuses receipts once the head is older than `Config.MaxManifestAge` (residual risk 4 says what that does not buy) |
| A compromised Atta | Build any proposal and statement, replay old receipts, show the person anything | Make Host execute without a person's fresh signature for that Host | Host verifies with its own manifest chain, nonce set, clock and recomputed argument and evidence hashes. **Not covered** by this package: Atta showing the person one action while the challenge commits to another (residual risk 2), and Atta, which issues login challenges for the RP ID, passing a manifest challenge to two administrators as a "login" to obtain a threshold-signed manifest that adds a key of its own with use `approve`, which is permanent control of a Host (residual risk 1, which covers manifests). The defense of residual risk 2 is code in the app, so it holds only while Atta does not serve that code (row G2) |
| **G1** Whoever builds a manifest body or enrolls a key: the manifest tool, the workstation it runs on, Atta or any channel that relays a registration | Put a key of its own, a changed use or a changed threshold in a body that two honest administrators then sign in a genuine ceremony; replace a public key between the registration ceremony and the body (WebAuthn L3 §13.4.4) | Get a key trusted that its holder did not enroll, or a change into a manifest that no administrator read | Not a defense of the signature: a passkey's prompt shows only the RP ID, and `Next` accepts every body that obeys the rules. The defense is the procedure in "Manifest signing and enrollment": the tool is protocol code, run on a device and from code Atta does not serve; each administrator runs `Manifest.Review` on their own device against their own copy of the head and reads the `Change` before signing; every added key's fingerprint is confirmed out of band with its holder; registration output is never relayed through Atta unverified. The package checks a body and describes it; it cannot make anyone read it (security review I-2) |
| **G2** Whoever serves the approval ceremony's code (web or native); script running on any configured origin | Show the person one action and have the passkey sign another; do the same to an administrator signing a manifest | Obtain an approval or a manifest signature for what the person did not see | The boundary of residual risk 2: the ceremony's code is built and served independently of Atta, from an origin Atta does not serve, with no third-party script and a strict Content Security Policy, or is a native app with its own release path. Every origin in `Config.Origins` (up to 16) is a place where script could run, so each is held to the same rule. WebAuthn L3 §13.4.8: "Any malicious code executing on an origin within the scope of a Relying Party's public key credentials has the potential to invalidate any and all security guarantees WebAuthn may provide." Founder items 1 and 23 (security review I-3) |
| **G3** The approver's or administrator's device, and the passkey provider or sync account behind it | Take over a cloud account that syncs the passkey and obtain the key, with user verification on the attacker's own device; run malware where the person approves | Approve, or sign a manifest, as someone else | Not by this package: synced passkeys are accepted and no attestation is checked (residual risks 5 and 6), and counters detect nothing for them: synced passkeys count 0, each verifier counts alone, and a manifest signature's counter is discarded (residual risk 6, security review M-4). What limits the damage: for an approval, only revoking the key in a later manifest (residual risks 4 and 9); for a manifest, the threshold of distinct holders, which holds only if the administrators' keys sit in different accounts or on different hardware keys (row above, M-6) |
| **G4** A thief of an approver's passkey (a taken-over sync account, a cloned or extracted key) without the person's email or phone | Produce a valid assertion with UV for any statement | Approve an action whose capability requires a second factor | The statement says `factors: ["otp"]` inside the signed challenge, and `Verify` refuses it unless the caller declared the factor and its `Check` accepted a proof bound to that challenge **and to the signer's key ID** (575, review D-1: a proof that does not name the signer lets this thief pass the factor with a code sent to someone else). **Not covered:** the system that sends and checks the code (if Atta is that system, a compromised Atta makes proofs at will, so the factor adds nothing against residual risk 2's attacker); a takeover of the person's email account or phone number; capabilities the caller's table does not mark. The package checks that a proof was accepted, not how |

Residual risks, stated for the review:

1. **Login-challenge confusion, for approvals and for manifests.** A passkey signs a challenge the
   person never sees. Whoever issues ordinary login challenges for the same RP ID (the app's backend,
   Atta) can pass an approval challenge off as a login one and receive a valid approval assertion. A
   manifest signature is checked with the same RP ID, the same origins and the same ceremony
   (`webauthn.get`) as a login, so the same issuer can hand two administrators the manifest challenge
   as a "login" and hold a threshold-signed manifest that adds a key of its own with the use
   `approve`: permanent control of a Host, not one action. (Pre-pilot audit S2: this risk was stated
   for approvals only.) Mitigations: a dedicated RP ID for approvals and manifest signing, on an origin
   that never runs a login ceremony and is not served by Atta; at minimum, dedicated administrator
   credentials that never log in. **Open for the founder** (item 1 here, and the handoff's item 20, to
   rule before the pilot); default: accepted risk, documented.
2. **What the person sees.** The challenge commits to hashes the person cannot read. A compromised
   Atta (or app backend) can display "update a contact's name" and issue a challenge over "delete all
   contacts". The defense is in the app: it must recompute `Challenge()` from the arguments and
   evidence it displays before starting the ceremony, which needs a TypeScript port of the canonical
   form and the statement, kept in step by the committed vectors (`tests/units/approvals/testdata/vectors.json`).
   Until that port exists, a compromised Atta can obtain approvals for actions the person did not see.
   The port is required before the pilot and (audit D2) has its own strict reader, never `JSON.parse`
   (the `refused` vectors fail a reader built on it); displays and hashes from the same parsed tree;
   shows the canonical document, **escaping control, format and bidirectional characters visibly, in
   values and in names** (a right-to-left override or a NUL in a string is valid, hashed as it is and
   would otherwise display as something else; RFC 8785 §3.1 keeps strings "as is", so the duty is the
   display's: security review M-5); reads member names exactly, never folded; and refuses a ceremony
   whose `issuedAt` is far from the device clock or whose lifetime exceeds `MaxTTL`. (Observed on Node
   v24.19.0: a long-lived process mis-parsed `"\\n"` keys after a prior parse, 14 of 49,645 random
   documents and none in fresh processes; browsers not checked.) **The boundary (security review
   I-3): this defense is code in the approval app, so it holds only if that code does not come from
   what it defends against.** The approval ceremony's code, web or native, is built and served
   independently of Atta (and of any infrastructure deployed with Atta), from an origin that Atta does
   not serve, with no third-party script and a strict Content Security Policy; or it is a native app
   with its own release path. If Atta, or anything deployed with it, serves the page that runs the
   ceremony, the port is served by the attacker and defends nothing; the same holds for script
   injected into any origin in `Config.Origins` (WebAuthn L3 §13.4.8, quoted in the threat table's row
   G2). The dedicated RP ID and origin that item 1 recommends are the natural place for it. **Open for
   the founder** (items 2, 23 and 1).
3. **`issuedAt` is Atta's word.** An authenticator has no clock, so nothing ties `issuedAt` to when the
   person signed. A compromised Atta could issue `issuedAt` in the future, collect the signature now
   and use it later. Defense in the app (refuse to start a ceremony whose `issuedAt` is far from its
   own clock) and in the max TTL; documented. Atta's own records cannot be stretched since
   `Expected.IssuedAt` and `Expected.ExpiresAt` bind the lifetime it issued (audit S1), but a
   compromised Atta issues what it likes.
4. **Stale manifest at Host.** A revocation reaches Host only when Host receives the new manifest.
   Since round 2, a Host that receives none refuses every approval once its head is `MaxManifestAge` old
   (`ErrManifestStale`), so the delay is bounded by the setting, not removed: within it, a withheld or
   rolled-back head is accepted.
5. **The UV flag is the authenticator's word.** A software authenticator, or a key extracted from
   one, can set UV without a person. No attestation is checked (founder: no device-bound keys).
6. **Counters see little.** Synced passkeys report a signature counter of 0, so the counter detects
   clones only for authenticators that count. Each verifier keeps its own count for each key, so a
   cloned authenticator used against a Host (or an Atta) that the original never talks to is never
   noticed: the counter defends a verifier only against a clone that shares it with the original.
   Manifest signatures carry no counter at all (`Next` and `OpenGenesis` discard it), so a cloned or
   extracted administrator key is never noticed by its counter: what limits it is the threshold of
   distinct holders and revocation by the other administrators (G3, M-6). Nobody counts the counter as
   a defense for administrator keys (security review M-4).
7. **Hand-written canonical form and reader.** A disagreement between issuer and verifier refuses
   valid approvals (fails closed); a reader that accepts two readings of one document could approve a
   different action than the one executed. Hence the strict reader, the exported strict decoder the
   executor must use, the RFC's vectors and fuzzing.
8. **The caller's records.** Replay and counter protection need the caller to record what `Verify`
   returns atomically with the decision to act. A caller that skips it loses replay protection. Also
   (audit S7, D3): the nonce record outlives `NonceRetention` by a margin, or the caller refuses every
   receipt while its clock is behind the highest time it has seen (a clock that steps back makes a
   dropped nonce verify again); the counter update is a compare-and-set (two concurrent receipts with
   one count both pass a read-then-write) and a non-increasing counter is refused with per-key
   serialization in the caller (§6.1.1 names out-of-order processing); the nonce set-if-absent, the
   counter compare-and-set and the decision to act are one transaction; the caller decides what a
   failed execution does to a consumed nonce; Host and deployment IDs are unique per RP ID; the
   executor decodes `Approval.Args` with `jcs.Decode`; `now` is the verifier's own clock,
   never a value from the request. The same holds for the manifest head: its age is measured by the
   verifier's own clock, so a clock held back (an unauthenticated NTP an attacker spoofs, a restored VM
   snapshot whose clock is not resynchronized, an operator) keeps a stale head fresh with no limit. Host
   takes its time from an authenticated source and refuses to run while its clock is behind the highest
   `issuedAt` of any manifest, or the highest statement time, it has seen.
9. **Manifest forks.** Two different manifests of the same version, both validly signed by the
   threshold with the same `previous`, could be accepted by different verifiers. A colluding threshold
   of current administrators can produce one, **and so can a threshold of since-revoked ones** (audit
   S3): the signers of a successor are the active admin keys of the manifest `Next` is called on, so
   an admin key revoked later can still sign a successor of any manifest in which it was active.
   Reproduced (`TestNext_ARevokedAdminCanStillSignASuccessorOfAnOlderManifest`): the real version 2
   revokes `k_a2` and `k_a3`; a forged version 2 signed by those two on the genesis, adding `k_evil`,
   is refused by `Next` on the real head and accepted by a verifier that replays from the genesis, and
   `k_evil`'s approval then verifies. A verifier that sees both (same version, different digest) must
   stop and alert. `Next` keeps no state, so the defense is the caller's record (D4): persist the head
   (version and digest); never call `Next` on an older manifest; pass the head as `trust`; pin a head
   checkpoint (version and digest) out of band beside the genesis and refuse to run until the replayed
   chain reaches it; keep at least threshold + 1 active admins. Once the caller has taken one,
   `Next` refuses the other as a successor of it (its version is not greater), so one verifier that
   keeps its head never accepts both. A Host that stops receiving manifests refuses every approval once
   its head is `MaxManifestAge` old (founder item 21, round 2).
10. **Genesis pinning.** The genesis digest is set out of band, by whoever installs Host, never by
    Atta. Whoever can set it controls everything.
11. **Losing the threshold now stops approvals.** Before round 2, losing the threshold of live
    administrator keys froze the key set and approvals went on. Since round 2 a refresh needs the
    threshold of the head's active administrators, so the same loss ends every approval within at most
    `MaxManifestAge`, and only a new genesis, pinned and reinstalled on every Host, recovers. Keep at
    least threshold + 1 active administrators (as `Change.ToActiveAdmins` advises) and treat an
    administrator's lost passkey as urgent: revoke and replace it in the next refresh.

## Approaches

| Approach | Outcome |
|---|---|
| A verification service | Rejected (founder): one more thing to run and trust; Atta and Host each verify |
| JWS / COSE envelopes with a library | Rejected (founder): no external crypto dependency; WebAuthn's own format already fixes what is signed |
| Raw ECDSA over the statement from a key the app holds | Rejected: the private key would live in the app, not behind the person's authenticator gesture |
| **WebAuthn assertion (ES256) whose challenge is the digest of a canonical statement; raw P-256 public keys in a signed manifest** | **Chosen**: what passkeys produce, verifiable with `crypto/ecdsa` and `crypto/sha256`, no CBOR |

## Layout

One module, `go.g3deon.com/pkgs/approvals`, standard library and `go.g3deon.com/pkgs/fault`. Three
packages, each tested against its own vectors:

- `approvals/jcs`: the strict JSON reader, the canonical form (RFC 8785 restricted to integers) and
  the strict decoder executors use.
- `approvals/webauthn`: verification of one WebAuthn assertion (the §7.2 steps that apply), given the
  expected challenge, RP ID, origins and public key. It knows nothing of approvals.
- `approvals`: the statement, the receipt, the manifest, `Verify`, `CheckCounter`.

Fault module **`919`** (`918` is claimed by `feat/permissions`, built in parallel). Tests in
`tests/units/approvals` (three packages: three boxes in the picture), benchmarks in
`tests/bench/approvals`.

## `jcs`: the strict reader, the canonical form, the strict decoder

**The reader.** Every JSON this module reads goes through one reader, never `encoding/json`'s struct
decoding (which accepts duplicate keys with the last one winning, matches names case-insensitively,
replaces invalid UTF-8 and reads numbers into `float64`). It follows RFC 8259's grammar and I-JSON
(RFC 7493) and refuses:

- invalid UTF-8; a `\u` escape that encodes a lone surrogate; a string holding U+0000 to U+001F
  unescaped (RFC 8259);
- two members of one object whose names are equal **or equal under Unicode simple case folding**
  (`"amount"` and `"Amount"`, but also `k` and U+212A, the Kelvin sign), compared after unescaping,
  which is the match `encoding/json` makes between a name and a struct field, so an executor that
  matches names case-insensitively cannot read a member the canonical form ordered differently;
- a Unicode noncharacter (U+FDD0 to U+FDEF, U+xxFFFE and U+xxFFFF), raw or as an escape, in a value or
  a name (RFC 7493 §2.1);
- any number that is not a canonical integer: `-?(0|[1-9][0-9]*)` with no `-0`, no fraction, no
  exponent, between -(2^53-1) and 2^53-1. `1.0`, `1e2`, `-0`, `01` and `9007199254740992` are refused.
  Money travels as integer minor units (`currency.Amount` already marshals
  `{"amountMinor":12345,"currency":"USD"}`) or as a decimal string;
- nesting deeper than 32; more than the caller's byte limit; text after the value;
- a leading byte-order mark (the client-data reader strips one first, as §7.2 says).

Whitespace between tokens is accepted (RFC 8259) and dropped by the canonical form.

```go
// Value is a parsed document: null, bool, integer (int64), string, array, object (members in order).
type Value struct{ /* kind and payload */ }

func Parse(doc []byte, maxBytes int) (Value, error)

// Canonicalize returns the RFC 8785 form of an accepted document: members sorted by their names'
// UTF-16 code units, no whitespace, strings escaped as RFC 8785 §3.2.2.2, integers in decimal.
func Canonicalize(doc []byte, maxBytes int) ([]byte, error)

// Decode reads doc into v only if Parse accepts it and every member name is exactly the name of the
// struct field it would fill, then with encoding/json's Decoder, UseNumber and DisallowUnknownFields. An
// executor decodes the arguments it runs with this, from Approval.Args (the canonical bytes Verify
// hashed), so the verifier and the executor read the same values.
func Decode(doc []byte, maxBytes int, v any) error
```

`Decode` also closes the habits of `encoding/json` that would give the executor another reading than
the one hashed: `null` anywhere in the document is refused (a field would keep a value preset in the
target, which the person never saw; `ArgsHash` refuses it too, so Atta learns before the person
signs); a target holding a Go array, a map keyed by a non-string, a `float32` or complex number (an
integer above 2^24 rounds in a `float32`), a struct field with the `,string` option or a
`json.Number` is refused as a call bug (`ErrInvalidCall`, `argument=v`, a fixed `reason`); a
`[]byte` field is read as standard base64, whose text is what was hashed. The document is decoded into
a fresh value copied into `*v` only on success.

A member name must be byte-equal to the JSON name of the struct field it fills (security review I-1):
`encoding/json` matches names to fields without regard to case (Unicode simple folding), so
`{"AMOUNTMINOR":999999}` filled a field tagged `amountMinor` while a map reader, or any reader that
looks names up exactly, saw no such name, a second reading of one signed document. `Decode` walks the
parsed document beside the target type before `encoding/json` reads it (struct fields, slice elements,
map values, pointers) and refuses a member that matches a field only without regard to case as
`ErrInvalidArgs` with the reason `Name not exact`; a member that matches no field at all stays `Not
decodable`. A field's name is the tag's name when it is a valid tag name, else the Go name; promoted
fields follow `encoding/json`'s dominance rules. A member's name is compared after unescaping, as the
reader decodes it: `{"\u0061mountMinor":1}` is the name `amountMinor`. A map target keeps its keys as
written, an `any` receives maps with the document's own names, and a type with its own `UnmarshalJSON`
or `UnmarshalText` is its author's to read, so none of them is checked.

**Toolchains** (security review I-1, rounds 2 and 3). On Go 1.27 `encoding/json` runs on json v2 in v1
mode: it ignores a struct-tag error, parses tag names by v2's rules (to the first comma, quote or
backslash, so `in\"valid` is `in` and `x€` is a name), honours v2's options (`,embed` promotes a
struct's fields or turns a map field into a catch-all that `DisallowUnknownFields` does not stop) and
drops an unexported embedded struct that carries a tag name when its type has a marshal or unmarshal
method (or `IsZero` with `omitzero`), where v1 keeps it as a field of that name. Go 1.26, the module's
directive, is classic v1, which `GOEXPERIMENT=nojsonv2` gives back on 1.27. The name check computes the
v1 field set, so `Decode` refuses, at the type level (`ErrInvalidCall`, `argument=v`), whatever the two
could read differently: a tag name that is not a valid v1 tag name (`Tag name`), a tag option other than
`omitempty` and `omitzero` (`Tag option`; `,string` keeps `String option target`; the tag `-` and the
name `-` given by `-,` are fine), a type with a method named `UnmarshalJSONFrom` of any kind, anywhere
in the target, embedded or not (`Streaming decoder`: Go 1.27 calls it, Go 1.26 never does), an
unexported embedded field whose tag has a name (`Unexported embed tag`) and an unexported embedded
pointer to a struct, which `encoding/json` cannot allocate (`Unexported embed pointer`; a member for it
panicked in reflect when the field had a tag name and was refused otherwise, on both toolchains). A panic raised while decoding is recovered and returned as `ErrInvalidCall`,
`argument=v`, `reason=Decoder panic`, never with the panic's text.

`Decode` hands `encoding/json` the canonical bytes of the parsed document, the bytes `ArgsHash` hashes,
not the bytes it received (round 3). A document has one byte form whatever its spelling, so every
decoder that reads raw bytes sees the same thing: a time written with an escape (`\u005a` for `Z`) was
accepted on Go 1.27 and refused on Go 1.26. A `json.RawMessage` and a custom `UnmarshalJSON` receive the
canonical bytes of their member (`{"b":1,"a":2}` arrives as `{"a":2,"b":1}`), not the bytes as written.

What is guaranteed is what the tests assert, no more: the units module's tests run on Go 1.27 default
(json v2 in v1 mode) and on Go 1.27 with `GOEXPERIMENT=nojsonv2`, and check that a table of declared
named types (unexported and exported embeds by value, by pointer and tagged, marshal-only methods,
`IsZero`, self-pointers, `time.Time`, `time.Duration`, `json.RawMessage`, `any`, `*any`, named byte
slices) and thousands of generated struct types are accepted or refused as written down, with the same
values, on both settings, over documents with escaped names and strings, case variants and mixed
members. Each refusal reason has a test that fails without it (mutants removed one by one in a scratch copy).
Go 1.26 is assumed to read as `nojsonv2` does (the same v1 code) and is checked by the coordinator with
`-race`, not by these tests. It is not a proof for every type: a type decoded by another package's own
methods is its author's, and a toolchain release needs the same run. Round 2 stated the property as
"for every type `Decode` accepts, the v1 and v2 field sets coincide"; that was false (an unexported
embed with a tag name and a marshal method), and no longer stated.

Every number the canonical form emits is an integer, so ECMAScript's float serialization (RFC 8785
§3.2.2.3) is not needed and not written; a later version that needs non-integers adds it with the
RFC's Appendix B vectors (**Open for the founder**, item 3: integers only).

## The statement and its challenge

```go
type Statement struct {
	Suite        string    // "webauthn-es256" or "webauthn-es256+factors"; any other is refused
	Deployment   string    // Config.Deployment
	Host         string    // the ID of the Host that will execute
	Proposal     string
	Capability   string    // e.g. "crm.contacts.update"
	ArgsHash     [32]byte  // ArgsHash(args)
	EvidenceHash [32]byte  // EvidenceHash(evidence)
	JobVersion   string
	Factors      []string  // second factors required besides the passkey: sorted, each once, 1 to 4 of "otp"; nil for none; non-empty exactly with the factor suite
	Nonce        []byte    // 16 to 64 random bytes, from Atta
	IssuedAt     time.Time // whole seconds
	ExpiresAt    time.Time // whole seconds, after IssuedAt
}

// ArgsHash is SHA-256("g3deon.approvals.v1.args\x00" || jcs.Canonicalize(args)), args at most 256 KiB.
func ArgsHash(args []byte) ([32]byte, error)
// EvidenceHash is SHA-256("g3deon.approvals.v1.evidence\x00" || evidence): the raw bytes, whatever
// they are (a file, a JSON document); issuer and verifier hash the same bytes.
func EvidenceHash(evidence []byte) [32]byte

// Bytes is the statement's canonical JSON: what the challenge commits to.
func (s Statement) Bytes() ([]byte, error)
// Challenge is SHA-256("g3deon.approvals.v1.approval\x00" || s.Bytes()): the WebAuthn challenge.
func (s Statement) Challenge() ([]byte, error)
```

JSON form (as `Bytes` emits it, member order canonical):

```json
{"argsHash":"<b64url>","capability":"crm.contacts.update","deployment":"mejia-prod",
 "evidenceHash":"<b64url>","expiresAt":1764700000,"host":"host_01","issuedAt":1764699880,
 "jobVersion":"7","nonce":"<b64url>","proposal":"p_123","suite":"webauthn-es256",
 "type":"g3deon.approvals.approval"}
```

- `type` is fixed and differs from the manifest's, and each digest above has its own domain tag:
  an approval challenge can never equal a manifest challenge, an argument hash or an evidence hash.
- Times are integer Unix seconds. Byte fields are base64url without padding (RFC 4648 §5); a
  non-canonical encoding (padding, non-zero trailing bits, the standard alphabet) is refused, and
  hashes decode to exactly 32 bytes.
- Text fields (`deployment`, `host`, `proposal`, `capability`, `jobVersion`, `suite`, and key IDs):
  1 to 128 bytes of ASCII `0x21`–`0x7E` except `"` and `\`. Unknown members are refused.
- `Bytes` refuses a statement that breaks these rules (an issuer bug), so Atta cannot emit one the
  verifier would refuse.

## The receipt

```json
{"statement":{...},
 "keyId":"k_9f2c",
 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"}}
```

`ParseReceipt(b []byte) (Receipt, error)`: at most 16 KiB, strict reader, every member required but
`factors` (present exactly when the statement requires factors, below), unknown members refused, the
statement checked as above. Byte limits: authenticator data
37 to 1024, client data 1 to 4096, signature 8 to 72.

## Verify

```go
type Expected struct {
	Host         string
	Proposal     string
	Capability   string
	Args         []byte // the arguments about to be executed, as JSON
	JobVersion   string
	// Evidence is the evidence the caller holds, as bytes; Verify hashes it with EvidenceHash. nil is
	// ErrInvalidCall (want.Evidence); an action with no evidence passes []byte{}. It comes from the
	// caller's own records, never from Atta's message.
	Evidence []byte
	// Factors are the second factors the caller requires, from its own policy, each with the Check
	// of its proof; the statement must require exactly these types (ErrMismatch, field factors).
	Factors []FactorCheck
	// Nonce, IssuedAt and ExpiresAt are Atta's binding, all set or all unset; Host leaves them unset.
	Nonce     []byte
	IssuedAt  time.Time
	ExpiresAt time.Time
}

type Approval struct {
	KeyID     string
	Nonce     []byte    // record it as used until NonceRetention
	SignCount uint32    // the new counter, to store for KeyID after CheckCounter
	Flags     webauthn.Flags
	Statement Statement
	Args      []byte    // the canonical form of want.Args, the bytes ArgsHash hashed, in a slice of its own
	Factors   []string  // the factor types whose checks passed (a copy of the statement's); nil for none
	NonceRetention time.Time // ExpiresAt + ClockSkew
}

func NewVerifier(cfg Config) (*Verifier, error)
func (v *Verifier) Verify(receipt []byte, want Expected, trust *Manifest, now time.Time) (Approval, error)

// CheckCounter applies §6.1.1: both zero is accepted; otherwise got must exceed stored. A key with no
// stored count (known == false) accepts any count.
func CheckCounter(stored uint32, known bool, got uint32) error
```

`Verify` has no state and no effects. **Before acting, the caller must, atomically with each other and
with the decision to act** (one database transaction, or `kvstore.SetIfAbsent` on the nonce followed
by the counter update): insert `Approval.Nonce` into its consumed-nonce set until `NonceRetention`,
refusing (as `ErrReplay`, which the package defines for this) if it was already there; call
`CheckCounter` with its stored count for `KeyID` and store `SignCount`. Replay is keyed on the nonce,
never on the signature bytes (ECDSA signatures are malleable). Atta and Host each keep their own set.

Order of checks (the first failure is returned):

1. `trust` is a `Manifest` that this verifier opened (not nil, the same deployment and the same
   genesis digest: `ErrInvalidCall`); `want` is complete: `Host`, `Proposal`, `Capability`,
   `JobVersion` non-empty, `Evidence` not nil, and `Nonce`, `IssuedAt` and `ExpiresAt` all
   set (Atta) or all unset (Host), never some: a partial binding is `ErrInvalidCall` with `argument`
   `want.Nonce`, `want.IssuedAt` or `want.ExpiresAt`, the first unset one in that order (pair `argument`).
2. The head's age (`ErrManifestStale`, pairs `reason` and `version`): `trust`'s `issuedAt <= now +
   ClockSkew` ("Issued in the future") and `now < issuedAt + MaxManifestAge` ("Too old"), before the
   receipt is read.
3. `ArgsHash(want.Args)` (`ErrInvalidArgs`, pair `reason`: the arguments the caller holds are not
   acceptable JSON); `EvidenceHash(want.Evidence)`, both before the receipt is read.
4. Parse the receipt (`ErrMalformed`).
5. `suite` is `webauthn-es256` or `webauthn-es256+factors` (`ErrUnsupportedSuite`).
6. The key: listed in `trust` (`ErrUnknownKey`), `active` (`ErrKeyRevoked`), use `approve`
   (`ErrKeyNotAllowed`).
7. The assertion (`webauthn.VerifyAssertion`) with the statement's challenge, `RequireUV` true
   (`ErrAssertion` with pair `check`, or `ErrSignature`). The challenge is built without the rule
   that the lifetime is positive, which step 9 judges.
8. The statement matches, in this order (`ErrMismatch`, pair `field`): `deployment` =
   `Config.Deployment`, `host`, `proposal`, `capability`, `jobVersion`, `argsHash`, `evidenceHash`
   (both recomputed from `want.Args` and `want.Evidence`), `factors` (the statement's types against the
   sorted types of `want.Factors`), then `nonce`, `issuedAt` and `expiresAt`,
   each only when the caller set the binding in `want` (`want.Nonce` non-nil, `want.IssuedAt` and
   `want.ExpiresAt` not the zero time; all three or none, by step 1; compared in whole seconds). Atta
   sets all three, so the lifetime it issued is the lifetime enforced (WebAuthn §13.4.3: the challenge
   must match what was generated); Host leaves them unset.
9. Time (`ErrExpired`, `ErrNotYetValid`, `ErrTTLTooLong`): `expiresAt > issuedAt` (else
   `ErrMalformed`, "Lifetime not positive"), `issuedAt <= now + ClockSkew`; `now < expiresAt`;
   `expiresAt - issuedAt <= MaxTTL`.
10. Each second factor the statement requires, in its order: the matching `Expected.Factors` `Check`,
    given the receipt's proof, the challenge and the key ID, returns nil (`ErrFactor`, pair `type`; the
    `Check`'s own error is not kept). Last, so the caller's code runs only for an otherwise valid
    approval.
11. Return the `Approval`.

The signature is checked (7) before the statement is compared with `want` (8) (security review M-1): a
sender without an approver's passkey learns from a refusal only whether a key ID it names is listed,
active and an approver, never which field of a guessed action is wrong, so the faults cannot confirm the
arguments or evidence of a pending action. Someone who holds an approver's passkey can still learn it by
signing guesses: an approval is that person's word.

## The assertion (`webauthn`)

W3C WebAuthn Level 3, §7.2 "Verifying an Authentication Assertion", the steps a relying party runs once
it holds the response. Steps that need the browser or a user account are the app's, and
`webauthn/doc.go` lists each one with its reason: `allowCredentials` / `credential.id` and
`userHandle` (the key is found by `keyId` and bound by the signature), the BE/BS comparison with the
stored record (not used as policy), `uvInitialized` (registration is the app's), client extension
outputs and `appid` (none requested).

```go
type Assertion struct{ AuthenticatorData, ClientDataJSON, Signature []byte }
type Options struct {
	Challenge []byte
	RPID      string
	Origins   []string // exact strings
	RequireUV bool
}
type Flags struct{ UP, UV, BE, BS, ED bool }
type Result struct {
	Flags     Flags
	SignCount uint32
}

func VerifyAssertion(a Assertion, pub *ecdsa.PublicKey, o Options) (Result, error)
```

In this order (each refusal `ErrAssertion` with `check`, except the last):

1. **Client data** (§5.8.1, §7.2): UTF-8; a leading BOM stripped; the strict reader with unknown
   members allowed (§5.8.1: tolerant of new members), duplicates refused (`check=clientData` for any
   reading failure). `type`, `challenge`, `origin` must be strings and `crossOrigin`, when present, a
   boolean (`clientData`). `type` is `webauthn.get` (`type`). `challenge` equals, as a string,
   base64url without padding of `Options.Challenge`, exactly as §7.2 says (`challenge`). `origin` is
   exactly one of `Options.Origins` (§13.4.9) (`origin`). `topOrigin` absent (`topOrigin`), then
   `crossOrigin` absent or `false` (`crossOrigin`): approvals are not given inside a cross-origin
   iframe (**Open for the founder**, item 4). `topOrigin` is checked first so §16.5's vector, which
   carries both, reports `topOrigin`.
2. **Authenticator data** (§6.1): at least 37 bytes (`authenticatorData`). `rpIdHash` equals
   SHA-256 of `RPID` (`rpIdHash`). UP set (`userPresent`). UV set when `RequireUV`
   (`userVerified`). AT clear (§6.1: "For assertion signatures, the AT flag MUST NOT be set")
   (`attestedData`). BS set without BE refused (§7.2) (`backupState`). Bytes after the first 37 only
   when ED is set, and at least one then; exactly 37 bytes when ED is clear (`extensions`). The
   extension map is signed but not parsed (no CBOR; §7.2 lets a relying party ignore extension
   outputs).
3. **Signature** (§6.5.5, §7.2): ASN.1 DER `Ecdsa-Sig-Value` over `authenticatorData ||
   SHA-256(clientDataJSON)`, `ecdsa.VerifyASN1` with a P-256 key (any other curve is a call bug:
   `ErrInvalidCall`). Failure is `ErrSignature`.
4. Return the flags and `signCount` (big-endian `uint32`, bytes 33–36).

**RP ID** is a lowercase DNS name (no scheme, port or path), configured per deployment
(`mejia.example` for a self-hosted client, `g3deon.app` for ours), never a constant.

**BE/BS.** Device-bound keys are not required (founder), so synced passkeys (BE set) are accepted.

## The manifest

```json
{"body":"<b64url of the canonical body bytes>",
 "signatures":[{"keyId":"k_a1","webauthn":{...}},{"keyId":"k_b2","webauthn":{...}}]}
```

Body (the exact bytes are signed and must already be canonical):

```json
{"deployment":"mejia-prod","issuedAt":1764613480,"keys":[
   {"alg":"ES256","id":"k_a1","publicKey":"<b64url, 65-byte uncompressed P-256 point>","status":"active","uses":["admin"]},
   {"alg":"ES256","id":"k_9f2c","publicKey":"...","status":"active","uses":["approve"]},
   {"alg":"ES256","id":"k_old","publicKey":"...","status":"revoked","uses":["approve"]}],
 "previous":"<b64url digest of the previous body; absent in version 1>",
 "threshold":2,"type":"g3deon.approvals.manifest","version":2}
```

No person's name, no role: a key has an ID, a key, a status and uses. `approve` may sign approvals;
`admin` may sign manifests; a key holds exactly one of them, for its life (founder, 2026-12-04, item 25;
a successor that changes the uses of a listed key is refused as `Uses changed`, item 30 of the round 2
design): uses are what a key may sign, not who a person is.

A body's digest is `SHA-256("g3deon.approvals.v1.manifest-body\x00" || body)`. Each signature is a
WebAuthn assertion whose challenge is `SHA-256("g3deon.approvals.v1.manifest\x00" || body)`, verified
as an approval's (UV required, same RP ID and origins), without a counter.

```go
// OpenGenesis trusts version 1, whose body digest the deployment pins (Config.GenesisDigest, set out
// of band at installation, never by Atta).
func (v *Verifier) OpenGenesis(manifest []byte) (*Manifest, error)
// Next accepts the manifest that follows m. Host keeps every manifest it accepted and, at start,
// replays them from the genesis with OpenGenesis and Next; it never reopens a stored manifest alone.
func (m *Manifest) Next(v *Verifier, manifest []byte) (*Manifest, error)
// Review checks an UNSIGNED successor body against the head m with every body rule Next applies and
// no signature, and describes it (security review I-2). It is for the administrators' tool.
func (m *Manifest) Review(body []byte) (Change, error)
func (m *Manifest) Version() uint64
func (m *Manifest) Digest() [32]byte

type Change struct {
	FromVersion, ToVersion     uint64
	FromThreshold, ToThreshold int
	FromIssuedAt, ToIssuedAt   time.Time // the head's and the body's issuedAt (whole seconds, UTC)
	Added       []AddedKey    // ID, Uses (the key's one use), Fingerprint (SHA-256 of the 65-byte point, hex), Revoked
	Revoked     []string      // key IDs active in the head and revoked in the body
	Challenge   [32]byte      // what each administrator's passkey signs: the challenge Next verifies
}
```

`Next` and `Review` share one function for every rule about the body (`Next` = `Review`'s checks plus
the signatures), so what is reviewed is exactly what `Next` will judge, and the same body gives the
same `ErrManifest` (same `reason` and `version`) from both. `Change` lists exactly what a body can do
to a manifest: its version and threshold, the keys it adds and the keys it revokes (a key's uses
never change: a successor that changes them is refused, `Uses changed`, so a promotion is an added
key); nothing else is possible, because every other change is a rule `Next` refuses. A genesis has no head to be
reviewed against: `Review` does not cover version 1 (see the genesis ceremony below).

Rules (`ErrManifest`, pairs `reason` and `version` once read; reasons are a closed list the plan
fixes):

- **Envelope:** at most 512 KiB (so a body of at most about 384 KiB, which travels as base64 inside
  it); strict reader; `body` and `signatures` only; 1 to 16 signatures;
  no two with the same `keyId`.
- **Body:** canonical (equal to its own `jcs.Canonicalize`); `type` fixed; `deployment` =
  `Config.Deployment`; `version` from 1 to 2^53-1; `threshold` from 2 to the number of active admin
  keys and at most 16 (a manifest holds at most 16 signatures); 1 to 1024 keys; `id` as the text rule; `alg` `ES256` (a later algorithm is a new value);
  `publicKey` a valid P-256 point (`ecdsa.ParseUncompressedPublicKey`); `status` `active` or
  `revoked`; `uses` a non-empty subset of {`approve`, `admin`}, no repeats; no two keys with the same
  ID or the same public key.
- **Signers:** every signature's `keyId` is an active `admin` key of the **signing set** (the genesis
  itself for version 1, the previous manifest otherwise); a signature from any other key, or an
  invalid one, refuses the whole manifest (never skipped); at least the signing set's `threshold`
  distinct keys sign.
- **Genesis:** version 1, no `previous`, digest equal to `Config.GenesisDigest`.
- **Next:** version greater than the current one (equal or lower refused: anti-rollback) and at most
  1000 above it (a version at the ceiling would forbid every later revocation); the current manifest
  must come from this verifier (same deployment and genesis digest); `previous` equal to the current body's digest; every key of the current manifest still listed
  (removal refused; a key leaves by becoming `revoked`); a listed key keeps its ID, `alg` and public
  key; `revoked` is terminal; a public key once listed never reappears under another ID. Versions need
  not be consecutive, but `previous` binds each manifest to one predecessor, so a Host that missed one
  cannot skip it.

Revoked keys stay listed forever, so a manifest grows; 1024 keys is the cap of a deployment's life
in v1.

## Manifest signing and enrollment

(Security review I-2, M-6.) A manifest signature is a passkey assertion over the SHA-256 of body bytes,
and the passkey's prompt shows the RP ID and nothing else. The package cannot defend what an
administrator signs or which public key is enrolled: `Next` accepts every body that obeys the rules, so
a body built by a compromised tool or workstation, or listing a public key that was substituted in
transit at registration (WebAuthn L3 §13.4.4), is accepted once two honest administrators sign it in a
genuine ceremony, and the outcome is permanent control of a Host. What defends it is a procedure, and
this section is its requirements (threat-table row G1). It is **Open for the founder** (item 24); the
default is what is written here.

**Requirements.**

1. **The manifest tool is protocol code.** It builds every body (a `g3` command in G3deon's tools
   repository), and is written, tested, fuzzed and reviewed to the standard of this package: the same
   review against a checklist, before the first genesis. It uses `approvals` (`Review`,
   `ReviewGenesis`, `jcs.Canonicalize`) rather than its own reader or canonical form.
2. **It runs on a device, and from code, that Atta does not serve and does not build.** An
   administrator's tool shows what its code chooses to show; if Atta (or anything deployed with it)
   supplies that code or its page, the review below defends nothing (row G2).
3. **Each successor is built by the tool and reviewed by each administrator, independently.** Every
   administrator runs `Review` on the unsigned body, against their own copy of the head, on their own
   device, and reads the `Change` (versions, thresholds, keys added with their fingerprints, keys
   revoked) before signing. The body travels by any channel, because it is untrusted
   until each administrator has reviewed it; the administrator's own copy of the head is the chain
   they replayed with `OpenGenesis` and `Next`, never one Atta handed over without replay.
4. **The challenge the passkey signs is the `Change.Challenge` of the body that administrator
   reviewed**, computed on their device: never a challenge received from a server. If the signing
   ceremony runs in a browser, its code is the tool's, not Atta's (G2).
5. **A new key's fingerprint is confirmed out of band with its holder** before anyone signs: the
   holder reads the fingerprint of the public key from their own device and tells it to the
   administrators by voice or in person, and each administrator compares it with the `Added`
   fingerprint of their own `Review`. The fingerprint is the SHA-256 of the key's 65-byte uncompressed
   P-256 point (`0x04 || X || Y`), as 64 lowercase hexadecimal characters: never a hash of another
   encoding (the DER `SubjectPublicKeyInfo` a browser returns hashes differently), and compared in full,
   all 64 characters, read in groups of four; a match on a prefix or a suffix is not a match. Not through Atta, and not through any channel an attacker who
   controls the registration channel could also reach.
6. **Registration output is never relayed through Atta unverified** (§13.4.4: a man in the middle can
   replace the registered public key). The holder registers on their own device, in a ceremony whose
   code is not Atta's (G2), and the fingerprint check of requirement 5 is the verification.
7. **One administrator key per person**, each on a separate passkey account (no two in one sync
   account) or, better, on separate hardware keys, and **at least threshold + 1 active administrators**
   (security review M-6; D4). The manifest counts keys, not people, so this is the only thing that makes
   a threshold of 2 mean two holders. `Change.ToActiveAdmins` shows the count a body leaves; a body
   that leaves fewer than `ToThreshold + 1` is not signed. The administrators keep a record, outside the manifest and not
   in Atta, of which person holds which key ID and fingerprint. Administrator keys never log in
   (residual risk 1).
8. **The head is agreed before anyone signs**: the administrators compare, by voice, the version and
   digest of the head each of them holds, so a stale or forked head is noticed before it is built on
   (residual risks 4 and 9).
9. **The administrators re-sign at least once per window.** Before the head is `MaxManifestAge` old, the
   administrators publish a successor, a refresh with no other change when none is due, through the
   successor procedure (head compared, `Review` read, threshold signs). Default cadence: every 20 days
   for the 30-day default (two thirds of the window), so one missed date is not an outage. Host alerts
   before the head goes stale (`Verifier.CheckFresh`), and the administrators' tool shows the head's
   `IssuedAt` and how long remains. **Never sign a body dated in the future, and never sign refreshes in
   advance:** the tool refuses to build, or to show for signing, a body whose `issuedAt` is more than a
   few minutes from the device's clock, because a chain of refreshes signed in one ceremony and dated a
   month apart lets whoever holds it deliver one link a month, so Host trusts the key set of its first
   link for a year and a revocation can be withheld for that year.

**The genesis ceremony** (version 1; no head exists, so each administrator runs `ReviewGenesis`):

1. The administrators (at least three for a threshold of 2: threshold + 1) are named, each a
   different person; the deployment ID, the RP ID and the origins are chosen (items 1 and 23), and the
   tool is installed on a device Atta does not serve.
2. Each administrator, on their own device and in a ceremony whose code Atta does not serve, registers
   a passkey on the approval origin and takes its public key (the 65-byte point) from the registration
   output on that device. Each reads their own key's fingerprint (SHA-256 of the 65-byte point, lowercase
   hex) aloud, in person or by voice, to all the others.
3. Each approver key to be listed is enrolled the same way, its holder's fingerprint confirmed to the
   administrators. A credential is enrolled in one deployment's manifest, or deployments do not share an
   RP ID: "one key, one use" is checked within one manifest chain only (security review S2-7).
4. The tool builds the version 1 body from the public keys it was given (deployment, threshold,
   each key's ID, `alg`, public key, status and uses, no `previous`) in canonical form.
5. Each administrator, independently, on their own device, runs `ReviewGenesis` on the body's bytes:
   it applies the body rules `OpenGenesis` applies and lists the keys (ID, uses, fingerprint), the
   threshold, the active administrators and the digest (`Change.Digest`, the value `Config.GenesisDigest`
   pins). Each compares every fingerprint in full with the one its holder read aloud in steps 2 and 3,
   and reads the digest aloud: all digests are equal.
6. At least the threshold of administrators sign the manifest challenge of that body, each on their own
   device, with user verification, in a ceremony whose code Atta does not serve.
7. Whoever installs Host sets `Config.GenesisDigest` to the digest the administrators agreed in step
   5, out of band, never taking it from Atta (residual risk 10). Each administrator keeps their own copy
   of the signed genesis. Host opens it with `OpenGenesis`.

**Every later manifest** (a key enrolled or revoked, uses or the threshold changed):

1. The administrators agree, outside Atta, on the change to make (who is enrolled, who is revoked, why).
2. The tool builds the successor body from the head: the next version, `previous` the head's digest, the
   head's keys unchanged except for what was agreed.
3. Requirement 8: head version and digest compared. Then each signing administrator runs `Review` on
   the body, reads the `Change` and checks it is the change agreed: nothing added, revoked or changed
   that was not agreed, the threshold as agreed, no key with `admin` that should have `approve` only,
   and that `ToIssuedAt` is the present time by the administrator's own clock.
4. Each added key's fingerprint is confirmed with its holder (requirement 5).
5. Each administrator signs the `Change.Challenge` they reviewed (requirement 4); the signatures are
   gathered into the envelope by any channel (a bad signature is refused by `Next`).
6. Host receives the envelope and applies it with `Next`, persisting the new head (residual risk 9);
   the administrators compare the new head's digest.

**What this does not do.** `Review` cannot tell an honest key from a substituted one (the fingerprint
confirmation does), cannot make an administrator read the `Change` (the procedure does), and does not
cover the genesis. An administrator's device and passkey provider remain an attack surface (G3).

## Config

```go
type Config struct {
	Deployment    string        `env:"APPROVALS_DEPLOYMENT"     yaml:"deployment"`
	RPID          string        `env:"APPROVALS_RP_ID"          yaml:"rpId"`
	Origins       []string      `env:"APPROVALS_ORIGINS"        yaml:"origins"`
	GenesisDigest string        `env:"APPROVALS_GENESIS_DIGEST" yaml:"genesisDigest"` // b64url
	MaxTTL        time.Duration `env:"APPROVALS_MAX_TTL"        yaml:"maxTTL"    default:"5m"`
	ClockSkew     time.Duration `env:"APPROVALS_CLOCK_SKEW"     yaml:"clockSkew" default:"30s"`
	// MaxManifestAge: how long a manifest is trusted after its issuedAt; 0 takes 30 days.
	MaxManifestAge time.Duration `env:"APPROVALS_MAX_MANIFEST_AGE" yaml:"maxManifestAge" default:"720h"`
}
```

(The tags follow how `config`/`autoenv` read `[]string` and `time.Duration` today; the plan checks
them against `autoenv`'s doc.)

`NewVerifier` refuses (`ErrInvalidConfig`, pairs `setting`, `reason`; never the value): an empty
`Deployment`, `RPID` or `GenesisDigest`; a deployment ID breaking the text rule; an RP ID that is not
a lowercase DNS name of at least two labels (`com` and `localhost` are refused as `Single label`); a
genesis digest that is not 32 bytes of canonical base64url; an empty origin
list, more than 16 origins, or an origin that is neither `https://<host>[:port]` (no path, no trailing
slash, lowercase host of at least two labels, the RP ID itself or a subdomain of it: `Invalid origin`
otherwise; related origins, WebAuthn §5.11, are not supported in v1) nor `android:apk-key-hash:<43 base64url characters>` (§13.4.9 allows
OS-specific origins; Android's native passkeys use this one; **Open for the founder**, item 6);
`MaxTTL` above 15 minutes or, when set, below 10 seconds; `ClockSkew` above 2 minutes; `MaxManifestAge`
below 24 hours or above 2160 hours (90 days); negative durations. A zero `MaxTTL`, `ClockSkew` or
`MaxManifestAge` takes the default. `http://` origins are refused, `localhost` included (**Open for the
founder**, item 7).

## Second factor (an extension point, round 2)

The calling system sends a one-time code (email or WhatsApp), checks what the person types, and produces
a proof that it checked it. `approvals` never sends a message, sees a code or defines a proof. It gives
the place for one, designed in `docs/superpowers/specs/2026-12-04-approvals-round2-design.md`, section
4 (DEVOPS-575): a statement that requires second factors has the suite `webauthn-es256+factors` and a
signed member `factors` (today only `"otp"`), so the passkey signs the requirement; its receipt carries
one proof per factor, outside the signature; and `Expected.Factors` is how the caller declares the
factors it requires and the `Check` that verifies each proof against the challenge, the type and the
key ID of the signer. `Verify` refuses unless the statement's factors are exactly the declared ones
(`ErrMismatch`, field `factors`) and every `Check` accepts (`ErrFactor`), so a caller that ignores the
requirement never verifies. Founder item 8 is done.

## Faults (module 919)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91901` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`json`, `receipt`, `statement`, `webauthn`), `reason` |
| `91902` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91903` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` |
| `91904` | `ErrExpired` | `PermissionDenied` | The approval has expired | |
| `91905` | `ErrNotYetValid` | `PermissionDenied` | The approval is not valid yet | |
| `91906` | `ErrTTLTooLong` | `PermissionDenied` | The approval's lifetime is too long | (none: the maximum is a setting) |
| `91907` | `ErrUnknownKey` | `PermissionDenied` | The approval key is not trusted | (none: the key ID of a receipt for an unknown key is the sender's text) |
| `91908` | `ErrKeyRevoked` | `PermissionDenied` | The approval key is revoked | `keyId` |
| `91909` | `ErrKeyNotAllowed` | `PermissionDenied` | The key may not sign this | `keyId`, `use` |
| `91910` | `ErrAssertion` | `PermissionDenied` | The passkey assertion is invalid | `check` |
| `91911` | `ErrSignature` | `PermissionDenied` | The approval signature is invalid | `keyId` (from `Verify`, which has found the key in the manifest) |
| `91912` | `ErrReplay` | `PermissionDenied` | The approval was already used | (returned by the caller's record, defined here so every program uses one code) |
| `91913` | `ErrCounter` | `PermissionDenied` | The passkey's signature counter did not increase | |
| `91914` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason`, `version` (when read) |
| `91915` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting`, `reason` |
| `91916` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` |
| `91917` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not acceptable JSON | `reason` |
| `91918` | `ErrManifestStale` | `FailedPrecondition` | The trusted key manifest is too old or dated in the future | `reason`, `version` |
| `91919` | `ErrFactor` | `PermissionDenied` | A second factor of the approval is not proven | `type` |

`jcs` returns `ErrMalformed` with `part=json`, except `Decode` and `ArgsHash`, whose input is the
caller's arguments: `ErrInvalidArgs`. `webauthn` returns `ErrAssertion`, `ErrSignature` and
`ErrInvalidCall`. No pair holds a signature, a public key, a challenge, a nonce, arguments, evidence
or a setting's value. A key ID is named only when the manifest lists it. The root package imports `jcs`
and `webauthn`, so the codes are defined once in `approvals/internal/codes` and exposed as variables
of the same value by `approvals` (all of them), `jcs` (`ErrMalformed`, `ErrInvalidArgs`) and
`webauthn` (`ErrAssertion`, `ErrSignature`, `ErrInvalidCall`); `fault.Is` matches either name.

## Tests

Under `tests/units/approvals` (packages `jcs`, `webauthn`, `approvals`), standard `testing`, `-race`.
Fixed private keys come from `ecdsa.ParseRawPrivateKey` on constant test scalars (marked as test
keys, never used anywhere else), so vectors and fuzz seeds are stable. A helper in the units module
(never in the package: the package never signs) builds authenticator data, client data and the
signature as an authenticator would.

**Known vectors:**
- RFC 8785: §3.2.2's and §3.2.3's examples where they hold only integers and strings (their
  non-integer numbers become refusal tests), the string-escaping rules of §3.2.2.2, the UTF-16 sort
  of §3.2.3 (including a name outside the BMP ordered against one in U+E000–U+FFFF), and Appendix B's
  lines as refusals except the integers within range.
- WebAuthn L3 §16.2 (ES256, no attestation): the authentication's `authenticatorData`,
  `clientDataJSON` and `signature` verify with the public key in the registration's
  `attestationObject` (x and y copied as hex), challenge as given, RP ID `example.org`, origin
  `https://example.org`, `RequireUV=false` (flags `0x19`: UP, BE, BS; no UV). With `RequireUV=true`
  it fails with `check=userVerified`. §16.4 (`crossOrigin: true`) fails with `check=crossOrigin`,
  §16.5 with `check=topOrigin`.
- `testdata/vectors.json`, generated once and committed: arguments → canonical bytes → `ArgsHash`;
  a statement → `Bytes` → `Challenge`; a manifest body → digest. A change to any encoding or domain tag
  breaks it; the app's TypeScript port is tested against the same file. A `refused` section (pre-pilot
  audit S4) lists documents a port's reader must refuse, each `{name, doc | docHex, maxBytes, reason}`
  with one vector at least for every reason of the reader's closed list and `Null` (a duplicate name, a
  case collision in ASCII and with the Kelvin sign, `1.0`, `1e2`, `-0`, `01`, 2^53, 2^63, a lone
  surrogate, a noncharacter, a raw control character, invalid UTF-8 as hex, a BOM, depth 33, trailing
  text): a port built on `JSON.parse` passes every accepted vector and fails these. A third statement
  holds `/ < > & ~ !` in its text fields, which some writers escape and the canonical form keeps raw.
  The vectors test asserts each refusal's reason against `Parse` and `CanonicalizeArgs`, and fails when a
  reason has no vector.

**Negative cases**, each its own test asserting the code and pair: receipt for another proposal, Host,
capability, job version, deployment; arguments changed (one byte; a reordered member must still pass;
`1.0` for `1` refused; a case-colliding member refused); evidence changed; Atta's nonce differs;
expired; not yet valid; TTL above the maximum; `expiresAt <= issuedAt`; origin not listed; RP ID
different; UP off; UV off; AT set; BS without BE; trailing bytes without ED; ED without bytes; counter
equal and lower (`CheckCounter`; both zero accepted); replay (two `Verify` of one receipt return the
same `Nonce`, and a mutated, still-valid `(r, n−s)` signature returns the same `Nonce` too); manifest
version equal and lower; `previous` wrong; one admin signature under a threshold of 2; a signature by
a key added in that same version, by a revoked admin, by an `approve`-only key; key revoked; revoked
key reactivated; key's public key changed; key removed; duplicate key ID; duplicate public key; a
public key reused under a new ID; threshold above the active admins; non-canonical body; genesis
digest wrong; unknown suite; a `factors` member; and **Host's credential alone**: (a) a well-formed
WebAuthn envelope signed by a key not in the manifest (`ErrUnknownKey`); (b) by a key listed with
`admin` only (`ErrKeyNotAllowed`); (c) a bare ECDSA signature over the challenge with no
authenticator data (`ErrMalformed`); (d) a forged envelope with UV set, signed by Host's key, under an
approver's key ID (`ErrSignature`).

**Fuzzing:** `FuzzParse` (never panics; an accepted document's canonical form is a fixed point and
parses again), `FuzzCanonicalize`, `FuzzParseReceipt`, `FuzzClientData`, `FuzzAuthenticatorData`,
`FuzzManifest`, `FuzzManifestReview` (`Review` against `Next` on mutated bodies the test authenticator
signs with valid signatures: the same acceptance, and the same fault with the same pairs for a refusal)
and `FuzzVerify`, seeded with a valid receipt: a mutated receipt that still verifies
must have the same statement, key ID and WebAuthn bytes as one of the seeds (canonical inputs have one
encoding). Seeds in `testdata/fuzz` so `just check` runs them; each target also runs with `-fuzz` for
at least 2 minutes before the final review, and the durations go in the handoff.

**Blind tests:** after the build, per `CLAUDE.md`.

## Benchmarks

`tests/bench/approvals`: `Verify` of a valid receipt (one P-256 verification dominates: tens of µs),
`Canonicalize` of 4 KiB of arguments, `Next` with 2 signatures over 50 keys.

## Security review (for Enmanuel, before the pilot)

1. The statement binds every field the executor uses, including the Host; nothing the executor runs is
   outside it.
2. `ArgsHash` and `EvidenceHash` are computed by the verifier from what will be executed (the
   arguments and the evidence bytes in `Expected`), never read from the receipt; the executor decodes
   the arguments with `jcs.Decode` from `Approval.Args`, the canonical bytes `Verify` hashed.
3. Domain separation: five distinct tags (args, evidence, approval, manifest body, manifest challenge)
   plus `type`.
4. The strict reader: duplicates, case collisions, UTF-8, surrogates, control characters, depth, size,
   integers only. Compare with RFC 8259, RFC 7493 and RFC 8785.
5. The canonical form against RFC 8785; issuer and verifier share the code; the app's port shares the
   vectors.
6. WebAuthn §7.2: each step implemented or listed as the app's in `webauthn/doc.go`.
7. Origins exact, RP ID per deployment, both from configuration.
8. UV and UP required; AT clear; ED handling; BS without BE.
9. `ecdsa.VerifyASN1` on P-256; the point checked on the curve when the manifest is read.
10. Replay: each caller's atomic record of the nonce (until `NonceRetention`) and counter, before
    acting; never keyed on signature bytes.
11. The manifest: genesis pinned out of band; chain by `previous`; signers from the signing set;
    threshold in the signed body, ≥ 2; removal, reactivation, key change and key reuse refused; Host
    replays its chain at start; `Review` and `Next` share one function for every body rule.
12. Residual risks 1 (login confusion, approvals and manifests), 2 (what the person sees, with the
    boundary that the app's code is not served by Atta), 3 (`issuedAt`), 8 (the caller's records), 9
    (forks, including by since-revoked admins), 10 (genesis), and the threat-table rows G1 (who builds a
    body or enrolls a key: "Manifest signing and enrollment"), G2 (who serves the app's code) and G3
    (the device and the passkey account): accepted or mitigated.
13. Faults and logs carry no secret, key, challenge, nonce, signature, argument or evidence.
14. Fuzzing durations and findings.
15. Time: the verifier's own clock, maximum TTL and skew bound.

## Open for the founder

1. Login-challenge confusion, which covers manifest signing as well (residual risk 1): accepted risk
   (default), or a separate RP ID / credentials for approvals and manifests. Recommendation of the
   pre-pilot audit: a dedicated RP ID on an origin that never runs a login ceremony and is not served
   by Atta; at minimum dedicated admin credentials that never log in. Rule before the pilot. Decide it
   together with item 23: the dedicated RP ID and origin are also where the app's code is served from.
2. What the person sees: the app must recompute the challenge from what it displays; a TypeScript
   port of the canonical form and the statement is needed before the pilot (not in this package), and
   its display escapes control, format and bidirectional characters visibly, in values and names
   (security review M-5). Where that code is served from is item 23.
3. Numbers in arguments: canonical integers within ±(2^53-1) only (default); no floats.
4. Approvals inside a cross-origin iframe: refused (default).
5. "No roles": keys carry uses (`approve`, `admin`); a key holds exactly one (done: item 25, founder
   2026-12-04).
6. Android native origins (`android:apk-key-hash:`) accepted when configured (default: allowed by
   syntax, only if listed).
7. `http://localhost` origins for development: refused (default).
8. The second factor: where and which. Built in round 2 as an extension point (DEVOPS-575): the
   calling system sends and checks the code and the package checks that a proof was accepted.
9. The raw key format: a 65-byte uncompressed point (default), or also SPKI DER.
10. Maximum TTL 5 minutes by default, at most 15; clock skew 30 seconds, at most 2 minutes.
11. One Host per approval (the statement names the Host); a deployment with several Hosts gets one
    approval per Host.
12. A signature counter that does not increase is refused (default), or only reported.
13. Module number 919.

Items 14 to 22 are copied from the handoff (`docs/superpowers/handoff/approvals.md`), which has kept
the list since the fix rounds and the pre-pilot audit; the two lists agree (security review M-7). Items
23 to 25 are new (security review I-2 and I-3). Each is built on its default until the founder rules.

14. Arguments never contain `null` (refused by `ArgsHash` and `Decode`): absent means absent. This
    constrains every capability's argument schema.
15. A manifest version may step by at most 1000 (so a version at the ceiling cannot freeze revocations).
16. Single-label hosts are refused as RP ID and origin (`localhost` included); development uses a
    two-label name such as `app.localhost`.
17. Replay and counter are the caller's: `Verify` is pure, so Atta and Host must each record the nonce
    (until `NonceRetention`) and the counter atomically with the decision to act. `Verify` alone accepts
    a replayed receipt. This is the design, not a default, and it is the first thing to check in each
    caller.
18. Fixed, not configurable (the task asked for configurable pending decisions): integers only, cross-origin refused, `localhost` refused. Each is a check a
    per-deployment setting could loosen, so v1 keeps them fixed; say which should become settings.
19. Superseded: `Decode` now refuses names that are not exact (security review I-1). It used to match
    member names regardless of case with the default "one reading still holds"; a member whose name
    differs from its struct field's JSON name only in case is now `ErrInvalidArgs` reason `Name not
    exact`. The app still shows the canonical arguments, and must look names up exactly (D2).
20. **Login-challenge confusion covers manifest signing** (audit D1, residual risk 1). A manifest
    signature is checked with the same RP ID, origins and `webauthn.get` as a login, so whoever issues
    login challenges for that RP ID can have two administrators sign a manifest that adds its own
    `approve` key (permanent control of a Host). Rule before the pilot. Default: accepted risk.
    Recommendation: a dedicated RP ID for approvals and manifest signing, on an origin that never runs a
    login ceremony and is not served by Atta; at minimum, dedicated admin credentials that never log in.
    This extends item 1.
21. **A maximum staleness for manifests** (audit D4). Built in round 2 (DEVOPS-562): a signed
    `issuedAt` in every body and `Config.MaxManifestAge` (30 days by default, 1 to 90); `Verify` refuses
    every receipt (`ErrManifestStale`) once the head is older. Open for the founder: the age itself.
22. **Related origins are not supported in v1** (audit S8). An https origin outside the RP ID's scope
    (neither the RP ID nor a subdomain of it) is refused with `Invalid origin`; before S8 it was
    accepted. The stricter reading is the default; WebAuthn §5.11 related origins could loosen it if a
    deployment needs one, and the founder may.
23. **Open for the founder: who builds and serves the approval app's code** (security review I-3, threat
    row G2). The defense of residual risk 2 is code in the app, so it defends nothing if Atta, or
    infrastructure deployed with it, serves the ceremony's page. Lead's default and recommendation: a
    dedicated origin under a dedicated RP ID (item 1), built and deployed separately from Atta, with a
    strict Content Security Policy and no third-party script; or a native app with its own release path.
    A gate with the TypeScript port (item 2): the port may be built in the one place where it cannot
    help if this is left open.
24. **Open for the founder: the manifest signing and enrollment procedure** (security review I-2 and
    M-6, threat row G1). Lead's default and recommendation: the requirements, the genesis ceremony and
    the successor procedure of "Manifest signing and enrollment" as written (the tool is protocol code
    run where Atta does not serve; each administrator runs `Review` on their own device; fingerprints
    confirmed out of band; one administrator key per person on separate accounts or hardware keys;
    threshold + 1 administrators). A gate for the first genesis.
25. **One key holding both `approve` and `admin`: refused (done, round 2, DEVOPS-561)** (security review,
    section 6; extends item 5). The reviewer recommended refusing it for the pilot, because a passkey
    used every day for approvals should not also be able to sign a manifest and, with item 1 open, it
    doubles what one confused ceremony can do; the founder ruled so on 2026-12-04. It is a body rule
    shared by `Review`, `Next`, `OpenGenesis` and `ReviewGenesis`, revoked keys included, and a key's
    uses are fixed for its life (the round 2 design's item 30 keeps that open for the founder).

## Founder decisions (2026-12-04)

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
  `Review`, `Next`, `OpenGenesis` and `ReviewGenesis` (`Approve and admin`, revoked keys included), with
  a key's uses fixed for its life (`Uses changed`). Done (round 2, DEVOPS-561).
- **8 (second factor):** a one-time code (OTP) sent by email or WhatsApp. Sending and checking the code
  is the calling system's job: `approvals` is a general, public, self-contained package and never
  sends messages or stores codes. What the package gives is the extension point (the signed `factors`
  member, the suite `webauthn-es256+factors`, the receipt's proofs and `Expected.Factors`) so a
  statement can say that a second factor was required and a receipt can carry the caller's proof that
  it was checked. Built in round 2 (DEVOPS-575).
- **21 (maximum staleness of a manifest):** 30 days by default, configurable per deployment (1 to 90):
  past it, `Verify` refuses every receipt with `ErrManifestStale` and Host alerts. Built in round 2
  (DEVOPS-562) on a signed `issuedAt` in the body.
- **Accepted as built:** 3, 4, 6, 7, 9, 10, 11, 12, 13, 14, 15, 16, 18 and 22.
- **Not yet ruled:** 24 (the manifest signing and enrollment procedure, built on the written default).
  17 is the design, not a choice; 19 is superseded.

## Changes after review

The code is stricter or different from the text above in these ways, found by the Opus reviews and the
blind tests (2026-12-02); the sentences above were edited to match, and "Open for the founder" is
unchanged:

- **Five domain tags**, not four: the manifest's body digest and its challenge have their own
  (`g3deon.approvals.v1.manifest-body\x00`, `g3deon.approvals.v1.manifest\x00`).
- **Unicode simple case folding** in the reader's name-collision rule, not ASCII only, and
  **noncharacters refused**, raw or escaped.
- **`null` refused** by `jcs.Decode` and by `ArgsHash` (so Atta finds out before the person signs).
- **`Decode` refuses names that are not exact** (security review I-1, ruling of the lead engineer): a
  member whose name differs from its struct field's JSON name only in case (`{"AMOUNTMINOR":1}` for
  `amountMinor`, the Kelvin sign for `kind`) is `ErrInvalidArgs` `reason=Name not exact`, so the struct
  reading, the map reading and an exact-name reader of one document agree. Founder item 19's default
  ("one reading still holds") is superseded.
- **`Decode` refuses tags json v2 reads differently** (security review I-1, round 2, after the validator
  failed round 1 on Go 1.27, where `encoding/json` runs on json v2 in v1 mode): a tag name that is not a
  valid tag name is `ErrInvalidCall` `reason=Tag name`, a tag option other than `omitempty` and `omitzero`
  is `Tag option` (`,string` keeps `String option target`), and a type with an `UnmarshalJSONFrom` method
  anywhere in the target is `Streaming decoder`. Round 1's note that a name the check cannot place is
  "refused, never filled" was false on 1.27 and is gone. Names are compared after unescaping. Tests run on
  both `GOEXPERIMENT` settings and include a differential test against `encoding/json` over generated
  types. Round 2 also stated that for every type `Decode` accepts the v1 and v2 field sets coincide; the
  validator showed that false (round 3).
- **`Decode`, round 3** (security review I-1, after the validator failed round 2): an unexported
  embedded field whose tag has a name is `ErrInvalidCall` `reason=Unexported embed tag`, and an unexported
  embedded pointer to a struct is `Unexported embed pointer` (v1 and v2 disagreed on the first, and the
  second panicked in reflect on both when tagged); a panic while decoding is recovered as `reason=Decoder panic`;
  `encoding/json` is handed the canonical bytes of the document, so a time spelled with `\u005a` is read
  alike on Go 1.26 and 1.27 and a `json.RawMessage` or custom `UnmarshalJSON` receives the canonical
  bytes of its member (they got the member as written before). The committed tests now include a golden
  table of declared named types, which `reflect.StructOf` (the differential test) cannot build, and
  mutation tests for every refusal. The guarantee is stated only as far as the tests prove it, on Go 1.27
  default and `GOEXPERIMENT=nojsonv2`.
- **`Decode`'s target refusals:** a Go array, a non-string map key, `float32`, complex numbers, a
  `,string` field and a `json.Number` target are call bugs; the value is decoded fresh and copied on
  success; `[]byte` reads as the hashed base64 text.
- **Manifest:** threshold at most 16; a version at most 1000 above the previous one; a `Manifest` is
  bound to the deployment and genesis digest of the verifier that opened it; `Next` checks every
  signature against the current manifest before it reads the body, and `OpenGenesis` checks the pin
  before it reads the body (so those refusals carry no `version` pair); the envelope's real body limit is
  about 384 KiB; `Next` keeps no state and the caller must not call it twice on one predecessor
  (residual risk 9).
- **No evidence is nil:** a nil `Expected.Evidence` is `ErrInvalidCall`; `Statement.Bytes` and the
  receipt reader refuse a zero `ArgsHash` or `EvidenceHash`.
- **Config:** `RPID` and an https origin's host need two labels (`Single label`); `MaxTTL` is at least
  10 seconds when set (`Below the minimum`); an origin's port is ASCII digits only and never 443.
- **Faults:** `ErrTTLTooLong` has no `maxTTL` pair and `ErrUnknownKey` no `keyId` pair (a setting's
  value and the sender's text stay out of a fault); `ErrSignature` names only a key the manifest lists.
- **An https origin must be in the RP ID's scope** (pre-pilot audit S8, stricter; the founder may loosen):
  its host is the RP ID or ends in `"." + RPID`, else `ErrInvalidConfig` `reason=Invalid origin`
  (`https://evil.example.net` and `https://notexample.org` were accepted with RP ID `example.org`).
  Android origins are exempt. Related origins (§5.11) are not supported in v1.
- **Approval.Nonce** is a copy of `Statement.Nonce`, not the same array.
- **`Expected.IssuedAt` and `Expected.ExpiresAt`** (pre-pilot audit S1): compared after the nonce
  in whole seconds (`ErrMismatch` `field=issuedAt`, then `field=expiresAt`). Before them a statement with
  the same nonce and action but other times verified, so Atta could not enforce the lifetime it issued.
- **Atta's binding is all or none** (lead's ruling after the audit's validation, 2026-12-03): `Nonce`,
  `IssuedAt` and `ExpiresAt` are all set or all unset; any other combination is `ErrInvalidCall`
  (`argument=want.Nonce`, `want.IssuedAt` or `want.ExpiresAt`, the first unset in that order) in step 1,
  before the receipt is read. A nonce bound without the times was the call the audit's S1 reproduction
  showed passing with times 30 days off.

### Security review follow-up (Claude Fable 5.2, 2026-12-04): I-2, I-3, M-5, M-6, M-7

- **`Manifest.Review`** (I-2): an unsigned successor body checked with `Next`'s own body rules (one shared
  function) and described as a `Change`; the package stays verify-only. New section "Manifest signing
  and enrollment", threat rows G1, G2 and G3, the "one administrator key" row corrected (M-6), the
  boundary of residual risk 2 (I-3) and the display requirement of the port (M-5).
- **"Open for the founder"** now lists the 25 items of the handoff (M-7): 14 to 22 copied, 23 to 25 new.

### Pre-pilot security audit (Claude Fable 5.2, 2026-12-03)

An auditor found no false approval and no second reading in `approvals`, `jcs` or `webauthn`; what
blocks the pilot is outside the code (below). Its actions, all done on this branch (details and test
names in the handoff's "Pre-pilot security audit (Fable)"):

- **S1** `Expected.IssuedAt` and `Expected.ExpiresAt` (step 5, above).
- **S2, S3** residual risks 1 and 9 and the compromised-Atta row rewritten: manifests are covered by the
  login confusion, and a since-revoked admin key can still sign a successor of an older manifest
  (pinned by a test). The caller requirements of D3 and D4 are in risk 8, risk 9 and `approvals/doc.go`.
- **S4** the `refused` section of `vectors.json` and a statement with `/ < > & ~ !` ("Known vectors").
- **S5** the envelope's cost, measured (`TestEnvelopeMemory`): a 512 KiB envelope of one value per two
  bytes allocates 103 MiB in all and peaks at 62 to 70 MiB of heap, not "about 40 times its size".
- **S6** six boundary tests whose mutants survived; **S7** the nonce-retention, compare-and-set,
  `[]byte` and `json.RawMessage` sentences; **S8** the origin-in-scope rule (above);
  **S9** `FuzzVerifyFields`, `FuzzDecodeAgreement` and `FuzzCompareUTF16`.
- **Outside the code, for the founder and the callers:** the login-challenge ruling (item 1, which now
  covers manifests); the app's TypeScript port (residual risk 2); the records in Atta and Host (risks
  8 and 9); the manifest age (item 21, built in round 2); and related origins (§5.11) not
  being supported in v1.
