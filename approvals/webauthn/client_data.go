package webauthn

import (
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// maxClientData bounds the client data this package reads: real ones are a few hundred bytes, and
// the receipt allows 4096.
const maxClientData = 4096

// knownMembers are the client data members this package reads.
var knownMembers = [...]string{"type", "challenge", "origin", "crossOrigin", "topOrigin"}

// dropDelimiters removes what encoding/json/v2's case-insensitive name matching ignores.
var dropDelimiters = strings.NewReplacer("_", "", "-", "")

// checkClientData runs WebAuthn Level 3 §7.2's steps on the client data (the "Let JSONtext ...",
// "C.type", "C.challenge", "C.origin", "C.crossOrigin" and "C.topOrigin" steps) and returns the
// name of the first check that fails, "" when all pass.
func checkClientData(cData []byte, o Options) string {
	// §7.2: "Using any implementation of UTF-8 decode is acceptable as long as it yields the same
	// result as that yielded by the UTF-8 decode algorithm. In particular, any leading byte order
	// mark (BOM) must be stripped." The signature is still over cData as received, BOM included.
	body := cData
	if len(body) >= 3 && body[0] == 0xEF && body[1] == 0xBB && body[2] == 0xBF {
		body = body[3:]
	}
	// §5.8.1: the client data "may be extended in the future", so unknown members are accepted (the
	// reader keeps them); duplicate names, invalid UTF-8 and the rest of the strict reader's refusals
	// are not: two readings of one client data would be two readings of what the person signed. The
	// reader reads the whole document, unknown members included, so a future member holding a number
	// that is not an integer (or anything else the reader refuses) fails closed as clientData.
	c, err := jcs.Parse(body, maxClientData)
	if err != nil || c.Kind() != jcs.KindObject {
		return checkClientDataFailed
	}
	// A member that is one of the names below under Unicode simple folding, but not byte for byte,
	// is refused: a reader that matches names without case (encoding/json into a struct) would
	// read it as that member, and this package, which looks names up exactly, as an unknown one.
	// Two readings of one signed document (security review S2-2). encoding/json/v2's own
	// case-insensitive matching (MatchCaseInsensitiveNames, the case:ignore tag) also skips '_' and
	// '-', so those are dropped before the comparison; no browser writes such a name. strings.EqualFold
	// is exactly simple folding, as jcs's foldName is, and the reader has already refused invalid
	// UTF-8, so it is the smaller choice than exporting foldName from jcs.
	for _, m := range c.Members() {
		bare := dropDelimiters.Replace(m.Name)
		for _, known := range knownMembers {
			if m.Name != known && strings.EqualFold(bare, known) {
				return checkClientDataFailed
			}
		}
	}
	typ, okType := stringMember(c, "type")
	challenge, okChallenge := stringMember(c, "challenge")
	origin, okOrigin := stringMember(c, "origin")
	if !okType || !okChallenge || !okOrigin {
		return checkClientDataFailed
	}
	crossOrigin := false
	if v, present := c.Lookup("crossOrigin"); present {
		// §5.8.1: a boolean. The string "false" is not false.
		if v.Kind() != jcs.KindBool {
			return checkClientDataFailed
		}
		crossOrigin = v.Bool()
	}

	// §7.2: "Verify that the value of C.type is the string webauthn.get."
	if typ != "webauthn.get" {
		return checkType
	}
	// §7.2: "Verify that the value of C.challenge equals the base64url encoding of
	// pkOptions.challenge", compared as a string: base64url without padding, so a padded or
	// standard-alphabet spelling of the same bytes is not equal. Constant time (§13.4.3: tolerating a
	// mismatch compromises the protocol; the bytes are secret until used).
	want := base64.RawURLEncoding.EncodeToString(o.Challenge)
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(want)) != 1 {
		return checkChallenge
	}
	// §7.2 and §13.4.9: "an origin expected by the Relying Party", here exact string matching
	// against the configured list.
	if !originListed(origin, o.Origins) {
		return checkOrigin
	}
	// §7.2: a topOrigin or a true crossOrigin means the call came from an iframe that is not
	// same-origin with its ancestors; approvals are never given there (design, open item 4).
	// topOrigin is checked first so §16.5's vector, which carries both, reports topOrigin.
	if _, present := c.Lookup("topOrigin"); present {
		return checkTopOrigin
	}
	if crossOrigin {
		return checkCrossOrigin
	}
	return ""
}

func stringMember(c jcs.Value, name string) (string, bool) {
	v, ok := c.Lookup(name)
	if !ok || v.Kind() != jcs.KindString {
		return "", false
	}
	return v.String(), true
}

func originListed(origin string, origins []string) bool {
	for _, o := range origins {
		if origin == o {
			return true
		}
	}
	return false
}
