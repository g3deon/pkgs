package approvals

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// Change is what a successor body does to the manifest it follows: the whole of it, as the body's
// own bytes say it, for an administrator to read before signing. Anything the body does that is not
// in Change is a rule Next refuses, except the order in which keys are listed, which means nothing.
// For a genesis (ReviewGenesis) the "from" side is zero and every key is in Added.
type Change struct {
	FromVersion, ToVersion     uint64
	FromThreshold, ToThreshold int
	// FromActiveAdmins and ToActiveAdmins count the active keys with the use "admin" before and after:
	// keep at least ToThreshold + 1, so a threshold of live keys is never one lost passkey away.
	FromActiveAdmins, ToActiveAdmins int
	// Added are the keys the body lists that the head does not, in the body's order.
	Added []AddedKey
	// Revoked are the IDs of keys active in the head and revoked in the body, in the body's order.
	// A key that was already revoked is not listed again.
	Revoked []string
	// FromIssuedAt and ToIssuedAt are the head's and the body's issuedAt (whole seconds, UTC); for a
	// genesis FromIssuedAt is the zero time. Before signing, each administrator checks that ToIssuedAt
	// is the present time by their own device's clock (within minutes), and notices when it is earlier
	// than FromIssuedAt: the package does not refuse a time that goes back, but such a body goes stale
	// sooner than its predecessor would have. Never sign a body dated in the future or a refresh in
	// advance: the age limit holds only if every body is signed when it is dated.
	FromIssuedAt, ToIssuedAt time.Time
	// Challenge is what each administrator's passkey must sign for this body, the same 32 bytes Next
	// verifies the signatures against: SHA-256("g3deon.approvals.v1.manifest\x00" || body).
	Challenge [32]byte
	// Digest is the body's digest: what the next manifest's "previous" names, what the caller records
	// as its head, and, for a genesis, the pin set as Config.GenesisDigest.
	Digest [32]byte
}

// AddedKey is a key the body introduces.
type AddedKey struct {
	ID string
	// Uses are the key's one use, "admin" or "approve": a key holds exactly one, for its life.
	Uses []string
	// Fingerprint is the SHA-256 of the key's 65-byte uncompressed P-256 point (0x04, X, Y) as 64
	// lowercase hexadecimal characters. It is what the key's holder confirms out of band before anyone
	// signs: read it to the holder by voice or in person, never over a channel Atta carries.
	Fingerprint string
	// Revoked is set when the body lists the key already revoked (it never signs anything).
	Revoked bool
}

// Review checks an unsigned successor body against m, the head it would follow, with the rules Next
// applies to a body, and describes what it changes. It is the same function: Next is Review's
// checks plus the signatures, and a body Review accepts is one Next accepts once the threshold of
// m's active administrators has signed Change.Challenge, and no other. The body is read by the same
// strict reader and must already be canonical; its deployment, version (greater than m's and at
// most 1000 above it), "previous" (m's digest), threshold, keys (none removed, reactivated or
// changed, no public key reused, at least two active administrators, a threshold within them), uses
// (one per key, fixed for its life) and issuedAt (required, "Missing member" when absent like every
// member of a body; an integer from 0 to 2^53-1, else "Invalid issue time"; no clock judges it:
// Verify does) are all judged. A refusal is the ErrManifest Next returns for that body, with the
// same "reason" and "version" pairs, for any body an envelope can carry (about 384 KiB, as base64
// inside 512 KiB); beyond that Next says "Too long", and Review says "Invalid body encoding" for an
// empty body or one over 512 KiB and judges the rules otherwise. No body Review accepts is too long
// for an envelope. m nil, or a Manifest that no Verifier opened (the zero value, which only code
// can make), is ErrInvalidCall, argument "m", as Verify and Next treat one opened elsewhere. Review
// keeps no state, reads no signature and has no effect.
//
// Review is for the administrators' tool, not for Atta or Host. The tool must run on a device, and
// from code, that Atta does not serve and does not build: a Change shown by code Atta controls
// shows what Atta chooses. It shows Change to each administrator on that administrator's own
// device, from that administrator's own copy of the head, before the administrator signs: a body is
// signed only by someone who has read what it adds, revokes and changes. The fingerprint of every
// added key is confirmed out of band with the person who holds it (by voice or in person; never
// through Atta) before any administrator signs, because a passkey's prompt shows only the RP ID and
// nothing of the body. Review cannot tell an honest key from one an attacker substituted at
// registration (WebAuthn section 13.4.4); the confirmation does.
func (m *Manifest) Review(body []byte) (Change, error) {
	// A Verifier never opens a manifest with an empty deployment (NewVerifier refuses it), so an
	// empty one is a Manifest that no Verifier opened.
	if m == nil || m.deployment == "" {
		return Change{}, fault.New(ErrInvalidCall, "argument", "m")
	}
	if len(body) < 1 || len(body) > maxManifest {
		return Change{}, manifestFault(mReasonBodyEncoding, 0)
	}
	next, err := m.successor(body)
	if err != nil {
		return Change{}, err
	}
	c := describe(next, body)
	c.FromVersion, c.FromThreshold, c.FromActiveAdmins = m.version, m.threshold, activeAdmins(m)
	c.FromIssuedAt = m.issuedAt
	c.Added = nil
	for _, k := range next.keys {
		old, listed := m.key(k.id)
		switch {
		case !listed:
			c.Added = append(c.Added, addedKey(k))
		case k.revoked && !old.revoked:
			c.Revoked = append(c.Revoked, k.id)
		}
	}
	return c, nil
}

// ReviewGenesis checks an unsigned genesis body (version 1, no "previous") for deployment with the
// rules OpenGenesis applies to a body, and describes it: every key in Added with its fingerprint,
// the threshold, the active administrators, the challenge its signers sign and the digest to pin as
// Config.GenesisDigest. A refusal is the ErrManifest OpenGenesis returns for that body once pinned
// and signed. It is for the genesis ceremony, under the same conditions as Review: each
// administrator runs it on their own device, from code Atta neither serves nor builds, and confirms
// every fingerprint with its holder and the digest with every other administrator, out of band,
// before signing. deployment must follow the text rule of Config.Deployment (1 to 128 bytes of
// printable ASCII, no space, quote or backslash): a name no Verifier can have is ErrInvalidCall,
// argument "deployment", before the body is read, so the ceremony never pins a genesis that
// NewVerifier refuses.
func ReviewGenesis(deployment string, body []byte) (Change, error) {
	if !validText(deployment) {
		return Change{}, fault.New(ErrInvalidCall, "argument", "deployment")
	}
	if len(body) < 1 || len(body) > maxManifest {
		return Change{}, manifestFault(mReasonBodyEncoding, 0)
	}
	m, previous, err := readBody(deployment, bodyDigest(body), body)
	if err != nil {
		return Change{}, err
	}
	if m.version != 1 {
		return Change{}, manifestFault(mReasonNotGenesis, m.version)
	}
	if previous != nil {
		return Change{}, manifestFault(mReasonPreviousNotAllowed, m.version)
	}
	return describe(m, body), nil
}

// describe is the "to" side of a Change: m as the body describes it, every key listed as added.
func describe(m *Manifest, body []byte) Change {
	c := Change{
		ToVersion: m.version, ToThreshold: m.threshold, ToActiveAdmins: activeAdmins(m),
		ToIssuedAt: m.issuedAt,
		Challenge:  bodyChallenge(body), Digest: bodyDigest(body),
	}
	for _, k := range m.keys {
		c.Added = append(c.Added, addedKey(k))
	}
	return c
}

func addedKey(k manifestKey) AddedKey {
	fp := sha256.Sum256(k.raw[:])
	return AddedKey{
		ID: k.id, Uses: usesOf(k), Fingerprint: hex.EncodeToString(fp[:]), Revoked: k.revoked,
	}
}

func activeAdmins(m *Manifest) int {
	n := 0
	for _, k := range m.keys {
		if k.admin && !k.revoked {
			n++
		}
	}
	return n
}

// usesOf lists a key's uses: the one it holds ("admin" or "approve").
func usesOf(k manifestKey) []string {
	var uses []string
	if k.admin {
		uses = append(uses, useAdmin)
	}
	if k.approve {
		uses = append(uses, useApprove)
	}
	return uses
}
