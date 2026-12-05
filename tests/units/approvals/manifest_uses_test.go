package approvals_test

import (
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// DEVOPS-561 (founder decision 25, review D-3): a key holds exactly one of "approve" and "admin", revoked
// or not, and a listed key's uses never change.

// bothUses are the two spellings of a key that holds both uses.
var bothUses = map[string][]string{
	"approve then admin": {"approve", "admin"},
	"admin then approve": {"admin", "approve"},
}

func TestOpenGenesis_RefusesAKeyWithApproveAndAdmin(t *testing.T) {
	t.Parallel()
	for name, uses := range bothUses {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			keys := with(genesisKeys(), fixture.KeyEntry("k_both", newKey, "active", uses...))
			_, m, err := openWith(t, genesisBodyWith(2, keys...), sign12...)
			wantManifest(t, err, "Approve and admin", 1)
			if m != nil {
				t.Errorf("OpenGenesis = %v, want nil", m)
			}
		})
	}
}

// A revoked key signs nothing and never comes back, so it never needs two uses; one rule with no
// dependence on status is what a reviewer and the TypeScript twin can check at a glance.
func TestOpenGenesis_RefusesARevokedKeyWithApproveAndAdmin(t *testing.T) {
	t.Parallel()
	for name, uses := range bothUses {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			keys := with(genesisKeys(), fixture.KeyEntry("k_both", newKey, "revoked", uses...))
			_, _, err := openWith(t, genesisBodyWith(2, keys...), sign12...)
			wantManifest(t, err, "Approve and admin", 1)
		})
	}
}

// bothUsesBodies are the successors of the world's genesis that give a key both uses: a new key, an
// approver given admin on top, an administrator given approve on top and a revoked key given both.
func bothUsesBodies(w *world) map[string][]byte {
	g := genesisKeys()
	return map[string][]byte{
		"a new key with both uses":              nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_both", newKey, "active", "approve", "admin"))...),
		"a new revoked key with both uses":      nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_both", newKey, "revoked", "admin", "approve"))...),
		"an approver given admin on top":        nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(d doc) doc { d["uses"] = []string{"approve", "admin"}; return d })...),
		"an administrator given approve on top": nextBody(w.m, 2, 2, mapKeys(g, "k_a1", func(d doc) doc { d["uses"] = []string{"admin", "approve"}; return d })...),
		"a revoked key given both uses":         nextBody(w.m, 2, 2, mapKeys(g, "k_old", func(d doc) doc { d["uses"] = []string{"approve", "admin"}; return d })...),
	}
}

func TestNext_RefusesAKeyWithApproveAndAdmin(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, body := range bothUsesBodies(w) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, err := w.m.Next(w.v, fixture.Envelope(body, sign12...))
			wantManifest(t, err, "Approve and admin", 2)
			if m != nil {
				t.Errorf("Next = %v, want nil", m)
			}
		})
	}
}

// Review and Next share one function for the body, so the same bodies give the same fault and pairs.
func TestReview_RefusesAKeyWithApproveAndAdminAsNextDoes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, body := range bothUsesBodies(w) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, errR := w.m.Review(body)
			wantManifest(t, errR, "Approve and admin", 2)
			_, errN := w.m.Next(w.v, fixture.Envelope(body, sign12...))
			if errN == nil || errR.Error() != errN.Error() {
				t.Errorf("Review: %v, Next: %v, want the same fault", errR, errN)
			}
		})
	}
}

func TestReviewGenesis_RefusesAKeyWithApproveAndAdmin(t *testing.T) {
	t.Parallel()
	for name, uses := range bothUses {
		for _, status := range []string{"active", "revoked"} {
			t.Run(name+", "+status, func(t *testing.T) {
				t.Parallel()
				keys := with(genesisKeys(), fixture.KeyEntry("k_both", newKey, status, uses...))
				_, err := approvals.ReviewGenesis(deployment, genesisBodyWith(2, keys...))
				wantManifest(t, err, "Approve and admin", 1)
			})
		}
	}
}

// A malformed array stays "Invalid uses": the new reason is only for a well-formed array of both uses.
func TestManifest_MalformedUsesStayInvalidUses(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, uses := range map[string][]string{
		"approve twice":            {"approve", "approve"},
		"approve, admin, admin":    {"approve", "admin", "admin"},
		"admin twice":              {"admin", "admin"},
		"empty":                    {},
		"an unknown use":           {"sign"},
		"a known and an unknown":   {"approve", "sign"},
		"both uses and an unknown": {"approve", "admin", "sign"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			set := func(d doc) doc { d["uses"] = uses; return d }
			_, _, err := openWith(t, genesisBodyWith(2, mapKeys(genesisKeys(), "k_p1", set)...), sign12...)
			wantManifest(t, err, "Invalid uses", 1)
			body := nextBody(w.m, 2, 2, mapKeys(genesisKeys(), "k_p1", set)...)
			_, err = w.m.Review(body)
			wantManifest(t, err, "Invalid uses", 2)
			_, err = w.m.Next(w.v, fixture.Envelope(body, sign12...))
			wantManifest(t, err, "Invalid uses", 2)
		})
	}
}

// Order inside a key entry: the uses are judged before the duplicates of the entries before it.
func TestManifest_ApproveAndAdminIsJudgedBeforeDuplicates(t *testing.T) {
	t.Parallel()
	for name, extra := range map[string]doc{
		"a duplicate key ID":     fixture.KeyEntry("k_a1", hostCred, "active", "approve", "admin"),
		"a duplicate public key": fixture.KeyEntry("k_dup", adm1, "active", "admin", "approve"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := openWith(t, genesisBodyWith(2, with(genesisKeys(), extra)...), sign12...)
			wantManifest(t, err, "Approve and admin", 1)
		})
	}
}

// An approver is promoted by adding a new administrator key (a listed key's uses never change); the new
// key signs the manifest after the one that adds it, not the one that adds it.
func TestNext_AnApproverIsPromotedByAddingANewAdminKey(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	keys := with(genesisKeys(), fixture.KeyEntry("k_adm5", newAdmin, "active", "admin"))
	body2 := nextBody(w.m, 2, 2, keys...)
	if _, err := w.m.Next(w.v, fixture.Envelope(body2, signer{ID: "k_a1", Key: adm1}, signer{ID: "k_adm5", Key: newAdmin})); err == nil {
		t.Fatal("the key added by a manifest signed that manifest")
	}
	m2, err := w.m.Next(w.v, fixture.Envelope(body2, sign12...))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 2, keys...), signer{ID: "k_adm5", Key: newAdmin}, signer{ID: "k_a1", Key: adm1})); err != nil {
		t.Errorf("the new admin's signature on version 3: error = %v, want accepted", err)
	}
}

func TestNext_RefusesAUsesChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	uses := func(id string, to ...string) []doc {
		return mapKeys(g, id, func(d doc) doc { d["uses"] = to; return d })
	}
	for _, tt := range []struct {
		name string
		keys []doc
		want string
	}{
		{"an administrator switched to approve", uses("k_a4", "approve"), "Uses changed"},
		{"an approver switched to admin", uses("k_p1", "admin"), "Uses changed"},
		{"a revoked approver switched to admin", uses("k_old", "admin"), "Uses changed"},
		{"a revoked key switched and reactivated is a uses change first",
			mapKeys(g, "k_old", func(d doc) doc { d["uses"] = []string{"admin"}; d["status"] = "active"; return d }), "Uses changed"},
		{"a public key changed and the uses with it: the key changed first",
			mapKeys(g, "k_p1", func(d doc) doc {
				d["uses"] = []string{"admin"}
				d["publicKey"] = b64(authn.PublicKey(hostCred))
				return d
			}), "Key changed"},
		{"a reactivated key with the same uses is still a reactivation", mapKeys(g, "k_old", func(d doc) doc { d["status"] = "active"; return d }), "Key reactivated"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := nextBody(w.m, 2, 2, tt.keys...)
			m, errN := w.m.Next(w.v, fixture.Envelope(body, sign12...))
			wantManifest(t, errN, tt.want, 2)
			if m != nil {
				t.Errorf("Next = %v, want nil", m)
			}
			_, errR := w.m.Review(body)
			wantManifest(t, errR, tt.want, 2)
			if errR.Error() != errN.Error() {
				t.Errorf("Review: %q, Next: %q, want the same fault", errR, errN)
			}
		})
	}
	t.Run("from a later head too", func(t *testing.T) {
		t.Parallel()
		m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, w.v2Keys()...), sign12...))
		if err != nil {
			t.Fatal(err)
		}
		keys := mapKeys(w.v2Keys(), "k_p3", func(d doc) doc { d["uses"] = []string{"admin"}; return d })
		_, err = m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 2, keys...), sign23...))
		wantManifest(t, err, "Uses changed", 3)
	})
}
