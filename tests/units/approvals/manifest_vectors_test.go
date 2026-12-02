package approvals_test

import (
	"encoding/hex"
	"testing"

	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

// manifestVectors are two bodies of the fixed test world: the genesis and a version 2 that names
// its digest, with the digest the next manifest names and the challenge each administrator signs.
func manifestVectors(t *testing.T) []manifestVector {
	t.Helper()
	w := newWorld(t)
	body2 := nextBody(w.m, 2, 2, w.v2Keys()...)
	var out []manifestVector
	for _, body := range [][]byte{w.body, body2} {
		d := fixture.BodyDigest(body)
		out = append(out, manifestVector{
			Body:         string(body),
			DigestHex:    hex.EncodeToString(d[:]),
			ChallengeHex: hex.EncodeToString(fixture.ManifestChallenge(body)),
		})
	}
	return out
}
