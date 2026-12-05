// Package approvals verifies that a person approved an action: a WebAuthn assertion (ES256, a
// passkey) over the SHA-256 of a canonical statement that names this deployment, this Host, this
// proposal, this capability, these exact arguments, this evidence and this job version, within a
// short lifetime. It also verifies the signed, versioned manifest that says which keys are trusted.
// Atta, which issues the statement, and Host, which executes, both call it; it has no state, does
// no I/O and signs nothing: the person's passkey signs, in the app's WebAuthn ceremony.
//
// WARNING: this is hand-written cryptographic protocol code. It uses only the standard library's
// primitives (crypto/ecdsa, crypto/sha256, crypto/subtle), but the protocol around them, what is
// signed, how it is encoded, what is checked and in what order, is ours, and that is where such
// code fails. It must be reviewed by a security reviewer against the checklist in the design
// (docs/superpowers/specs/2026-12-02-approvals-design.md, "Security review") before it protects
// anything, and any change to it after that review needs the same review again.
//
// # Layout
//
// Three packages in one module: package jcs is the strict JSON reader, the RFC 8785 canonical form
// (integers only) and the strict decoder an executor uses; package webauthn verifies one assertion;
// this package has the statement, the receipt, Verify, CheckCounter and the manifest.
//
// # The statement
//
// Statement.Bytes is the statement's canonical JSON and Statement.Challenge is
// SHA-256("g3deon.approvals.v1.approval\x00" || Bytes): deterministic and effect-free, so Atta
// issues it and Host rebuilds it from what it is about to execute. The members, in RFC 8785 order:
//
//	{"argsHash":"<b64url>","capability":"...","deployment":"...","evidenceHash":"<b64url>",
//	 "expiresAt":<unix seconds>,"host":"...","issuedAt":<unix seconds>,"jobVersion":"...",
//	 "nonce":"<b64url>","proposal":"...","suite":"webauthn-es256","type":"g3deon.approvals.approval"}
//
// A receipt is
//
//	{"statement":{...},"keyId":"k_9f2c",
//	 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"}}
//
// with every member but "factors" required and none unknown.
//
// A second factor (a one-time code sent by email or WhatsApp, say) is the calling system's: this
// package never sends a message, sees a code or defines a proof. What it gives is the place for
// one. A statement that requires second factors has the suite "webauthn-es256+factors" and a member
// "factors", a sorted array of 1 to 4 factor types without repeats (today only "otp"), between
// "expiresAt" and "host"; it is inside the challenge, so the passkey signs the requirement. Its
// receipt has a member "factors": one {"proof":"<b64url, 1 to 1024 bytes>","type":"otp"} per
// required type, in the statement's order. The proofs are not signed by the passkey; the caller's
// FactorCheck verifies each one, and must check that it is bound to the challenge it is given, to
// the factor's type and to the person who holds the signing key (FactorInput.KeyID): a proof that
// does not name the signer lets the holder of any one passkey pass the factor with a code sent to
// someone else. Because the proofs are not signed and Verify keeps no state, one assertion may
// arrive with any number of proofs and Check runs for each of them, so a proof must be
// unguessable: a MAC or a signature of at least 128 bits, made by the system that checked the code,
// over the challenge, the type and the key ID, and only after that system verified the code under
// its own limit of attempts per challenge (a few tries, then the code is void); never the code
// itself, and nothing derived from it without a secret. Compare it in constant time (hmac.Equal).
// See FactorCheck. A statement without "factors" has the suite "webauthn-es256" and the bytes it had
// before factors existed.
//
// # Domain tags
//
// Every digest has its own tag, ending in a NUL byte, so no digest made for one purpose is valid
// for another. The five tags, all of them:
//
//	g3deon.approvals.v1.args\x00           ArgsHash:       SHA-256(tag || canonical arguments)
//	g3deon.approvals.v1.evidence\x00       EvidenceHash:   SHA-256(tag || the evidence bytes)
//	g3deon.approvals.v1.approval\x00       the approval challenge: SHA-256(tag || Statement.Bytes)
//	g3deon.approvals.v1.manifest-body\x00  the body's digest, Manifest.Digest: SHA-256(tag || body)
//	g3deon.approvals.v1.manifest\x00       the manifest challenge: SHA-256(tag || body)
//
// Besides the tags, two strings are fixed: the statement's "type" is "g3deon.approvals.approval"
// and the manifest body's is "g3deon.approvals.manifest". The body in the last two lines is the
// exact bytes the envelope's "body" member decodes to, never a re-encoding of them.
//
// # Verify and what the caller records
//
// Verify returns an Approval or the first failure of its eleven checks (see Verify). Before acting,
// the caller must, atomically with each other and with the decision to act (one database
// transaction, or a set-if-absent on the nonce followed by the counter update): insert
// Approval.Nonce into its consumed-nonce set until Approval.NonceRetention, refusing as ErrReplay
// when it is already there, and run CheckCounter with its stored count for Approval.KeyID and store
// Approval.SignCount. Replay is keyed on the nonce, never on the signature bytes (ECDSA signatures
// are malleable). Atta and each Host keep their own set: the consumed-nonce set belongs to a Host
// ID, so every replica that answers to that Host ID shares it. The executor decodes the arguments it runs
// with jcs.Decode from Approval.Args, the canonical bytes Verify hashed, so verifier and executor
// read the same values.
//
// What each caller must also get right (pre-pilot audit): the nonce record outlives
// Approval.NonceRetention by a margin, or the caller refuses every receipt while its clock is
// behind the highest time it has seen; the counter update is a compare-and-set, and a counter that
// does not increase is refused with the caller serializing receipts per key (WebAuthn 6.1.1 names
// out-of-order processing); the nonce set-if-absent, the counter compare-and-set and the decision
// to act are one transaction; the caller decides what a failed execution does to a consumed nonce
// (the approval is spent, or it is released and the person approves again); Host and deployment IDs
// are unique per RP ID; the executor decodes Approval.Args with jcs.Decode; and now is the
// verifier's own clock, never a value from the request.
//
// Expected.Nonce, Expected.IssuedAt and Expected.ExpiresAt are Atta's binding, all set or all
// unset: Atta, which issued the challenge, sets all three so that a statement with its nonce and
// action but other times (a lifetime moved or stretched) is refused as ErrMismatch (WebAuthn
// 13.4.3: the challenge must match what was generated); Host leaves them unset. Any partial
// combination is ErrInvalidCall (argument want.Nonce, want.IssuedAt or want.ExpiresAt: the first
// unset one in that order), before the receipt is read, because a nonce bound without the times
// accepts a lifetime moved by days. Times are compared in whole seconds.
//
// Expected.Factors is how a caller declares the second factors it requires for the action, from its
// own policy for the capability, and how it checks each proof. The statement must require exactly
// those types (ErrMismatch, field factors): a caller that declares none never accepts a statement
// that requires one, and an issuer that leaves out a factor the caller requires is refused. Each
// Check runs last, only for an approval that passed every other check, and any error it returns is
// ErrFactor (pair "type"), without the error itself. Check must verify that the proof is bound to
// the challenge, the type and the person who holds the signing key (FactorInput.KeyID): the
// statement names no approver, so a proof that does not name the signer lets the holder of any one
// passkey pass the factor with a code sent to someone else.
//
// The proofs are not signed and Verify keeps no state, so the same assertion may arrive with any
// number of proofs, and Check runs for each of them. A proof must therefore be unguessable: a MAC
// or a signature of at least 128 bits, made by the system that checked the code, over the
// challenge, the type and the key ID, and only after that system verified the code under its own
// limit of attempts per challenge (a few tries, then the code is void). Never the code, and
// nothing derived from it without a secret: with a guessable proof, the holder of one stolen
// passkey signature finds the code through Verify inside the approval's lifetime. Compare in
// constant time (hmac.Equal). Check needs no effect when the proof is such a MAC; a Check that
// itself judges a guessable value must count attempts per challenge and void the code.
//
// Expected.Args must be acceptable JSON: empty (or blank) arguments are ErrInvalidArgs, before the
// receipt is read; an action with no arguments passes "{}". Expected.Evidence is the evidence
// itself, never a hash: Verify hashes it, so a hash copied from the receipt can never stand in for
// it. A nil Evidence is ErrInvalidCall, argument want.Evidence (the caller forgot it); an action
// with no evidence passes []byte{}. For the same reason Statement.Bytes refuses a zero ArgsHash or
// EvidenceHash (ErrInvalidCall, argument Statement.ArgsHash or Statement.EvidenceHash) and the
// receipt reader refuses one (ErrMalformed, part statement, reason "Zero hash"): no honest
// statement carries one.
//
// # The manifest
//
// OpenGenesis trusts version 1, whose body digest Config.GenesisDigest pins (set out of band by
// whoever installs Host, never by Atta); Manifest.Next accepts each later version, signed by at
// least the previous manifest's threshold (at least 2) of its active admin keys, with a strictly
// greater version that is at most 1000 above the previous one (a version at the ceiling, 2^53-1,
// would forbid every later revocation, so a jump is capped), "previous" naming the previous digest,
// no key removed, changed, reactivated or given other uses. A Manifest remembers the Verifier's
// deployment and genesis digest: Verify and Next refuse (ErrInvalidCall, argument trust or m) one
// opened under another. Host keeps every manifest it accepted and replays them from the genesis at
// start. Next keeps no state: the caller stores its chain and its highest version, and never calls
// Next twice on one predecessor with different successors (both would be accepted). The genesis is
// checked against the pin on its raw body bytes before anything in it is read; Next verifies every
// signature, and that the threshold is met, before it reads the body, so a refusal for a signature
// names no "version" (the body's version is not read yet). Every manifest signature, the genesis's
// and each Next's, is a WebAuthn assertion over the manifest challenge with user verification
// required, under Config's RPID and origins. A manifest signature's signature counter is not
// checked or returned, so a cloned administrator key is never noticed by its counter.
//
// Two risks the design states and the code cannot close. First, a manifest signature is checked
// with the same RP ID, origins and ceremony ("webauthn.get") as a login, so whoever issues login
// challenges for that RP ID can hand two administrators the manifest challenge as a "login" and
// hold a threshold-signed manifest that adds a key of its own with the use "approve": lasting
// control of a Host. A compromised Atta is that issuer, and the risk (the design's residual risk 1)
// covers manifests as it covers approvals; the defense is a dedicated RP ID for approvals and
// manifest signing, on an origin that never runs a login ceremony and that Atta does not serve, or
// at least administrator credentials that never log in. Second, Next checks the signatures against
// the active admin keys of the manifest it is called on, so an admin key revoked later can still
// sign a successor of any manifest in which it was active: a forged version 2 signed by two
// since-revoked administrators and adding a key of its own is refused at the real head and accepted
// by a verifier that replays from the genesis. Host therefore persists its head (version and
// digest), never calls Next on an older manifest, passes the head as trust, pins a head checkpoint
// out of band beside the genesis and refuses to run until its replayed chain reaches it, and keeps
// at least threshold + 1 active administrators.
//
// Manifest.Review checks an unsigned successor body against the head with the very body rules Next
// applies (they share one function, so they cannot drift) and returns a Change: the versions and
// thresholds, the active administrators before and after, the keys added (each with the SHA-256
// fingerprint of its 65-byte uncompressed public point, in lowercase hex) and revoked, the
// challenge each administrator's passkey must sign, which is the one Next verifies, and the body's
// digest; a refusal is the ErrManifest Next gives for that body (for any body an envelope can
// carry). ReviewGenesis does the same for an unsigned genesis body, every key in Added and the
// digest to pin as Config.GenesisDigest. The package never builds a manifest and never signs:
// Review is for the administrators' tool, which runs on a device and in code that Atta does not
// serve, shows the Change to each administrator on their own device against their own copy of the
// head, and signs only the Change.Challenge of the body that administrator reviewed, after each
// added key's fingerprint has been confirmed out of band with its holder (never through Atta),
// because a passkey's prompt shows only the RP ID and Next accepts every body that obeys the rules.
// Keep one administrator key per person, on separate accounts or hardware keys (the threshold
// counts keys, not people), at least threshold + 1 of them, and see the design's "Manifest signing
// and enrollment" for the genesis ceremony, where each administrator runs ReviewGenesis. "One key,
// one use" is a rule of one manifest chain: a credential is enrolled in one deployment's manifest,
// or deployments do not share an RP ID, because two deployments under one RP ID could otherwise
// list one credential as an approver in one and an administrator in the other.
//
// A manifest is an envelope, at most 512 KiB, whose body is base64url inside it, so the body is at
// most about 384 KiB (512 KiB x 3/4, less the signatures):
//
//	{"body":"<b64url of the body bytes>",
//	 "signatures":[{"keyId":"k_a1","webauthn":{"authenticatorData":"<b64url>",
//	                "clientDataJSON":"<b64url>","signature":"<b64url>"}}, ...]}
//
// with 1 to 16 signatures, at most one per key ID, each a keyId and a webauthn object of the
// receipt's shape and byte lengths. The body must be exactly the RFC 8785 canonical form of this
// document, so a document has one signed form; members and key members are written in sorted order:
//
//	{"deployment":"mejia-prod","issuedAt":1764613480,
//	 "keys":[{"alg":"ES256","id":"k_a1","publicKey":"<b64url of 65 bytes>","status":"active",
//	          "uses":["admin"]}, ...],
//	 "previous":"<b64url of 32 bytes>","threshold":2,"type":"g3deon.approvals.manifest","version":1}
//
// "deployment" is Config.Deployment. "version" is an integer of at least 1.
//
// "issuedAt" is when the administrators' tool built the body, integer Unix seconds from 0 to
// 2^53-1, required in every version ("Missing member" when absent, like every member of a body;
// "Invalid issue time" when it is not an integer or is negative; a number above 2^53-1 or a float
// is refused by the strict reader as "Malformed body"). It is the administrators' word, signed with
// the rest, and only Verify reads it: Verify refuses every receipt with ErrManifestStale once the
// manifest passed as trust is Config.MaxManifestAge old ("Too old", 30 days by default), or when
// its issuedAt is more than ClockSkew ahead of now ("Issued in the future"). OpenGenesis, Next,
// Review and ReviewGenesis never look at a clock, so a Host replays a chain of any age from the
// genesis; only the head's age counts. Issue times may go back from one version to the next (the
// package does not refuse it; such a head is only staler), and a successor that changes nothing but
// its version, previous and issuedAt is legal: it is how administrators keep an unchanged
// deployment trusted. They publish one at least once per MaxManifestAge; Host calls
// Verifier.CheckFresh at start, after each Next and on a timer, and alerts before the head goes
// stale, with a lead of min(7 days, Verifier.MaxManifestAge() / 4): the accessor gives the
// effective setting, which Config.MaxManifestAge does not when it was left at 0. Within the window,
// a withheld or rolled-back head is still accepted: the age bounds how long a revocation can be
// held back, it does not deliver it.
//
// "previous" is the previous manifest's Digest: absent in version 1 (a genesis with one is refused)
// and required after it. Each key has "alg" "ES256" (the only one); "id" under the text rule;
// "publicKey", an uncompressed P-256 point (0x04, X, Y: 65 bytes, base64url without padding);
// "status" "active" or "revoked"; "uses", an array of exactly one of "approve" (may sign approvals)
// and "admin" (may sign manifests): a key that lists both is refused ("Approve and admin"), revoked
// or not, so a passkey used for approvals can never sign a manifest and an administrator's passkey
// can never approve. A key's uses are fixed for its life: a successor that changes the uses of a
// key it lists, active or revoked, is refused ("Uses changed"), so a promotion is a new key whose
// fingerprint its holder confirms out of band. Key IDs and public keys are each unique. "threshold"
// is an integer from 2 up to the number of active admin keys and at most 16 (a manifest holds at
// most 16 signatures, so a higher threshold could never be met).
//
// A refusal is ErrManifest whose "reason" pair is one of: "Too long", "Malformed JSON", "Not an
// object", "Missing member", "Unknown member", "Invalid signatures", "Invalid signature encoding",
// "Duplicate signer", "Invalid body encoding", "Malformed body", "Body not canonical", "Wrong
// type", "Wrong deployment", "Invalid version", "Invalid issue time", "Invalid threshold",
// "Threshold above admins", "Invalid keys", "Invalid key ID", "Duplicate key ID", "Invalid
// algorithm", "Invalid public key", "Duplicate public key", "Invalid status", "Invalid uses",
// "Approve and admin", "Invalid previous", "Not genesis", "Previous not allowed", "Genesis digest
// mismatch", "Version not greater", "Version jump too large", "Previous mismatch", "Key removed",
// "Key changed", "Uses changed", "Key reactivated", "Signer not admin", "Invalid signature" and
// "Below threshold"; the "version" pair is added once the body's version has been read (never for
// the envelope's reasons, "Genesis digest mismatch", or a refusal of Next's signatures).
//
// # Limits
//
// Receipt: at most 16 KiB (16384 bytes) of JSON. Manifest: the envelope at most 512 KiB (524288
// bytes) and, because the body is base64url inside it, the body at most about 384 KiB (393216
// bytes, less the signatures); 1 to 1024 keys, 1 to 16 signatures, a threshold from 2 to 16, and a
// version at most 1000 above the previous one. A manifest envelope is parsed before any signature
// is checked, which for a 512 KiB document of one value per two bytes allocates 103 MiB in all
// (about 200 times its size) and peaks at 62 to 70 MiB of heap (measured by tests/bench/approvals,
// TestEnvelopeMemory), so a caller that receives manifests from the network bounds their size and
// how many it handles at once. Arguments given to ArgsHash: at most 256 KiB (262144 bytes). Verify
// canonicalizes and hashes Expected.Args before it reads the receipt, so a receipt of two bytes
// costs about 52 MiB of allocation and about 26 ms per call for 256 KiB of arguments (measured on
// one machine, dense arguments of integers): a caller that answers senders it does not know bounds
// the concurrent Verify calls and, where it can, the size of its own arguments. JSON
// nests at most 32 containers deep. Statement factors: 1 to 4 types; a receipt's factor proof 1 to
// 1024 bytes.
//
// Text (deployment, host, proposal, capability, jobVersion, suite, key IDs): 1 to 128 bytes, each
// byte ASCII 0x21 to 0x7E (so no space or control) except the quote and the backslash. Byte fields
// are base64url without padding in its one canonical spelling: a text that is not the canonical
// spelling of some bytes (padding, "+" or "/", stray trailing bits, a line break) is "Invalid
// base64url" whatever its length, and only a canonical text of the wrong size is "Wrong length".
// Lengths in bytes: argsHash and evidenceHash 32; nonce 16 to 64; authenticatorData 37 to 1024;
// clientDataJSON 1 to 4096; signature 8 to 72 (a DER ECDSA signature); a manifest's publicKey 65;
// its "previous" 32; Config.GenesisDigest 32 (43 characters). issuedAt and expiresAt are whole Unix
// seconds from 0 to 2^53-1 (9007199254740991), with expiresAt after issuedAt; the lifetime is at
// most Config.MaxTTL.
//
// Config: RPID and the host of an origin are lowercase DNS names of at most 253 bytes, each label 1
// to 63 bytes of a to z, 0 to 9 and hyphen, not starting or ending with a hyphen, with no scheme,
// port, path or trailing dot, and a last label that is not all digits (an IP address is not
// accepted); and at least two labels: a name of one label ("com", "localhost") is "Single label",
// since it is a public suffix or a local name and a passkey scoped to it is shared by every site
// under it. MaxTTL 0 takes 5 minutes, may be at most 15 minutes and, when set, at least 10 seconds
// ("Below the minimum": no person can read a statement and touch a passkey sooner); ClockSkew 0
// takes 30 seconds and may be at most 2 minutes; MaxManifestAge 0 takes 30 days and may be from 1
// day to 90 days; 1 to 16 origins. An origin is "https://" and a lowercase DNS host with an
// optional port of ASCII digits from 1 to 65535 (not 443, not with a leading zero), or an Android
// origin "android:apk-key-hash:" followed by exactly 43 base64url characters (a 32-byte hash). An
// https origin's host must be the RP ID or end in "." plus the RP ID, else "Invalid origin";
// Android origins are exempt, and related origins (WebAuthn 5.11) are not supported.
//
// # Faults
//
// Every failure is a fault of module 919, and none carries a signature, a public key, a challenge,
// a nonce, arguments, evidence or the value of a setting; a key ID is named only when the manifest
// lists it (the key ID of a receipt for an unknown key is the sender's text and stays out). The
// codes, with the pairs each carries:
//
//	91901 ErrMalformed        InvalidArgument    The approval receipt is malformed   part, reason
//	91902 ErrUnsupportedSuite InvalidArgument    The approval suite is not supported
//	91903 ErrMismatch         PermissionDenied   The approval is for another action  field
//	91904 ErrExpired          PermissionDenied   The approval has expired
//	91905 ErrNotYetValid      PermissionDenied   The approval is not valid yet
//	91906 ErrTTLTooLong       PermissionDenied   The approval's lifetime is too long
//	91907 ErrUnknownKey       PermissionDenied   The approval key is not trusted
//	91908 ErrKeyRevoked       PermissionDenied   The approval key is revoked         keyId
//	91909 ErrKeyNotAllowed    PermissionDenied   The key may not sign this           keyId, use
//	91910 ErrAssertion        PermissionDenied   The passkey assertion is invalid    check
//	91911 ErrSignature        PermissionDenied   The approval signature is invalid   keyId
//	91912 ErrReplay           PermissionDenied   The approval was already used
//	91913 ErrCounter          PermissionDenied   The passkey's signature counter did not increase
//	91914 ErrManifest         PermissionDenied   The key manifest is invalid         reason, version
//	91915 ErrInvalidConfig    InvalidArgument    Invalid approvals setting           setting, reason
//	91916 ErrInvalidCall      Internal           Invalid call to approvals           argument, reason
//	91917 ErrInvalidArgs      InvalidArgument    The action's arguments are not acceptable JSON
//	                                             pair: reason
//	91918 ErrManifestStale    FailedPrecondition The trusted key manifest is too old or dated in
//	                                             the future (pairs: reason, version)
//	91919 ErrFactor           PermissionDenied   A second factor of the approval is not proven
//	                                             pair: type
//
// ErrReplay is never returned by this package: the caller's record of consumed nonces returns it,
// and it is defined here so every program uses one code. ErrTTLTooLong has no pair (the maximum is
// a setting). ErrSignature has "keyId" when Verify raises it (the key is one the manifest lists).
// The pairs' values are closed lists:
//
//   - ErrMalformed "part" is json, receipt, statement or webauthn, and "reason" one of: "Not an
//     object", "Missing member", "Unknown member", "Not a string", "Not an integer", "Invalid
//     text", "Invalid base64url", "Wrong length", "Wrong type", "Time out of range", "Lifetime not
//     positive", "Invalid key ID", "Zero hash", "Invalid factors", "Factors disagree" and "Suite
//     and factors disagree"; for part json, the strict reader's own (package jcs: "Too long", "Byte
//     order mark", "Syntax", "Invalid UTF-8", "Lone surrogate", "Control character",
//     "Noncharacter", "Duplicate name", "Case-colliding name", "Not an integer", "Number out of
//     range", "Too deep", "Trailing text");
//   - ErrMismatch "field" is deployment, host, proposal, capability, jobVersion, argsHash,
//     evidenceHash, factors, nonce, issuedAt or expiresAt (the last three only when the caller set
//     them in Expected);
//   - ErrAssertion "check" is clientData, type, challenge, origin, topOrigin, crossOrigin,
//     authenticatorData, rpIdHash, userPresent, userVerified, attestedData, backupState or
//     extensions (package webauthn);
//   - ErrManifestStale "reason" is "Too old" or "Issued in the future";
//   - ErrFactor "type" is the factor type, today otp;
//   - ErrManifest "reason" is the list in "The manifest" above;
//   - ErrInvalidConfig "setting" is a field of Config (Deployment, RPID, Origins, GenesisDigest,
//     MaxTTL, ClockSkew, MaxManifestAge) and "reason" one of "Required", "Invalid", "Not a
//     lowercase DNS name", "Single label", "Too many", "Invalid origin", "Negative", "Below the
//     minimum" or "Above the maximum";
//   - ErrInvalidArgs "reason" is the strict reader's own (as above), "Null" (null anywhere in the
//     arguments, from ArgsHash and jcs.CanonicalizeArgs as well as jcs.Decode) or, from jcs.Decode
//     alone, "Not decodable" (a member that matches no struct field) or "Name not exact" (a member
//     that matches a field only without regard to case);
//   - ErrInvalidCall "argument" names the argument, among them v, trust, now, m (also a Manifest no
//     Verifier opened, for Review), deployment (ReviewGenesis, a name NewVerifier would refuse), want.Host,
//     want.Proposal, want.Capability, want.JobVersion, want.Evidence, want.Nonce, want.IssuedAt,
//     want.ExpiresAt (a binding with some of the three set), want.Factors, Statement.<field>
//     (package approvals), v (jcs.Decode) and pub, Challenge, RPID, Origins (package webauthn);
//     jcs.Decode adds "reason": "Array target", "Map key not a string", "Map key decoder" (a key
//     type with its own UnmarshalText or UnmarshalJSON), "Inexact number target" (float32,
//     complex), "Promoted decoder" (a struct embedding a type with its own decoder), "String option
//     target" (a ",string" field), "Number target" (json.Number), "Tag name" (a json tag name that
//     is not a valid tag name), "Tag option" (an option other than omitempty and omitzero),
//     "Streaming decoder" (a type with an UnmarshalJSONFrom method, of any kind), "Unexported embed
//     tag" (an unexported embedded field whose tag has a name), "Unexported embed pointer" (an
//     unexported embedded pointer to a struct) or "Decoder panic" (a decoder panicked while
//     decoding; the panic is recovered and its text is not used). jcs.Decode reads the canonical
//     bytes of the document, so a json.RawMessage or a custom UnmarshalJSON receives those, not the
//     bytes as written.
//
// # Printing
//
// The types that hold an action's data do not print it. Approval, Expected, Receipt, FactorProof,
// FactorInput and Statement have a Format and a LogValue, on values (Verify returns an Approval by
// value, and a pointer prints the same). They print the key ID, deployment, host, proposal,
// capability and job version where they have them, the factor types and the lengths of the byte
// fields (arguments, evidence, nonce, proof, challenge, and a receipt's assertion), never the
// bytes: not the arguments, the evidence, the nonce, a proof, the challenge, the signature or the
// hashes. Every fmt verb gives the same text. A Receipt prints its factors too, each as its type and
// the length of its proof. What a method cannot reach stays with the caller, as in package
// permissions: fmt handles %p, %T and %w before it looks for a Formatter, so %p (or %w) on one of
// these prints its raw fields; fmt cannot call a method through an unexported field, so a struct
// that holds one in such a field and is printed whole shows what is inside; and a value nested in
// another value (a slice, a map, an exported field) and given to slog's JSON handler is written
// field by field, bytes in base64 included. Log the value itself, as an attribute of its own.
// webauthn.Assertion, which a Receipt holds, has no Format of its own: print the Receipt, not its
// WebAuthn field.
//
// # Usage
//
// Host opens the manifest it pinned, Atta issues a statement and its challenge, the person's
// passkey signs the challenge in the app, and Host verifies the receipt against what it is about to
// execute and records the nonce before acting. installation stands for Host's settings and genesis
// manifest and personApproves for the app's WebAuthn ceremony; both are in
// tests/units/approvals/example_test.go, which holds this example as a test.
//
//	// Host starts with the settings of its deployment and opens the genesis manifest it pinned.
//	cfg, genesis := installation()
//	verifier, err := approvals.NewVerifier(cfg)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	trust, err := verifier.OpenGenesis(genesis)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//
//	// Atta issues a statement for one exact action and its one-use challenge.
//	args := []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`)
//	evidence := []byte("the customer's request, as received")
//	argsHash, err := approvals.ArgsHash(args)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	issued := time.Unix(1764699880, 0)
//	stmt := approvals.Statement{
//		Suite:        approvals.SuiteWebAuthnES256,
//		Deployment:   "mejia-prod",
//		Host:       "host_01",
//		Proposal:   "p_123",
//		Capability: "crm.contacts.update",
//		ArgsHash:     argsHash,
//		EvidenceHash: approvals.EvidenceHash(evidence),
//		JobVersion: "7",
//		Nonce:        []byte("0123456789abcdef"), // 16 to 64 random bytes in practice
//		IssuedAt:     issued,
//		ExpiresAt:    issued.Add(2 * time.Minute),
//	}
//	challenge, err := stmt.Challenge()
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println("challenge bytes:", len(challenge))
//
//	// The person approves with a passkey: the app runs the ceremony over the challenge.
//	receipt := personApproves(stmt, challenge)
//
//	// Host verifies the receipt against what it is about to execute, never against its own claims.
//	approval, err := verifier.Verify(receipt, approvals.Expected{
//		Host:       "host_01",
//		Proposal:   "p_123",
//		Capability: "crm.contacts.update",
//		Args:       args,
//		Evidence:   evidence,
//		JobVersion: "7",
//	}, trust, issued.Add(10*time.Second))
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println("approved by", approval.KeyID)
//
//	// Before acting, Host records the nonce and the counter, atomically with the decision to act (two
//	// maps stand for the database transaction), and refuses a nonce it has already seen and a count
//	// that does not grow. The counter is compared with the count stored for the key, and the new
//	// count is stored beside the nonce: with nothing stored, CheckCounter accepts every count.
//	used := map[string]time.Time{}
//	counts := map[string]uint32{}
//	record := func(a approvals.Approval) error {
//		if _, seen := used[string(a.Nonce)]; seen {
//			return fault.New(approvals.ErrReplay)
//		}
//		stored, known := counts[a.KeyID]
//		if err := approvals.CheckCounter(stored, known, a.SignCount); err != nil {
//			return err
//		}
//		used[string(a.Nonce)] = a.NonceRetention
//		counts[a.KeyID] = a.SignCount
//		return nil
//	}
//	fmt.Println("first use:", record(approval))
//	fmt.Println("second use:", record(approval))
//
//	// A receipt for other arguments is refused.
//	_, err = verifier.Verify(receipt, approvals.Expected{
//		Host:       "host_01",
//		Proposal:   "p_123",
//		Capability: "crm.contacts.update",
//		Args:       []byte(`{"contactId":"c_42","patch":{"name":"Eve"}}`),
//		Evidence:   evidence,
//		JobVersion: "7",
//	}, trust, issued.Add(10*time.Second))
//	fmt.Println(err)
//	// Output:
//	// challenge bytes: 32
//	// approved by k_p1
//	// first use: <nil>
//	// second use: 91912 The approval was already used
//	// 91903 The approval is for another action field=argsHash
package approvals
