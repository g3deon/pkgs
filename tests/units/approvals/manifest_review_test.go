package approvals_test

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// newAdmin is a second key added by a later manifest, with the use admin.
var newAdmin = authn.Key(9) // test key, never use elsewhere

// fingerprint is the documented fingerprint of a public key: the SHA-256 of its 65-byte uncompressed
// point, as lowercase hex, computed here from the documentation and not from the package.
func fingerprint(pub []byte) string {
	d := sha256.Sum256(pub)
	return hex.EncodeToString(d[:])
}

// changeKeys is the genesis' key list changed in the three ways Review must describe: k_p2 revoked, an
// approver k_p3 added and an administrator k_adm4 added (a listed key's uses never change: "Uses changed").
func changeKeys() []doc {
	keys := mapKeys(genesisKeys(), "k_p2", revoke)
	return with(keys,
		fixture.KeyEntry("k_p3", newKey, "active", "approve"),
		fixture.KeyEntry("k_adm4", newAdmin, "active", "admin"),
	)
}

func TestReview_DescribesTheChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := nextBody(w.m, 5, 3, changeKeys()...)
	got, err := w.m.Review(body)
	if err != nil {
		t.Fatalf("Review error = %v", err)
	}
	var wantChallenge [32]byte
	copy(wantChallenge[:], fixture.ManifestChallenge(body))
	want := approvals.Change{
		FromVersion: 1, ToVersion: 5,
		FromIssuedAt: unix(fixture.ManifestIssuedAt), ToIssuedAt: unix(fixture.ManifestIssuedAt),
		FromThreshold: 2, ToThreshold: 3,
		// k_a1, k_a2, k_a3 and k_a4, then k_adm4 added (the uses of k_p1 do not change).
		FromActiveAdmins: 4, ToActiveAdmins: 5,
		Digest: fixture.BodyDigest(body),
		Added: []approvals.AddedKey{
			{ID: "k_p3", Uses: []string{"approve"}, Fingerprint: fingerprint(authn.PublicKey(newKey))},
			{ID: "k_adm4", Uses: []string{"admin"}, Fingerprint: fingerprint(authn.PublicKey(newAdmin))},
		},
		Revoked:   []string{"k_p2"},
		Challenge: wantChallenge,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Change =\n%+v\nwant\n%+v", got, want)
	}
	for _, k := range got.Added {
		if len(k.Fingerprint) != 64 || k.Fingerprint != strings.ToLower(k.Fingerprint) {
			t.Errorf("fingerprint %q of %s is not 64 lowercase hex characters", k.Fingerprint, k.ID)
		}
	}

	// The challenge is what Next verifies: an assertion over Change.Challenge, by the test authenticator,
	// is a signature Next accepts, and the manifest it returns is the one Review described.
	sigs := []doc{
		fixture.SignatureDoc("k_a1", fixture.Assert(adm1, got.Challenge[:])),
		fixture.SignatureDoc("k_a2", fixture.Assert(adm2, got.Challenge[:])),
	}
	next, err := w.m.Next(w.v, fixture.EnvelopeOf(body, sigs...))
	if err != nil {
		t.Fatalf("Next on signatures over Change.Challenge: %v", err)
	}
	if next.Version() != got.ToVersion || w.m.Version() != got.FromVersion {
		t.Errorf("versions %d -> %d, Change says %d -> %d", w.m.Version(), next.Version(), got.FromVersion, got.ToVersion)
	}

	// An assertion over another body's challenge is not accepted: the challenge names this body.
	other := nextBody(w.m, 6, 3, changeKeys()...)
	_, err = w.m.Next(w.v, fixture.EnvelopeOf(body,
		fixture.SignatureDoc("k_a1", fixture.Assert(adm1, fixture.ManifestChallenge(other))),
		fixture.SignatureDoc("k_a2", fixture.Assert(adm2, fixture.ManifestChallenge(other)))))
	wantManifest(t, err, "Invalid signature", 0)
}

func TestReview_ChangeCases(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	tests := []struct {
		name string
		body []byte
		want func(c approvals.Change) string // "" when the Change is as expected
	}{
		{"nothing changed", nextBody(w.m, 2, 2, g...), func(c approvals.Change) string {
			if c.FromVersion != 1 || c.ToVersion != 2 || c.FromThreshold != 2 || c.ToThreshold != 2 ||
				len(c.Added) != 0 || len(c.Revoked) != 0 {
				return "want only the version to differ"
			}
			return ""
		}},
		{"a key revoked", nextBody(w.m, 2, 2, mapKeys(g, "k_p1", revoke)...), func(c approvals.Change) string {
			if !reflect.DeepEqual(c.Revoked, []string{"k_p1"}) || len(c.Added) != 0 {
				return "want exactly k_p1 revoked"
			}
			return ""
		}},
		{"a key that was already revoked is not reported again", nextBody(w.m, 2, 2, g...), func(c approvals.Change) string {
			if len(c.Revoked) != 0 {
				return "k_old was revoked in the head and is not a change"
			}
			return ""
		}},
		{"a key added already revoked", nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_dead", newKey, "revoked", "approve"))...), func(c approvals.Change) string {
			if len(c.Added) != 1 || c.Added[0].ID != "k_dead" || !c.Added[0].Revoked || len(c.Revoked) != 0 {
				return "want k_dead added with Revoked set, not listed as revoked"
			}
			return ""
		}},
		// A key holds one use, so a key added with both is a refusal (reviewRefusals), and a listed key's
		// uses never change.
		{"an administrator added: its one use", nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_adm5", newKey, "active", "admin"))...), func(c approvals.Change) string {
			if len(c.Added) != 1 || !reflect.DeepEqual(c.Added[0].Uses, []string{"admin"}) || c.Added[0].Revoked {
				return "want k_adm5 with uses [admin]"
			}
			return ""
		}},
		{"the threshold lowered", nextBody(w.m, 3, 2, g...), func(c approvals.Change) string {
			if c.ToVersion != 3 {
				return "want version 3"
			}
			return ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, err := w.m.Review(tt.body)
			if err != nil {
				t.Fatalf("Review error = %v", err)
			}
			if msg := tt.want(c); msg != "" {
				t.Errorf("%s: Change = %+v", msg, c)
			}
		})
	}
}

// Review on a later head describes the change from that head, and its previous must name that head.
func TestReview_OnALaterHead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, w.v2Keys()...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	keys3 := mapKeys(w.v2Keys(), "k_p1", revoke)
	c, err := m2.Review(nextBody(m2, 3, 2, keys3...))
	if err != nil {
		t.Fatal(err)
	}
	if c.FromVersion != 2 || c.ToVersion != 3 || !reflect.DeepEqual(c.Revoked, []string{"k_p1"}) || len(c.Added) != 0 {
		t.Errorf("Change = %+v, want 2 -> 3 revoking k_p1 only", c)
	}
	// A body that names the genesis is not a successor of the head m2.
	_, err = m2.Review(nextBody(w.m, 3, 2, keys3...))
	wantManifest(t, err, "Previous mismatch", 3)
}

func TestReview_InvalidCall(t *testing.T) {
	t.Parallel()
	var nilManifest *approvals.Manifest
	if _, err := nilManifest.Review([]byte("{}")); !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("nil manifest: error = %v, want ErrInvalidCall", err)
	}
}

// A Manifest no Verifier opened (the zero value, which only code can make) is not a head: Verify and
// Next refuse it as ErrInvalidCall, argument "m", and so does Review, which would otherwise describe
// a successor of nothing (security review S2-4).
func TestReview_RefusesAManifestNoVerifierOpened(t *testing.T) {
	t.Parallel()
	body := fixture.Canonical(fixture.BodyDoc(deployment, 1, b64(make([]byte, 32)), 2, genesisKeys()...))
	_, err := (&approvals.Manifest{}).Review(body)
	blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "m")
	// An opened one still reviews.
	w := newWorld(t)
	if _, err := w.m.Review(nextBody(w.m, 2, 2, genesisKeys()...)); err != nil {
		t.Fatalf("Review on an opened manifest: %v", err)
	}
}

// Review checks no signature: a body no one has signed, and whose envelope does not exist, is reviewed.
func TestReview_NeedsNoSignature(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := nextBody(w.m, 2, 2, w.v2Keys()...)
	if _, err := w.m.Review(body); err != nil {
		t.Fatalf("Review error = %v", err)
	}
	if _, err := w.m.Next(w.v, fixture.Envelope(body, sign12[:1]...)); err == nil {
		t.Fatal("Next accepted one signature under a threshold of 2")
	}
}

// reviewRefusals are the bodies Next refuses for a body reason (every case whose refusal does not
// depend on the signatures), with the reason and the version pair it names. The table is the body rules
// of TestManifest_BodyRules and the chain and key rules of TestNext_Refusals, run through Review as well.
func reviewRefusals(w *world) []struct {
	name   string
	body   []byte
	reason string
	ver    uint64
} {
	g := genesisKeys()
	prev := w.m.Digest()
	p := b64(prev[:])
	at := func(version int, previous string, th int, keys ...doc) []byte {
		return fixture.Canonical(fixture.BodyDoc(deployment, version, previous, th, keys...))
	}
	modKey := func(id string, f func(doc) doc) []doc { return mapKeys(g, id, f) }
	raw := func(d doc) []byte { return fixture.Canonical(d) }
	return []struct {
		name   string
		body   []byte
		reason string
		ver    uint64
	}{
		// Chain rules.
		{"version equal", at(1, p, 2, g...), "Version not greater", 1},
		{"the genesis again", w.body, "Version not greater", 1},
		{"version 1001 above", at(1002, p, 2, g...), "Version jump too large", 1002},
		{"version at the reader's ceiling", at(1<<53-1, p, 2, g...), "Version jump too large", 1<<53 - 1},
		{"previous wrong", at(2, b64(make([]byte, 32)), 2, g...), "Previous mismatch", 2},
		{"previous absent", at(2, "", 2, g...), "Previous mismatch", 2},
		{"previous without the domain tag", at(2, b64(rawSHA256(w.body)), 2, g...), "Previous mismatch", 2},
		// Key rules.
		{"a key removed", at(2, p, 2, mapKeys(g, "k_p1", func(doc) doc { return nil })...), "Key removed", 2},
		{"a revoked key removed", at(2, p, 2, mapKeys(g, "k_old", func(doc) doc { return nil })...), "Key removed", 2},
		{"a revoked key reactivated", at(2, p, 2, modKey("k_old", func(d doc) doc { d["status"] = "active"; return d })...), "Key reactivated", 2},
		{"a key's public key changed", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["publicKey"] = b64(authn.PublicKey(hostCred)); return d })...), "Key changed", 2},
		{"a public key reused under a new ID, the old one removed", at(2, p, 2,
			with(mapKeys(g, "k_old", func(doc) doc { return nil }), fixture.KeyEntry("k_new", oldKey, "active", "approve"))...), "Key removed", 2},
		{"a public key reused under a new ID, the old one kept", at(2, p, 2, with(g, fixture.KeyEntry("k_new", oldKey, "active", "approve"))...), "Duplicate public key", 2},
		{"a threshold above the active admins", at(2, p, 5, g...), "Threshold above admins", 2},
		{"revoking admins below the threshold", at(2, p, 2, mapKeys(mapKeys(mapKeys(g, "k_a2", revoke), "k_a3", revoke), "k_a4", revoke)...), "Threshold above admins", 2},
		{"a threshold of 1", at(2, p, 1, g...), "Invalid threshold", 2},
		{"a threshold of 17", at(2, p, 17, g...), "Invalid threshold", 2},
		// Body rules.
		{"another deployment", fixture.Canonical(fixture.BodyDoc("mejia-test", 2, p, 2, g...)), "Wrong deployment", 2},
		{"wrong type", raw(doc{"deployment": deployment, "issuedAt": fixture.ManifestIssuedAt, "keys": g, "previous": p, "threshold": 2, "type": "g3deon.approvals.approval", "version": 2}), "Wrong type", 2},
		{"no type", raw(doc{"deployment": deployment, "issuedAt": fixture.ManifestIssuedAt, "keys": g, "previous": p, "threshold": 2, "version": 2}), "Missing member", 0},
		{"an unknown member", raw(doc{"deployment": deployment, "issuedAt": fixture.ManifestIssuedAt, "keys": g, "previous": p, "threshold": 2, "type": "g3deon.approvals.manifest", "version": 2, "roles": []any{}}), "Unknown member", 0},
		{"version 0", at(0, p, 2, g...), "Invalid version", 0},
		{"negative version", at(-1, p, 2, g...), "Invalid version", 0},
		{"version as a string", raw(doc{"deployment": deployment, "issuedAt": fixture.ManifestIssuedAt, "keys": g, "previous": p, "threshold": 2, "type": "g3deon.approvals.manifest", "version": "2"}), "Invalid version", 0},
		{"threshold as a string", raw(doc{"deployment": deployment, "issuedAt": fixture.ManifestIssuedAt, "keys": g, "previous": p, "threshold": "2", "type": "g3deon.approvals.manifest", "version": 2}), "Invalid threshold", 2},
		{"no keys", at(2, p, 2), "Invalid keys", 2},
		{"previous of 31 bytes", at(2, b64(make([]byte, 31)), 2, g...), "Invalid previous", 2},
		{"previous with padding", at(2, b64(prev[:])+"=", 2, g...), "Invalid previous", 2},
		{"duplicate key ID", at(2, p, 2, with(g, fixture.KeyEntry("k_a1", hostCred, "active", "approve"))...), "Duplicate key ID", 2},
		{"a key ID with a space", at(2, p, 2, with(g, fixture.KeyEntry("k x", hostCred, "active", "approve"))...), "Invalid key ID", 2},
		{"another algorithm", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["alg"] = "ES384"; return d })...), "Invalid algorithm", 2},
		{"a public key of 33 bytes", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["publicKey"] = b64(make([]byte, 33)); return d })...), "Invalid public key", 2},
		{"the point at infinity", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["publicKey"] = b64(make([]byte, 65)); return d })...), "Invalid public key", 2},
		{"another status", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["status"] = "suspended"; return d })...), "Invalid status", 2},
		{"no uses", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["uses"] = []string{}; return d })...), "Invalid uses", 2},
		{"an unknown use", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["uses"] = []string{"sign"}; return d })...), "Invalid uses", 2},
		{"a repeated use", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["uses"] = []string{"approve", "approve"}; return d })...), "Invalid uses", 2},
		{"a key with an unknown member", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["name"] = "Ana"; return d })...), "Unknown member", 2},
		// One key, one use (DEVOPS-561): both uses on one key, and a listed key's uses changed.
		{"a new key with both uses", at(2, p, 2, with(g, fixture.KeyEntry("k_both2", newKey, "active", "approve", "admin"))...), "Approve and admin", 2},
		{"an approver given admin on top", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["uses"] = []string{"approve", "admin"}; return d })...), "Approve and admin", 2},
		{"an administrator given approve on top", at(2, p, 2, modKey("k_a1", func(d doc) doc { d["uses"] = []string{"admin", "approve"}; return d })...), "Approve and admin", 2},
		{"an administrator switched to approve", at(2, p, 2, modKey("k_a4", func(d doc) doc { d["uses"] = []string{"approve"}; return d })...), "Uses changed", 2},
		{"an approver switched to admin", at(2, p, 2, modKey("k_p1", func(d doc) doc { d["uses"] = []string{"admin"}; return d })...), "Uses changed", 2},
		// The body's bytes.
		{"a body that is not canonical", []byte(strings.Replace(string(nextBody(w.m, 2, 2, g...)), `"deployment":`, ` "deployment" : `, 1)), "Body not canonical", 0},
		{"a body that is not JSON", []byte("not json"), "Malformed body", 0},
		{"a body with a duplicate member", []byte(`{"a":1,"a":2}`), "Malformed body", 0},
		{"an empty body", nil, "Invalid body encoding", 0},
	}
}

// Every refusal of Next for a body reason is Review's, the same fault with the same pairs, and a body
// Review accepts is one Next accepts once it is signed.
func TestReview_RefusesWhatNextRefuses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, tt := range reviewRefusals(w) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, errR := w.m.Review(tt.body)
			wantManifest(t, errR, tt.reason, tt.ver)
			if !reflect.DeepEqual(c, approvals.Change{}) {
				t.Errorf("Review returned %+v with an error", c)
			}
			// The body-reason refusals Next gives, with valid signatures, are the same fault.
			m, errN := w.m.Next(w.v, fixture.Envelope(tt.body, sign12...))
			if m != nil || errN == nil {
				t.Fatalf("Next = %v, %v, want a refusal", m, errN)
			}
			if errR.Error() != errN.Error() {
				t.Errorf("Review: %q, Next: %q, want the same fault", errR, errN)
			}
		})
	}
}

// The accepted bodies of the Next tests are accepted by Review too.
func TestReview_AcceptsWhatNextAccepts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, w.v2Keys()...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		head *approvals.Manifest
		body []byte
		sigs []signer
	}{
		{"the v2 of the Next tests", w.m, nextBody(w.m, 2, 2, w.v2Keys()...), sign12},
		{"a version 3 on version 2", m2, nextBody(m2, 3, 2, w.v2Keys()...), sign23},
		{"a step of 1000", w.m, nextBody(w.m, 1001, 2, g...), sign12},
		// An approver is promoted by adding a new administrator key: a listed key's uses never change.
		{"a new administrator added", w.m, nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_adm5", newKey, "active", "admin"))...), sign12},
		{"the threshold raised", w.m, nextBody(w.m, 2, 3, g...), sign12},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := tt.head.Review(tt.body); err != nil {
				t.Errorf("Review error = %v", err)
			}
			if _, err := tt.head.Next(w.v, fixture.Envelope(tt.body, tt.sigs...)); err != nil {
				t.Errorf("Next error = %v", err)
			}
		})
	}
}

// Review's faults hold no key, fingerprint or body bytes either.
func TestReview_ErrorsNeverHoldTheSecrets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := nextBody(w.m, 2, 2, with(genesisKeys(), fixture.KeyEntry("k_new", oldKey, "active", "approve"))...)
	_, err := w.m.Review(body)
	if err == nil {
		t.Fatal("accepted a reused public key")
	}
	for _, secret := range []string{b64(authn.PublicKey(oldKey)), fingerprint(authn.PublicKey(oldKey)), deployment, "k_new"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q holds %q", err, secret)
		}
	}
}
