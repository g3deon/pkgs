package approvals_test

import (
	"encoding/hex"
	"testing"

	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// manifestVectors are three bodies of the fixed test world: the genesis, a version 2 that names its
// digest, and a no-change refresh of version 2 (version 3, the same keys and threshold, a new issuedAt
// 20 days later), with the digest the next manifest names and the challenge each administrator signs.
func manifestVectors(t *testing.T) []manifestVector {
	t.Helper()
	w := newWorld(t)
	body2 := nextBody(w.m, 2, 2, w.v2Keys()...)
	m2, err := w.m.Next(w.v, fixture.Envelope(body2, sign12...))
	if err != nil {
		t.Fatalf("Next error = %v", err)
	}
	body3 := nextBodyAt(m2, 3, fixture.ManifestIssuedAt+20*86400, w.v2Keys()...)
	var out []manifestVector
	for _, body := range [][]byte{w.body, body2, body3} {
		d := fixture.BodyDigest(body)
		out = append(out, manifestVector{
			Body:         string(body),
			DigestHex:    hex.EncodeToString(d[:]),
			ChallengeHex: hex.EncodeToString(fixture.ManifestChallenge(body)),
		})
	}
	return out
}
