package approvals

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"slices"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

const (
	maxManifest    = 512 << 10
	maxManifestKey = 1024
	maxSignatures  = 16
	minThreshold   = 2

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
	mReasonPrevious           = "Invalid previous"
	mReasonNotGenesis         = "Not genesis"
	mReasonPreviousNotAllowed = "Previous not allowed"
	mReasonGenesisDigest      = "Genesis digest mismatch"
	mReasonVersionNotGreater  = "Version not greater"
	mReasonPreviousMismatch   = "Previous mismatch"
	mReasonKeyRemoved         = "Key removed"
	mReasonKeyChanged         = "Key changed"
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
// Manifest in memory has passed the rules of the design; it is immutable.
type Manifest struct {
	deployment string
	version    uint64
	digest     [32]byte
	threshold  int
	keys       []manifestKey
}

// Version is the manifest's version, 1 for the genesis.
func (m *Manifest) Version() uint64 { return m.version }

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

// readManifest is a manifest as parsed, before its signatures are checked against a signing set.
type readManifest struct {
	m         *Manifest
	previous  *[32]byte
	challenge [32]byte
	signers   []signer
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

// OpenGenesis trusts version 1, whose body digest the deployment pins (Config.GenesisDigest, set out
// of band at installation, never by Atta). The genesis is its own signing set: at least its
// threshold of its own active admin keys sign it, with user verification, and the pin makes that
// trustworthy. A refusal is ErrManifest with a "reason" from the closed list in doc.go.
func (v *Verifier) OpenGenesis(manifest []byte) (*Manifest, error) {
	if v == nil {
		return nil, fault.New(ErrInvalidCall, "argument", "v")
	}
	r, ver, err := v.read(manifest)
	if err != nil {
		return nil, err
	}
	if r.m.version != 1 {
		return nil, manifestFault(mReasonNotGenesis, ver)
	}
	if r.previous != nil {
		return nil, manifestFault(mReasonPreviousNotAllowed, ver)
	}
	if r.m.digest != v.genesis {
		return nil, manifestFault(mReasonGenesisDigest, ver)
	}
	if err := v.checkSigners(r, r.m); err != nil {
		return nil, err
	}
	return r.m, nil
}

// Next accepts the manifest that follows m. Host keeps every manifest it accepted and, at start,
// replays them from the genesis with OpenGenesis and Next; it never reopens a stored manifest alone.
// The version must be greater than m's (equal or lower is refused: anti-rollback), "previous" must be
// m's digest, every key of m must still be listed with its ID, algorithm and public key, a revoked
// key must stay revoked, and at least m's threshold of m's active admin keys must have signed.
func (m *Manifest) Next(v *Verifier, manifest []byte) (*Manifest, error) {
	if m == nil {
		return nil, fault.New(ErrInvalidCall, "argument", "m")
	}
	if v == nil || v.deployment != m.deployment {
		return nil, fault.New(ErrInvalidCall, "argument", "v")
	}
	r, ver, err := v.read(manifest)
	if err != nil {
		return nil, err
	}
	if r.m.version <= m.version {
		return nil, manifestFault(mReasonVersionNotGreater, ver)
	}
	if r.previous == nil || *r.previous != m.digest {
		return nil, manifestFault(mReasonPreviousMismatch, ver)
	}
	for _, old := range m.keys {
		cur, ok := r.m.key(old.id)
		switch {
		case !ok:
			return nil, manifestFault(mReasonKeyRemoved, ver)
		case cur.raw != old.raw:
			return nil, manifestFault(mReasonKeyChanged, ver)
		case old.revoked && !cur.revoked:
			return nil, manifestFault(mReasonKeyReactivated, ver)
		}
	}
	if err := v.checkSigners(r, m); err != nil {
		return nil, err
	}
	return r.m, nil
}

// checkSigners verifies every signature against signing, the set that may sign this manifest: a
// signature by any other key, or an invalid one, refuses the whole manifest (never skipped); at
// least the signing set's threshold of distinct keys must sign. Envelope parsing already refused two
// signatures by one key ID.
func (v *Verifier) checkSigners(r *readManifest, signing *Manifest) error {
	ver := r.m.version
	opts := webauthn.Options{Challenge: r.challenge[:], RPID: v.rpID, Origins: v.origins, RequireUV: true}
	for _, s := range r.signers {
		k, ok := signing.key(s.keyID)
		if !ok || k.revoked || !k.admin {
			return manifestFault(mReasonSignerNotAdmin, ver)
		}
		if _, err := webauthn.VerifyAssertion(s.assertion, k.pub, opts); err != nil {
			return manifestFault(mReasonSignatureInvalid, ver)
		}
	}
	if len(r.signers) < signing.threshold {
		return manifestFault(mReasonBelowThreshold, ver)
	}
	return nil
}

// read parses the envelope and the body of a manifest and checks every rule that needs no other
// manifest. The version it returns is 0 until the body's version has been read.
func (v *Verifier) read(raw []byte) (*readManifest, uint64, error) {
	root, err := jcs.Parse(raw, maxManifest)
	if err != nil {
		if len(raw) > maxManifest {
			return nil, 0, manifestFault(mReasonTooLong, 0)
		}
		return nil, 0, manifestFault(mReasonMalformedJSON, 0)
	}
	env, reason := members(root, []string{"body", "signatures"}, nil)
	if reason != "" {
		return nil, 0, manifestFault(manifestReason(reason), 0)
	}
	signers, reason := readSigners(env["signatures"])
	if reason != "" {
		return nil, 0, manifestFault(reason, 0)
	}
	body, reason := bytesOf(env["body"], 1, maxManifest)
	if reason != "" {
		return nil, 0, manifestFault(mReasonBodyEncoding, 0)
	}
	bodyValue, err := jcs.Parse(body, maxManifest)
	if err != nil {
		return nil, 0, manifestFault(mReasonMalformedBody, 0)
	}
	// The exact bytes are signed and must already be canonical, so one document has one signed form.
	if canon, err := jcs.Canonicalize(body, maxManifest); err != nil || !slices.Equal(canon, body) {
		return nil, 0, manifestFault(mReasonNotCanonical, 0)
	}
	m, previous, ver, reason := v.readBody(bodyValue)
	if reason != "" {
		return nil, ver, manifestFault(reason, ver)
	}
	m.digest = sha256.Sum256(append([]byte(tagManifestBody), body...))
	return &readManifest{
		m:         m,
		previous:  previous,
		challenge: sha256.Sum256(append([]byte(tagManifest), body...)),
		signers:   signers,
	}, ver, nil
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

// readBody reads the body's members and applies the body rules. It returns the version as soon as it
// has read it, so later refusals can name it.
func (v *Verifier) readBody(b jcs.Value) (*Manifest, *[32]byte, uint64, string) {
	m, reason := members(b, []string{"deployment", "keys", "threshold", "type", "version"}, []string{"previous"})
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
	if d := m["deployment"]; d.Kind() != jcs.KindString || d.String() != v.deployment {
		return nil, nil, version, mReasonWrongDeployment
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
	case th.Kind() != jcs.KindInteger || th.Int() < minThreshold:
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
	return &Manifest{deployment: v.deployment, version: version, threshold: int(th.Int()), keys: keys}, previous, version, ""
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

// readUses reads a non-empty subset of {approve, admin} with no repeat.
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
