package approvals

import (
	"crypto/sha256"
	"encoding/hex"

	"go.g3deon.com/pkgs/fault"
)

// Change is what a successor body does to the manifest it follows: the whole of it, as the body's own
// bytes say it, for an administrator to read before signing. Anything the body does that is not in
// Change is a rule Next refuses.
type Change struct {
	FromVersion, ToVersion     uint64
	FromThreshold, ToThreshold int
	// Added are the keys the body lists that the head does not, in the body's order.
	Added []AddedKey
	// Revoked are the IDs of keys active in the head and revoked in the body, in the body's order.
	// A key that was already revoked is not listed again.
	Revoked []string
	// UsesChanged are the keys the head lists whose uses the body changes, in the body's order: a key
	// that gains "admin" can sign the next manifest, which is as grave as adding one.
	UsesChanged []UsesChange
	// Challenge is what each administrator's passkey must sign for this body, the same 32 bytes Next
	// verifies the signatures against: SHA-256("g3deon.approvals.v1.manifest\x00" || body).
	Challenge [32]byte
}

// AddedKey is a key the body introduces.
type AddedKey struct {
	ID string
	// Uses are "admin" and "approve" in that order, whichever order the body wrote them in.
	Uses []string
	// Fingerprint is the SHA-256 of the key's 65-byte uncompressed P-256 point (0x04, X, Y) as 64
	// lowercase hexadecimal characters. It is what the key's holder confirms out of band before anyone
	// signs: read it to the holder by voice or in person, never over a channel Atta carries.
	Fingerprint string
	// Revoked is set when the body lists the key already revoked (it never signs anything).
	Revoked bool
}

// UsesChange is a key of the head whose uses differ in the body.
type UsesChange struct {
	ID       string
	From, To []string // "admin" and "approve" in that order
}

// Review checks an unsigned successor body against m, the head it would follow, with the rules Next
// applies to a body, and describes what it changes. It is the same function: Next is Review's checks
// plus the signatures, and a body Review accepts is one Next accepts once the threshold of m's active
// administrators has signed Change.Challenge, and no other. The body is read by the same strict reader
// and must already be canonical; its deployment, version (greater than m's and at most 1000 above
// it), "previous" (m's digest), threshold, keys (none removed, reactivated or changed, no public key
// reused, at least two active administrators, a threshold within them) and uses are all judged. A
// refusal is the ErrManifest Next returns for that body, with the same "reason" and "version" pairs;
// a body that is empty or longer than a manifest may be is "Invalid body encoding", as the envelope
// that carried it would be. m nil is ErrInvalidCall, argument "m". Review keeps no state, reads no
// signature and has no effect.
//
// Review is for the administrators' tool, not for Atta or Host. The tool must run on a device, and
// from code, that Atta does not serve and does not build: a Change shown by code Atta controls shows
// what Atta chooses. It shows Change to each administrator on that administrator's own device, from
// that administrator's own copy of the head, before the administrator signs: a body is signed only by
// someone who has read what it adds, revokes and changes. The fingerprint of every added key is
// confirmed out of band with the person who holds it (by voice or in person; never through Atta)
// before any administrator signs, because a passkey's prompt shows only the RP ID and nothing of the
// body. Review cannot tell an honest key from one an attacker substituted at registration (WebAuthn
// section 13.4.4); the confirmation does.
func (m *Manifest) Review(body []byte) (Change, error) {
	if m == nil {
		return Change{}, fault.New(ErrInvalidCall, "argument", "m")
	}
	if len(body) < 1 || len(body) > maxManifest {
		return Change{}, manifestFault(mReasonBodyEncoding, 0)
	}
	next, err := m.successor(body)
	if err != nil {
		return Change{}, err
	}
	c := Change{
		FromVersion: m.version, ToVersion: next.version,
		FromThreshold: m.threshold, ToThreshold: next.threshold,
		Challenge: bodyChallenge(body),
	}
	for _, k := range next.keys {
		old, listed := m.key(k.id)
		switch {
		case !listed:
			fp := sha256.Sum256(k.raw[:])
			c.Added = append(c.Added, AddedKey{ID: k.id, Uses: usesOf(k), Fingerprint: hex.EncodeToString(fp[:]), Revoked: k.revoked})
		default:
			if k.revoked && !old.revoked {
				c.Revoked = append(c.Revoked, k.id)
			}
			if k.admin != old.admin || k.approve != old.approve {
				c.UsesChanged = append(c.UsesChanged, UsesChange{ID: k.id, From: usesOf(old), To: usesOf(k)})
			}
		}
	}
	return c, nil
}

// usesOf lists a key's uses in the fixed order "admin", "approve".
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
