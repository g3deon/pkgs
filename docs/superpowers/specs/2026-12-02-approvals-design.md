# approvals: design

Status: proposed by the lead engineer, 2026-12-02 (Linear DEVOPS-501), from the founder's decisions
of 2026-12-02. Items marked **Open for the founder** are built on the default stated and are listed
again at the end. Not approved yet.

> **Warning: this package is hand-written cryptographic protocol code.** It uses only the standard
> library's primitives (`crypto/ecdsa`, `crypto/sha256`), but the protocol around them (what is
> signed, how it is encoded, what is checked and in what order) is ours, and that is where such code
> fails. It must be reviewed by Enmanuel (security) against the checklist in "Security review" before
> the pilot, and any change to it after that review needs the same review again.

## Intent

Atta (the agent engine) and Host (the program on the client's machine) never write to a client's
system without a valid approval from a person. An approval is a passkey (WebAuthn, ES256 on P-256)
signature over a one-use challenge that Atta issued for one exact action. `approvals` is the
verification of that receipt, as a library both Atta and Host call: a pure function of the receipt,
the trusted keys, the action about to be executed, the caller's replay state and the current time. It
also verifies the manifest that says which keys are trusted.

**Goals:**
- `Verify` says yes only to a receipt signed, with user verification, by a passkey that the current
  manifest lists as active for approvals, over a statement that names this deployment, this proposal,
  this capability, these exact arguments (RFC 8785), this evidence and this job version, before its
  short expiry, never seen before.
- The statement and its challenge are built by the same code in Atta (which issues it) and in Host
  (which checks it), so they cannot disagree: `Statement.Challenge` is deterministic and has no
  effects.
- The trusted keys are a versioned manifest, signed by administrators that the previous manifest
  already trusted; a version is never accepted twice or backwards; a revoked key never comes back.
- Every parser (the receipt, the manifest, the client data, the authenticator data, the arguments)
  is strict, bounded and fuzzed.

**Non-goals:** signing anything (the person's passkey signs; the app runs the WebAuthn ceremony);
issuing or storing challenges (Atta stores its pending challenges, each consumer stores its consumed
nonces and counters); registering passkeys and extracting their public keys (the app does it at
enrollment and hands over the raw key); users, roles, permissions (the app and Host); the second
factor itself (an extension point, below); attestation (no authenticator model is required).
**Anti-goals:** an external cryptography or CBOR dependency; a default that skips a check; a fault,
log or error text that carries a signature, a public key, a challenge, arguments or evidence; a
decoder that accepts two readings of one document (duplicate keys, case-folded names, invalid
UTF-8, numbers that lose precision); any state inside the package.

## Threat model

Assets: the client's system. The thing to prevent is a write that no person approved, or a write
other than the one the person approved.

| Attacker | Can | Must not be able to | Defense |
|---|---|---|---|
| A compromised or buggy Atta | Build any proposal, any receipt bytes, replay old receipts | Make Host write without a person's fresh passkey signature over that exact action | Host verifies independently with its own manifest copy, its own consumed-nonce set and its own recomputed argument and evidence hashes |
| A compromised Host credential (the machine's own key) | Sign anything with an ordinary ECDSA key, including fake authenticator data with UV set | Approve | Only keys in the manifest with use `approve` can approve; the manifest is signed by administrators' passkeys and Host's key is never one; a plain signature (no WebAuthn envelope) is refused by suite |
| A network attacker between Atta, the app and Host | Replay, reorder, delay, swap receipts between proposals | Reuse a receipt or move it to another action | One-use nonce, short expiry checked against the verifier's clock with a maximum TTL of its own, every action field bound in the challenge |
| A phishing site | Run a WebAuthn ceremony on its own origin | Obtain an assertion valid for our RP ID | The authenticator scopes the credential to the RP ID; the verifier checks `rpIdHash` and the exact origin list |
| An administrator's lost passkey | Sign one manifest | Change the manifest alone | At least 2 distinct active administrator keys sign each manifest |
| A stale or rolled-back manifest | Re-trust a revoked key | Be accepted | Version strictly increasing, bound to the previous manifest's digest; Host keeps the highest version it accepted |

Residual risks, stated for the review:

1. **Login-challenge confusion.** A passkey signs a challenge the person never sees. Whoever issues
   ordinary login challenges for the same RP ID (the app's backend) can submit an approval challenge
   as a "login" one and receive a valid approval assertion. "Host cannot approve" then holds only if
   the party that runs login ceremonies is trusted not to do this. Mitigations: a separate RP ID for
   approvals, separate credentials registered only for approvals, or showing the action on the
   authenticator (not available in WebAuthn today). **Open for the founder** (item 1); the default is
   the accepted risk, documented.
2. **Stale manifest at Host.** A revocation reaches Host only when Host receives the new manifest.
   Until then a revoked key still verifies there. Bounded by how manifests are distributed (not this
   package).
3. **The UV flag is the authenticator's word.** A software authenticator, or a key extracted from
   one, can set UV without a person. No attestation is checked (founder: no device-bound keys).
4. **Synced passkeys** report a signature counter of 0, so the counter detects clones only for
   authenticators that count.
5. **Hand-written canonicalization.** RFC 8785 and the strict JSON reader are ours; a disagreement
   between the issuer's and the verifier's canonical forms would refuse valid approvals (fails
   closed), but a reader that accepts two readings of one document could approve a different action
   than the person saw. Hence the strict reader, the RFC's vectors and fuzzing.
6. **The caller's state.** Replay and counter checks need the caller to record what `Verify` returns
   atomically before acting. A caller that skips it loses replay protection.

## Approaches

| Approach | Outcome |
|---|---|
| A verification service | Rejected (founder): one more thing to run and trust; Atta and Host each verify |
| JWS / COSE envelopes with a library | Rejected (founder): no external crypto dependency; WebAuthn's own format already fixes what is signed |
| Raw ECDSA over the statement from a key the app holds | Rejected: the private key would live in the app, not behind the person's authenticator gesture |
| **WebAuthn assertion (ES256) whose challenge is the digest of a canonical statement; raw P-256 public keys in a signed manifest** | **Chosen**: what passkeys produce, verifiable with `crypto/ecdsa` and `crypto/sha256`, no CBOR |

## Layout

One module, `go.g3deon.com/pkgs/approvals`, standard library and `go.g3deon.com/pkgs/fault`. Three
packages, so each layer can be tested against its own vectors:

- `approvals/jcs`: RFC 8785 canonicalization and the strict JSON reader every other parser uses.
- `approvals/webauthn`: verification of one WebAuthn assertion (§7.2 steps that apply), given the
  expected challenge, RP ID, origins and public key. No knowledge of approvals.
- `approvals`: the statement, the receipt, the manifest, the policy and `Verify`.

Fault module **`918`** (the next free number in `docs/ERRORS.md`; `feat/permissions` has not claimed
one; if another package takes `918` first, this one moves to the next free number before merge).
Tests in `tests/units/approvals` (three packages: three boxes in the picture), benchmarks in
`tests/bench/approvals`.

## The strict JSON reader (`jcs`)

Every JSON this package reads goes through one reader, not `encoding/json`'s struct decoding, which
accepts duplicate keys (last wins), matches field names case-insensitively, replaces invalid UTF-8
with U+FFFD and reads numbers into `float64`. The reader (I-JSON, RFC 7493, plus the limits below):

- refuses: invalid UTF-8; a `\u` escape that is a lone surrogate; a duplicate member name (compared
  after unescaping); text after the value; a leading byte-order mark (except where WebAuthn says to
  strip it: client data only); nesting deeper than 32; a document over the caller's size limit;
- keeps every number as its literal text, never `float64`;
- gives a tree (`Value`: null, bool, number text, string, array, object with members in order) that
  the callers walk with exact, case-sensitive names.

`jcs.Canonicalize(doc []byte) ([]byte, error)` is RFC 8785 exactly: members sorted by their names'
UTF-16 code units, strings escaped as §3.2.2.2 says, numbers serialized as ECMAScript's
`Number.prototype.toString` (§3.2.2.3), which means through IEEE 754 double. It is tested against
the RFC's examples (§3.2.2, §3.2.3) and the number samples of Appendix B, all of them.

**Numbers in arguments.** RFC 8785 turns `1e2` into `100` and loses digits past 2^53. For approval
arguments the default policy is stricter: every number must be an integer written in canonical
form, between -(2^53-1) and 2^53-1, so two programs cannot hold different values that canonicalize
alike. Money travels as integer minor units (`currency.Amount` already marshals
`{"amountMinor":12345,"currency":"USD"}`) or as a decimal string. `Policy.Numbers` can be set to
`RFC8785` to accept any number RFC 8785 accepts. **Open for the founder** (item 2).

## The statement and its challenge

The statement is what the person approves, as Atta builds it:

```go
type Statement struct {
	Suite        string    // "webauthn-es256" today; any other is refused
	Deployment   string    // the deployment's ID, as Config.Deployment
	Proposal     string    // the proposal's ID
	Capability   string    // what is to be done, e.g. "crm.contacts.update"
	ArgsHash     [32]byte  // SHA-256 of jcs.Canonicalize(args)
	EvidenceHash [32]byte  // SHA-256 of the evidence, as the caller computes it
	JobVersion   string    // the job's version
	Nonce        []byte    // 16 to 64 random bytes, from Atta
	IssuedAt     time.Time // whole seconds, UTC
	ExpiresAt    time.Time // whole seconds, UTC
}

// ArgsHash canonicalizes the arguments under the policy and hashes them: issuer and verifier call it.
func ArgsHash(args []byte, p Policy) ([32]byte, error)

// Bytes is the statement's canonical JSON (RFC 8785): the bytes the challenge commits to.
func (s Statement) Bytes() ([]byte, error)

// Challenge is SHA-256("g3deon.approvals.v1.approval\x00" || s.Bytes()): the WebAuthn challenge.
func (s Statement) Challenge() ([]byte, error)
```

Its JSON form, which `Bytes` emits canonically and the receipt carries:

```json
{"argsHash":"<b64url>","capability":"crm.contacts.update","deployment":"mejia-prod",
 "evidenceHash":"<b64url>","expiresAt":1764700000,"issuedAt":1764699880,"jobVersion":"7",
 "nonce":"<b64url>","proposal":"p_123","suite":"webauthn-es256","type":"g3deon.approvals.approval"}
```

- `type` is fixed and differs from the manifest's, and the challenge's prefix is a domain tag that
  differs too: an approval challenge can never equal a manifest challenge.
- Times are integer Unix seconds (no time-text parsing). Byte fields are base64url without padding
  (RFC 4648 §5), and a non-canonical encoding (padding, trailing bits) is refused.
- Text fields: 1 to 256 bytes of printable ASCII except `"` and `\`; `Capability` and `Deployment`
  also forbid spaces. Unknown members are refused.

## The receipt

```json
{"statement":{...as above...},
 "keyId":"k_9f2c",
 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"},
 "factors":[]}
```

`ParseReceipt(b []byte) (Receipt, error)`: at most 64 KiB, strict reader, every member required
except `factors`, unknown members refused, the statement checked as above.

## Verify

```go
type Expected struct {
	Proposal     string
	Capability   string
	Args         []byte   // the arguments about to be executed, as JSON
	EvidenceHash [32]byte // computed by the caller from the evidence it holds
	JobVersion   string
}

// State is the caller's memory, read only. Verify never writes it.
type State interface {
	NonceUsed(nonce []byte) bool
	SignCount(keyID string) (count uint32, known bool)
}

type Approval struct {
	KeyID     string
	Nonce     []byte
	SignCount uint32
	ExpiresAt time.Time
	Statement Statement
	Flags     Flags // UV, BE, BS as signed
}

func NewVerifier(cfg Config) (*Verifier, error)
func (v *Verifier) Verify(receipt []byte, want Expected, trust *Manifest, st State, now time.Time) (Approval, error)
```

The caller, before acting, must record `Approval.Nonce` as used until `ExpiresAt` and store
`Approval.SignCount` for `KeyID`, atomically with each other and with the decision to act (for
example a database transaction, or `kvstore.SetIfAbsent` on the nonce). Atta and Host each keep their
own.

Order of checks (the first failure is returned; cheap and non-secret checks first, the signature
last but before any state is trusted to be fresh):

1. Parse the receipt (`ErrMalformed`).
2. `suite` is `webauthn-es256` (`ErrUnsupportedSuite`).
3. The statement matches: `deployment` = `Config.Deployment`, then `proposal`, `capability`,
   `jobVersion` equal `want`'s, `argsHash` = `ArgsHash(want.Args)` (computed here, never taken
   from the receipt), `evidenceHash` = `want.EvidenceHash` (`ErrMismatch` with pair `field`).
   Comparisons of hashes are constant time.
4. Time: `issuedAt <= now + ClockSkew`, `now < expiresAt`, `expiresAt - issuedAt <= MaxTTL`
   (`ErrExpired`, `ErrNotYetValid`, `ErrTTLTooLong`).
5. The key: listed in `trust` (`ErrUnknownKey`), status `active` (`ErrKeyRevoked`), use `approve`
   (`ErrKeyNotAllowed`).
6. The assertion (`webauthn.VerifyAssertion`, below) with the statement's challenge
   (`ErrAssertion` with pair `check`, or `ErrSignature`).
7. Factors (below) (`ErrFactor`).
8. State: `NonceUsed` (`ErrReplay`); counter (`ErrCounter`).
9. Return the `Approval`.

`trust` must be a manifest obtained from `OpenGenesis` or `Manifest.Next` (below); a nil manifest is
`ErrInvalidCall`.

## The assertion (`webauthn`)

Following W3C WebAuthn Level 3, §7.2 "Verifying an Authentication Assertion", the steps a relying
party runs after it has the response (steps that need the browser or a user account are the app's):

```go
type Assertion struct{ AuthenticatorData, ClientDataJSON, Signature []byte }
type Options struct {
	Challenge         []byte
	RPID              string
	Origins           []string // exact strings
	RequireUV         bool
}
type Result struct{ Flags Flags; SignCount uint32 }

func VerifyAssertion(a Assertion, pub *ecdsa.PublicKey, o Options) (Result, error)
```

- **Client data** (§5.8.1, §7.2): UTF-8, a leading BOM stripped, read by the strict reader (unknown
  members allowed, as §5.8.1 requires tolerance of new members; duplicates refused). `type` is
  `webauthn.get`; `challenge` equals base64url of `Options.Challenge` (compared on the decoded
  bytes, constant time); `origin` is exactly one of `Options.Origins` (§13.4.9: exact string match);
  `crossOrigin` absent or `false`, and `topOrigin` absent: approvals are not given inside a
  cross-origin iframe (**Open for the founder**, item 3, default refuse). At most 4 KiB.
- **Authenticator data** (§6.1): at least 37 bytes. `rpIdHash` equals SHA-256 of `RPID`. UP set. UV
  set when `RequireUV` (approvals always require it). AT clear (§6.1: "For assertion signatures, the
  AT flag MUST NOT be set"). BS set without BE refused (§7.2). Bytes after the 37 only when ED is
  set (the extension map is signed but not parsed: no CBOR; §7.2 lets a relying party ignore
  extension outputs); 37 bytes exactly when ED is clear. At most 1 KiB.
- **Signature** (§6.5.5, §7.2): ASN.1 DER `Ecdsa-Sig-Value` over `authenticatorData ||
  SHA-256(clientDataJSON)`, checked with `ecdsa.VerifyASN1` on P-256. At most 72 bytes.
- **Counter** (§6.1.1): returned, compared by the caller of `VerifyAssertion` (in `approvals`: step 8).
- RP ID: a lowercase DNS name (no scheme, port or path), configured per deployment: `mejia.example`
  for a self-hosted client, `g3deon.app` for ours. Never a constant in the code.

**Counter rule** (§6.1.1, §7.2): if the new count and the stored one are both 0, accept (the
authenticator does not count, e.g. a synced passkey). Otherwise the new count must be greater than
the stored one, else `ErrCounter`. A key with no stored count accepts any count. The spec leaves the
decision to the relying party; refusing is the default. **Open for the founder** (item 4).

**BE/BS.** Device-bound keys are not required (founder), so synced passkeys (BE set) are accepted;
the flags are returned for the caller's policy.

## Second factor (extension point)

The founder wants a second factor, without deciding where or which. The receipt's `factors` is a list
of `{"type":"<name>","proof":"<b64url>"}`, bound to the statement's challenge by whatever the factor
defines. The verifier gets:

```go
type Factor interface {
	Type() string
	Verify(challenge []byte, proof []byte, now time.Time) error
}
Config.Factors []Factor     // the verifiers available
Config.RequireFactors []string // types that must be present and pass
```

Default: none required. A factor present but unknown is refused; a required one absent is refused.
No factor is implemented in v1. **Open for the founder** (item 5).

## The manifest

The trusted keys of one deployment, as a signed, versioned document:

```json
{"body":"<b64url of the canonical body>",
 "signatures":[{"keyId":"k_a1","webauthn":{...}},{"keyId":"k_b2","webauthn":{...}}]}
```

Body (canonical JSON, the exact bytes are what is signed and they must already be canonical):

```json
{"deployment":"mejia-prod","keys":[
   {"alg":"ES256","id":"k_a1","publicKey":"<b64url, 65-byte uncompressed P-256 point>","status":"active","uses":["admin"]},
   {"alg":"ES256","id":"k_9f2c","publicKey":"...","status":"active","uses":["approve"]},
   {"alg":"ES256","id":"k_old","publicKey":"...","status":"revoked","uses":["approve"]}],
 "previous":"<b64url SHA-256 of the previous body, absent in version 1>",
 "type":"g3deon.approvals.manifest","version":2}
```

No person's name, no role: a key has an ID, a key, a status and uses. Uses are `approve` (may sign
approvals) and `admin` (may sign manifests); a key may have both. (The founder said "no roles"; uses
say what a key may sign, not who a person is. **Open for the founder**, item 6.)

Each signature is a WebAuthn assertion whose challenge is
`SHA-256("g3deon.approvals.v1.manifest\x00" || body)`, verified like an approval's (UV required, same
RP ID and origins), without the counter.

```go
// OpenGenesis trusts version 1, whose body digest the deployment pins in its configuration.
func (v *Verifier) OpenGenesis(manifest []byte) (*Manifest, error)
// Next accepts the manifest that follows cur.
func (m *Manifest) Next(v *Verifier, manifest []byte) (*Manifest, error)
func (m *Manifest) Version() uint64
func (m *Manifest) Digest() [32]byte
```

Rules (all `ErrManifest` with a `reason`):

- **Body:** at most 256 KiB; canonical (the bytes equal `jcs.Canonicalize` of themselves); `type`
  fixed; `deployment` = `Config.Deployment`; `version` an integer from 1 to 2^53-1; at most 1024
  keys; each `id` 1 to 128 bytes as the text rule; `alg` `ES256` (other values refused, so a later
  algorithm is a new value); `publicKey` a valid point on P-256 (`ecdsa.ParseUncompressedPublicKey`);
  `status` `active` or `revoked`; `uses` a non-empty subset of {`approve`, `admin`} without repeats;
  no two keys with the same ID or the same public key; at least 2 active `admin` keys
  (`Config.MinAdmins`, never below 2).
- **Genesis:** version 1, no `previous`, its body's SHA-256 equals `Config.GenesisDigest`, and it is
  signed by at least `Config.AdminSignatures` (default 2, never below 2) distinct active admin keys
  of its own.
- **Next:** version greater than the current one (anti-rollback; equal is refused too); `previous`
  equals the current body's digest; signed by at least `AdminSignatures` distinct keys that are
  active `admin` keys **in the current manifest** (keys added by this version cannot sign it); every
  key of the current manifest is still listed (removal is refused; a key leaves by becoming
  `revoked`); a listed key keeps its public key, `alg` and ID forever; `revoked` is terminal.
- **Signatures:** each one's `keyId` names a distinct key; at most 16 signatures; an invalid signature
  refuses the whole manifest (never skipped).
- Versions need not be consecutive (2 → 5 is accepted), but `previous` binds each manifest to exactly
  one predecessor, so a Host that missed a manifest cannot skip it: it must apply every manifest in
  order.

Host stores the manifests it accepted (or the latest one and the genesis digest) and calls `Next`
for each new one in order. The highest accepted version is its anti-rollback state.

## Config

```go
type Config struct {
	Deployment      string        `env:"APPROVALS_DEPLOYMENT"       yaml:"deployment"`
	RPID            string        `env:"APPROVALS_RP_ID"            yaml:"rpId"`
	Origins         []string      `env:"APPROVALS_ORIGINS"          yaml:"origins"`
	GenesisDigest   string        `env:"APPROVALS_GENESIS_DIGEST"   yaml:"genesisDigest"` // b64url SHA-256
	MaxTTL          time.Duration `env:"APPROVALS_MAX_TTL"          yaml:"maxTTL"          default:"5m"`
	ClockSkew       time.Duration `env:"APPROVALS_CLOCK_SKEW"       yaml:"clockSkew"       default:"30s"`
	AdminSignatures int           `env:"APPROVALS_ADMIN_SIGNATURES" yaml:"adminSignatures" default:"2"`
	MinAdmins       int           `env:"APPROVALS_MIN_ADMINS"       yaml:"minAdmins"       default:"2"`
	Numbers         string        `env:"APPROVALS_NUMBERS"          yaml:"numbers"         default:"integers"`
	Factors         []Factor      `env:"-" yaml:"-"`
	RequireFactors  []string      `env:"APPROVALS_REQUIRE_FACTORS"  yaml:"requireFactors"`
}
```

`NewVerifier` refuses (`ErrInvalidConfig`, pairs `setting`, `reason`; never the value): an empty
`Deployment`, `RPID` or `GenesisDigest`; an RP ID that is not a lowercase DNS name; an empty origin
list or an origin that is not `https://<host>[:port]` (no path, no trailing slash); `MaxTTL` 0 is the
default, above 15 minutes refused; `ClockSkew` above 2 minutes refused; `AdminSignatures` or
`MinAdmins` below 2; `AdminSignatures` above `MinAdmins` (a manifest could not be signed); unknown
`Numbers`; a required factor with no verifier. Plain `http://` origins are refused, `localhost`
included (**Open for the founder**, item 7: whether development may use `http://localhost`).

## Faults (module 918)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91801` | `ErrMalformed` | `InvalidArgument` | The approval receipt is malformed | `part` (`receipt`, `statement`, `webauthn`, `factors`), `reason` |
| `91802` | `ErrUnsupportedSuite` | `InvalidArgument` | The approval suite is not supported | |
| `91803` | `ErrMismatch` | `PermissionDenied` | The approval is for another action | `field` (`deployment`, `proposal`, `capability`, `jobVersion`, `args`, `evidence`) |
| `91804` | `ErrExpired` | `PermissionDenied` | The approval has expired | |
| `91805` | `ErrNotYetValid` | `PermissionDenied` | The approval is not valid yet | |
| `91806` | `ErrTTLTooLong` | `PermissionDenied` | The approval's lifetime is too long | `maxTTL` |
| `91807` | `ErrUnknownKey` | `PermissionDenied` | The approval key is not trusted | `keyId` |
| `91808` | `ErrKeyRevoked` | `PermissionDenied` | The approval key is revoked | `keyId` |
| `91809` | `ErrKeyNotAllowed` | `PermissionDenied` | The key may not sign this | `keyId`, `use` |
| `91810` | `ErrAssertion` | `PermissionDenied` | The passkey assertion is invalid | `check` (`type`, `challenge`, `origin`, `crossOrigin`, `topOrigin`, `rpIdHash`, `userPresent`, `userVerified`, `attestedData`, `backupState`, `extensions`, `clientData`, `authenticatorData`) |
| `91811` | `ErrSignature` | `PermissionDenied` | The approval signature is invalid | `keyId` |
| `91812` | `ErrReplay` | `PermissionDenied` | The approval was already used | |
| `91813` | `ErrCounter` | `PermissionDenied` | The passkey's signature counter did not increase | `keyId` |
| `91814` | `ErrFactor` | `PermissionDenied` | A second factor is missing or invalid | `factor`, `reason` |
| `91815` | `ErrManifest` | `PermissionDenied` | The key manifest is invalid | `reason`, `version` (when read) |
| `91816` | `ErrInvalidConfig` | `InvalidArgument` | Invalid approvals setting | `setting`, `reason` |
| `91817` | `ErrInvalidCall` | `Internal` | Invalid call to approvals | `argument` |
| `91818` | `ErrInvalidArgs` | `InvalidArgument` | The action's arguments are not canonical JSON input | `reason` |

`webauthn` returns `ErrAssertion` and `ErrSignature`; `jcs` returns `ErrMalformed` with
`part`=`json`. No pair holds a signature, a key, a challenge, a nonce, arguments, evidence or a
setting's value. A key ID is named (it is an identifier the manifest publishes).

## Tests

Under `tests/units/approvals` (packages `jcs`, `webauthn`, `approvals`), standard `testing`, `-race`.
Keys are generated in the tests (`ecdsa.GenerateKey` from a seeded reader is not stable across Go
versions, so tests generate fresh keys and sign; the fixed vectors below are the only fixed keys).
A test helper in the units module (not the package: the package never signs) builds authenticator
data, client data and the signature, like an authenticator would.

**Known vectors:**
- RFC 8785: §3.2.2's example, §3.2.3's sorting example, and every line of Appendix B (number
  serialization), copied from the RFC text into the test with its section.
- WebAuthn L3 §16.2 (ES256, no attestation): the authentication's `authenticatorData`,
  `clientDataJSON` and `signature` verify with the public key from the registration's
  `attestationObject` (x, y copied as hex), challenge and RP ID `example.org`, origin
  `https://example.org`, `RequireUV=false` (its flags are `0x19`: UP, BE, BS, no UV); with
  `RequireUV=true` it fails with `check=userVerified`. §16.4 (`crossOrigin: true`) fails with
  `check=crossOrigin`, §16.5 (`topOrigin`) with `check=topOrigin`.
- One approval vector generated once and committed (statement, challenge hex), so a change to the
  statement encoding or the domain tag breaks a test.

**Negative cases** (each its own test, each asserting the fault code and pair): replay (nonce used);
receipt for another proposal; arguments changed (one byte, one key reordered must still pass, a
number `1.0` vs `1` under the default policy refused); evidence changed; job version changed;
deployment changed; expired; not yet valid; TTL above the maximum; origin not listed; RP ID
different; UP off; UV off; AT set; BS without BE; trailing bytes without ED; counter equal and lower
(both-zero accepted); manifest version equal and lower; manifest `previous` wrong; manifest signed by
one admin; by a key added in that same version; by a revoked admin; by an `approve`-only key; key
revoked; revoked key reactivated; key's public key changed; key removed; duplicate key ID; duplicate
public key; fewer than 2 active admins; non-canonical body; genesis digest wrong; unknown suite; and
**Host's credential alone**: (a) a well-formed WebAuthn envelope signed by a key not in the manifest
(`ErrUnknownKey`), (b) by a key listed with use `admin` only (`ErrKeyNotAllowed`), (c) a plain ECDSA
signature over the challenge with no authenticator data (`ErrMalformed`), (d) a forged envelope with
UV set by Host's key listed under an approver's ID (`ErrSignature`).

**Fuzzing:** `FuzzReader` (strict reader: never panics; accepted documents round-trip through
`Canonicalize` to a fixed point), `FuzzCanonicalize`, `FuzzParseReceipt`, `FuzzClientData`,
`FuzzAuthenticatorData`, `FuzzManifest`, `FuzzVerify` (random bytes as the receipt never approve).
Seeds in `testdata/fuzz` so `just check` runs them; each target is also run with `-fuzz` for at least
2 minutes before the review, and the durations recorded in the handoff.

**Blind tests:** after the build, per `CLAUDE.md`: an Opus agent with only `go doc -all`,
`docs/ERRORS.md` and `docs/CONVENTIONS.md` writes `blind_test.go`.

## Benchmarks

`tests/bench/approvals`: `Verify` of a valid receipt (expected: dominated by one P-256 verification,
tens of µs), `Canonicalize` of 1 KiB of arguments, `Manifest.Next` with 2 signatures and 50 keys.

## Security review (for Enmanuel, before the pilot)

1. The statement binds every field of the action; nothing the executor uses is outside it.
2. `ArgsHash` and `EvidenceHash` are computed by the verifier from what will be executed, never read
   from the receipt.
3. Domain separation: approval and manifest challenges cannot collide (prefix and `type`).
4. The strict reader: duplicates, case, UTF-8, surrogates, depth, size, numbers. Compare with
   RFC 8785 and RFC 7493.
5. `Canonicalize` against RFC 8785's appendices; issuer and verifier share the code.
6. WebAuthn §7.2 steps: each one implemented or justified as the app's (list in `webauthn/doc.go`).
7. Origins exact, RP ID per deployment, both from configuration.
8. UV required always; UP required; AT clear; ED handling.
9. `ecdsa.VerifyASN1` on P-256 only; the point is checked on the curve when the manifest is read.
10. Replay: the nonce set and counters are the caller's; Atta and Host record before acting.
11. The manifest: genesis pinned by digest; chain by `previous`; signers from the previous version;
    ≥2 distinct admin keys; removal, reactivation and key change refused.
12. Login-challenge confusion (risk 1) and stale manifests (risk 2): accepted or mitigated.
13. Faults and logs carry no secret, key, challenge, signature, argument or evidence.
14. Fuzzing durations and findings.
15. Time: the verifier's clock, its own maximum TTL, the skew bound.

## Open for the founder

1. Login-challenge confusion: accepted risk (default), or a separate RP ID / credentials for approvals.
2. Numbers in arguments: integers within ±(2^53-1) only (default), or anything RFC 8785 accepts.
3. Approvals inside a cross-origin iframe (`crossOrigin`, `topOrigin`): refused (default).
4. Signature counter that does not increase: refused (default), or reported only.
5. The second factor: where and which; v1 has the extension point and requires none.
6. "No roles": keys carry uses (`approve`, `admin`), not roles; whether admins may also approve.
7. `http://localhost` origins for development: refused (default).
8. The raw key format: a 65-byte uncompressed point (default), or also SPKI DER.
9. Manifest signatures: 2 admin signatures by default (`AdminSignatures`), configurable upward.
10. Maximum TTL: 5 minutes by default, at most 15; clock skew 30 seconds, at most 2 minutes.
11. Module number 918.
