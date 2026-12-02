package approvals

import (
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

const (
	maxReceipt = 16 << 10

	minAuthData, maxAuthData     = 37, 1024
	minClientData, maxClientData = 1, 4096
	minSignature, maxSignature   = 8, 72
	hashLen                      = 32
	partJSON, partReceipt        = "json", "receipt"
	partStatement, partWebAuthn  = "statement", "webauthn"
)

// The "reason" values of ErrMalformed, a closed list; "part" says where in the receipt.
const (
	reasonNotObject   = "Not an object"
	reasonMissing     = "Missing member"
	reasonUnknown     = "Unknown member"
	reasonNotString   = "Not a string"
	reasonNotInteger  = "Not an integer"
	reasonBadText     = "Invalid text"
	reasonBadBase64   = "Invalid base64url"
	reasonWrongLength = "Wrong length"
	reasonWrongType   = "Wrong type"
	reasonTimeRange   = "Time out of range"
	reasonLifetime    = "Lifetime not positive"
	reasonBadKeyID    = "Invalid key ID"
	reasonZeroHash    = "Zero hash"
)

// Receipt is a parsed approval receipt: the statement the person signed, the ID of the key that
// signed, and the passkey's assertion. Parsing proves the shape only; Verify proves the rest.
type Receipt struct {
	Statement Statement
	KeyID     string
	WebAuthn  webauthn.Assertion
}

// ParseReceipt reads a receipt:
//
//	{"statement":{...},"keyId":"k_9f2c",
//	 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"}}
//
// at most 16 KiB, through the strict reader, with every member required and unknown members refused
// (so "factors", reserved for a second factor, is refused in v1). Byte fields are base64url without
// padding in their one canonical spelling; authenticator data is 37 to 1024 bytes, client data 1 to
// 4096, the signature 8 to 72 (a text that is not the canonical spelling of some bytes is "Invalid
// base64url", checked before its length, which is "Wrong length"); an argsHash or evidenceHash of 32
// zero bytes is "Zero hash" (no real hash is that, and Statement.Bytes never writes one); the
// statement follows Statement's rules, its suite excepted (an unknown suite is Verify's
// ErrUnsupportedSuite). Every refusal is ErrMalformed with "part" (json,
// receipt, statement or webauthn) and a "reason" from a closed list, never a piece of the input.
func ParseReceipt(b []byte) (Receipt, error) {
	root, err := jcs.Parse(b, maxReceipt)
	if err != nil {
		return Receipt{}, err
	}
	m, reason := members(root, []string{"keyId", "statement", "webauthn"}, nil)
	if reason != "" {
		return Receipt{}, malformed(partReceipt, reason)
	}
	keyID := m["keyId"]
	if keyID.Kind() != jcs.KindString {
		return Receipt{}, malformed(partReceipt, reasonNotString)
	}
	if !validText(keyID.String()) {
		return Receipt{}, malformed(partReceipt, reasonBadKeyID)
	}
	stmt, reason := parseStatement(m["statement"])
	if reason != "" {
		return Receipt{}, malformed(partStatement, reason)
	}
	assertion, reason := parseAssertion(m["webauthn"])
	if reason != "" {
		return Receipt{}, malformed(partWebAuthn, reason)
	}
	return Receipt{Statement: stmt, KeyID: keyID.String(), WebAuthn: assertion}, nil
}

func malformed(part, reason string) error {
	return fault.New(ErrMalformed, "part", part, "reason", reason)
}

// members checks that an object has exactly the required members (plus any of the optional ones) and
// returns them by name; reason is "" when it does.
func members(v jcs.Value, required, optional []string) (map[string]jcs.Value, string) {
	if v.Kind() != jcs.KindObject {
		return nil, reasonNotObject
	}
	known := make(map[string]bool, len(required)+len(optional))
	for _, n := range required {
		known[n] = true
	}
	for _, n := range optional {
		known[n] = true
	}
	out := make(map[string]jcs.Value, len(v.Members()))
	for _, mem := range v.Members() {
		if !known[mem.Name] {
			return nil, reasonUnknown
		}
		out[mem.Name] = mem.Value
	}
	for _, n := range required {
		if _, ok := out[n]; !ok {
			return nil, reasonMissing
		}
	}
	return out, ""
}

// text reads a string member that must follow the text rule.
func text(v jcs.Value) (string, string) {
	if v.Kind() != jcs.KindString {
		return "", reasonNotString
	}
	if !validText(v.String()) {
		return "", reasonBadText
	}
	return v.String(), ""
}

// bytesOf reads a base64url member whose decoded length is within [lo, hi].
func bytesOf(v jcs.Value, lo, hi int) ([]byte, string) {
	if v.Kind() != jcs.KindString {
		return nil, reasonNotString
	}
	// A text that is not the one canonical spelling of some bytes (padding, the standard alphabet,
	// stray bits) is Invalid base64url whatever its length; only then is the length judged. The text is
	// already bounded by the document's own limit.
	b, ok := decodeB64(v.String())
	if !ok {
		return nil, reasonBadBase64
	}
	if len(b) < lo || len(b) > hi {
		return nil, reasonWrongLength
	}
	return b, ""
}

var statementMembers = []string{
	"argsHash", "capability", "deployment", "evidenceHash", "expiresAt", "host",
	"issuedAt", "jobVersion", "nonce", "proposal", "suite", "type",
}

// parseStatement reads a statement object under the rules of Statement.Bytes, except that the suite
// is only checked to be text.
func parseStatement(v jcs.Value) (Statement, string) {
	m, reason := members(v, statementMembers, nil)
	if reason != "" {
		return Statement{}, reason
	}
	var s Statement
	for _, f := range []struct {
		name string
		dst  *string
	}{
		{"capability", &s.Capability}, {"deployment", &s.Deployment}, {"host", &s.Host},
		{"jobVersion", &s.JobVersion}, {"proposal", &s.Proposal}, {"suite", &s.Suite},
	} {
		if *f.dst, reason = text(m[f.name]); reason != "" {
			return Statement{}, reason
		}
	}
	if t := m["type"]; t.Kind() != jcs.KindString || t.String() != statementType {
		return Statement{}, reasonWrongType
	}
	for _, f := range []struct {
		name string
		dst  *[32]byte
	}{{"argsHash", &s.ArgsHash}, {"evidenceHash", &s.EvidenceHash}} {
		b, reason := bytesOf(m[f.name], hashLen, hashLen)
		if reason != "" {
			return Statement{}, reason
		}
		copy(f.dst[:], b)
		// No ArgsHash or EvidenceHash is all zero bytes: such a statement was never issued by Statement.Bytes.
		if *f.dst == [32]byte{} {
			return Statement{}, reasonZeroHash
		}
	}
	nonce, reason := bytesOf(m["nonce"], minNonce, maxNonce)
	if reason != "" {
		return Statement{}, reason
	}
	s.Nonce = nonce
	for _, f := range []struct {
		name string
		dst  *time.Time
	}{{"issuedAt", &s.IssuedAt}, {"expiresAt", &s.ExpiresAt}} {
		n := m[f.name]
		if n.Kind() != jcs.KindInteger {
			return Statement{}, reasonNotInteger
		}
		if n.Int() < 0 {
			return Statement{}, reasonTimeRange
		}
		*f.dst = time.Unix(n.Int(), 0).UTC()
	}
	return s, ""
}

// parseAssertion reads the "webauthn" object of a receipt or of a manifest signature.
func parseAssertion(v jcs.Value) (webauthn.Assertion, string) {
	m, reason := members(v, []string{"authenticatorData", "clientDataJSON", "signature"}, nil)
	if reason != "" {
		return webauthn.Assertion{}, reason
	}
	var a webauthn.Assertion
	for _, f := range []struct {
		name   string
		lo, hi int
		dst    *[]byte
	}{
		{"authenticatorData", minAuthData, maxAuthData, &a.AuthenticatorData},
		{"clientDataJSON", minClientData, maxClientData, &a.ClientDataJSON},
		{"signature", minSignature, maxSignature, &a.Signature},
	} {
		if *f.dst, reason = bytesOf(m[f.name], f.lo, f.hi); reason != "" {
			return webauthn.Assertion{}, reason
		}
	}
	return a, ""
}
