package fixture_test

import (
	"crypto/sha256"
	"testing"

	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

func TestCanonicalSortsAndTightens(t *testing.T) {
	t.Parallel()
	got := string(fixture.Canonical(fixture.Doc{"b": 1, "a": []int{2, 3}}))
	if want := `{"a":[2,3],"b":1}`; got != want {
		t.Errorf("Canonical = %s, want %s", got, want)
	}
}

func TestDigestsUseTheirOwnTags(t *testing.T) {
	t.Parallel()
	body := []byte("body")
	want := sha256.Sum256([]byte("g3deon.approvals.v1.manifest-body\x00body"))
	if fixture.BodyDigest(body) != want {
		t.Error("BodyDigest does not follow the documented tag")
	}
	m, s := fixture.ManifestChallenge(body), fixture.StatementChallenge(body)
	if string(m) == string(s) {
		t.Error("the manifest and statement challenges of one input are equal")
	}
}

func TestKeyEntryHoldsThePublicKey(t *testing.T) {
	t.Parallel()
	e := fixture.KeyEntry("k", authn.Key(0), "active", "admin")
	if e["id"] != "k" || e["status"] != "active" || e["alg"] != "ES256" {
		t.Errorf("KeyEntry = %v", e)
	}
}
