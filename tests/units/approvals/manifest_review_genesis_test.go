package approvals_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// Gaps the validation of I-2 found: a key that gains only "approve" was not pinned, a Change did not
// carry the digest to record or the number of active administrators, and the genesis had no review.

func TestReview_AKeyGainingOnlyApproveIsAUsesChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	keys := mapKeys(genesisKeys(), "k_a1", func(d doc) doc { d["uses"] = []string{"admin", "approve"}; return d })
	c, err := w.m.Review(nextBody(w.m, 2, 2, keys...))
	if err != nil {
		t.Fatal(err)
	}
	want := []approvals.UsesChange{{ID: "k_a1", From: []string{"admin"}, To: []string{"admin", "approve"}}}
	if !reflect.DeepEqual(c.UsesChanged, want) {
		t.Errorf("UsesChanged = %+v, want %+v", c.UsesChanged, want)
	}
}

func TestReview_DigestAndActiveAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := nextBody(w.m, 2, 2, mapKeys(genesisKeys(), "k_a3", revoke)...)
	c, err := w.m.Review(body)
	if err != nil {
		t.Fatal(err)
	}
	if c.Digest != fixture.BodyDigest(body) {
		t.Errorf("Digest is not the body digest the next manifest's previous names")
	}
	// k_a1, k_a2 and k_both stay active admins; k_a3 is revoked.
	if c.FromActiveAdmins != 4 || c.ToActiveAdmins != 3 {
		t.Errorf("active admins %d -> %d, want 4 -> 3", c.FromActiveAdmins, c.ToActiveAdmins)
	}
}

func TestReviewGenesis_DescribesTheGenesis(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	c, err := approvals.ReviewGenesis(deployment, w.body)
	if err != nil {
		t.Fatalf("ReviewGenesis error = %v", err)
	}
	// The digest is the pin the deployment configures, and the challenge is what the genesis signers sign.
	if c.Digest != fixture.BodyDigest(w.body) || b64(c.Digest[:]) != w.cfg.GenesisDigest {
		t.Errorf("Digest is not the configured genesis pin")
	}
	var challenge [32]byte
	copy(challenge[:], fixture.ManifestChallenge(w.body))
	if c.Challenge != challenge {
		t.Errorf("Challenge is not the manifest challenge of the body")
	}
	if c.FromVersion != 0 || c.ToVersion != 1 || c.FromThreshold != 0 || c.ToThreshold != 2 ||
		c.FromActiveAdmins != 0 || c.ToActiveAdmins != 4 || len(c.Revoked) != 0 || len(c.UsesChanged) != 0 {
		t.Errorf("Change = %+v, want 0 -> 1, threshold 2, 4 active admins, only additions", c)
	}
	if len(c.Added) != len(genesisKeys()) {
		t.Fatalf("Added has %d keys, want every key of the body (%d)", len(c.Added), len(genesisKeys()))
	}
	first := c.Added[0]
	if first.ID != "k_a1" || !reflect.DeepEqual(first.Uses, []string{"admin"}) || first.Fingerprint != fingerprint(authn.PublicKey(adm1)) {
		t.Errorf("Added[0] = %+v, want k_a1 admin with its fingerprint", first)
	}
	for _, k := range c.Added {
		if k.ID == "k_old" && !k.Revoked {
			t.Errorf("k_old is listed revoked in the body and must say so")
		}
	}
}

func TestReviewGenesis_Refusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	t.Run("a version other than 1", func(t *testing.T) {
		t.Parallel()
		body := fixture.Canonical(fixture.BodyDoc(deployment, 2, "", 2, genesisKeys()...))
		_, err := approvals.ReviewGenesis(deployment, body)
		wantManifest(t, err, "Not genesis", 2)
	})
	t.Run("a previous", func(t *testing.T) {
		t.Parallel()
		_, err := approvals.ReviewGenesis(deployment, nextBody(w.m, 1, 2, genesisKeys()...))
		wantManifest(t, err, "Previous not allowed", 1)
	})
	t.Run("another deployment", func(t *testing.T) {
		t.Parallel()
		_, err := approvals.ReviewGenesis("other-deployment", w.body)
		wantManifest(t, err, "Wrong deployment", 1)
	})
	t.Run("an empty body", func(t *testing.T) {
		t.Parallel()
		_, err := approvals.ReviewGenesis(deployment, nil)
		wantManifest(t, err, "Invalid body encoding", 0)
	})
}
