package approvals

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"slices"
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

const (
	maxManifest    = 512 << 10
	maxManifestKey = 1024
	maxSignatures  = 16
	minThreshold   = 2
	maxVersionStep = 1000

	manifestType  = "g3deon.approvals.manifest"
	algES256      = "ES256"
	useApprove    = "approve"
	useAdmin      = "admin"
	statusActive  = "active"
	statusRevoked = "revoked"
)

// The "reason" values of ErrManifest, the closed list, declared here and documented in doc.go. The
// pair "version" is added once the body's version has been read.
const (
	mReasonTooLong            = "Too long"
	mReasonMalformedJSON      = "Malformed JSON"
	mReasonNotObject          = "Not an object"
	mReasonMissing            = "Missing member"
	mReasonUnknown            = "Unknown member"
	mReasonSignatures         = "Invalid signatures"
	mReasonSignerEncoding     = "Invalid signature encoding"
	mReasonDuplicateSigner    = "Duplicate signer"
	mReasonBodyEncoding       = "Invalid body encoding"
	mReasonMalformedBody      = "Malformed body"
	mReasonNotCanonical       = "Body not canonical"
	mReasonWrongType          = "Wrong type"
	mReasonWrongDeployment    = "Wrong deployment"
	mReasonVersion            = "Invalid version"
	mReasonIssueTime          = "Invalid issue time"
	mReasonThreshold          = "Invalid threshold"
	mReasonThresholdAdmins    = "Threshold above admins"
	mReasonKeys               = "Invalid keys"
	mReasonKeyID              = "Invalid key ID"
	mReasonDuplicateKeyID     = "Duplicate key ID"
	mReasonAlgorithm          = "Invalid algorithm"
	mReasonPublicKey          = "Invalid public key"
	mReasonDuplicatePubKey    = "Duplicate public key"
	mReasonStatus             = "Invalid status"
	mReasonUses               = "Invalid uses"
	mReasonApproveAdmin       = "Approve and admin"
	mReasonPrevious           = "Invalid previous"
	mReasonNotGenesis         = "Not genesis"
	mReasonPreviousNotAllowed = "Previous not allowed"
	mReasonGenesisDigest      = "Genesis digest mismatch"
	mReasonVersionNotGreater  = "Version not greater"
	mReasonVersionJump        = "Version jump too large"
	mReasonPreviousMismatch   = "Previous mismatch"
	mReasonKeyRemoved         = "Key removed"
	mReasonKeyChanged         = "Key changed"
	mReasonUsesChanged        = "Uses changed"
	mReasonKeyReactivated     = "Key reactivated"
	mReasonSignerNotAdmin     = "Signer not admin"
	mReasonSignatureInvalid   = "Invalid signature"
	mReasonBelowThreshold     = "Below threshold"
)

// manifestKey is one listed key.
type manifestKey struct {
	id      string
	pub     *ecdsa.PublicKey
	raw     [65]byte
	revoked bool
	admin   bool
	approve bool
}

// Manifest is a trusted, versioned list of keys. Only OpenGenesis and Next make one, so every
// Manifest in memory has passed the rules of the design; it is immutable. It remembers the
// deployment and the genesis digest of the Verifier that opened it, and only that Verifier (or one
// of the same Config) accepts it as trust, or as the head Next extends.
type Manifest struct {
	deployment string
	genesis    [32]byte
	version    uint64
	digest     [32]byte
	issuedAt   time.Time
	threshold  int
	keys       []manifestKey
}

// Version is the manifest's version, 1 for the genesis.
func (m *Manifest) Version() uint64 { return m.version }

// IssuedAt is the time the manifest's body says it was issued (its "issuedAt", whole seconds, UTC):
// the administrators' word, signed with the rest of the body. Only Verify and Verifier.CheckFresh
// judge it, against a clock.
func (m *Manifest) IssuedAt() time.Time { return m.issuedAt }

// Digest is SHA-256("g3deon.approvals.v1.manifest-body\x00" || body): what the next manifest's
// "previous" names and what Config.GenesisDigest pins for version 1.
func (m *Manifest) Digest() [32]byte { return m.digest }

func (m *Manifest) key(id string) (manifestKey, bool) {
	for _, k := range m.keys {
		if k.id == id {
			return k, true
		}
	}
	return manifestKey{}, false
}

// envelope is a manifest's outer document: the exact body bytes, which are what is signed, and the
// signatures over them. Nothing in the body has been read yet.
type envelope struct {
	body    []byte
	signers []signer
}

type signer struct {
	keyID     string
	assertion webauthn.Assertion
}

func manifestFault(reason string, version uint64) error {
	if version == 0 {
		return fault.New(ErrManifest, "reason", reason)
	}
	return fault.New(ErrManifest, "reason", reason, "version", version)
}

// bodyDigest is what the next manifest's "previous" names and what the genesis pin holds.
func bodyDigest(body []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(tagManifestBody))
	h.Write(body)
	return [32]byte(h.Sum(nil))
}

// bodyChallenge is what each administrator's passkey signs.
func bodyChallenge(body []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(tagManifest))
	h.Write(body)
	return [32]byte(h.Sum(nil))
}

// OpenGenesis trusts version 1, whose body digest the deployment pins (Config.GenesisDigest, set
// out of band at installation, never by Atta). The pin is checked on the body's raw bytes before
// anything in the body is parsed, so only the pinned document is ever read. It takes no clock and
// never judges the body's issuedAt against one: a chain of any age replays, and Verify judges the
// head's age.
//
// Cost: the envelope (at most 512 KiB, so a body of about 384 KiB, which travels as base64 inside
// it) is parsed by the strict reader before any signature is checked. Measured on a 512 KiB
// document of one value per two bytes ([1,1,...]), that allocates 103 MiB in all (about 200 times
// its size) and peaks at 62 to 70 MiB of heap (about 120 to 140 times; [[],[],...] and [{},{},...]
// 65 MiB in all and 33 to 49 MiB at the peak): tests/bench/approvals, TestEnvelopeMemory, Go 1.26,
// GOGC default. A caller that receives manifests from the network bounds their size below that
// limit and the number it handles at once. The genesis is its own signing set: at least its
// threshold of its own active admin keys sign it, with user verification, and the pin makes that
// trustworthy. A refusal is ErrManifest with a "reason" from the closed list in doc.go.
func (v *Verifier) OpenGenesis(manifest []byte) (*Manifest, error) {
	if v == nil {
		return nil, fault.New(ErrInvalidCall, "argument", "v")
	}
	env, err := readEnvelope(manifest)
	if err != nil {
		return nil, err
	}
	// The version is the sender's claim until the pin vouches for the bytes: it is not named here.
	if bodyDigest(env.body) != v.genesis {
		return nil, manifestFault(mReasonGenesisDigest, 0)
	}
	m, previous, err := readBody(v.deployment, v.genesis, env.body)
	if err != nil {
		return nil, err
	}
	if m.version != 1 {
		return nil, manifestFault(mReasonNotGenesis, m.version)
	}
	if previous != nil {
		return nil, manifestFault(mReasonPreviousNotAllowed, m.version)
	}
	if err := v.checkSigners(env, m, m.version); err != nil {
		return nil, err
	}
	return m, nil
}

// Next accepts the manifest that follows m. Host keeps every manifest it accepted and, at start,
// replays them from the genesis with OpenGenesis and Next; it never reopens a stored manifest
// alone. Every signature must be a WebAuthn assertion over the body's raw bytes (the manifest
// challenge) with user verification, and at least m's threshold of m's active admin keys must have
// signed, before the body is parsed: a sender with no admin key cannot make the verifier parse a
// large body, and those refusals name no version, which is not read yet. Then the version must be
// greater than m's (equal or lower is refused: anti-rollback) and at most 1000 above it ("Version
// jump too large"): a version at the reader's ceiling (2^53-1) would leave no greater one, so no
// later manifest could ever revoke a key, and the manifest would be locked for good. "previous"
// must be m's digest, every key of m must still be listed with its ID, algorithm and public key,
// and a revoked key must stay revoked.
//
// Next takes no clock and never judges the body's issuedAt against one: a chain of any age replays.
// Verify judges the head's age.
//
// Every rule about the body (everything but the signatures) is the one function Review runs too, so
// what an administrator's tool reviews before anyone signs is exactly what Next will judge.
//
// Next keeps no state. The caller stores the chain it accepted and the highest version, and never
// calls Next twice on the same predecessor with different successors: both would be accepted (each
// is a valid successor of m), and only the caller's record of the head says which one it took. A
// verifier that sees two manifests of one version with different digests must stop and alert.
//
// The signers are m's own active admin keys, so a key revoked in a later manifest can still sign a
// successor of any manifest in which it was active: with the real version 2 revoking k_a2 and k_a3,
// a forged version 2 signed by those two and adding a key of its own is refused by Next on the real
// head (it is not greater) and accepted by Next on the genesis. It is not only a colluding
// threshold that can fork the chain. What closes it is the caller's record: persist the head
// (version and digest), never call Next on an older manifest, pass the head as trust to Verify, pin
// a head checkpoint out of band beside the genesis and refuse to run until the replayed chain
// reaches it, and keep at least threshold + 1 active admins so a threshold of live keys is never
// one lost passkey away.
//
// Cost: as OpenGenesis, the envelope (at most 512 KiB) is parsed before any signature is checked,
// which allocates up to about 200 times its size (103 MiB) and peaks at up to about 140 times (70
// MiB of heap), so a caller that receives manifests from the network bounds their size and the
// number it handles at once.
//
// m must come from a Verifier of the same Config as v (the same deployment and the same genesis
// digest): m remembers the genesis of the verifier that opened it, and another one is
// ErrInvalidCall with argument "m".
func (m *Manifest) Next(v *Verifier, manifest []byte) (*Manifest, error) {
	if m == nil {
		return nil, fault.New(ErrInvalidCall, "argument", "m")
	}
	if v == nil || v.deployment != m.deployment {
		return nil, fault.New(ErrInvalidCall, "argument", "v")
	}
	if v.genesis != m.genesis {
		return nil, fault.New(ErrInvalidCall, "argument", "m")
	}
	env, err := readEnvelope(manifest)
	if err != nil {
		return nil, err
	}
	if err := v.checkSigners(env, m, 0); err != nil {
		return nil, err
	}
	return m.successor(env.body)
}

// successor applies every rule a body must meet to follow m, signatures aside: it is the one place
// those rules live, shared by Next (which has checked the signatures before it reads the body) and
// Review (which checks none), so the two can never disagree about a body. It returns the manifest
// the body describes.
func (m *Manifest) successor(body []byte) (*Manifest, error) {
	next, previous, err := readBody(m.deployment, m.genesis, body)
	if err != nil {
		return nil, err
	}
	ver := next.version
	if ver <= m.version {
		return nil, manifestFault(mReasonVersionNotGreater, ver)
	}
	if ver-m.version > maxVersionStep {
		return nil, manifestFault(mReasonVersionJump, ver)
	}
	if previous == nil || *previous != m.digest {
		return nil, manifestFault(mReasonPreviousMismatch, ver)
	}
	for _, old := range m.keys {
		cur, ok := next.key(old.id)
		switch {
		case !ok:
			return nil, manifestFault(mReasonKeyRemoved, ver)
		case cur.raw != old.raw:
			return nil, manifestFault(mReasonKeyChanged, ver)
		case cur.admin != old.admin || cur.approve != old.approve:
			// A key's use is fixed for its life, revoked or not: a promotion is a new key. Otherwise one
			// credential would approve on a Host whose head is older while it signs manifests on the
			// newer one, or keep signing forks of an older head after being demoted.
			return nil, manifestFault(mReasonUsesChanged, ver)
		case old.revoked && !cur.revoked:
			return nil, manifestFault(mReasonKeyReactivated, ver)
		}
	}
	return next, nil
}

// checkSigners verifies every signature of env over its raw body against signing, the set that may
// sign this manifest: a signature by any other key, or an invalid one, refuses the whole manifest
// (never skipped); at least the signing set's threshold of distinct keys must sign. Envelope
// parsing already refused two signatures by one key ID. version is 0 when the body has not been
// read.
func (v *Verifier) checkSigners(env *envelope, signing *Manifest, version uint64) error {
	challenge := bodyChallenge(env.body)
	opts := webauthn.Options{
		Challenge: challenge[:], RPID: v.rpID, Origins: v.origins, RequireUV: true,
	}
	for _, s := range env.signers {
		k, ok := signing.key(s.keyID)
		if !ok || k.revoked || !k.admin {
			return manifestFault(mReasonSignerNotAdmin, version)
		}
		if _, err := webauthn.VerifyAssertion(s.assertion, k.pub, opts); err != nil {
			return manifestFault(mReasonSignatureInvalid, version)
		}
	}
	if len(env.signers) < signing.threshold {
		return manifestFault(mReasonBelowThreshold, version)
	}
	return nil
}

// readEnvelope parses the outer document of a manifest and decodes its body bytes and signatures,
// without reading the body.
func readEnvelope(raw []byte) (*envelope, error) {
	root, err := jcs.Parse(raw, maxManifest)
	if err != nil {
		if len(raw) > maxManifest {
			return nil, manifestFault(mReasonTooLong, 0)
		}
		return nil, manifestFault(mReasonMalformedJSON, 0)
	}
	env, reason := members(root, []string{"body", "signatures"}, nil)
	if reason != "" {
		return nil, manifestFault(manifestReason(reason), 0)
	}
	signers, reason := readSigners(env["signatures"])
	if reason != "" {
		return nil, manifestFault(reason, 0)
	}
	body, reason := bytesOf(env["body"], 1, maxManifest)
	if reason != "" {
		return nil, manifestFault(mReasonBodyEncoding, 0)
	}
	return &envelope{body: body, signers: signers}, nil
}

// manifestReason maps the shape reasons shared with receipts onto the manifest's list.
func manifestReason(reason string) string {
	switch reason {
	case reasonNotObject:
		return mReasonNotObject
	case reasonMissing:
		return mReasonMissing
	default:
		return mReasonUnknown
	}
}

func readSigners(v jcs.Value) ([]signer, string) {
	if v.Kind() != jcs.KindArray || len(v.Items()) < 1 || len(v.Items()) > maxSignatures {
		return nil, mReasonSignatures
	}
	out := make([]signer, 0, len(v.Items()))
	for _, item := range v.Items() {
		m, reason := members(item, []string{"keyId", "webauthn"}, nil)
		if reason != "" {
			return nil, manifestReason(reason)
		}
		id, reason := text(m["keyId"])
		if reason != "" {
			return nil, mReasonSignerEncoding
		}
		a, reason := parseAssertion(m["webauthn"])
		if reason != "" {
			return nil, mReasonSignerEncoding
		}
		if slices.ContainsFunc(out, func(s signer) bool { return s.keyID == id }) {
			return nil, mReasonDuplicateSigner
		}
		out = append(out, signer{keyID: id, assertion: a})
	}
	return out, ""
}

// readBody parses a body once, requires it to be in canonical form (the exact bytes are signed, so
// one document has one signed form), and applies the body rules. A refusal names the body's version
// as soon as it has been read.
func readBody(deployment string, genesis [32]byte, body []byte) (*Manifest, *[32]byte, error) {
	root, err := jcs.Parse(body, maxManifest)
	if err != nil {
		return nil, nil, manifestFault(mReasonMalformedBody, 0)
	}
	if !slices.Equal(root.Canonical(), body) {
		return nil, nil, manifestFault(mReasonNotCanonical, 0)
	}
	m, previous, ver, reason := bodyRules(deployment, genesis, root)
	if reason != "" {
		return nil, nil, manifestFault(reason, ver)
	}
	m.digest = bodyDigest(body)
	return m, previous, nil
}

// bodyRules reads the body's members and applies the body rules. It returns the version as soon as
// it has read it, so later refusals can name it.
func bodyRules(
	deployment string, genesis [32]byte, b jcs.Value,
) (*Manifest, *[32]byte, uint64, string) {
	required := []string{"deployment", "issuedAt", "keys", "threshold", "type", "version"}
	m, reason := members(b, required, []string{"previous"})
	if reason != "" {
		return nil, nil, 0, manifestReason(reason)
	}
	ver := m["version"]
	if ver.Kind() != jcs.KindInteger || ver.Int() < 1 {
		return nil, nil, 0, mReasonVersion
	}
	version := uint64(ver.Int())
	if t := m["type"]; t.Kind() != jcs.KindString || t.String() != manifestType {
		return nil, nil, version, mReasonWrongType
	}
	if d := m["deployment"]; d.Kind() != jcs.KindString || d.String() != deployment {
		return nil, nil, version, mReasonWrongDeployment
	}
	// The issue time is judged after the deployment and before the keys. A float, an exponent or a
	// number past 2^53-1 never gets here: the reader refuses the body.
	issued := m["issuedAt"]
	if issued.Kind() != jcs.KindInteger || issued.Int() < 0 {
		return nil, nil, version, mReasonIssueTime
	}
	keys, reason := readKeys(m["keys"])
	if reason != "" {
		return nil, nil, version, reason
	}
	admins := 0
	for _, k := range keys {
		if k.admin && !k.revoked {
			admins++
		}
	}
	th := m["threshold"]
	switch {
	case th.Kind() != jcs.KindInteger || th.Int() < minThreshold || th.Int() > maxSignatures:
		// Above maxSignatures no later version could collect the signatures: the manifest would lock
		// itself.
		return nil, nil, version, mReasonThreshold
	case th.Int() > int64(admins):
		return nil, nil, version, mReasonThresholdAdmins
	}
	var previous *[32]byte
	if p, ok := m["previous"]; ok {
		b, reason := bytesOf(p, hashLen, hashLen)
		if reason != "" {
			return nil, nil, version, mReasonPrevious
		}
		previous = new([32]byte)
		copy(previous[:], b)
	}
	return &Manifest{
		deployment: deployment, genesis: genesis, version: version,
		issuedAt:  time.Unix(issued.Int(), 0).UTC(),
		threshold: int(th.Int()), keys: keys,
	}, previous, version, ""
}

func readKeys(v jcs.Value) ([]manifestKey, string) {
	if v.Kind() != jcs.KindArray || len(v.Items()) < 1 || len(v.Items()) > maxManifestKey {
		return nil, mReasonKeys
	}
	keys := make([]manifestKey, 0, len(v.Items()))
	for _, item := range v.Items() {
		m, reason := members(item, []string{"alg", "id", "publicKey", "status", "uses"}, nil)
		if reason != "" {
			return nil, manifestReason(reason)
		}
		var k manifestKey
		if k.id, reason = text(m["id"]); reason != "" {
			return nil, mReasonKeyID
		}
		if a := m["alg"]; a.Kind() != jcs.KindString || a.String() != algES256 {
			return nil, mReasonAlgorithm
		}
		raw, reason := bytesOf(m["publicKey"], 65, 65)
		if reason != "" {
			return nil, mReasonPublicKey
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
		if err != nil {
			return nil, mReasonPublicKey
		}
		k.pub = pub
		copy(k.raw[:], raw)
		switch s := m["status"]; {
		case s.Kind() == jcs.KindString && s.String() == statusActive:
		case s.Kind() == jcs.KindString && s.String() == statusRevoked:
			k.revoked = true
		default:
			return nil, mReasonStatus
		}
		if k.admin, k.approve, reason = readUses(m["uses"]); reason != "" {
			return nil, reason
		}
		// One key, one use (founder, 2026-12-04), revoked keys included: a passkey used for approvals can
		// never sign a manifest, and an administrator's can never approve. A well-formed array of both
		// uses, in either order, is this reason; a malformed array stays "Invalid uses".
		if k.admin && k.approve {
			return nil, mReasonApproveAdmin
		}
		for _, other := range keys {
			if other.id == k.id {
				return nil, mReasonDuplicateKeyID
			}
			if other.raw == k.raw {
				return nil, mReasonDuplicatePubKey
			}
		}
		keys = append(keys, k)
	}
	return keys, ""
}

// readUses reads a non-empty subset of {approve, admin} with no repeat; readKeys then refuses the
// subset that holds both.
func readUses(v jcs.Value) (admin, approve bool, reason string) {
	if v.Kind() != jcs.KindArray || len(v.Items()) < 1 || len(v.Items()) > 2 {
		return false, false, mReasonUses
	}
	for _, item := range v.Items() {
		if item.Kind() != jcs.KindString {
			return false, false, mReasonUses
		}
		switch item.String() {
		case useAdmin:
			if admin {
				return false, false, mReasonUses
			}
			admin = true
		case useApprove:
			if approve {
				return false, false, mReasonUses
			}
			approve = true
		default:
			return false, false, mReasonUses
		}
	}
	return admin, approve, ""
}
